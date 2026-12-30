// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package reconcile

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/posture"
)

// RenderTopologyDOT — 대조된 통신 엣지를 Graphviz DOT 토폴로지로 렌더한다(인벤토리 설계 §6.3, IC-E2).
//
// 정직성 규정(인벤토리 설계 §6.2)을 그래프 문법으로 강제한다:
//   - 색  = 양자내성 posture: 🟢 green(PQC) / 🔴 red(고전) / ⚪ gray(불명·미관측)
//   - 등급이 다른 협상이 섞인 엣지는 그 색들의 나란한 선이고, 라벨에 그룹을 모두 적는다(이슈 #18, IC-E10).
//   - 한쪽에서 관측된 엣지는 State가 UNOBSERVED여도(선언한 쪽에서는 보지 못했다) 점선에 등급의 색과 그룹을 보인다.
//   - 선형 = reconciliation 상태: 실선=CONFIRMED, 굵은선=UNDECLARED(UNDECLARED 경고), 점선=UNOBSERVED
//   - 미관측 엣지는 "연결 없음"이 아니라 점선으로 그린다(미관측≠부재).
//   - off-scope 상대(스코프 미등재)는 점선 박스 + "off-scope peer" 표기(§1.4). 할 일(판정 요청)을 적지 않는다 -
//     통신 엣지는 판정 큐에 들어가지 않으므로 받아 줄 판정이 없다(#3). 「unregistered」는 판정 조직의 끝점 등록을
//     뜻하는 말로 이미 쓰여 피한다.
//   - 역할을 확인하지 못한 기록은 화살표 없는 점선(dotted)이다. 방향을 모르는 것을 화살표로 그리지 않는다(IC-E6).
//   - uncovered(collector 미설치) 노드는 회색 처리 — 그 노드의 엣지는 반쪽만 보임(인벤토리 설계 §6.2).
func RenderTopologyDOT(edges []ReconciledEdge, uncovered map[string]bool, unconfirmed []UnconfirmedEdge) string {
	// 노드 수집: 등장한 모든 src/dst. off-scope dst는 별도 표기.
	offScope := map[string]bool{}
	nodeSet := map[string]bool{}
	for _, e := range edges {
		nodeSet[e.Key.Src] = true
		nodeSet[e.Key.Dst] = true
		if e.OffScopeDst {
			offScope[e.Key.Dst] = true
		}
		if e.OffScopeSrc {
			offScope[e.Key.Src] = true
		}
	}
	for _, u := range unconfirmed {
		nodeSet[u.Node] = true
		nodeSet[u.Peer] = true
		if u.OffScopePeer {
			offScope[u.Peer] = true
		}
	}
	nodes := make([]string, 0, len(nodeSet))
	for n := range nodeSet {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)

	var b strings.Builder
	b.WriteString("digraph crypto_topology {\n")
	// rankdir=TB(위→아래) 세로 배치 + 하단 캡션 범례(옆으로 안 퍼지게). 폭 축소.
	b.WriteString("  rankdir=TB;\n  ranksep=0.5;\n  nodesep=0.3;\n")
	b.WriteString(`  labelloc="b"; fontsize=11;` + "\n")
	legend := `colour = grade: 🟢 PQC · 🔴 classical · ⚪ unknown\nline: solid CONFIRMED · bold UNDECLARED · dashed UNOBSERVED`
	if slices.ContainsFunc(edges, func(e ReconciledEdge) bool { return e.Mix() != MixNone }) {
		legend += `\nparallel lines: connections of different grades on one edge`
	}
	if len(unconfirmed) > 0 {
		legend += `\ndotted, no arrow: role not confirmed (not reconciled)`
	}
	b.WriteString(`  label="` + legend + `";` + "\n")
	b.WriteString(`  node [shape=box, style="rounded,filled", fillcolor="#eeeeff", fontname="sans"];` + "\n")
	b.WriteString(`  edge [fontname="sans", fontsize=10];` + "\n\n")

	for _, n := range nodes {
		attrs := ""
		switch {
		case offScope[n]:
			attrs = `, fillcolor="#eeeeee", style="rounded,filled,dashed"`
			b.WriteString(fmt.Sprintf("  %q [label=%q%s];\n", n, n+"\n(off-scope peer)", attrs))
		case uncovered[n]:
			attrs = `, fillcolor="#dddddd"` // collector 미설치 → 회색(반쪽만 관측)
			b.WriteString(fmt.Sprintf("  %q [label=%q%s];\n", n, n+"\n(no collector installed)", attrs))
		default:
			b.WriteString(fmt.Sprintf("  %q [label=%q];\n", n, n))
		}
	}
	b.WriteString("\n")

	for _, e := range edges {
		b.WriteString("  " + dotEdge(e) + "\n")
	}
	// 역할을 확인하지 못한 기록: 방향을 모르므로 화살표 없이 점선으로 그린다.
	for _, u := range unconfirmed {
		label := "role not confirmed"
		if u.Proto != "" {
			label = u.Proto + " " + label
		}
		b.WriteString(fmt.Sprintf("  %q -> %q [label=%q, color=\"#999999\", style=dotted, dir=none];\n", u.Node, u.Peer, label))
	}

	b.WriteString("}\n")
	return b.String()
}

