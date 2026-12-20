// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
)

// 옛 통신 키 옮기기(v0.41.0, 상류 v0.29.0 반영 설계안 결정 1).
//
// 통신 검출의 항목 키는 상류 normalize.EdgeIdentity다. 상류 v0.28.0까지는 안정 칸을 「|」로 이었고(v0.40.0까지 흡수한 기록),
// v0.29.0부터는 JSON 배열이다. 기록 저장소는 INSERT만 하므로 옛 키는 그대로 남는다. 옛 키를 문자열로 풀어 되짚지 않는다: 칸
// 속의 「|」가 경계를 옮겨도 다시 이으면 원래 문자열과 같을 수 있다. 그래서 **그 검출을 낸 원천 결과 하나의 원문**을 다시
// 정규화해 통신을 꺼내고, 옛 이음으로 옛 키와 같은 통신이 정확히 하나일 때만 그 통신의 새 키로 옮긴다.
//
//   - 원문은 기록 저장소에 보존한 것이 먼저이고, 없으면 이력의 그 원천 결과다(이력을 확인했을 때만). 관측 스냅샷으로 대신하지
//     않는다: 같은 관측의 다른 결과에서 온 통신까지 후보에 든다.
//   - 출처 없는 옛 관측의 검출은 스냅샷에서 만들었으므로 그 스냅샷(보존한 것, 없으면 이력의 것)에서 찾는다.
//   - 제거 기록은 범위의 근거마다 같은 규칙으로 옮긴다. 하나라도 옮기지 못하거나 근거마다 다른 통신에 맞으면 제거 전체를 옮기지
//     않는다. 반쯤 옮긴 범위로 제거를 적용하지 않는다.
//   - 옮기지 못한 유효한 제거는 그 제거가 덮던 항목(후보 새 키 전부)을 붙잡는다: 관리 대상으로 세지 않고, 그 머지로 연 세션의
//     확정을 막는다. 후보가 없어도 확정을 막는다. 운영자가 옛 제거를 취소하고(필요하면 새 키 항목을 다시 제거하면) 풀린다.
//
// 바꾸기는 머지를 만들 때 읽은 기록에만 한다. 저장된 행은 고치지 않는다. 같은 기록 · 같은 원문이면 언제나 같게 옮긴다.

// 옮기지 못한 까닭.
const (
	EdgeKeyNoOriginal = "original-unavailable" // 원천 결과(옛 관측이면 스냅샷)의 원문을 보존하지 않았고 이력에서도 읽을 수 없다
	EdgeKeyNoMatch    = "no-matching-edge"     // 원문에 옛 키와 같은 통신이 없다
	EdgeKeyAmbiguous  = "ambiguous-edge"       // 원문에 옛 키와 같은 통신이 둘 이상이다
	EdgeKeyDiverged   = "scope-diverged"       // 제거 범위의 근거들이 서로 다른 통신에 맞는다
)

// UnmigratedEdge — 새 키로 옮기지 못한 통신 검출 하나. 그 근거는 머지에 들지 않는다.
type UnmigratedEdge struct {
	Source     SourceID
	NodeID     string
	ItemKey    string   // 옛 키
	Reason     string   // EdgeKey* 상수
	Candidates []string // 옛 이음으로 맞은 통신의 새 키(정렬). 맞은 것이 없으면 비어 있다
}

// UnmigratedRemoval — 새 키로 옮기지 못한 유효한 통신 제거 하나. 그 제거는 걸리지 않고, 대신 Candidates의 항목을 붙잡는다.
type UnmigratedRemoval struct {
	Removal    Removal  // 저장된 그대로(옛 키)
	Reason     string   // EdgeKey* 상수
	Candidates []string // 붙잡는 항목의 새 키(정렬). 비어 있으면 Removal.NodeID 범위를 붙잡는다
}

