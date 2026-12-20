// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package report — 여러 노드의 관측 결과를 모아 선언과 대조한 것.
//
// **계산만 한다.** 명령은 이것을 글로 찍고 화면은 표로 그린다 — 계산이 두 곳에 있으면 화면과
// 명령이 다른 답을 내는 날이 오고, 그때 어느 쪽이 맞는지 아무도 모른다.
//
// 대조 자체는 `reconcile`이 한다. 여기가 맡는 것은 **여러 결과를 레인으로 가르고, 관측
// IP를 노드로 잇고, 무엇을 못 봤는지 세는 것** — 한 대짜리 경로(`pqcaton-decide`)에는
// 없고 여러 노드를 모을 때만 생기는 일이다.
package report

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// Result — 대조 한 판의 결과.
type Result struct {
	Org string
	// SeenBy — 노드 → 그 노드를 본 collector들. **누가 무엇을 봤는지**가 없으면 「관측 안 됨」과
	// 「관측하지 못함」을 가를 수 없다.
	SeenBy map[string][]string
	// Uncovered — 스코프에 있으나 네트워크 계층을 관측하지 못한 노드. **부재가 아니라 미관측**이다.
	Uncovered map[string]bool
	// AssetGaps — 완전성 맵의 미커버 계층을 노드 구분 없이 합친 것. 보이는 데만 쓴다([Result.GapLayers]).
	AssetGaps []string
	// AssetGapsByNode — 노드 → 그 노드에서 빠진 계층. UNOBSERVED를 재수집 후보로 가르는 입력은
	// 이것이다. 합친 목록으로 가르면 다른 노드의 갭이 이 노드의 자산을 후보로 만든다.
	AssetGapsByNode reconcile.NodeGaps

	Assets []reconcile.Reconciled
	Edges  []reconcile.ReconciledEdge
	// UnconfirmedEdges — 수집기가 어느 쪽이 연결을 열었는지 확인하지 못한 기록. 선언과 대조하지 않고 따로 보인다.
	UnconfirmedEdges []reconcile.UnconfirmedEdge
	// Snapshots — 원천 노드마다 정규화한 스냅샷의 위치(원천 노드 · v1 지문 · 규칙 판). **관리 자산이 하나도 없는 노드도
	// 든다.** 정책이 노드의 자산을 모두 뺀 것도 정책 변경의 결과이므로, 상류 확인(upstream.Refs)은 자산의 근거가 아니라
	// 이것을 본다. 원천 노드의 순서는 결과를 읽은 순서다.
	Snapshots []reconcile.SnapshotLocation
	// PolicyConflicts — 선언은 관리 대상으로 적었는데 정책이 뺀 자산(CONFIRMED + EXCLUDED_BY_POLICY).
	// **둘이 어긋난 것이고, 어느 쪽을 고칠지는 기계가 정하지 않는다.** 경고문이 자산 식별자·원천 노드·
	// 앱 식별자 전부를 값으로 알린다 - 사람이 정책 파일에서 그 식별자에 걸리는 줄을 찾는다.
	PolicyConflicts []reconcile.Reconciled

	// 센 것. 화면과 글이 같은 수를 말하게 한다.
	//
	// ObservedAssets — **관측된 자산 전부**(대조 축이 UNOBSERVED가 아닌 것, 고유 자산 기준). 정책이
	// 뺀 것도 든다 - 보았으므로. 관리 근거의 수로 세면 머리에서 「관측 2」라 하고 바로 아래에서
	// 「openssl 4」라 하는 리포트가 나온다. 제외를 부재로 세는 것이고, 이 판이 닫으려는 바로 그 결함이다.
	// ManagedAssets — 그 가운데 관리 대상(MANAGED). 계획에 들 수 있는 것의 수다.
	ObservedAssets int
	ManagedAssets  int
	// ObservedEdges — 관측된 엣지의 수(방향 · 포트 · 프로토콜이 같은 것은 하나). 연 쪽과 받은 쪽이 따로 낸 기록은 한 엣지다.
	// 역할을 확인하지 못한 기록(UnconfirmedEdges)은 세지 않는다.
	ObservedEdges  int
	DeclaredAssets int
	DeclaredEdges  int
	Nodes          int

	// JCAUnconfirmed — JCA 결과가 있는데 그 provider별 PQC 서비스 목록(pqcota:jca.pqc_services, 상류 v0.10.6)이 없는
	// 노드(선언 이름, 결과를 읽은 순서). 옛 수집기의 결과일 수도, provider를 보지 못한 수집일 수도 있어 **판을 단정하지 않는다.**
	// JCA 결과가 아예 없는 노드는 들지 않는다(그것은 JCA를 관측하지 않은 것이다).
	JCAUnconfirmed []string

	// Merge — 머지 기반 대조(FromMerge)면 그 머지. 버전 · 처리 조건 · 상류 상태(흡수하지 않은 관측, 원문 조회 불가)를 든다.
	// 스냅샷 보고서(BuildWith)면 nil이다.
	Merge *merge.View
	// Replay — 과거 머지를 재현한 보고서(FromReplay, 이슈 #13)면 그 재현. **열람 전용이다**: 세션 · 재검토 · 확정은 이것을 거절한다
	// (merge.ErrReplayReadOnly). Merge는 같은 재현의 View다.
	Replay *merge.ReplayView
	// EdgeSides — 머지 보고서에서 통신마다 두 쪽의 확인 상태(이슈 #5 요구 4-j). 스냅샷 보고서에서는 비어 있다.
	EdgeSides map[reconcile.EdgeKey]EdgeSideStates
	// Past — 머지 기반 대조에서 최근 결과에서 검출하지 못한 미선언 항목(설계안 5.11 결정 2). 대조 상태가 없고 필수 판정에
	// 들지 않는다.
	Past []PastItem

	// Skipped — 읽지 못한 결과 파일. **알리지 않고 넘기지 않는다** — 빠진 노드를 모르면
	// 「관측 안 됨」과 「못 읽음」이 뒤섞인다.
	Skipped []string
}

