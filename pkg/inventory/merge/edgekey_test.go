// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// edgeResult — 통신 기록 여럿을 든 network 결과.
func edgeResult(node string, sec int64, edges ...*discoveryv1.ObservedEdge) *discoveryv1.CollectionResult {
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "network-collector", CollectedAt: at(sec),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		ObservedEdges: edges,
		Completeness:  &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK}},
	}
}

// appEdge — 앱 키와 앱 키 종류만 다른 서버 쪽 통신.
func appEdge(node, app, kind string) *discoveryv1.ObservedEdge {
	return &discoveryv1.ObservedEdge{SrcNodeId: node, DstAddr: "10.0.0.9", Port: 443, Role: discoveryv1.EdgeRole_EDGE_ROLE_SERVER,
		Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION,
		AppKey: app, AppKeyKind: kind, ObservedCount: 1}
}

// oldKey — 새 통신 키(JSON 배열)를 v0.40.0이 저장한 꼴(「|」 이음)로.
func oldKey(t *testing.T, k string) string {
	t.Helper()
	var f []string
	if err := json.Unmarshal([]byte(k), &f); err != nil {
		t.Fatalf("not a current edge key %q: %v", k, err)
	}
	return strings.Join(f, "|")
}

// oldKeyStore — v0.40.0이 쓴 기록처럼 보이게 하는 저장소. 통신 검출과 순번 upTo까지의 통신 제거의 키를 옛 꼴로 바꿔 돌려준다(같은
// 원천 결과의 같은 옛 키는 v0.40.0처럼 한 행이다). hide면 보존 원문을 하나도 돌려주지 않는다(v0.40.0 전에 흡수한 기록).
type oldKeyStore struct {
	merge.Store
	t    *testing.T
	upTo int64
	hide bool
}

func (s oldKeyStore) Rows(ctx context.Context) (*merge.Rows, error) {
	r, err := s.Store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	out := *r
	out.Detections = nil
	for _, d := range r.Detections {
		if d.Kind == merge.ItemEdge {
			d.ItemKey = oldKey(s.t, d.ItemKey)
			if slices.ContainsFunc(out.Detections, func(x merge.DetectionRecord) bool {
				return x.Source == d.Source && x.ProcessingKey == d.ProcessingKey && x.Kind == d.Kind && x.ItemKey == d.ItemKey
			}) {
				continue
			}
		}
		out.Detections = append(out.Detections, d)
	}
	out.Removals = nil
	for _, rm := range r.Removals {
		if rm.Action == merge.ActionRemove && rm.Kind == merge.ItemEdge && rm.Seq <= s.upTo {
			rm.ItemKey = oldKey(s.t, rm.ItemKey)
			rm.Scope = slices.Clone(rm.Scope)
			for i := range rm.Scope {
				if rm.Scope[i].ItemKey != "" {
					rm.Scope[i].ItemKey = oldKey(s.t, rm.Scope[i].ItemKey)
				}
			}
		}
		out.Removals = append(out.Removals, rm)
	}
	return &out, nil
}

func (s oldKeyStore) PreservedSources(ctx context.Context, ids []merge.SourceID) (map[merge.SourceID]merge.PreservedSource, error) {
	if s.hide {
		return map[merge.SourceID]merge.PreservedSource{}, nil
	}
	return s.Store.PreservedSources(ctx, ids)
}

func (s oldKeyStore) PreservedSnapshots(ctx context.Context, digests []string) (map[string]*history.Snapshot, error) {
	if s.hide {
		return map[string]*history.Snapshot{}, nil
	}
	return s.Store.PreservedSnapshots(ctx, digests)
}

func (s oldKeyStore) PreservedSnapshotsV2(ctx context.Context, digests []string) (map[string]*history.Snapshot, error) {
	if s.hide {
		return map[string]*history.Snapshot{}, nil
	}
	return s.Store.PreservedSnapshotsV2(ctx, digests)
}

func edgeKeys(items []merge.Item) []string {
	var out []string
	for _, it := range items {
		if it.Kind == merge.ItemEdge {
			out = append(out, it.ItemKey)
		}
	}
	return out
}

