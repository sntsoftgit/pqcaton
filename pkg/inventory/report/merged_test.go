// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

func mAt(sec int64) *timestamppb.Timestamp { return timestamppb.New(time.Unix(sec, 0).UTC()) }

// mOpenssl — 노드 하나의 openssl 결과. machine이 있으면 봉투에 싣는다.
func mOpenssl(node string, m *commonv1.MachineIdentity, sec int64, libs ...string) *discoveryv1.CollectionResult {
	var comps []string
	for _, l := range libs {
		comps = append(comps, `{"type":"cryptographic-asset","name":"`+l+`","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"}]}`)
	}
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "openssl-collector", CollectedAt: mAt(sec), Machine: m,
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx:        []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[` + strings.Join(comps, ",") + `]}`),
		CyclonedxSpecVersion: "1.6",
		Completeness:         &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
}

// mNet — 노드 하나의 network 결과. 주소마다 연 쪽 기록 하나.
func mNet(node string, sec int64, addrs ...string) *discoveryv1.CollectionResult {
	res := &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "network-collector", CollectedAt: mAt(sec),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK}},
	}
	for _, a := range addrs {
		port := uint32(443)
		if strings.HasSuffix(a, ":5432") {
			port = 5432
		}
		res.ObservedEdges = append(res.ObservedEdges, &discoveryv1.ObservedEdge{SrcNodeId: node, DstAddr: a, Port: port,
			Role: discoveryv1.EdgeRole_EDGE_ROLE_CLIENT, Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS,
			NegotiatedGroup: "X25519MLKEM768", ObservedCount: 3, FirstSeen: mAt(sec - 60), LastSeen: mAt(sec)})
	}
	return res
}

// mergedFrom — 결과들을 상류 메모리 원장에 적재하고, 선언의 노드를 흡수해 머지를 만든 뒤 선언과 대조한다. 정책 없이.
func mergedFrom(t *testing.T, d decl.Declaration, rs ...*discoveryv1.CollectionResult) *report.Result {
	t.Helper()
	return mergedWith(t, d, merge.Policy{}, rs...)
}

// mergedWith — mergedFrom을 자산 스코프 정책 pol로. 적재 · 흡수 · 처리 조건이 모두 그 정책이다.
func mergedWith(t *testing.T, d decl.Declaration, pol merge.Policy, rs ...*discoveryv1.CollectionResult) *report.Result {
	t.Helper()
	return mergedThen(t, d, pol, nil, rs...)
}

// mergedThen — mergedWith에서 흡수를 마친 뒤 머지를 만들기 전에 then을 부른다(제거 기록을 적는 자리).
func mergedThen(t *testing.T, d decl.Declaration, pol merge.Policy, then func(context.Context, *merge.MemStore, *merge.Rows),
	rs ...*discoveryv1.CollectionResult) *report.Result {
	t.Helper()
	ctx := context.Background()
	o := org.ID(d.OrgOrDefault())
	led, err := history.NewMemStoreIn(string(o))
	if err != nil {
		t.Fatal(err)
	}
	s, err := merge.NewMemStore(o)
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]bool{}
	for i, r := range rs {
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r}, ingest.IngestOptions{
			SnapshotPrefix: "m" + string(rune('a'+i)), RulesetVersion: normalize.RulesetVersion, Store: led, AssetPolicy: pol.Policy}); err != nil {
			t.Fatal(err)
		}
		nodes[r.GetEnvelope().GetTargetNodeId()] = true
	}
	for n := range nodes {
		ab := &merge.Absorber{Store: s, Ledger: led}
		if pol.Policy != nil {
			ab.Policies = []merge.Policy{pol}
		}
		if _, err := ab.AbsorbNode(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.Rows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if then != nil {
		then(ctx, s, rows)
		if rows, err = s.Rows(ctx); err != nil {
			t.Fatal(err)
		}
	}
	v, err := merge.Build(ctx, s, led, report.MergeTargets(rows, d.Nodes), merge.CurrentKeys(pol.Policy))
	if err != nil {
		t.Fatal(err)
	}
	r, err := report.FromMerge(v, d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func assetOf(t *testing.T, r *report.Result, node, comp string) reconcile.Reconciled {
	t.Helper()
	for _, a := range r.Assets {
		if a.Key.NodeID == node && a.Key.Component == comp {
			return a
		}
	}
	t.Fatalf("no asset %s/%s in %+v", node, comp, r.Assets)
	return reconcile.Reconciled{}
}

func edgeOf(t *testing.T, r *report.Result, dst string, port uint32) reconcile.ReconciledEdge {
	t.Helper()
	for _, e := range r.Edges {
		if e.Key.Dst == dst && e.Key.Port == port {
			return e
		}
	}
	t.Fatalf("no edge to %s:%d in %+v", dst, port, r.Edges)
	return reconcile.ReconciledEdge{}
}

func webDecl(assets ...string) decl.Declaration {
	d := decl.Declaration{Scope: []string{"web-01", "db-01"},
		Nodes: []decl.Node{{Name: "web-01", IPs: []string{"10.0.0.1"}}, {Name: "db-01", IPs: []string{"10.0.0.2"}}}}
	for _, a := range assets {
		d.Assets = append(d.Assets, decl.Asset{Node: "web-01", Runtime: "openssl", Component: a})
	}
	return d
}

// IC-MG32 — **머지 기반 대조는 「최근 결과에서 검출」인 항목만 관측으로 넣는다(설계안 5.11 결정 1 · 2).** 최근 결과에 있는
// libcrypto는 CONFIRMED다. 지난 결과에만 있던 선언 자산 libssl은 UNOBSERVED이고 「최근 결과에 없음」 이유가 달리며 필수
// 판정에 남는다. 한 번도 보지 못한 선언 자산 libgnutls는 이유 없는 UNOBSERVED다. 두 UNOBSERVED의 합이 전체 UNOBSERVED와
// 같다. 지난 결과에만 있던 미선언 libfoo는 대조에 들지 않고 「과거 검출 · 미선언」 목록에 마지막 검출 시각 · 확인 상태와 함께
// 오른다.
func TestMergedReconcileUsesOnlyLatestDetections(t *testing.T) {
	r := mergedFrom(t, webDecl("libcrypto", "libssl", "libgnutls"),
		mOpenssl("web-01", nil, 1700000100, "libcrypto", "libssl", "libfoo"),
		mOpenssl("web-01", nil, 1700000900, "libcrypto"))
	if a := assetOf(t, r, "web-01", "libcrypto"); a.State != reconcile.Confirmed || len(a.Unconfirmed) != 0 {
		t.Fatalf("libcrypto %+v", a)
	}
	ssl := assetOf(t, r, "web-01", "libssl")
	if ssl.State != reconcile.Unobserved || !reflect.DeepEqual(ssl.Unconfirmed, []string{merge.WhyNotInLatest}) || !ssl.NeedsReview {
		t.Fatalf("libssl %+v", ssl)
	}
	if a := assetOf(t, r, "web-01", "libgnutls"); a.State != reconcile.Unobserved || len(a.Unconfirmed) != 0 {
		t.Fatalf("libgnutls %+v", a)
	}
	_, undeclared, unobserved := r.Counts()
	plain, unconfirmed := r.UnobservedSplit()
	if undeclared != 0 || unobserved != 2 || plain != 1 || unconfirmed != 1 || plain+unconfirmed != unobserved {
		t.Fatalf("counts: undeclared %d, unobserved %d = %d + %d", undeclared, unobserved, plain, unconfirmed)
	}
	if len(r.Past) != 1 {
		t.Fatalf("past %+v", r.Past)
	}
	p := r.Past[0]
	if p.Asset.Component != "libfoo" || p.Asset.NodeID != "web-01" || p.State != merge.StateNotConfirmed ||
		!reflect.DeepEqual(p.Why, []string{merge.WhyNotInLatest}) || p.LastNs != time.Unix(1700000100, 0).UnixNano() {
		t.Fatalf("past libfoo %+v", p)
	}
	if r.Merge == nil || r.Merge.Version == "" {
		t.Fatal("the merge-based result should carry its merge")
	}
}

// IC-MG33 — **머지 기반 대조도 노드를 스냅샷 보고서와 같은 규칙으로 잇는다.** 수집기가 자기 id(`node:<해시>`)로 보내고 봉투에
// fqdn만 있어도, 흡수할 때 남긴 다른 이름으로 그 노드를 머지 대상에 넣고 선언 노드 web-01에 잇는다(`observed_as` 없이).
// 같은 선언 노드로 이어지는 관측 이름이 둘이고 한쪽만 최근 결과에서 검출하면, 그 항목은 관측된 것이고 지난 목록에 오르지
// 않는다. 선언과 조직이 다른 머지는 대조하지 않는다.
func TestMergedReconcileResolvesNodesByName(t *testing.T) {
	m := &commonv1.MachineIdentity{Fqdn: "WEB-01.corp.example", MachineId: "mid-7"}
	r := mergedFrom(t, webDecl("libcrypto"), mOpenssl("node:ab12", m, 1700000100, "libcrypto"))
	if a := assetOf(t, r, "web-01", "libcrypto"); a.State != reconcile.Confirmed {
		t.Fatalf("libcrypto %+v", a)
	}
	if !reflect.DeepEqual(r.Merge.Nodes, []string{"db-01", "node:ab12", "web-01"}) {
		t.Fatalf("merge targets %v", r.Merge.Nodes)
	}
	if !reflect.DeepEqual(r.SeenBy["web-01"], []string{"openssl-collector"}) {
		t.Fatalf("seen by %v", r.SeenBy)
	}
	r2 := mergedFrom(t, webDecl(),
		mOpenssl("node:old", m, 1700000100, "libcrypto"), mOpenssl("node:old", m, 1700000200),
		mOpenssl("node:ab12", m, 1700000100, "libcrypto"))
	if a := assetOf(t, r2, "web-01", "libcrypto"); a.State != reconcile.Undeclared || len(r2.Past) != 0 {
		t.Fatalf("one name still sees it: %+v, past %+v", a, r2.Past)
	}
	other := webDecl("libcrypto")
	other.Org = "another-org"
	if _, err := report.FromMerge(r.Merge, other); !errors.Is(err, report.ErrMergeOrg) {
		t.Fatalf("another organization: %v", err)
	}
}

// IC-MG34 — **통신도 최근 결과에서 관측한 것만 관측이다.** 최근 결과의 443은 CONFIRMED이고, 지난 결과에만 있던 선언 통신
// 5432는 UNOBSERVED에 「최근 결과에 없음」이 달린다. 지난 결과에만 있던 미선언 통신은 지난 목록에 대조의 키와 함께 오른다.
// 최근 결과가 네트워크 계층을 덮었으므로 web-01은 미관측 노드가 아니다.
func TestMergedReconcileEdges(t *testing.T) {
	d := webDecl()
	d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}, {Src: "web-01", Dst: "db-01", Port: 5432, Proto: "TLS"}}
	r := mergedFrom(t, d,
		mNet("web-01", 1700000100, "10.0.0.2:443", "10.0.0.2:5432", "10.0.0.9:443"),
		mNet("web-01", 1700000900, "10.0.0.2:443"))
	if e := edgeOf(t, r, "db-01", 443); e.State != reconcile.Confirmed || len(e.Unconfirmed) != 0 {
		t.Fatalf("443 %+v", e)
	}
	if e := edgeOf(t, r, "db-01", 5432); e.State != reconcile.Unobserved || !reflect.DeepEqual(e.Unconfirmed, []string{merge.WhyNotInLatest}) {
		t.Fatalf("5432 %+v", e)
	}
	if len(r.Past) != 1 || r.Past[0].Kind != merge.ItemEdge || r.Past[0].Edge.Dst != "10.0.0.9:443" || r.Past[0].Edge.Src != "web-01" {
		t.Fatalf("past %+v", r.Past)
	}
	if r.Uncovered["web-01"] || !r.Uncovered["db-01"] {
		t.Fatalf("uncovered %v", r.Uncovered)
	}
}

// IC-MG190 — **머지의 등급은 최근 결과의 협상만으로 정하고, 횟수는 최근 결과의 것과 누적을 따로 싣는다(이슈 #18).** 지난 결과에만 있는 고전
// 협상은 등급을 바꾸지 않고, 마지막으로 본 때와 함께 Earlier에 남는다. 연 쪽과 받은 쪽의 횟수는 따로다. 흡수한 순서와 무관하다.
func TestMergedEdgeGroups(t *testing.T) {
	d := webDecl()
	d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}}
	const day1, day2, day3 = 1700000100, 1700000500, 1700000900
	net := func(node string, sec int64, role discoveryv1.EdgeRole, addr string, groups map[string]uint64) *discoveryv1.CollectionResult {
		res := mNet(node, sec)
		for _, g := range []string{"X25519MLKEM768", "x25519", ""} {
			if n := groups[g]; n > 0 {
				res.ObservedEdges = append(res.ObservedEdges, &discoveryv1.ObservedEdge{SrcNodeId: node, DstAddr: addr, Port: 443, Role: role,
					Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, NegotiatedGroup: g, ObservedCount: n, FirstSeen: mAt(sec - 60), LastSeen: mAt(sec)})
			}
		}
		return res
	}
	web := func(sec int64, groups map[string]uint64) *discoveryv1.CollectionResult {
		return net("web-01", sec, discoveryv1.EdgeRole_EDGE_ROLE_CLIENT, "10.0.0.2:443", groups)
	}
	db := func(sec int64, groups map[string]uint64) *discoveryv1.CollectionResult {
		return net("db-01", sec, discoveryv1.EdgeRole_EDGE_ROLE_SERVER, "10.0.0.1", groups)
	}
	ns := func(sec int64) int64 { return time.Unix(sec, 0).UnixNano() }
	pqc, old := discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID, discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL

	rs := []*discoveryv1.CollectionResult{
		web(day1, map[string]uint64{"x25519": 40}),
		web(day2, map[string]uint64{"x25519": 20, "X25519MLKEM768": 9}),
		web(day3, map[string]uint64{"X25519MLKEM768": 30}),
		db(day2, map[string]uint64{"X25519MLKEM768": 8}),
	}
	for _, order := range [][]int{{0, 1, 2, 3}, {3, 2, 1, 0}} {
		var in []*discoveryv1.CollectionResult
		for _, i := range order {
			in = append(in, rs[i])
		}
		r := mergedFrom(t, d, in...)
		e := edgeOf(t, r, "db-01", 443)
		if e.Posture != pqc || e.Mix() != reconcile.MixNone || !reflect.DeepEqual(e.Groups, []reconcile.EdgeGroup{{Group: "X25519MLKEM768", Posture: pqc,
			SeenByClient: true, SeenByServer: true, ClientCount: 30, ServerCount: 8, ClientTotal: 39, ServerTotal: 8, LastNs: ns(day3)}}) {
			t.Fatalf("latest %+v", e.Groups)
		}
		if !reflect.DeepEqual(e.Earlier, []reconcile.EdgeGroup{{Group: "x25519", Posture: old, SeenByClient: true, ClientTotal: 60, LastNs: ns(day2)}}) {
			t.Fatalf("earlier %+v", e.Earlier)
		}
		var b strings.Builder
		report.WriteEdges(&b, r.Edges, nil)
		for _, want := range []string{"🟢 PQC 1 · 🔴 classical 0 · ⚪ unknown 0",
			"[earlier results only: 🔴 x25519 (opens 60; last 2023-11-14T22:21:40Z)]"} {
			if !strings.Contains(b.String(), want) {
				t.Errorf("no %q in\n%s", want, b.String())
			}
		}
	}

	// 최근 결과에 둘 다 있으면 섞인 엣지다. 결과 폴더에서 읽은 것과 등급이 같다.
	r := mergedFrom(t, d, rs[0], rs[1])
	if e := edgeOf(t, r, "db-01", 443); e.Posture != old || e.Mix() != reconcile.MixPQCClassical || r.MixedEdges() != 1 || e.Earlier != nil ||
		e.Groups[0].ClientCount != 20 || e.Groups[0].ClientTotal != 60 || e.Groups[1].ClientCount != 9 || e.Groups[1].ClientTotal != 9 {
		t.Fatalf("mixed %+v", e)
	}
	// 최근 결과가 PQC를 봤지만 횟수를 적지 않았으면 봤다고 적는다. 지난 결과의 횟수만 적지 않는다.
	uncounted := web(day3, map[string]uint64{"X25519MLKEM768": 1, "x25519": 3})
	uncounted.ObservedEdges[0].ObservedCount = 0
	r = mergedFrom(t, d, web(day1, map[string]uint64{"X25519MLKEM768": 3}), uncounted)
	var text strings.Builder
	report.WriteEdges(&text, r.Edges, nil)
	if want := "[mixed: PQC and classical] [negotiated: 🔴 x25519 (opens 3) · 🟢 X25519MLKEM768 (opens seen, 3 in earlier results)]"; !strings.Contains(text.String(), want) {
		t.Errorf("no %q in\n%s", want, text.String())
	}
	// 선언한 통신을 최근 결과에서 하나도 보지 못했으면 등급은 불명이고, 지난 협상은 남는다.
	r = mergedFrom(t, d, rs[0], web(day3, nil))
	if e := edgeOf(t, r, "db-01", 443); e.State != reconcile.Unobserved || e.Groups != nil || e.Posture != 0 || len(e.Earlier) != 1 || e.Earlier[0].ClientTotal != 40 {
		t.Fatalf("not in the latest result %+v", e)
	}
}

// IC-R34 — **결과 폴더도 통신의 관측 노드를 머지와 같은 규칙으로 선언 노드에 잇는다(이슈 #18).** 수집기가 자기 id로 보내도, 연 쪽과 받은 쪽의
// 기록은 선언한 통신 한 건으로 모이고 섞인 협상이 드러난다. 관측 이름(observed_as)으로 잇든 봉투의 fqdn으로 잇든, 이름을 그 노드의 다른 결과만
// 들고 있든, 어느 쪽이 고전을 봤든 결과 폴더와 머지의 엣지가 같다. 근거의 스냅샷은 원천 노드의 이름과 지문 그대로다.
func TestFolderLinksEdgeNodesLikeTheMerge(t *testing.T) {
	m := &commonv1.MachineIdentity{Fqdn: "web-01.corp.example"}
	client, server := discoveryv1.EdgeRole_EDGE_ROLE_CLIENT, discoveryv1.EdgeRole_EDGE_ROLE_SERVER
	const pqc, old = "X25519MLKEM768", "x25519"
	for name, tc := range map[string]struct {
		alias    bool                      // web-01의 observed_as에 node:ab12
		fqdn     string                    // web 쪽 network 결과의 봉투
		withName *commonv1.MachineIdentity // 같은 노드의 openssl 결과가 들고 온 이름
	}{
		"observed_as":                          {alias: true},
		"fqdn":                                 {fqdn: "web-01.corp.example"},
		"only another result carries the name": {withName: m},
	} {
		for _, groups := range [][2]string{{old, pqc}, {pqc, old}} {
			for _, reversed := range []bool{false, true} { // web-01이 여는 통신과 받는 통신
				d := webDecl("libcrypto")
				if tc.alias {
					d.Nodes[0].ObservedAs = []string{"node:ab12"}
				}
				d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}}
				web := mEdge("node:ab12", tc.fqdn, 1700000100, client, "10.0.0.2:443", 443)
				db := mEdge("db-01", "", 1700000100, server, "10.0.0.1", 443)
				if reversed {
					d.Edges = []decl.Edge{{Src: "db-01", Dst: "web-01", Port: 443, Proto: "TLS"}}
					web = mEdge("node:ab12", tc.fqdn, 1700000100, server, "10.0.0.2", 443)
					db = mEdge("db-01", "", 1700000100, client, "10.0.0.1:443", 443)
				}
				web.ObservedEdges[0].NegotiatedGroup, web.ObservedEdges[0].ObservedCount = groups[0], 3
				db.ObservedEdges[0].NegotiatedGroup, db.ObservedEdges[0].ObservedCount = groups[1], 3
				ssl := mOpenssl("node:ab12", tc.withName, 1700000100, "libcrypto")
				dir := t.TempDir()
				writeResults(t, dir, web, ssl, db)
				folder, err := report.Build(dir, d)
				if err != nil {
					t.Fatal(err)
				}
				merged := mergedFrom(t, d, web, ssl, db)
				for where, r := range map[string]*report.Result{"folder": folder, "merge": merged} {
					p, c, u := r.Postures()
					if len(r.Edges) != 1 || p != 0 || c != 1 || u != 0 || r.MixedEdges() != 1 || r.Edges[0].State != reconcile.Confirmed ||
						!r.Edges[0].SeenByClient || !r.Edges[0].SeenByServer || len(r.Uncovered) != 0 {
						t.Errorf("%s, %v, reversed %t, %s: PQC %d classical %d unknown %d, %+v", name, groups, reversed, where, p, c, u, r.Edges)
					}
					if a := assetOf(t, r, "web-01", "libcrypto"); a.State != reconcile.Confirmed {
						t.Errorf("%s, %s: libcrypto %+v", name, where, a)
					}
				}
				same := slices.Clone(merged.Edges)
				for i := range same { // 누적은 머지에만 있다
					same[i].Groups = slices.Clone(same[i].Groups)
					for k := range same[i].Groups {
						g := &same[i].Groups[k]
						g.ClientTotal, g.ServerTotal, g.LastNs = 0, 0, 0
					}
				}
				if !reflect.DeepEqual(folder.Edges, same) {
					t.Errorf("%s: folder %+v\nmerge %+v", name, folder.Edges, same)
				}
				// 이름을 잇지 않는 선언으로 읽은 스냅샷과 같다: 원천 노드의 이름이 그대로고 지문이 바뀌지 않는다.
				plain, err := report.Build(dir, decl.Declaration{Org: d.Org, Scope: d.Scope})
				if err != nil || !reflect.DeepEqual(folder.Snapshots, plain.Snapshots) || folder.Snapshots[0].SourceNodeID != "node:ab12" {
					t.Errorf("%s: snapshots %+v, want %+v (%v)", name, folder.Snapshots, plain.Snapshots, err)
				}
			}
		}
	}
}

// IC-R35 — **관측 노드의 이름들이 서로 다른 선언 노드로 이어지면 고르지 않고 알린다(이슈 #18).** 같은 id의 network 결과는 web-01을, 앞선 openssl
// 결과는 web-02를 이름으로 들고 있다. 결과를 읽는 어느 순서에서도 결과 폴더와 머지가 같은 답을 낸다: 그 노드의 자산과 통신은 관측 id로 남고
// 충돌이 보고서와 세션 경고에 오른다. 선언의 observed_as에 id를 적으면 그것이 이름보다 앞서고, 섞인 엣지 하나로 모인다.
func TestConflictingNodeNamesAreNotGuessed(t *testing.T) {
	for _, tc := range []struct {
		web, ssl       string // 두 결과의 fqdn
		alias1, alias2 []string
		name1, name2   string // 이어지는 이름
	}{
		{web: "web-01.example", ssl: "web-02.example", name1: "web-01", name2: "web-02"},
		// 한 결과의 fqdn이 다른 결과의 fqdn으로 시작한다. 줄인 호스트명이 아니다.
		{"web.prod.example", "web.prod", []string{"web.prod.example"}, []string{"web.prod"}, "web.prod.example", "web.prod"},
		// 짧은 이름은 다른 결과의 fqdn을 줄인 것이다. 이쪽 fqdn이 이어졌다고 빼지 않는다.
		{"web.prod.example", "web.dev.example", []string{"web.prod.example"}, []string{"web"}, "web.prod.example", "web"},
	} {
		t.Run(tc.web+" and "+tc.ssl, func(t *testing.T) {
			conflictingNames(t, tc.web, tc.ssl, tc.alias1, tc.alias2, []report.NameClaim{{Name: tc.name1, Node: "web-01"}, {Name: tc.name2, Node: "web-02"}})
		})
	}
}

func conflictingNames(t *testing.T, webName, sslName string, alias1, alias2 []string, claims []report.NameClaim) {
	t.Helper()
	slices.SortFunc(claims, func(a, b report.NameClaim) int { return strings.Compare(a.Name, b.Name) })
	d := webDecl("libcrypto")
	d.Nodes[0].ObservedAs = alias1
	d.Scope = append(d.Scope, "web-02")
	d.Nodes = append(d.Nodes, decl.Node{Name: "web-02", IPs: []string{"10.0.0.3"}, ObservedAs: alias2})
	d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}}
	fixed := d
	fixed.Nodes = slices.Clone(d.Nodes)
	fixed.Nodes[0].ObservedAs = append(slices.Clone(alias1), "node:ab12")

	web := mEdge("node:ab12", webName, 1700000900, discoveryv1.EdgeRole_EDGE_ROLE_CLIENT, "10.0.0.2:443", 443)
	ssl := mOpenssl("node:ab12", &commonv1.MachineIdentity{Fqdn: sslName}, 1700000100, "libcrypto")
	db := mEdge("db-01", "", 1700000900, discoveryv1.EdgeRole_EDGE_ROLE_SERVER, "10.0.0.1", 443)
	db.ObservedEdges[0].NegotiatedGroup = "x25519"

	want := []report.NameConflict{{NodeID: "node:ab12", Claims: claims}}
	for _, in := range [][]*discoveryv1.CollectionResult{{web, ssl, db}, {ssl, web, db}, {db, ssl, web}, {db, web, ssl}} {
		dir := t.TempDir()
		writeResults(t, dir, in...)
		build := func(d decl.Declaration) map[string]*report.Result {
			folder, err := report.Build(dir, d)
			if err != nil {
				t.Fatal(err)
			}
			return map[string]*report.Result{"folder": folder, "merge": mergedFrom(t, d, in...)}
		}
		for where, r := range build(d) {
			if !reflect.DeepEqual(r.NameConflicts, want) {
				t.Errorf("%s: conflicts %+v", where, r.NameConflicts)
			}
			if a := assetOf(t, r, "node:ab12", "libcrypto"); a.State != reconcile.Undeclared {
				t.Errorf("%s: libcrypto %+v", where, a)
			}
			var srcs []string
			for _, e := range r.Edges {
				srcs = append(srcs, e.Key.Src+" "+e.Group)
			}
			if !reflect.DeepEqual(srcs, []string{"node:ab12 X25519MLKEM768", "web-01 x25519"}) {
				t.Errorf("%s: edges %v", where, srcs)
			}
			b, err := review.FromReport(r, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(b.Warnings, func(w review.Warning) bool {
				return w.Code == review.WarnNameConflict && strings.Contains(w.English(), want[0].Detail()+" (")
			}) {
				t.Errorf("%s: warnings %+v", where, b.Warnings)
			}
		}
		for where, r := range build(fixed) {
			if p, c, _ := r.Postures(); len(r.Edges) != 1 || p != 0 || c != 1 || r.MixedEdges() != 1 || r.NameConflicts != nil ||
				assetOf(t, r, "web-01", "libcrypto").State != reconcile.Confirmed {
				t.Errorf("%s, with observed_as: %+v, conflicts %+v", where, r.Edges, r.NameConflicts)
			}
		}
	}
}

// mJvm — 배포본 하나의 jvm 결과. kind가 비면 배포본을 알 수 없는 관측 실패(구성 요소 없음, JVM 계층 빠짐)다.
func mJvm(node string, sec int64, kind string) *discoveryv1.CollectionResult {
	res := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "jvm-collector",
		CollectedAt: mAt(sec), DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION}}
	if kind == "" {
		res.Completeness = &commonv1.Completeness{LayersMissing: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_JVM_INTROSPECTION},
			Note: "attach failed"}
		return res
	}
	res.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset","name":"jca-provider-chain",
        "properties":[{"name":"pqcota:crypto_runtime","value":"jca"},{"name":"pqcota:jca.provider_set","value":"SUN"},
        {"name":"pqcota:jca.app_key_kind","value":"` + kind + `"},{"name":"pqcota:app_keys","value":"app-1"}]}]}`)
	res.CyclonedxSpecVersion = "1.6"
	res.Completeness = &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_JVM_INTROSPECTION}}
	return res
}

