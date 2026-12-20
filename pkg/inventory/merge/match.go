// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// 기록 저장소와 상류 이력이 같은 짝인가(이슈 #8). 흡수 기록과 반영 제외는 관측을 번호로 가리키는데, 이력 데이터베이스를 새로
// 만들면 번호가 1부터 다시 매겨진다. 번호만 견주면 흡수한 적 없는 관측을 흡수했다고 센다. 그래서 같은 번호의 관측이 **기록할 때의
// 그 관측인지**를 먼저 본다. 이 검사는 「이미 흡수됨」 · 「이미 제외됨」 판단보다 앞선다.
//
//   - 상류는 적재한 관측의 노드 · 관측 키 · 처리 조건 · 규칙 판을 고치지 않는다. 하나라도 다르면 다른 관측이다.
//   - 관측 키가 없는 옛 관측은 흡수 때 남긴 스냅샷 지문을 지금 스냅샷의 지문과 견준다. 흡수 때 이력이 저장한 v2를 보존했으면
//     v2도 견준다(v0.41.0): v1은 JCA 칸만 다른 스냅샷을 가르지 못한다. 지금 쪽 v2는 스냅샷 내용으로 계산한다. v2를 보존하지 않은
//     기록(v0.41.0 전, 또는 v2가 없던 스냅샷)은 v1만 견준다.
//   - 이력에 없는 번호와 읽을 수 없는 스냅샷은 불일치가 아니다. 보존 정리와 구별할 수 없다.
//   - 다만 **노드의 최신 번호는 정리로 줄지 않는다**(상류의 최신 불가침: 가장 최근 관측이 가리키는 스냅샷은 지우지 않는다). 그래서 기록이
//     가리키는 노드의 가장 큰 번호가 이력의 그 노드 가장 큰 번호보다 크면, 이력이 기록보다 뒤처진 것이다(백업에서 되돌린 이력 등, 이슈 #9).
//     번호가 겹치지 않는 교체 가운데 이것만 알아낸다. 기록을 이력보다 먼저 읽어야 한다: 거꾸로 읽으면 그 사이의 흡수를 뒤처짐으로 본다.

// ErrHistoryMismatch — 기록 저장소의 번호가 지금 이력에서는 다른 관측의 것이다. 결과를 내지 않았고 아무것도 쓰지 않았다.
// 어느 관측인지는 errors.As로 [HistoryMismatchError]를 꺼내 본다.
var ErrHistoryMismatch = errors.New("the pqcaton record store and the pqcota history do not belong together")

// MismatchRecord — 이력과 맞지 않은 기록의 종류.
type MismatchRecord string

const (
	MismatchAbsorption MismatchRecord = "absorption"
	MismatchExclusion  MismatchRecord = "absorb-exclusion"
)

// MismatchField — 처음 어긋난 식별 값.
type MismatchField string

const (
	MismatchNode           MismatchField = "node"
	MismatchObservationKey MismatchField = "observation-key"
	MismatchProcessingKey  MismatchField = "processing-key"
	MismatchRuleset        MismatchField = "ruleset"
	MismatchSnapshot       MismatchField = "snapshot"
	// MismatchBehind — 번호가 이력에 없는데, 그 노드에 관해 이력이 가진 가장 큰 번호보다 크다. 이력이 기록보다 뒤처졌다.
	MismatchBehind MismatchField = "history-behind"
	// MismatchSuperseded — 기록 저장소를 다른 이력에 복원했고, 이 이력은 가장 최근에 복원한 이력이 아니다(이슈 #9). 앞선 복원 이력이거나
	// (RestoreBase가 그 복원), 복원하기 전의 원래 이력이다(RestoreBase 0). 새 흡수 · 반영 제외는 가장 최근에 복원한 이력에만 한다.
	// 다른 이력의 새 적재는 그 이력의 번호와 겹칠 수 있다.
	MismatchSuperseded MismatchField = "superseded-restore"
)

