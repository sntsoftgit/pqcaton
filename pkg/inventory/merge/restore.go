// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// 기록 저장소에서 pqcota 이력을 복원한다(이슈 #9 요구 6, 상류 v0.28.0의 history.ObservationRestorer).
//
// 보존한 관측을 노드마다 원래 번호 순서로 상류의 복원 경로에 넘긴다. 상류는 받은 관측 키 · 원천 · 스냅샷을 검증해 그대로 쓰고
// 관측 번호만 새로 매긴다. 새 번호와 원래 번호의 짝은 기록 저장소에 남겨([Epoch]) 그 뒤 머지 · 흡수 · 대조가 기록 번호로 읽는다.
// 같은 복원을 다시 돌리면 이미 복원한 관측은 상류가 AlreadyPresent로 돌려주므로 이어서 진행한다.
//
// 복원에서 빼는 관측과 까닭(복원 결과에 모두 나온다):
//   - legacy: 출처 없이 적재된 옛 관측. 복원할 원천이 없다. 기록 저장소에서만 조회한다.
//   - not-preserved: 보존 자료 없이 흡수한 기록(v0.40.0 전의 흡수). 원문이 기록 저장소에 없다.
//   - return-basis-unknown: 되돌림 관측인데 키를 만든 근거(앞 관측)를 보존하지 못했다. 원래 키를 검증할 수 없다.
//   - incomplete: 보존 자료 가운데 원천 원문 · 스냅샷 · 적재 시도가 빠졌다.
//   - excluded: 반영에서 제외한 관측. 흡수하지 않았으므로 보존 자료가 없다.

// Skip 까닭.
const (
	SkipLegacy       = "legacy"
	SkipNotPreserved = "not-preserved"
	SkipReturnBasis  = "return-basis-unknown"
	SkipIncomplete   = "incomplete"
	SkipExcluded     = "excluded"
)

// RestoreTarget — 복원할 수 있는 이력: 조회와 상류의 복원 경로.
type RestoreTarget interface {
	History
	history.ObservationRestorer
}

// Restorer — 기록 저장소 Store의 보존 자료로 Target 이력을 채운다.
type Restorer struct {
	Store  Store
	Target RestoreTarget
	// AllowBeforeRetention — Target의 정리 경계보다 오래된 관측도 복원한다(상류 RestoreInput.AllowBeforeRetention).
	AllowBeforeRetention bool
	// DryRun — 복원할 것과 뺄 것만 센다. 이력에도 기록 저장소에도 쓰지 않는다. Restored의 HistorySeq는 0이다.
	DryRun bool
}

// RestoredObservation — 복원한(또는 이미 복원돼 있던) 관측 하나.
type RestoredObservation struct {
	NodeID         string
	Seq            int64 // 기록 번호(원래 번호)
	HistorySeq     int64 // 복원한 이력의 번호
	ObservationKey string
	AlreadyPresent bool
}

// SkippedObservation — 복원에서 뺀 관측과 그 까닭.
type SkippedObservation struct {
	NodeID string
	Seq    int64
	Reason string // Skip*
}

// RestoreResult — 복원 결과. Verified는 복원 뒤 확인([Restorer.Verify])이 모두 맞았는가다.
type RestoreResult struct {
	Base     int64
	Restored []RestoredObservation
	Skipped  []SkippedObservation
}

// ErrRestoreVerify — 복원 뒤 확인이 맞지 않았다.
var ErrRestoreVerify = errors.New("the restored history does not match the record store")

// Restore — 모든 노드를 복원한다. 상류가 거절하면(history.ErrRestoreRefused) 그 자리에서 멈추고, 그때까지의 결과와 오류를 함께
// 돌려준다. 이미 복원한 짝은 기록 저장소에 남아 있어 다시 돌리면 이어진다.
func (r *Restorer) Restore(ctx context.Context) (RestoreResult, error) {
	var res RestoreResult
	if h, s := r.Target.Org(), r.Store.Org(); h != s {
		return res, fmt.Errorf("%w (history: %s, merge store: %s)", ErrOrgMismatch, h, s)
	}
	rows, err := r.Store.Rows(ctx)
	if err != nil {
		return res, err
	}
	// 앞선 복원 이력에는 다시 복원하지 않는다(그 짝은 이미 가장 최근 복원이 아니다).
	ep, err := restoreEpochFor(r.Target, rows)
	if err != nil {
		return res, err
	}
	if ep != nil {
		res.Base = ep.Base
	} else {
		res.Base = nextBase(rows)
	}
	plan, skipped := restorePlan(rows)
	res.Skipped = skipped
	for _, po := range plan {
		in, why, err := r.input(ctx, rows, po)
		if err != nil {
			return res, err
		}
		if why != "" {
			res.Skipped = append(res.Skipped, SkippedObservation{NodeID: po.NodeID, Seq: po.Seq, Reason: why})
			continue
		}
		if r.DryRun {
			res.Restored = append(res.Restored, RestoredObservation{NodeID: po.NodeID, Seq: po.Seq, ObservationKey: po.ObservationKey})
			continue
		}
		ref, err := r.Target.RestoreObservation(in)
		if err != nil {
			return res, fmt.Errorf("restoring observation %d of node %s: %w", po.Seq, po.NodeID, err)
		}
		at, err := r.restoredAt(po.NodeID, ref.Seq)
		if err != nil {
			return res, fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		if err := r.Store.RecordEpoch(ctx, Epoch{Base: res.Base, Pairs: map[int64]int64{ref.Seq: po.Seq},
			RestoredAt: map[int64]time.Time{ref.Seq: at}}); err != nil {
			return res, err
		}
		res.Restored = append(res.Restored, RestoredObservation{NodeID: po.NodeID, Seq: po.Seq, HistorySeq: ref.Seq,
			ObservationKey: po.ObservationKey, AlreadyPresent: ref.AlreadyPresent})
	}
	slices.SortFunc(res.Skipped, func(a, b SkippedObservation) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.Seq, b.Seq))
	})
	return res, nil
}

