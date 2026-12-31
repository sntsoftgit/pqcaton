// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

const (
	bcClass = "org.bouncycastle.jce.provider.BouncyCastleProvider"
	bcLine  = "security.provider.13=" + bcClass + "\n"
	l2      = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L2_STAGE_INSTALL
	l3      = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L3_FULL_AUTO
	unset   = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_UNSPECIFIED
)

func running(names ...string) []jcareg.JVM {
	v := jcareg.JVM{JavaHome: "/jdk", Count: 1, Live: 1, Seen: true}
	for _, n := range names {
		v.Providers = append(v.Providers, jcareg.Provider{Name: n, Class: "c." + n})
	}
	return []jcareg.JVM{v}
}

// jcaSession — L3의 JCA provider 주입 하나를 든, 판정과 서명을 마친 세션. 자리는 확인하지 않았다.
func jcaSession(fragment string) review.Session {
	sf := judgedSession()
	it := &sf.Items[0]
	it.ID, it.Runtime, it.Policy = "n1/jca/jca-provider-chain", "jca", "jca/jca-provider-chain"
	it.Level, it.Kind, it.Config = "L3", "REMEDIATION_KIND_PROVIDER_INJECT", fragment
	it.Activate, it.Restart, it.Deactivate = "a", "r", "d"
	it.FindingID, it.Fingerprint = "f", "fp"
	it.Sources = []review.EvidenceSource{{FindingID: "f", Fingerprint: "fp", SourceNodeID: "n1", SnapshotDigest: strings.Repeat("a", 64),
		SnapshotRuleset: "r", JVMs: running("SUN", "RSA")}}
	sf.PolicyDecisions = map[string]string{it.Policy: "주입"}
	return sf
}

func confirmPlace(t *testing.T, sf *review.Session) review.JCAPlacement {
	t.Helper()
	p, ok := review.JCAPlacementOf(sf.Items[0])
	if !ok {
		t.Fatal("not a JCA provider injection")
	}
	sf.Items[0].JCAPlaceConfirmed = p.Key
	return p
}

func pendingReason(sf review.Session) string {
	for _, m := range review.Pending(sf) {
		if m.Code == decision.MissingPlanField {
			return m.Reason
		}
	}
	return ""
}

func injection(level provisioningv1.DeployAutomationLevel, fragment string) *provisioningv1.RemediationAction {
	return &provisioningv1.RemediationAction{Id: "a1", TargetNodeId: "n1", CryptoRuntime: commonv1.CryptoRuntime_CRYPTO_RUNTIME_JCA,
		Kind: provisioningv1.RemediationKind_REMEDIATION_KIND_PROVIDER_INJECT, AutomationLevel: level, ProviderChoice: "BouncyCastle", ConfigArtifact: fragment}
}

func planOf(as ...*provisioningv1.RemediationAction) *provisioningv1.FinalizedPlan {
	return &provisioningv1.FinalizedPlan{Id: "p", Actions: as}
}

// IC-P55 — **L3의 JCA provider 주입은 조각이 provider를 등록해야 확정되고, 서명과 생성에서도 같은 까닭으로 막힌다.** 자리를 확인했어도
// 조각의 문제는 넘어가지 않는다. L2에서는 막지 않는다.
func TestL3InjectionNeedsAWorkingFragment(t *testing.T) {
	for fragment, want := range map[string]string{
		"":                                jcareg.ProblemEmpty,
		"# " + bcLine:                     jcareg.ProblemNoRegistration,
		"security.provider.13=":           jcareg.ProblemNoClass,
		"security.provider.13=<x>":        jcareg.ProblemPlaceholder,
		bcLine + bcLine:                   jcareg.ProblemDuplicate,
		"security.provider.13=a.B":        jcareg.ProblemClassMissing,
		bcLine + "# {{ x }}":              jcareg.ProblemUnreadable,
		"security.provider.13=\\\n" + "x": jcareg.ProblemUnreadable,
	} {
		sf := jcaSession(fragment)
		confirmPlace(t, &sf)
		_, err := review.Finalize(sf)
		if err == nil || pendingReason(sf) != decision.PlanJCA+want {
			t.Errorf("%q: finalize %v, pending %q, want %q", fragment, err, pendingReason(sf), want)
		}
		sf.Items[0].Level = "L2"
		if _, err := review.Finalize(sf); err != nil {
			t.Errorf("%q at L2: %v", fragment, err)
		}
		var pe *review.PlanProviderError
		if err := review.CheckPlanProviders(planOf(injection(l3, fragment)), l2); !errors.As(err, &pe) || !errors.Is(err, review.ErrPlanProvider) ||
			pe.Reason != want || pe.Action != "a1" || pe.Node != "n1" {
			t.Errorf("%q: signing %v, want %q", fragment, err, want)
		}
		if err := review.CheckPlanProviders(planOf(injection(l2, fragment)), l3); err != nil {
			t.Errorf("%q at L2: signing %v", fragment, err)
		}
	}
}

