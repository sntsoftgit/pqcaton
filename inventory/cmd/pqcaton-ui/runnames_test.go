// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 화면 쪽 시험이 실행부(pkg/inventory/observerun)의 파일 · 이름을 볼 때 쓰는 것. 실행부의 기록 모양은 공개 계약이라 시험이 그
// 이름을 글자 그대로 적는다(실행부가 바꾸면 이 시험이 걸린다).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
)

const (
	idOpenSSL         = "openssl-collector"
	idNetwork         = "network-collector"
	idJVM             = "jvm-collector"
	collectorKeyExt   = ".key"
	runLog            = "log.txt"
	runInventory      = "targets.yml"
	currentMark       = ".pqcaton-run"
	runCheckDir       = "check"
	runCollectorLogs  = "collector-logs"
	runObserveStarted = "observe-started"
	supervisorFile    = "supervisor.json"
)

// neededCollectorIDs: 01이 서명 키를 넘길 수집기(collector.jar가 있으면 JVM도).
func neededCollectorIDs(jar bool) []string {
	ids := []string{idOpenSSL, idNetwork}
	if jar {
		ids = append(ids, idJVM)
	}
	return ids
}

var (
	privateKeyIn = observerun.PrivateKeyIn
	procStart    = observerun.ProcStart
)

// runsDir: 실행 자리들(results/ 옆의 observations/).
func (s *server) runsDir() string {
	return filepath.Join(filepath.Dir(s.results), observerun.RunsFolder)
}

// stuckProc · runManifest · writeManifest: 시험이 디스크에 실행 기록을 직접 둘 때 쓰는 모양(실행부의 manifest.json과 같은 칸).
type stuckProc = observerun.StuckProc

type runManifest struct {
	ID         string      `json:"id"`
	State      string      `json:"state"`
	Started    any         `json:"started"`
	Stuck      []int       `json:"stuck,omitempty"`
	StuckWhy   string      `json:"stuck_why,omitempty"`
	StuckProcs []stuckProc `json:"stuck_procs,omitempty"`
}

func writeManifest(dir string, m runManifest) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600)
}

func fakeOut(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_OUT"), name))
	if err != nil {
		return ""
	}
	return string(b)
}
