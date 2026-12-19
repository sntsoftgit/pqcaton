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
//   - 그 밖의 관측(복원 뒤 보통 적재): 이력 번호 + [Epoch.Base]. Base는 복원을 시작할 때 기록이 가리키던 가장 큰 번호 + 1이라
//     원래 번호와 겹치지 않는다.
//
// 어느 이력이 복원한 그 이력인지는 짝으로 본다. 짝의 이력 번호를 읽어 그 관측의 OriginalSeq가 짝의 기록 번호와 같아야 하고, 하나도
// 어긋나지 않으며, 맞는 것이 하나 이상이어야 한다. 맞는 복원 기록이 없으면(원래 이력이거나 복원하지 않은 이력) 번호를 옮기지 않는다.
// 복원 기록이 여럿이면 Base가 큰 것부터 본다(다시 잃어 또 복원한 경우).

// Epoch — 복원 한 번의 번호 짝. 기록 저장소에 남는다(pqcaton_merge_epoch_pairs).
type Epoch struct {
	Base      int64
	Pairs     map[int64]int64 // 복원한 관측: 이력 번호 → 기록 번호
	CreatedAt time.Time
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
	return nil
}

func cloneEpoch(e Epoch) Epoch {
	e.Pairs = maps.Clone(e.Pairs)
	if e.Pairs == nil {
		e.Pairs = map[int64]int64{}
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

// epochFor — 이력 l에 맞는 복원 기록. 없으면 nil이다. 조회가 실패하면 오류다.
func epochFor(l Ledger, rows *Rows) (*Epoch, error) {
	eps := slices.Clone(rows.Epochs)
	slices.SortFunc(eps, func(a, b Epoch) int { return cmp.Compare(b.Base, a.Base) })
	for _, e := range eps {
		ok, err := epochMatches(l, e)
		if err != nil {
			return nil, err
		}
		if ok {
			return &e, nil
		}
	}
	return nil, nil
}

func epochMatches(l Ledger, e Epoch) (bool, error) {
	matched := 0
	for _, h := range slices.Sorted(maps.Keys(e.Pairs)) {
		o, err := l.Observation(h)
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

// bindLedger — 기록 rows의 복원 기록으로 번호를 옮긴 이력. 맞는 복원 기록이 없으면 l 그대로이고 ep는 nil이다.
func bindLedger(l Ledger, rows *Rows) (Ledger, *Epoch, error) {
	if b, ok := l.(interface{ epoch() *Epoch }); ok {
		return l, b.epoch(), nil // 이미 옮겼다
	}
	ep, err := epochFor(l, rows)
	if err != nil || ep == nil {
		return l, nil, err
	}
	return newRenumbered(l, *ep), ep, nil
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
	ep, err := epochFor(l, rows)
	if err != nil {
		return queryFailed(err)
	}
	if ep == nil {
		return nil
	}
	r := newRenumbered(l, *ep)
	for i := range nodes {
		nodes[i].ObservationSeq = r.rec(nodes[i].ObservationSeq)
	}
	return nil
}
