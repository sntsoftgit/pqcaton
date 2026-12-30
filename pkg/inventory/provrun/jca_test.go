// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
)

// testdata/jca — 실제 관측(JDK 21, ansible-core 2.16.3)으로 연 세션을 이 판의 관문으로 확정하고, 상류 생성기 v0.29.0으로 낸 계획과
// 플레이북, 그것을 격리 컨테이너에서 돌린 기록이다. v3는 같은 계획에서 조각과 클래스를 비운 것(v0.44.2가 내던 꼴)이다.
func jcaFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "jca", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func jcaPlan(t *testing.T, name string) *provisioningv1.FinalizedPlan {
	t.Helper()
	p := &provisioningv1.FinalizedPlan{}
	if err := protojson.Unmarshal(jcaFile(t, name+".plan.json"), p); err != nil {
		t.Fatal(err)
	}
	return p
}

const (
	lvl2   = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L2_STAGE_INSTALL
	lvl3   = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L3_FULL_AUTO
	unset  = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_UNSPECIFIED
	bcName = "BouncyCastle"
	bcReg  = "security.provider.13=org.bouncycastle.jce.provider.BouncyCastleProvider"
)

// confirmed — 지금 계획과 플레이북으로 확인을 마친 것.
func confirmed(t *testing.T, book []byte, p *provisioningv1.FinalizedPlan) *JCACheck {
	t.Helper()
	r, err := ReviewJCA(book, p, lvl2)
	if err != nil {
		t.Fatal(err)
	}
	return &JCACheck{Playbook: book, Plan: p, Level: lvl2, Confirmed: r.Digest}
}

func whys(us []Unsupported) string {
	var out []string
	for _, u := range us {
		out = append(out, u.Why)
	}
	return strings.Join(out, " ")
}

func jcaReason(err error) string {
	var e *JCAError
	if !errors.As(err, &e) || !errors.Is(err, ErrJCA) {
		return ""
	}
	return e.Reason
}

// IC-PR19 — **L3 명령과 JCA provider가 함께 있는 노드는 계획과 대조한 확인이 있어야 돌린다. 실제 기록으로 본다.** L3와 provider를 지원한다고
// 밝힌 것만으로는 열리지 않고, 확인만으로도 열리지 않는다. 적용이 끝나도 provider가 등록됐는지는 확인하지 않았다고 알린다.
func TestL3JCAProviderNeedsTheConfirmedPlan(t *testing.T) {
	book, plan := jcaFile(t, "good.apply.yml"), jcaPlan(t, "good")
	pb, ok := ParsePlaybook(book), confirmed(t, book, plan)
	if got := whys(pb.UnsupportedFor(WhyL3, WhyProvider)); got != WhyJCA {
		t.Errorf("without the plan: %q", got)
	}
	if got := whys(pb.UnsupportedFor(WhyL3, WhyProvider, WhyJCA)); got != WhyJCA {
		t.Errorf("saying it is supported opened it: %q", got)
	}
	if got := whys(pb.UnsupportedWith(ok, WhyL3, WhyProvider)); got != "" {
		t.Errorf("confirmed: %q", got)
	}
	if got := whys(pb.UnsupportedWith(ok, WhyL3)); got != WhyJCA+" "+WhyProvider+" "+WhyProvider {
		t.Errorf("without checking the module: %q", got)
	}
	r, err := ReviewJCA(book, plan, lvl2)
	if err != nil || len(r.Nodes) != 1 || r.Nodes[0].Node != "lab" || !slices.Equal(r.Nodes[0].Modules, []string{"/opt/pqcota/BouncyCastle.jar"}) {
		t.Fatalf("%+v %v", r, err)
	}
	if f := r.Nodes[0].Fragments; len(f) != 1 || f[0].Dest != "/etc/pqcota/java.security.pqcota" || len(f[0].Lines) != 1 || f[0].Lines[0].Text != bcReg ||
		f[0].Text != "# after the last provider of the node\n"+bcReg {
		t.Errorf("fragments: %+v", f)
	}

	eval := func(run string, check bool, opt EvalOptions) Verdict {
		return EvaluateWith(run, check, pb.Plays, jcaFile(t, run+".jsonl"), &Result{}, opt)
	}
	full := EvalOptions{Commands: true, Verified: []string{bcName}, JCA: ok}
	if v := eval("good-check", true, full); v.Outcome != PreviewReadyCommands || v.RegistrationUnchecked != nil {
		t.Errorf("preview: %s %v", v.Outcome, v.RegistrationUnchecked)
	}
	if v := eval("good-apply", false, full); v.Outcome != ApplyDone || !slices.Equal(v.RegistrationUnchecked, []string{"lab"}) {
		t.Errorf("apply: %s %v", v.Outcome, v.RegistrationUnchecked)
	}
	stale := *ok
	stale.Confirmed = "pqcaton-jca-run/v1:0"
	for name, opt := range map[string]EvalOptions{
		"no confirmation":    {Commands: true, Verified: []string{bcName}},
		"an old one":         {Commands: true, Verified: []string{bcName}, JCA: &stale},
		"an unhashed module": {Commands: true, JCA: ok},
	} {
		if v := eval("good-check", true, opt); v.Outcome != PreviewPartial {
			t.Errorf("%s: preview %s", name, v.Outcome)
		}
		if v := eval("good-apply", false, opt); v.Outcome != ApplyPartial {
			t.Errorf("%s: apply %s", name, v.Outcome)
		}
	}

	// 되돌리기는 provider를 놓지 않는다. 명령을 보이고 확인받는 것으로 충분하다.
	if got := whys(ParseRollback(jcaFile(t, "good.rollback.yml")).UnsupportedFor(WhyL3)); got != "" {
		t.Errorf("rollback: %q", got)
	}
	// 앞 판이 내던 플레이북은 조각만 보고도 막힌다.
	old := jcaFile(t, "v3.apply.yml")
	if got := whys(ParsePlaybook(old).UnsupportedFor(WhyL3, WhyProvider)); got != WhyJCA+" "+WhyFragment {
		t.Errorf("a playbook of an earlier version: %q", got)
	}
	if _, err := ReviewJCA(old, jcaPlan(t, "v3"), lvl2); jcaReason(err) != jcareg.ProblemEmpty {
		t.Errorf("reviewing it: %v", err)
	}
}

