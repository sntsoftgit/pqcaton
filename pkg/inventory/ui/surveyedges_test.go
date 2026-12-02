// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui_test

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

// IC-UI75 — **02는 받은 노드에서만 본 엣지와 방향을 확인하지 못한 연결을 가려 보인다.**
//
// 받은 쪽 기록(상류 v0.18.0부터)으로만 본 엣지는 보내는 쪽 노드를 관측하지 못했어도 대조 표에 오른다. 그 사정을 적지 않으면
// 「관측 안 된 노드」에서 나간 연결을 어떻게 보았는지 읽는 사람이 알 수 없다. 방향을 모르는 기록은 표에 넣지 않고 따로 적는다.
func TestSurveyShowsServerSideAndUnconfirmedEdges(t *testing.T) {
	ekey := func(src, dst string, port uint32) reconcile.EdgeKey {
		return reconcile.EdgeKey{Org: "acme", Src: src, Dst: dst, Port: port, Proto: "TLS"}
	}
	r := &report.Result{
		Org: "acme",
		Edges: []reconcile.ReconciledEdge{
			{Key: ekey("web-gw", "pay-app", 8443), State: reconcile.Confirmed, SeenByClient: true, SeenByServer: true},
			{Key: ekey("pay-app", "pay-db", 5432), State: reconcile.Confirmed, SeenByServer: true},
			{Key: ekey("203.0.113.9", "pay-db", 5432), State: reconcile.Undeclared, SeenByServer: true, OffScopeSrc: true, NeedsReview: true},
		},
		UnconfirmedEdges: []reconcile.UnconfirmedEdge{
			{Node: "web-gw", Peer: "pay-db", Proto: "SSH"},
			{Node: "pay-db", Peer: "198.51.100.7", Proto: "SSH", OffScopePeer: true},
		},
		Uncovered:     map[string]bool{"pay-app": true},
		ObservedEdges: 3,
	}
	for _, l := range []ui.Lang{ui.KO, ui.EN} {
		v := ui.NewSurveyView(r, ui.Page{Title: "x", Lang: l})
		if len(v.Edges) != 3 || len(v.Unconfirmed) != 2 {
			t.Fatalf("%s: %d rows and %d unconfirmed, want 3 and 2", l, len(v.Edges), len(v.Unconfirmed))
		}
		var b strings.Builder
		if err := ui.RenderSurvey(&b, v); err != nil {
			t.Fatal(err)
		}
		body := b.String()
		only, title, off := "받은 노드에서만 관측", "방향을 확인하지 못한 연결: 2건", "등재 판정 요청"
		if l == ui.EN {
			only, title, off = "observed on the accepting node only", "Connections whose direction was not confirmed: 2", "needs enrollment decision"
		}
		if n := strings.Count(body, "data-edge-server-only"); n != 2 {
			t.Errorf("%s: %d rows are marked as seen by the accepting node only, want 2 (the edge seen on both nodes is not)", l, n)
		}
		// 등재 판정 요청: 받은 연결의 등재되지 않은 상대(보내는 쪽 칸)와 방향 미확인 기록의 등재되지 않은 상대.
		if n := strings.Count(body, off); n != 2 {
			t.Errorf("%s: %q appears %d times, want 2", l, off, n)
		}
		if !strings.Contains(v.DOT, "role not confirmed") {
			t.Errorf("%s: the topology DOT does not draw the unconfirmed records", l)
		}
		for _, s := range []string{only, title, `data-edges-unconfirmed="2"`, "198.51.100.7"} {
			if !strings.Contains(body, s) {
				t.Errorf("%s: 02 does not show %q", l, s)
			}
		}
	}

	// 방향을 확인하지 못한 기록이 없으면 그 절을 그리지 않는다.
	r.UnconfirmedEdges = nil
	var b strings.Builder
	if err := ui.RenderSurvey(&b, ui.NewSurveyView(r, ui.Page{Title: "x", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "data-edges-unconfirmed") {
		t.Error("02 draws the unconfirmed section although there is no such record")
	}
}

var (
	surveyEdgeRow = regexp.MustCompile(`data-edge="([^"]*)" data-edge-state="([^"]*)" data-edge-src="([^"]*)" data-edge-dst="([^"]*)"`)
	textEdgeRow   = regexp.MustCompile(`(\S+)\s+→ (\S+)\s+:(\d+)\s+(\S+)\s+\S+\s+(CONFIRMED|UNDECLARED|UNOBSERVED).*\[opens: ([^ \]]+)( \(rescan candidate\))? · accepts: ([^ \]]+)( \(rescan candidate\))?\]`)
)

// IC-UI78 — **02 화면과 글 보고서는 통신마다 같은 결과를 낸다.** 한 줄 상태와 쪽별 결과(여는 쪽 노드에서 · 받는 쪽 노드에서),
// 재수집 후보인 쪽이 화면의 표와 `pqcaton-report`의 줄에서 같다. 통신은 두 곳 모두 한 건이 한 줄이다. 글 보고서는 받는 쪽
// 포트를 적어, 같은 두 노드 사이에서 포트만 다른 두 통신(web → db의 5432와 6432, 쪽별 결과가 다르다)을 화면과 같이 가려 읽게 한다.
//
// 선언과 결과를 실제로 대조해 본다: 여는 쪽만 선언했는데 받는 쪽만 본 통신(UNDECLARED, 여는 쪽 UNOBSERVED · 받는 쪽
// UNDECLARED), 양쪽이 선언하고 받는 쪽만 본 통신(여는 노드의 네트워크 수집이 없어 여는 쪽이 재수집 후보), 등록하지 않은
// 주소에서 받는 통신을 받는 노드가 선언한 것, 쪽을 적지 않은 선언.
func TestSurveyAndTextReportAgreeOnEachSide(t *testing.T) {
	dir := t.TempDir()
	tls := discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS
	edge := func(peer string, port uint32) *discoveryv1.ObservedEdge {
		return &discoveryv1.ObservedEdge{SrcNodeId: "db", DstAddr: peer, Port: port, Protocol: tls,
			Role: discoveryv1.EdgeRole_EDGE_ROLE_SERVER, NegotiatedGroup: "X25519"}
	}
	res := &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: "db", CollectorId: "network-collector",
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		ObservedEdges: []*discoveryv1.ObservedEdge{edge("10.0.0.1", 5432), edge("10.0.0.1", 6432), edge("203.0.113.9", 5432), edge("10.0.0.3", 22)},
		Completeness:  &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK}},
	}
	b, err := protojson.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "db-net.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	d := decl.Declaration{
		Org: "acme", Scope: []string{"web", "db", "ops"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}, {Name: "db", IPs: []string{"10.0.0.2"}}, {Name: "ops", IPs: []string{"10.0.0.3"}}},
		Edges: []decl.Edge{
			{Src: "web", Dst: "db", Port: 5432, Proto: "TLS", ExpectAt: decl.ExpectSrc},
			{Src: "web", Dst: "db", Port: 6432, Proto: "TLS", ExpectAt: decl.ExpectSrc},
			{Src: "web", Dst: "db", Port: 6432, Proto: "TLS", ExpectAt: decl.ExpectDst},
			{Src: "203.0.113.9", Dst: "db", Port: 5432, Proto: "TLS", ExpectAt: decl.ExpectDst},
			{Src: "ops", Dst: "db", Port: 22, Proto: "TLS"},
		},
	}
	r, err := report.Build(dir, d)
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	report.WriteEdges(&text, append([]reconcile.ReconciledEdge(nil), r.Edges...), r.Uncovered)
	fromText := map[string]string{}
	for _, m := range textEdgeRow.FindAllStringSubmatch(text.String(), -1) {
		k := m[1] + ">" + m[2] + ":" + m[3] + "/" + m[4]
		if _, dup := fromText[k]; dup {
			t.Errorf("the text report has two lines for %s", k)
		}
		fromText[k] = m[5] + " " + m[6] + m[7] + " " + m[8] + m[9]
	}
	var page strings.Builder
	if err := ui.RenderSurvey(&page, ui.NewSurveyView(r, ui.Page{Title: "x", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	rows := surveyEdgeRow.FindAllStringSubmatch(page.String(), -1)
	if len(rows) != 4 || len(r.Edges) != 4 || strings.Count(text.String(), "[opens:") != 4 {
		t.Fatalf("%d rows on the screen, %d edges, %d lines in the text report, want 4 of each\n%s", len(rows), len(r.Edges), strings.Count(text.String(), "[opens:"), text.String())
	}
	fromScreen := map[string]string{}
	for i, m := range rows {
		// 화면의 재수집 후보 표시는 그 줄의 칸에 있다.
		row := page.String()[strings.Index(page.String(), m[0]):]
		if i+1 < len(rows) {
			row = row[:strings.Index(row, rows[i+1][0])]
		}
		src, dst := m[3], m[4]
		if strings.Contains(row, `data-edge-rescan="src"`) {
			src += " (rescan candidate)"
		}
		if strings.Contains(row, `data-edge-rescan="dst"`) {
			dst += " (rescan candidate)"
		}
		key := html.UnescapeString(m[1])
		if _, dup := fromScreen[key]; dup {
			t.Errorf("the screen has two rows for %s", key)
		}
		fromScreen[key] = m[2] + " " + src + " " + dst
	}
	for k, want := range fromText {
		if fromScreen[k] != want {
			t.Errorf("%s: the screen says %q and the text report says %q", k, fromScreen[k], want)
		}
	}
	if len(fromScreen) != len(fromText) {
		t.Errorf("the screen has %v and the text report has %v", fromScreen, fromText)
	}
	// 결과 칸마다 그쪽 노드를 함께 적는다. 좁은 화면에서 표를 옆으로 밀어 노드 열이 가려져도 어느 노드의 결과인지 읽힌다.
	if n := strings.Count(page.String(), `data-side-node="src"`) + strings.Count(page.String(), `data-side-node="dst"`); n != 8 {
		t.Errorf("%d result cells name their node, want 8", n)
	}
	for k, want := range map[string]string{
		// 같은 두 노드 사이에서 받는 쪽 포트만 다른 두 통신: 쪽별 결과가 다르고, 두 곳 모두 포트로 가려 읽는다.
		"web>db:5432/TLS":         "UNDECLARED UNOBSERVED (rescan candidate) UNDECLARED",
		"web>db:6432/TLS":         "UNOBSERVED UNOBSERVED (rescan candidate) CONFIRMED",
		"203.0.113.9>db:5432/TLS": "CONFIRMED — CONFIRMED",
		"ops>db:22/TLS":           "CONFIRMED — CONFIRMED",
	} {
		if fromText[k] != want {
			t.Errorf("%s: %q, want %q", k, fromText[k], want)
		}
	}
}
