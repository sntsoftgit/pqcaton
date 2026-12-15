// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"errors"
	"fmt"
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
//   - 관측 키가 없는 옛 관측은 흡수 때 남긴 스냅샷 지문을 지금 스냅샷의 지문과 견준다.
//   - 이력에 없는 번호와 읽을 수 없는 스냅샷은 불일치가 아니다. 보존 정리와 구별할 수 없다. 그래서 **번호가 겹치지 않는 교체는
//     여기서 알아내지 못한다.**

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
)

// HistoryMismatchError — 이력과 맞지 않은 기록 하나. 여럿이면 번호가 가장 작은 것이다. [ErrHistoryMismatch]로 가린다.
type HistoryMismatchError struct {
	Org          org.ID
	Seq          int64  // 관측 번호
	RecordedNode string // 기록이 말하는 노드
	HistoryNode  string // 지금 이력에서 그 번호의 노드
	Record       MismatchRecord
	Field        MismatchField
}

func (e *HistoryMismatchError) Error() string {
	return fmt.Sprintf("%v: in organization %s, observation %d is recorded for node %s (%s), but in this history it is another observation, "+
		"of node %s (the %s differs). Check that PQCOTA_DSN and PQCATON_DSN point to the databases used together before",
		ErrHistoryMismatch, e.Org, e.Seq, e.RecordedNode, e.Record, e.HistoryNode, e.Field)
}

func (e *HistoryMismatchError) Unwrap() error { return ErrHistoryMismatch }

// identity — 관측 하나를 가리는 값. digest는 옛 관측에만 있고, 비면 견주지 않는다.
type identity struct{ node, key, processing, ruleset, digest string }

func (a *Absorption) identity() identity {
	return identity{a.NodeID, a.ObservationKey, a.ProcessingKey, a.Ruleset, a.SnapshotDigest}
}

func (x *AbsorbExclusion) identity() identity {
	return identity{x.NodeID, x.ObservationKey, x.ObservedProcessingKey, x.ObservedRuleset, ""}
}

func observationIdentity(o history.Observation, digest string) identity {
	return identity{o.NodeID, o.ObservationKey, o.ProcessingKey, o.RulesetVersion, digest}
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
	for i := range r.Absorptions {
		a := &r.Absorptions[i]
		out = append(out, recorded{a.Seq, MismatchAbsorption, a.identity()})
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
// 그 기록은 대상 노드의 것이 아닐 수 있다. digest는 옛 관측의 지금 스냅샷 지문이고, 읽을 수 없으면 빈 값이다.
func matchRecords(o org.ID, all *Rows, obs map[int64]history.Observation, digest func(history.Observation) (string, error)) error {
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
		if now.digest, err = digest(cur); err != nil {
			return err
		}
		if err := mismatch(o, r.seq, r.kind, r.id, now); err != nil {
			return err
		}
	}
	return nil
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
		err = checkNodes(store.Org(), l, all, nodes)
		if errors.Is(err, errChanged) {
			continue
		}
		return err
	}
	return fmt.Errorf("%w (%d attempts)", ErrHistoryChanged, ReadAttempts)
}

func checkNodes(o org.ID, l Ledger, all *Rows, nodes []string) error {
	obs := map[int64]history.Observation{}
	for _, n := range nodes {
		list, err := l.Observations(n)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		for _, x := range list {
			obs[x.Seq] = x
		}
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
	return matchRecords(o, all, obs, func(x history.Observation) (string, error) { return snapshotDigest(l, x) })
}

// snapshotDigest — 관측의 지금 스냅샷 지문. 정리되어 없으면 빈 값.
func snapshotDigest(l Ledger, o history.Observation) (string, error) {
	snap, err := l.ByID(o.SnapshotID)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrQueryFailed, err)
	}
	if snap == nil {
		return "", nil
	}
	return history.ContentHashV1(snap), nil
}
