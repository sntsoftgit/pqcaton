// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package reconcile

import (
	"net"
	"slices"
	"sort"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
)

// EdgeKey — 통신 엣지 동일성(§2 CommunicationEdge.ID: src·dst·port·proto 정준).
type EdgeKey struct {
	// Org — 자산 식별자와 같은 이유로 동일성의 일부다([AssetKey]).
	Org   org.ID
	Src   string
	Dst   string // 스코프 노드 ID(이어짐) 또는 원시 주소(못 이음=off-scope)
	Port  uint32
	Proto string // TLS | SSH | QUIC | ""
}

// ReconciledEdge — 한 통신 엣지의 대조 결과(§3.3 엣지판 + 인벤토리 설계 §6 posture 오버레이).
type ReconciledEdge struct {
	Key             EdgeKey
	State           State                      // CONFIRMED | UNDECLARED | UNOBSERVED
	Confidence      float64                    // §3.5 (상태 + 관측 evidence)
	Posture         discoveryv1.QuantumPosture // 관측 엣지의 대표 등급: 협상된 그룹 가운데 가장 약한 것(고전 → 불명 → PQC). 미관측이면 UNSPECIFIED
	Group           string                     // 대표 등급의 그룹 가운데 이름순으로 처음 것(표시용). 모두는 Groups에 있다
	Groups          []EdgeGroup                // 최근 결과에서 협상된 그룹 모두. 약한 등급부터, 같은 등급은 이름순(이슈 #18)
	Earlier         []EdgeGroup                // 지난 결과에만 있는 협상. 머지 기반 대조에서만 채우고 등급에 넣지 않는다([MarkEdgeHistory])
	NeedsReview     bool                       // UNDECLARED·UNOBSERVED·off-scope는 사람 판정 필수
	RescanCandidate bool                       // UNOBSERVED인데 네트워크 계층 갭으로 설명됨(§2.6)
	OffScopeDst     bool                       // dst가 스코프 마스터 미등재 → "off-scope peer"(§1.4, IC-E3)
	// OffScopeSrc — 연결을 연 쪽(src)이 스코프 마스터 미등재. 받은 쪽 기록에서만 생긴다(IC-E5).
	OffScopeSrc bool
	// SeenByClient · SeenByServer — 이 엣지를 관측한 쪽. 연결을 연 노드의 기록과 받은 노드의 기록은 한 엣지로 합친다.
	SeenByClient, SeenByServer bool
	// DeclaredBySrc · DeclaredByDst — 그쪽 노드가 이 통신을 기대한다고 선언했다(여는 통신 · 받는 통신).
	// DeclaredEither — 쪽을 적지 않은 선언이 있다(쪽별 선언이 생기기 전의 줄): 어느 쪽에서든 관측되면 맞는다.
	DeclaredBySrc, DeclaredByDst, DeclaredEither bool
	// SrcResult · DstResult — 쪽별 결과. 그쪽의 선언과 그쪽의 관측만으로 정한다([sideResult]). State는 이 둘에서 나온다:
	// 결과가 없는 쪽(SideNone)을 빼고 UNDECLARED → UNOBSERVED → CONFIRMED 순으로 앞선 것이다.
	SrcResult, DstResult SideResult
	// SrcRescan · DstRescan — 그쪽 노드의 네트워크 수집이 불완전했고, 그쪽에서 이 통신을 기대했는데 보지 못했다
	// ([MarkEdgeRescan]). 다른 쪽에서 같은 통신을 봤어도 그쪽은 재수집 후보다.
	SrcRescan, DstRescan bool
	// Unconfirmed — 머지 기반 대조에서만 쓴다. 선언한 통신을 과거 결과에서는 관측했지만 최근 결과에서 확인하지 못한
	// 이유들([Reconciled.Unconfirmed]와 같다). 비면 일반 UNOBSERVED다.
	Unconfirmed []string
}

// Observed — 어느 쪽에서든 관측된 통신인가. 쪽별 선언에서는 관측된 통신도 State가 UNOBSERVED일 수 있다(선언한 쪽에서는
// 보지 못했다). 통신을 셀 때는 State가 아니라 이것으로 센다.
func (e ReconciledEdge) Observed() bool { return e.SeenByClient || e.SeenByServer }

