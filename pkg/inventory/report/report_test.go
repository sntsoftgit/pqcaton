// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
)

func edge(dstNode, dstAddr string) *discoveryv1.ObservedEdge {
	return &discoveryv1.ObservedEdge{SrcNodeId: "web-gw", DstNodeId: dstNode, DstAddr: dstAddr}
}

func completeness(covered, missing []commonv1.CollectionLayer) *discoveryv1.CollectionResult {
	return &discoveryv1.CollectionResult{
		Completeness: &commonv1.Completeness{LayersCovered: covered, LayersMissing: missing},
	}
}

// IC-R14 — **관측 노드를 선언 노드로 잇는다.**
//
// 자산 대조는 노드 이름이 글자 그대로 같아야 맞습니다. 그런데 collector는 자기가 붙인
// id(`node:<해시>`)나 fqdn으로 보냅니다 — 이름이 서로 다르면 선언한 자산은 전부 미관측으로,
// 관측된 자산은 전부 UNDECLARED로 오릅니다. **막히지 않고 그럴듯하게 틀리는 자리입니다.**
//
// 호스트명이 이름과 같으면 알아서 잇고, 그것으로 안 되면 사람이 적어 둔 「관측 이름」으로
// 잇습니다. 어디에도 안 걸리면 **관측이 부른 이름을 그대로 둡니다** — 억지로 하나를 고르면
// 남의 노드 자산이 붙고, 그 이름으로 UNDECLARED가 올라야 사람이 보고 적어 넣을 수 있습니다.
func TestResolveAssetNode(t *testing.T) {
	nodes := []decl.Node{
		{Name: "web-gw", IPs: []string{"10.0.0.1"}, ObservedAs: []string{"node:48596282fd2faf23"}},
		{Name: "pay-db", IPs: []string{"10.0.0.2"}},
	}
	for _, tc := range []struct {
		name     string
		id, fqdn string
		want     string
	}{
		{"이름이 그대로 온다", "web-gw", "", "web-gw"},
		{"적어 둔 관측 이름", "node:48596282fd2faf23", "ktydesktop", "web-gw"},
		{"fqdn 의 짧은 이름", "node:1a2b", "pay-db.corp.example", "pay-db"},
		{"fqdn 그대로", "node:1a2b", "pay-db", "pay-db"},
		{"대소문자는 가리지 않는다", "node:1a2b", "PAY-DB.corp", "pay-db"},
		{"어디에도 안 걸린다", "node:9f9f", "ktydesktop", "node:9f9f"},
	} {
		res := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{
			TargetNodeId: tc.id,
			Machine:      &commonv1.MachineIdentity{Fqdn: tc.fqdn},
		}}
		if got := report.ResolveAssetNode(res, nodes); got != tc.want {
			t.Errorf("%s: %q(fqdn %q) → %q, want %q", tc.name, tc.id, tc.fqdn, got, tc.want)
		}
	}
}

// IC-R15 — **이름이 관측 이름보다 우선하고, 겹친 관측 이름은 먼저 적힌 쪽이 가진다.**
//
// 겹친다는 사실은 `decl.Check`가 짚습니다(IC-D17). 그래도 잇기는 무엇 하나로 정해져야
// 합니다 — 뒤에 적힌 것으로 뒤집히면 **같은 파일이 순서만 바뀌어도** 자산이 다른 노드에
// 붙습니다.
func TestResolveAssetNodePrefersNamesAndFirstClaim(t *testing.T) {
	nodes := []decl.Node{
		{Name: "a", ObservedAs: []string{"node:1a2b", "pay-db"}},
		{Name: "b", ObservedAs: []string{"node:1a2b"}},
		{Name: "pay-db"},
	}
	for _, tc := range []struct{ id, want string }{
		{"node:1a2b", "a"},   // 먼저 적힌 쪽
		{"pay-db", "pay-db"}, // 이름이 관측 이름보다 우선한다
	} {
		res := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{TargetNodeId: tc.id}}
		if got := report.ResolveAssetNode(res, nodes); got != tc.want {
			t.Errorf("%q → %q, want %q", tc.id, got, tc.want)
		}
	}
}

