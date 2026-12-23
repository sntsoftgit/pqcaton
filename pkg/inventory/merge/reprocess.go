// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"fmt"
	"slices"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// 재처리(이슈 #15 결정 3). v0.43.0까지 흡수한 관측을 보존한 원문으로 정책 없이 다시 처리해, 읽을 때의 정책을 적용할 수 있게 한다. 옛 기록은
// 고치지 않는다. 조직 하나가 장부 한 줄이고, 다시 돌리면 없는 것만 쓴다.

// ReprocessPlan — 흡수한 관측을 재처리 여부로 나눈 것. 관측 번호의 목록이고 서로 겹치지 않는다(번호 순).
type ReprocessPlan struct {
	Done []int64 // 이미 정책 없이 처리했다
	// Ready — 원천 결과의 원문이 기록 저장소에 있다. 다시 처리한다.
	Ready []int64
	// Snapshots — 출처 없는 옛 관측이고 스냅샷이 기록 저장소에 있다. 그 스냅샷을 다시 처리한다. 적재할 때 정책이 뺀 자산의 내용은 없다.
	Snapshots []int64
	// Refillable — 원문이 기록 저장소에는 없고 이력에 있다. 다시 흡수하면 채워지고 이어서 처리된다.
	Refillable []int64
	// DetectionsOnly — 원문이 없고 옛 검출 기록만 있다. 관리 여부는 옛 기록을 읽는 규칙으로 정하고, 정하지 못하면 확인할 수 없음이다.
	DetectionsOnly []int64
	// Nothing — 원문도 검출 기록도 없다. 관측한 사실만 안다. 「없음」이 아니다.
	Nothing []int64
	// RulesetDiffers — 규칙 판이 이 빌드와 다르다. 재처리의 대상이 아니다.
	RulesetDiffers []int64
	// HistoryUnchecked — 이력을 보지 않았거나 읽지 못했다. Refillable에 들 관측이 DetectionsOnly나 Nothing에 들어 있을 수 있다.
	HistoryUnchecked bool
}

// pending — 지금 다시 처리할 수 있는 관측.
func (p *ReprocessPlan) pending() []int64 {
	out := slices.Concat(p.Ready, p.Snapshots)
	slices.Sort(out)
	return out
}

// planReprocess — 기록만 보고 나눈다. inHistory는 그 관측의 원문을 이력에서 읽을 수 있는가다(nil이면 보지 않는다).
func (r *Rows) planReprocess(inHistory func(Absorption) (bool, error)) (*ReprocessPlan, error) {
	p := &ReprocessPlan{HistoryUnchecked: inHistory == nil}
	linked := map[int64]bool{}
	current := UnfilteredKey(normalize.RulesetVersion)
	for _, l := range r.Processed {
		if l.ProcessingKey == current || l.ProcessingKey == UnfilteredLegacyKey {
			linked[l.Seq] = true
		}
	}
	sources := map[int64][]SourceID{}
	for _, s := range r.AbsorbedSources {
		sources[s.Seq] = append(sources[s.Seq], s.Source)
	}
	kept := map[SourceID]bool{}
	for _, s := range r.PreservedSourceIDs {
		kept[s] = true
	}
	meta := map[int64]PreservedObservation{}
	for _, o := range r.Observations {
		meta[o.Seq] = o
	}
	processed := map[SourceID]bool{}
	for _, x := range r.Processing {
		processed[x.Source] = true
	}
	for _, a := range r.Absorptions {
		srcs := sources[a.Seq]
		legacy := a.Reason == ReasonLegacy
		if linked[a.Seq] {
			p.Done = append(p.Done, a.Seq)
			continue
		}
		if !legacy && a.Ruleset != normalize.RulesetVersion {
			p.RulesetDiffers = append(p.RulesetDiffers, a.Seq)
			continue
		}
		if legacy && len(srcs) > 0 && r.keepsSnapshot(meta[a.Seq]) {
			p.Snapshots = append(p.Snapshots, a.Seq)
			continue
		}
		if !legacy && len(srcs) > 0 && !slices.ContainsFunc(srcs, func(s SourceID) bool { return !kept[s] }) {
			p.Ready = append(p.Ready, a.Seq)
			continue
		}
		if _, ok := meta[a.Seq]; !ok && inHistory != nil && len(srcs) > 0 {
			has, err := inHistory(a)
			if err != nil {
				return nil, err
			}
			if has {
				p.Refillable = append(p.Refillable, a.Seq)
				continue
			}
		}
		if slices.ContainsFunc(srcs, func(s SourceID) bool { return processed[s] }) {
			p.DetectionsOnly = append(p.DetectionsOnly, a.Seq)
		} else {
			p.Nothing = append(p.Nothing, a.Seq)
		}
	}
	return p, nil
}

// keepsSnapshot — 관측 메타 o가 가리키는 스냅샷의 원문이 기록 저장소에 있는가.
func (r *Rows) keepsSnapshot(o PreservedObservation) bool {
	if o.SnapshotDigestV2 != "" {
		return slices.Contains(r.PreservedSnapshotDigestsV2, o.SnapshotDigestV2)
	}
	return o.SnapshotDigest != "" && slices.Contains(r.PreservedSnapshotDigests, o.SnapshotDigest)
}

// PlanReprocess — 저장소의 관측을 재처리 여부로 나눈다. 아무것도 쓰지 않는다. l은 이력이고, nil이면 이력을 보지 않는다. 이력을 읽지
// 못하거나 이 기록과 짝이 아니면 보지 않은 것으로 둔다.
func PlanReprocess(ctx context.Context, store Store, l Ledger) (*ReprocessPlan, error) {
	rows, err := store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	if l == nil {
		return rows.planReprocess(nil)
	}
	if l.Org() != store.Org() {
		return nil, fmt.Errorf("%w (history: %s, merge store: %s)", ErrOrgMismatch, l.Org(), store.Org())
	}
	bound, _, err := bindLedger(l, rows)
	if err != nil {
		return rows.planReprocess(nil)
	}
	p, err := rows.planReprocess(func(a Absorption) (bool, error) { return inLedger(bound, a) })
	if err != nil {
		return rows.planReprocess(nil)
	}
	return p, nil
}

