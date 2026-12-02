// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 01 관측: 화면 쪽. 노드에서 하는 일(인벤토리 · Ansible · 감독 · 회수 · 결과 확인과 교체 · 복구)은 공개 패키지
// pkg/inventory/observerun이 하고, 여기서는 그것을 부를 준비(작업 폴더 · 키 자리 · 선언 대조)와 시작 전 점검의 표시, 상태를
// 화면 형식으로 옮기는 일만 한다.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

// ansibleCommand: 부를 ansible-playbook. 시험이 가짜로 바꿔 낀다(04 적용도 이것을 쓴다).
var ansibleCommand = "ansible-playbook"

// supervisorExe: 감독 · 적재 프로세스로 다시 띄울 바이너리(지금 도는 이것). 시험이 바꾼다.
var supervisorExe = os.Executable

// obs: 이 화면의 관측 실행부. 처음 쓸 때 만든다(그때의 작업 폴더 자리로).
func (s *server) obs() *observerun.Runner {
	s.runOnce.Do(func() {
		s.run = observerun.New(observerun.Config{
			ResultsDir: s.results, Collectors: s.collectors,
			CollectorKeys: s.collectorKeys, CollectorVerify: s.collectorVerify, KeyHome: s.keyHome(),
			LoadHosts: s.loadHosts,
			CheckHosts: func(hosts []inventory.Host) error {
				if orphans, err := s.hostsDeclared(hosts); err != nil {
					return fmt.Errorf("%w (%s)", err, ui.OrphanDetail(orphans))
				}
				return nil
			},
			Ansible: func() string { return ansibleCommand },
			Exe:     func() (string, error) { return supervisorExe() },
			Env:     childEnv,
			OnStart: func(id string) { logAllowed(s.stderr, "observation "+id, s.preflight()) },
			Log:     os.Stderr,
		})
	})
	return s.run
}

// runStatus: 실행부의 상태를 화면 형식으로.
func (s *server) runStatus() *ui.RunStatus {
	if s.fakeRun != nil {
		return s.fakeRun()
	}
	st := s.obs().Status()
	if st == nil {
		return nil
	}
	out := &ui.RunStatus{ID: st.ID, State: ui.RunState(st.State), Started: st.Started, Ended: st.Ended, Log: st.Log,
		Dropped: st.Dropped, Received: st.Received, Exit: st.Exit, Window: st.Window, Missing: st.Missing,
		NodeCleanup: st.NodeCleanup, Stuck: st.Stuck, StuckWhy: st.StuckWhy, StuckProcs: procRecords(st.StuckProcs)}
	for _, n := range st.Nodes {
		out.Nodes = append(out.Nodes, ui.RunNode{Alias: n.Alias, Node: n.Node})
	}
	return out
}

// ── 시작 전 점검 ────────────────────────────────────────────────────────────

// preflight: 관측을 시작하기 전에 볼 것. 막는 것(Blocking)이 하나라도 있으면 시작 단추가 없다.
//
// Linux 수집기는 아키텍처마다 폴더가 따로다. 노드의 아키텍처는 접속해야 알 수 있어 여기서는 **있는 것을
// 적고**, 없는 아키텍처의 노드는 플레이북이 첫 단계에서 그 까닭으로 멈춘다(복사하다 실패하지 않는다).
func (s *server) preflight() []ui.RunCheck {
	var out []ui.RunCheck
	add := func(item ui.RunItem, ok bool, blocking bool, detail string) {
		out = append(out, ui.RunCheck{Item: item, OK: ok, Blocking: blocking, Detail: detail})
	}
	hosts, err := s.loadHosts()
	if err == nil {
		err = observerun.HostValuesOK(hosts)
	}
	add(ui.RunHosts, err == nil && len(hosts) > 0, true, fmt.Sprint(len(hosts)))
	// 접근 정보의 노드 ID는 지금 선언에 있어야 한다(targets.go). 선언에 없는 행이 있으면 준비된 다른 노드가 있어도 시작하지 않는다.
	if err == nil && len(hosts) > 0 {
		orphans, derr := s.hostsDeclared(hosts)
		add(ui.RunHostsDeclared, derr == nil, true, ui.OrphanDetail(orphans))
	}
	path, err := exec.LookPath(ansibleCommand)
	add(ui.RunAnsible, err == nil, true, path)
	if stuck, procs := s.obs().Stuck(); len(stuck) > 0 {
		out = append(out, ui.RunCheck{Item: ui.RunStuckItem, OK: false, Blocking: true, Detail: strings.Join(stuck, " · "), Procs: stuckInfo(procRecords(procs), nil)})
	}
	if win := observerun.WindowsNodes(hosts); len(win) > 0 {
		add(ui.RunWindowsUnsupported, false, true, strings.Join(win, " · "))
	}
	add(ui.RunCollectors, s.collectors != "" && isDir(s.collectors), true, s.collectors)
	if s.collectors == "" || !isDir(s.collectors) {
		return out
	}
	out = append(out, s.collectorKeyChecks()...)
	var linux bool
	var dirs []string // 판을 볼 아키텍처 폴더: 수집기가 다 갖춰진 것만
	for _, h := range hosts {
		if h.OS != inventory.OSWindows && h.Conn != inventory.ConnWinRM {
			linux = true
		}
	}
	if linux {
		var arches []string
		for _, arch := range []string{"linux-amd64", "linux-arm64"} {
			if hasAll(filepath.Join(s.collectors, arch), "pqcota-nodescan", "pqcota-netcap", "pqcota-jvmscan") {
				arches = append(arches, arch)
			}
		}
		add(ui.RunLinuxBins, len(arches) > 0, true, strings.Join(arches, " · "))
		dirs = append(dirs, arches...)
	}
	out = append(out, s.versionChecks(s.collectorFiles(dirs))...)
	jar := filepath.Join(s.collectors, "collector.jar")
	if !isFile(jar) {
		add(ui.RunJar, false, false, jar)
	} else {
		out = append(out, *s.jarCheck(jar))
	}
	return out
}

func isDir(p string) bool  { fi, err := os.Stat(p); return err == nil && fi.IsDir() }
func isFile(p string) bool { fi, err := os.Stat(p); return err == nil && fi.Mode().IsRegular() }

func hasAll(dir string, names ...string) bool {
	for _, n := range names {
		if !isFile(filepath.Join(dir, n)) {
			return false
		}
	}
	return true
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// runManifestFile: 실행 기록의 파일 이름(results/에도 있다. 적재는 그것을 결과로 읽지 않는다).
const runManifestFile = "manifest.json"
