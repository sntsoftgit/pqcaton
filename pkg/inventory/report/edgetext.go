// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report

import (
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/posture"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// EdgeSides — 통신 한 줄의 쪽별 결과를 적는 글: 여는 쪽 노드에서의 결과와 받는 쪽 노드에서의 결과. 재수집 후보인 쪽에는
// 그 표시가 붙는다. **화면(02)과 글 보고서(pqcaton-report)가 이 값을 그대로 쓴다.** 두 곳이 따로 판정하면 어긋난다.
func EdgeSides(e reconcile.ReconciledEdge) (src, dst string, srcRescan, dstRescan bool) {
	return e.SrcResult.String(), e.DstResult.String(), e.SrcRescan, e.DstRescan
}

// mixText — 섞임을 적는 글.
var mixText = map[reconcile.EdgeMix]string{
	reconcile.MixPQCClassical:     "mixed: PQC and classical",
	reconcile.MixPQCUnknown:       "PQC seen, but some connections are unknown",
	reconcile.MixClassicalUnknown: "some connections are unknown",
}

// negotiated — 한 줄에 대표 그룹만으로는 다 적히지 않는 것: 협상이 둘 이상이면 그룹마다의 횟수, 지난 결과에만 있는 협상.
func negotiated(e reconcile.ReconciledEdge) string {
	out := ""
	if m := e.Mix(); m != reconcile.MixNone {
		out += " [" + mixText[m] + "]"
	}
	if len(e.Groups) > 1 {
		var gs []string
		for _, g := range e.Groups {
			gs = append(gs, GroupText(g))
		}
		out += " [negotiated: " + strings.Join(gs, " · ") + "]"
	}
	if len(e.Earlier) > 0 {
		var gs []string
		for _, g := range e.Earlier {
			gs = append(gs, EarlierGroupText(g))
		}
		out += " [earlier results only: " + strings.Join(gs, " · ") + "]"
	}
	return out
}

// GroupText — 최근 결과의 협상([reconcile.ReconciledEdge.Groups]) 하나를 적는 글: 등급 · 그룹 · 쪽마다의 횟수. 머지면 남은 모든 결과의 합도
// 적는다. **봤지만 횟수를 적지 않은 것은 「seen」이다**: 지난 결과의 횟수만 적으면 지금은 보지 못한 것으로 읽힌다. 두 쪽의 횟수는 더하지 않는다.
func GroupText(g reconcile.EdgeGroup) string {
	side := func(label string, seen bool, count, total uint64) string {
		switch {
		case seen && count == 0 && total == 0:
			return label + " seen"
		case seen && count == 0:
			return fmt.Sprintf("%s seen, %d in earlier results", label, total)
		case seen && total > count:
			return fmt.Sprintf("%s %d, %d with earlier results", label, count, total)
		case seen:
			return fmt.Sprintf("%s %d", label, count)
		case total > 0:
			return fmt.Sprintf("%s %d in earlier results", label, total)
		}
		return ""
	}
	return groupText(g, side("opens", g.SeenByClient, g.ClientCount, g.ClientTotal), side("accepts", g.SeenByServer, g.ServerCount, g.ServerTotal))
}

// EarlierGroupText — 지난 결과에만 있는 협상([reconcile.ReconciledEdge.Earlier]) 하나를 적는 글: 쪽마다의 누적 횟수와 마지막으로 본 때.
func EarlierGroupText(g reconcile.EdgeGroup) string {
	side := func(label string, seen bool, total uint64) string {
		switch {
		case total > 0:
			return fmt.Sprintf("%s %d", label, total)
		case seen:
			return label + " seen"
		}
		return ""
	}
	return groupText(g, side("opens", g.SeenByClient, g.ClientTotal), side("accepts", g.SeenByServer, g.ServerTotal),
		"last "+time.Unix(0, g.LastNs).UTC().Format(time.RFC3339))
}

func groupText(g reconcile.EdgeGroup, parts ...string) string {
	name := g.Group
	if name == "" {
		name = "(unknown)"
	}
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" })
	return posture.Symbol(g.Posture) + " " + name + " (" + strings.Join(parts, "; ") + ")"
}

// WriteEdges — 통신 엣지의 글 보고서. 줄마다 여는 쪽 · 받는 쪽 · 받는 쪽 포트 · 프로토콜을 적고, 한 줄 상태 뒤에 쪽별 결과를 적는다(`opens` = 여는 쪽 노드에서, `accepts` =
// 받는 쪽 노드에서). 통신은 한 건이 한 줄이다.
func WriteEdges(w io.Writer, recs []reconcile.ReconciledEdge, uncovered map[string]bool) {
	// 안정 정렬: 엔진이 정한 키 전체의 순서를 출발지가 같은 것끼리 깨지 않는다.
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].Key.Src < recs[j].Key.Src })
	pqc, classical, unknown := 0, 0, 0
	for _, e := range recs {
		sym := posture.Symbol(e.Posture)
		switch e.Posture {
		case discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID:
			pqc++
		case discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL:
			classical++
		default:
			unknown++
		}
		grp := e.Group
		if grp == "" {
			grp = "(unknown)"
		}
		flags := negotiated(e)
		if e.OffScopeDst {
			flags += " [off-scope peer]"
		}
		if e.OffScopeSrc {
			flags += " [off-scope source peer]"
		}
		if e.SeenByServer && !e.SeenByClient {
			flags += " [seen by the accepting node only]"
		}
		src, dst, srcRescan, dstRescan := EdgeSides(e)
		if srcRescan {
			src += " (rescan candidate)"
		}
		if dstRescan {
			dst += " (rescan candidate)"
		}
		flags += fmt.Sprintf(" [opens: %s · accepts: %s]", src, dst)
		if e.RescanCandidate && !srcRescan && !dstRescan {
			flags += " [rescan candidate]"
		}
		// 받는 쪽 포트까지 적는다. 같은 두 노드 사이에서 포트만 다른 통신은 다른 통신이고, 쪽별 결과도 다를 수 있다.
		fmt.Fprintf(w, "  %s %-10s → %-18s %-6s %-6s %-24s %s%s\n",
			sym, e.Key.Src, e.Key.Dst, fmt.Sprintf(":%d", e.Key.Port), e.Key.Proto, grp, e.State, flags)
	}
	mixed := ""
	if n := mixedEdges(recs); n > 0 {
		mixed = fmt.Sprintf(" (PQC also seen on %d)", n)
	}
	fmt.Fprintf(w, "\n  grade totals: 🟢 PQC %d · 🔴 classical %d%s · ⚪ unknown %d\n", pqc, classical, mixed, unknown)
	if len(uncovered) > 0 {
		nodes := make([]string, 0, len(uncovered))
		for n := range uncovered {
			nodes = append(nodes, n)
		}
		sort.Strings(nodes)
		fmt.Fprintf(w, "  collectors not installed (partial observation): %v\n", nodes)
	}
}