// IC-PR22 — **앞 판이 저장한 기록은 원문을 다시 읽기 전까지 완료로 판정하지 않는다.** *.v0.44.2.json은 v0.44.2의 파서가 같은 플레이북을 읽어
// 쓴 것이다. 그 판은 모듈이 JCA의 것인지 적지 않았으므로 L3 명령과 함께 있으면 OpenSSL 모듈이어도 가릴 수 없다. 원문을 다시 읽으면 OpenSSL은
// 그대로 완료이고, JCA는 확인까지 있어야 한다.
func TestPlaysStoredByAnEarlierVersion(t *testing.T) {
	read := func(b []byte) Playbook {
		var pb Playbook
		if err := json.Unmarshal(b, &pb); err != nil || len(pb.Plays) != 1 || pb.Plays[0].Source != "" {
			t.Fatalf("%+v %v", pb, err)
		}
		return pb
	}
	book := jcaFile(t, "good.apply.yml")
	ok := confirmed(t, book, jcaPlan(t, "good"))
	for name, c := range map[string]struct {
		old             Playbook
		book            []byte
		check, apply    string
		file            func(*testing.T, string) []byte
		opt             EvalOptions
		again, answered Outcome // 원문을 다시 읽은 뒤: 확인 없이 · 확인과 함께
	}{
		"JCA": {read(jcaFile(t, "good.v0.44.2.json")), book, "good-check", "good-apply", jcaFile,
			EvalOptions{Commands: true, Verified: []string{bcName}}, ApplyPartial, ApplyDone},
		"OpenSSL": {read(lab(t, "l3-provider.v0.44.2.json")), lab(t, "l3-provider.apply.yml"), "l3-provider-check", "l3-provider-apply", lab,
			all16, ApplyDone, ApplyDone},
	} {
		node := []string{c.old.Plays[0].Node}
		for _, jca := range []*JCACheck{nil, ok} {
			opt := c.opt
			opt.JCA = jca
			if got := whys(c.old.UnsupportedWith(jca, WhyL3, WhyProvider)); got != WhyJCA {
				t.Errorf("%s: a stored playbook is open: %q", name, got)
			}
			if v := EvaluateWith(c.check, true, c.old.Plays, c.file(t, c.check+".jsonl"), &Result{}, opt); v.CanApply() || !slices.Equal(v.PlaybookNeeded, node) {
				t.Errorf("%s: preview %s %v", name, v.Outcome, v.PlaybookNeeded)
			}
			rec := c.file(t, c.apply+".jsonl")
			if v := EvaluateWith(c.apply, false, c.old.Plays, rec, &Result{}, opt); v.Outcome != ApplyPartial || !slices.Equal(v.PlaybookNeeded, node) || states(v) != "done" {
				t.Errorf("%s: apply %s %v %s", name, v.Outcome, v.PlaybookNeeded, states(v))
			}
			want := c.again
			if jca != nil {
				want = c.answered
			}
			if v := EvaluateWith(c.apply, false, ParsePlaybook(c.book).Plays, rec, &Result{}, opt); v.Outcome != want || v.PlaybookNeeded != nil {
				t.Errorf("%s, read again: %s %v", name, v.Outcome, v.PlaybookNeeded)
			}
		}
	}
}

