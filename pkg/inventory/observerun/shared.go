// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 고객망에서 프로세스를 띄우고 끝내는 규칙과 Ansible 격리. 01 관측이 쓰는 것이고, 04 프로비저닝 실행 · 이력 적재 · 화면의
// 프로세스 표시(모두 화면 리포에 있다)도 같은 규칙을 써야 해서 내보낸다. 여기 있는 것은 모두 화면 쪽에 호출처가 있다
// (분리안 15절). 04 실행부를 공개 쪽으로 옮기면 이 목록을 다시 줄인다.
//
// **프로세스를 다루는 함수(FindMarked · KillMarked · Reap)의 호출 조건과 보장**을 나눠 적는다.
//
// 호출 조건(부르는 쪽이 지킨다): 호출자는 **자신이 시작했거나 복구를 맡은 실행**의 표지만 넘긴다. 표지는 그 실행을 띄울 때
// 환경에 넣은 Marker(id) 그대로이고, id는 NewRunID가 만든 실행 ID다. 이 함수들은 그 실행을 호출자가 정말 시작했는지, 그 ID를
// 호출자가 발급받았는지는 확인하지 않는다(별도의 소유권 증명은 없다).
//
// 함수가 보장하는 것: (1) 표지가 Marker(<실행 ID 모양>)이 아니면 프로세스를 찾거나 끝내기 **전에** ErrMark를 돌려준다(빈 표지 ·
// 다른 환경 변수 · 다른 모양의 ID). 검사는 표지 문자열의 형식만 본다. (2) 찾는 범위는 이 프로세스와 같은 사용자의 프로세스이고, 그
// 가운데 그 표지를 환경에 가진 것과, 환경을 읽을 수 없지만 부모나 같은 묶음의 살아 있는 표지 구성원으로 증명되는 것만 끝낸다.
// (3) Mark.Suspect(기록된 프로세스 묶음 번호)로는 아무것도 끝내지 않는다. 그 묶음에 증명되지 않는 프로세스가 남았는지 확인하는
// 데만 쓴다.

import (
	"errors"
	"os"
	"os/exec"
	"regexp"
	"time"
)

// ErrMark — 표지가 Marker(<실행 ID 모양>)의 형식이 아니다. 형식만 보며, 그 실행을 누가 시작했는지는 보지 않는다(머리 주석).
var ErrMark = errors.New("observerun: the mark is not of the form Marker(<run id>)")

var markShape = regexp.MustCompile(`^PQCATON_RUN=[0-9]{8}T[0-9]{6}-[0-9a-f]{12}$`)

func checkMark(m Mark) error {
	if !markShape.MatchString(m.Marker) {
		return ErrMark
	}
	return nil
}

// Marker — 실행 하나의 프로세스에 붙는 표지(환경 변수 한 줄).
func Marker(id string) string { return runMarker(id) }

// Mark — 이 실행의 프로세스를 가리는 것(표지와, 기록된 프로세스 묶음 번호). Proc — 표지로 찾은 프로세스(PID와 시작 시각).
type (
	Mark = runMark
	Proc = markedProc
)

// FindMarked — 이 실행의 것으로 증명되는 프로세스(표지로 찾는다). 호출 조건과 보장은 머리 주석.
func FindMarked(m Mark) ([]Proc, error) {
	if err := checkMark(m); err != nil {
		return nil, err
	}
	return markedProcs(m)
}

// KillMarked — 표지를 가진 프로세스를 끝낸다(알리고, grace까지 기다리고, 남으면 강제로). 끝내 남은 것을 돌려준다. 호출 조건과
// 보장은 머리 주석.
func KillMarked(m Mark, grace time.Duration) ([]Proc, error) {
	if err := checkMark(m); err != nil {
		return nil, err
	}
	return killMarked(m, grace)
}

// Reap — 실행 하나의 프로세스를, 다 끝났다고 확인될 때까지 끝낸다(연속 두 번 빈 검색). 호출자는 자신이 시작했거나 복구를 맡은
// 실행의 표지(그 실행을 띄울 때 환경에 넣은 Marker(id))를 넘긴다. 표지의 형식이 다르면 찾거나 끝내기 전에 ErrMark다. m.Suspect에
// 든 묶음에 증명되지 않는 프로세스가 남으면 그것을 돌려주고 오류다(끝내지는 않는다). 호출 조건과 보장은 머리 주석.
func Reap(m Mark, grace time.Duration) ([]Proc, error) {
	if err := checkMark(m); err != nil {
		return nil, err
	}
	return reapRun(m, grace)
}

// Reaped — Reap · KillMarked의 결과를 「회수 필요」의 까닭으로. 비면 다 끝났다.
func Reaped(stuck []Proc, err error) string { return reaped(stuck, err) }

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
