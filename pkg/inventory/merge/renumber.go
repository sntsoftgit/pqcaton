// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// 복원한 이력의 번호 옮김(이슈 #9 요구 6).
//
// 기록 저장소는 관측을 원래 이력의 번호(기록 번호)로 가리킨다. 세션 파일 · 제거 기록이 고정한 관측 번호도 그 번호다. 복원하면
// pqcota가 관측 번호를 새로 매기므로, 복원한 이력을 읽을 때는 이력 번호를 기록 번호로 옮긴다.
//
//   - 복원한 관측: 그 관측의 원래 번호(복원 때 OriginalSeq로 넘긴 기록 번호). 짝은 [Epoch.Pairs]에 남긴다.
//   - 그 밖의 관측(복원 뒤 보통 적재): 이력 번호 + [Epoch.Base]. Base는 복원을 시작할 때 기록이 가리키던 가장 큰 번호와 앞선
//     복원의 Base 가운데 큰 것 + 1이라 원래 번호와도, 앞선 복원과도 겹치지 않는다.
//
// 어느 이력이 복원한 그 이력인지는 상류의 복원 기록으로 본다([epochMatcher]). 보존 정리가 관측을 지워도 그 기록은 남는다. 짝마다
// 상류가 매긴 복원 시각도 남겨 견주므로, 같은 내용을 빈 이력 둘에 복원해 번호까지 같아도 두 이력이 갈린다. 맞는 복원 기록이 없으면
// (원래 이력이거나 복원하지 않은 이력) 번호를 옮기지 않는다. 복원 기록이 여럿이면 Base가 큰 것부터 본다(다시 잃어 또 복원한 경우).

// Epoch — 복원 한 번의 번호 짝. 기록 저장소에 남는다(pqcaton_merge_epoch_pairs).
type Epoch struct {
	Base  int64
	Pairs map[int64]int64 // 복원한 관측: 이력 번호 → 기록 번호
	// RestoredAt — 짝마다 상류 복원 기록의 복원 시각(history.RestoreRecord.RestoredAt, UTC · 마이크로초). 이력을 가른다.
	RestoredAt map[int64]time.Time
	CreatedAt  time.Time
}

// validate — 짝이 번호 옮김의 규칙에 맞는가: 기록 번호는 Base보다 작고 서로 다르다.
func (e Epoch) validate() error {
	if e.Base <= 0 {
		return fmt.Errorf("%w: epoch base %d", ErrInvalid, e.Base)
	}
	seen := map[int64]bool{}
	for h, r := range e.Pairs {
		if h <= 0 || r <= 0 || r >= e.Base || seen[r] {
			return fmt.Errorf("%w: epoch %d pair %d → %d", ErrInvalid, e.Base, h, r)
		}
		seen[r] = true
	}
	for h := range e.RestoredAt {
		if _, ok := e.Pairs[h]; !ok {
			return fmt.Errorf("%w: epoch %d has a restore time for history observation %d without a pair", ErrInvalid, e.Base, h)
		}
	}
	return nil
}

func cloneEpoch(e Epoch) Epoch {
	e.Pairs = maps.Clone(e.Pairs)
	if e.Pairs == nil {
		e.Pairs = map[int64]int64{}
	}
	e.RestoredAt = maps.Clone(e.RestoredAt)
	if e.RestoredAt == nil {
		e.RestoredAt = map[int64]time.Time{}
	}
	return e
}

// mergeEpoch — 같은 Base의 짝을 합친다. 같은 이력 번호나 기록 번호가 다른 짝이면 거절한다.
func mergeEpoch(was, add Epoch) (Epoch, error) {
	out := cloneEpoch(was)
	inv := map[int64]int64{}
	for h, r := range out.Pairs {
		inv[r] = h
	}
	for h, r := range add.Pairs {
		if got, ok := out.Pairs[h]; ok && got != r {
			return Epoch{}, fmt.Errorf("%w: epoch %d already maps history observation %d to %d", ErrInvalid, was.Base, h, got)
		}
		if got, ok := inv[r]; ok && got != h {
			return Epoch{}, fmt.Errorf("%w: epoch %d already maps observation %d from history observation %d", ErrInvalid, was.Base, r, got)
		}
		out.Pairs[h], inv[r] = r, h
	}
	for h, t := range add.RestoredAt {
		if got, ok := out.RestoredAt[h]; ok && !got.Equal(t) {
			return Epoch{}, fmt.Errorf("%w: epoch %d already has another restore of history observation %d", ErrInvalid, was.Base, h)
		}
		out.RestoredAt[h] = t
	}
	return out, out.validate()
}