// IC-PR20 — **플레이북이 놓는 조각과 모듈이 계획과 정확히 같아야 한다.** 수준이 없는 조치는 플레이북을 생성한 기본 수준으로 본다. 끝 줄바꿈만
// 다른 것은 같은 조각이고, 줄 안의 공백은 다른 조각이다.
func TestPlaybookIsComparedWithThePlan(t *testing.T) {
	book := string(jcaFile(t, "good.apply.yml"))
	second := func(p *provisioningv1.FinalizedPlan, kind provisioningv1.RemediationKind, node, fragment string) {
		p.Actions = append(p.Actions, &provisioningv1.RemediationAction{Id: "a2", TargetNodeId: node, CryptoRuntime: commonv1.CryptoRuntime_CRYPTO_RUNTIME_JCA,
			Kind: kind, AutomationLevel: lvl2, ProviderChoice: bcName, ConfigArtifact: fragment})
	}
	inject, config := provisioningv1.RemediationKind_REMEDIATION_KIND_PROVIDER_INJECT, provisioningv1.RemediationKind_REMEDIATION_KIND_CONFIG_ONLY
	head, play, _ := strings.Cut(book, "- name: \"pqcota provisioning")
	play = "- name: \"pqcota provisioning" + play
	// 모듈의 변수 접미사만 다른 플레이북. 놓이는 경로와 파일 이름은 그대로다.
	renamed := strings.NewReplacer("pqcota_module_src_BouncyCastle", "pqcota_module_src_Other", "pqcota_module_sha256_BouncyCastle", "pqcota_module_sha256_Other",
		"pqcota_stat_BouncyCastle", "pqcota_stat_Other").Replace(book)
	stat, place := strings.Index(book, "    - name: \"verify the provider"), strings.Index(book, "    - name: \"place the config")
	for name, c := range map[string]struct {
		edit  func(*provisioningv1.FinalizedPlan)
		book  string
		level provisioningv1.DeployAutomationLevel
		want  string
	}{
		"as generated":              {nil, book, lvl2, ""},
		"a line break more":         {func(p *provisioningv1.FinalizedPlan) { p.Actions[0].ConfigArtifact += "\n\n" }, book, lvl2, ""},
		"a space at the line's end": {nil, strings.Replace(book, bcReg, bcReg+" ", 1), lvl2, JCAFragments},
		"two spaces within":         {nil, strings.Replace(book, "after the", "after  the", 1), lvl2, JCAFragments},
		"another number":            {nil, strings.Replace(book, "provider.13=", "provider.2=", 1), lvl2, JCAFragments},
		"another path":              {nil, strings.Replace(book, "dest: \"/etc/pqcota/java.security.pqcota\"", "dest: \"/etc/pqcota/java.security.x.pqcota\"", 1), lvl2, JCAFragments},
		"another module":            {func(p *provisioningv1.FinalizedPlan) { p.Actions[0].ProviderChoice = "BC" }, book, lvl2, JCAModules},
		"another source file":       {nil, strings.Replace(book, "default('BouncyCastle.jar')", "default('Other.jar')", 1), lvl2, JCAModules},
		"other module variables":    {nil, renamed, lvl2, JCAModules},
		"another variable compared": {nil, strings.Replace(book, "(pqcota_module_sha256_BouncyCastle |", "(pqcota_module_sha256_Other |", 1), lvl2, JCAModules},
		"another file hashed":       {nil, strings.Replace(book, "stat: { path: \"/opt/pqcota/BouncyCastle.jar\"", "stat: { path: \"/opt/pqcota/Other.jar\"", 1), lvl2, JCAModules},
		"another register":          {nil, strings.Replace(book, "register: pqcota_stat_BouncyCastle", "register: pqcota_stat_Other", 1), lvl2, JCAModules},
		"no register":               {nil, strings.Replace(book, "      register: pqcota_stat_BouncyCastle\n", "", 1), lvl2, JCAModules},
		"a check compared twice":    {nil, strings.Replace(book, "        fail_msg:", "        that: true\n        fail_msg:", 1), lvl2, JCAModules},
		"the module from the node":  {nil, strings.Replace(book, "        mode: '0644'\n", "        mode: '0644'\n        remote_src: true\n", 1), lvl2, JCAModules},
		"a fragment not forced":     {nil, strings.Replace(book, "        content: |", "        force: false\n        content: |", 1), lvl2, JCAFragments},
		"the hash not checked":      {nil, book[:stat] + book[place:], lvl2, JCAModules},
		"a module more":             {func(p *provisioningv1.FinalizedPlan) { second(p, inject, "lab", p.Actions[0].ConfigArtifact) }, book, lvl2, JCAModules},
		"a fragment more":           {func(p *provisioningv1.FinalizedPlan) { second(p, config, "lab", "x=y") }, book, lvl2, JCAFragments},
		"the same fragment twice":   {func(p *provisioningv1.FinalizedPlan) { second(p, config, "lab", p.Actions[0].ConfigArtifact) }, book, lvl2, ""},
		"a node more in the plan":   {func(p *provisioningv1.FinalizedPlan) { second(p, config, "n2", "x=y") }, book, lvl2, JCANodes},
		"a node more in the book":   {nil, book + "\n" + strings.ReplaceAll(play, "\"lab\"", "\"n2\""), lvl2, JCAModules},
		"the node twice":            {nil, book + "\n" + play, lvl2, JCANodes},
		"no level, generated at L3": {func(p *provisioningv1.FinalizedPlan) { p.Actions[0].AutomationLevel = unset }, book, lvl3, ""},
		"a default fragment beside": {func(p *provisioningv1.FinalizedPlan) { second(p, config, "lab", "") }, book, lvl2, jcareg.ProblemMixedDefault},
		"not a playbook":            {nil, head, lvl2, JCAMalformed},
	} {
		p := jcaPlan(t, "good")
		if c.edit != nil {
			c.edit(p)
		}
		if _, err := ReviewJCA([]byte(c.book), p, c.level); jcaReason(err) != c.want || (err == nil) != (c.want == "") {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	if _, err := ReviewJCA([]byte(book), nil, lvl2); jcaReason(err) != JCANoPlan {
		t.Errorf("no plan: %v", err)
	}
	// 이름에 영숫자가 아닌 글자가 있으면 변수 이름에서만 밑줄이 된다.
	dashed := jcaPlan(t, "good")
	dashed.Actions[0].ProviderChoice, dashed.Actions[0].ProviderClass = "bc-fips.1", "org.bouncycastle.jce.provider.BouncyCastleProvider"
	named := strings.NewReplacer("_BouncyCastle", "_bc_fips_1", "BouncyCastle.jar", "bc-fips.1.jar", "(BouncyCastle)", "(bc-fips.1)").Replace(book)
	if _, err := ReviewJCA([]byte(named), dashed, lvl2); err != nil {
		t.Errorf("a name with other characters: %v", err)
	}
	// 조각이 둘이면 생성기는 조각마다 파일을 나누고, 이름에 그 조각을 처음 쓴 조치의 id를 넣는다.
	p := jcaPlan(t, "good")
	second(p, config, "lab", "x=y")
	task := "    - name: \"place the config fragment (/etc/pqcota/java.security.pqcota)\""
	i, j := strings.Index(book, task), strings.Index(book, "    - name: \"② activate")
	one := book[i:j]
	split := book[:i] + strings.ReplaceAll(one, "java.security.pqcota", "java.security.a1.pqcota") +
		strings.NewReplacer("java.security.pqcota", "java.security.a2.pqcota", "# after the last provider of the node", "x=y", "          "+bcReg+"\n", "").Replace(one) + book[j:]
	if r, err := ReviewJCA([]byte(split), p, lvl2); err != nil || len(r.Nodes[0].Fragments) != 2 {
		t.Errorf("two fragments: %+v %v", r, err)
	}
}

// IC-PR21 — **확인은 계획 · 수준 · 플레이북의 내용에 묶인다. 확인한 뒤 하나라도 바뀌면 무효다.** 다른 플레이북의 실행에 쓸 수도 없다. JAR의 내용은
// 이 해시에 들지 않으므로, 묶음에 검증한 모듈의 해시를 함께 넣어야 JAR이 바뀐 것이 드러난다.
func TestConfirmationIsBoundToTheContent(t *testing.T) {
	book, plan := jcaFile(t, "good.apply.yml"), jcaPlan(t, "good")
	pb := ParsePlaybook(book)
	open := func(c *JCACheck) bool { return len(pb.UnsupportedWith(c, WhyL3, WhyProvider)) == 0 }
	edited := func(f func(*JCACheck)) *JCACheck {
		c := *confirmed(t, book, proto.Clone(plan).(*provisioningv1.FinalizedPlan))
		f(&c)
		return &c
	}
	if !open(edited(func(*JCACheck) {})) {
		t.Fatal("the confirmation does not open it")
	}
	for name, f := range map[string]func(*JCACheck){
		"nothing confirmed":     func(c *JCACheck) { c.Confirmed = "" },
		"another command":       func(c *JCACheck) { c.Playbook = []byte(strings.Replace(string(book), "svc.sh", "svc2.sh", 1)) },
		"another hook":          func(c *JCACheck) { c.Plan.Actions[0].Activation.Restart = "x" },
		"another default level": func(c *JCACheck) { c.Level = lvl3 },
		"no plan":               func(c *JCACheck) { c.Plan = nil },
	} {
		if open(edited(f)) {
			t.Errorf("%s: still open", name)
		}
	}
	// 다른 플레이북을 확인한 것으로는 이 실행을 열지 못한다.
	other := []byte(strings.Replace(string(book), "② activate (from the plan)", "② activate (other)", 1))
	if open(confirmed(t, other, plan)) {
		t.Error("a confirmation of another playbook opened this one")
	}

	// 확인값은 그대로 두고 돌리는 플레이북의 원문만 바꾼다. 작업의 이름과 종류는 같다. 저장했다 읽은 plays로도 가린다.
	good := confirmed(t, book, plan)
	for name, c := range map[string]struct {
		run  []byte
		same bool
	}{
		"the confirmed one":   {book, true},
		"another number":      {[]byte(strings.Replace(string(book), "provider.13=", "provider.2=", 1)), false},
		"another command":     {[]byte(strings.Replace(string(book), "svc.sh", "svc2.sh", 1)), false},
		"another source file": {[]byte(strings.Replace(string(book), "default('BouncyCastle.jar')", "default('Other.jar')", 1)), false},
		"another comment":     {append([]byte("# x\n"), book...), false},
	} {
		run := ParsePlaybook(c.run)
		if got := len(run.UnsupportedWith(good, WhyL3, WhyProvider)) == 0; got != c.same {
			t.Errorf("%s: open %v", name, got)
		}
		raw, err := json.Marshal(run.Plays)
		if err != nil {
			t.Fatal(err)
		}
		var stored []Play
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatal(err)
		}
		opt := EvalOptions{Commands: true, Verified: []string{bcName}, JCA: good}
		for kind, plays := range map[string][]Play{"read": run.Plays, "stored": stored} {
			preview := EvaluateWith("good-check", true, plays, jcaFile(t, "good-check.jsonl"), &Result{}, opt)
			apply := EvaluateWith("good-apply", false, plays, jcaFile(t, "good-apply.jsonl"), &Result{}, opt)
			if preview.CanApply() != c.same || (apply.Outcome == ApplyDone) != c.same {
				t.Errorf("%s (%s): preview %s, apply %s", name, kind, preview.Outcome, apply.Outcome)
			}
		}
		// 어느 플레이북의 것인지 적히지 않은 기록은 확인받은 것으로 보지 않는다.
		stored[0].Source = ""
		if v := EvaluateWith("good-apply", false, stored, jcaFile(t, "good-apply.jsonl"), &Result{}, opt); v.Outcome != ApplyPartial {
			t.Errorf("%s, without its source: %s", name, v.Outcome)
		}
	}

	r, err := ReviewJCA(book, plan, lvl2)
	if err != nil {
		t.Fatal(err)
	}
	bind := func(jar string) string {
		return Binding{BindJCA: r.Digest, "module:" + bcName: Hash([]byte(jar))}.Digest()
	}
	if bind("jar") != bind("jar") || bind("jar") == bind("another jar") {
		t.Error("a changed JAR keeps the grant")
	}
}