// LegacyEdgeIdentity — 상류 v0.28.0의 normalize.EdgeIdentity(안정 칸을 「|」로 이은 것). v0.40.0까지 흡수한 통신 검출과 제거
// 기록의 키가 이 꼴이다. 옛 키를 맞춰 보는 데만 쓴다.
func LegacyEdgeIdentity(e *discoveryv1.ObservedEdge) string {
	return strings.Join([]string{
		e.GetSrcNodeId(), e.GetDstNodeId(), e.GetDstAddr(), fmt.Sprint(e.GetPort()),
		e.GetProtocol().String(), e.GetRole().String(), e.GetDetectionMethod().String(),
		e.GetNegotiatedGroup(), e.GetCipher(), e.GetAppKey(), e.GetAppKeyKind(),
	}, "|")
}

// edgeIdentityFields — 지금의 normalize.EdgeIdentity가 잇는 칸 수.
const edgeIdentityFields = 11

// IsCurrentEdgeKey — k가 지금의 통신 키 꼴(JSON 문자열 배열, 칸 열하나, 다시 직렬화해도 같은 문자열)인가. 옛 키(「|」 이음)는
// 「[」로 시작하는 JSON 배열이 될 수 없다: 그러려면 관측 노드 이름부터 JSON 문법으로 이어져야 한다.
func IsCurrentEdgeKey(k string) bool {
	var f []string
	if !strings.HasPrefix(k, "[") || json.Unmarshal([]byte(k), &f) != nil || len(f) != edgeIdentityFields {
		return false
	}
	b, err := json.Marshal(f)
	return err == nil && string(b) == k
}

// edgeCandidates — 원문 하나의 통신을 옛 키 → 새 키로 모은 것. ok가 거짓이면 원문을 읽지 못했다.
type edgeCandidates struct {
	ok    bool
	byOld map[string][]string
}

func (c edgeCandidates) match(old string) (string, string, []string) {
	if !c.ok {
		return "", EdgeKeyNoOriginal, nil
	}
	got := c.byOld[old]
	switch len(got) {
	case 0:
		return "", EdgeKeyNoMatch, nil
	case 1:
		return got[0], "", got
	}
	return "", EdgeKeyAmbiguous, got
}

func candidatesOf(edges []*discoveryv1.ObservedEdge) edgeCandidates {
	c := edgeCandidates{ok: true, byOld: map[string][]string{}}
	for _, e := range edges {
		old, cur := LegacyEdgeIdentity(e), normalize.EdgeIdentity(e)
		if !slices.Contains(c.byOld[old], cur) {
			c.byOld[old] = append(c.byOld[old], cur)
		}
	}
	for _, v := range c.byOld {
		slices.Sort(v)
	}
	return c
}

// edgeMigration — 머지 한 벌을 만들 때 옮긴 결과.
type edgeMigration struct {
	edges    []UnmigratedEdge
	removals []UnmigratedRemoval
}

