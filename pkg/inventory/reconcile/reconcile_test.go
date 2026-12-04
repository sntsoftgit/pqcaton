// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package reconcile

import (
	"errors"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
)

// testOrg — 케이스가 쓰는 조직. 대조는 조직에 묶이므로 식별자에도 엔진에도 같은 값이 든다.
const testOrg = org.ID("acme")

func k(node, rt, comp string) AssetKey {
	return AssetKey{Org: testOrg, NodeID: node, Runtime: rt, Component: comp}
}

func eng(t *testing.T) *Engine {
	t.Helper()
	e, err := For(testOrg)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// rec — 대조 결과만 보는 케이스용. 조직이 어긋나는 쪽은 IC-O1~O5가 따로 본다.
func rec(t *testing.T, declared []AssetKey, observed []Observed, gaps NodeGaps) []Reconciled {
	t.Helper()
	out, err := eng(t).Reconcile(declared, observed, nil, gaps)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
func obs(node, rt, comp, ev string) Observed {
	return Observed{Key: k(node, rt, comp), Evidence: ev}
}

// IC-R1·R2·R3 — 3-상태 대조(§3.3): 선언∩관측=CONFIRMED, 관측only=UNDECLARED,
// 선언only=UNOBSERVED.
func TestReconcile(t *testing.T) {
	declared := []AssetKey{k("n1", "openssl", "libssl"), k("n1", "openssl", "libcrypto")}
	observed := []Observed{obs("n1", "openssl", "libssl", "confirmed"), obs("n1", "openssl", "libpq-undeclared", "confirmed")}

	got := map[AssetKey]State{}
	for _, r := range rec(t, declared, observed, nil) {
		got[r.Key] = r.State
	}
	cases := map[AssetKey]State{
		k("n1", "openssl", "libssl"):           Confirmed,  // 양쪽
		k("n1", "openssl", "libpq-undeclared"): Undeclared, // 관측 only = UNDECLARED
		k("n1", "openssl", "libcrypto"):        Unobserved, // 선언 only
	}
	if len(got) != len(cases) {
		t.Fatalf("결과 %d개, want %d: %+v", len(got), len(cases), got)
	}
	for key, want := range cases {
		if got[key] != want {
			t.Errorf("%v = %s, want %s", key, got[key], want)
		}
	}
}

// UNDECLARED·UNOBSERVED은 사람 판정 필수(§3.5 MANUAL).
func TestReconcile_needsReview(t *testing.T) {
	for _, r := range rec(t, []AssetKey{k("n", "jca", "only-decl")}, []Observed{obs("n", "jca", "only-obs", "confirmed")}, nil) {
		if !r.NeedsReview {
			t.Errorf("%s은 NeedsReview여야: %v", r.State, r.Key)
		}
	}
}

// IC-R4: UNOBSERVED + 같은 노드에서 그 자산을 관측할 계층의 갭 → "재수집 후보"(갭이면 미관측일 뿐).
// 갭 없으면 실존/stale 사람 판정.
func TestReconcile_unobservedGap(t *testing.T) {
	declared := []AssetKey{k("n", "openssl", "libgone")}

	withGap := rec(t, declared, nil, NodeGaps{"n": {"COLLECTION_LAYER_PROCESS"}})
	if len(withGap) != 1 || withGap[0].State != Unobserved {
		t.Fatalf("want 1 UNOBSERVED, got %+v", withGap)
	}
	if !withGap[0].RescanCandidate {
		t.Error("PROCESS가 빠진 노드의 UNOBSERVED openssl 자산은 재수집 후보여야")
	}

	noGap := rec(t, declared, nil, nil)
	if noGap[0].RescanCandidate {
		t.Error("갭 없으면 재수집 후보 아님(실존/stale 사람 판정)")
	}
}

// IC-R30: 무관한 계층만 빠졌다. 상류 v0.20.0 openssl 수집기는 ARTIFACT를 맡는다고 선언하지만 덮지
// 않으므로 PROCESS를 덮어도 ARTIFACT는 늘 빠진다. 그것만으로 후보가 되면 표시가 영영 남는다.
func TestReconcile_unrelatedGapNotRescan(t *testing.T) {
	got := rec(t, []AssetKey{k("web", "openssl", "libssl")}, nil,
		NodeGaps{"web": {"COLLECTION_LAYER_ARTIFACT"}})
	if len(got) != 1 || got[0].State != Unobserved {
		t.Fatalf("want 1 UNOBSERVED, got %+v", got)
	}
	if got[0].RescanCandidate {
		t.Error("ARTIFACT만 빠진 노드의 UNOBSERVED openssl 자산은 재수집 후보가 아니다")
	}
	// jca·cng도 자기 계층이 빠졌을 때만이다.
	for _, c := range []struct {
		rt, layer string
		want      bool
	}{
		{"jca", "COLLECTION_LAYER_JVM_INTROSPECTION", true},
		{"jca", "COLLECTION_LAYER_PROCESS", false},
		{"cng", "COLLECTION_LAYER_CNG_INTROSPECTION", true},
		{"cng", "COLLECTION_LAYER_ARTIFACT", false},
	} {
		got := rec(t, []AssetKey{k("web", c.rt, "x")}, nil, NodeGaps{"web": {c.layer}})
		if got[0].RescanCandidate != c.want {
			t.Errorf("%s + %s 갭: RescanCandidate = %v, want %v", c.rt, c.layer, got[0].RescanCandidate, c.want)
		}
	}
}

// IC-R31: 다른 노드에서만 빠졌다. db의 PROCESS 갭이 web의 자산을 후보로 만들지 않는다.
func TestReconcile_otherNodeGapNotRescan(t *testing.T) {
	got := rec(t, []AssetKey{k("web", "openssl", "libssl"), k("db", "openssl", "libssl")}, nil,
		NodeGaps{"db": {"COLLECTION_LAYER_PROCESS"}})
	want := map[string]bool{"web": false, "db": true}
	if len(got) != 2 {
		t.Fatalf("want 2, got %+v", got)
	}
	for _, r := range got {
		if r.RescanCandidate != want[r.Key.NodeID] {
			t.Errorf("%s: RescanCandidate = %v, want %v", r.Key.NodeID, r.RescanCandidate, want[r.Key.NodeID])
		}
	}
}

// IC-R32: 관측할 계층을 특정할 수 없는 런타임은 같은 노드에 갭이 있어도 후보로 두지 않는다. 사람이
// 판정한다(2026-12-04 결정).
func TestReconcile_unknownRuntimeNotRescan(t *testing.T) {
	got := rec(t, []AssetKey{k("web", "cbom", "x")}, nil,
		NodeGaps{"web": {"COLLECTION_LAYER_PROCESS", "COLLECTION_LAYER_ARTIFACT", "COLLECTION_LAYER_SOURCE"}})
	if got[0].RescanCandidate || !got[0].NeedsReview {
		t.Errorf("계층을 모르는 UNOBSERVED는 후보가 아니고 사람 판정이어야: %+v", got[0])
	}
}

// IC-C1 — **신뢰도는 상태를 따른다**(§3.5): CONFIRMED > UNDECLARED > UNOBSERVED.
//
// 이 순서가 리뷰 큐의 우선순위와 자동통과 후보 선별의 입력이다 — 뒤집히면 사람이 먼저
// 볼 것이 뒤로 밀린다.
func TestConfidenceFollowsState(t *testing.T) {
	c, u, n := ConfidenceFor(Confirmed), ConfidenceFor(Undeclared), ConfidenceFor(Unobserved)
	if !(c > u && u > n) {
		t.Errorf("신뢰도 순서가 다르다: CONFIRMED %.2f · UNDECLARED %.2f · UNOBSERVED %.2f", c, u, n)
	}
	if ConfidenceFor(State("모르는 상태")) != 0 {
		t.Error("모르는 상태에 신뢰도를 매겼다")
	}
}

// IC-C2: 관측 evidence_strength=inferred-low는 confidence 상한을 낮춘다(불확실 관측은 신뢰 낮춤).
func TestReconcile_evidenceConfidence(t *testing.T) {
	decl := []AssetKey{k("n", "openssl", "lib")}
	hi := rec(t, decl, []Observed{obs("n", "openssl", "lib", "confirmed")}, nil)[0].Confidence
	lo := rec(t, decl, []Observed{obs("n", "openssl", "lib", "inferred-low")}, nil)[0].Confidence
	if !(lo < hi) {
		t.Errorf("inferred-low confidence(%.2f)가 confirmed(%.2f)보다 낮아야", lo, hi)
	}
}

// IC-Q1·Q2·Q3 — 리뷰 큐(§3.3②): CONFIRMED 고신뢰=자동통과, UNDECLARED=최우선 필수리뷰,
// 신뢰도 낮은 CONFIRMED=필수 개별 리뷰.
func TestBuildReviewQueue(t *testing.T) {
	recs := []Reconciled{
		{Key: k("n", "openssl", "sys"), State: Confirmed, Confidence: 0.9},
		{Key: k("n", "openssl", "undeclared"), State: Undeclared, Confidence: 0.6, NeedsReview: true},
		{Key: k("n", "openssl", "gone"), State: Unobserved, Confidence: 0.3, NeedsReview: true},
	}
	autopass, review := BuildReviewQueue(recs)

	if len(autopass) != 1 || autopass[0].State != Confirmed {
		t.Errorf("autopass = %+v, want 1 CONFIRMED", autopass)
	}
	if len(review) != 2 {
		t.Fatalf("review 큐 = %d, want 2", len(review))
	}
	// UNDECLARED가 우선순위 최상단.
	if review[0].Rec.State != Undeclared {
		t.Errorf("리뷰 큐 최상단 = %s, want UNDECLARED(최우선)", review[0].Rec.State)
	}
	if !review[0].Mandatory {
		t.Error("UNDECLARED 는 필수 리뷰여야")
	}
}

// IC-O1 — **다른 조직의 자산이 섞이면 대조하지 않는다.**
//
// 그냥 두면 오류가 아니라 그럴듯한 결과가 나온다 — 식별자가 안 맞아 같은 자산이 UNDECLARED와
// UNOBSERVED 한 쌍으로 갈리고, 리뷰 큐에는 UNDECLARED 발견으로 오른다.
func TestReconcileRefusesAnotherOrg(t *testing.T) {
	남 := AssetKey{Org: org.ID("beta"), NodeID: "n", Runtime: "openssl", Component: "libssl"}

	if _, err := eng(t).Reconcile([]AssetKey{남}, nil, nil, nil); !errors.Is(err, ErrOrgMismatch) {
		t.Fatalf("선언 레인: 남의 조직을 그대로 대조했다: %v", err)
	}
	obs := []Observed{{Key: 남, Evidence: "confirmed"}}
	if _, err := eng(t).Reconcile(nil, obs, nil, nil); !errors.Is(err, ErrOrgMismatch) {
		t.Fatalf("관측 레인: 남의 조직을 그대로 대조했다: %v", err)
	}
}

// IC-O2 — **조직 없는 식별자도 거부한다.** 비면 「아무 조직」이 아니라 「모른다」이고, 모르는
// 것을 이 엔진의 조직으로 지어내면 검사가 있으나 마나다.
func TestReconcileRefusesEmptyOrg(t *testing.T) {
	빈 := AssetKey{NodeID: "n", Runtime: "openssl", Component: "libssl"}
	if _, err := eng(t).Reconcile([]AssetKey{빈}, nil, nil, nil); !errors.Is(err, ErrOrgMismatch) {
		t.Fatalf("조직 없는 열쇠를 그대로 대조했다: %v", err)
	}
	if _, err := For(""); err == nil {
		t.Fatal("빈 조직으로 엔진이 열렸다")
	}
}

// IC-O3 — **엔진이 조직을 찍는다.** 스냅샷에도 계약에도 조직이 없으니, 찍는 자리가 하나가
// 아니면 조직 없는 식별자가 어딘가에서 만들어진다.
func TestEngineStampsOrg(t *testing.T) {
	in := []Observed{{Key: AssetKey{NodeID: "n", Runtime: "openssl", Component: "libssl"}}}
	for _, o := range stampObserved(testOrg, in) {
		if o.Key.Org != testOrg {
			t.Errorf("조직이 %q다, want %q", o.Key.Org, testOrg)
		}
	}
}

// IC-R16 — **CNG 관측도 자산이 된다**(상류 v0.6.0).
//
// 런타임 갈래를 안 더하면 그 관측은 표시 없이 버려집니다. Windows 노드의 암호 자산이
// 인벤토리에서 통째로 사라지고, 화면은 「없다」와 같은 얼굴로 그것을 보여 줍니다 —
// 이 도구가 막으려는 바로 그 자리입니다(§2.6).
//
// **모르는 런타임은 그대로 버립니다.** 이름을 지어내면 선언과 영영 맞지 않는 자산이
// 인벤토리에 생깁니다 — 상류가 새 런타임을 내면 여기에 갈래를 더하는 것이 그 답입니다.
func TestObservedFromTakesCNG(t *testing.T) {
	findings := []*discoveryv1.Finding{
		{CryptoRuntime: commonv1.CryptoRuntime_CRYPTO_RUNTIME_WIN_CNG,
			EvidenceStrength: commonv1.EvidenceStrength_EVIDENCE_STRENGTH_CONFIRMED,
			RuntimeAxes: &discoveryv1.Finding_Cng{Cng: &discoveryv1.CngAxes{
				ProviderSet: []string{"Microsoft Primitive Provider"}}}},
		{CryptoRuntime: commonv1.CryptoRuntime_CRYPTO_RUNTIME_UNSPECIFIED},
	}
	got := observedFrom("win-01", findings)
	if len(got) != 1 {
		t.Fatalf("관측 %d개 — CNG 를 버렸거나 모르는 런타임을 주웠다: %+v", len(got), got)
	}
	if got[0].Key.Runtime != RuntimeCNG || got[0].Key.Component != ComponentCNG {
		t.Errorf("CNG 자산의 이름이 다르다: %+v", got[0].Key)
	}
	if got[0].Evidence != "confirmed" {
		t.Errorf("증거 강도가 안 붙었다: %q", got[0].Evidence)
	}
	// 화면이 고르게 하는 이름과 관측 결과에 나오는 이름은 한 목록이어야 한다.
	var hasCNG bool
	for _, rt := range Runtimes() {
		if rt == RuntimeCNG {
			hasCNG = true
		}
	}
	if !hasCNG {
		t.Errorf("관측은 %q 를 내는데 고를 수 있는 이름에 없다: %v", RuntimeCNG, Runtimes())
	}
}