// DeclSide — 선언한 쪽.
type DeclSide int

const (
	DeclEither DeclSide = iota // 쪽을 적지 않았다: 어느 쪽에서든 관측되면 맞는다
	DeclAtSrc                  // 여는 쪽 노드의 기대
	DeclAtDst                  // 받는 쪽 노드의 기대
)

// DeclaredEdge — 선언한 통신 한 줄: 엣지와, 어느 노드의 기대인가.
type DeclaredEdge struct {
	Key  EdgeKey
	Side DeclSide
}

// SideResult — 한쪽 노드에서의 결과.
type SideResult int

const (
	// SideNone — 그쪽에는 선언도 관측도 없다. 화면은 「—」로 적고, 한 줄 상태를 정할 때 뺀다.
	SideNone SideResult = iota
	SideConfirmed
	SideUnobserved
	SideUndeclared
)

// String — 쪽별 결과를 적는 글. 상태의 이름과 같고, 결과가 없으면 줄표다. 화면과 글 보고서가 같은 글을 쓴다.
func (r SideResult) String() string {
	if s, ok := r.State(); ok {
		return string(s)
	}
	return "—"
}

// State — 쪽별 결과에 해당하는 상태. SideNone이면 ok가 false다.
func (r SideResult) State() (s State, ok bool) {
	switch r {
	case SideConfirmed:
		return Confirmed, true
	case SideUnobserved:
		return Unobserved, true
	case SideUndeclared:
		return Undeclared, true
	}
	return "", false
}

// sideResult — 한쪽의 결과. 그쪽의 선언과 그쪽의 관측만 본다. 다른 쪽의 기록으로 채우지 않는다.
//
//	그쪽의 선언  그쪽의 관측  결과
//	있음         있음         CONFIRMED
//	있음         없음         UNOBSERVED
//	없음         있음         UNDECLARED (쪽을 적지 않은 선언이 있으면 CONFIRMED: 어느 쪽에서든 관측되면 맞는다)
//	없음         없음         결과 없음
func sideResult(declared, either, seen bool) SideResult {
	switch {
	case declared && seen:
		return SideConfirmed
	case declared:
		return SideUnobserved
	case seen && either:
		return SideConfirmed
	case seen:
		return SideUndeclared
	}
	return SideNone
}

// rowState — 쪽별 결과에서 한 줄 상태를 정한다. 결과가 없는 쪽은 빼고 UNDECLARED → UNOBSERVED → CONFIRMED 순으로 앞선
// 것이다. 두 쪽 다 결과가 없으면(쪽을 적지 않은 선언만 있고 어느 쪽에서도 보지 못했다) UNOBSERVED다.
func rowState(src, dst SideResult) State {
	switch {
	case src == SideUndeclared || dst == SideUndeclared:
		return Undeclared
	case src == SideUnobserved || dst == SideUnobserved:
		return Unobserved
	case src == SideConfirmed || dst == SideConfirmed:
		return Confirmed
	}
	return Unobserved
}

// MarkEdgeRescan — 재수집 후보를 **노드별 근거로** 건다. gapNodes는 네트워크 계층을 관측하지 못한 노드다.
//
// 그 노드가 선언한 쪽인데 보지 못했으면(쪽별 결과가 UNOBSERVED) 그쪽이 후보다. 다른 쪽에서 같은 통신을 봤어도 마찬가지다.
// 쪽을 적지 않은 선언이 어느 쪽에서도 관측되지 않았으면, 수집이 불완전했던 쪽이 후보다. 다른 노드의 수집 누락은 근거가 아니다.
func MarkEdgeRescan(edges []ReconciledEdge, gapNodes map[string]bool) {
	for i := range edges {
		e := &edges[i]
		unseen := e.DeclaredEither && !e.Observed()
		e.SrcRescan = gapNodes[e.Key.Src] && (e.SrcResult == SideUnobserved || unseen)
		e.DstRescan = gapNodes[e.Key.Dst] && (e.DstResult == SideUnobserved || unseen)
		if e.SrcRescan || e.DstRescan {
			e.RescanCandidate = true
		}
	}
}

