// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// PastItem — 머지에는 있지만 최근 결과에서 검출하지 못한 미선언 항목(설계안 5.11 결정 2). 대조 상태를 만들지 않고 필수
// 판정에 넣지 않는다. 「과거 검출 · 미선언」 목록으로 보인다.
type PastItem struct {
	Kind merge.ItemKind
	// Asset — 자산이면 선언 노드로 이은 키. Edge — 통신이면 대조의 키(역할을 확인하지 못한 기록이면 빈다).
	Asset reconcile.AssetKey
	Edge  reconcile.EdgeKey
	// ItemKey — 머지 항목의 키(관측 쪽 값). 통신은 상류 EdgeIdentity다.
	ItemKey string
	Managed bool
	// Management — 관리 · 제외 · 확인할 수 없음(merge.Item.Management). Managed는 이것이 managed일 때만 참이다.
	Management merge.Management
	// State · Why — 지금 확인 상태와 그 이유(확인 못 함 · 확인 불가).
	State merge.ItemState
	Why   []string
	// LastNs — 마지막으로 검출한 결과의 시각(나노초). 0이면 시각 있는 근거가 없다.
	LastNs int64
}

// ErrMergeOrg — 머지와 선언의 조직이 다르다.
var ErrMergeOrg = errors.New("the merge and the declaration belong to different organizations")

// MergeTargets — 머지를 만들 노드(관측 쪽 id). 선언 노드의 이름과 관측 이름(`observed_as`)에, 머지 저장소의 결과 기록 가운데
// 봉투의 다른 이름(fqdn · 짧은 호스트명 · machine-id)이 선언 노드에 이어지는 노드를 더한다. 스냅샷 보고서는 이름을 적지 않은
// 수집기 id(`node:<해시>`)도 호스트명으로 잇는다 - 머지 기반 대조도 같은 노드를 보려면 흡수한 기록의 이름으로 찾아야 한다.
func MergeTargets(rows *merge.Rows, nodes []decl.Node) []string {
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, n := range nodes {
		add(n.Name)
		for _, a := range n.ObservedAs {
			add(a)
		}
	}
	if rows != nil {
		for _, r := range rows.Results {
			if linksAny(r.NodeID, [][]string{r.NodeNames}, nodes) {
				add(r.NodeID)
			}
		}
	}
	slices.Sort(out)
	return out
}

// TargetHistory — 흡수 · 머지 대상을 고를 때 상류 이력에서 읽는 것. 상류 PgStore · MemStore가 갖춘다.
type TargetHistory interface {
	Nodes() ([]string, error)
	history.ObservationLedger
}

// Targets — MergeTargets에 상류 이력의 노드를 더한다. **머지 저장소가 비어 있어도 찾는다**(첫 흡수). 상류 노드 id가 선언
// 노드에 바로 이어지지 않으면 그 노드의 관측이 담은 원천 결과를 새것부터 읽어, 봉투의 다른 이름(merge.NodeNames, 흡수가
// 결과 기록에 남기는 것과 같은 규칙)이 선언 노드에 이어지는지 본다. 이름을 적지 않은 수집기 id(`node:<해시>`)로 적재한
// 결과가 여기서 잡힌다. 이어지는 결과를 하나 찾으면 그 노드는 더 읽지 않는다.
//
// **읽는 동안 이력이 바뀌면 노드를 조용히 빼지 않는다.** 관측이 적은 원천 결과 수보다 읽힌 것이 적거나, 연결된 원천 결과의
// 원문을 읽지 못하면(보존 정리가 끼어든 것) 처음부터 다시 읽는다. merge.ReadAttempts번 읽어도 맞지 않으면
// merge.ErrHistoryChanged로 끝난다. 그 노드의 유일한 이름 근거가 사라진 채 대상을 정하면, 뒤의 merge.Build는 빠진 노드를
// 다시 보지 않으므로 그럴듯한 보고서가 나온다.
func Targets(rows *merge.Rows, hist TargetHistory, nodes []decl.Node) ([]string, error) {
	var changedAt string
	for range merge.ReadAttempts {
		out, err := targetsOnce(rows, hist, nodes)
		var ch *targetChange
		if errors.As(err, &ch) {
			changedAt = ch.node
			continue
		}
		return out, err
	}
	return nil, fmt.Errorf("%w (node %s: a result linked to its observations could not be read while the targets were chosen)",
		merge.ErrHistoryChanged, changedAt)
}

