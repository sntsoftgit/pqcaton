// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

// fakeAnsible: ansible-playbook 대신 부를 스크립트. 화면(감독)이 넘긴 인자 그대로 받아 vars.json에서 자리를 읽는다.
//
//   - check.yml: 별칭(n1, n2…)마다 `sudo -n -l` 결과를 점검 자리에 쓴다. FAKE_MODE가 sudolog면 n2가 입출력 기록을 켠 정책,
//     noanswer면 n2의 답이 없다.
//   - observe.yml: run-keys.json에서 임시 키 파일의 경로를 읽어, 별칭마다 모드대로 **서명된** 결과를 쓴다(서명은 시험 바이너리의
//     -test-sign). unsigned · wrongkey(다른 ID의 키) · tamper(서명 뒤 변조)는 서명 검증을 지나지 못하는 결과를 쓴다.
//
// 받은 인자와 환경 전체, 임시 키 폴더 · 파일의 권한을 FAKE_OUT에 가리지 않은 채 남긴다(키가 환경 · 명령줄에 없는지 시험이 본다).
// 비밀번호가 든 인벤토리 줄은 **일부러 그대로 찍는다**(화면이 가리는지 본다).
const fakeAnsible = `#!/bin/sh
# orphan: 세션을 떼어 나간(가능하면) 자식을 남긴다. 시험 바이너리를 쓴다 — /bin/sleep은 macOS에서 환경이 안 보이는
# 플랫폼 바이너리라 표지로 증명되지 않는다(그 경우는 IC-U138이 따로 잰다).
orphan() {
  if command -v setsid >/dev/null; then setsid "$FAKE_HELPER" -test-sleep >/dev/null 2>&1 &
  else "$FAKE_HELPER" -test-sleep >/dev/null 2>&1 & fi
}
[ "$1" = "-i" ] && [ "$2" = "targets.yml" ] && [ "$3" = "-e" ] && [ "$4" = "@vars.json" ] || { echo "bad args: $*"; exit 9; }
book=$5; keys=""
if [ "$5" = "-e" ]; then keys=${6#@}; book=$7; fi
{ echo "BOOK=$book ARGS=$*"; env; echo "---"; } >> "$FAKE_OUT/env.txt"
aliases=$(sed -n 's/^    \(n[0-9]*\):$/\1/p' targets.yml)
if [ "$book" = "cleanup.yml" ]; then
  grep -q 'state: absent' cleanup.yml && echo "CLEANUP ran"
  if [ -n "${PQCOTA_DSN:-}" ]; then echo "CLEANUP DSN_ENV=set"; else echo "CLEANUP DSN_ENV=none"; fi
  if [ "$FAKE_CLEANUP" = "orphan" ]; then orphan; fi
  exit 0
fi
if [ "$book" = "check.yml" ]; then
  cd=$(sed -n 's/.*"check_dir":"\([^"]*\)".*/\1/p' vars.json)
  echo "CHECK ran CONFIG=$(basename "$ANSIBLE_CONFIG")"
  [ "$FAKE_MODE" = "hang-check" ] && { echo "HANGING"; sleep 300 & wait; }
  for a in $aliases; do
    if [ "$FAKE_MODE" = "noanswer" ] && [ "$a" = "n2" ]; then continue; fi
    if [ "${FAKE_ROOT:-}" = "$a" ]; then printf 'uid=0\n\n\n\n' > "$cd/$a.txt"; continue; fi
    extra=""; [ "$FAKE_MODE" = "sudolog" ] && [ "$a" = "n2" ] && extra=", log_input"
    printf 'uid=1000\n0\nMatching Defaults entries for ops on node:\n    env_reset%s\n\nUser ops may run the following commands on node:\n    (ALL) NOPASSWD: ALL\n\n' "$extra" > "$cd/$a.txt"
  done
  exit 0
fi
[ "$book" = "observe.yml" ] || { echo "bad playbook: $book"; exit 9; }
[ -n "$keys" ] && [ -f "$keys" ] || { echo "no key record"; exit 9; }
rd=$(sed -n 's/.*"results_dir":"\([^"]*\)".*/\1/p' vars.json)
win=$(sed -n 's/.*"netcap_window":\([0-9]*\).*/\1/p' vars.json)
kdir=$(sed -n 's/.*"pqcaton_key_dir": *"\([^"]*\)".*/\1/p' "$keys")
ko=$(sed -n 's/.*"openssl-collector": *"\([^"]*\)".*/\1/p' "$keys")
kn=$(sed -n 's/.*"network-collector": *"\([^"]*\)".*/\1/p' "$keys")
mode() { stat -c %a "$1" 2>/dev/null || stat -f %Lp "$1"; }
{ echo "KEYDIR=$kdir"; echo "DIRMODE=$(mode "$kdir")"; echo "OPENSSL_MODE=$(mode "$ko")"; echo "NETWORK_MODE=$(mode "$kn")"; } > "$FAKE_OUT/keys.txt"
echo "PLAY [pqcaton observation] window=$win"
echo "INI_MODE=$(mode targets.yml)"
grep 'ansible_ssh_pass' targets.yml
grep -q 'name: pqcaton observation' observe.yml && echo "PLAYBOOK=embedded"
echo "SSH_ARGS=$(sed -n 's/^ssh_args = //p' "$ANSIBLE_CONFIG") MARKED=${PQCATON_RUN:+yes}"
if [ -n "${PQCOTA_DSN:-}" ]; then echo "OBSERVE DSN_ENV=set"; else echo "OBSERVE DSN_ENV=none"; fi
if [ "$FAKE_MODE" = "escape" ]; then orphan; fi
res() { printf '{"envelope":{"collectorId":"%s","targetNodeId":"%s"}}' "$1" "$2"; }
sign() { "$FAKE_HELPER" -test-sign "$@"; }
for a in $aliases; do
  node=$(sed -n "/^    $a:\$/{n;s/.*pqcaton_node: !unsafe '\(.*\)'\$/\1/p;}" targets.yml)
  sign "$ko" openssl-collector "$node" > "$rd/$a-openssl.json"
  case "$FAKE_MODE" in
  fail) echo "fatal: [$a]: UNREACHABLE!"; exit 2 ;;
  hang) echo "HANGING"; sleep 300 & wait ;;
  badjson) echo 'ERROR: collector crashed' > "$rd/$a-openssl.json" ;;
  wrongnode) sign "$ko" openssl-collector other-node > "$rd/$a-openssl.json" ;;
  wrongcollector) sign "$kn" network-collector "$node" > "$rd/$a-openssl.json" ;;
  unsigned) [ "$a" = "n2" ] && res openssl-collector "$node" > "$rd/$a-openssl.json" ;;
  wrongkey) [ "$a" = "n2" ] && sign "$kn" openssl-collector "$node" > "$rd/$a-openssl.json" ;;
  tamper) [ "$a" = "n2" ] && sign "$ko" openssl-collector "$node" tamper > "$rd/$a-openssl.json" ;;
  esac
  [ "$FAKE_MODE" = "incomplete" ] && [ "$a" = "n2" ] && continue
  sign "$kn" network-collector "$node" > "$rd/$a-net.json"
  echo "collector note for $a" > "$(sed -n 's/.*"logs_dir":"\([^"]*\)".*/\1/p' vars.json)/$a-openssl.txt"
done
: > "$rd/n1-jca.jsonl"
echo "PLAY RECAP"
`