// migrateEdgeKeys — rows(대상 노드로 좁힌 기록)의 옛 통신 키를 새 키로 바꾼 사본과 옮기지 못한 것을 돌려준다. 머지에 쓰는 검출
// (현재 처리 조건이거나 옛 관측의 스냅샷 기록)과, 이 머지에 걸릴 수 있는 유효한 제거(그 노드가 대상이거나 범위의 원천 결과가 대상
// 노드의 것)만 본다. 다른 처리 조건의 검출은 머지에 들지 않으므로 원문을 읽지 않는다. 이력은 확인했을 때(up이 nil이 아님)만 읽는다.
func migrateEdgeKeys(ctx context.Context, store Store, hist History, up *upstreamRead, rows *Rows, keys Keys,
	nodes []string) (*Rows, edgeMigration, error) {
	pkOf := rows.keyOf(keys)
	inNodes := map[string]bool{}
	for _, n := range nodes {
		inNodes[n] = true
	}
	ownSource := map[SourceID]bool{}
	for _, r := range rows.Results {
		ownSource[r.Source] = true
	}
	cancelled := map[int64]bool{}
	for _, r := range rows.Removals {
		if r.Action == ActionCancel {
			cancelled[r.CancelOf] = true
		}
	}
	oldDetection := func(d DetectionRecord) bool {
		return d.Kind == ItemEdge && !IsCurrentEdgeKey(d.ItemKey) &&
			(d.ProcessingKey == pkOf(d.Source) || d.ProcessingKey == LegacyProcessingKey)
	}
	oldRemoval := func(r Removal) bool {
		if r.Action != ActionRemove || r.Kind != ItemEdge || cancelled[r.Seq] || IsCurrentEdgeKey(r.ItemKey) {
			return false
		}
		return inNodes[r.NodeID] || slices.ContainsFunc(r.Scope, func(d DetectionRef) bool { return ownSource[d.Source] })
	}
	// 읽을 원문을 먼저 모은다(한 번에 읽는다).
	var sources []SourceID
	var legacy []SourceID
	want := func(s SourceID) {
		if IsLegacySource(s) {
			if !slices.Contains(legacy, s) {
				legacy = append(legacy, s)
			}
		} else if !slices.Contains(sources, s) {
			sources = append(sources, s)
		}
	}
	for _, d := range rows.Detections {
		if oldDetection(d) {
			want(d.Source)
		}
	}
	for _, r := range rows.Removals {
		if oldRemoval(r) {
			for _, d := range r.Scope {
				want(d.Source)
			}
		}
	}
	var mig edgeMigration
	if len(sources) == 0 && len(legacy) == 0 {
		return rows, mig, nil
	}
	cands, err := readEdgeCandidates(ctx, store, hist, up, sources, legacy)
	if err != nil {
		return nil, mig, err
	}
	out := *rows
	out.Detections = make([]DetectionRecord, 0, len(rows.Detections))
	for _, d := range rows.Detections {
		if !oldDetection(d) {
			out.Detections = append(out.Detections, d)
			continue
		}
		cur, why, got := cands[d.Source].match(d.ItemKey)
		if why != "" {
			mig.edges = append(mig.edges, UnmigratedEdge{Source: d.Source, NodeID: d.NodeID, ItemKey: d.ItemKey, Reason: why,
				Candidates: slices.Clone(got)})
			continue
		}
		d.ItemKey = cur
		out.Detections = append(out.Detections, d)
	}
	out.Removals = make([]Removal, 0, len(rows.Removals))
	for _, r := range rows.Removals {
		if !oldRemoval(r) {
			out.Removals = append(out.Removals, r)
			continue
		}
		moved, um := migrateRemoval(r, cands)
		if um != nil {
			mig.removals = append(mig.removals, *um)
		}
		// 옮기지 못한 제거도 기록에는 그대로 둔다(옛 키라 어느 항목에도 걸리지 않는다). 취소를 찾고 순번을 보이는 데 쓴다.
		out.Removals = append(out.Removals, moved)
	}
	slices.SortFunc(mig.edges, func(a, b UnmigratedEdge) int {
		return cmp.Or(compareSource(a.Source, b.Source), cmp.Compare(a.ItemKey, b.ItemKey))
	})
	slices.SortFunc(mig.removals, func(a, b UnmigratedRemoval) int { return cmp.Compare(a.Removal.Seq, b.Removal.Seq) })
	return &out, mig, nil
}

// migrateRemoval — 제거 하나를 옮긴다. 옮겼으면 새 키의 사본과 nil, 옮기지 못했으면 원래 기록과 그 까닭.
func migrateRemoval(r Removal, cands map[SourceID]edgeCandidates) (Removal, *UnmigratedRemoval) {
	moved := r
	moved.Scope = slices.Clone(r.Scope)
	why, target := "", ""
	var all []string
	for i, d := range r.Scope {
		old := d.ItemKey
		if old == "" {
			old = r.ItemKey // 미적재 관측의 근거는 원천 결과만 적었다
		}
		cur, w, got := cands[d.Source].match(old)
		for _, k := range got {
			if !slices.Contains(all, k) {
				all = append(all, k)
			}
		}
		switch {
		case w != "":
			if why == "" {
				why = w
			}
		case target != "" && cur != target:
			if why == "" {
				why = EdgeKeyDiverged
			}
		default:
			target = cur
			if d.ItemKey != "" {
				moved.Scope[i].ItemKey = cur
			}
		}
	}
	if why == "" && target == "" {
		why = EdgeKeyNoMatch // 범위가 비었다(저장소가 받지 않는 꼴이지만 옮기지 않는다)
	}
	if why != "" {
		slices.Sort(all)
		return r, &UnmigratedRemoval{Removal: r, Reason: why, Candidates: all}
	}
	moved.ItemKey = target
	return moved, nil
}

