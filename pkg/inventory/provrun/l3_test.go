// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testdata/l3 — 상류 생성기 v0.29.0이 낸 플레이북과, 그것을 ansible-core 2.16.3이 격리 컨테이너에서 이 패키지의 callback으로 돌린 기록.
// 손으로 고친 것은 없다. 파일 이름의 check · recheck는 --check, rb는 되돌리기, nohash는 해시 변수 없이 한 적용이다. fail-place는
// /etc/pqcota를 읽기 전용으로 두어 설정 배치가 실패한 적용이다.
func lab(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "l3", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func applyBook(t *testing.T, name string) Playbook { return ParsePlaybook(lab(t, name+".apply.yml")) }
func rollBook(t *testing.T, name string) Playbook  { return ParseRollback(lab(t, name+".rollback.yml")) }

const (
	oqs = "oqsprovider"
	bc  = "bcprov_jdk18on"
)

var all16 = EvalOptions{Commands: true, Verified: []string{oqs, bc}}

// judge — 실제 기록 run을 판정한다. edit가 있으면 기록을 고친 뒤에 본다.
func judge(t *testing.T, pb Playbook, run string, check bool, exit int, opt EvalOptions, edit ...func(string) string) Verdict {
	t.Helper()
	rec := string(lab(t, run+".jsonl"))
	for _, f := range edit {
		next := f(rec)
		if next == rec {
			t.Fatalf("%s: 고친 것이 없다", run)
		}
		rec = next
	}
	return EvaluateWith(run, check, pb.Plays, []byte(rec), &Result{Exit: exit}, opt)
}

// swap — 기록에서 n번째(0부터) old를 바꾼다.
func swap(n int, old, new string) func(string) string {
	return func(s string) string {
		parts := strings.Split(s, old)
		if n+1 >= len(parts) {
			return s
		}
		return strings.Join(parts[:n+1], old) + new + strings.Join(parts[n+1:], old)
	}
}

func unverified(v Verdict) string {
	var out []string
	for _, u := range v.Unverified {
		out = append(out, u.Node+"/"+u.Kind)
		n := v.Nodes[slices.IndexFunc(v.Nodes, func(n NodeVerdict) bool { return n.Node == u.Node })]
		if tv := n.Tasks[u.Index]; !tv.Unverified || tv.Name != u.Task || tv.Kind != u.Kind {
			out = append(out, "mismatch")
		}
	}
	return strings.Join(out, " ")
}

// IC-PR12 — **작업의 종류와 L3 명령의 원문을 돌려준다.** 여러 줄 명령이 들여쓰기 · 빈 줄 · 주석까지 계획에 적은 그대로다. 명령은 JSON으로
// 나가지 않는다. L3와 provider는 부르는 쪽이 밝힌 것만 열린다: 밝히지 않으면 전처럼 지원하지 않는 작업이고, 하나를 밝혀도 다른 것은
// 열리지 않는다.
func TestTasksCarryKindAndCommand(t *testing.T) {
	pb := applyBook(t, "l3-provider")
	if pb.Malformed {
		t.Fatal("malformed")
	}
	var kinds, cmds []string
	for _, task := range pb.Plays[0].Tasks {
		kinds = append(kinds, task.Kind)
		if task.Kind == KindCommand {
			cmds = append(cmds, task.Command)
		} else if task.Command != "" {
			t.Errorf("%s carries a command", task.Name)
		}
	}
	if want := []string{KindFile, KindFile, KindCommand, KindProviderPlace, KindProviderCheck, KindProviderCheck, KindFile, KindCommand, KindCommand}; !slices.Equal(kinds, want) {
		t.Errorf("kinds = %v", kinds)
	}
	want := []string{
		"echo pre: stopped >> /tmp/lab.log",
		"set -e\n# keep: the include line\nif true; then\n    echo \"activate: 'a'  b\" >> /tmp/lab.log\nfi\n\necho done \\\n  twice >> /tmp/lab.log",
		"echo restart >> /tmp/lab.log",
	}
	if !slices.Equal(cmds, want) {
		t.Errorf("commands = %q", cmds)
	}
	if raw, err := json.Marshal(pb); err != nil || strings.Contains(string(raw), "lab.log") {
		t.Errorf("the command left as JSON: %s %v", raw, err)
	}

	count := func(us []Unsupported) map[string]int {
		m := map[string]int{}
		for _, u := range us {
			m[u.Why]++
		}
		return m
	}
	if got := count(pb.Unsupported()); got[WhyL3] != 3 || got[WhyProvider] != 3 || len(got) != 2 {
		t.Errorf("without a declaration: %v", got)
	}
	if got := count(pb.UnsupportedFor(WhyL3)); got[WhyProvider] != 3 || len(got) != 1 {
		t.Errorf("L3 only: %v", got)
	}
	if got := count(pb.UnsupportedFor(WhyProvider)); got[WhyL3] != 3 || len(got) != 1 {
		t.Errorf("provider only: %v", got)
	}
	if got := pb.UnsupportedFor(WhyL3, WhyProvider); len(got) != 0 {
		t.Errorf("both: %v", got)
	}
	manual := ParsePlaybook([]byte(providerInject))
	if got := count(manual.UnsupportedFor(WhyL3, WhyProvider, WhyManual, WhyUnknown)); got[WhyManual] != 1 || len(got) != 1 {
		t.Errorf("a manual step cannot be declared supported: %v", got)
	}
}

// commandBook — 명령 하나가 든 L3 플레이북.
func commandBook(cmd string) Playbook {
	return ParsePlaybook([]byte("- name: \"x\"\n  hosts: [\"n1\"]\n  become: true\n  tasks:\n    - name: \"② activate (from the plan)\"\n      ansible.builtin.shell: |-\n        " +
		strings.ReplaceAll(cmd, "\n", "\n        ") + "\n"))
}

// IC-PR13 — **Ansible이 고쳐 읽는 명령은 지원하지 않는다.** 템플릿, 옵션으로 떼어 가는 조각, `\=`, 이름으로 적은 유니코드 글자, 뜻이 달라지는
// 홀로 있는 `\`, here-document의 한 칸 들여쓰기, YAML이 줄로 나누는 글자가 그렇다. L3를 지원한다고 밝혀도 풀리지 않는다.
// parse_kv.json은 ansible-core 2.16.3의 parse_kv가 명령마다 돌려준 값이다: 거기서 달라졌는데 막지 않는 것은 줄을 잇는 `\`뿐이다.
// creates=와 \N{…}은 실제 실행 기록으로도 본다: 적힌 명령이 돌지 않았는데 기록은 모두 성공이다.
func TestRewrittenCommandsAreRefused(t *testing.T) {
	refused := func(cmd string) bool {
		pb := commandBook(cmd)
		us := pb.UnsupportedFor(WhyL3)
		if len(us) == 0 && (pb.Malformed || pb.Plays[0].Tasks[0].Command != cmd) {
			t.Errorf("%q was read as %q", cmd, pb.Plays[0].Tasks[0].Command)
		}
		return len(us) == 1 && us[0].Why == WhyRewritten
	}
	for _, cmd := range []string{
		"echo {{ x }}", "echo '{% if a %}'", "echo ${#v}", // 셸의 ${#v}도 Ansible에는 주석의 시작이다
		"echo a\recho b", "echo a\u0085echo b", "echo a\u2028echo b",
	} {
		if !refused(cmd) {
			t.Errorf("%q is not refused", cmd)
		}
	}
	var parsed []struct {
		Command string
		Ansible map[string]string
	}
	if err := json.Unmarshal(lab(t, "parse_kv.json"), &parsed); err != nil {
		t.Fatal(err)
	}
	changed := 0
	for _, c := range parsed {
		same := len(c.Ansible) == 1 && c.Ansible["_raw_params"] == c.Command
		joined := len(c.Ansible) == 1 && c.Command == "echo done \\\n  twice"
		if refused(c.Command) == (same || joined) {
			t.Errorf("%q: Ansible reads %q", c.Command, c.Ansible)
		}
		if !same {
			changed++
		}
	}
	if changed != 14 || len(parsed) != 24 {
		t.Errorf("parse_kv.json: %d of %d changed", changed, len(parsed))
	}

	for _, name := range []string{"x-creates", "x-named"} {
		pb := applyBook(t, name)
		if us := pb.UnsupportedFor(WhyL3, WhyProvider); len(us) != 1 || us[0].Why != WhyRewritten {
			t.Errorf("%s: %v", name, us)
		}
		if v := judge(t, pb, name, false, 0, all16); states(v) != "done" || v.Outcome != ApplyPartial {
			t.Errorf("%s: a refused command was judged %s %s", name, v.Outcome, states(v))
		}
	}
}

// IC-PR14 — **미리 보기는 check_mode로 건너뛴 L3 명령만 허용하고, 확인하지 못했다고 적는다.** 결과는 ready-commands이고 적용 권한을 낼 수
// 있다. 파일이 모두 같아도 그렇다(no-change가 아니다). 밝히지 않으면 전처럼 incomplete다. skip을 지우거나 바꾸거나, 파일 배치를
// 건너뛰었거나, 기록이 빠지거나 잘렸거나, 실패가 있거나, 종료 코드가 0이 아니어도 incomplete다.
func TestPreviewWithCommands(t *testing.T) {
	pb := applyBook(t, "l3")
	const three = "pay-db/command pay-db/command pay-db/command"
	for _, run := range []string{"l3-check", "l3-recheck"} { // 뒤의 것은 파일이 모두 같다
		v := judge(t, pb, run, true, 0, EvalOptions{Commands: true})
		if v.Outcome != PreviewReadyCommands || !v.CanApply() || unverified(v) != three || states(v) != string(NodeUnverified) {
			t.Errorf("%s: %s %s %q", run, v.Outcome, states(v), unverified(v))
		}
		v = judge(t, pb, run, true, 0, EvalOptions{Verified: []string{oqs}})
		if v.Outcome != PreviewPartial || v.CanApply() || len(v.Unverified) != 0 || v.Nodes[0].State != NodeSkipped {
			t.Errorf("%s without the declaration: %s %s", run, v.Outcome, states(v))
		}
	}
	const skip = `"skipped","skip":"check_mode"`
	for name, edit := range map[string]func(string) string{
		"no skip":        swap(0, skip, `"skipped"`),
		"conditional":    swap(1, skip, `"skipped","skip":"conditional"`),
		"other":          swap(2, skip, `"skipped","skip":"other"`),
		"unknown skip":   swap(2, skip, `"skipped","skip":"new"`),
		"a file skipped": swap(0, `"status":"changed"`, `"status":"skipped","skip":"check_mode"`),
		"a task failed":  swap(1, `"status":"changed"`, `"status":"failed"`),
		"a line missing": func(s string) string {
			l := strings.SplitAfter(s, "\n")
			return strings.Join(slices.Delete(l, 8, 9), "")
		},
		"the last cut":      func(s string) string { return s[:len(s)-5] },
		"gathering skipped": swap(0, `"status":"ok"`, `"status":"skipped","skip":"check_mode"`),
	} {
		if v := judge(t, pb, "l3-check", true, 0, all16, edit); v.Outcome != PreviewPartial || v.CanApply() {
			t.Errorf("%s: %s", name, v.Outcome)
		}
	}
	if v := judge(t, pb, "l3-check", true, 2, all16); v.Outcome != PreviewPartial {
		t.Errorf("exit 2: %s", v.Outcome)
	}
	// L3도 provider도 없는 플레이북은 밝혀도 밝히지 않은 것과 같다.
	l2 := applyBook(t, "l2")
	for run, want := range map[string]Outcome{"l2-check": PreviewReady, "l2-recheck": PreviewNoChange} {
		for _, opt := range []EvalOptions{{}, all16} {
			if v := judge(t, l2, run, true, 0, opt); v.Outcome != want || len(v.Unverified) != 0 || states(v) != "done" {
				t.Errorf("%s %+v: %s %s", run, opt, v.Outcome, states(v))
			}
		}
	}
}

// IC-PR15 — **provider 확인의 건너뛰기는 그 provider의 해시를 배치 전에 검증했을 때만 허용한다.** 둘 가운데 하나만 검증했으면
// incomplete다. 결과는 파일이 바뀌는지로 정하고(ready · no-change), 어느 쪽이든 노드의 해시를 확인하지 않았다고 적는다. 검증했어도
// skip이 다르거나, 모듈을 놓는 작업이 건너뛰였거나 실패했으면 incomplete다. L3와 함께면 두 조건을 모두 만족해야 한다.
func TestPreviewWithProviders(t *testing.T) {
	pb := applyBook(t, "provider")
	want := []Provider{
		{ID: oqs, File: "oqsprovider.so", Dest: "/opt/pqcota/oqsprovider.so", SourceVar: "pqcota_module_src_oqsprovider", SHA256Var: "pqcota_module_sha256_oqsprovider"},
		{ID: bc, File: "bcprov-jdk18on.jar", Dest: "/opt/pqcota/bcprov-jdk18on.jar", SourceVar: "pqcota_module_src_bcprov_jdk18on", SHA256Var: "pqcota_module_sha256_bcprov_jdk18on"},
	}
	if !slices.Equal(pb.Providers, want) || len(pb.UnsupportedFor(WhyProvider)) != 0 {
		t.Fatalf("providers = %+v, unsupported %v", pb.Providers, pb.UnsupportedFor(WhyProvider))
	}
	const four = "pay-db/provider-check pay-db/provider-check pay-db/provider-check pay-db/provider-check"
	both := EvalOptions{Verified: []string{oqs, bc}}
	for run, out := range map[string]Outcome{"provider-check": PreviewReady, "provider-recheck": PreviewNoChange} {
		if v := judge(t, pb, run, true, 0, both); v.Outcome != out || unverified(v) != four || v.CanApply() != (out == PreviewReady) {
			t.Errorf("%s: %s %q", run, v.Outcome, unverified(v))
		}
		for _, some := range [][]string{nil, {oqs}, {bc}, {"other"}} {
			if v := judge(t, pb, run, true, 0, EvalOptions{Commands: true, Verified: some}); v.Outcome != PreviewPartial {
				t.Errorf("%s with %v verified: %s", run, some, v.Outcome)
			}
		}
	}
	const skip = `"skipped","skip":"conditional"`
	for name, edit := range map[string]func(string) string{
		"no skip":        swap(0, skip, `"skipped"`),
		"check_mode":     swap(1, skip, `"skipped","skip":"check_mode"`),
		"other":          swap(3, skip, `"skipped","skip":"other"`),
		"place skipped":  swap(2, `"status":"changed"`, `"status":"skipped","skip":"conditional"`),
		"place in check": swap(2, `"status":"changed"`, `"status":"skipped","skip":"check_mode"`),
		"place failed":   swap(2, `"status":"changed"`, `"status":"failed"`),
	} {
		if v := judge(t, pb, "provider-check", true, 0, both, edit); v.Outcome != PreviewPartial {
			t.Errorf("%s: %s", name, v.Outcome)
		}
	}
	// 해시 변수를 준 첫 미리 보기는 노드에 파일이 없어 실패한다. 그래서 변수 없이 돌린다.
	if v := judge(t, pb, "provider-check-hash", true, 2, both); v.Outcome != PreviewPartial {
		t.Errorf("with the hash variable: %s", v.Outcome)
	}

	mixed := applyBook(t, "l3-provider")
	for _, run := range []string{"l3-provider-check", "l3-provider-recheck"} {
		v := judge(t, mixed, run, true, 0, EvalOptions{Commands: true, Verified: []string{oqs}})
		if v.Outcome != PreviewReadyCommands || unverified(v) != "pay-db/command pay-db/provider-check pay-db/provider-check pay-db/command pay-db/command" {
			t.Errorf("%s: %s %q", run, v.Outcome, unverified(v))
		}
		for _, opt := range []EvalOptions{{Commands: true}, {Verified: []string{oqs}}} {
			if v := judge(t, mixed, run, true, 0, opt); v.Outcome != PreviewPartial {
				t.Errorf("%s %+v: %s", run, opt, v.Outcome)
			}
		}
	}
}

// IC-PR16 — **적용에서는 어떤 건너뛰기도 허용하지 않는다.** 명령과 노드의 해시 확인까지 성공이 기록돼야 applied다. 해시 변수 없이 한 적용은
// 확인을 건너뛰어 applied가 아니다. pre가 끝난 뒤 배치가 실패한 노드는 끝난 명령과 시작되지 않은 명령을 가릴 수 있다. 실행 기록에는
// 명령의 원문이 없다.
func TestApplyWithCommandsAndProviders(t *testing.T) {
	l3, prov, mixed := applyBook(t, "l3"), applyBook(t, "provider"), applyBook(t, "l3-provider")
	for run, pb := range map[string]Playbook{"l3-apply": l3, "provider-apply": prov, "l3-provider-apply": mixed} {
		if v := judge(t, pb, run, false, 0, all16); v.Outcome != ApplyDone || len(v.Unverified) != 0 || states(v) != "done" || v.CanApply() {
			t.Errorf("%s: %s %s", run, v.Outcome, states(v))
		}
	}
	// 다루지 않는 작업이 있으면 모두 성공한 기록도 완료가 아니다. 노드의 상태는 기록대로다.
	for run, pb := range map[string]Playbook{"l3-apply": l3, "provider-apply": prov, "l3-provider-apply": mixed} {
		for _, opt := range []EvalOptions{{}, {Commands: run == "provider-apply", Verified: []string{bc}}} {
			if v := judge(t, pb, run, false, 0, opt); v.Outcome != ApplyPartial || states(v) != "done" {
				t.Errorf("%s %+v: %s %s", run, opt, v.Outcome, states(v))
			}
		}
		rec := lab(t, run+".jsonl")
		if v := Evaluate(run, false, pb.Plays, rec, &Result{}); v.Outcome != ApplyPartial {
			t.Errorf("Evaluate %s: %s", run, v.Outcome)
		}
	}
	last := func(s string) string { // 마지막 명령을 check_mode로 건너뛴 것으로 바꾼다
		i := strings.LastIndex(s, `"status":"changed"`)
		return s[:i] + `"status":"skipped","skip":"check_mode"` + s[i+len(`"status":"changed"`):]
	}
	if v := judge(t, l3, "l3-apply", false, 0, all16, last); v.Outcome != ApplyPartial || len(v.Unverified) != 0 {
		t.Errorf("a skipped command: %s", v.Outcome)
	}
	if v := judge(t, mixed, "l3-provider-apply-nohash", false, 0, all16); v.Outcome != ApplyPartial || v.Nodes[0].State != NodeSkipped {
		t.Errorf("without the hash variable: %s %s", v.Outcome, states(v))
	}

	v := judge(t, l3, "l3-fail-place", false, 2, all16)
	var cmds []string
	for _, tv := range v.Nodes[0].Tasks {
		if tv.Kind == KindCommand {
			cmds = append(cmds, tv.Status)
		}
	}
	if v.Outcome != ApplyPartial || states(v) != "partial(task-failed)" || strings.Join(cmds, " ") != "changed not-started not-started" {
		t.Errorf("failed after pre: %s %s commands=%v", v.Outcome, states(v), cmds)
	}

	files, err := filepath.Glob(filepath.Join("testdata", "l3", "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, f := range files {
		if b := lab(t, filepath.Base(f)); strings.Contains(string(b), "lab.log") || strings.Contains(string(b), "echo") {
			t.Errorf("%s holds a command", f)
		}
	}
}

// IC-PR17 — **되돌리기 플레이북도 같은 규칙으로 판정한다.** L1 · L2 · L3 · provider 배치의 것을 모두 읽고, 작업이 없는 play는 되돌리기에서만
// 받는다. 적용 플레이북을 되돌리기로 읽지 않는다. 되돌리기에 파일을 지우는 작업과 명령이 아닌 것이 있으면 모르는 작업이다.
func TestRollbackPlaybooks(t *testing.T) {
	for name, kinds := range map[string]string{
		"l1": "", "l2": "file", "l3": "command command file command", "provider": "file file file file", "l3-provider": "command command file file command",
	} {
		pb := rollBook(t, name)
		var got []string
		for _, task := range pb.Plays[0].Tasks {
			got = append(got, task.Kind)
		}
		if pb.Malformed || len(pb.UnsupportedFor(WhyL3)) != 0 || strings.Join(got, " ") != kinds || len(pb.Providers) != 0 {
			t.Errorf("%s: malformed=%v kinds=%v unsupported=%v", name, pb.Malformed, got, pb.UnsupportedFor(WhyL3))
		}
		if !ParseRollback(lab(t, name+".apply.yml")).Malformed {
			t.Errorf("%s: an apply playbook was read as a rollback", name)
		}
	}
	if us := rollBook(t, "l3").Unsupported(); len(us) != 3 {
		t.Errorf("rollback commands need the declaration too: %v", us)
	}
	if !ParsePlaybook(lab(t, "l1.rollback.yml")).Malformed {
		t.Error("a play with no task is refused in an apply playbook")
	}
	odd := strings.Replace(string(lab(t, "l2.rollback.yml")), "state: absent", "state: directory", 1)
	if us := ParseRollback([]byte(odd)).UnsupportedFor(WhyL3, WhyProvider); len(us) != 1 || us[0].Why != WhyUnknown {
		t.Errorf("a rollback that makes a directory: %v", us)
	}

	for _, c := range []struct {
		book, run string
		check     bool
		want      Outcome
	}{
		{"l1", "l1-rb-check", true, PreviewNoChange},
		{"l1", "l1-rb", false, ApplyDone},
		{"l2", "l2-rb-check", true, PreviewReady},
		{"provider", "provider-rb-check", true, PreviewReady},
		{"l3", "l3-rb-check", true, PreviewReadyCommands},
		{"l3", "l3-rb", false, ApplyDone},
	} {
		if v := judge(t, rollBook(t, c.book), c.run, c.check, 0, EvalOptions{Commands: true}); v.Outcome != c.want {
			t.Errorf("%s: %s, want %s", c.run, v.Outcome, c.want)
		}
	}
	if v := judge(t, rollBook(t, "l3"), "l3-rb-check", true, 0, EvalOptions{}); v.Outcome != PreviewPartial {
		t.Errorf("without the declaration: %s", v.Outcome)
	}
}

// IC-PR18 — **서로 다른 provider가 같은 변수를 쓰면 지원하지 않는다.** 상류는 영숫자가 아닌 글자를 `_`로 바꾸므로 a-b와 a_b, 같은 이름의
// .so와 .jar가 겹친다. 같은 provider를 노드 둘에 놓는 것은 겹치는 것이 아니다. 이름에 템플릿이 들었거나 변수의 꼴이 다르면 막는다.
func TestProviderVariablesMustNotCollide(t *testing.T) {
	src := string(lab(t, "provider.apply.yml"))
	whys := func(s string) string {
		m := map[string]bool{}
		for _, u := range ParsePlaybook([]byte(s)).UnsupportedFor(WhyL3, WhyProvider) {
			m[u.Why] = true
		}
		var out []string
		for k := range m {
			out = append(out, k)
		}
		slices.Sort(out)
		return strings.Join(out, " ")
	}
	i := strings.Index(src, `- name: "pqcota provisioning`)
	twice := src + "\n" + strings.ReplaceAll(src[i:], "pay-db", "pay-app")
	if pb := ParsePlaybook([]byte(twice)); pb.Malformed || len(pb.Providers) != 2 || whys(twice) != "" {
		t.Errorf("the same providers on two nodes: %+v %s", pb.Providers, whys(twice))
	}
	for name, c := range map[string]struct{ s, want string }{
		"a-b and a_b":            {strings.NewReplacer(oqs, "a_b", "bcprov-jdk18on", "a-b", bc, "a_b").Replace(src), WhyProviderVar},
		".so and .jar":           {strings.NewReplacer("bcprov-jdk18on", oqs, bc, oqs).Replace(src), WhyProviderVar},
		"a template in the name": {strings.ReplaceAll(src, "oqsprovider.so", "{{ x }}.so"), WhyRewritten},
		"another expression":     {strings.Replace(src, "default(pqcota_module_src |", "default(other |", 1), WhyUnknown},
		"another condition":      {strings.Replace(src, "or pqcota_module_sha256 is defined", "or true", 1), WhyUnknown},
	} {
		if got := whys(c.s); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