func dotEdge(e ReconciledEdge) string {
	color := edgeColor(e)
	label := edgeLabel(e)

	var style string
	switch e.State {
	case Confirmed:
		style = fmt.Sprintf(`color=%q, penwidth=2`, color)
	case Undeclared:
		// UNDECLARED 통신 — 굵은 경고선. posture 색 유지하되 강조.
		style = fmt.Sprintf(`color=%q, penwidth=3`, color)
	case Unobserved:
		// 미관측 — 점선(≠부재). 어느 쪽에서도 보지 못했으면 등급은 불명이므로 회색이다.
		style = fmt.Sprintf(`color=%q, style=dashed`, color)
	}
	return fmt.Sprintf("%q -> %q [label=%q, %s];", e.Key.Src, e.Key.Dst, label, style)
}

func edgeLabel(e ReconciledEdge) string {
	if e.State == Unobserved && !e.Observed() {
		return "UNOBSERVED"
	}
	proto := ""
	if e.Key.Proto != "" {
		proto = " " + e.Key.Proto
	}
	gs := e.Groups
	if len(gs) == 0 {
		gs = []EdgeGroup{{Group: e.Group, Posture: e.Posture}}
	}
	short := map[string]int{}
	for _, g := range gs {
		short[shortGroup(g.Group)]++
	}
	var lines []string // 그룹마다 한 줄. 줄인 이름이 겹치면 그 그룹들은 원래 이름으로 적는다
	for _, g := range gs {
		name := shortGroup(g.Group)
		if short[name] > 1 && g.Group != "" {
			name = g.Group
		}
		lines = append(lines, posture.Symbol(g.Posture)+proto+" "+name)
	}
	s := strings.Join(lines, "\n")
	switch e.State {
	case Undeclared:
		s += "  ⚠UNDECLARED"
	case Unobserved:
		s += "\nUNOBSERVED on the declaring side"
	}
	return s
}

// edgeColor — 섞인 엣지는 등급마다의 색을 약한 것부터 `:`로 잇는다. Graphviz가 나란한 선으로 그린다.
func edgeColor(e ReconciledEdge) string {
	if e.Mix() == MixNone {
		return postureColor(e.Posture)
	}
	var cs []string
	for _, g := range e.Groups {
		if c := postureColor(g.Posture); !slices.Contains(cs, c) {
			cs = append(cs, c)
		}
	}
	return strings.Join(cs, ":")
}

func postureColor(p discoveryv1.QuantumPosture) string {
	switch p {
	case discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID:
		return "#22aa22" // 🟢
	case discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL:
		return "#cc2222" // 🔴
	default:
		return "#999999" // ⚪
	}
}

// shortGroup — 라벨 폭을 줄이려고 협상 그룹의 긴 접미사(@openssh.com·-sha512)를 정리한다.
func shortGroup(g string) string {
	if g == "" {
		return "unknown"
	}
	if i := strings.IndexByte(g, '@'); i > 0 {
		g = g[:i]
	}
	for _, suf := range []string{"-sha512", "-sha256", "-sha384"} {
		g = strings.TrimSuffix(g, suf)
	}
	return g
}