// targetChange — 대상을 고르는 동안 노드의 관측 · 원천 결과가 바뀌었다.
type targetChange struct{ node string }

func (c *targetChange) Error() string {
	return "the pqcota history changed while node " + c.node + " was read"
}

func targetsOnce(rows *merge.Rows, hist TargetHistory, nodes []decl.Node) ([]string, error) {
	out := MergeTargets(rows, nodes)
	ids, err := hist.Nodes()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if slices.Contains(out, id) {
			continue
		}
		ok, err := upstreamNodeLinks(hist, id, nodes)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out, nil
}

// upstreamNodeLinks — 상류 노드 id 또는 그 노드 원천 결과의 봉투 이름이 선언 노드에 이어지는가. 출처가 있는 관측의 원천
// 결과를 다 읽지 못하면 targetChange다.
func upstreamNodeLinks(hist TargetHistory, id string, nodes []decl.Node) (bool, error) {
	if linksAny(id, nil, nodes) {
		return true, nil
	}
	obs, err := hist.Observations(id)
	if err != nil {
		return false, err
	}
	seen := map[string]bool{}
	for i := len(obs) - 1; i >= 0; i-- {
		srcs, err := hist.ObservationSources(obs[i].Seq)
		if err != nil {
			return false, err
		}
		if len(srcs) < obs[i].Sources {
			return false, &targetChange{node: id}
		}
		for _, sr := range srcs {
			k := sr.HashRule + "\x00" + sr.Hash
			if seen[k] {
				continue
			}
			seen[k] = true
			full, err := hist.SourceResult(sr.HashRule, sr.Hash)
			if err != nil {
				return false, err
			}
			if full == nil || full.Result == nil {
				return false, &targetChange{node: id}
			}
			if linksAny(id, [][]string{merge.NodeNames(full.Result)}, nodes) {
				return true, nil
			}
		}
	}
	return false, nil
}

// MergeHistory — 머지 보고서가 읽는 상류 이력: 머지를 만들 것(merge.History)과 대상을 고를 것(노드 목록).
type MergeHistory interface {
	merge.History
	Nodes() ([]string, error)
}

// BuildMerged — 머지 기반 보고서(설계안 5.11 결정 3). 머지 저장소의 기록과 상류 이력으로 대상을 고르고(Targets), 지금
// 정책의 처리 조건으로 머지를 만들어(merge.Build) 선언과 대조한다(FromMerge). **흡수하지 않는다** - 흡수하지 않은 관측은
// Result.Merge.Upstream에 남아 보고서가 흡수 명령을 안내한다. 저장소는 조회 전용 핸들이면 된다.
func BuildMerged(ctx context.Context, store merge.Store, hist MergeHistory, d decl.Declaration, policy *scope.AssetPolicy) (*Result, error) {
	rows, err := store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	// 대상을 이력으로 넓히지 못하면 기록이 이어 둔 노드만으로 머지를 만든다(이슈 #9). 그때는 이력이 대상을 다 덮었는지 모르므로
	// 미반영 확인도 하지 않는다: 이력을 그 까닭으로 닿지 않는 것처럼 넘긴다.
	targets, err := Targets(rows, hist, d.Nodes)
	if err != nil {
		if !errors.Is(err, merge.ErrHistoryChanged) {
			err = fmt.Errorf("%w: %w", merge.ErrQueryFailed, err)
		}
		targets, hist = MergeTargets(rows, d.Nodes), merge.Unreachable(hist.Org(), err)
	}
	v, err := merge.Build(ctx, store, hist, targets, merge.CurrentKeys(policy))
	if err != nil {
		return nil, err
	}
	return FromMerge(v, d)
}