// IC-P56 — **조각이 맞아도 그 번호를 노드의 java.security와 견주었다는 확인이 있어야 확정된다.** 확인은 조각과 관측한 목록에 묶인다: 어느 쪽이
// 바뀌면 무효다. 끝 줄바꿈과 JVM 수만 달라진 것은 그대로다. 관측한 목록이 없어도 확인을 요구한다.
func TestThePlaceMustBeConfirmed(t *testing.T) {
	sf := jcaSession("security.provider.2=" + bcClass)
	if _, err := review.Finalize(sf); err == nil || pendingReason(sf) != decision.PlanJCAPlaceUnconfirmed || !strings.Contains(err.Error(), "RSA (from a running JVM") {
		t.Fatalf("unconfirmed: %v (%s)", err, pendingReason(sf))
	}
	p := confirmPlace(t, &sf)
	if len(p.Slots) != 1 || len(p.Slots[0].Occupants) != 1 || p.Slots[0].Occupants[0].Provider.Name != "RSA" || !p.ListSeen || p.Problem != nil {
		t.Errorf("placement: %+v", p)
	}
	if _, err := review.Finalize(sf); err != nil {
		t.Fatalf("confirmed: %v", err)
	}
	for name, c := range map[string]struct {
		edit func(*review.Item)
		ok   bool
	}{
		"another number":          {func(it *review.Item) { it.Config = bcLine }, false},
		"a space at the end":      {func(it *review.Item) { it.Config += " " }, false},
		"a line break at the end": {func(it *review.Item) { it.Config += "\n\n" }, true},
		"another provider list":   {func(it *review.Item) { it.Sources[0].JVMs = running("SUN", "EC", "RSA") }, false},
		"no provider list":        {func(it *review.Item) { it.Sources[0].JVMs = nil }, false},
		"more JVMs":               {func(it *review.Item) { it.Sources[0].JVMs[0].Count, it.Sources[0].JVMs[0].Live = 3, 3 }, true},
		"another activation":      {func(it *review.Item) { it.Activate = "b" }, true},
	} {
		e := jcaSession("security.provider.2=" + bcClass)
		confirmPlace(t, &e)
		c.edit(&e.Items[0])
		if _, err := review.Finalize(e); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	none := jcaSession(bcLine)
	none.Items[0].Sources[0].JVMs = nil
	if _, err := review.Finalize(none); err == nil || !strings.Contains(err.Error(), "no provider list was observed") {
		t.Errorf("without a provider list: %v", err)
	}
	// 새 회차에서는 클래스만 옮긴다. 확인은 다시 받는다.
	old := jcaSession(bcLine)
	old.Items[0].ProviderClass = bcClass
	confirmPlace(t, &old)
	fresh := jcaSession("")
	fresh.Items[0].Previous = &review.Previous{ProviderClass: bcClass, Config: bcLine, Plan: true}
	if !review.Adopt(&fresh, fresh.Items[0].ID) || fresh.Items[0].ProviderClass != bcClass || fresh.Items[0].JCAPlaceConfirmed != "" {
		t.Errorf("adopted: %+v", fresh.Items[0])
	}
	if got := review.Carry(old, jcaSession("")).Items[0]; got.ProviderClass != bcClass || got.JCAPlaceConfirmed != old.Items[0].JCAPlaceConfirmed {
		t.Errorf("carried: %+v", got)
	}
}

// IC-P57 — **계획에 등록 클래스를 적는다. 앞 판의 세션이 내는 계획은 바꾸지 않는다.** v3 세션에는 채우지 않아 지문이 그대로다. 사람이 적은
// 값은 언제나 싣는다. 지문을 만드는 길은 새 검사를 하지 않는다.
func TestProviderClassGoesToThePlan(t *testing.T) {
	class := func(sf review.Session) string {
		t.Helper()
		confirmPlace(t, &sf)
		res, err := review.Finalize(sf)
		if err != nil {
			t.Fatal(err)
		}
		return res.Plan.GetActions()[0].GetProviderClass()
	}
	sf := jcaSession(bcLine)
	if got := class(sf); got != bcClass {
		t.Errorf("filled: %q", got)
	}
	if p, _ := review.JCAPlacementOf(sf.Items[0]); !p.ClassFilled || !p.AssumesBC180 {
		t.Errorf("a filled class must say what it assumes: %+v", p)
	}
	own := jcaSession("security.provider.13=a.B")
	own.Items[0].ProviderClass = " a.B "
	if got := class(own); got != "a.B" {
		t.Errorf("written by a person: %q", got)
	}
	if p, _ := review.JCAPlacementOf(own.Items[0]); p.ClassFilled || p.AssumesBC180 {
		t.Errorf("a class written by a person: %+v", p)
	}
	other := judgedSession()
	other.Items[0].ProviderClass = "a.B"
	if res, err := review.Finalize(other); err != nil || res.Plan.GetActions()[0].GetProviderClass() != "" {
		t.Errorf("an OpenSSL action carries a provider class: %v", err)
	}

	// v0.44.2의 코드로 낸 지문이다. 이미 확정한 세션의 영수증과 견줄 수 있어야 한다.
	was := finalizedByV0442(t)
	if d, err := review.PayloadSHA256(was, "acme", true); err != nil || d != "953bd5347f3fa386fe29c82a1fc3f9763e2326951669ed90540546826594dcb0" {
		t.Errorf("the digest of a session finalized by v0.44.2: %q %v", d, err)
	}
	seen := was
	seen.Items = []review.Item{was.Items[0]}
	seen.Items[0].Sources = []review.EvidenceSource{was.Items[0].Sources[0]}
	seen.Items[0].Sources[0].JVMs = running("SUN")
	if was.Basis(was.Items[0]) != seen.Basis(seen.Items[0]) {
		t.Error("the observed list changes the basis")
	}
	p, err := review.ToContract(&decision.JudgedPlan{Items: []decision.PlanItem{{NodeID: "n1", ProviderChoice: "BouncyCastle", DeployAutomationLevel: "L3"}}},
		was.Items, was.RulesetVersion, was.SessionID)
	if err != nil || p.GetActions()[0].GetProviderClass() != "" {
		t.Errorf("a v3 session's plan: %v %v", p, err)
	}
	if _, err := review.Finalize(was); err == nil {
		t.Error("a v3 session is finalized without the new checks")
	}
}

// IC-P60 — **서명과 생성의 검사는 계획을 실제로 생성할 수준으로 본다.** 수준이 없는 조치는 부르는 쪽의 기본 수준을 따른다. 같은 노드의 다른
// JCA 조치가 기본 조각을 쓰거나 조치 id가 겹쳐도 막는다.
func TestPlanCheckUsesTheLevelItWillBeGeneratedAt(t *testing.T) {
	reason := func(p *provisioningv1.FinalizedPlan, fallback provisioningv1.DeployAutomationLevel) string {
		var pe *review.PlanProviderError
		if err := review.CheckPlanProviders(p, fallback); errors.As(err, &pe) {
			return pe.Reason
		}
		return ""
	}
	second := func(fragment, id, node string) *provisioningv1.RemediationAction {
		a := injection(l2, fragment)
		a.Id, a.TargetNodeId, a.Kind = id, node, provisioningv1.RemediationKind_REMEDIATION_KIND_CONFIG_ONLY
		return a
	}
	unknown := injection(l3, bcLine)
	unknown.ProviderChoice = "other"
	named := injection(l3, "security.provider.13=a.B")
	named.ProviderClass = "a.B"
	openssl := injection(l3, "")
	openssl.CryptoRuntime = commonv1.CryptoRuntime_CRYPTO_RUNTIME_OPENSSL
	for name, c := range map[string]struct {
		p        *provisioningv1.FinalizedPlan
		fallback provisioningv1.DeployAutomationLevel
		want     string
	}{
		"no level, generated at L2":     {planOf(injection(unset, "")), l2, ""},
		"no level, generated at L3":     {planOf(injection(unset, "")), l3, jcareg.ProblemEmpty},
		"no level, L3, a good fragment": {planOf(injection(unset, bcLine)), l3, ""},
		"an unknown provider":           {planOf(unknown), l2, jcareg.ProblemClassUnknown},
		"the class of the plan":         {planOf(named), l2, ""},
		"OpenSSL":                       {planOf(openssl), l2, ""},
		"a default fragment beside it":  {planOf(injection(l3, bcLine), second("", "a2", "n1")), l2, jcareg.ProblemMixedDefault},
		"a default fragment elsewhere":  {planOf(injection(l3, bcLine), second("", "a2", "n2")), l2, ""},
		"another fragment beside it":    {planOf(injection(l3, bcLine), second("x=y", "a2", "n1")), l2, ""},
		"the same id twice on the node": {planOf(injection(l3, bcLine), second("x=y", "a1", "n1")), l2, jcareg.ProblemDuplicateID},
	} {
		if got := reason(c.p, c.fallback); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if reason(nil, l3) != "" {
		t.Error("an empty plan is refused")
	}
}

// IC-P61 — **JCA의 설정 변경은 하이브리드 그룹을 켜지 못한다고 알리고 확정은 막지 않는다.** L3에는 활성화 · 재시작 명령이 실행된다는 말을
// 더한다. 조각을 놓지 않는 L1, OpenSSL, 계획에 넣지 않은 항목에는 알리지 않는다. 지문을 구할 때는 알리지 않고, 지문은 v0.45.0이 구한 값
// 그대로다.
func TestJCAConfigOnlyIsNoted(t *testing.T) {
	config := func(level string, edit func(*review.Item)) review.Session {
		sf := jcaSession("")
		it := &sf.Items[0]
		it.Kind, it.Level, it.TargetAlgorithm = "REMEDIATION_KIND_CONFIG_ONLY", level, "ML-KEM (FIPS 203)"
		if edit != nil {
			edit(it)
		}
		return sf
	}
	const note, commands = "a JCA config-only action does not turn on a hybrid group", "At L3 the activation and restart commands"
	for name, c := range map[string]struct {
		sf             review.Session
		note, commands bool
	}{
		"L1":              {config("L1", nil), false, false},
		"L2":              {config("L2", nil), true, false},
		"l2, lower case":  {config("l2", nil), true, false},
		"L3":              {config("L3", nil), true, true},
		"its own groups":  {config("L2", func(it *review.Item) { it.Config = "jdk.tls.namedGroups=X25519MLKEM768" }), true, false},
		"OpenSSL":         {config("L2", func(it *review.Item) { it.Runtime = "openssl" }), false, false},
		"not in the plan": {config("L2", func(it *review.Item) { it.Plan = false }), false, false},
	} {
		out, err := stderrOf(t, func() error { _, err := review.Finalize(c.sf); return err })
		if err != nil {
			t.Errorf("%s: refused: %v", name, err)
		}
		if strings.Contains(out, note) != c.note || strings.Contains(out, commands) != c.commands {
			t.Errorf("%s: said %q", name, out)
		}
	}
	was := config("L2", nil)
	was.SessionID, was.RulesetVersion = "00000000-0000-4000-8000-000000000001", "pqcota-enrich/v5+pqcaton-plan/v4"
	var digest string
	out, err := stderrOf(t, func() (err error) { digest, err = review.PayloadSHA256(was, "acme", true); return err })
	if err != nil || out != "" || digest != "13f956b0a28a569641c2637a23eb48d3dba7e7fa47de5254150ba727a7200200" {
		t.Errorf("payload %q %v, said %q", digest, err, out)
	}
}

// stderrOf — f가 표준오류에 적은 것.
func stderrOf(t *testing.T, f func() error) (string, error) {
	t.Helper()
	tmp, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Close()
	saved := os.Stderr
	os.Stderr = tmp
	defer func() { os.Stderr = saved }()
	ferr := f()
	raw, err := os.ReadFile(tmp.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(raw), ferr
}

// finalizedByV0442 — v0.44.2가 확정하던 세션: L3 JCA provider 주입에 조각도, 클래스도, 자리의 확인도 없다.
func finalizedByV0442(t *testing.T) review.Session {
	t.Helper()
	sf, err := review.Decode([]byte(`{"scope":"org://acme","reviewer":"kim","signature":"sig","ruleset_version":"pqcota-enrich/v5+pqcaton-plan/v3",
"session_id":"00000000-0000-4000-8000-000000000001","policy_decisions":{"jca/jca-provider-chain":"inject"},"items":[{
"id":"n1/jca/jca-provider-chain","node":"n1","runtime":"jca","policy":"jca/jca-provider-chain","state":"UNDECLARED","confidence":0.6,"mandatory":true,
"include_in_plan":true,"deploy_level":"L3","remediation_kind":"REMEDIATION_KIND_PROVIDER_INJECT","target_algorithm":"ML-KEM (FIPS 203)",
"activation_activate":"a","activation_restart":"r","activation_deactivate":"d","conclusion":"","finding_id":"f","evidence_fingerprint":"fp",
"evidence_sources":[{"finding_id":"f","fingerprint":"fp","source_node_id":"n1","snapshot_digest":"` + strings.Repeat("a", 64) + `","snapshot_ruleset":"r"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return sf
}
