// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 고객망에서 프로세스를 띄우고 끝내는 규칙과 Ansible 격리. 01 관측이 쓰는 것이고, 04 프로비저닝 실행 · 이력 적재(아직 화면 쪽에
// 있다)도 같은 규칙을 써야 해서 내보낸다. 그 실행부를 옮길 때 함께 정리한다.

import (
	"os"
	"os/exec"
	"time"
)

// Marker — 실행 하나의 프로세스에 붙는 표지(환경 변수 한 줄).
func Marker(id string) string { return runMarker(id) }

// Mark — 이 실행의 프로세스를 가리는 것(표지와, 기록된 프로세스 묶음 번호). Proc — 표지로 찾은 프로세스(PID와 시작 시각).
type (
	Mark = runMark
	Proc = markedProc
)

// FindMarked — 이 실행의 것으로 증명되는 프로세스(표지로 찾는다).
func FindMarked(m Mark) ([]Proc, error) { return markedProcs(m) }

// KillMarked — 표지를 가진 프로세스를 끝낸다(알리고, grace까지 기다리고, 남으면 강제로). 끝내 남은 것을 돌려준다.
func KillMarked(m Mark, grace time.Duration) ([]Proc, error) { return killMarked(m, grace) }

// Reap — 표지 프로세스를 다 끝냈다고 확인될 때까지 끝낸다(연속 두 번 빈 검색). 기록된 묶음에 증명되지 않는 프로세스가 남으면 오류다.
func Reap(m Mark, grace time.Duration) ([]Proc, error) { return reapRun(m, grace) }

// Reaped — Reap · KillMarked의 결과를 「회수 필요」의 까닭으로. 비면 다 끝났다.
func Reaped(stuck []Proc, err error) string { return reaped(stuck, err) }

// PIDs — 프로세스들의 PID. StuckProcs — 「회수 필요」로 남길 모양(PID와 시작 시각).
func PIDs(ps []Proc) []int             { return pidsOf(ps) }
func StuckProcs(ps []Proc) []StuckProc { return stuckProcs(ps) }

// SupervisorRecord — 감독의 식별 정보(감독이 Ansible을 띄우기 전에 쓴다). RecordSupervisor — 그것을 실행 자리에 쓴다. 쓰지 못하면
// 오류의 분류를 돌려준다.
type SupervisorRecord = supervisorRecord

func RecordSupervisor(dir string, rec SupervisorRecord) string { return recordSupervisor(dir, rec) }

// WriteDurable — 임시 파일 → fsync → rename → 폴더 fsync로 JSON을 쓴다.
func WriteDurable(p string, v any) error { return writeDurable(p, v) }

// WriteFailure — 기록 쓰기 오류를 보일 안전한 분류로(오류의 원문 · 경로를 싣지 않는다).
func WriteFailure(err error) string { return writeFailure(err) }

// NewRunID — 실행 ID(UTC 시각과 무작위 12자리).
func NewRunID() (string, error) { return runID() }

// Redact — 비밀 문자열을 가린다(긴 것부터).
func Redact(line string, secrets []string) string { return redact(line, secrets) }

// ProcStart — 그 PID의 시작 시각(같은 프로세스인지 가리는 데 쓴다).
func ProcStart(pid int) (string, error) { return procStart(pid) }

// OwnGroup · Terminate — 프로세스를 제 묶음에 띄우고, 그 묶음에 끝내라고 알린다.
func OwnGroup(cmd *exec.Cmd)  { ownGroup(cmd) }
func Terminate(cmd *exec.Cmd) { terminate(cmd) }

// PIDAlive — 그 PID의 프로세스가 살아 있는가.
func PIDAlive(pid int) bool { return pidAlive(pid) }

// OwnedByMe · Links — 이 사용자의 파일인가, 하드 링크가 몇 개인가(키 파일 규칙).
func OwnedByMe(fi os.FileInfo) bool { return ownedByMe(fi) }
func Links(fi os.FileInfo) uint64   { return links(fi) }

// AnsibleEnv — Ansible에 물려줄 환경(허용 목록, 이 실행의 설정, 표지). AnsibleConfigWith — 이 실행의 ansible.cfg.
func AnsibleEnv(dir, marker string) []string { return ansibleEnv(dir, marker) }
func AnsibleConfigWith(dir, callbackDir, stdout string) []byte {
	return ansibleConfigWith(dir, callbackDir, stdout)
}

// RunVars — 모든 실행에 같은 Ansible 변수(SSH 인자 등).
func RunVars() map[string]any { return runVars() }

// ConfigName · PluginsNone — 실행 자리의 ansible.cfg와 빈 플러그인 폴더의 이름.
const (
	ConfigName  = runConfigName
	PluginsNone = runPluginsNone
)
