// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package jcareg_test

import (
	"slices"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
)

const bc = "org.bouncycastle.jce.provider.BouncyCastleProvider"

func code(p *jcareg.Problem) string {
	if p == nil {
		return ""
	}
	return p.Code
}

// IC-P54 — **조각은 java.security가 읽는 규칙으로 읽고, 그대로 읽히지 않는 것은 풀이하지 않는다.** 주석 · 빈 줄 · 다른 속성은 등록 줄이
// 아니고, 구분자는 `=` · `:` · 공백이며, 번호는 앞에 0이 붙지 않은 양수다.
func TestFragmentIsReadLikeTheJDKReadsIt(t *testing.T) {
	line := "security.provider.13=" + bc
	for name, c := range map[string]struct{ fragment, want string }{
		"plain":                 {line, ""},
		"with comments":         {"# a\n! b\n\n  " + line + "\nkeystore.type=pkcs12\n", ""},
		"colon":                 {"security.provider.13 : " + bc, ""},
		"space":                 {"security.provider.13 " + bc, ""},
		"with an argument":      {line + " arg", ""},
		"CRLF":                  {"# a\r\n" + line + "\r\n", ""},
		"empty":                 {"", jcareg.ProblemEmpty},
		"blank":                 {" \n\t\n", jcareg.ProblemEmpty},
		"comments only":         {"# " + line, jcareg.ProblemNoRegistration},
		"other keys only":       {"keystore.type=pkcs12", jcareg.ProblemNoRegistration},
		"no class":              {"security.provider.13=", jcareg.ProblemNoClass},
		"placeholder":           {"security.provider.13=<BouncyCastle: check>", jcareg.ProblemPlaceholder},
		"placeholder elsewhere": {line + "\nsecurity.provider.14=<x>", jcareg.ProblemPlaceholder},
		"same number twice":     {line + "\nsecurity.provider.13=a.B", jcareg.ProblemDuplicate},
		"another class":         {"security.provider.13=a.B", jcareg.ProblemClassMissing},
		"continuation":          {"security.provider.13=\\\n" + bc, jcareg.ProblemUnreadable},
		"escape":                {`security.provider.13=org\u002e` + bc, jcareg.ProblemUnreadable},
		"template":              {line + "\n# {{ x }}", jcareg.ProblemUnreadable},
		"lone CR":               {"# a\r" + line, jcareg.ProblemUnreadable},
		"NEL":                   {"# a\u0085" + line, jcareg.ProblemUnreadable},
		"include":               {"include /etc/x\n" + line, jcareg.ProblemUnreadable},
		"leading zero":          {"security.provider.013=" + bc, jcareg.ProblemUnreadable},
		"zero":                  {"security.provider.0=" + bc, jcareg.ProblemUnreadable},
		"not a number":          {"security.provider.x=" + bc, jcareg.ProblemUnreadable},
	} {
		if got := code(jcareg.Check(c.fragment, bc)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := code(jcareg.Check(line, "")); got != jcareg.ProblemClassUnknown {
		t.Errorf("no class to look for: %q", got)
	}
	f := jcareg.Read("security.provider.15=a.B\nsecurity.provider.12=" + bc)
	if !slices.Equal(f.Gaps(), []int{13, 14}) {
		t.Errorf("gaps = %v", f.Gaps())
	}
	if f := jcareg.Read("security.provider.1=a.B\nsecurity.provider.2000000000=c.D"); len(f.Gaps()) != 16 {
		t.Errorf("a huge number lists %d gaps", len(f.Gaps()))
	}
}

func jp(names ...string) []*discoveryv1.JcaProvider {
	var out []*discoveryv1.JcaProvider
	for _, n := range names {
		p := &discoveryv1.JcaProvider{Name: n, ClassName: "c." + n}
		if n == "BC" {
			p.ClassName = bc
		}
		if c, ok := strings.CutPrefix(n, "?"); ok { // 클래스를 읽지 못한 provider
			p.Name, p.ClassName = c, ""
		}
		out = append(out, p)
	}
	return out
}

// jvm — 같은 설정의 JVM n대. live는 실행 중에 읽은 수다.
func jvm(home, variant string, n, live uint32, names ...string) *discoveryv1.JcaInstance {
	in := &discoveryv1.JcaInstance{JavaHome: home, VariantKey: variant, Count: n, ChainObserved: len(names) > 0, Providers: jp(names...)}
	if live > 0 {
		in.ModeCounts = append(in.ModeCounts, &discoveryv1.JcaModeCount{Mode: commonv1.JcaRegistrationMode_JCA_REGISTRATION_MODE_DYNAMIC, Count: live})
	}
	if n > live {
		in.ModeCounts = append(in.ModeCounts, &discoveryv1.JcaModeCount{Mode: commonv1.JcaRegistrationMode_JCA_REGISTRATION_MODE_STATIC, Count: n - live})
	}
	return in
}

func deployment(id string, in ...*discoveryv1.JcaInstance) *discoveryv1.Finding {
	return &discoveryv1.Finding{Id: id, AppKeys: []string{"/opt/" + id + ".jar"},
		RuntimeAxes: &discoveryv1.Finding_Jca{Jca: &discoveryv1.JcaAxes{Instances: in}}}
}

// IC-P58 — **밀려날 provider는 추정이고, 근거를 함께 돌려준다.** 실행 중에 앞자리로 들어온 provider가 있는 JVM과 없는 JVM의 답이 다르면
// 둘 다 보인다. 정적 관측은 live가 아니다. 목록을 보지 못했으면 「밀려나는 것이 없다」가 아니라 추정하지 않은 것이다.
func TestDisplacedProvidersAreAnEstimate(t *testing.T) {
	lines := jcareg.Read("security.provider.2=" + bc).Lines
	vs := jcareg.JVMsOf(deployment("a", jvm("/jdk", "v1", 2, 2, "SUN", "RSA"), jvm("/jdk", "v2", 1, 1, "Lab", "SUN", "RSA"), jvm("/jre", "v3", 1, 0, "SUN", "EC")))
	slots, seen := jcareg.Slots(lines, vs)
	var got []string
	for _, o := range slots[0].Occupants {
		got = append(got, o.JavaHome+" "+o.Provider.Name+map[bool]string{true: " live", false: " static"}[o.Live])
	}
	if !seen || !slices.Equal(got, []string{"/jdk RSA live", "/jdk SUN live", "/jre EC static"}) {
		t.Errorf("seen %v, occupants %v", seen, got)
	}
	for name, c := range map[string]struct {
		vs   []jcareg.JVM
		seen bool
	}{
		"past the end":         {jcareg.JVMsOf(deployment("a", jvm("/jdk", "v", 1, 1, "SUN"))), true},
		"the provider itself":  {jcareg.JVMsOf(deployment("a", jvm("/jdk", "v", 1, 1, "SUN", "BC"))), true},
		"no list was observed": {jcareg.JVMsOf(deployment("a", jvm("/jdk", "v", 1, 0))), false},
		"nothing":              {nil, false},
	} {
		slots, seen := jcareg.Slots(lines, c.vs)
		if seen != c.seen || len(slots) != 1 || len(slots[0].Occupants) != 0 {
			t.Errorf("%s: seen %v, %+v", name, seen, slots)
		}
	}
	if jcareg.JVMsOf(&discoveryv1.Finding{}) != nil {
		t.Error("a finding that is not JCA has JVMs")
	}
}

// IC-P59 — **놓은 것과 등록된 것은 다르다. 다시 관측해 세 가지로 답한다.** 확인됨은 모든 JVM을 실행 중에 읽었고, 새 provider가 모두에 있고,
// 기존 provider가 하나도 빠지지 않았을 때뿐이다. 변형 키는 적용하면 바뀌므로 JVM을 잇는 데 쓰지 않는다.
func TestRegistrationIsConfirmedByObservingAgain(t *testing.T) {
	one := func(in ...*discoveryv1.JcaInstance) []*discoveryv1.Finding {
		return []*discoveryv1.Finding{deployment("a", in...)}
	}
	was := one(jvm("/jdk", "v1", 2, 2, "SUN", "RSA"))
	for name, c := range map[string]struct {
		before, after []*discoveryv1.Finding
		status        jcareg.Status
		why           []string
		newMissing    bool
		missing       string
	}{
		"all have it": {was, one(jvm("/jdk", "v9", 2, 2, "SUN", "RSA", "BC")), jcareg.Confirmed, nil, false, ""},
		"an app adds its own in front": {one(jvm("/jdk", "v1", 1, 1, "Lab", "SUN", "RSA")), one(jvm("/jdk", "v9", 1, 1, "Lab", "SUN", "BC", "RSA")),
			jcareg.Confirmed, nil, false, ""},
		"one variant split in two": {was, one(jvm("/jdk", "v8", 1, 1, "SUN", "RSA", "BC"), jvm("/jdk", "v9", 1, 1, "SUN", "BC", "RSA")), jcareg.Confirmed, nil, false, ""},
		"only one restarted":       {was, one(jvm("/jdk", "v1", 1, 1, "SUN", "RSA"), jvm("/jdk", "v9", 1, 1, "SUN", "RSA", "BC")), jcareg.Mismatch, nil, true, ""},
		"took the place of one":    {was, one(jvm("/jdk", "v9", 2, 2, "SUN", "BC")), jcareg.Mismatch, nil, false, "RSA"},
		"a mismatch among static":  {was, one(jvm("/jdk", "v8", 1, 0, "SUN", "RSA"), jvm("/jdk", "v9", 1, 1, "SUN", "BC")), jcareg.Mismatch, nil, false, "RSA"},
		"fewer JVMs":               {was, one(jvm("/jdk", "v9", 1, 1, "SUN", "RSA", "BC")), jcareg.Unconfirmed, []string{jcareg.WhyCount}, false, ""},
		"static afterwards":        {was, one(jvm("/jdk", "v9", 2, 1, "SUN", "RSA", "BC")), jcareg.Unconfirmed, []string{jcareg.WhyNotLive}, false, ""},
		"static before": {one(jvm("/jdk", "v1", 2, 0, "SUN", "RSA")), one(jvm("/jdk", "v9", 2, 2, "SUN", "BC")), jcareg.Unconfirmed,
			[]string{jcareg.WhyNotLive}, false, ""},
		"not seen afterwards": {was, one(jvm("/jdk", "v9", 2, 0)), jcareg.Unconfirmed, []string{jcareg.WhyNotLive}, false, ""},
		"a class is unknown":  {was, one(jvm("/jdk", "v9", 2, 2, "SUN", "RSA", "?BC")), jcareg.Unconfirmed, []string{jcareg.WhyNoClass}, false, ""},
		"another JAVA_HOME":   {was, one(jvm("/jdk2", "v9", 2, 2, "SUN", "RSA", "BC")), jcareg.Unconfirmed, []string{jcareg.WhyJavaHome}, false, ""},
		"no deployment":       {was, nil, jcareg.Unconfirmed, []string{jcareg.WhyNoDeployment}, false, ""},
		"only some had it": {one(jvm("/jdk", "v1", 1, 1, "SUN", "RSA"), jvm("/jdk", "v2", 1, 1, "SUN", "RSA", "Lab")), one(jvm("/jdk", "v9", 2, 2, "SUN", "RSA", "BC")),
			jcareg.Unconfirmed, []string{jcareg.WhyPartlyInstalled}, false, "Lab"},
	} {
		rs := jcareg.CheckRegistration(c.before, c.after, bc)
		r := rs[0]
		var missing []string
		for _, p := range r.Missing {
			missing = append(missing, p.Name)
		}
		if r.Status != c.status || !slices.Equal(r.Why, c.why) || r.NewMissing != c.newMissing || strings.Join(missing, " ") != c.missing {
			t.Errorf("%s: %+v", name, r)
		}
	}
	// 배포본마다 따로 답한다. 하나가 확인됐다고 다른 하나가 확인된 것이 아니다.
	two := jcareg.CheckRegistration(append(was, deployment("b", jvm("/jdk", "v1", 1, 1, "SUN"))),
		append(one(jvm("/jdk", "v9", 2, 2, "SUN", "RSA", "BC")), deployment("b", jvm("/jdk", "v9", 1, 1, "SUN"))), bc)
	if len(two) != 2 || two[0].Status != jcareg.Confirmed || two[1].Status != jcareg.Mismatch || two[1].AppKeys[0] != "/opt/b.jar" {
		t.Errorf("two deployments: %+v", two)
	}
	if r := jcareg.CheckRegistration(was, was, ""); r[0].Status == jcareg.Confirmed {
		t.Error("confirmed without a class to look for")
	}
}