// declFlags — 한 엣지에 걸린 선언.
type declFlags struct{ src, dst, either bool }

// UnconfirmedEdge — 수집기가 어느 쪽이 연결을 열었는지 확인하지 못한 기록(상류 role = UNSPECIFIED, 포트 0, 협상 그룹 없음).
// 방향과 포트를 모르므로 선언과 대조하지 않고 따로 보인다(IC-E6).
type UnconfirmedEdge struct {
	Node  string // 관측한 노드
	Peer  string // 상대: 이어진 노드 ID 또는 원시 주소
	Proto string
	// OffScopePeer — 상대를 잇지 못했거나 스코프 마스터에 없다.
	OffScopePeer bool
}

// edgeSide — 관측 기록이 연결의 어느 쪽에서 나왔는가.
type edgeSide int

const (
	sideClient      edgeSide = iota // 관측 노드가 연결을 열었다: src = 관측 노드, dst = 상대
	sideServer                      // 관측 노드가 연결을 받았다(상류 v0.18.0부터): src = 상대, dst = 관측 노드
	sideUnconfirmed                 // 역할을 확인하지 못했다
)

// sideOf — 기록의 역할을 읽는다.
//   - SERVER인데 dst_addr에 포트가 있으면 연 쪽 기록으로 본다. 상류 v0.18.0 전의 netcap은 받은 연결을 기록하지 않았고,
//     자기 ClientHello를 놓친 클라이언트 기록에 SERVER를 적는 일이 있었다. 받은 쪽 기록의 dst_addr는 포트 없는 상대 IP다.
//   - 역할이 없고 포트가 있으면 연 쪽 기록이다(역할을 적지 않던 기록). 포트가 0이면 확인하지 못한 기록이다.
func sideOf(oe *discoveryv1.ObservedEdge) edgeSide {
	switch oe.GetRole() {
	case discoveryv1.EdgeRole_EDGE_ROLE_SERVER:
		if _, _, err := net.SplitHostPort(oe.GetDstAddr()); err == nil {
			return sideClient
		}
		return sideServer
	case discoveryv1.EdgeRole_EDGE_ROLE_UNSPECIFIED:
		if oe.GetPort() == 0 {
			return sideUnconfirmed
		}
	}
	return sideClient
}

