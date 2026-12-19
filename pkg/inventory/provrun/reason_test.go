// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// failure — ansible-core 2.16.3이 격리 노드에서 실제로 낸 실패 결과 하나(testdata). 비밀번호는 들어 있지 않다.
type failure struct {
	Scenario string         `json:"scenario"`
	Status   string         `json:"status"`
	Want     string         `json:"want"`
	Result   map[string]any `json:"result"`
}

func failures(t *testing.T) []failure {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "ansible-core-2.16.3-failures.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []failure
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var x failure
		if err := json.Unmarshal(sc.Bytes(), &x); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

// stubAnsible — callback이 가져오는 ansible 모듈 셋의 최소 대역. 분류는 결과 사전만 읽으므로 실제 Ansible이 없어도 같은 함수를 지난다.
var stubAnsible = map[string]string{
	"ansible/__init__.py":                  "",
	"ansible/context.py":                   "CLIARGS = {}\n",
	"ansible/plugins/__init__.py":          "",
	"ansible/plugins/callback/__init__.py": "class CallbackBase:\n    def __init__(self):\n        pass\n",
}

// driver — 실측 결과를 callback의 failed · unreachable 처리에 그대로 넣는다. 기록 파일에 쓰인 줄이 시험의 대상이다.
const driver = `
import importlib.util, json, sys
spec = importlib.util.spec_from_file_location("pqcaton_events", sys.argv[1])
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)
cb = m.CallbackModule()
class H:
    def __init__(self, n): self.n = n
    def get_name(self): return self.n
class T:
    def __init__(self, u): self._uuid = u
class R:
    def __init__(self, i, r): self._host, self._task, self._result = H("n1"), T("t%d" % i), r
for i, line in enumerate(open(sys.argv[2])):
    x = json.loads(line)
    if x["status"] == "unreachable":
        cb.v2_runner_on_unreachable(R(i, x["result"]))
    else:
        cb.v2_runner_on_failed(R(i, x["result"]))
`

// runCallback — callback에 결과를 먹이고 기록 줄(result 사건)을 돌려준다. python3가 없으면 실패한다(건너뛰지 않는다).
func runCallback(t *testing.T, results []failure) []map[string]any {
	t.Helper()
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("python3 is needed to check the callback's reasons")
	}
	dir := t.TempDir()
	for p, body := range stubAnsible {
		full := filepath.Join(dir, "lib", p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	plugin, in, events, goFile := filepath.Join(dir, CallbackName+".py"), filepath.Join(dir, "in.jsonl"), filepath.Join(dir, "events"), filepath.Join(dir, "go")
	var feed bytes.Buffer
	for _, r := range results {
		b, _ := json.Marshal(r)
		feed.Write(append(b, '\n'))
	}
	for p, b := range map[string][]byte{plugin: CallbackPlugin, in: feed.Bytes(), events: Header("R"), goFile: []byte(`{"run":"R","token":"tok"}`)} {
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(py, "-I", "-c", "import sys; sys.path.insert(0, sys.argv.pop(1)); exec(sys.argv.pop(1))", filepath.Join(dir, "lib"), driver, plugin, in)
	cmd.Env = append(os.Environ(), "PQCATON_RUN_ID=R", "PQCATON_GO="+goFile, "PQCATON_GO_TOKEN=tok", "PQCATON_EVENTS="+events)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the callback failed: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(events)
	if err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		if m["ev"] == "result" {
			lines = append(lines, m)
		}
	}
	if len(lines) != len(results) {
		t.Fatalf("%d result lines for %d results:\n%s", len(lines), len(results), raw)
	}
	return lines
}

// IC-PR9 — **실패한 까닭은 닫힌 목록의 코드 하나로만 남는다(이슈 #12).** ansible-core 2.16.3이 격리 노드에서 실제로 낸 실패 열여섯을
// callback에 넣으면 저마다 정한 코드가 나온다. sudo 비밀번호 요구와 sshpass 없음은 둘 다 Gathering Facts의 failed지만 다른 코드다.
// 결과 줄에는 정해진 칸만 있고 메시지는 없다. 이 시험은 고정된 실측 자료에 대한 분류 회귀를 검출한다. 앞으로 Ansible의 문장이
// 바뀌는 것은 잡지 못한다: 지원하는 판을 올릴 때 다시 실측해 자료를 바꾼다.
func TestCallbackReasonsFromAnsible2163(t *testing.T) {
	fs := failures(t)
	codes := map[string]bool{}
	for i, line := range runCallback(t, fs) {
		f := fs[i]
		if line["reason"] != f.Want || line["status"] != f.Status {
			t.Errorf("%s: %s/%v, want %s/%s", f.Scenario, line["status"], line["reason"], f.Status, f.Want)
		}
		keys := slices.Sorted(func(yield func(string) bool) {
			for k := range line {
				if !yield(k) {
					return
				}
			}
		})
		if !slices.Equal(keys, []string{"ev", "host", "reason", "run", "seq", "status", "task"}) {
			t.Errorf("%s: the line carries %v", f.Scenario, keys)
		}
		codes[f.Want] = true
	}
	for _, r := range Reasons {
		if r != ReasonOther && !codes[r] {
			t.Errorf("no measured result gives %s", r)
		}
	}
}

// IC-PR10 — **분류에 쓴 문장과 결과의 값은 기록 어디에도 없다(이슈 #12).** 비밀값을 메시지 · 모듈 출력 · 명령 · 변수에 넣은 실패도 코드
// 하나만 남는다. 맞는 문장이 없으면 other이고, 모듈이 노드에서 돈 칸이 있으면 module이다. 노드가 낸 출력에 정해진 문장이 들어 있어도
// 그것으로 분류하지 않는다. 모듈 결과의 msg가 접속 · 권한 문장과 같아도 module이다.
func TestCallbackKeepsNoMessage(t *testing.T) {
	const secret = "S3cret-r12-value"
	fs := []failure{
		{"custom fail", "failed", ReasonOther, map[string]any{"msg": "password is " + secret, "changed": false}},
		{"module output", "failed", ReasonModule, map[string]any{"msg": "non-zero return code", "rc": 1, "cmd": "echo " + secret,
			"stdout": secret + " Missing sudo password", "stderr": "you must install the sshpass program"}},
		{"node said it", "failed", ReasonModule, map[string]any{"msg": "MODULE FAILURE", "module_stdout": "Missing sudo password " + secret}},
		{"module msg is a known sentence", "failed", ReasonModule, map[string]any{"msg": "Missing sudo password", "rc": 1}},
		{"module msg says sshpass", "failed", ReasonModule, map[string]any{"msg": "you must install the sshpass program", "module_stderr": ""}},
		{"module msg says timeout", "failed", ReasonModule, map[string]any{"msg": "failed to execute in the expected time frame", "failed_modules": map[string]any{}}},
		{"unknown unreachable", "unreachable", ReasonOther, map[string]any{"msg": "Failed to connect: " + secret, "unreachable": true}},
	}
	lines := runCallback(t, fs)
	for i, line := range lines {
		if line["reason"] != fs[i].Want {
			t.Errorf("%s: %v, want %s", fs[i].Scenario, line["reason"], fs[i].Want)
		}
		b, _ := json.Marshal(line)
		if strings.Contains(string(b), secret) || strings.Contains(string(b), "sudo") || strings.Contains(string(b), "sshpass") {
			t.Errorf("%s: the record carries text from the result: %s", fs[i].Scenario, b)
		}
	}
}

// IC-PR11 — **기록을 읽는 쪽은 작업 · 노드의 까닭을 코드 그대로 받는다(이슈 #12).** 옛 기록(까닭 칸 없음)은 빈 값이고, 목록에 없는 값은
// other다. 성공한 작업에는 까닭이 없다. 노드의 까닭은 처음 실패한 작업의 것이다. 노드 상태와 실행의 판정은 까닭이 있든 없든 같다.
func TestRecordCarriesReasons(t *testing.T) {
	p := three()
	build := func(r1, r2 any) []byte {
		r := newRec("R", false)
		r.add("play", map[string]any{"hosts": []string{p[0].Node}})
		r.add("task", map[string]any{"task": "a", "name": GatherTask})
		r.add("start", map[string]any{"host": p[0].Node, "task": "a"})
		r.add("result", map[string]any{"host": p[0].Node, "task": "a", "status": "failed", "reason": r1})
		r.add("play", map[string]any{"hosts": []string{p[1].Node}})
		r.add("task", map[string]any{"task": "b", "name": GatherTask})
		r.add("start", map[string]any{"host": p[1].Node, "task": "b"})
		r.add("result", map[string]any{"host": p[1].Node, "task": "b", "status": "ok", "reason": r2})
		r.add("task", map[string]any{"task": "c", "name": p[1].Tasks[0].Name})
		r.add("start", map[string]any{"host": p[1].Node, "task": "c"})
		r.add("result", map[string]any{"host": p[1].Node, "task": "c", "status": "unreachable", "reason": r1})
		return r.end().bytes()
	}
	for _, c := range []struct {
		name   string
		r1, r2 any
		want   string
	}{
		{"codes", ReasonSSHPassMissing, ReasonModule, ReasonSSHPassMissing},
		{"old record", nil, nil, ""},
		{"unknown code", "cosmic-rays", nil, ReasonOther},
	} {
		v := Evaluate("R", false, p, build(c.r1, c.r2), &Result{Exit: 2})
		n0, n1 := v.Nodes[0], v.Nodes[1]
		if n0.Tasks[0].Reason != c.want || n0.Reason != c.want || n1.Tasks[1].Reason != c.want || n1.Reason != c.want {
			t.Errorf("%s: %+v %+v", c.name, n0, n1)
		}
		if n1.Tasks[0].Reason != "" {
			t.Errorf("%s: a successful task has a reason: %+v", c.name, n1.Tasks[0])
		}
		if got := states(v); got != "failed(task-failed) unreachable(unreachable) not-run" || v.Outcome != ApplyPartial || !v.RecordWhole {
			t.Errorf("%s: %s %s whole=%v", c.name, got, v.Outcome, v.RecordWhole)
		}
	}
}