// restoredAt — 상류가 그 관측에 남긴 복원 시각. 짝과 함께 남겨 이력을 가른다.
func (r *Restorer) restoredAt(node string, seq int64) (time.Time, error) {
	st, err := r.Target.RestoreState(node)
	if err != nil {
		return time.Time{}, err
	}
	for _, x := range st.Records {
		if x.ObservationSeq == seq {
			return us(x.RestoredAt), nil
		}
	}
	return time.Time{}, fmt.Errorf("pqcota has no restore record of observation %d of node %s", seq, node)
}

// nextBase — 새 복원의 Base: 기록이 가리키는 가장 큰 번호와 앞선 복원의 Base 가운데 큰 것 + 1. 앞선 복원의 Base는 그 자체로
// 넘는다. 그 뒤 흡수가 없어도 다른 빈 이력으로 다시 복원하면 다른 Base가 되어, 이력마다 짝이 섞이지 않는다.
func nextBase(rows *Rows) int64 {
	var top int64
	for _, a := range rows.Absorptions {
		top = max(top, a.Seq)
	}
	for _, x := range rows.AbsorbExclusions {
		top = max(top, x.ObservationSeq)
	}
	for _, e := range rows.Epochs {
		top = max(top, e.Base)
	}
	return top + 1
}

// restorePlan — 복원할 관측(노드 · 원래 번호 순)과, 계획 단계에서 빼는 관측.
func restorePlan(rows *Rows) ([]PreservedObservation, []SkippedObservation) {
	kept := map[int64]bool{}
	var plan []PreservedObservation
	var skip []SkippedObservation
	for _, o := range rows.Observations {
		kept[o.Seq] = true
		switch {
		case o.ObservationKey == "":
			skip = append(skip, SkippedObservation{NodeID: o.NodeID, Seq: o.Seq, Reason: SkipLegacy})
		case o.ReturnUnknown:
			skip = append(skip, SkippedObservation{NodeID: o.NodeID, Seq: o.Seq, Reason: SkipReturnBasis})
		default:
			plan = append(plan, o)
		}
	}
	for _, a := range rows.Absorptions {
		if !kept[a.Seq] {
			why := SkipNotPreserved
			if a.ObservationKey == "" {
				why = SkipLegacy
			}
			skip = append(skip, SkippedObservation{NodeID: a.NodeID, Seq: a.Seq, Reason: why})
		}
	}
	for _, x := range effectiveExclusions(rows) {
		skip = append(skip, SkippedObservation{NodeID: x.NodeID, Seq: x.ObservationSeq, Reason: SkipExcluded})
	}
	slices.SortFunc(plan, func(a, b PreservedObservation) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.Seq, b.Seq))
	})
	return plan, skip
}