// UpstreamCheck — 미반영 관측 확인의 결과(merge.View.Check). 확인하지 못했으면 [Result.Unabsorbed]가 비어 있어도 「0건」이 아니다.
func (r *Result) UpstreamCheck() merge.UpstreamCheck {
	if r.Merge == nil {
		return merge.UpstreamCheck{}
	}
	return r.Merge.Check
}

// Unabsorbed — 대상 노드마다 상류에 있으나 흡수하지 않은 관측(seq). 없는 노드는 들지 않는다. 반영에서 제외한 관측은 들지
// 않는다([Result.AbsorbExclusions]로 따로 본다).
func (r *Result) Unabsorbed() map[string][]int64 {
	out := map[string][]int64{}
	if r.Merge == nil {
		return out
	}
	for _, n := range r.Merge.Upstream {
		if len(n.Unabsorbed) > 0 {
			out[n.NodeID] = n.Unabsorbed
		}
	}
	return out
}

// UnmigratedRemovals — 옛 통신 키(v0.40.0까지)를 새 키로 옮기지 못한 유효한 제거(merge.Merged.UnmigratedRemovals). 하나라도 있으면
// 이 머지로 연 세션은 확정하지 못한다. 운영자가 그 제거를 취소하고(pqcaton-decide cancel-removal), 여전히 뺄 항목은 새 키로 다시
// 제거하면(remove-item) 풀린다.
func (r *Result) UnmigratedRemovals() []merge.UnmigratedRemoval {
	if r.Merge == nil {
		return nil
	}
	return r.Merge.Merged.UnmigratedRemovals
}

// Unreprocessed — 다시 처리할 수 있는데 하지 않은 흡수 관측(merge.Merged.Unreprocessed, 이슈 #15). 하나라도 있으면 이 머지로 연 세션은
// 확정하지 못한다. pqcaton-decide reprocess가 풀고, 원문이 이력에만 있으면 absorb가 채우면서 푼다.
func (r *Result) Unreprocessed() []int64 {
	if r.Merge == nil {
		return nil
	}
	return r.Merge.Merged.Unreprocessed
}

// UnabsorbedCount — [Result.Unabsorbed]의 관측 수를 모두 더한 값.
func (r *Result) UnabsorbedCount() int {
	n := 0
	for _, seqs := range r.Unabsorbed() {
		n += len(seqs)
	}
	return n
}

// NodeExclusions — 노드 하나의 유효한 관측 반영 제외(이슈 #7). 명령의 확정과 화면이 같은 이 값을 보인다.
type NodeExclusions struct {
	NodeID string
	// InHistory — 대상 관측이 이력에 남아 있다. Pruned — 제외한 뒤 이력에서 정리됐다. 건수를 합치지 않는다.
	InHistory, Pruned []merge.ExclusionStatus
}

// AbsorbExclusions — 대상 노드마다의 유효한 반영 제외. 없는 노드는 들지 않는다.
func (r *Result) AbsorbExclusions() []NodeExclusions {
	if r.Merge == nil {
		return nil
	}
	var out []NodeExclusions
	for _, n := range r.Merge.Upstream {
		if len(n.AbsorbExclusions)+len(n.PrunedExclusions) > 0 {
			out = append(out, NodeExclusions{NodeID: n.NodeID, InHistory: n.AbsorbExclusions, Pruned: n.PrunedExclusions})
		}
	}
	return out
}