// inLedger — 흡수 기록 a의 관측을 원문까지 이력에서 읽을 수 있는가.
func inLedger(l Ledger, a Absorption) (bool, error) {
	obs, err := l.Observation(a.Seq)
	if err != nil || obs == nil || obs.NodeID != a.NodeID || obs.ObservationKey != a.ObservationKey {
		return false, err
	}
	if isLegacy(*obs) {
		snap, err := l.ByID(obs.SnapshotID)
		return snap != nil, err
	}
	refs, err := l.ObservationSources(a.Seq)
	if err != nil || len(refs) != obs.Sources {
		return false, err
	}
	for _, ref := range refs {
		s, err := l.SourceResult(ref.HashRule, ref.Hash)
		if err != nil || s == nil || s.Result == nil {
			return false, err
		}
	}
	return true, nil
}

// Reprocess — 원문이 기록 저장소에 있는 관측을 정책 없이 다시 처리한다. only가 비어 있지 않으면 그 관측만 본다. 새로 처리한 관측 수를
// 돌려준다. 모두 커밋 하나이고, 할 것이 없으면 커밋도 없다. 이력은 읽지 않는다.
func Reprocess(ctx context.Context, store Store, only ...int64) (int, error) {
	rows, err := store.Rows(ctx)
	if err != nil {
		return 0, err
	}
	p, err := rows.planReprocess(nil)
	if err != nil {
		return 0, err
	}
	eng, err := reconcile.For(store.Org())
	if err != nil {
		return 0, err
	}
	sources := map[int64][]SourceID{}
	for _, s := range rows.AbsorbedSources {
		sources[s.Seq] = append(sources[s.Seq], s.Source)
	}
	meta := map[int64]PreservedObservation{}
	for _, o := range rows.Observations {
		meta[o.Seq] = o
	}
	absorbed := map[int64]Absorption{}
	for _, a := range rows.Absorptions {
		absorbed[a.Seq] = a
	}
	done := map[SourceID][]DetectionRecord{} // 여러 관측이 담은 원천 결과는 한 번만 정규화한다
	var items []ReprocessItem
	for _, seq := range p.pending() {
		if len(only) > 0 && !slices.Contains(only, seq) {
			continue
		}
		a, srcs := absorbed[seq], sources[seq]
		if a.Reason == ReasonLegacy {
			it, err := reprocessSnapshot(ctx, store, eng, a, srcs[0], meta[seq])
			if err != nil {
				return 0, err
			}
			items = append(items, it)
			continue
		}
		pk := UnfilteredKey(a.Ruleset)
		it := ReprocessItem{Link: ProcessedObservation{Seq: seq, ProcessingKey: pk, Via: ViaReprocess}}
		var missing []SourceID
		for _, s := range srcs {
			if _, ok := done[s]; !ok {
				missing = append(missing, s)
			}
		}
		if len(missing) > 0 {
			full, err := store.PreservedSources(ctx, missing)
			if err != nil {
				return 0, err
			}
			for _, s := range missing {
				ps, ok := full[s]
				if !ok {
					return 0, fmt.Errorf("%w: the preserved result %s of observation %d was not read", ErrPreservedCorrupt, s, seq)
				}
				if done[s], err = detectionsOf(eng, s, pk, ps.Result); err != nil {
					return 0, err
				}
			}
		}
		for _, s := range srcs {
			it.Processing = append(it.Processing, ProcessingRecord{Source: s, ProcessingKey: pk, Ruleset: a.Ruleset, Detections: len(done[s])})
			it.Detections = append(it.Detections, done[s]...)
		}
		items = append(items, it)
	}
	if len(items) == 0 {
		return 0, nil
	}
	return store.Reprocess(ctx, items)
}

// reprocessSnapshot — 출처 없는 옛 관측의 보존 스냅샷을 다시 처리한 기록. 원천 식별은 흡수할 때의 것을 그대로 쓴다.
func reprocessSnapshot(ctx context.Context, store Store, eng *reconcile.Engine, a Absorption, id SourceID,
	o PreservedObservation) (ReprocessItem, error) {
	var snap *history.Snapshot
	if o.SnapshotDigestV2 != "" {
		m, err := store.PreservedSnapshotsV2(ctx, []string{o.SnapshotDigestV2})
		if err != nil {
			return ReprocessItem{}, err
		}
		snap = m[o.SnapshotDigestV2]
	} else {
		m, err := store.PreservedSnapshots(ctx, []string{o.SnapshotDigest})
		if err != nil {
			return ReprocessItem{}, err
		}
		snap = m[o.SnapshotDigest]
	}
	if snap == nil {
		return ReprocessItem{}, fmt.Errorf("%w: the preserved snapshot of observation %d was not read", ErrPreservedCorrupt, a.Seq)
	}
	ds := snapshotDetections(eng, snap, snap.NodeID, id, UnfilteredLegacyKey)
	return ReprocessItem{Link: ProcessedObservation{Seq: a.Seq, ProcessingKey: UnfilteredLegacyKey, Via: ViaReprocess, UnknownExcluded: snap.ExcludedByScope},
		Processing: []ProcessingRecord{{Source: id, ProcessingKey: UnfilteredLegacyKey, Ruleset: a.Ruleset, Detections: len(ds)}},
		Detections: ds}, nil
}
