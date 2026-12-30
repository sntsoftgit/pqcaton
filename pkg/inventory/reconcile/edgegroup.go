// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package reconcile

import (
	"cmp"
	"slices"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/posture"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
)

// 한 엣지에서 협상된 그룹들(이슈 #18). 서버에 PQC를 켜면 PQC 클라이언트와 고전 클라이언트가 한동안 같은 포트로 함께 접속한다. 본 것을 모두
// 싣고, 대표 등급은 가장 약한 것으로 한다: 하나라도 고전이면 PQC라고 하지 않고, 무엇이었는지 모르는 협상이 섞여도 PQC라고 하지 않는다.

// EdgeGroup — 한 엣지에서 협상된 그룹 하나. 연 쪽과 받은 쪽은 같은 통신을 따로 센 것이므로 **두 횟수를 더하지 않는다.**
type EdgeGroup struct {
	Group   string // 관측한 이름 그대로. 비면 불명이다
	Posture discoveryv1.QuantumPosture
	// SeenByClient · SeenByServer — 이 협상을 본 쪽. 횟수를 적지 않은 기록이면 봤어도 횟수가 0이다.
	SeenByClient, SeenByServer bool
	// ClientCount · ServerCount — 최근 결과에서 본 횟수(핸드셰이크). 결과 폴더에서 읽으면 폴더에 든 결과의 횟수다.
	ClientCount, ServerCount uint64
	// ClientTotal · ServerTotal — 머지에 남은 모든 결과의 횟수를 더한 것. LastNs — 이 협상을 담은 가장 늦은 결과의 시각(나노초).
	// 머지 기반 대조에서만 채운다. 결과 폴더에서 읽으면 0이고, 「없음」이 아니라 「알 수 없음」이다.
	ClientTotal, ServerTotal uint64
	LastNs                   int64
}

// EdgeMix — 한 엣지에서 등급이 다른 협상이 함께 관측됐는가. 대표 등급(Posture)만으로는 구별되지 않는 것을 알린다.
type EdgeMix string

const (
	MixNone             EdgeMix = ""
	MixPQCClassical     EdgeMix = "pqc-and-classical"     // PQC와 고전. 불명이 더 있어도 이것이다. 대표 등급은 고전
	MixPQCUnknown       EdgeMix = "pqc-and-unknown"       // PQC와 불명. 대표 등급은 불명
	MixClassicalUnknown EdgeMix = "classical-and-unknown" // 고전과 불명. 대표 등급은 고전
)

// Mix — 최근 결과의 협상(Groups)만으로 정한다. 지난 결과에만 있는 협상(Earlier)은 넣지 않는다.
func (e ReconciledEdge) Mix() EdgeMix {
	var pqc, classical, unknown bool
	for _, g := range e.Groups {
		switch g.Posture {
		case discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID:
			pqc = true
		case discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL:
			classical = true
		default:
			unknown = true
		}
	}
	switch {
	case pqc && classical:
		return MixPQCClassical
	case pqc && unknown:
		return MixPQCUnknown
	case classical && unknown:
		return MixClassicalUnknown
	}
	return MixNone
}

// weakness — 등급의 약한 순서: 고전, 불명, PQC. 작을수록 약하다.
func weakness(p discoveryv1.QuantumPosture) int {
	switch p {
	case discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL:
		return 0
	case discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID:
		return 2
	}
	return 1
}

// compareGroups — 약한 등급이 앞이고, 같은 등급 안에서는 이름순이다. 대표는 언제나 첫 것이다.
func compareGroups(a, b EdgeGroup) int {
	return cmp.Or(cmp.Compare(weakness(a.Posture), weakness(b.Posture)), cmp.Compare(a.Group, b.Group))
}

// addGroup — 기록 하나를 그 그룹에 더한다. 같은 쪽의 기록이 여럿이면(앱이 다르다 등) 횟수를 더한다.
func addGroup(gs []EdgeGroup, oe *discoveryv1.ObservedEdge, side edgeSide) []EdgeGroup {
	gs, i := groupAt(gs, oe)
	g := &gs[i]
	if side == sideServer {
		g.SeenByServer = true
		g.ServerCount += oe.GetObservedCount()
	} else {
		g.SeenByClient = true
		g.ClientCount += oe.GetObservedCount()
	}
	return gs
}

func groupAt(gs []EdgeGroup, oe *discoveryv1.ObservedEdge) ([]EdgeGroup, int) {
	name := oe.GetNegotiatedGroup()
	p := posture.Classify(name, oe.GetCipher())
	i := slices.IndexFunc(gs, func(g EdgeGroup) bool { return g.Group == name })
	if i < 0 {
		return append(gs, EdgeGroup{Group: name, Posture: p}), len(gs)
	}
	if weakness(p) < weakness(gs[i].Posture) {
		gs[i].Posture = p
	}
	return gs, i
}

// EdgeHistory — 머지의 통신 항목 하나: 기록과, 남은 모든 결과의 횟수 합, 그것을 담은 가장 늦은 결과의 시각.
type EdgeHistory struct {
	Edge   *discoveryv1.ObservedEdge
	Total  uint64
	LastNs int64
}

// MarkEdgeHistory — 대조한 엣지에 누적 횟수를 단다. 최근 결과에 있는 협상이면 그 그룹에, 지난 결과에만 있는 협상이면 Earlier에 둔다. **등급과
// 섞임은 바꾸지 않는다**: 그것은 최근 결과로만 정한다. 대조에 없는 엣지의 기록은 넘어간다.
func MarkEdgeHistory(o org.ID, edges []ReconciledEdge, past []EdgeHistory, scope map[string]bool) {
	at := make(map[EdgeKey]int, len(edges))
	for i, e := range edges {
		at[e.Key] = i
	}
	for _, h := range past {
		side := sideOf(h.Edge)
		if side == sideUnconfirmed {
			continue
		}
		key, _, _ := observedEdgeKey(o, h.Edge, side, scope)
		i, ok := at[key]
		if !ok {
			continue
		}
		e := &edges[i]
		name := h.Edge.GetNegotiatedGroup()
		var g *EdgeGroup
		if k := slices.IndexFunc(e.Groups, func(g EdgeGroup) bool { return g.Group == name }); k >= 0 {
			g = &e.Groups[k]
		} else {
			var k int
			e.Earlier, k = groupAt(e.Earlier, h.Edge)
			g = &e.Earlier[k]
			g.SeenByClient = g.SeenByClient || side == sideClient
			g.SeenByServer = g.SeenByServer || side == sideServer
		}
		if side == sideServer {
			g.ServerTotal += h.Total
		} else {
			g.ClientTotal += h.Total
		}
		g.LastNs = max(g.LastNs, h.LastNs)
	}
	for i := range edges {
		slices.SortFunc(edges[i].Earlier, compareGroups)
	}
}