// FromMerge — 머지(merge.Build의 결과)를 선언과 대조한다(설계안 5.11). 대조 엔진과 노드 · 통신 상대를 잇는 규칙은 스냅샷
// 보고서와 같다. 다른 점은 무엇을 「관측」으로 넣는가이다.
//
//   - **「최근 결과에서 검출」인 항목만 관측이다.** 관리 근거와 관리 여부를 확인할 수 없는 근거는 관측으로(뒤의 것은 그 표지를
//     달아), 제외 근거는 정책 제외로 넣는다. 넣는 근거는 **기준
//     단위의 최근 결과에서 실제로 검출된 것뿐**이다. 같은 시각 결과가 충돌한 단위와 최근 결과를 현재 처리 조건으로 처리하지
//     못한 단위, 반영에서 제외한 관측의 결과를 대신할 결과가 없는 단위는 빠진다. 근거 식별마다 가장 늦은 근거(merge.Item.Current)를 넣으면 최근 결과에서
//     사라진 finding의 지난 근거가 섞여, 지금은 정책 제외만 남은 자산이 관리 자산이 된다. 지난 근거는 머지(Item.Evidence)에
//     이력으로 남는다.
//   - 관측 노드는 자산이든 통신이든 같은 규칙(이름 · 관측 이름 · 흡수 때 남긴 다른 이름)으로 선언 노드에 잇는다. 통신은 관측한
//     노드(src_node_id)와, 수집기가 적었으면 상대 노드(dst_node_id)를 잇고, 상대 주소는 지금처럼 선언의 IP로 잇는다.
//   - 확인 못 함 · 확인 불가인 항목이 선언에 있으면 대조 상태는 UNOBSERVED이고, 그 이유를 Unconfirmed에 단다(결정 1).
//     선언에 없으면 대조에 넣지 않고 Past 목록에 둔다(결정 2).
//   - 노드의 계층(재수집 후보 · 네트워크 미관측)은 기준 단위마다 최근 결과의 덮은 · 빠진 계층으로 센다. 상류 정규화와 같이
//     빠진 계층의 합에서 덮은 계층의 합을 뺀다. 배포본을 알 수 없는 JVM 실패도 빠진 계층으로 든다(그 노드의 JVM 결과가 그
//     계층을 덮었으면 빠진다).
//
// 근거의 스냅샷 위치(reconcile.Source.Snapshot)는 그 원천 결과를 현재 처리 조건으로 재현해 흡수한 관측 가운데, 그 근거를 같은
// finding id · 같은 내용 지문으로 담은 가장 늦은 관측의 스냅샷이다(merge.View.Locations, 설계안 5.11 셋째 단계). 그런 스냅샷이
// 없거나 읽을 수 없으면 원천 노드만 싣고 지문은 비운다. 확정이 그 근거를 계획에 넣지 못하게 막는다.
// networkCollector — 통신을 내는 수집기.
const networkCollector = "network-collector"

// EdgeSideState — 통신의 한쪽에서의 확인 상태(머지 보고서만 채운다).
type EdgeSideState string

const (
	SideDetected    EdgeSideState = "detected-in-latest"   // 그쪽 노드의 최근 결과에서 검출
	SideNotInLatest EdgeSideState = "not-in-latest-result" // 확인 못 함: 그쪽 최근 결과를 처리했지만 거기에 없다
	// SideNewerExcluded — 확인 못 함: 그쪽 network 결과를 담은 관측이 반영에서 제외됐고 대신할 결과가 없다.
	SideNewerExcluded EdgeSideState = "newer-result-excluded"
	SideNoResult      EdgeSideState = "no-side-result" // 확인 못 함: 그쪽 노드에 현재 조건으로 처리한 최근 network 결과가 없다
)

// EdgeSideStates — 통신 하나의 두 쪽(연 쪽 · 받은 쪽).
type EdgeSideStates struct{ Client, Server EdgeSideState }