// oldResult: 화면이 관측을 돌리기 전부터 results/에 있던 결과(직접 넣은 것).
const oldResult = "old-openssl.json"

// runReady: 관측을 시작할 수 있게 갖춘 서버. 가짜 ansible-playbook과 Linux 수집기 폴더, 이전 결과 하나를 둔다.
func runReady(t *testing.T, mode string) *server {
	t.Helper()
	s := everyScreen(t)
	bin := t.TempDir()
	fake := filepath.Join(bin, "ansible-playbook")
	if err := os.WriteFile(fake, []byte(fakeAnsible), 0o755); err != nil {
		t.Fatal(err)
	}
	old := ansibleCommand
	ansibleCommand = fake
	t.Setenv("FAKE_MODE", mode)
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_HELPER", helper)
	s.collectors = t.TempDir()
	linux := filepath.Join(s.collectors, "linux-amd64")
	if err := os.MkdirAll(linux, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"pqcota-nodescan", "pqcota-netcap", "pqcota-jvmscan"} {
		if err := os.WriteFile(filepath.Join(linux, n), []byte("bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.results, oldResult), []byte(`{"envelope":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 가짜 수집기는 Go 바이너리가 아니라 판이 「확인 불가」다. 이 시험들은 실행 자체를 재므로 그것을 허용한다.
	// 판 점검은 collectors_test.go 가 잰다.
	s.allowUnverified = true
	// 수집기 서명 키(작업 폴더 밖)와 신뢰할 공개 키, 임시 키 자리, 가짜가 남기는 것을 받을 자리.
	s.collectorKeys, s.collectorVerify = collectorKeyDir(t, "openssl-collector", "network-collector", "jvm-collector")
	t.Setenv("FAKE_OUT", t.TempDir())
	t.Cleanup(func() {
		s.obs().Shutdown()
		ansibleCommand = old
	})
	return s
}

// waitRun: 실행이 끝나고 정리까지 마치기를 기다린다(최대 15초).
func waitRun(t *testing.T, s *server) *ui.RunStatus {
	t.Helper()
	if s.runStatus() == nil {
		t.Fatal("nothing ran")
	}
	deadline := time.Now().Add(15 * time.Second)
	for s.obs().Running() {
		if time.Now().After(deadline) {
			t.Fatal("the observation did not finish")
		}
		time.Sleep(20 * time.Millisecond)
	}
	return s.runStatus()
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

// runDir: 마지막 실행의 작업 자리.
func runDir(t *testing.T, s *server) string {
	t.Helper()
	st := s.runStatus()
	if st == nil {
		t.Fatal("nothing ran")
	}
	return filepath.Join(filepath.Dir(s.results), observerun.RunsFolder, st.ID)
}

// IC-U116 — **완전히 성공한 관측만 지금 결과가 되고, 한 번에 바뀐다.** 「관측 시작」은 소유자 전용 인벤토리(접근
// 비밀이 실린다)와 내장 플레이북을 실행 자리에 쓰고 정해진 인자로 부른다. 모든 노드의 결과가 오고 0으로 끝나면 받은
// 세대(빈 파일은 빼고)와 results/를 맞바꾼다. 이전 결과는 섞이지 않고 실행 자리의 previous/로 간다. 인벤토리는
// 지우고, 기록과 로그는 남는다. 로그에 비밀번호가 찍혀도 화면과 로그 파일에는 가려져 있다.
func TestObservationRunsAndHandsOverResults(t *testing.T) {
	s := runReady(t, "ok")
	page := get(t, s, ui.ScreenObserve+"?lang=ko").Body.String()
	if !strings.Contains(page, `action="`+ui.RunPath+`"`) {
		t.Fatalf("the observe screen has no start form:\n%s", page)
	}
	if err := os.Chmod(s.results, 0o755); err != nil {
		t.Fatal(err)
	}
	w := postForm(t, s, ui.RunPath, url.Values{"window": {"7"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("start = %d\n%s", w.Code, w.Body.String())
	}
	st := waitRun(t, s)
	if st.State != ui.RunDone || st.Received != 4 {
		t.Fatalf("state %s, received %d\n%s", st.State, st.Received, st.Log)
	}
	for _, want := range []string{"window=7", "INI_MODE=600", "PLAYBOOK=embedded", "PLAY RECAP", "ansible_ssh_pass: !unsafe '********'",
		"SSH_ARGS=-C -o ControlMaster=no -o ControlPersist=no MARKED=yes"} {
		if !strings.Contains(st.Log, want) {
			t.Errorf("the log lacks %q:\n%s", want, st.Log)
		}
	}
	dir := runDir(t, s)
	// 이전 결과가 넓은 권한이어도 상태 폴더의 검사에 걸리지 않게, 실행 자리는 상태 폴더 밖 results/ 옆이다.
	if strings.HasPrefix(dir, s.st.Dir) || filepath.Dir(filepath.Dir(dir)) != filepath.Dir(s.results) {
		t.Errorf("the run directory %s is not beside results/ or sits in the state directory", dir)
	}
	logFile := readFile(t, filepath.Join(dir, runLog))
	if strings.Contains(st.Log, "s3cret-pw") || strings.Contains(logFile, "s3cret-pw") {
		t.Error("the password shows in the log")
	}
	want := []string{currentMark, "n1-net.json", "n1-openssl.json", "n2-net.json", "n2-openssl.json"}
	if got := names(t, s.results); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("results/ = %v, want %v", got, want)
	}
	if got := names(t, filepath.Join(dir, "previous")); strings.Join(got, ",") != oldResult {
		t.Errorf("previous/ = %v, want the earlier result", got)
	}
	if got := names(t, dir); strings.Join(got, ",") != strings.Join([]string{runCheckDir, runCollectorLogs, runLog, runManifestFile, runObserveStarted, "previous", supervisorFile}, ",") {
		t.Errorf("the run directory keeps %v (the inventory must be gone)", got)
	}
	if cur := s.obs().ResultsSource(); cur == nil || cur.ID != st.ID || len(cur.Nodes) != 2 || cur.Nodes[1] != "db" {
		t.Errorf("the current mark = %+v", cur)
	}
	// 끝난 조각은 02로 가는 단추만 싣는다. 요약(받은 파일 수)은 02 대조의 「마지막 관측 실행」에 있다.
	frag := get(t, s, ui.RunPath+"?lang=ko").Body.String()
	if !strings.Contains(frag, ui.ScreenSurvey+"?lang=ko#"+ui.LastRunAnchor) || strings.Contains(frag, "every 2s") {
		t.Errorf("the finished fragment:\n%s", frag)
	}
	if page := get(t, s, ui.ScreenSurvey+"?lang=ko").Body.String(); !strings.Contains(page, "파일 4개가 지금 결과가 됐습니다") || !strings.Contains(page, `data-used="run"`) {
		t.Error("02 does not show the last run and the results it used")
	}
}

// IC-U117 — **갖출 것이 빠졌으면 시작하지 않는다.** ansible-playbook을 찾지 못하거나 수집기 폴더가 없으면 01 화면의
// 점검 목록이 무엇이 빠졌고 무엇을 하면 되는지 두 말로 적고 시작 양식을 내지 않는다. 주소로 직접 보내도 409
// (`run-not-ready`)이고 아무것도 실행하지 않는다.
func TestObservationNeedsItsTools(t *testing.T) {
	for _, c := range []struct{ lang, ansible, folder string }{
		{"ko", "이 기계에 Ansible을 설치하십시오", "작업 폴더에 collectors 폴더를 두거나"},
		{"en", "Install Ansible on this machine", "Put a collectors folder in the workspace"},
	} {
		s := runReady(t, "ok")
		ansibleCommand = "pqcaton-no-such-ansible"
		s.collectors = filepath.Join(t.TempDir(), "missing")
		page := get(t, s, ui.ScreenObserve+"?lang="+c.lang).Body.String()
		for _, want := range []string{c.ansible, c.folder} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the checklist does not say %q", c.lang, want)
			}
		}
		if strings.Contains(page, `action="`+ui.RunPath+`"`) {
			t.Errorf("%s: a start form is shown although tools are missing", c.lang)
		}
		w := postFormLang(t, s, ui.RunPath, c.lang, url.Values{})
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), ui.RefusedRunNotReady) {
			t.Errorf("%s: start = %d, want 409 %s", c.lang, w.Code, ui.RefusedRunNotReady)
		}
		if s.runStatus() != nil {
			t.Errorf("%s: something ran", c.lang)
		}
	}
}

// IC-U118 — **관측은 한 번에 하나이고, 멈춘 관측은 지금 결과를 건드리지 않는다.** 돌고 있는 동안 다시 시작하면
// 409(`run-busy`)다. 「중지」는 프로세스 묶음을 끝내고, 그때까지 받은 것은 실행 자리의 partial/로 격리한다.
// results/는 그대로다. 노드에 남았을 스테이징 폴더는 정리 플레이북으로 한 번 더 지운다. 관측 구간이 범위 밖이면 400이다.
func TestObservationRunsOnceAndStops(t *testing.T) {
	s := runReady(t, "hang")
	if w := postForm(t, s, ui.RunPath, url.Values{"window": {"4"}}); w.Code != http.StatusBadRequest {
		t.Errorf("window 4 = %d, want 400", w.Code)
	}
	if w := postForm(t, s, ui.RunPath, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("start = %d", w.Code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.runStatus().Log, "HANGING") {
		if time.Now().After(deadline) {
			t.Fatalf("the fake never started:\n%s", s.runStatus().Log)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if frag := get(t, s, ui.RunPath).Body.String(); !strings.Contains(frag, "every 2s") || !strings.Contains(frag, ui.RunStopPath) {
		t.Errorf("the running fragment does not poll or offer a stop:\n%s", frag)
	}
	if w := postForm(t, s, ui.RunPath, url.Values{}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), ui.RefusedRunBusy) {
		t.Errorf("second start = %d, want 409 %s", w.Code, ui.RefusedRunBusy)
	}
	if w := postForm(t, s, ui.RunStopPath, url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("stop = %d", w.Code)
	}
	st := waitRun(t, s)
	if st.State != ui.RunStopped || st.Received != 1 {
		t.Errorf("after stop: state %s, received %d\n%s", st.State, st.Received, st.Log)
	}
	if got := names(t, s.results); strings.Join(got, ",") != oldResult {
		t.Errorf("a stopped run changed results/: %v", got)
	}
	if got := names(t, filepath.Join(runDir(t, s), "partial")); strings.Join(got, ",") != "n1-openssl.json" {
		t.Errorf("partial/ = %v", got)
	}
	if !strings.Contains(st.Log, "CLEANUP ran") {
		t.Errorf("a stopped run did not clean the nodes:\n%s", st.Log)
	}
}

// IC-U119 — **실패하거나 빠진 노드가 있는 관측은 지금 결과가 되지 않는다.** ansible-playbook이 0이 아닌 코드로
// 끝나면 「실패」이고 종료 코드와 로그가 보인다. 0으로 끝났어도 어느 노드의 결과가 빠졌으면 「불완전」이고 빠진 노드와
// 무엇이 빠졌는지가 보인다. 두 경우 모두 results/는 그대로이고 받은 것은 partial/로 격리하며 인벤토리는 지운다.
func TestFailedObservationLeavesResultsAlone(t *testing.T) {
	for _, c := range []struct {
		mode  string
		state ui.RunState
		frag  string
	}{
		{"fail", ui.RunFailed, "종료 코드 2"},
		{"incomplete", ui.RunIncomplete, "db (net)"},
	} {
		s := runReady(t, c.mode)
		if w := postForm(t, s, ui.RunPath, url.Values{}); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: start = %d", c.mode, w.Code)
		}
		st := waitRun(t, s)
		if st.State != c.state {
			t.Errorf("%s: state %s\n%s", c.mode, st.State, st.Log)
		}
		if frag := get(t, s, ui.RunPath+"?lang=ko").Body.String(); !strings.Contains(frag, c.frag) || strings.Contains(frag, ui.ScreenSurvey) {
			t.Errorf("%s: the fragment does not show %q or still points at reconciliation:\n%s", c.mode, c.frag, frag)
		}
		if got := names(t, s.results); strings.Join(got, ",") != oldResult {
			t.Errorf("%s: results/ changed: %v", c.mode, got)
		}
		dir := runDir(t, s)
		if _, err := os.Stat(filepath.Join(dir, runInventory)); err == nil {
			t.Errorf("%s: the inventory was left", c.mode)
		}
		if !isDir(filepath.Join(dir, "partial")) {
			t.Errorf("%s: nothing was kept for diagnosis", c.mode)
		}
		if !strings.Contains(st.Log, "CLEANUP ran") {
			t.Errorf("%s: the nodes were not cleaned", c.mode)
		}
	}
}

// IC-U289 — **접근 정보의 값은 값으로만 남는다(화면 쪽).** 노드 ID에 탭 · 줄 · 문단 구분자를 넣은 저장은 422이고 파일은 그대로다.
// 손으로 고친 파일에 줄바꿈이 든 노드 ID가 있으면 관측 시작은 409다(시작 전 점검이 막는다). 인벤토리를 만드는 규칙은
// pkg/inventory/observerun이 잰다(공개 케이스 표).
func TestHostValuesStayValues(t *testing.T) {
	s := runReady(t, "ok")
	before := readFile(t, s.hosts)
	for _, id := range []string{"web\tx", "web\u2028x", "web\u2029x"} {
		w := postForm(t, s, ui.HostsSavePath, withRev(url.Values{"host.id.0": {id}, "host.ip.0": {"10.0.0.2"}}, s.revFor(ui.ScreenObserve)))
		if w.Code != http.StatusUnprocessableEntity || readFile(t, s.hosts) != before {
			t.Errorf("%q in a node ID: %d, file changed %v", id, w.Code, readFile(t, s.hosts) != before)
		}
	}
	if err := os.WriteFile(s.hosts, []byte("node_id,ip\n\"we\nb\",10.0.0.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := postForm(t, s, ui.RunPath, url.Values{}); w.Code != http.StatusConflict {
		t.Errorf("a hand-edited line break: start = %d, want 409", w.Code)
	}
}

// IC-U290 — **화면이 비정상으로 끝나 남은 실행은 다음 시작이 마무리하고, 01이 그것을 「중단됨」으로 보인다.** 실행부의
// 정리(인벤토리 삭제 · partial/ 격리 · 기록)는 pkg/inventory/observerun이 잰다(공개 케이스 표).
func TestRecoveredRunShowsAsInterrupted(t *testing.T) {
	s := runReady(t, "ok")
	id := "20261029T000000-000000000000"
	crashed := filepath.Join(filepath.Dir(s.results), observerun.RunsFolder, id)
	if err := os.MkdirAll(filepath.Join(crashed, "next"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(crashed, "manifest.json"), []byte(`{"id":"`+id+`","state":"running","started":"2099-01-01T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.obs().Recover()
	page := get(t, s, ui.ScreenObserve+"?lang=ko").Body.String()
	if !strings.Contains(page, "지난 관측은 화면이 도중에 끝나 중단됐습니다") {
		t.Errorf("the observe screen does not say the last run was interrupted")
	}
}