// reconcileEdges — 관측 엣지(network-collector) vs 선언 엣지를 3-상태로 분류한다(IC-E1).
// 받은 쪽 기록은 뒤집어 연 쪽 기록과 한 엣지로 합치고(IC-E5), 역할을 확인하지 못한 기록은 넣지 않는다(IC-E6, [UnconfirmedEdges]).
//
// **조직 검사를 지난 뒤에만 불린다**([Engine.ReconcileEdges]). 관측 엣지에는 조직이 없어
// 여기서 찍는다 — 관측은 늘 그 엔진의 조직에서 온 것이다.
//   - 관측 ∩ 선언  → CONFIRMED
//   - 관측 only    → UNDECLARED(UNDECLARED 통신 — 보안 최우선)
//   - 선언 only    → UNOBSERVED (네트워크 갭이면 재수집 후보; 인벤토리 설계 §6.2 미관측≠부재)
//
// scope: 스코프 마스터 등재 노드 집합. 관측 상대(dst)가 여기 없으면 off-scope로 표기한다(IC-E3).
// gapLayers: 관측 완전성 맵의 미커버 계층 — NETWORK 갭이면 UNOBSERVED를 재수집 후보로 본다.
func reconcileEdges(o org.ID, declared []DeclaredEdge, observed []*discoveryv1.ObservedEdge, scope map[string]bool, gapLayers []string) []ReconciledEdge {
	dset := make(map[EdgeKey]declFlags, len(declared))
	var order []EdgeKey // 선언에 처음 나온 차례
	for _, d := range declared {
		f, had := dset[d.Key]
		switch d.Side {
		case DeclAtSrc:
			f.src = true
		case DeclAtDst:
			f.dst = true
		default:
			f.either = true
		}
		dset[d.Key] = f
		if !had {
			order = append(order, d.Key)
		}
	}
	hasNetGap := containsNetworkGap(gapLayers)
	var out []ReconciledEdge
	evidence := map[EdgeKey][]string{} // 기록마다의 근거 강도

	// 관측을 엣지로 모은다. 협상한 그룹과 횟수는 모두 남기고(이슈 #18), 대표와 신뢰도는 다 모은 뒤에 정한다. 그래서 결과가 입력 순서에
	// 좌우되지 않는다.
	at := map[EdgeKey]int{}
	for _, side := range []edgeSide{sideClient, sideServer} {
		for _, oe := range observed {
			if sideOf(oe) != side {
				continue
			}
			key, offSrc, offDst := observedEdgeKey(o, oe, side, scope)
			i, ok := at[key]
			if !ok {
				i = len(out)
				at[key] = i
				out = append(out, ReconciledEdge{Key: key, OffScopeDst: offDst, OffScopeSrc: offSrc})
			}
			re := &out[i]
			re.SeenByClient = re.SeenByClient || side == sideClient
			re.SeenByServer = re.SeenByServer || side == sideServer
			re.Groups = addGroup(re.Groups, oe, side)
			evidence[key] = append(evidence[key], evidenceStr(normalize.EvidenceStrength(oe.GetDetectionMethod())))
		}
	}
	// 선언만 있고 어느 쪽에서도 관측되지 않은 엣지.
	for _, k := range order {
		if _, ok := at[k]; !ok {
			at[k] = len(out)
			out = append(out, ReconciledEdge{Key: k})
		}
	}

	// 쪽별 결과와 한 줄 상태. 여는 쪽의 결과는 여는 노드의 선언과 기록만으로, 받는 쪽의 결과는 받는 노드의 것만으로 정한다.
	for i := range out {
		re := &out[i]
		f := dset[re.Key]
		re.DeclaredBySrc, re.DeclaredByDst, re.DeclaredEither = f.src, f.dst, f.either
		re.SrcResult = sideResult(f.src, f.either, re.SeenByClient)
		re.DstResult = sideResult(f.dst, f.either, re.SeenByServer)
		re.State = rowState(re.SrcResult, re.DstResult)
		if re.Observed() {
			// 신뢰도가 가장 높아지는 근거를 쓴다. 기록이 더해져 신뢰도가 내려가지 않는다. 자산의 주 근거를 고르는 순서(evidenceRank)와
			// 다르다: 신뢰도 계수는 모름이 추정 낮음보다 크다.
			for _, ev := range evidence[re.Key] {
				re.Confidence = max(re.Confidence, confidence(re.State, ev))
			}
			slices.SortFunc(re.Groups, compareGroups)
			re.Posture, re.Group = re.Groups[0].Posture, re.Groups[0].Group
		} else {
			re.Confidence = ConfidenceFor(Unobserved)
		}
		// 정상 CONFIRMED는 자동통과 후보다. 그 밖과 off-scope는 사람이 본다.
		re.NeedsReview = re.State != Confirmed || re.OffScopeSrc || re.OffScopeDst
		// 노드에 귀속되지 않은 갭(gapLayers)은 어느 쪽에서도 보지 못한 엣지에만 건다. 다른 노드의 수집 누락으로, 한쪽에서
		// 이미 본 통신의 다른 쪽을 재수집 후보로 올리지 않는다. 노드별 근거는 [MarkEdgeRescan]이 건다.
		re.RescanCandidate = hasNetGap && !re.Observed()
	}
	sortEdges(out)
	return out
}

// sortEdges — 엣지를 키 전체(출발지 · 도착지 · 포트 · 프로토콜)로 정렬한다. 관측 엣지는 수집기가 낸 순서로
// 들어오는데 그 순서는 실행마다 다를 수 있다. 출발지 하나로만 정렬하면 출발지가 같은 엣지끼리 순서가
// 정해지지 않아, 보고서 줄과 토폴로지 SVG의 엣지 번호가 같은 입력에서도 달라진다.
func sortEdges(es []ReconciledEdge) {
	sort.SliceStable(es, func(i, j int) bool {
		a, b := es[i].Key, es[j].Key
		switch {
		case a.Src != b.Src:
			return a.Src < b.Src
		case a.Dst != b.Dst:
			return a.Dst < b.Dst
		case a.Port != b.Port:
			return a.Port < b.Port
		default:
			return a.Proto < b.Proto
		}
	})
}