func FromMerge(v *merge.View, d decl.Declaration) (*Result, error) {
	orgName := d.OrgOrDefault()
	if string(v.Org) != orgName {
		return nil, fmt.Errorf("%w (merge: %s, declaration: %s)", ErrMergeOrg, v.Org, orgName)
	}
	eng, err := reconcile.For(org.ID(orgName))
	if err != nil {
		return nil, err
	}
	m := v.Merged
	out := &Result{Org: orgName, SeenBy: map[string][]string{}, Uncovered: map[string]bool{}, Nodes: len(d.Scope), Merge: v,
		Replay: v.Replay()}
	nodeOf, conflicts := nodeLinker(v.Nodes, m.ResultNames, d.Nodes)
	out.NameConflicts = conflicts

	// 노드의 수집기와 계층.
	covered := map[string]bool{}
	coveredLayers, missingLayers := map[string][]string{}, map[string][]string{}
	var nodeOrder []string
	touch := func(n string) {
		if !slices.Contains(nodeOrder, n) {
			nodeOrder = append(nodeOrder, n)
		}
	}
	for _, u := range m.Units {
		if len(u.Latest) == 0 {
			continue
		}
		n := nodeOf(u.NodeID)
		touch(n)
		if !slices.Contains(out.SeenBy[n], u.Collector) {
			out.SeenBy[n] = append(out.SeenBy[n], u.Collector)
		}
		coveredLayers[n] = append(coveredLayers[n], u.Covered...)
		missingLayers[n] = append(missingLayers[n], u.Missing...)
		if slices.Contains(u.Covered, commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK.String()) {
			covered[n] = true
		}
	}
	for _, g := range m.Gaps {
		n := nodeOf(g.NodeID)
		touch(n)
		missingLayers[n] = append(missingLayers[n], g.MissingLayers...)
	}
	for _, n := range nodeOrder {
		var gaps []string
		for _, l := range missingLayers[n] {
			if !slices.Contains(coveredLayers[n], l) && !slices.Contains(gaps, l) {
				gaps = append(gaps, l)
			}
		}
		slices.Sort(gaps)
		out.AssetGaps = append(out.AssetGaps, gaps...)
		if len(gaps) > 0 {
			if out.AssetGapsByNode == nil {
				out.AssetGapsByNode = reconcile.NodeGaps{}
			}
			out.AssetGapsByNode[n] = gaps
		}
	}

	// 기준 단위의 최근 결과. 대조에 넣는 근거는 여기서 검출된 것뿐이다. **같은 시각 결과가 충돌한 단위와 최근 결과를 현재 처리
	// 조건으로 처리하지 못한 단위는 넣지 않는다.** 항목이 다른 정상 단위에서 검출되어 「검출」이어도, 충돌한 단위의 근거가 섞이면
	// 어느 쪽이 지금 상태인지 모르는 근거가 판정을 바꾼다(예: 정상 단위의 제외 근거를 충돌 단위의 관리 근거가 덮는다). 충돌한
	// 근거는 머지(Item.Evidence)에 이력으로, 충돌은 단위(Unit.Conflict)로 남는다.
	latest := map[merge.SourceID]bool{}
	for _, u := range m.Units {
		if u.Conflict || u.NewerExcluded || u.LatestState != merge.Processed || len(u.Latest) != 1 {
			continue
		}
		latest[u.Latest[0]] = true
	}

	// 항목을 관측 · 정책 제외 · 지난 것으로 가른다.
	var observed []reconcile.Observed
	var excluded []reconcile.Excluded
	var observedEdges []*discoveryv1.ObservedEdge
	type pastEdge struct {
		item merge.Item
		edge *discoveryv1.ObservedEdge
	}
	var pastAssets []PastItem
	var pastEdges []pastEdge
	var history []reconcile.EdgeHistory // 통신 항목마다의 누적 횟수. 등급에는 쓰지 않는다
	for _, it := range m.Items {
		switch it.Kind {
		case merge.ItemAsset:
			key, err := assetKeyOf(it.ItemKey, orgName, nodeOf)
			if err != nil {
				return nil, err
			}
			if it.State != merge.StateDetected {
				pastAssets = append(pastAssets, pastOf(it, key, reconcile.EdgeKey{}))
				continue
			}
			for _, e := range it.Evidence {
				if !latest[e.Detection.Source] {
					continue // 지난 결과의 근거: 이력이지 지금의 관측이 아니다
				}
				s := e.Detection.Summary
				if e.Management != merge.ManagementExcluded {
					observed = append(observed, reconcile.Observed{Key: key, Evidence: s.Evidence, FindingID: s.FindingID, Path: s.Path,
						Fingerprint: s.Fingerprint, JVMs: v.JVMsOf(e.Detection), ManagementUnknown: e.Management == merge.ManagementUnknown, Snapshot: snapshotOf(v, e)})
				} else {
					excluded = append(excluded, reconcile.Excluded{Key: key, Source: reconcile.ExcludedSource{FindingID: s.FindingID,
						Fingerprint: s.Fingerprint, Evidence: s.Evidence, SourceNodeID: e.Detection.NodeID, Pin: pinOf(e)}})
				}
			}
		case merge.ItemEdge:
			oe, err := EdgeFromIdentity(it.ItemKey)
			if err != nil {
				return nil, err
			}
			linkEdgeNodes([]*discoveryv1.ObservedEdge{oe}, nodeOf)
			history = append(history, reconcile.EdgeHistory{Edge: oe, Total: it.Summary.Count, LastNs: it.LastNs})
			if it.State != merge.StateDetected {
				pastEdges = append(pastEdges, pastEdge{it, oe})
				continue
			}
			// 관측으로 넣는 횟수는 자산의 근거처럼 최근 결과의 것뿐이다. 누적은 따로 싣는다(이슈 #18).
			for _, e := range it.Evidence {
				if latest[e.Detection.Source] {
					oe.ObservedCount += e.Detection.Summary.Count
				}
			}
			observedEdges = append(observedEdges, oe)
		}
	}

	declared := declaredAssetKeys(d)
	if out.Assets, err = eng.Reconcile(declared, observed, excluded, out.AssetGapsByNode); err != nil {
		return nil, err
	}
	// 결정 1: 선언 자산이 최근 결과에서 확인되지 않았으면 그 이유를 단다. 결정 2: 선언에 없으면 지난 목록으로.
	isDeclared := map[reconcile.AssetKey]bool{}
	for _, k := range declared {
		isDeclared[k] = true
	}
	// 다른 관측 이름으로 같은 선언 노드에 이어진 항목이 최근 결과에서 검출되었으면, 그 키는 관측된 것이다.
	seen := map[reconcile.AssetKey]bool{}
	for _, r := range out.Assets {
		if r.State != reconcile.Unobserved {
			seen[r.Key] = true
		}
	}
	why := map[reconcile.AssetKey][]string{}
	for _, p := range pastAssets {
		if seen[p.Asset] {
			continue
		}
		if isDeclared[p.Asset] {
			why[p.Asset] = appendNew(why[p.Asset], p.Why...)
		} else {
			out.Past = append(out.Past, p)
		}
	}
	// 제거 기록: 남은 항목에 걸린 것과 제거로 빠진 항목의 것을 자산 키마다 모은다. 근거 계산식 merge-v1의 입력이다 —
	// 제거 · 취소가 새로 걸려도 관측 지문은 그대로라, 이것을 세지 않으면 판정 서명이 그 변화를 넘긴다.
	removals := map[reconcile.AssetKey][]int64{}
	for _, it := range slices.Concat(m.Items, m.Removed) {
		if it.Kind != merge.ItemAsset || it.Removal == nil {
			continue
		}
		key, err := assetKeyOf(it.ItemKey, orgName, nodeOf)
		if err != nil {
			return nil, err
		}
		for _, seq := range it.Removal.Seqs {
			if !slices.Contains(removals[key], seq) {
				removals[key] = append(removals[key], seq)
			}
		}
	}
	for i, r := range out.Assets {
		if seqs := removals[r.Key]; len(seqs) > 0 {
			slices.Sort(seqs)
			r.Removals = seqs
			out.Assets[i].Removals = seqs
		}
		if r.State == reconcile.Confirmed && r.Managed == reconcile.ExcludedByPolicy {
			out.PolicyConflicts = append(out.PolicyConflicts, r)
		}
		if r.State == reconcile.Unobserved && len(why[r.Key]) > 0 {
			out.Assets[i].Unconfirmed = sorted(why[r.Key])
		}
	}

	ResolveEdgeDsts(observedEdges, d.Nodes)
	declaredEdges, declaredKeys := declaredEdgesOf(d)
	scope := scopeOf(d)
	if out.Edges, err = eng.ReconcileEdgesBySide(declaredEdges, observedEdges, scope, nil); err != nil {
		return nil, err
	}
	out.UnconfirmedEdges = reconcile.UnconfirmedEdges(observedEdges, scope)
	seenEdge := map[reconcile.EdgeKey]bool{}
	for _, e := range out.Edges {
		if e.Observed() {
			seenEdge[e.Key] = true
		}
	}
	edgeWhy := map[reconcile.EdgeKey][]string{}
	for _, p := range pastEdges {
		ResolveEdgeDsts([]*discoveryv1.ObservedEdge{p.edge}, d.Nodes)
	}
	reconcile.MarkEdgeHistory(org.ID(orgName), out.Edges, history, scope)
	for _, p := range pastEdges {
		k, ok := reconcile.EdgeKeyOf(org.ID(orgName), p.edge, scope)
		if ok && seenEdge[k] {
			continue
		}
		if ok && declaredKeys[k] {
			edgeWhy[k] = appendNew(edgeWhy[k], p.item.Why...)
			continue
		}
		if !ok {
			k = reconcile.EdgeKey{}
		}
		out.Past = append(out.Past, pastOf(p.item, reconcile.AssetKey{}, k))
	}
	for i, e := range out.Edges {
		if e.State == reconcile.Unobserved && len(edgeWhy[e.Key]) > 0 {
			out.Edges[i].Unconfirmed = sorted(edgeWhy[e.Key])
		}
	}

	// 통신의 쪽별 확인 상태(이슈 #5 요구 4-j). 쪽마다 그쪽 노드의 최근 결과로 정하고, 하나의 구간으로 합치지 않는다. 그쪽 노드에
	// 현재 조건으로 처리한 최근 network 결과가 없으면(캡처 실패 · 결과 없음) 「그쪽 결과 없음」이고, 이것도 확인 못 함이다.
	netChecked, netExcluded := map[string]bool{}, map[string]bool{}
	for _, u := range m.Units {
		if u.Collector == networkCollector && u.NewerExcluded {
			netExcluded[nodeOf(u.NodeID)] = true
			continue
		}
		if u.Collector == networkCollector && !u.Conflict && u.LatestState == merge.Processed && len(u.Latest) == 1 {
			netChecked[nodeOf(u.NodeID)] = true
		}
	}
	side := func(seen bool, node string) EdgeSideState {
		switch {
		case seen:
			return SideDetected
		case netExcluded[node]:
			return SideNewerExcluded
		case netChecked[node]:
			return SideNotInLatest
		default:
			return SideNoResult
		}
	}
	for _, e := range out.Edges {
		if out.EdgeSides == nil {
			out.EdgeSides = map[reconcile.EdgeKey]EdgeSideStates{}
		}
		out.EdgeSides[e.Key] = EdgeSideStates{Client: side(e.SeenByClient, e.Key.Src), Server: side(e.SeenByServer, e.Key.Dst)}
	}

	out.tally(d, covered, len(declared), len(declaredKeys))
	return out, nil
}