// Build — 결과 디렉터리와 선언을 받아 대조한다. 자산 스코프 정책 없이.
func Build(dir string, d decl.Declaration) (*Result, error) { return BuildWith(dir, d, nil) }

// BuildWith — 자산 스코프 정책을 걸어 대조한다.
//
// **정책은 상류 적재와 같은 것을 건다.** 적재는 정책이 뺀 finding을 스냅샷에서 제거하므로, 여기서
// 정책 없이 정규화하면 스냅샷 지문이 상류와 어긋나 되짚기가 실패한다. 정책 유무는 추정하지 않는다 —
// 두 명령은 독립이라 「여기 없으면 저기도 없었을 것」이 서지 않는다. 그 정책 파일(scope-assets.csv)은
// 이 리포의 자산 스코프 화면이 만드는 것이라 같은 것을 걸 수 있다.
func BuildWith(dir string, d decl.Declaration, policy *scope.AssetPolicy) (*Result, error) {
	orgName := d.OrgOrDefault()
	eng, err := reconcile.For(org.ID(orgName))
	if err != nil {
		return nil, err
	}
	results, skipped, err := LoadResults(dir)
	if err != nil {
		return nil, err
	}

	out := &Result{
		Org: orgName, SeenBy: map[string][]string{}, Uncovered: map[string]bool{},
		Nodes: len(d.Scope), Skipped: skipped,
	}

	// 관측 자산(openssl)과 관측 엣지(network)를 레인별로 가른다.
	var observedAssets []reconcile.Observed
	var excludedAssets []reconcile.Excluded
	var observedEdges []*discoveryv1.ObservedEdge
	covered := map[string]bool{}
	// **원천 노드별로 모아 상류 적재와 같은 경로로 정규화한다.** 전에는 결과 파일 하나마다
	// 정규화하고 네트워크 결과는 비켜 두었다. 그러면 스냅샷의 모양이 상류와 달라(엣지·완전성이
	// 없다) 지문이 같을 수 없고, 상류가 따로 저장한 원천 노드 둘을 선언 노드 하나로 합치면 어느
	// 쪽 지문과도 맞지 않는 스냅샷이 된다. 원천 노드(봉투의 target_node_id)가 묶는 단위이고,
	// 선언 노드(ResolveAssetNode)는 대조의 이름이다 — 두 축이 다르다.
	bySource := map[string][]*discoveryv1.CollectionResult{}
	var sourceOrder []string
	for _, res := range results {
		src := res.GetEnvelope().GetTargetNodeId()
		if src == "" {
			out.Skipped = append(out.Skipped, res.GetEnvelope().GetCollectorId()+": no target node in the envelope")
			continue
		}
		if _, ok := bySource[src]; !ok {
			sourceOrder = append(sourceOrder, src)
		}
		bySource[src] = append(bySource[src], res)
	}
	for _, src := range sourceOrder {
		group := bySource[src]
		node := ResolveAssetNode(group[0], d.Nodes)
		for _, res := range group {
			out.SeenBy[node] = append(out.SeenBy[node], res.GetEnvelope().GetCollectorId())
			if jcaServicesUnconfirmed(res) && !slices.Contains(out.JCAUnconfirmed, node) {
				out.JCAUnconfirmed = append(out.JCAUnconfirmed, node)
			}
			// NETWORK 계층을 **실제로 커버**했으면 covered — 서버 전용 노드는 client 엣지가 0이어도
			// 관측은 수행됐다(collector 미설치가 아니라 강등만 미커버).
			if (len(res.GetObservedEdges()) > 0 || HasNetworkLayer(res)) && NetworkCovered(res) {
				covered[node] = true
			}
		}
		// 상류 normalize.Normalize 그대로 — 파서를 따로 적으면 그중 하나는 반드시 다르게 읽는다.
		// 스냅샷 id는 상류 것을 흉내 내지 않는다. 되짚는 기준은 id가 아니라 v1 지문이다.
		snap, err := normalize.Normalize(group, "snap:"+src, src, normalize.RulesetVersion, history.NewMemStore(), policy)
		if err != nil {
			return nil, fmt.Errorf("normalizing %s: %w", src, err)
		}
		out.Snapshots = append(out.Snapshots, reconcile.SnapshotLocation{SourceNodeID: src,
			Digest: history.ContentHashV1(snap), DigestV2: history.ContentHashV2(snap), RulesetVersion: snap.RulesetVersion})
		observedAssets = append(observedAssets, eng.AssetsFromSnapshotAs(snap, node)...)
		// **정책이 뺀 것을 알려면 정책 없이 한 번 더 정규화해야 한다.** 정책은 Normalize 안에서
		// 걸리고 제외분은 개수만 남기 때문이다. 관리 근거는 위의 snap(상류와 지문이 같은 것)에서
		// 나오고, 이 스냅샷은 제외분을 찾는 데만 쓴다 - 어디에도 적재되지 않은 스냅샷의 지문은
		// 아무것도 가리키지 않는다. 비용이 두 배인 것은 안다; 상류가 제외분을 돌려주면 없어진다.
		if policy != nil {
			all, err := normalize.Normalize(group, "snap:"+src, src, normalize.RulesetVersion, history.NewMemStore(), nil)
			if err != nil {
				return nil, fmt.Errorf("normalizing %s without the policy: %w", src, err)
			}
			excludedAssets = append(excludedAssets, eng.ExcludedFromSnapshotAs(all, node, policy)...)
		}
		observedEdges = append(observedEdges, snap.Edges...)
		gaps := reconcile.GapLayers(snap)
		out.AssetGaps = append(out.AssetGaps, gaps...)
		if len(gaps) > 0 {
			if out.AssetGapsByNode == nil {
				out.AssetGapsByNode = reconcile.NodeGaps{}
			}
			out.AssetGapsByNode[node] = append(out.AssetGapsByNode[node], gaps...)
		}
	}

	declaredAssets := declaredAssetKeys(d)
	if out.Assets, err = eng.Reconcile(declaredAssets, observedAssets, excludedAssets, out.AssetGapsByNode); err != nil {
		return nil, err
	}
	// 선언과 정책이 어긋난 자산. 대조는 CONFIRMED로 맞게 읽었고(보았다), 관리 축이 그것을 정책이
	// 뺐다고 알린다. 여기서 모아 두면 리포트가 「보지 못했다」 대신 어긋남을 알린다.
	for _, r := range out.Assets {
		if r.State == reconcile.Confirmed && r.Managed == reconcile.ExcludedByPolicy {
			out.PolicyConflicts = append(out.PolicyConflicts, r)
		}
	}

	// 관측 IP → 스코프 노드 잇기(§1.4). 이어지면 CONFIRMED로 잡히고, 안 되면 off-scope다. 기록의 상대 주소를 잇는 것이라
	// 받은 쪽 기록(상류 v0.18.0부터)에서는 연결을 연 노드가 이어진다.
	ResolveEdgeDsts(observedEdges, d.Nodes)

	declaredEdges, declaredKeys := declaredEdgesOf(d)
	scope := scopeOf(d)
	if out.Edges, err = eng.ReconcileEdgesBySide(declaredEdges, observedEdges, scope, nil); err != nil {
		return nil, err
	}
	out.UnconfirmedEdges = reconcile.UnconfirmedEdges(observedEdges, scope)

	out.tally(d, covered, len(declaredAssets), len(declaredKeys))
	return out, nil
}

