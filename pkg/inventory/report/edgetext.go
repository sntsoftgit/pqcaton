// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report

import (
	"fmt"
	"io"
	"sort"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/posture"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// EdgeSides — 통신 한 줄의 쪽별 결과를 적는 글: 여는 쪽 노드에서의 결과와 받는 쪽 노드에서의 결과. 재수집 후보인 쪽에는
// 그 표시가 붙는다. **화면(02)과 글 보고서(pqcaton-report)가 이 값을 그대로 쓴다.** 두 곳이 따로 판정하면 어긋난다.
func EdgeSides(e reconcile.ReconciledEdge) (src, dst string, srcRescan, dstRescan bool) {
	return e.SrcResult.String(), e.DstResult.String(), e.SrcRescan, e.DstRescan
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
		flags := ""
		if e.OffScopeDst {
			flags += " [off-scope → needs enrollment decision]"
		}
		if e.OffScopeSrc {
			flags += " [off-scope source → needs enrollment decision]"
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
	fmt.Fprintf(w, "\n  grade totals: 🟢 PQC %d · 🔴 classical %d · ⚪ unknown %d\n", pqc, classical, unknown)
	if len(uncovered) > 0 {
		nodes := make([]string, 0, len(uncovered))
		for n := range uncovered {
			nodes = append(nodes, n)
		}
		sort.Strings(nodes)
		fmt.Fprintf(w, "  collectors not installed (partial observation): %v\n", nodes)
	}
}