// UnobservedSplit — UNOBSERVED 자산을 일반과 확인 못 함 · 확인 불가(Unconfirmed가 있는 것)로 나눈다. 두 수의 합은
// [Result.Counts]의 unobserved와 같다(설계안 5.11 결정 1). 스냅샷 보고서에서는 unconfirmed가 늘 0이다.
func (r *Result) UnobservedSplit() (plain, unconfirmed int) {
	for _, rec := range r.Assets {
		if rec.State != reconcile.Unobserved {
			continue
		}
		if len(rec.Unconfirmed) > 0 {
			unconfirmed++
		} else {
			plain++
		}
	}
	return
}

func pastOf(it merge.Item, a reconcile.AssetKey, e reconcile.EdgeKey) PastItem {
	return PastItem{Kind: it.Kind, Asset: a, Edge: e, ItemKey: it.ItemKey, Managed: it.Managed, Management: it.Management, State: it.State,
		Why: slices.Clone(it.Why), LastNs: it.LastNs}
}

// assetKeyOf — 머지 자산 항목의 키(원천 노드 · 런타임 · 구성 요소)를 선언 노드로 이은 대조의 키로.
func assetKeyOf(itemKey, orgName string, nodeOf func(string) string) (reconcile.AssetKey, error) {
	parts := strings.Split(itemKey, "\x1f")
	if len(parts) != 3 {
		return reconcile.AssetKey{}, fmt.Errorf("an asset item key with %d parts: %q", len(parts), itemKey)
	}
	return reconcile.AssetKey{Org: org.ID(orgName), NodeID: nodeOf(parts[0]), Runtime: parts[1], Component: parts[2]}, nil
}