// renumbered — 번호를 옮긴 이력. Ledger와, 밑의 것이 가졌으면 History · 노드 목록도 낸다.
type renumbered struct {
	l   Ledger
	e   Epoch
	inv map[int64]int64 // 기록 번호 → 이력 번호(복원한 관측)
}

func newRenumbered(l Ledger, e Epoch) *renumbered {
	r := &renumbered{l: l, e: e, inv: map[int64]int64{}}
	for h, rec := range e.Pairs {
		r.inv[rec] = h
	}
	return r
}

// rec — 이력 번호를 기록 번호로.
func (r *renumbered) rec(h int64) int64 {
	if h == 0 {
		return 0
	}
	if x, ok := r.e.Pairs[h]; ok {
		return x
	}
	return h + r.e.Base
}

// hist — 기록 번호를 이력 번호로. 이 이력에 없는 번호(복원하지 않은 옛 번호)면 0이다.
func (r *renumbered) hist(rec int64) int64 {
	if h, ok := r.inv[rec]; ok {
		return h
	}
	if h := rec - r.e.Base; h > 0 {
		if _, restored := r.e.Pairs[h]; !restored {
			return h
		}
	}
	return 0
}

func (r *renumbered) epoch() *Epoch { return &r.e }

func (r *renumbered) obs(o history.Observation) history.Observation {
	o.Seq, o.ReprocessOf = r.rec(o.Seq), r.rec(o.ReprocessOf)
	return o
}

func (r *renumbered) Org() org.ID { return r.l.Org() }