// HistoryMismatchError — 이력과 맞지 않은 기록 하나. 여럿이면 번호가 가장 작은 것이다. [ErrHistoryMismatch]로 가린다.
type HistoryMismatchError struct {
	Org          org.ID
	Seq          int64  // 관측 번호
	RecordedNode string // 기록이 말하는 노드
	HistoryNode  string // 지금 이력에서 그 번호의 노드
	Record       MismatchRecord
	Field        MismatchField
	// HistoryLatest — Field가 [MismatchBehind]일 때, 이력이 그 노드에 관해 가진 가장 큰 관측 번호(없으면 0).
	HistoryLatest int64
	// RestoreBase · LatestBase — Field가 [MismatchSuperseded]일 때, 이 이력의 복원과 가장 최근 복원의 Base.
	RestoreBase, LatestBase int64
}

func (e *HistoryMismatchError) Error() string {
	if e.Field == MismatchSuperseded && e.RestoreBase == 0 {
		return fmt.Sprintf("%v: in organization %s, the record store was restored into another history (restore %d), and this history "+
			"is not that one (the history before the restore, or another one). Use the history restored last; check that PQCOTA_DSN points to it",
			ErrHistoryMismatch, e.Org, e.LatestBase)
	}
	if e.Field == MismatchSuperseded {
		return fmt.Sprintf("%v: in organization %s, this history was restored from the record store (restore %d), but a later restore "+
			"into another history (restore %d) replaced it. Use the history restored last; check that PQCOTA_DSN points to it",
			ErrHistoryMismatch, e.Org, e.RestoreBase, e.LatestBase)
	}
	if e.Field == MismatchBehind {
		return fmt.Sprintf("%v: in organization %s, observation %d of node %s is recorded (%s), but this history has no observation "+
			"of that node after %d - the history is behind the record store (restored from an older backup, or another database). "+
			"Check that PQCOTA_DSN and PQCATON_DSN point to the databases used together before",
			ErrHistoryMismatch, e.Org, e.Seq, e.RecordedNode, e.Record, e.HistoryLatest)
	}
	return fmt.Sprintf("%v: in organization %s, observation %d is recorded for node %s (%s), but in this history it is another observation, "+
		"of node %s (the %s differs). Check that PQCOTA_DSN and PQCATON_DSN point to the databases used together before",
		ErrHistoryMismatch, e.Org, e.Seq, e.RecordedNode, e.Record, e.HistoryNode, e.Field)
}

func (e *HistoryMismatchError) Unwrap() error { return ErrHistoryMismatch }

// identity — 관측 하나를 가리는 값. digest · digestV2는 옛 관측에만 있고, 어느 한쪽이 비면 그 지문은 견주지 않는다.
type identity struct{ node, key, processing, ruleset, digest, digestV2 string }

func (a *Absorption) identity() identity {
	return identity{a.NodeID, a.ObservationKey, a.ProcessingKey, a.Ruleset, a.SnapshotDigest, ""}
}

// identity — 흡수하려는 관측의 값. 보존 자료가 있으면 이력이 저장한 v2를 함께 싣는다.
func (in *AbsorbInput) identity() identity {
	id := in.Absorption.identity()
	if in.Preserved != nil {
		id.digestV2 = in.Preserved.Observation.SnapshotDigestV2
	}
	return id
}

func (x *AbsorbExclusion) identity() identity {
	return identity{x.NodeID, x.ObservationKey, x.ObservedProcessingKey, x.ObservedRuleset, "", ""}
}

func observationIdentity(o history.Observation, digest string) identity {
	return identity{o.NodeID, o.ObservationKey, o.ProcessingKey, o.RulesetVersion, digest, ""}
}

// mismatch — 기록 was와 지금의 관측 now가 같은 관측이 아니면 오류.
func mismatch(o org.ID, seq int64, kind MismatchRecord, was, now identity) error {
	var f MismatchField
	switch {
	case was.node != now.node:
		f = MismatchNode
	case was.key != now.key:
		f = MismatchObservationKey
	case was.processing != now.processing:
		f = MismatchProcessingKey
	case was.ruleset != now.ruleset:
		f = MismatchRuleset
	case was.key == "" && was.digest != "" && now.digest != "" && was.digest != now.digest:
		f = MismatchSnapshot
	case was.key == "" && was.digestV2 != "" && now.digestV2 != "" && was.digestV2 != now.digestV2:
		f = MismatchSnapshot
	default:
		return nil
	}
	return &HistoryMismatchError{Org: o, Seq: seq, RecordedNode: was.node, HistoryNode: now.node, Record: kind, Field: f}
}