// declaredAssetKeys — 선언의 자산을 대조의 키로.
func declaredAssetKeys(d decl.Declaration) []reconcile.AssetKey {
	out := make([]reconcile.AssetKey, 0, len(d.Assets))
	for _, a := range d.Assets {
		out = append(out, reconcile.AssetKey{Org: org.ID(d.OrgOrDefault()), NodeID: a.Node, Runtime: a.Runtime, Component: a.Component})
	}
	return out
}

// declaredEdgesOf — 선언의 줄마다 어느 노드의 기대인지를 함께 넘긴다. 같은 통신에 여는 쪽 줄과 받는 쪽 줄이 따로 있어도
// 통신은 한 건이다(keys).
func declaredEdgesOf(d decl.Declaration) (edges []reconcile.DeclaredEdge, keys map[reconcile.EdgeKey]bool) {
	keys = map[reconcile.EdgeKey]bool{}
	for _, e := range d.Edges {
		de := reconcile.DeclaredEdge{Key: reconcile.EdgeKey{
			Org: org.ID(d.OrgOrDefault()), Src: e.Src, Dst: e.Dst, Port: e.Port, Proto: e.Proto}}
		switch e.ExpectAt {
		case decl.ExpectSrc:
			de.Side = reconcile.DeclAtSrc
		case decl.ExpectDst:
			de.Side = reconcile.DeclAtDst
		}
		edges = append(edges, de)
		keys[de.Key] = true
	}
	return edges, keys
}