// IC-MG36 — **노드의 빠진 계층은 기준 단위마다 최근 결과와 배포본을 알 수 없는 JVM 실패에서 센다.** JVM 실패만 있는 노드에서
// 선언한 jca 자산은 재수집 후보다. 같은 노드의 다른 JVM 결과가 그 계층을 덮었으면 빠진 계층이 아니다(상류 정규화와 같이 빠진
// 계층의 합에서 덮은 계층을 뺀다).
func TestMergedReconcileGaps(t *testing.T) {
	d := webDecl()
	d.Assets = []decl.Asset{{Node: "web-01", Runtime: "jca", Component: "jca-other"}}
	r := mergedFrom(t, d, mJvm("web-01", 1700000100, ""))
	if a := assetOf(t, r, "web-01", "jca-other"); !a.RescanCandidate || !reflect.DeepEqual(r.AssetGapsByNode["web-01"],
		[]string{commonv1.CollectionLayer_COLLECTION_LAYER_JVM_INTROSPECTION.String()}) {
		t.Fatalf("only a failure: %+v, gaps %v", a, r.AssetGapsByNode)
	}
	r = mergedFrom(t, d, mJvm("web-01", 1700000100, ""), mJvm("web-01", 1700000900, "jar-name"))
	if a := assetOf(t, r, "web-01", "jca-other"); a.RescanCandidate || len(r.AssetGapsByNode["web-01"]) != 0 {
		t.Fatalf("a covered layer: %+v, gaps %v", a, r.AssetGapsByNode)
	}
}