// IC-R35(이름 하나의 결과) — fqdn이 이어지면 그것을 줄인 이름은 다투지 않는다. 다른 이름들이 같은 노드로 이어지면 그 노드이고, 다른 노드로 이어지면
// 고르지 않는다. 관측 id가 이어지면 다른 이름은 보지 않는다.
func TestResolveAssetNodeDoesNotGuess(t *testing.T) {
	nodes := []decl.Node{{Name: "db"}, {Name: "db.prod.example"}, {Name: "app", ObservedAs: []string{"mid-1", "app-old.example"}},
		{Name: "web", ObservedAs: []string{"mid-2", "node:77"}}}
	for _, tc := range []struct{ id, fqdn, machine, want string }{
		{"node:1", "db.prod.example", "", "db.prod.example"},
		{"node:1", "db.dev.example", "", "db"},
		{"node:1", "app.example", "mid-1", "app"},
		{"node:1", "app.example", "mid-2", "node:1"},
		{"node:77", "app.example", "mid-1", "web"},
		{"node:1", "nowhere.example", "", "node:1"},
	} {
		res := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{TargetNodeId: tc.id,
			Machine: &commonv1.MachineIdentity{Fqdn: tc.fqdn, MachineId: tc.machine}}}
		if got := report.ResolveAssetNode(res, nodes); got != tc.want {
			t.Errorf("%+v → %q", tc, got)
		}
	}
}

// IC-R8 — **관측 IP를 스코프 노드로 잇는다**(§1.4).
//
// 이어지지 않으면 선언 엣지와 영영 맞지 않아 **CONFIRMED여야 할 것이 UNDECLARED로 올라온다** —
// 틀린 답이 아니라 그럴듯한 답이라 눈으로는 안 잡힌다. 포트가 붙은 주소와 망 둘에 걸친
// 노드가 그 자리다.
func TestResolveEdgeDsts(t *testing.T) {
	nodes := []decl.Node{
		{Name: "pay-db", IPs: []string{"172.19.0.2", "172.18.0.2"}},
		{Name: "pay-app", IPs: []string{"172.19.0.4"}},
	}
	edges := []*discoveryv1.ObservedEdge{
		edge("", "172.19.0.4:8443"),
		edge("", "172.18.0.2"),
		edge("", "10.9.9.9:22"),
		edge("이미-이어짐", "172.19.0.4"),
		// 받은 쪽 기록의 상대(상류 v0.18.0부터): 포트 없는 IP이고, IPv4 연결을 IPv6 소켓으로 받으면 `::ffff:`가 붙는다.
		edge("", "::ffff:172.19.0.4"),
	}
	report.ResolveEdgeDsts(edges, nodes)
	want := []string{"pay-app", "pay-db", "", "이미-이어짐", "pay-app"}
	for i, w := range want {
		if got := edges[i].GetDstNodeId(); got != w {
			t.Errorf("%d번 엣지 = %q, want %q", i, got, w)
		}
	}
}

// IC-R9 — **커버와 강등을 가른다.** 강등을 커버로 세면 못 본 노드가 「봤다」가 되어
// 토폴로지의 점선이 실선이 된다.
func TestNetworkCoveredVsDegraded(t *testing.T) {
	nw := commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK
	art := commonv1.CollectionLayer_COLLECTION_LAYER_ARTIFACT

	if !report.NetworkCovered(completeness([]commonv1.CollectionLayer{nw}, nil)) {
		t.Error("실제로 캡처한 것을 커버로 세지 않았다")
	}
	degraded := completeness([]commonv1.CollectionLayer{art}, []commonv1.CollectionLayer{nw})
	if report.NetworkCovered(degraded) {
		t.Error("강등된 것을 커버로 셌다")
	}
	if !report.HasNetworkLayer(degraded) {
		t.Error("강등된 네트워크 결과가 자산 레인으로 흘러간다")
	}
	if report.HasNetworkLayer(completeness([]commonv1.CollectionLayer{art}, nil)) {
		t.Error("네트워크와 무관한 결과를 네트워크 레인으로 봤다")
	}
}

// IC-R10 — 중복은 지우되 **처음 순서를 지키고 입력을 덮지 않는다.**
func TestUniqKeepsFirstOrder(t *testing.T) {
	in := []string{"openssl-collector", "jvm-collector", "openssl-collector"}
	got := report.Uniq(in)
	if len(got) != 2 || got[0] != "openssl-collector" || got[1] != "jvm-collector" {
		t.Fatalf("%v", got)
	}
	if len(in) != 3 {
		t.Errorf("입력이 덮였다: %v", in)
	}
}