// EdgeFromIdentity — 상류 normalize.EdgeIdentity를 관측 기록으로 되살린다. v0.41.0(상류 v0.29.0)부터 그 키는 안정 칸 전부(관측
// 노드 · 상대 노드 · 상대 주소 · 포트 · 프로토콜 · 역할 · 탐지 방법 · 협상 그룹 · 암호군 · 앱 키 · 앱 키 종류)의 JSON 배열이다. 옛
// 키(「|」 이음)는 머지가 원문으로 새 키로 옮긴 뒤에만 여기 온다(merge/edgekey.go). 옮기지 못한 옛 키는 거절한다. 되살린 기록의
// 키가 원래 키와 같지 않으면 거절한다 - 대조가 엉뚱한 통신을 보게 하느니 멈춘다. 횟수와 시각은 키에 없으므로 비어 있다.
func EdgeFromIdentity(id string) (*discoveryv1.ObservedEdge, error) {
	if !merge.IsCurrentEdgeKey(id) {
		return nil, fmt.Errorf("an edge identity that is not a current edge key: %q", id)
	}
	var p []string
	if err := json.Unmarshal([]byte(id), &p); err != nil {
		return nil, fmt.Errorf("an edge identity that is not a JSON array: %q", id)
	}
	port, err := strconv.ParseUint(p[3], 10, 32)
	if err != nil {
		return nil, fmt.Errorf("an edge identity with port %q: %q", p[3], id)
	}
	proto, ok1 := discoveryv1.NetworkProtocol_value[p[4]]
	role, ok2 := discoveryv1.EdgeRole_value[p[5]]
	method, ok3 := commonv1.DetectionMethod_value[p[6]]
	if !ok1 || !ok2 || !ok3 {
		return nil, fmt.Errorf("an edge identity with unknown enum names: %q", id)
	}
	oe := &discoveryv1.ObservedEdge{SrcNodeId: p[0], DstNodeId: p[1], DstAddr: p[2], Port: uint32(port),
		Protocol: discoveryv1.NetworkProtocol(proto), Role: discoveryv1.EdgeRole(role), DetectionMethod: commonv1.DetectionMethod(method),
		NegotiatedGroup: p[7], Cipher: p[8], AppKey: p[9], AppKeyKind: p[10]}
	if normalize.EdgeIdentity(oe) != id {
		return nil, fmt.Errorf("an edge identity that does not round-trip: %q", id)
	}
	return oe, nil
}