func scopeOf(d decl.Declaration) map[string]bool {
	scope := map[string]bool{}
	for _, n := range d.Scope {
		scope[n] = true
	}
	return scope
}

// tally — 대조가 끝난 뒤 미관측 노드 · 재수집 후보 · 센 것을 채운다. 스냅샷 보고서와 머지 기반 대조가 같이 쓴다.
func (out *Result) tally(d decl.Declaration, covered map[string]bool, declaredAssets, declaredEdges int) {
	for _, n := range d.Scope {
		if !covered[n] {
			out.Uncovered[n] = true
		}
	}
	// 재수집 후보는 노드별 근거로 건다: 네트워크 계층을 관측하지 못한 노드가 선언한 쪽에서 보지 못한 통신이다.
	reconcile.MarkEdgeRescan(out.Edges, out.Uncovered)
	for _, rec := range out.Assets {
		if rec.State != reconcile.Unobserved {
			out.ObservedAssets++
			if rec.Managed == reconcile.Managed {
				out.ManagedAssets++
			}
		}
	}
	for _, e := range out.Edges {
		if e.Observed() {
			out.ObservedEdges++
		}
	}
	out.DeclaredAssets, out.DeclaredEdges = declaredAssets, declaredEdges
}

// Counts — 3-상태별 자산 수와 자동통과 후보 수.
func (r *Result) Counts() (confirmed, undeclared, unobserved int) {
	for _, rec := range r.Assets {
		switch rec.State {
		case reconcile.Confirmed:
			confirmed++
		case reconcile.Undeclared:
			undeclared++
		case reconcile.Unobserved:
			unobserved++
		}
	}
	return
}