func (r *renumbered) Observations(node string) ([]history.Observation, error) {
	list, err := r.l.Observations(node)
	out := make([]history.Observation, 0, len(list))
	for _, o := range list {
		out = append(out, r.obs(o))
	}
	slices.SortFunc(out, func(a, b history.Observation) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, err
}

func (r *renumbered) Observation(rec int64) (*history.Observation, error) {
	h := r.hist(rec)
	if h == 0 {
		return nil, nil
	}
	o, err := r.l.Observation(h)
	if o == nil || err != nil {
		return nil, err
	}
	x := r.obs(*o)
	return &x, nil
}

func (r *renumbered) ObservationSources(rec int64) ([]history.SourceResult, error) {
	h := r.hist(rec)
	if h == 0 {
		return nil, nil
	}
	return r.l.ObservationSources(h)
}

func (r *renumbered) ObservationAttempts(rec int64) ([]history.LoadAttempt, error) {
	h := r.hist(rec)
	if h == 0 {
		return nil, nil
	}
	list, err := r.l.ObservationAttempts(h)
	for i := range list {
		list[i].ObservationSeq = r.rec(list[i].ObservationSeq)
	}
	return list, err
}

// StoredFingerprints — 스냅샷 id는 번호와 무관하다.
func (r *renumbered) StoredFingerprints(id string) (string, string, bool, error) {
	return r.l.StoredFingerprints(id)
}

func (r *renumbered) SourceResult(rule, hash string) (*history.SourceResult, error) {
	return r.l.SourceResult(rule, hash)
}

func (r *renumbered) ByID(id string) (*history.Snapshot, error) { return r.l.ByID(id) }

// renumberedHistory — History를 옮긴 것.
type renumberedHistory struct{ *renumbered }

func (r renumberedHistory) RetentionEvents(node string) ([]history.RetentionEvent, error) {
	return r.l.(History).RetentionEvents(node)
}

// renumberedNodes — 노드 목록도 내는 History를 옮긴 것(보고서의 대상 고르기).
type renumberedNodes struct{ renumberedHistory }

func (r renumberedNodes) Nodes() ([]string, error) {
	return r.l.(interface{ Nodes() ([]string, error) }).Nodes()
}

// epochFor — 이력 l에 맞는 복원 기록. 없으면 nil이다. 조회가 실패하면 오류다. Base가 큰 것부터 본다.
func epochFor(l Ledger, rows *Rows) (*Epoch, error) {
	eps := slices.Clone(rows.Epochs)
	slices.SortFunc(eps, func(a, b Epoch) int { return cmp.Compare(b.Base, a.Base) })
	m := newEpochMatcher(l, rows)
	for _, e := range eps {
		ok, err := m.matches(e)
		if err != nil {
			return nil, err
		}
		if ok {
			return &e, nil
		}
	}
	return nil, nil
}

// epochMatcher — 복원 기록이 이 이력의 것인지 본다.
//
// 상류의 복원 기록(history.ObservationRestorer.RestoreState)으로 본다. 그 기록은 보존 정리가 관측을 지워도 남으므로(Pruned),
// 복원한 관측을 모두 정리한 뒤에도 같은 답을 낸다. 짝마다 그 이력 번호의 복원 기록이 있고, 원래 번호와 관측 키가 기록 저장소의
// 보존 관측과 같아야 한다. 하나라도 없거나 다르면 이 이력의 복원이 아니다(다른 빈 이력으로 다시 복원한 경우도 여기서 갈린다).
//
// 복원 기록을 내지 않는 이력이면 남아 있는 관측의 원래 번호로 본다. 그때는 복원한 관측이 하나는 남아 있어야 한다.
type epochMatcher struct {
	l      Ledger
	r      history.ObservationRestorer
	kept   map[int64]PreservedObservation
	states map[string]map[int64]history.RestoreRecord
}

func newEpochMatcher(l Ledger, rows *Rows) *epochMatcher {
	m := &epochMatcher{l: l, kept: map[int64]PreservedObservation{}, states: map[string]map[int64]history.RestoreRecord{}}
	m.r, _ = l.(history.ObservationRestorer)
	for _, o := range rows.Observations {
		m.kept[o.Seq] = o
	}
	return m
}

func (m *epochMatcher) state(node string) (map[int64]history.RestoreRecord, error) {
	if st, ok := m.states[node]; ok {
		return st, nil
	}
	rs, err := m.r.RestoreState(node)
	if err != nil {
		return nil, err
	}
	st := map[int64]history.RestoreRecord{}
	for _, x := range rs.Records {
		st[x.ObservationSeq] = x
	}
	m.states[node] = st
	return st, nil
}

func (m *epochMatcher) matches(e Epoch) (bool, error) {
	if len(e.Pairs) == 0 {
		return false, nil
	}
	if m.r == nil {
		return m.byObservations(e)
	}
	for _, h := range slices.Sorted(maps.Keys(e.Pairs)) {
		po, ok := m.kept[e.Pairs[h]]
		if !ok {
			return false, nil
		}
		st, err := m.state(po.NodeID)
		if err != nil {
			return false, err
		}
		x, ok := st[h]
		if !ok || x.OriginalSeq != po.Seq || x.ObservationKey != po.ObservationKey {
			return false, nil
		}
		if at, ok := e.RestoredAt[h]; ok && !at.Equal(us(x.RestoredAt)) {
			return false, nil // 같은 내용을 다른 이력에 복원했다
		}
	}
	return true, nil
}

func (m *epochMatcher) byObservations(e Epoch) (bool, error) {
	matched := 0
	for _, h := range slices.Sorted(maps.Keys(e.Pairs)) {
		o, err := m.l.Observation(h)
		if err != nil {
			return false, err
		}
		if o == nil {
			continue // 복원 뒤 정리됐다
		}
		if o.OriginalSeq != e.Pairs[h] {
			return false, nil
		}
		matched++
	}
	return matched > 0, nil
}

// bindLedger — 기록 rows의 복원 기록으로 번호를 옮긴 이력. 맞는 복원 기록이 없으면 l 그대로이고 ep는 nil이다. 조회가 실패하면
// ErrQueryFailed, 앞선 복원 이력이면 [ErrHistoryMismatch]([MismatchSuperseded])다.
func bindLedger(l Ledger, rows *Rows) (Ledger, *Epoch, error) {
	if b, ok := l.(interface{ epoch() *Epoch }); ok {
		return l, b.epoch(), nil // 이미 옮겼다
	}
	ep, err := latestEpochFor(l, rows)
	if err != nil || ep == nil {
		return l, nil, err
	}
	return newRenumbered(l, *ep), ep, nil
}

// latestEpochFor — [epochFor]에 「가장 최근 복원이어야 한다」를 더한 것. 이력을 다시 잃고 또 복원하면 앞선 복원 이력은 더 쓰지 않는다:
// 두 이력의 새 적재는 Base가 달라도 같은 기록 번호가 될 수 있다(앞 이력의 4 + Base 3과 뒤 이력의 3 + Base 4). 앞선 이력에서
// 흡수하면 뒤 이력의 기록과 섞이고, 뒤 이력에서는 그 기록이 정리로 사라진 관측처럼 보인다.
//
// 복원 기록이 하나라도 있으면 가장 최근 복원과 맞는 이력만 쓴다. 맞는 복원 기록이 없는 이력(복원하기 전의 원래 이력, 또는 아직
// 복원하지 않은 다른 이력)도 같은 까닭으로 막는다: 원래 이력의 새 적재는 복원 이력의 새 적재와 같은 기록 번호가 될 수 있다. 새로
// 복원할 이력은 [Restorer.Restore]가 따로 판단한다([restoreEpochFor]).
func latestEpochFor(l Ledger, rows *Rows) (*Epoch, error) {
	ep, err := restoreEpochFor(l, rows)
	if err != nil {
		return nil, err
	}
	if ep == nil && len(rows.Epochs) > 0 {
		return nil, &HistoryMismatchError{Org: l.Org(), Field: MismatchSuperseded, LatestBase: latestBase(rows)}
	}
	return ep, nil
}

// restoreEpochFor — 복원이 이어 쓸 복원 기록. 맞는 것이 없으면 nil이다(새로 복원할 이력). 맞는 것이 가장 최근 복원이 아니면
// 앞선 복원 이력이라 [MismatchSuperseded]다.
func restoreEpochFor(l Ledger, rows *Rows) (*Epoch, error) {
	ep, err := epochFor(l, rows)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrQueryFailed, err)
	}
	if ep != nil && ep.Base != latestBase(rows) {
		return nil, &HistoryMismatchError{Org: l.Org(), Field: MismatchSuperseded, RestoreBase: ep.Base, LatestBase: latestBase(rows)}
	}
	return ep, nil
}