// IC-R11 — **못 읽은 파일을 알리지 않고 넘기지 않는다.** 빠진 노드를 모르면 「관측 안 됨」과
// 「못 읽음」이 뒤섞인다.
func TestLoadResultsReportsSkipped(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{{{"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := report.LoadResults(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || len(skipped) != 1 {
		t.Fatalf("결과 %d · 건너뜀 %d", len(got), len(skipped))
	}
}

// IC-R12 — 결과가 하나도 없어도 **선언만으로 대조가 돈다.** 전부 미관측으로 나오는 것이
// 맞는 답이고, 그것이 「없다」가 아니라 「아직 못 봤다」다.
func TestBuildWithNoResults(t *testing.T) {
	d := decl.Declaration{
		Org: "acme", Scope: []string{"web"},
		Nodes:  []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}},
		Assets: []decl.Asset{{Node: "web", Runtime: "openssl", Component: "libssl"}},
		Edges:  []decl.Edge{{Src: "web", Dst: "web", Port: 443, Proto: "TLS"}},
	}
	r, err := report.Build(t.TempDir(), d)
	if err != nil {
		t.Fatal(err)
	}
	c, u, un := r.Counts()
	if c != 0 || u != 0 || un != 1 {
		t.Errorf("CONFIRMED %d · UNDECLARED %d · UNOBSERVED %d — 관측이 없으면 전부 미관측이어야", c, u, un)
	}
	if !r.Uncovered["web"] {
		t.Error("통신을 관측하지 못한 노드로 세지 않았다")
	}
	if r.Org != "acme" {
		t.Errorf("조직 = %q", r.Org)
	}
}

// IC-R13 — **상류 enum 상수를 화면에 그대로 내보내지 않는다.**
//
// `COLLECTION_LAYER_ARTIFACT`가 화면에 뜨면 읽는 사람은 무엇을 못 봤다는 것인지 알 수
// 없습니다. 계층은 「관측이 어디서 왔나」이므로 그것을 적되, **원래 이름을 괄호에 남깁니다** —
// pqcota의 문서와 로그는 그 이름을 쓰므로 옮기기만 하면 두 쪽을 잇지 못합니다.
//
// **모르는 값은 그대로 냅니다.** 상류에 계층이 늘었을 때 알리지 않고 뭉개면, 못 본 계층이
// 화면에서 사라지는 것보다 나쁜 「본 것처럼 보이는」 상태가 됩니다.
func TestLayerLabelIsReadableAndKeepsTheRawName(t *testing.T) {
	for raw, want := range map[string]string{
		"COLLECTION_LAYER_ARTIFACT": "ARTIFACT",
		"COLLECTION_LAYER_NETWORK":  "NETWORK",
		"COLLECTION_LAYER_PROCESS":  "PROCESS",
		// 상류 v0.6.0이 더한 계층. 이름이 없으면 화면에 enum 상수가 그대로 뜬다.
		"COLLECTION_LAYER_CNG_INTROSPECTION": "CNG_INTROSPECTION",
	} {
		got := report.LayerLabel(raw)
		if !strings.Contains(got, want) {
			t.Errorf("%s → %q — 원래 이름이 사라졌다", raw, got)
		}
		if got == raw {
			t.Errorf("%s 를 그대로 냈다 — 사람이 읽을 말이 없다", raw)
		}
	}
	const unknown = "COLLECTION_LAYER_SOMETHING_NEW"
	if got := report.LayerLabel(unknown); got != unknown {
		t.Errorf("모르는 계층을 %q 로 뭉갰다 — 상류에 계층이 늘면 오류 없이 틀린다", got)
	}
}

