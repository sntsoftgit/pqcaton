// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package observerun

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
)

// IC-U123 — **접근 정보의 값은 인벤토리의 문법이 되지 않는다.** 노드 ID가 `cmdb://web-1`처럼 기호를 담고, 이름 ·
// 계정 · 키 경로에 공백 · 작은따옴표 · `{{ }}`가 있어도 인벤토리의 호스트 이름은 별칭(n1)이고, 값은 모두 !unsafe
// 문자열(작은따옴표는 겹쳐 적는다)이라 한 줄을 벗어나거나 템플릿으로 풀리지 않는다. 줄바꿈 · 탭 · YAML이 줄바꿈으로
// 읽는 U+0085 · U+2028 · U+2029는 노드 ID · 계정 · 키 경로 · 비밀번호 어디에 있어도 인벤토리가 되지 않고, 화면이 저장하지
// 않으며(422), 손으로 넣은 파일이면 실행 전 점검이 막는다.
func TestHostValuesStayValues(t *testing.T) {
	hosts := []inventory.Host{{NodeID: "cmdb://web-1", Name: "x ansible_become_pass=y", IP: "10.0.0.2", Port: 22,
		SSHUser: "o'neil", SSHKey: "/k/{{ lookup('pipe','id') }}", SSHPass: "p w", OS: inventory.OSLinux, Conn: inventory.ConnSSH}}
	slots, b, err := renderTargets(hosts)
	if err != nil {
		t.Fatal(err)
	}
	inv := string(b)
	for _, want := range []string{
		"\n    n1:\n",
		"      pqcaton_node: !unsafe 'cmdb://web-1'\n",
		"      ansible_user: !unsafe 'o''neil'\n",
		"      ansible_ssh_private_key_file: !unsafe '/k/{{ lookup(''pipe'',''id'') }}'\n",
		"      ansible_ssh_pass: !unsafe 'p w'\n",
	} {
		if !strings.Contains(inv, want) {
			t.Errorf("the inventory lacks %q:\n%s", want, inv)
		}
	}
	if strings.Contains(inv, "ansible_become_pass") || len(slots) != 1 || slots[0].Alias != "n1" || slots[0].Node != "cmdb://web-1" {
		t.Errorf("slots %+v, inventory:\n%s", slots, inv)
	}
	for _, h := range []inventory.Host{
		{NodeID: "web\nevil ansible_host=1.2.3.4", IP: "10.0.0.2", Port: 22},
		{NodeID: "web\u2028evil: x", IP: "10.0.0.2", Port: 22},
		{NodeID: "web", IP: "10.0.0.2", Port: 22, SSHUser: "a\u2029b"},
		{NodeID: "web", IP: "10.0.0.2", Port: 22, SSHKey: "/k\u0085x"},
		{NodeID: "web", IP: "10.0.0.2", Port: 22, SSHPass: "p\u2028w"},
	} {
		if _, _, err := renderTargets([]inventory.Host{h}); err == nil {
			t.Errorf("a line separator in %+v became an inventory", h)
		}
	}

	// 실행 직전에 다시 읽은 접근 정보에 손으로 넣은 줄바꿈이 있으면 인벤토리를 쓰지 않고 어느 노드에도 접속하지 않는다. 그 실행은
	// 실행 자리를 만들기 전에 멈춰 기록을 남기지 못하므로 「회수 필요」로 보이고 다음 시작의 복구까지 새 관측을 받지 않는다(화면 안에
	// 있던 때와 같다. 화면은 시작 전 점검에서 이 파일을 먼저 막는다).
	s := runReady(t, "ok")
	if err := os.WriteFile(s.hosts, []byte("node_id,ip\n\"we\nb\",10.0.0.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st := startAndWait(t, s.Runner)
	if st.State == StateDone || !strings.Contains(st.Log, "cannot be printed") || strings.Contains(fakeOut(t, "env.txt"), "BOOK=") {
		t.Errorf("a hand-edited line break: %s\n%s", st.State, st.Log)
	}
}

// IC-U124 — **화면이 끝나면 관측도 끝나고, 비밀이 남지 않는다.** 서버가 끝날 때 돌던 관측을 멈추고 정리가 끝나기를
// 기다린다(인벤토리가 지워진 뒤에 돌아온다). 서버가 비정상으로 끝나 실행 자리가 남았으면, 다음 시작이 인벤토리를
// 지우고 받던 것을 partial/로 옮기고 「중단됨」으로 적으며, 01 화면이 그것을 보인다.
func TestShutdownAndRestartCleanUp(t *testing.T) {
	s := runReady(t, "hang")
	if err := s.Start(DefaultWindow); err != nil {
		t.Fatalf("start = %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.Status().Log, "HANGING") {
		if time.Now().After(deadline) {
			t.Fatal("the fake never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	dir := runDir(t, s.Runner)
	s.Shutdown()
	if _, err := os.Stat(filepath.Join(dir, runInventory)); err == nil {
		t.Error("shutdown returned before the inventory was removed")
	}
	if st := s.Status(); st.State != StateStopped {
		t.Errorf("after shutdown: %s", st.State)
	}

	// 비정상 종료가 남긴 자리.
	crashed := filepath.Join(s.runsDir(), "20261029T000000-000000000000")
	if err := os.MkdirAll(filepath.Join(crashed, "next"), 0o700); err != nil {
		t.Fatal(err)
	}
	m := runManifest{ID: "20261029T000000-000000000000", State: StateRunning, Started: time.Now().Add(time.Hour)}
	if err := writeManifest(crashed, m); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{runInventory: "ansible_ssh_pass: !unsafe 's3cret-pw'\n", "next/n1-openssl.json": "{}"} {
		if err := os.WriteFile(filepath.Join(crashed, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.Recover()
	if _, err := os.Stat(filepath.Join(crashed, runInventory)); err == nil {
		t.Error("the leftover inventory was not removed")
	}
	if !isFile(filepath.Join(crashed, "partial", "n1-openssl.json")) {
		t.Error("what arrived before the crash was not kept in partial/")
	}
	if st := s.Status(); st == nil || st.State != StateInterrupted {
		t.Errorf("the last run is not reported as interrupted: %+v", st)
	}
	if got := names(t, s.results); strings.Join(got, ",") != oldResult {
		t.Errorf("recovery changed results/: %v", got)
	}
}

// dirswap가 이 플랫폼에서 실제로 맞바꾸는지(Linux renameat2 · macOS renamex_np).
func TestDirSwapExchanges(t *testing.T) {
	d := t.TempDir()
	a, b := filepath.Join(d, "a"), filepath.Join(d, "b")
	for p, body := range map[string]string{a: "A", b: "B"} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "f"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := dirswap(a, b); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(a, "f")); !bytes.Equal(got, []byte("B")) {
		t.Errorf("a/f = %q after the swap", got)
	}
}

// IC-U127 — **결과는 내용까지 맞아야 지금 결과가 된다.** 받은 파일을 모두 상류 디코더로 읽어, 깨진 JSON(수집기 오류
// 문구) · 다른 노드의 결과 · 파일 종류와 다른 수집기의 결과가 하나라도 있으면 「불완전」이고, 어느 노드의 어느 결과가
// 왜 맞지 않는지가 보이며, results/는 그대로이고 받은 것은 partial/로 간다.
func TestResultsMustCheckOut(t *testing.T) {
	for _, c := range []struct{ mode, why string }{
		{"badjson", "web (openssl): not a collection result"},
		{"wrongnode", `web (openssl): for node "other-node", not this node`},
		{"wrongcollector", `web (openssl): from "network-collector", not openssl-collector`},
	} {
		s := runReady(t, c.mode)
		if err := s.Start(DefaultWindow); err != nil {
			t.Fatalf("%s: start = %v", c.mode, err)
		}
		st := waitRun(t, s.Runner)
		if st.State != StateIncomplete || !strings.Contains(strings.Join(st.Missing, "\n"), c.why) {
			t.Errorf("%s: state %s, missing %v", c.mode, st.State, st.Missing)
		}
		if got := names(t, s.results); strings.Join(got, ",") != oldResult {
			t.Errorf("%s: results/ changed: %v", c.mode, got)
		}
		if !isDir(filepath.Join(runDir(t, s.Runner), "partial")) {
			t.Errorf("%s: nothing kept for diagnosis", c.mode)
		}
	}
}

// IC-U128 — **결과를 맞바꾼 순간이 커밋이다.** 맞바꾸기가 실패하면 지금 결과는 그대로이고 받은 것은 partial/로 간다.
// 맞바꾼 뒤 이전 결과를 previous/로 옮기지 못해도 실행은 성공이고 새 결과가 지금 결과이며, 이전 결과의 보관만 「정리
// 필요」로 남아 다음 시작이 마친다. 맞바꾼 직후 화면이 끊긴 자리도 다음 시작이 results/의 기록으로 알아보고 마친다.
func TestSwapIsTheCommitPoint(t *testing.T) {
	t.Run("swap fails", func(t *testing.T) {
		s := runReady(t, "ok")
		old := swapDirs
		swapDirs = func(string, string) error { return errors.New("injected") }
		t.Cleanup(func() { swapDirs = old })
		_ = s.Start(DefaultWindow)
		st := waitRun(t, s.Runner)
		if st.State != StateFailed || strings.Join(names(t, s.results), ",") != oldResult {
			t.Errorf("state %s, results %v", st.State, names(t, s.results))
		}
		if !isFile(filepath.Join(runDir(t, s.Runner), "partial", "n1-openssl.json")) {
			t.Error("the new results were not kept in partial/")
		}
	})
	t.Run("keeping the earlier results fails", func(t *testing.T) {
		s := runReady(t, "ok")
		old := keepPrevious
		keepPrevious = func(string) error { return errors.New("injected") }
		_ = s.Start(DefaultWindow)
		st := waitRun(t, s.Runner)
		keepPrevious = old
		if st.State != StateDone || s.resultsManifest() == nil || s.resultsManifest().ID != st.ID {
			t.Fatalf("state %s, current %+v", st.State, s.resultsManifest())
		}
		dir := runDir(t, s.Runner)
		if !isFile(filepath.Join(dir, "next", oldResult)) || isDir(filepath.Join(dir, "partial")) {
			t.Error("the earlier results were misfiled")
		}
		s.Recover()
		if !isFile(filepath.Join(dir, "previous", oldResult)) {
			t.Error("the next start did not finish keeping the earlier results")
		}
	})
	t.Run("stopped right after the swap", func(t *testing.T) {
		s := runReady(t, "ok")
		id := "20261029T000000-aaaaaaaaaaaa"
		dir := filepath.Join(s.runsDir(), id)
		next := filepath.Join(dir, "next")
		if err := os.MkdirAll(next, 0o700); err != nil {
			t.Fatal(err)
		}
		m := runManifest{ID: id, State: StateRunning, Started: time.Now(), Swapping: true,
			Nodes: []runSlot{{Alias: "n1", Node: "web"}}}
		mark := m
		mark.State = StateDone
		if err := writeManifestAs(filepath.Join(next, currentMark), mark); err != nil {
			t.Fatal(err)
		}
		if err := writeManifest(dir, m); err != nil {
			t.Fatal(err)
		}
		if err := dirswap(next, s.results); err != nil {
			t.Fatal(err)
		}
		s.Recover()
		if st := s.Status(); st.State != StateDone {
			t.Errorf("state after recovery = %s", st.State)
		}
		if !isFile(filepath.Join(dir, "previous", oldResult)) || s.resultsManifest().ID != id {
			t.Error("the swap was not finished as committed")
		}
	})
}

// IC-U129 — **화면이 비정상으로 끝나도 다음 시작이 남은 실행을 끝낸다.** 감독이 살아 있으면(기록의 PID와 시작 시각이
// 같으면) 마무리하기를 기다리고, 너무 오래 걸리면 끝낸다. 시작 시각이 다르면(PID가 다른 프로세스에 다시 쓰였으면)
// 건드리지 않는다. 그 뒤 이 실행의 표지를 가진 프로세스(감독이 죽어 남은 Ansible과 그 자식)를 모두 끝내고, 남은
// 인벤토리로 노드 정리를 돌리고, 인벤토리를 지우고, partial/로 옮기고, 「중단됨」으로 적는다. 노드에 닿지 못했으면 01
// 화면이 남았을 스테이징 폴더를 실행 ID와 함께 적는다.
func TestRestartReapsAnOrphanedRun(t *testing.T) {
	s := runReady(t, "ok")
	old := supervisorWait
	supervisorWait = 300 * time.Millisecond
	t.Cleanup(func() { supervisorWait = old })
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	spawn := func(env ...string) *exec.Cmd {
		cmd := exec.Command(exe, "-test-sleep")
		cmd.Env = append(os.Environ(), env...)
		ownGroup(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { kill(cmd); _ = cmd.Wait() })
		return cmd
	}
	orphan := func(id string, sup *exec.Cmd, start string, inventory bool) string {
		dir := filepath.Join(s.runsDir(), id)
		if err := os.MkdirAll(filepath.Join(dir, "next"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := writeManifest(dir, runManifest{ID: id, State: StateRunning, Started: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if sup != nil {
			if err := writeDurable(filepath.Join(dir, supervisorFile), supervisorRecord{PID: sup.Process.Pid, PGID: sup.Process.Pid, Start: start}); err != nil {
				t.Fatal(err)
			}
		}
		if inventory {
			for name, body := range map[string]string{runInventory: "targets:\n", "vars.json": `{"run_id":"` + id + `"}`} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		return dir
	}
	gone := func(cmd *exec.Cmd) bool {
		_, err := procStart(cmd.Process.Pid)
		return err != nil
	}

	id := "20261029T000001-bbbbbbbbbbbb"
	sup := spawn()
	supStart, err := procStart(sup.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	ansible := spawn(runMarker(id))    // 감독이 남긴 Ansible
	stray := spawn(runMarker("other")) // 다른 실행의 프로세스
	dir := orphan(id, sup, supStart, true)
	reused := spawn()
	orphan("20261029T000000-cccccccccccc", reused, "not-its-start", false)

	s.Recover()
	if !gone(sup) || !gone(ansible) {
		t.Errorf("after recovery: supervisor gone %v, marked process gone %v", gone(sup), gone(ansible))
	}
	if gone(reused) || gone(stray) {
		t.Error("a process that was not this run's was signalled")
	}
	m := readManifest(dir, "")
	if m.State != StateInterrupted || m.NodeCleanup != "done" || isFile(filepath.Join(dir, runInventory)) || !isDir(filepath.Join(dir, "partial")) {
		t.Errorf("after recovery: %+v, inventory left %v", m, isFile(filepath.Join(dir, runInventory)))
	}
	if !strings.Contains(readFile(t, filepath.Join(dir, runLog)), "CLEANUP ran") {
		t.Error("the nodes were not cleaned with the leftover inventory")
	}
	if !strings.Contains(readFile(t, filepath.Join(dir, runLog)), fmt.Sprintf("stopping processes [%d]", ansible.Process.Pid)) {
		t.Error("the log does not name the processes recovery stopped")
	}

	orphan("20261029T000002-dddddddddddd", nil, "", false)
	s.Recover()
	if st := s.Status(); st == nil || st.ID != "20261029T000002-dddddddddddd" || st.NodeCleanup != "failed" ||
		stagingPaths(st.ID) != "/tmp/pqcaton-observe-20261029T000002-dddddddddddd" {
		t.Errorf("the last run does not say the nodes may keep its staging folder: %+v", st)
	}
}

// IC-U131 — **화면이 사라지면 감독이 마무리한다.** 감독은 자기를 기록한 뒤에야 Ansible을 띄우고, 화면과 이은 표준 입력이
// 닫히면(화면이 어떻게 끝나든) Ansible과 이 실행의 표지를 가진 프로세스를 모두 끝내고, 노드를 정리하고, 인벤토리를
// 지우고, 받던 것을 partial/로 옮기고, 「중단됨」으로 적은 뒤 끝난다. 다음 시작을 기다리지 않는다.
func TestSupervisorFinishesWhenTheScreenGoes(t *testing.T) {
	s := runReady(t, "hang")
	if err := s.Start(DefaultWindow); err != nil {
		t.Fatalf("start = %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.Status().Log, "HANGING") {
		if time.Now().After(deadline) {
			t.Fatalf("the fake never started:\n%s", s.Status().Log)
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.mu.Lock()
	j := s.job
	j.detached = true
	rec := readSupervisor(j.dir)
	s.mu.Unlock()
	if rec == nil || rec.PID != j.cmd.Process.Pid || rec.Start == "" {
		t.Fatalf("the supervisor did not record itself before starting Ansible: %+v", rec)
	}
	_ = j.stdin.Close() // 화면이 사라졌다
	select {
	case <-j.done:
	case <-time.After(40 * time.Second):
		t.Fatal("the supervisor did not finish")
	}
	m := readManifest(j.dir, "")
	if m.State != StateInterrupted || m.NodeCleanup != "done" || isFile(filepath.Join(j.dir, runInventory)) || !isDir(filepath.Join(j.dir, "partial")) {
		t.Errorf("after the screen went: %+v, inventory left %v", m, isFile(filepath.Join(j.dir, runInventory)))
	}
	if left, _ := markedProcs(runMark{Marker: runMarker(m.ID)}); len(left) > 0 {
		t.Errorf("processes of the run are left: %v", left)
	}
	if got := names(t, s.results); strings.Join(got, ",") != oldResult {
		t.Errorf("results/ changed: %v", got)
	}
}

// IC-U132 — **끝내지 못한 프로세스가 있으면 아무것도 지우거나 옮기지 않는다.** 회수가 이 실행의 프로세스를 끝내지 못하면
// 노드 정리를 겹쳐 돌리지 않고, 인벤토리를 지우지 않고, 받던 것을 옮기지 않고, 「회수 필요」로 적는다. 01 화면은 그 PID와
// 스테이징 폴더를 보이고, 새 관측은 409(`run-not-ready`)로 시작하지 않는다. 프로세스가 사라진 뒤 다시 시작하면 남은 것을 회수한다.
func TestStuckRunIsLeftAlone(t *testing.T) {
	s := runReady(t, "ok")
	old := reapMarked
	reapMarked = func(runMark, time.Duration) ([]markedProc, error) { return []markedProc{{PID: 4242, Start: "1"}}, nil }
	id := "20261029T000003-eeeeeeeeeeee"
	dir := filepath.Join(s.runsDir(), id)
	if err := os.MkdirAll(filepath.Join(dir, "next"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeManifest(dir, runManifest{ID: id, State: StateRunning, Started: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runInventory), []byte("targets:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.Recover()
	m := readManifest(dir, "")
	if m.State != StateStuck || !isFile(filepath.Join(dir, runInventory)) || !isDir(filepath.Join(dir, "next")) ||
		strings.Contains(readFile(t, filepath.Join(dir, runLog)), "CLEANUP ran") {
		t.Errorf("a stuck run was touched: %+v", m)
	}
	if stuck, procs := s.Stuck(); len(stuck) != 1 || !strings.Contains(stuck[0], "4242") || len(procs) != 1 || procs[0].PID != 4242 {
		t.Errorf("the stuck run is not listed with its process: %v %v", stuck, procs)
	}
	if err := s.Start(DefaultWindow); err == nil {
		t.Errorf("start with a stuck run = %v, want 409", err)
	}
	reapMarked = old
	s.Recover()
	if m := readManifest(dir, ""); m.State != StateInterrupted || isFile(filepath.Join(dir, runInventory)) {
		t.Errorf("after the processes went: %+v", m)
	}
}

// IC-U133 — **관측이 끝나면 그 실행의 프로세스가 하나도 남지 않는다.** 화면이 띄운 관측은 SSH 연결 공유를 쓰지 않고
// (`ControlMaster=no`), Ansible과 그 자식은 실행 표지를 물려받는다. 세션을 떼어 나간 자식이 있어도 감독이 표지로 찾아
// 끝내므로, 정상 종료와 중지 뒤에 표지를 가진 프로세스가 없다.
func TestNothingOfTheRunIsLeft(t *testing.T) {
	for _, stop := range []bool{false, true} {
		s := runReady(t, "escape")
		if err := s.Start(DefaultWindow); err != nil {
			t.Fatalf("start = %v", err)
		}
		if stop {
			s.Stop()
		}
		st := waitRun(t, s.Runner)
		if left, _ := markedProcs(runMark{Marker: runMarker(st.ID)}); len(left) > 0 {
			t.Errorf("stop=%v: processes of the run are left: %v", stop, left)
		}
	}
}

// IC-U134 — **프로세스를 확인하지 못한 것은 「남은 것 없음」이 아니다.** 프로세스 목록이나 이 사용자 프로세스의 환경을
// 읽지 못하면 회수는 실패다. 관측을 마칠 때든 다시 시작할 때든 노드 정리 · 인벤토리 삭제 · 결과 이동을 하지 않고 「회수
// 필요」로 닫으며, 화면이 그 까닭을 보이고 새 관측을 시작하지 않는다.
func TestUnknownProcessesAreNotNone(t *testing.T) {
	failing := func(runMark) ([]markedProc, error) { return nil, errors.New("injected: cannot list processes") }
	t.Run("finishing a run", func(t *testing.T) {
		s := runReady(t, "fail")
		old := findMarked
		findMarked = failing
		t.Cleanup(func() { findMarked = old })
		_ = s.Start(DefaultWindow)
		st := waitRun(t, s.Runner)
		dir := runDir(t, s.Runner)
		if st.State != StateStuck || !strings.Contains(st.StuckWhy, "could not inspect") || !isFile(filepath.Join(dir, runInventory)) ||
			strings.Contains(st.Log, "CLEANUP ran") {
			t.Errorf("state %s, why %q, inventory kept %v", st.State, st.StuckWhy, isFile(filepath.Join(dir, runInventory)))
		}
		if err := s.Start(DefaultWindow); err == nil {
			t.Errorf("start after an unknown state = %v, want 409", err)
		}
	})
	t.Run("restarting", func(t *testing.T) {
		s := runReady(t, "ok")
		old := findMarked
		findMarked = failing
		t.Cleanup(func() { findMarked = old })
		id := "20261029T000004-ffffffffffff"
		dir := filepath.Join(s.runsDir(), id)
		if err := os.MkdirAll(filepath.Join(dir, "next"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := writeManifest(dir, runManifest{ID: id, State: StateRunning, Started: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, runInventory), []byte("targets:\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		s.Recover()
		if m := readManifest(dir, ""); m.State != StateStuck || !isFile(filepath.Join(dir, runInventory)) || !isDir(filepath.Join(dir, "next")) {
			t.Errorf("an unknown state was treated as none: %+v", m)
		}
		if stuck, _ := s.Stuck(); len(stuck) != 1 || !strings.Contains(stuck[0], "could not inspect") {
			t.Errorf("the reason does not say the processes could not be inspected: %v", stuck)
		}
	})
}

// IC-U135 — **노드 정리가 남긴 자식도 회수한다.** 정리용 Ansible도 실행 표지를 물려받는다. 정리 플레이북이 세션을 떼어 나간
// 자식을 남기고 0으로 끝나도, 끝난 뒤 그 표지로 찾아 끝낸 다음에야 인벤토리를 지운다. 끝내지 못하면 인벤토리를 지우지
// 않고 「회수 필요」로 닫는다.
func TestCleanupOrphansAreReaped(t *testing.T) {
	t.Setenv("FAKE_CLEANUP", "orphan")
	s := runReady(t, "fail")
	_ = s.Start(DefaultWindow)
	st := waitRun(t, s.Runner)
	if st.State != StateFailed || st.NodeCleanup != "done" || isFile(filepath.Join(runDir(t, s.Runner), runInventory)) {
		t.Errorf("state %s, cleanup %s, inventory left %v", st.State, st.NodeCleanup, isFile(filepath.Join(runDir(t, s.Runner), runInventory)))
	}
	if left, err := markedProcs(runMark{Marker: runMarker(st.ID)}); err != nil || len(left) > 0 {
		t.Errorf("the cleanup left %v (%v)", left, err)
	}

	s = runReady(t, "fail")
	old := reapMarked
	calls := 0
	reapMarked = func(m runMark, d time.Duration) ([]markedProc, error) {
		if calls++; calls >= 2 { // 관측 회수는 지나고, 정리 뒤의 회수가 실패한다
			return []markedProc{{PID: 4343, Start: "1"}}, nil
		}
		return old(m, d)
	}
	t.Cleanup(func() { reapMarked = old })
	_ = s.Start(DefaultWindow)
	st = waitRun(t, s.Runner)
	// 이 부분은 회수가 실패한 것으로 꾸며 정리의 고아를 일부러 남긴다. 시험이 끝나면 진짜로 거둔다.
	t.Cleanup(func() { _, _ = killMarked(runMark{Marker: runMarker(st.ID)}, time.Second) })
	if st.State != StateStuck || !isFile(filepath.Join(runDir(t, s.Runner), runInventory)) {
		t.Errorf("after an unreaped cleanup: state %s, inventory kept %v", st.State, isFile(filepath.Join(runDir(t, s.Runner), runInventory)))
	}
}

// IC-U136 — **찾은 뒤 PID가 다른 프로세스에 다시 쓰였으면 신호를 보내지 않는다.** 표지 프로세스는 찾을 때의 시작 시각과
// 함께 잡아 두고, 신호를 보내기 직전에 같은 프로세스인지 다시 본다(Linux는 pidfd를 연 뒤에 본다). 시작 시각이 다른 살아
// 있는 프로세스는 끝내지 않는다.
func TestSignalsGoOnlyToTheProcessFound(t *testing.T) {
	cmd := exec.Command("sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	other := markedProc{PID: cmd.Process.Pid, Start: "not-its-start"}
	if err := signalProc(other, true); err != nil {
		t.Fatal(err)
	}
	old := findMarked
	n := 0
	findMarked = func(runMark) ([]markedProc, error) {
		if n++; n == 1 {
			return []markedProc{other}, nil
		}
		return nil, nil
	}
	t.Cleanup(func() { findMarked = old })
	if _, err := killMarked(runMark{Marker: "PQCATON_RUN=x"}, time.Second); err != nil {
		t.Fatal(err)
	}
	// 신호는 비동기로 닿는다. 보냈다면 죽을 만큼 기다린 뒤에 본다.
	time.Sleep(300 * time.Millisecond)
	if _, err := procStart(cmd.Process.Pid); err != nil {
		t.Error("a process whose PID was reused was signalled")
	}
	start, _ := procStart(cmd.Process.Pid)
	if err := signalProc(markedProc{PID: cmd.Process.Pid, Start: start}, true); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if cmd.ProcessState == nil || cmd.ProcessState.Success() {
		t.Error("the process that was found was not signalled")
	}
}