// mOpensslAt — 이름과 설치 경로를 짝으로 준 openssl 결과. 상류는 경로가 다르면 다른 finding으로 본다.
func mOpensslAt(node string, sec int64, namePath ...string) *discoveryv1.CollectionResult {
	res := mOpenssl(node, nil, sec)
	var comps []string
	for i := 0; i+1 < len(namePath); i += 2 {
		comps = append(comps, `{"type":"cryptographic-asset","name":"`+namePath[i]+`","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"},
        {"name":"pqcota:openssl.path","value":"`+namePath[i+1]+`"}]}`)
	}
	res.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[` + strings.Join(comps, ",") + `]}`)
	return res
}

// IC-MG37 — **대조에 넣는 근거는 기준 단위의 최근 결과에서 검출된 것뿐이다.** 같은 libssl에 관리 근거(/usr/lib, 이름 libssl)와
// 정책 제외 근거(/opt/app, 이름 libssl.so.3)가 있던 지난 결과 뒤에 제외 근거만 남은 최근 결과가 오면, 선언한 libssl은 CONFIRMED이되
// 관리 축은 정책 제외(EXCLUDED_BY_POLICY)이고 정책 충돌로 안내된다. 지난 관리 근거는 머지에 이력으로 남는다.
func TestMergedReconcileUsesOnlyLatestEvidence(t *testing.T) {
	r := mergedWith(t, webDecl("libssl"), sslPolicy(t),
		mOpensslAt("web-01", 1700000100, "libssl", "/usr/lib/libssl.so.3", "libssl.so.3", "/opt/app/libssl.so.3"),
		mOpensslAt("web-01", 1700000900, "libssl.so.3", "/opt/app/libssl.so.3"))
	a := assetOf(t, r, "web-01", "libssl")
	if a.State != reconcile.Confirmed || a.Managed != reconcile.ExcludedByPolicy || len(a.Sources) != 0 || len(a.ExcludedSources) != 1 {
		t.Fatalf("libssl %+v", a)
	}
	if len(r.PolicyConflicts) != 1 || r.PolicyConflicts[0].Key != a.Key || r.ManagedAssets != 0 {
		t.Fatalf("policy conflicts %+v, managed %d", r.PolicyConflicts, r.ManagedAssets)
	}
	managedBefore := false
	for _, it := range r.Merge.Merged.Items {
		for _, e := range it.Evidence {
			managedBefore = managedBefore || (e.Detection.Managed && e.Detection.Summary.Path == "/usr/lib/libssl.so.3")
		}
	}
	if !managedBefore {
		t.Fatal("the earlier managed evidence should stay in the merge as history")
	}
}

// sslPolicy — 이름이 libssl.so로 시작하는 openssl 자산을 빼는 정책.
func sslPolicy(t *testing.T) merge.Policy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "asset-scope.csv")
	if err := os.WriteFile(path, []byte("action,runtime,lib,app_key,note\nexclude,openssl,libssl.so*,*,vendored copy\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pol, err := merge.LoadPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	return pol
}

// IC-MG39 — **같은 시각 결과가 충돌한 기준 단위의 근거는 대조에 넣지 않는다.** 같은 libssl을 두 수집기(두 기준 단위)가 본다.
// 정상 단위의 최근 결과에는 정책 제외 근거만 있고, 다른 단위는 같은 시각의 서로 다른 결과 둘이 충돌하며 둘 다 관리 근거를 담는다.
// 항목은 정상 단위에서 검출되었으므로 대조에 들지만 관리 축은 정책 제외(EXCLUDED_BY_POLICY)다. 충돌 단위의 관리 근거는 머지에
// 이력으로 남고, 충돌은 단위에 표시된다.
func TestMergedReconcileSkipsConflictingUnits(t *testing.T) {
	excludedOnly := mOpensslAt("web-01", 1700000900, "libssl.so.3", "/opt/app/libssl.so.3")
	b1 := mOpensslAt("web-01", 1700000900, "libssl", "/usr/lib/libssl.so.3")
	b2 := mOpensslAt("web-01", 1700000900, "libssl", "/usr/lib/libssl.so.3", "libcrypto", "/usr/lib/libcrypto.so.3")
	b1.Envelope.CollectorId, b2.Envelope.CollectorId = "openssl-collector-b", "openssl-collector-b"
	r := mergedWith(t, webDecl("libssl"), sslPolicy(t), excludedOnly, b1, b2)
	a := assetOf(t, r, "web-01", "libssl")
	if a.State != reconcile.Confirmed || a.Managed != reconcile.ExcludedByPolicy || len(a.Sources) != 0 || len(r.PolicyConflicts) != 1 {
		t.Fatalf("libssl %+v, conflicts %+v", a, r.PolicyConflicts)
	}
	conflict, kept := false, false
	for _, u := range r.Merge.Merged.Units {
		conflict = conflict || (u.UnitKey == "openssl-collector-b" && u.Conflict)
	}
	for _, it := range r.Merge.Merged.Items {
		for _, e := range it.Evidence {
			kept = kept || (e.Detection.Managed && e.Detection.Summary.Path == "/usr/lib/libssl.so.3")
		}
	}
	if !conflict || !kept {
		t.Fatalf("conflict marked %t, managed evidence kept %t", conflict, kept)
	}
}

// mEdge — 관측 노드 id와 봉투의 fqdn을 준 network 결과. 기록 하나: role이 SERVER면 받은 쪽 기록(상대는 포트 없는 IP)이다.
func mEdge(node, fqdn string, sec int64, role discoveryv1.EdgeRole, addr string, port uint32) *discoveryv1.CollectionResult {
	res := mNet(node, sec)
	res.Envelope.Machine = &commonv1.MachineIdentity{Fqdn: fqdn}
	res.ObservedEdges = []*discoveryv1.ObservedEdge{{SrcNodeId: node, DstAddr: addr, Port: port, Role: role,
		Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, NegotiatedGroup: "X25519MLKEM768", ObservedCount: 1,
		FirstSeen: mAt(sec - 60), LastSeen: mAt(sec)}}
	return res
}

// IC-MG38 — **통신의 관측 노드도 자산과 같은 규칙으로 선언 노드에 잇는다.** 여는 쪽 수집기가 node:ab12(fqdn web-01), 받는 쪽
// 수집기가 node:cd34(fqdn db-01)로 보내도, 두 기록은 선언한 통신 web-01 → db-01:443 한 건으로 합쳐져 양쪽에서 관측된 CONFIRMED다.
// 지난 결과에만 있던 별칭의 통신(5432)도 같은 규칙으로 이어져 선언한 통신에 「최근 결과에 없음」이 달리고, 다른 통신은 생기지 않는다.
func TestMergedReconcileLinksEdgeNodes(t *testing.T) {
	d := webDecl()
	d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}, {Src: "web-01", Dst: "db-01", Port: 5432, Proto: "TLS"}}
	client := discoveryv1.EdgeRole_EDGE_ROLE_CLIENT
	r := mergedFrom(t, d,
		mEdge("node:ab12", "web-01.corp.example", 1700000100, client, "10.0.0.2:5432", 5432),
		mEdge("node:ab12", "web-01.corp.example", 1700000900, client, "10.0.0.2:443", 443),
		mEdge("node:cd34", "db-01.corp.example", 1700000900, discoveryv1.EdgeRole_EDGE_ROLE_SERVER, "10.0.0.1", 443))
	e := edgeOf(t, r, "db-01", 443)
	if e.Key.Src != "web-01" || e.State != reconcile.Confirmed || !e.SeenByClient || !e.SeenByServer {
		t.Fatalf("443 %+v", e)
	}
	if e := edgeOf(t, r, "db-01", 5432); e.Key.Src != "web-01" || e.State != reconcile.Unobserved ||
		!reflect.DeepEqual(e.Unconfirmed, []string{merge.WhyNotInLatest}) {
		t.Fatalf("5432 %+v", e)
	}
	if len(r.Edges) != 2 || len(r.Past) != 0 || len(r.UnconfirmedEdges) != 0 {
		t.Fatalf("edges %+v, past %+v", r.Edges, r.Past)
	}
}

// IC-MG35 — **상류 EdgeIdentity는 관측 기록으로 그대로 되살아난다.** 앱 키에 「|」가 있어도 되살린 기록의 키가 원래 키와
// 같다. 칸이 모자라거나 열거형 이름을 모르면 거절한다.
func TestEdgeFromIdentity(t *testing.T) {
	oe := &discoveryv1.ObservedEdge{SrcNodeId: "web-01", DstAddr: "[fe80::1]:443", Port: 443,
		Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, Role: discoveryv1.EdgeRole_EDGE_ROLE_SERVER,
		DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION, NegotiatedGroup: "X25519MLKEM768",
		Cipher: "TLS_AES_128_GCM_SHA256", AppKey: "nginx|worker", AppKeyKind: "exe-path"}
	id := normalize.EdgeIdentity(oe)
	got, err := report.EdgeFromIdentity(id)
	if err != nil || normalize.EdgeIdentity(got) != id || got.GetAppKey() != "nginx|worker" || got.GetRole() != oe.GetRole() {
		t.Fatalf("round trip: %v, %+v", err, got)
	}
	for _, bad := range []string{"a|b|c", strings.Replace(id, "NETWORK_PROTOCOL_TLS", "NETWORK_PROTOCOL_XYZ", 1)} {
		if _, err := report.EdgeFromIdentity(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// IC-MG41 — **머지 저장소가 비어 있어도 흡수 대상을 찾는다(설계안 5.11 둘째 단계).** 수집기가 자기 id(`node:ab12`)로 적재하고
// 봉투에 호스트명만 실었으면, 흡수한 기록이 없으니 MergeTargets로는 찾지 못한다. Targets는 상류 이력의 원천 결과 봉투로 그
// 노드를 선언 노드 web-01에 이어 대상에 넣는다. 선언에 이어지지 않는 노드(node:zz99, 봉투 mail-01)는 넣지 않는다. 그 대상으로
// 흡수하고 BuildMerged로 만든 보고서에서 libcrypto는 web-01의 CONFIRMED다.
func TestTargetsFindFirstAbsorptionFromEnvelope(t *testing.T) {
	ctx := context.Background()
	d := webDecl("libcrypto")
	led, err := history.NewMemStoreIn(d.OrgOrDefault())
	if err != nil {
		t.Fatal(err)
	}
	s, err := merge.NewMemStore(org.ID(d.OrgOrDefault()))
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range []*discoveryv1.CollectionResult{
		mOpenssl("node:ab12", &commonv1.MachineIdentity{Fqdn: "WEB-01.corp.example"}, 1700000100, "libcrypto"),
		mOpenssl("node:zz99", &commonv1.MachineIdentity{Fqdn: "mail-01.corp.example"}, 1700000100, "libcrypto"),
	} {
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r}, ingest.IngestOptions{
			SnapshotPrefix: "t" + string(rune('a'+i)), RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
			t.Fatal(err)
		}
	}
	empty, err := s.Rows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := report.MergeTargets(empty, d.Nodes); !reflect.DeepEqual(got, []string{"db-01", "web-01"}) {
		t.Fatalf("without absorbed records the names are not known yet: %v", got)
	}
	got, err := report.Targets(empty, led, d.Nodes)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"db-01", "node:ab12", "web-01"}) {
		t.Fatalf("targets from an empty merge store %v", got)
	}
	ab := &merge.Absorber{Store: s, Ledger: led}
	for _, n := range got {
		if _, err := ab.AbsorbNode(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	r, err := report.BuildMerged(ctx, s, led, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := assetOf(t, r, "web-01", "libcrypto"); a.State != reconcile.Confirmed {
		t.Fatalf("libcrypto %+v", a)
	}
	if len(r.Unabsorbed()) != 0 {
		t.Fatalf("everything was absorbed: %v", r.Unabsorbed())
	}
}

// vanishing — 원천 결과의 원문을 처음 vanish번은 읽지 못하는 상류 이력(대상을 고르는 도중 보존 정리가 끼어든 것). 음수면
// 늘 읽지 못한다.
type vanishing struct {
	*history.MemStore
	vanish int
	reads  int
}

func (v *vanishing) SourceResult(rule, hash string) (*history.SourceResult, error) {
	v.reads++
	if v.vanish != 0 {
		v.vanish--
		return nil, nil
	}
	return v.MemStore.SourceResult(rule, hash)
}

// IC-MG44 — **대상을 고르는 동안 원천 결과가 사라져도 노드를 조용히 빼지 않는다.** `node:ab12`의 유일한 이름 근거(봉투의
// 호스트명)를 한 번 읽지 못하면 처음부터 다시 읽어 대상에 넣는다. 계속 읽지 못하면 대상 없이 넘어가지 않고
// merge.ErrHistoryChanged로 끝난다. BuildMerged는 기록이 이어 둔 노드만으로 보고서를 만들고, 미반영 확인을 그 까닭으로
// 「확인하지 못함」으로 둔다(이슈 #9). 이력이 대상을 다 덮었는지 모르므로 미반영이 없다고 하지 않는다.
func TestTargetsDoNotDropNodesWhenResultsVanish(t *testing.T) {
	d := webDecl("libcrypto")
	led, err := history.NewMemStoreIn(d.OrgOrDefault())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{
		mOpenssl("node:ab12", &commonv1.MachineIdentity{Fqdn: "web-01.corp.example"}, 1700000100, "libcrypto")},
		ingest.IngestOptions{SnapshotPrefix: "v", RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	empty := &merge.Rows{}
	once := &vanishing{MemStore: led, vanish: 1}
	got, err := report.Targets(empty, once, d.Nodes)
	if err != nil || !reflect.DeepEqual(got, []string{"db-01", "node:ab12", "web-01"}) || once.reads != 2 {
		t.Fatalf("read again after the result vanished once: %v %v (reads %d)", got, err, once.reads)
	}
	always := &vanishing{MemStore: led, vanish: -1}
	if got, err := report.Targets(empty, always, d.Nodes); !errors.Is(err, merge.ErrHistoryChanged) || got != nil ||
		always.reads != merge.ReadAttempts {
		t.Fatalf("a result that keeps vanishing should end in ErrHistoryChanged: %v %v (reads %d)", got, err, always.reads)
	}
	s, err := merge.NewMemStore(org.ID(d.OrgOrDefault()))
	if err != nil {
		t.Fatal(err)
	}
	// 대상을 이력으로 넓히지 못하면 기록이 이어 둔 노드만으로 만들고, 미반영 확인은 「확인하지 못함」이다(이슈 #9).
	r, err := report.BuildMerged(context.Background(), s, &vanishing{MemStore: led, vanish: -1}, d, nil)
	if err != nil || r.UpstreamCheck().Checked || !errors.Is(r.UpstreamCheck().Err, merge.ErrHistoryChanged) || slices.Contains(r.Merge.Nodes, "node:ab12") {
		t.Fatalf("the report should be built from the records alone, unchecked: %v", err)
	}
}

// IC-MG47 — **머지 보고서는 자산에 걸린 유효한 제거 순번을 싣는다(설계안 5.11 셋째 단계).** 근거 계산식 merge-v1의 입력이다.
// 미선언 libfoo를 제거하면 대조에서 빠지고, 선언 자산 libssl의 제거는 그 자산의 Removals에 오른다. 취소된 제거는 싣지 않는다.
func TestMergedReportCarriesRemovals(t *testing.T) {
	var seqs []int64
	remove := func(comp string) func(context.Context, *merge.MemStore, *merge.Rows) {
		return func(ctx context.Context, s *merge.MemStore, rows *merge.Rows) {
			m := merge.Compute(rows, merge.SingleKey(normalize.ProcessingKey(normalize.RulesetVersion, "", nil)))
			for _, it := range m.Items {
				if it.Kind == merge.ItemAsset && strings.Contains(it.ItemKey, comp) {
					r, err := s.AppendRemoval(ctx, merge.RemovalFor(it, "op", "test"))
					if err != nil {
						t.Fatal(err)
					}
					seqs = append(seqs, r.Seq)
					return
				}
			}
			t.Fatalf("no item %s", comp)
		}
	}
	r := mergedThen(t, webDecl("libssl"), merge.Policy{}, remove("libssl"), mOpenssl("web-01", nil, 1700000100, "libssl"))
	if a := assetOf(t, r, "web-01", "libssl"); len(a.Removals) != 1 || a.Removals[0] != seqs[0] {
		t.Fatalf("제거 순번이 실리지 않았다: %+v (기대 %v)", a, seqs)
	}

	seqs = nil
	cancelled := func(ctx context.Context, s *merge.MemStore, rows *merge.Rows) {
		remove("libssl")(ctx, s, rows)
		if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: seqs[0], Operator: "op", Reason: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	r = mergedThen(t, webDecl("libssl"), merge.Policy{}, cancelled, mOpenssl("web-01", nil, 1700000100, "libssl"))
	if a := assetOf(t, r, "web-01", "libssl"); len(a.Removals) != 0 || a.State != reconcile.Confirmed {
		t.Fatalf("취소된 제거가 남았다: %+v", a)
	}
}

// IC-MG67
func TestMergedEdgeSidesAreKeptApart(t *testing.T) {
	d := webDecl()
	d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}, {Src: "web-01", Dst: "db-01", Port: 5432, Proto: "TLS"}}
	r := mergedFrom(t, d,
		mNet("web-01", 1700000100, "10.0.0.2:443", "10.0.0.2:5432"),
		mNet("web-01", 1700000900, "10.0.0.2:443"))
	want := map[uint32]report.EdgeSideStates{
		443:  {Client: report.SideDetected, Server: report.SideNoResult},
		5432: {Client: report.SideNotInLatest, Server: report.SideNoResult},
	}
	for port, w := range want {
		if got := r.EdgeSides[edgeOf(t, r, "db-01", port).Key]; got != w {
			t.Fatalf("port %d sides %+v, want %+v", port, got, w)
		}
	}
}

// IC-MG86 — **제외한 관측은 대조 · 통신의 쪽별 상태 · 확정 검사에 같은 값으로 나타난다(이슈 #7).** 대신할 결과가 없는 단위의 선언 자산은
// UNOBSERVED이고 이유가 newer-result-excluded다. 미선언 자산은 지난 목록으로 간다. 그 노드의 network 결과를 대신할 것이 없으면
// 통신의 그쪽 상태도 같은 이유다. 다른 단위가 검출한 항목은 검출로 남되 그 단위의 근거는 섞이지 않는다. 미반영 수에는 들지 않고, 제외 목록으로 따로 나온다.
func TestMergedReportShowsExclusions(t *testing.T) {
	ctx := context.Background()
	led, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	s, err := merge.NewMemStore("local")
	if err != nil {
		t.Fatal(err)
	}
	put := func(prefix, ruleset string, rs ...*discoveryv1.CollectionResult) int64 {
		t.Helper()
		if _, err := ingest.IngestWith(rs, ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: ruleset, Store: led}); err != nil {
			t.Fatal(err)
		}
		obs, err := led.Observations("web-01")
		if err != nil || len(obs) == 0 {
			t.Fatal(err)
		}
		return obs[len(obs)-1].Seq
	}
	if _, err := (&merge.Absorber{Store: s, Ledger: led}).Absorb(ctx, put("a", normalize.RulesetVersion,
		mOpenssl("web-01", nil, 1700000100, "libcrypto", "libfoo", "libz"), mNet("web-01", 1700000100, "10.0.0.2:443"))); err != nil {
		t.Fatal(err)
	}
	// 다른 기준 단위도 libz를 본다. 제외한 뒤에도 이 단위 덕분에 검출로 남지만, 대신할 결과가 없는 단위의 근거는 섞이지 않아야 한다.
	second := mOpenssl("web-01", nil, 1700000200, "libz")
	second.Envelope.CollectorId = "openssl-collector-b"
	if _, err := (&merge.Absorber{Store: s, Ledger: led}).Absorb(ctx, put("b", normalize.RulesetVersion, second)); err != nil {
		t.Fatal(err)
	}
	seq := put("x", "pqcota-enrich/v3", mOpenssl("web-01", nil, 1700000900, "libcrypto"), mNet("web-01", 1700000900, "10.0.0.2:443"))
	d := webDecl("libcrypto")
	d.Edges = []decl.Edge{{Src: "web-01", Dst: "db-01", Port: 443, Proto: "TLS"}}
	r, err := report.BuildMerged(ctx, s, led, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(assetOf(t, r, "web-01", "libz").Sources); n != 2 {
		t.Fatalf("libz before the exclusion: %d sources", n)
	}
	if r.UnabsorbedCount() != 1 || len(r.AbsorbExclusions()) != 0 || assetOf(t, r, "web-01", "libcrypto").State != reconcile.Confirmed {
		t.Fatalf("before: %d unabsorbed", r.UnabsorbedCount())
	}

	e := &merge.Excluder{Store: s, Ledger: led}
	x, err := e.Preview(ctx, seq)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Exclude(ctx, seq, x.Fingerprint, "보안팀", "정책 파일이 없다"); err != nil {
		t.Fatal(err)
	}
	if r, err = report.BuildMerged(ctx, s, led, d, nil); err != nil {
		t.Fatal(err)
	}
	ex := r.AbsorbExclusions()
	if r.UnabsorbedCount() != 0 || len(ex) != 1 || ex[0].NodeID != "web-01" || len(ex[0].InHistory) != 1 || len(ex[0].Pruned) != 0 {
		t.Fatalf("unabsorbed %d, exclusions %+v", r.UnabsorbedCount(), ex)
	}
	if a := assetOf(t, r, "web-01", "libcrypto"); a.State != reconcile.Unobserved || !reflect.DeepEqual(a.Unconfirmed, []string{merge.WhyNewerExcluded}) {
		t.Fatalf("libcrypto %+v", a)
	}
	if a := assetOf(t, r, "web-01", "libz"); a.State != reconcile.Undeclared || len(a.Sources) != 1 {
		t.Fatalf("libz %+v", a)
	}
	if len(r.Past) != 1 || r.Past[0].Asset.Component != "libfoo" {
		t.Fatalf("past %+v", r.Past)
	}
	ed := edgeOf(t, r, "db-01", 443)
	if ed.State != reconcile.Unobserved || r.EdgeSides[ed.Key].Client != report.SideNewerExcluded || r.EdgeSides[ed.Key].Server != report.SideNoResult {
		t.Fatalf("443 %+v, sides %+v", ed, r.EdgeSides[ed.Key])
	}
}

// IC-MG158 — **관리 여부를 모르는 자산은 결론은 낼 수 있어도 계획에는 넣지 못한다(이슈 #15 결정 4).** 머지에서 UNKNOWN으로 읽힌 자산은
// 대조에서 관측된 상태로 남고, 세션에서 필수 판정이다. 계획에 넣은 확정은 management-unknown으로 막히고 남은 일에도 같은 사유로
// 나온다. 계획에서 빼면 확정한다.
func TestUnknownManagementCannotBePlanned(t *testing.T) {
	d := webDecl("libssl")
	r := mergedFrom(t, d, mOpenssl("web-01", nil, 1700000100, "libssl"))
	for i := range r.Merge.Merged.Items {
		it := &r.Merge.Merged.Items[i]
		it.Managed, it.Management = false, merge.ManagementUnknown
		for j := range it.Evidence {
			it.Evidence[j].Management, it.Evidence[j].Detection.Managed = merge.ManagementUnknown, false
		}
	}
	r, err := report.FromMerge(r.Merge, d)
	if err != nil {
		t.Fatal(err)
	}
	if a := assetOf(t, r, "web-01", "libssl"); a.State != reconcile.Confirmed || a.Managed != reconcile.ManagementUnknown {
		t.Fatalf("libssl %s %s", a.State, a.Managed)
	}
	b, err := review.FromMerged(r, d, "local", nil)
	if err != nil {
		t.Fatal(err)
	}
	sf := b.Session
	i := slices.IndexFunc(sf.Items, func(it review.Item) bool { return strings.HasSuffix(it.ID, "/libssl") })
	if i < 0 || !sf.Items[i].Mandatory {
		t.Fatalf("items %+v", sf.Items)
	}
	for pol := range sf.PolicyDecisions {
		sf.PolicyDecisions[pol] = "replace"
	}
	for j := range sf.Items {
		sf.Items[j].Conclusion = "kept"
	}
	sf.Reviewer, sf.Signature = "kim", "sig"
	if _, err := review.Finalize(sf); err != nil {
		t.Fatalf("a conclusion alone: %v", err)
	}
	it := &sf.Items[i]
	it.Plan, it.Level, it.Kind, it.TargetAlgorithm = true, "L2", "REMEDIATION_KIND_CONFIG_ONLY", "ML-KEM (FIPS 203)"
	if _, err := review.Finalize(sf); err == nil || !strings.Contains(err.Error(), "asset-scope policy manages it is unknown") {
		t.Fatalf("a plan with it: %v", err)
	}
	if p := review.Pending(sf); !slices.ContainsFunc(p, func(m decision.Missing) bool {
		return m.Reason == decision.PlanManagementUnknown && m.Subject == it.ID
	}) {
		t.Fatalf("pending %+v", p)
	}
}

// IC-MG189 — **머지 세션도 관측한 provider 목록을 든다(이슈 #19).** 기록 저장소의 검출 요약에는 목록이 없으므로 근거와 내용이 같은 보존
// 스냅샷에서 읽는다. 결과 폴더로 세운 세션과 같은 목록이고, 최근 결과의 것이다. 근거 해시에는 들지 않는다.
func TestMergedSessionCarriesTheProviderList(t *testing.T) {
	d := webDecl()
	d.Assets = append(d.Assets, decl.Asset{Node: "web-01", Runtime: "jca", Component: "jca-provider-chain"})
	was, now := mJvm("web-01", 1700000100, "jar"), mJvm("web-01", 1700000900, "jar")
	now.CbomCyclonedx = []byte(strings.Replace(string(now.CbomCyclonedx), `"value":"SUN"`, `"value":"SUN,Lab"`, 1))
	jvms := func(b *review.Built, err error) []review.EvidenceSource {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range review.All(b.Session) {
			if it.Runtime == "jca" {
				return it.Sources
			}
		}
		t.Fatal("no JCA item")
		return nil
	}
	names := func(ss []review.EvidenceSource) string {
		var out []string
		for _, s := range ss {
			for _, v := range s.JVMs {
				for _, p := range v.Providers {
					out = append(out, p.Name)
				}
			}
		}
		return strings.Join(out, " ")
	}
	r := mergedFrom(t, d, was, now)
	merged := jvms(review.FromMerged(r, d, "local", nil))
	if got := names(merged); got != "SUN Lab" {
		t.Fatalf("the merged session's list: %q", got)
	}
	dir := t.TempDir()
	writeResults(t, dir, now)
	if got := names(jvms(review.FromResults(dir, d, "local"))); got != "SUN Lab" {
		t.Errorf("the results folder session's list: %q", got)
	}
	// 위치를 찾지 못한 근거에는 목록이 없다. 짐작하지 않는다.
	clear(r.Merge.Locations)
	if r, err := report.FromMerge(r.Merge, d); err != nil || names(jvms(review.FromMerged(r, d, "local", nil))) != "" {
		t.Errorf("a list without its snapshot: %v", err)
	}
}