// ★ IC-R17 — JSON Lines 결과도 읽는다. **형식은 확장자가 아니라 내용으로 가린다.**
//
// JVM 수집기는 노드에 JVM이 여럿일 수 있어 `.jsonl`(한 줄에 결과 하나)로 낸다. `*.json`만 고르면
// 그 노드의 JCA 자산이 통째로 「관측 안 됨」이 된다 — 아무것도 실패하지 않은 채로. 실제로 그랬고,
// 종단 데모를 돌려 보고서야 드러났다. 상류의 공식 디코더를 쓴 뒤로는 같은 파일을 같게 읽는다.
func TestLoadResultsReadsJSONLines(t *testing.T) {
	dir := t.TempDir()
	one := func(node, collector string) string {
		return `{"envelope":{"targetNodeId":"` + node + `","collectorId":"` + collector + `"}}`
	}
	// 단일 객체(들여쓰기 있는 .json)와 JSON Lines(.jsonl, 두 JVM)를 나란히 둔다.
	if err := os.WriteFile(filepath.Join(dir, "web-openssl.json"), []byte(one("web", "openssl-collector")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app-jca.jsonl"),
		[]byte(one("app", "jvm-collector")+"\n"+one("app", "jvm-collector")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, skipped, err := report.LoadResults(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("멀쩡한 파일을 건너뛰었다: %v", skipped)
	}
	if len(got) != 3 {
		t.Fatalf("결과 셋(json 하나 + jsonl 두 줄)이어야 한다: %d", len(got))
	}
	jvm := 0
	for _, r := range got {
		if r.GetEnvelope().GetCollectorId() == "jvm-collector" {
			jvm++
		}
	}
	if jvm != 2 {
		t.Errorf("JSON Lines 의 두 JVM 결과가 다 읽혀야 한다: %d", jvm)
	}
}

// IC-R29 — **대조는 선언의 줄마다 어느 노드의 기대인지를 읽고, 통신은 한 건으로 센다.** `web → db:5432`를 web(여는 쪽)과
// db(받는 쪽)가 각자 선언하고 db의 수집기만 그 연결을 기록했으면, 엣지는 한 줄이고 여는 쪽은 UNOBSERVED, 받는 쪽은
// CONFIRMED이며 한 줄 상태는 UNOBSERVED다. 선언한 통신은 한 건, 관측된 통신도 한 건으로 센다. 등록하지 않은 주소에서
// db가 받는 통신을 db의 기대로 선언하면 CONFIRMED다.
func TestBuildReadsWhichNodeExpectsAnEdge(t *testing.T) {
	dir := t.TempDir()
	tls := discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS
	server := discoveryv1.EdgeRole_EDGE_ROLE_SERVER
	writeResults(t, dir, resultFiles("db", "network-collector", 200, "3.0.2",
		&discoveryv1.ObservedEdge{SrcNodeId: "db", DstAddr: "10.0.0.1", Port: 5432, Protocol: tls, Role: server, NegotiatedGroup: "X25519"},
		&discoveryv1.ObservedEdge{SrcNodeId: "db", DstAddr: "203.0.113.9", Port: 5432, Protocol: tls, Role: server, NegotiatedGroup: "X25519"},
	))
	d := decl.Declaration{
		Org: "acme", Scope: []string{"web", "db"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}, {Name: "db", IPs: []string{"10.0.0.2"}}},
		Edges: []decl.Edge{
			{Src: "web", Dst: "db", Port: 5432, Proto: "TLS", ExpectAt: decl.ExpectSrc},
			{Src: "web", Dst: "db", Port: 5432, Proto: "TLS", ExpectAt: decl.ExpectDst},
			{Src: "203.0.113.9", Dst: "db", Port: 5432, Proto: "TLS", ExpectAt: decl.ExpectDst},
		},
	}
	r, err := report.Build(dir, d)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Edges) != 2 || r.DeclaredEdges != 2 || r.ObservedEdges != 2 {
		t.Fatalf("%d edges · %d declared · %d observed, want 2 of each: %+v", len(r.Edges), r.DeclaredEdges, r.ObservedEdges, r.Edges)
	}
	for _, e := range r.Edges {
		switch e.Key.Src {
		case "web":
			if e.State != reconcile.Unobserved || e.SrcResult != reconcile.SideUnobserved || e.DstResult != reconcile.SideConfirmed {
				t.Errorf("web → db: state %s src %v dst %v, want UNOBSERVED with the opening side unobserved and the accepting side confirmed", e.State, e.SrcResult, e.DstResult)
			}
		case "203.0.113.9":
			if e.State != reconcile.Confirmed || e.SrcResult != reconcile.SideNone || e.DstResult != reconcile.SideConfirmed || !e.OffScopeSrc {
				t.Errorf("unlisted address → db: state %s src %v dst %v, want CONFIRMED on the accepting side", e.State, e.SrcResult, e.DstResult)
			}
		default:
			t.Errorf("an edge from %q", e.Key.Src)
		}
	}
}