type recorded struct {
	seq  int64
	kind MismatchRecord
	id   identity
}

// recordedIn — 관측을 가리키는 기록: 흡수와 유효한 반영 제외. 번호 순이다.
func recordedIn(r *Rows) []recorded {
	var out []recorded
	v2 := map[int64]string{}
	for _, po := range r.Observations {
		v2[po.Seq] = po.SnapshotDigestV2
	}
	for i := range r.Absorptions {
		a := &r.Absorptions[i]
		id := a.identity()
		id.digestV2 = v2[a.Seq] // 보존한 v2(없으면 빈 값: v1만 견준다)
		out = append(out, recorded{a.Seq, MismatchAbsorption, id})
	}
	for _, x := range effectiveExclusions(r) {
		out = append(out, recorded{x.ObservationSeq, MismatchExclusion, x.identity()})
	}
	slices.SortFunc(out, func(a, b recorded) int { return int(a.seq - b.seq) })
	return out
}

// matchSeq — 관측 seq를 가리키는 기록이 있으면 now와 견준다.
func matchSeq(o org.ID, r *Rows, seq int64, now identity) error {
	for _, x := range recordedIn(r) {
		if x.seq == seq {
			if err := mismatch(o, seq, x.kind, x.id, now); err != nil {
				return err
			}
		}
	}
	return nil
}

// movedObservations — 노드 nodes의 기록이 가리키는데 그 노드들의 관측 목록(obs)에 없는 번호를 이력에서 번호로 찾는다. 있으면 다른
// 노드의 관측이다. 없는 번호는 정리된 것으로 보고 넣지 않는다.
func movedObservations(l Ledger, all *Rows, nodes []string, obs map[int64]history.Observation) (map[int64]history.Observation, error) {
	moved := map[int64]history.Observation{}
	for _, r := range recordedIn(all) {
		if _, ok := obs[r.seq]; ok || !slices.Contains(nodes, r.id.node) {
			continue
		}
		o, err := l.Observation(r.seq)
		if err != nil {
			return nil, err
		}
		if o == nil {
			continue
		}
		moved[r.seq] = *o
	}
	return moved, nil
}

// sameObservations — 번호로 찾은 관측이 다시 읽어도 그대로인가.
func sameObservations(l Ledger, moved map[int64]history.Observation) error {
	for seq, was := range moved {
		now, err := l.Observation(seq)
		if err != nil {
			return err
		}
		if now == nil || !reflect.DeepEqual(*now, was) {
			return errChanged
		}
	}
	return nil
}

// matchRecords — 조직의 기록 전부(all)를 읽은 관측과 견준다. all은 노드로 거르지 않은 것이어야 한다: 번호가 다른 노드의 것이 되면
// 그 기록은 대상 노드의 것이 아닐 수 있다. digest는 옛 관측의 지금 스냅샷 지문(v1과 내용으로 계산한 v2)이고, 읽을 수 없으면 빈 값이다.
func matchRecords(o org.ID, all *Rows, obs map[int64]history.Observation, digest func(history.Observation) (string, string, error)) error {
	for _, r := range recordedIn(all) {
		cur, ok := obs[r.seq]
		if !ok {
			continue
		}
		// 식별 값부터 견준다. 노드가 다른 관측의 스냅샷은 읽을 까닭이 없고, 대상 노드 밖의 것이라 읽어 두지도 않았다.
		now := observationIdentity(cur, "")
		if err := mismatch(o, r.seq, r.kind, r.id, now); err != nil {
			return err
		}
		if !isLegacy(cur) || r.id.digest == "" {
			continue
		}
		var err error
		if now.digest, now.digestV2, err = digest(cur); err != nil {
			return err
		}
		if err := mismatch(o, r.seq, r.kind, r.id, now); err != nil {
			return err
		}
	}
	return nil
}