// input — 보존 자료로 상류의 복원 입력을 만든다. 자료가 빠졌으면 까닭(SkipIncomplete)을 돌려준다.
func (r *Restorer) input(ctx context.Context, rows *Rows, po PreservedObservation) (history.RestoreInput, string, error) {
	in := history.RestoreInput{NodeID: po.NodeID, RulesetVersion: po.Ruleset, ObservationKey: po.ObservationKey,
		ProcessingKey: po.ProcessingKey, SourcesKey: po.SourcesKey, OriginalSeq: po.Seq, LoadedAt: po.LoadedAt,
		ReprocessOfKey: po.ReprocessOfKey, FromSeq: po.FromSeq, FromKey: po.FromKey, ContentHashV1: po.SnapshotDigest,
		ContentHashV2: po.SnapshotDigestV2, AllowBeforeRetention: r.AllowBeforeRetention}
	var ids []SourceID
	for _, s := range rows.AbsorbedSources {
		if s.Seq == po.Seq {
			ids = append(ids, s.Source)
		}
	}
	slices.SortFunc(ids, compareSource)
	ids = slices.Compact(ids)
	srcs, err := r.Store.PreservedSources(ctx, ids)
	if err != nil {
		return in, "", err
	}
	full := map[SourceID]history.SourceResult{}
	for _, id := range ids {
		p, ok := srcs[id]
		if !ok || p.Result == nil {
			return in, SkipIncomplete, nil
		}
		sr := history.SourceResult{HashRule: id.HashRule, Hash: id.Hash, NodeID: p.NodeID, CollectorID: p.Collector,
			CollectedAt: p.CollectedAt, StoredAt: p.StoredAt, Result: p.Result}
		full[id] = sr
		in.Sources = append(in.Sources, sr)
	}
	// 저장된 v2가 있으면 그 칸에서 읽는다: v1 칸은 v1이 같고 v2가 다른 스냅샷을 하나로 접는다. 저장된 v2는 그대로 넘긴다(없었으면
	// 빈 값: 원래 이력과 같이 「v2 없음」으로 복원한다).
	read, digest := r.Store.PreservedSnapshots, po.SnapshotDigest
	if po.SnapshotDigestV2 != "" {
		read, digest = r.Store.PreservedSnapshotsV2, po.SnapshotDigestV2
	}
	snaps, err := read(ctx, []string{digest})
	if err != nil {
		return in, "", err
	}
	if in.Snapshot = snaps[digest]; in.Snapshot == nil || len(in.Sources) == 0 || len(po.Attempts) == 0 {
		return in, SkipIncomplete, nil
	}
	for _, a := range po.Attempts {
		ra := history.RestoreAttempt{At: a.At, Outcome: a.Outcome}
		for _, s := range a.Sources {
			sr, ok := full[SourceID{HashRule: s.HashRule, Hash: s.Hash}]
			if !ok {
				return in, SkipIncomplete, nil
			}
			rs := history.ReceivedSource{SourceResult: sr}
			for _, rc := range s.Receipts {
				rs.Receipts = append(rs.Receipts, history.Receipt{Signature: rc.Signature, Verification: rc.Verification,
					VerifyMode: rc.VerifyMode, KeyFingerprint: rc.KeyFingerprint, Copies: rc.Copies})
			}
			ra.Sources = append(ra.Sources, rs)
		}
		in.Attempts = append(in.Attempts, ra)
	}
	return in, "", nil
}

// Verify — 복원 뒤 확인(이슈 #9 요구 6). 복원한 관측마다 이력에 같은 관측 키 · 같은 스냅샷 내용 지문의 관측이 있고, 노드별 관측
// 순서가 보존한 순서와 같으며, 그 노드들에 흡수하지 않은 관측이 없어야 한다. 「미반영 0건」만으로는 부족하다: 복원되지 않은 관측이
// 있어도 0건일 수 있다. 맞지 않으면 [ErrRestoreVerify]로 첫 어긋남을 알린다.
func (r *Restorer) Verify(ctx context.Context, res RestoreResult, keys Keys) error {
	rows, err := r.Store.Rows(ctx)
	if err != nil {
		return err
	}
	h, ep, err := bindHistory(r.Target, rows)
	if err != nil {
		return err
	}
	if len(res.Restored) > 0 && (ep == nil || ep.Base != res.Base) {
		return fmt.Errorf("%w: the restore record of base %d does not match this history", ErrRestoreVerify, res.Base)
	}
	preserved := map[int64]PreservedObservation{}
	for _, o := range rows.Observations {
		preserved[o.Seq] = o
	}
	byNode := map[string][]int64{}
	for _, x := range res.Restored {
		o, err := h.Observation(x.Seq)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		po := preserved[x.Seq]
		if o == nil || o.ObservationKey != po.ObservationKey || o.NodeID != po.NodeID {
			return fmt.Errorf("%w: observation %d of node %s is not in the history with key %s", ErrRestoreVerify, x.Seq, x.NodeID, po.ObservationKey)
		}
		snap, err := h.ByID(o.SnapshotID)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		if snap == nil || history.ContentHashV1(snap) != po.SnapshotDigest ||
			po.SnapshotDigestV2 != "" && history.ContentHashV2(snap) != po.SnapshotDigestV2 {
			return fmt.Errorf("%w: observation %d of node %s has another snapshot", ErrRestoreVerify, x.Seq, x.NodeID)
		}
		byNode[x.NodeID] = append(byNode[x.NodeID], x.Seq)
	}
	nodes := slices.Sorted(maps.Keys(byNode))
	for _, n := range nodes {
		list, err := h.Observations(n)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		var got []int64
		for _, o := range list {
			if slices.Contains(byNode[n], o.Seq) {
				got = append(got, o.Seq)
			}
		}
		want := slices.Clone(byNode[n])
		slices.Sort(want)
		if !slices.Equal(got, want) {
			return fmt.Errorf("%w: node %s has its observations in another order (%v, preserved %v)", ErrRestoreVerify, n, got, want)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	v, err := Build(ctx, r.Store, r.Target, nodes, keys)
	if err != nil {
		return err
	}
	if !v.Check.Checked {
		return fmt.Errorf("%w: observations not absorbed could not be checked: %w", ErrRestoreVerify, v.Check.Err)
	}
	for _, nv := range v.Upstream {
		if len(nv.Unabsorbed) > 0 {
			return fmt.Errorf("%w: node %s has observations not absorbed after the restore: %v", ErrRestoreVerify, nv.NodeID, nv.Unabsorbed)
		}
	}
	return nil
}
