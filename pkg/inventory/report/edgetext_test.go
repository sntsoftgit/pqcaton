// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report_test

import (
	"slices"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
)

// IC-E13 — **합계는 엣지마다 하나로 세고, 섞인 엣지는 고전에 넣으며 그 수를 따로 적는다. 대조 결과 · 합계 · 글 보고서가 같은 값이다.** PQC와
// 불명이 섞인 엣지는 PQC로 세지 않는다. 입력 순서를 뒤집어도 글이 한 글자도 달라지지 않는다.
func TestEdgeTotalsAgreeWithTheText(t *testing.T) {
	edge := func(port uint32, group string, n uint64) *discoveryv1.ObservedEdge {
		return &discoveryv1.ObservedEdge{SrcNodeId: "web", DstNodeId: "app", Port: port, Role: discoveryv1.EdgeRole_EDGE_ROLE_CLIENT,
			Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, NegotiatedGroup: group, ObservedCount: n}
	}
	in := []*discoveryv1.ObservedEdge{
		edge(1, "X25519MLKEM768", 5),                         // PQC만
		edge(2, "x25519", 60), edge(2, "X25519MLKEM768", 29), // 섞임
		edge(3, "x25519", 2),                         // 고전만
		edge(4, "X25519MLKEM768", 7), edge(4, "", 1), // PQC와 불명
		edge(5, "", 1), edge(5, "x25519", 4), // 고전과 불명
	}
	eng, err := reconcile.For("acme")
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for range 2 {
		es, err := eng.ReconcileEdges(nil, in, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := &report.Result{Edges: es}
		if p, c, u := r.Postures(); p != 1 || c != 3 || u != 1 || r.MixedEdges() != 1 {
			t.Errorf("PQC %d, classical %d, unknown %d, mixed %d", p, c, u, r.MixedEdges())
		}
		var b strings.Builder
		report.WriteEdges(&b, es, nil)
		for _, want := range []string{
			"grade totals: 🟢 PQC 1 · 🔴 classical 3 (PQC also seen on 1) · ⚪ unknown 1\n",
			"[mixed: PQC and classical] [negotiated: 🔴 x25519 (opens 60) · 🟢 X25519MLKEM768 (opens 29)]",
			"[PQC seen, but some connections are unknown] [negotiated: ⚪ (unknown) (opens 1) · 🟢 X25519MLKEM768 (opens 7)]",
			"[some connections are unknown] [negotiated: 🔴 x25519 (opens 4) · ⚪ (unknown) (opens 1)]",
		} {
			if !strings.Contains(b.String(), want) {
				t.Errorf("no %q in\n%s", want, b.String())
			}
		}
		if strings.Count(b.String(), "negotiated") != 3 || text != "" && b.String() != text {
			t.Errorf("the text changed with the input order:\n%s\n%s", text, b.String())
		}
		text = b.String()
		slices.Reverse(in)
	}
}

// IC-E3(글 보고서): 스코프 밖 상대는 「off-scope peer」로 적고, 할 일(판정 요청)을 붙이지 않는다.
// 통신 엣지는 판정 큐에 들어가지 않으므로 받아 줄 판정이 없다.
func TestWriteEdges_offScopePeer(t *testing.T) {
	recs := []reconcile.ReconciledEdge{
		{Key: reconcile.EdgeKey{Src: "web", Dst: "203.0.113.5", Port: 443, Proto: "TLS"}, State: reconcile.Undeclared, OffScopeDst: true},
		{Key: reconcile.EdgeKey{Src: "198.51.100.7", Dst: "db", Port: 5432, Proto: "TLS"}, State: reconcile.Undeclared, OffScopeSrc: true},
	}
	var b strings.Builder
	report.WriteEdges(&b, recs, nil)
	out := b.String()
	for _, sub := range []string{"[off-scope peer]", "[off-scope source peer]"} {
		if !strings.Contains(out, sub) {
			t.Errorf("the edge text lacks %q:\n%s", sub, out)
		}
	}
	if strings.Contains(out, "decision") {
		t.Errorf("the edge text asks for a decision no queue takes:\n%s", out)
	}
}