// readEdgeCandidates — 원천 결과와 옛 관측 스냅샷의 원문에서 통신 후보를 만든다. 보존 원문이 먼저이고, 이력은 확인했을 때만 읽는다.
func readEdgeCandidates(ctx context.Context, store Store, hist History, up *upstreamRead, sources []SourceID,
	legacy []SourceID) (map[SourceID]edgeCandidates, error) {
	out := map[SourceID]edgeCandidates{}
	if len(sources) > 0 {
		kept, err := store.PreservedSources(ctx, sources)
		if err != nil {
			return nil, err
		}
		for _, s := range sources {
			res := kept[s].Result
			if res == nil && up != nil {
				sr, err := hist.SourceResult(s.HashRule, s.Hash)
				if err != nil {
					return nil, fmt.Errorf("%w: %w", ErrQueryFailed, err)
				}
				if sr != nil {
					res = sr.Result
				}
			}
			if res == nil {
				out[s] = edgeCandidates{}
				continue
			}
			// 흡수(detectionsOf)와 같이 결과 하나를 정규화한다. 통신은 자산 스코프 정책과 무관하다.
			snap, err := normalize.Normalize([]*discoveryv1.CollectionResult{res}, "merge:"+s.Hash, res.GetEnvelope().GetTargetNodeId(),
				normalize.RulesetVersion, nil, nil)
			if err != nil {
				return nil, fmt.Errorf("normalizing result %s for its edge keys: %w", s, err)
			}
			out[s] = candidatesOf(snap.Edges)
		}
	}
	if len(legacy) > 0 {
		// 옛 관측의 스냅샷: v1 규칙은 v1 칸, v2 규칙은 v2 칸에서 읽고, 없으면 이력의 옛 관측을 같은 지문으로 찾는다.
		var v1s, v2s []string
		for _, s := range legacy {
			if s.HashRule == LegacyHashRuleV2 {
				v2s = append(v2s, s.Hash)
			} else {
				v1s = append(v1s, s.Hash)
			}
		}
		kept, err := store.PreservedSnapshots(ctx, v1s)
		if err != nil {
			return nil, err
		}
		keptV2, err := store.PreservedSnapshotsV2(ctx, v2s)
		if err != nil {
			return nil, err
		}
		upSnap := map[SourceID]*history.Snapshot{}
		if up != nil {
			for _, snap := range up.legacy {
				upSnap[LegacySource(history.ContentHashV1(snap))] = snap
				upSnap[LegacySourceOf("", history.ContentHashV2(snap))] = snap
			}
		}
		for _, s := range legacy {
			snap := kept[s.Hash]
			if s.HashRule == LegacyHashRuleV2 {
				snap = keptV2[s.Hash]
			}
			if snap == nil {
				snap = upSnap[s]
			}
			if snap == nil {
				out[s] = edgeCandidates{}
				continue
			}
			out[s] = candidatesOf(snap.Edges)
		}
	}
	return out, nil
}

// hold — 옮기지 못한 제거가 덮던 항목을 머지에서 빼 Held로 옮긴다. 제거로 빠진 항목은 그대로 둔다(이미 관리 대상이 아니다).
func (m *Merged) hold(mig edgeMigration) {
	m.UnmigratedEdges, m.UnmigratedRemovals = mig.edges, mig.removals
	held := map[string]bool{}
	for _, r := range mig.removals {
		for _, k := range r.Candidates {
			held[k] = true
		}
	}
	if len(held) == 0 {
		return
	}
	kept := m.Items[:0]
	for _, it := range m.Items {
		if it.Kind == ItemEdge && held[it.ItemKey] {
			m.Held = append(m.Held, it)
			continue
		}
		kept = append(kept, it)
	}
	m.Items = kept
}