// checkBehind — 노드마다, 기록(흡수와 유효한 반영 제외)이 가리키는 가장 큰 번호가 이력의 그 노드 가장 큰 번호(latest, 없으면 0)보다
// 크면 [MismatchBehind]다. 노드 이름이 같은 짝이면 다른 검사가 먼저 잡으므로, 이것은 이력에 없는 번호만 본다. 여러 노드가 걸리면 이름 순
// 첫 노드다.
//
// 복원한 이력이면(ep) 복원에서 뺀 옛 번호는 없는 것이 맞으므로 보지 않는다.
func checkBehind(o org.ID, all *Rows, nodes []string, latest map[string]int64, ep *Epoch) error {
	top := map[string]recorded{}
	for _, r := range recordedIn(all) {
		if slices.Contains(nodes, r.id.node) && expectedIn(ep, r.seq) && r.seq > top[r.id.node].seq {
			top[r.id.node] = r
		}
	}
	for _, n := range slices.Sorted(maps.Keys(top)) {
		if r := top[n]; r.seq > latest[n] {
			return &HistoryMismatchError{Org: o, Seq: r.seq, RecordedNode: n, Record: r.kind, Field: MismatchBehind, HistoryLatest: latest[n]}
		}
	}
	return nil
}

// latestOf — 관측 목록의 가장 큰 번호.
func latestOf(list []history.Observation) int64 {
	var m int64
	for _, x := range list {
		m = max(m, x.Seq)
	}
	return m
}

// CheckHistory — 노드 nodes(관측 쪽 이름)에 관한 기록이 지금 이력의 관측을 가리키는가. 아니면 [ErrHistoryMismatch]다. 아무것도 쓰지
// 않는다. [Build] · [Absorber.AbsorbNode] · [Excluder]는 스스로 확인한다. 여러 노드를 차례로 흡수하기 전에, 앞 노드만 쓰고 멈추지
// 않으려면 이 함수로 한 번에 먼저 본다.
func CheckHistory(ctx context.Context, store Store, l Ledger, nodes []string) error {
	if h, s := l.Org(), store.Org(); h != s {
		return fmt.Errorf("%w (history: %s, merge store: %s)", ErrOrgMismatch, h, s)
	}
	for range ReadAttempts {
		all, err := store.Rows(ctx)
		if err != nil {
			return err
		}
		bl, ep, err := bindLedger(l, all)
		if err != nil {
			return err
		}
		err = checkNodes(store.Org(), bl, all, nodes, ep)
		if errors.Is(err, errChanged) {
			continue
		}
		return err
	}
	return fmt.Errorf("%w (%d attempts)", ErrHistoryChanged, ReadAttempts)
}

func checkNodes(o org.ID, l Ledger, all *Rows, nodes []string, ep *Epoch) error {
	obs := map[int64]history.Observation{}
	latest := map[string]int64{}
	for _, n := range nodes {
		list, err := l.Observations(n)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		for _, x := range list {
			obs[x.Seq] = x
		}
		latest[n] = latestOf(list)
	}
	moved, err := movedObservations(l, all, nodes, obs)
	if err == nil {
		err = sameObservations(l, moved)
	}
	if errors.Is(err, errChanged) {
		return err
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrQueryFailed, err)
	}
	for seq, x := range moved {
		obs[seq] = x
	}
	if err := matchRecords(o, all, obs, func(x history.Observation) (string, string, error) { return snapshotDigest(l, x) }); err != nil {
		return err
	}
	return checkBehind(o, all, nodes, latest, ep)
}

// snapshotDigest — 관측의 지금 스냅샷 지문. 정리되어 없으면 빈 값.
func snapshotDigest(l Ledger, o history.Observation) (string, string, error) {
	snap, err := l.ByID(o.SnapshotID)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrQueryFailed, err)
	}
	if snap == nil {
		return "", "", nil
	}
	return history.ContentHashV1(snap), history.ContentHashV2(snap), nil
}