func removeItem(t *testing.T, s merge.Store, v *merge.View, key string) merge.Removal {
	t.Helper()
	found, ok := v.Lookup(merge.ItemEdge, key)
	if !ok {
		t.Fatalf("no edge %s in %v", key, edgeKeys(v.Merged.Items))
	}
	r, err := s.AppendRemoval(context.Background(), merge.RemovalFor(found.Item, "kim", "retired"))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// IC-MG119 — **v0.40.0이 옛 통신 키(「|」 이음)로 쓴 검출과 제거는 원천 결과의 원문으로 새 키에 옮겨, 새로 쓴 기록과 같은 머지가
// 된다(v0.41.0 결정 1).** 앱 키에 「|」가 든 통신과 다른 통신을 흡수하고(Postgres에서는 출처 없는 옛 관측의 통신도) 「|」 통신을
// 제거했다. 같은 기록을 옛 키로 돌려주는 저장소로 만든 머지는 항목 · 제거된 항목 · 머지 버전이 새 키 기록의 것과 같고, 옮기지 못한
// 것이 없다. 원문을 보존하지 않은 기록(v0.40.0 전의 흡수)도 이력을 확인했으면 이력의 원천 결과 · 스냅샷으로 옮긴다.
func TestOldEdgeKeysMoveToCurrentKeys(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg119")
			piped := appEdge("web-01", "nginx|worker", "exe-path")
			ingestUnder(t, led, "a", merge.Policy{}, edgeResult("web-01", 1700000100, piped, appEdge("web-01", "postgres", "exe-path")))
			wantEdges := 2
			if p.name == "pg" { // 메모리 원장은 출처 없는 적재를 관측으로 남기지 않는다
				appendLegacy(t, led, edgeResult("web-01", 1700000050, appEdge("web-01", "legacy|app", "jar-name")))
				wantEdges = 3
			}
			absorbAll(t, s, led)
			removeItem(t, s, build(t, s, led), normalize.EdgeIdentity(piped))
			want := build(t, s, led)
			if len(edgeKeys(want.Merged.Items)) != wantEdges-1 || len(edgeKeys(want.Merged.Removed)) != 1 {
				t.Fatalf("items %v, removed %v", edgeKeys(want.Merged.Items), edgeKeys(want.Merged.Removed))
			}
			for _, hide := range []bool{false, true} {
				got := build(t, oldKeyStore{Store: s, t: t, upTo: 1 << 40, hide: hide}, led)
				m := got.Merged
				if len(m.UnmigratedEdges) != 0 || len(m.UnmigratedRemovals) != 0 || len(m.Held) != 0 {
					t.Fatalf("hide %v: not moved: edges %+v, removals %+v, held %d", hide, m.UnmigratedEdges, m.UnmigratedRemovals, len(m.Held))
				}
				if !slices.Equal(edgeKeys(m.Items), edgeKeys(want.Merged.Items)) || !slices.Equal(edgeKeys(m.Removed), edgeKeys(want.Merged.Removed)) {
					t.Fatalf("hide %v: items %v / %v, removed %v / %v", hide, edgeKeys(m.Items), edgeKeys(want.Merged.Items),
						edgeKeys(m.Removed), edgeKeys(want.Merged.Removed))
				}
				if got.Version != want.Version {
					t.Fatalf("hide %v: merge version %s, want %s", hide, got.Version, want.Version)
				}
			}
		})
	}
}