func appendNew(dst []string, src ...string) []string {
	for _, s := range src {
		if !slices.Contains(dst, s) {
			dst = append(dst, s)
		}
	}
	return dst
}

func sorted(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

// snapshotOf — 검출 하나의 스냅샷 위치. 원천 노드는 늘 싣고, 지문과 규칙 판은 그 근거를 같은 finding id · 같은 내용으로
// 담은 읽을 수 있는 스냅샷이 있을 때만 싣는다(merge.View.LocationOf).
func snapshotOf(v *merge.View, e merge.Evidence) reconcile.SnapshotLocation {
	d := e.Detection
	loc := reconcile.SnapshotLocation{SourceNodeID: d.NodeID, Pin: pinOf(e)}
	if l, ok := v.LocationOf(d); ok {
		loc.Digest, loc.DigestV2, loc.RulesetVersion = l.Digest, l.DigestV2, l.RulesetVersion
	}
	return loc
}

// pinOf — 머지 근거를 낸 보존 기록. 세션 파일이 이것을 들어, 확정한 판정의 근거를 그때 쓴 원천 결과 · 처리 조건 · 관측으로만
// 되짚는다(merge.View.Judged).
func pinOf(e merge.Evidence) *reconcile.EvidencePin {
	return &reconcile.EvidencePin{Result: e.Detection.Source.String(), ProcessingKey: e.Detection.ProcessingKey,
		Observations: slices.Clone(e.Observations)}
}