// observedEdgeKey — ObservedEdge에서 EdgeKey를 만들고 off-scope 여부를 판정한다.
// dst_node_id가 노드로 이어지고 스코프에 등재돼 있으면 in-scope, 아니면(못 이었거나 미등재) off-scope.
// observedEdgeKey — 관측 기록을 「연 쪽 → 받은 쪽」 방향의 엣지 키로 옮긴다. 기록은 늘 관측한 노드 아래에 적히므로
// (src_node_id = 관측 노드), 받은 쪽 기록은 뒤집어야 연 쪽 기록 · 선언과 같은 키가 된다.
func observedEdgeKey(o org.ID, oe *discoveryv1.ObservedEdge, side edgeSide, scope map[string]bool) (key EdgeKey, offSrc, offDst bool) {
	peer, offPeer := edgePeer(oe, scope)
	key = EdgeKey{Org: o, Src: oe.GetSrcNodeId(), Dst: peer, Port: oe.GetPort(), Proto: protoName(oe.GetProtocol())}
	if side == sideServer {
		key.Src, key.Dst = peer, oe.GetSrcNodeId()
		return key, offPeer, false
	}
	return key, false, offPeer
}

// EdgeKeyOf — 관측 기록 하나가 대조에서 갖는 엣지 키(연 쪽 → 받은 쪽). 역할을 확인하지 못한 기록은 ok가 거짓이다.
// 머지 기반 대조가 최근 결과에서 확인하지 못한 통신을 선언과 견줄 때 쓴다. 키를 만드는 규칙은 대조와 같은 하나다.
func EdgeKeyOf(o org.ID, oe *discoveryv1.ObservedEdge, scope map[string]bool) (key EdgeKey, ok bool) {
	side := sideOf(oe)
	if side == sideUnconfirmed {
		return EdgeKey{}, false
	}
	key, _, _ = observedEdgeKey(o, oe, side, scope)
	return key, true
}

// edgePeer — 기록의 상대. 노드로 이어졌으면 그 ID, 아니면 원시 주소다. 잇지 못했거나 스코프 마스터에 없으면 off-scope다.
func edgePeer(oe *discoveryv1.ObservedEdge, scope map[string]bool) (peer string, offScope bool) {
	peer = oe.GetDstNodeId()
	if peer == "" {
		return oe.GetDstAddr(), true // 잇지 못한 상대 → 원시 주소로 식별
	}
	return peer, scope != nil && !scope[peer] // 이어졌지만 스코프 마스터 미등재
}

// UnconfirmedEdges — 역할을 확인하지 못한 기록을 (관측 노드 · 상대 · 프로토콜)마다 한 줄로 모은다. 순서는 정해져 있다.
func UnconfirmedEdges(observed []*discoveryv1.ObservedEdge, scope map[string]bool) []UnconfirmedEdge {
	seen := map[UnconfirmedEdge]bool{}
	var out []UnconfirmedEdge
	for _, oe := range observed {
		if sideOf(oe) != sideUnconfirmed {
			continue
		}
		peer, off := edgePeer(oe, scope)
		u := UnconfirmedEdge{Node: oe.GetSrcNodeId(), Peer: peer, Proto: protoName(oe.GetProtocol()), OffScopePeer: off}
		if seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch {
		case a.Node != b.Node:
			return a.Node < b.Node
		case a.Peer != b.Peer:
			return a.Peer < b.Peer
		default:
			return a.Proto < b.Proto
		}
	})
	return out
}

func protoName(p discoveryv1.NetworkProtocol) string {
	switch p {
	case discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS:
		return "TLS"
	case discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_SSH:
		return "SSH"
	case discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_QUIC:
		return "QUIC"
	default:
		return ""
	}
}

func containsNetworkGap(layers []string) bool {
	for _, l := range layers {
		if l == commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK.String() {
			return true
		}
	}
	return false
}