// IC-MG120 — **옛 키에 맞는 통신이 원천 결과에 둘이면 옮기지 않는다. 그 검출은 머지에서 빠지고, 그런 근거를 덮던 제거는 후보 항목을
// 붙잡아 확정을 막는다. 제거를 취소하면 풀리고, 새 키로 다시 제거하면 제거된다(v0.41.0 결정 1).** 결과 A에는 앱 키 「a|b」 · 종류
// 「c」인 통신 하나, 결과 B에는 그것과 앱 키 「a」 · 종류 「b|c」인 통신이 있다(둘은 옛 이음이 같다). A · B에 걸친 첫 통신을 v0.40.0이
// 제거했다. 옛 키로 읽으면 B의 검출은 ambiguous-edge로 빠지고, 제거는 ambiguous-edge로 두 새 키를 붙잡는다: A의 근거로 남은 첫 통신은
// 관리 항목이 아니라 Held에 있고, 확정 검사는 ErrMergeStale이다. 제거를 취소하면 붙잡기가 풀려 그 통신이 다시 보이고, 새 키로
// 제거하면 제거된 항목이 된다.
func TestAmbiguousOldEdgeKeyHoldsItsItems(t *testing.T) {
	led := ledgerIn(t, "edges")
	s, err := merge.NewMemStore("edges")
	if err != nil {
		t.Fatal(err)
	}
	first, second := appEdge("web-01", "a|b", "c"), appEdge("web-01", "a", "b|c")
	ingestUnder(t, led, "a", merge.Policy{}, edgeResult("web-01", 1700000100, first))
	ingestUnder(t, led, "b", merge.Policy{}, edgeResult("web-01", 1700000200, first, second))
	absorbAll(t, s, led)
	k1, k2 := normalize.EdgeIdentity(first), normalize.EdgeIdentity(second)
	rm := removeItem(t, s, build(t, s, led), k1)
	old := oldKeyStore{Store: s, t: t, upTo: rm.Seq}
	v := build(t, old, led)
	m := v.Merged
	if len(m.UnmigratedEdges) != 1 || m.UnmigratedEdges[0].Reason != merge.EdgeKeyAmbiguous ||
		!slices.Equal(m.UnmigratedEdges[0].Candidates, slices.Sorted(slices.Values([]string{k1, k2}))) {
		t.Fatalf("unmigrated edges %+v", m.UnmigratedEdges)
	}
	if len(m.UnmigratedRemovals) != 1 || m.UnmigratedRemovals[0].Removal.Seq != rm.Seq || m.UnmigratedRemovals[0].Reason != merge.EdgeKeyAmbiguous ||
		!slices.Equal(m.UnmigratedRemovals[0].Candidates, slices.Sorted(slices.Values([]string{k1, k2}))) {
		t.Fatalf("unmigrated removals %+v", m.UnmigratedRemovals)
	}
	if len(edgeKeys(m.Items)) != 0 || !slices.Equal(edgeKeys(m.Held), []string{k1}) || len(m.Removed) != 0 {
		t.Fatalf("items %v, held %v, removed %v", edgeKeys(m.Items), edgeKeys(m.Held), edgeKeys(m.Removed))
	}
	if found, ok := v.Lookup(merge.ItemEdge, k1); !ok || !found.Held {
		t.Fatalf("lookup of the held item: %+v %v", found, ok)
	}
	ref := &review.MergeRef{Version: v.Version}
	if err := review.CheckMerge(review.Session{Merge: ref}, ref, 0, len(m.UnmigratedRemovals)); !errors.Is(err, review.ErrMergeStale) ||
		!strings.Contains(err.Error(), "cancel-removal") {
		t.Fatalf("finalizing with a held removal: %v", err)
	}

	if _, err := s.AppendRemoval(context.Background(), merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "kim",
		Reason: "old key"}); err != nil {
		t.Fatal(err)
	}
	released := build(t, old, led)
	if len(released.Merged.UnmigratedRemovals) != 0 || len(released.Merged.Held) != 0 || !slices.Equal(edgeKeys(released.Merged.Items), []string{k1}) {
		t.Fatalf("after the cancellation: removals %+v, held %v, items %v", released.Merged.UnmigratedRemovals,
			edgeKeys(released.Merged.Held), edgeKeys(released.Merged.Items))
	}
	if released.Version == v.Version {
		t.Fatal("the merge version did not change when the held removal was cancelled")
	}
	again := removeItem(t, s, released, k1)
	if again.ItemKey != k1 {
		t.Fatalf("removed again under %q", again.ItemKey)
	}
	after := build(t, old, led).Merged
	if len(after.UnmigratedRemovals) != 0 || len(after.Items) != 0 || !slices.Equal(edgeKeys(after.Removed), []string{k1}) {
		t.Fatalf("after removing again: removals %+v, items %v, removed %v", after.UnmigratedRemovals, edgeKeys(after.Items), edgeKeys(after.Removed))
	}
}

// IC-MG121 — **원천 결과의 원문을 보존하지 않았고 이력도 확인하지 못하면 옛 통신 키를 옮기지 않는다. 그 제거는 후보 없이 노드 범위를
// 붙잡아 확정을 막는다(v0.41.0 결정 1).** 보존 원문이 없는 옛 기록을 이력에 닿지 못한 채 읽으면 검출과 제거가 모두
// original-unavailable이고, 제거의 후보는 비어 있다(제거의 노드 web-01을 붙잡는다). 관측 스냅샷으로 대신하지 않는다.
func TestOldEdgeKeyWithoutOriginalHoldsTheNode(t *testing.T) {
	led := ledgerIn(t, "edges")
	s, err := merge.NewMemStore("edges")
	if err != nil {
		t.Fatal(err)
	}
	e := appEdge("web-01", "nginx|worker", "exe-path")
	ingestUnder(t, led, "a", merge.Policy{}, edgeResult("web-01", 1700000100, e))
	absorbAll(t, s, led)
	rm := removeItem(t, s, build(t, s, led), normalize.EdgeIdentity(e))
	off := merge.Unreachable(led.Org(), fmt.Errorf("%w: connection or query failed", merge.ErrHistoryUnreachable))
	m := build(t, oldKeyStore{Store: s, t: t, upTo: rm.Seq, hide: true}, off).Merged
	if len(m.UnmigratedEdges) != 1 || m.UnmigratedEdges[0].Reason != merge.EdgeKeyNoOriginal || len(m.UnmigratedEdges[0].Candidates) != 0 {
		t.Fatalf("unmigrated edges %+v", m.UnmigratedEdges)
	}
	if len(m.UnmigratedRemovals) != 1 || m.UnmigratedRemovals[0].Reason != merge.EdgeKeyNoOriginal ||
		len(m.UnmigratedRemovals[0].Candidates) != 0 || m.UnmigratedRemovals[0].Removal.NodeID != "web-01" {
		t.Fatalf("unmigrated removals %+v", m.UnmigratedRemovals)
	}
	if len(m.Items) != 0 || len(m.Held) != 0 || len(m.Removed) != 0 {
		t.Fatalf("items %v, held %v, removed %v", edgeKeys(m.Items), edgeKeys(m.Held), edgeKeys(m.Removed))
	}
}