// Postures — 엣지 등급 합계(🟢 PQC · 🔴 고전 · ⚪ 불명).
func (r *Result) Postures() (pqc, classical, unknown int) {
	for _, e := range r.Edges {
		switch e.Posture {
		case discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID:
			pqc++
		case discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL:
			classical++
		default:
			unknown++
		}
	}
	return
}

// SeenNodes — collector가 본 노드 이름, 정렬해서.
func (r *Result) SeenNodes() []string {
	out := make([]string, 0, len(r.SeenBy))
	for n := range r.SeenBy {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// UncoveredNodes — 통신을 관측하지 못한 노드, 정렬해서.
func (r *Result) UncoveredNodes() []string {
	out := make([]string, 0, len(r.Uncovered))
	for n := range r.Uncovered {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// ObservedByRuntime — 런타임별 관측 자산 수. 「무엇을 실제로 쓰고 있나」를 한 줄로 나타낸다.
func (r *Result) ObservedByRuntime() map[string]int {
	out := map[string]int{}
	for _, rec := range r.Assets {
		if rec.State == reconcile.Confirmed || rec.State == reconcile.Undeclared {
			out[rec.Key.Runtime]++
		}
	}
	return out
}

// GapLayers — 못 본 계층, 중복 없이 정렬해서.
func (r *Result) GapLayers() []string { return Uniq(r.AssetGaps) }

// ── 입력 ───────────────────────────────────────────────────────────────────

// LoadResults — 노드들이 낸 CollectionResult를 읽는다. **상류의 공식 디코더를 쓴다.**
//
// 전에는 `*.json`만 골라 파일 하나를 객체 하나로 읽었다. 그래서 JVM 수집기가 내는
// `*.jsonl`(한 줄에 결과 하나 — 노드에 JVM이 여럿일 수 있다)을 통째로 못 봤고, 그 노드의
// JCA 자산이 「관측 안 됨」으로 올라왔다. 아무것도 실패하지 않았다 — 종단을 돌려 보고서야
// 드러났다. 상류가 「소비자마다 파서를 따로 적으면 그중 하나는 반드시 다르게 읽는다」며
// 디코더를 리포 밖에서 쓰라고 공개해 두었는데, 이 리포가 바로 그 하나였다.
//
// **한 파일이 깨졌다고 전부 멈추지 않는다.** 다만 알리지 않고 넘기지도 않는다 — 빠진 노드를
// 모르면 「관측 안 됨」과 「못 읽음」이 뒤섞인다.
func LoadResults(dir string) (out []*discoveryv1.CollectionResult, skipped []string, err error) {
	out, flaws := resultio.LoadDir(dir)
	for _, f := range flaws {
		skipped = append(skipped, filepath.Base(f.Path)+": "+f.Error())
	}
	return out, skipped, nil
}

// ResolveEdgeDsts — 관측 상대의 IP를 스코프 노드로 바꾼다(§1.4).
//
// **잘못 이으면 CONFIRMED여야 할 통신이 UNDECLARED로 올라온다** — 오류가 아니라 그럴듯한
// 결과라 눈으로는 안 잡힌다(IC-R8). 이미 이어진 것은 덮지 않는다.
// jcaServicesUnconfirmed — 결과의 CBOM에 JCA 구성 요소가 있는데 PQC 서비스 목록 속성이 없는가.
func jcaServicesUnconfirmed(res *discoveryv1.CollectionResult) bool {
	var doc struct {
		Components []struct {
			Properties []struct{ Name, Value string } `json:"properties"`
		} `json:"components"`
	}
	if json.Unmarshal(res.GetCbomCyclonedx(), &doc) != nil {
		return false
	}
	for _, c := range doc.Components {
		jca, listed := false, false
		for _, p := range c.Properties {
			switch {
			case p.Name == "pqcota:crypto_runtime" && p.Value == "jca":
				jca = true
			case p.Name == "pqcota:jca.pqc_services":
				listed = true
			}
		}
		if jca && !listed {
			return true
		}
	}
	return false
}

// ResolveAssetNode — 관측 결과 하나가 **선언의 어느 노드**의 것인가.
//
// 자산 대조는 노드 이름이 글자 그대로 같아야 맞는다. 그런데 collector는 자기가 붙인
// id(`node:<해시>`)나 호스트명으로 보낸다 — 이름이 서로 다르면 선언한 자산은 전부 미관측으로,
// 관측된 자산은 전부 UNDECLARED로 올라온다. **막히지 않고 그럴듯하게 틀린다.**
//
// 그래서 봉투가 들고 온 이름들(대상 노드 id · fqdn · 짧은 호스트명 · machine-id)을 선언의
// 이름 및 「관측 이름」(`observed_as`)과 맞대 본다. 대소문자는 가리지 않는다 — 호스트명은
// 오는 길에 대소문자가 곧잘 바뀐다.
//
// **어디에도 안 걸리면 관측이 부른 이름을 그대로 쓴다.** 화면이 그 이름으로 UNDECLARED를
// 올리므로, 사람이 그것을 보고 「관측 이름」에 적어 넣을 수 있다. 여기서 억지로 하나를
// 고르면 남의 노드 자산이 붙는다.
func ResolveAssetNode(res *discoveryv1.CollectionResult, nodes []decl.Node) string {
	id := res.GetEnvelope().GetTargetNodeId()
	m := res.GetEnvelope().GetMachine()
	if name, ok := resolveNode([]string{id, m.GetFqdn(), shortHost(m.GetFqdn()), m.GetMachineId(), m.GetSelfAssignedId()}, nodes); ok {
		return name
	}
	return id
}

// resolveNode — 관측이 부른 이름들(seen, 앞의 것이 먼저)을 선언 노드에 맞댄다. 스냅샷 보고서와 머지 기반 대조가 같은
// 규칙을 쓴다. 어디에도 안 걸리면 ok가 거짓이다.
func resolveNode(seen []string, nodes []decl.Node) (string, bool) {
	// **이름이 관측 이름보다 우선한다.** 그리고 겹친 관측 이름은 먼저 적힌 노드가 가진다 —
	// 겹친다는 사실 자체는 `decl.Check`가 짚는다(ObservedAsTwice). 여기서 뒤에 적힌
	// 것으로 뒤집으면 같은 파일이 순서만 바뀌어도 자산이 다른 노드에 붙는다.
	byName := map[string]string{}
	claim := func(key, name string) {
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" {
			return
		}
		if _, taken := byName[key]; !taken {
			byName[key] = name
		}
	}
	for _, n := range nodes {
		claim(n.Name, strings.TrimSpace(n.Name))
	}
	for _, n := range nodes {
		for _, a := range n.ObservedAs {
			claim(a, strings.TrimSpace(n.Name))
		}
	}
	for _, s := range seen {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if name, ok := byName[strings.ToLower(s)]; ok {
			return name, true
		}
	}
	return "", false
}

// shortHost — `web-gw.corp.example`의 `web-gw`. 선언에는 짧은 이름을 적고 관측은 fqdn으로
// 오는 것이 흔하다.
func shortHost(fqdn string) string {
	if i := strings.Index(fqdn, "."); i > 0 {
		return fqdn[:i]
	}
	return fqdn
}

func ResolveEdgeDsts(edges []*discoveryv1.ObservedEdge, nodes []decl.Node) {
	ip2node := map[string]string{}
	for _, n := range nodes {
		for _, ip := range n.IPs {
			ip2node[ip] = n.Name
		}
	}
	for _, e := range edges {
		if e.GetDstNodeId() != "" {
			continue
		}
		host := e.GetDstAddr()
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.TrimSpace(host)
		// 받은 쪽 기록의 상대는 포트 없는 IP이고, IPv4 연결을 IPv6 소켓으로 받으면 `::ffff:10.0.0.1`로 적힌다.
		if a, err := netip.ParseAddr(host); err == nil && a.Is4In6() {
			host = a.Unmap().String()
		}
		if node, ok := ip2node[host]; ok {
			e.DstNodeId = node
		}
	}
}

// NetworkCovered — NETWORK 계층을 실제로 캡처했는가. **강등은 커버가 아니다** — 세면 못 본
// 노드가 「봤다」가 되어 토폴로지의 점선이 실선이 된다.
func NetworkCovered(res *discoveryv1.CollectionResult) bool {
	for _, l := range res.GetCompleteness().GetLayersCovered() {
		if l == commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK {
			return true
		}
	}
	return false
}

// HasNetworkLayer — 네트워크 레인의 결과인가. 레인 분류용이라 **강등도 포함**한다.
func HasNetworkLayer(res *discoveryv1.CollectionResult) bool {
	if NetworkCovered(res) {
		return true
	}
	for _, l := range res.GetCompleteness().GetLayersMissing() {
		if l == commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK {
			return true
		}
	}
	return false
}

// Uniq — 중복을 지우되 **처음 순서를 지키고 입력을 덮지 않는다.**
func Uniq(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// LayerLabel — 관측 계층 이름을 **사람이 읽는 말로.**
//
// 상류(pqcota)의 enum 상수가 그대로 화면에 뜨면(`COLLECTION_LAYER_ARTIFACT`) 읽는
// 사람은 무엇을 못 봤다는 것인지 알 수 없다. 계층은 **관측이 어디서 왔나**를 말하므로,
// 그것을 그대로 적는다.
//
// **원래 이름을 괄호에 남긴다.** pqcota의 문서와 로그는 그 이름을 쓰므로, 옮기기만
// 하면 두 쪽을 잇지 못한다. 모르는 값은 그대로 낸다 — 상류에 계층이 늘었을 때
// 알리지 않고 「불명」으로 뭉개지 않는다.
func LayerLabel(name string) string {
	short := strings.TrimPrefix(name, "COLLECTION_LAYER_")
	switch short {
	case "SOURCE":
		return "source code (SOURCE)"
	case "ARTIFACT":
		return "build artifacts — binaries and packages (ARTIFACT)"
	case "PROCESS":
		return "running processes (PROCESS)"
	case "NETWORK":
		return "actual traffic (NETWORK)"
	case "JVM_INTROSPECTION":
		return "inside the JVM — JCA (JVM_INTROSPECTION)"
	case "CNG_INTROSPECTION":
		return "registered CNG providers on the machine (CNG_INTROSPECTION)"
	}
	return name
}