func latestBase(rows *Rows) int64 {
	var b int64
	for _, e := range rows.Epochs {
		b = max(b, e.Base)
	}
	return b
}

// bindHistory — [bindLedger]의 History판. 노드 목록을 내는 이력이면 옮긴 것도 낸다.
func bindHistory(h History, rows *Rows) (History, *Epoch, error) {
	if b, ok := h.(interface{ epoch() *Epoch }); ok {
		return h, b.epoch(), nil
	}
	l, ep, err := bindLedger(h, rows)
	if err != nil || ep == nil {
		return h, ep, err
	}
	rh := renumberedHistory{l.(*renumbered)}
	if _, ok := h.(interface{ Nodes() ([]string, error) }); ok {
		return renumberedNodes{rh}, ep, nil
	}
	return rh, ep, nil
}

// expectedIn — 복원 기록 ep로 옮긴 이력에 기록 번호 seq의 관측이 있어야 하는가. 복원하지 않은 옛 번호(복원에서 뺀 관측)는 없어도
// 된다. ep가 없으면 모두 있어야 한다.
func expectedIn(ep *Epoch, seq int64) bool {
	if ep == nil || seq >= ep.Base {
		return true
	}
	for _, r := range ep.Pairs {
		if r == seq {
			return true
		}
	}
	return false
}

// RecordNumbers — [WorkFolder]가 낸 관측 번호(이력 번호)를 기록 번호로 옮긴다. 복원한 이력(이슈 #9)에서는 두 번호가 다르다.
// 흡수 · 반영 제외 · 머지는 기록 번호를 쓰므로, 작업 폴더의 번호를 그쪽에 넘기기 전에 부른다. 복원하지 않은 이력이면 바꾸지 않는다.
func RecordNumbers(ctx context.Context, s Store, l Ledger, nodes []WorkNode) error {
	rows, err := s.Rows(ctx)
	if err != nil {
		return err
	}
	ep, err := latestEpochFor(l, rows)
	if err != nil || ep == nil {
		return err
	}
	r := newRenumbered(l, *ep)
	for i := range nodes {
		nodes[i].ObservationSeq = r.rec(nodes[i].ObservationSeq)
	}
	return nil
}
