// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 01 관측 화면의 관측 실행.
//
// **화면은 Ansible을 부를 뿐이다.** 노드에 붙고 수집기를 돌리는 일은 운영자가 설치한 `ansible-playbook`이
// 하고, 화면은 그 전에 빠진 것이 없는지 보고(preflight), 실행을 하나만 띄우고, 로그를 보이고, 끝나면 결과를
// 세대로 다룬다.
//
// **접근 정보는 인벤토리의 문법이 되지 않는다.** hosts.csv의 값은 사람이 적은 것이라 공백 · 따옴표 ·
// `{{ }}`가 들어올 수 있다. 상류 RenderAnsibleInventory는 값을 INI 한 줄에 그대로 이어 붙여, 그런 값이 다른
// 변수를 끼워 넣는다. 그래서 인벤토리를 여기서 YAML로 쓰고 **모든 값을 `!unsafe` 문자열로** 싣는다(템플릿으로
// 풀리지 않는다). 호스트 이름은 우리가 정한 별칭(n1, n2…)이고, 원래 노드 ID는 변수(pqcaton_node)로 넘긴다.
// 플레이북은 명령을 argv로 부르고, 결과 파일 이름도 별칭으로 짓는다.
//
// **결과는 세대로 바꾼다.** 실행마다 results/ 옆에 자리(`observations/<id>/`)를 만들고, Ansible은 그 안의 `next/`에
// 결과를 쓴다. 끝나고 **모든 노드의 결과가 다 왔고 ansible-playbook이 0으로 끝났을 때만** `next/`와
// 작업 폴더의 `results/`를 한 번에 맞바꾼다(dirswap). 맞바꾼 뒤 `next/`에 든 것은 이전 결과라 `previous/`로
// 이름을 바꿔 남긴다. 실패 · 중지 · 빠진 노드가 있는 실행은 `partial/`로 격리하고 `results/`는 건드리지
// 않는다. 이전 결과와 새 부분 결과가 한 번의 관측으로 섞이지 않는다.
//
// **일부 관측(StartNodes, carry.go)도 한 세대다.** 고르지 않은 노드는 지금 results/의 결과를 이어 받아, results/는 노드마다
// 가장 최근의 결과를 합친 「지금 결과」가 된다. 노드 단위로는 섞이지 않는다: 한 노드의 결과 파일들은 늘 같은 실행에서 온다.
// 시점이 다른 결과를 견주는 일은 이력(pqcota)이 맡는다.
//
// **비밀은 실행하는 동안에만 있다.** 인벤토리(`targets.yml`, 접근 비밀이 실린다)는 실행이 끝나면 지운다.
// 서버가 끝날 때도 실행을 끝내고 기다린 뒤 지우고, 서버가 비정상으로 끝났으면 다음 시작에서 남은 것을 지운다
// (recoverRuns). 로그는 비밀번호를 가린 뒤에 화면과 파일에 남긴다.

import (
	"bufio"
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"
)

//go:embed observe.yml
var observePlaybook []byte

// cleanupPlaybook: 멈추거나 실패한 실행 뒤 노드의 스테이징 폴더를 지운다(finishRun).
//
//go:embed observe-cleanup.yml
var cleanupPlaybook []byte

// checkPlaybook: 키를 만들기 전에 노드마다 sudo 정책을 모은다(runkeys.go judgeChecks).
//
//go:embed observe-check.yml
var checkPlaybook []byte

// runCollectorLogs: 수집기의 표준 오류를 노드 · 수집기마다 받아 두는 자리(실행 자리 안). 서명 작업은 no_log라 Ansible 출력에
// 실패 까닭이 나오지 않으므로, 화면이 이것을 로그에 옮긴다.
const runCollectorLogs = "collector-logs"

const (
	// maxLogLines: 화면에 남기는 로그 줄 수. 넘으면 앞에서 버린다(파일에는 다 남는다).
	maxLogLines = 4000
	// stopGrace: 끝내라고 알린 뒤 강제로 끝내기까지 기다리는 시간.
	stopGrace = 10 * time.Second
	// cleanupLimit: 노드 정리 플레이북에 주는 시간. 넘으면 끝내고 남은 노드를 로그에 남긴다.
	cleanupLimit = 30 * time.Second
	// 관측 구간(초)의 기본값과 범위.
	defaultWindow = 60
	minWindow     = 5
	maxWindow     = 3600
	// 작업 자리 안의 이름.
	runInventory    = "targets.yml"
	runManifestFile = "manifest.json"
	runLog          = "log.txt"
	// currentMark: results/ 안에서 지금 세대를 밝히는 기록. 확장자가 없어야 결과 로더(*.json · *.jsonl)가 읽지 않는다.
	currentMark = ".pqcaton-run"
)

// ansibleCommand: 부를 명령. 시험이 가짜로 바꿔 낀다.
var ansibleCommand = "ansible-playbook"

// Runner — 관측 실행 하나. 화면 하나(작업 폴더 하나)에 하나만 둔다. 한 번에 실행 하나만 돈다.
type Runner struct {
	cfg Config
	mu  sync.Mutex
	job *runJob
	// unrecorded: 시작 때 복구가 기록을 쓰지 못한 실행(ID → 안전한 분류). 있으면 새 관측을 받지 않는다. 디스크의 기록은 옛
	// 상태로 남아 다음 시작이 다시 복구한다.
	unrecorded map[string]string
}

type runJob struct {
	m             runManifest
	dir           string
	log           []string
	dropped       int
	secrets       []string
	logFile       *os.File
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stopRequested bool
	// detached: 시험이 화면이 사라진 것을 흉내 낸다. 감독이 끝나도 화면 쪽 마무리를 하지 않는다.
	detached bool
	// done: 프로세스가 끝나고 결과 처리와 정리까지 마치면 닫힌다.
	done chan struct{}
	// unrecorded: 마지막 기록을 쓰지 못한 까닭. 있으면 done이 닫혀도 「회수 필요」로 보이고 새 관측을 받지 않는다. 디스크의
	// 기록은 「실행 중」으로 남아 있으므로, 화면을 다시 시작하면 시작 때의 복구가 그 자리를 마무리한다.
	unrecorded string
}

// runManifest: 실행 하나의 기록. 작업 자리에 남고, 지금 세대면 results/에도 같은 것이 있다.
type runManifest struct {
	ID       string    `json:"id"`
	State    State     `json:"state"`
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended,omitzero"`
	Exit     int       `json:"exit"`
	Window   int       `json:"window"`
	Nodes    []runSlot `json:"nodes"`
	Files    []string  `json:"files,omitempty"`
	Missing  []string  `json:"missing,omitempty"`
	Received int       `json:"received"`
	// Stuck · StuckWhy: 끝내지 못했거나 확인하지 못한 이 실행의 프로세스와 그 까닭. 있으면 「회수 필요」이고, 아무것도
	// 지우거나 옮기지 않았다.
	Stuck    []int  `json:"stuck,omitempty"`
	StuckWhy string `json:"stuck_why,omitempty"`
	// StuckProcs — Stuck 과 같은 프로세스를 찾을 때의 시작 시각과 함께 남긴 것. 화면은 이것으로 그 PID가 아직 같은 프로세스인지
	// 가린다. 이 칸이 없는 옛 기록은 같은 프로세스인지 확인할 수 없는 것으로 보인다.
	StuckProcs []StuckProc `json:"stuck_procs,omitempty"`
	// NodeCleanup: 끝까지 돌지 못한 실행 뒤 노드 정리의 결과(done · failed · not-needed). not-needed는 관측이 노드에서 시작되지
	// 않은 것이 확인된 경우다(remoteStarted). 비면 정리할 일이 없었다.
	NodeCleanup string `json:"node_cleanup,omitempty"`
	// Swapping: results/와 맞바꾸기 직전에 적는다. 이 표시로 끊겼으면 다음 시작이 results/의 기록으로 교환 여부를 가린다.
	Swapping bool `json:"swapping,omitempty"`
	// PreviousPending: 교환은 됐지만 이전 결과를 previous/로 옮기지 못했다. 다음 시작이 마친다.
	PreviousPending bool `json:"previous_pending,omitempty"`
	// CollectorKeys: 이 실행이 서명 키를 넘길 수집기 ID → 운영자의 서명 키 파일(경로만). KeyHome: 키가 들어가면 안 되는 작업 폴더.
	// 감독이 점검 통과 뒤 이것으로 임시 키를 만든다(runkeys.go).
	CollectorKeys map[string]string `json:"collector_keys,omitempty"`
	KeyHome       string            `json:"key_home,omitempty"`
	// Base · Carried · CarriedFiles: 일부 관측(carry.go). Base는 이어 받을 결과를 낸 지금 세대의 실행 ID, Carried는 고르지 않아
	// 그 세대에서 이어 받는 노드(인벤토리에 없다), CarriedFiles는 이어 받은 결과 파일 수(Received와 따로 센다). 전체 관측의
	// 기록에는 셋 다 없다.
	Base         string    `json:"base,omitempty"`
	Carried      []runSlot `json:"carried,omitempty"`
	CarriedFiles int       `json:"carried_files,omitempty"`
	// KeysLeft: 임시 서명 키를 지우지 못한 까닭. 있으면 실행 상태와 따로 「회수 필요」로 보이고 새 관측을 받지 않는다. 다음 시작의
	// 복구가 다시 지운다. 실행 상태(끝남 · 실패 …)는 그대로 둔다.
	KeysLeft string `json:"keys_left,omitempty"`
}

// runSlot: 인벤토리의 별칭과 그것이 가리키는 노드.
type runSlot struct {
	Alias string `json:"alias"`
	Node  string `json:"node"`
	OS    string `json:"os"`
	// 이어 받은 자리(Carried)에만 있다. From은 지난 세대에서의 별칭, Run · At은 그 노드를 실제로 관측한 실행과 그 실행이 끝난
	// 시각(여러 번 이어 받아도 처음 것을 그대로 든다), Files는 시작할 때 복사한 파일과 그 내용 지문이다.
	From  string      `json:"from,omitempty"`
	Run   string      `json:"run,omitempty"`
	At    time.Time   `json:"at,omitzero"`
	Files []carryFile `json:"files,omitempty"`
}

// runNodes: 화면이 로그의 별칭을 노드 ID로 읽을 수 있게 실행의 노드를 넘긴다.
func runNodes(slots []runSlot) []Node {
	out := make([]Node, 0, len(slots))
	for _, sl := range slots {
		out = append(out, Node{Alias: sl.Alias, Node: sl.Node})
	}
	return out
}

// Status — 지금(또는 가장 최근) 실행의 모습. 실행한 적이 없으면 nil이다. 잠금 안에서 복사해 내보낸다.
func (r *Runner) Status() *Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	j := r.job
	if j == nil {
		return nil
	}
	m := j.m
	// 프로세스는 끝났지만 정리 · 회수 · 마지막 기록이 아직이면 「마무리 중」이다. 그동안은 시작 양식을 보이지 않는다.
	if m.State != StateRunning && !j.closed() {
		m.State = StateFinishing
	}
	if why, ok := r.unrecorded[m.ID]; ok && j.unrecorded == "" {
		m.State = StateStuck
		if m.StuckWhy == "" {
			m.StuckWhy = "the recovered run record could not be written (" + why + "); restart the screen to recover it"
		}
	}
	if m.KeysLeft != "" {
		m.State = StateStuck
		if m.StuckWhy == "" {
			m.StuckWhy = m.KeysLeft
		}
	}
	if j.unrecorded != "" {
		m.State = StateStuck
		if m.StuckWhy == "" {
			m.StuckWhy = "the final run record could not be written (" + j.unrecorded + "); restart the screen to recover it"
		}
	}
	return &Status{ID: m.ID, State: m.State, Started: m.Started, Ended: m.Ended, Received: m.Received,
		Exit: m.Exit, Window: m.Window, Dropped: j.dropped, Missing: m.Missing, NodeCleanup: m.NodeCleanup, Stuck: m.Stuck,
		StuckWhy: m.StuckWhy, StuckProcs: append([]StuckProc(nil), m.StuckProcs...), Nodes: runNodes(m.Nodes),
		Carried: carriedNodes(m.Carried), CarriedFiles: m.CarriedFiles, Log: strings.Join(j.log, "\n")}
}

// Running — 관측이 돌거나 마무리 중이다(노드 정리 · 프로세스 회수 · 마지막 기록까지). 그동안은 새 관측도, 결과를 쓰는 다른
// 일(이력 적재 등)도 시작하지 않는다.
func (r *Runner) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job != nil && !r.job.closed()
}

// closed: 이 실행이 다 끝났는가. done은 프로세스 종료 → 노드 정리 · 프로세스 회수 → 마지막 기록 다음에야 닫힌다(모든 길에서).
// 그래서 「돌고 있는가」는 기록의 상태가 아니라 이것으로 가린다. 상태는 프로세스가 끝나자마자 done · failed로 바뀌지만,
// 그 뒤의 정리와 회수가 끝나기 전에 새 관측을 받으면 두 실행이 겹친다.
func (j *runJob) closed() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// appendLocked: 로그 한 줄. 비밀번호를 가리고 화면과 파일에 함께 남긴다.
func (r *Runner) appendLocked(line string) {
	j := r.job
	line = redact(line, j.secrets)
	if j.logFile != nil {
		_, _ = j.logFile.WriteString(line + "\n")
	}
	j.log = append(j.log, line)
	if len(j.log) > maxLogLines {
		j.dropped += len(j.log) - maxLogLines
		j.log = append([]string(nil), j.log[len(j.log)-maxLogLines:]...)
	}
}

func (r *Runner) logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.appendLocked(fmt.Sprintf(format, args...))
}

// redact: 비밀 문자열을 가린다. 긴 것부터 바꿔 한 비밀이 다른 비밀의 일부일 때 남지 않게 한다.
func redact(line string, secrets []string) string {
	for _, s := range secrets {
		line = strings.ReplaceAll(line, s, "********")
	}
	return line
}

// ── 접근 정보 → 인벤토리 ────────────────────────────────────────────────────

// errHostValue: 접근 정보의 값에 인쇄할 수 없는 문자가 있다. 줄바꿈(\n · \r · U+0085) · 줄 · 문단 구분자
// (U+2028 · U+2029)는 YAML이 줄바꿈으로 읽어 인벤토리의 구조를 벗어나고, 그 밖의 제어 · 서식 문자도 노드 ID나 경로에
// 정당한 쓰임이 없다.
var errHostValue = errors.New("a character that cannot be printed in the access file")

// printable: 인쇄할 수 있는 문자와 공백뿐인가. 저장(ui.ApplyHosts)과 실행이 같은 규칙을 쓴다.
func printable(v string) bool {
	return strings.IndexFunc(v, func(r rune) bool { return r != ' ' && !unicode.IsPrint(r) }) < 0
}

// hostValuesOK: 모든 값이 printable인가.
func hostValuesOK(hosts []inventory.Host) error {
	for _, h := range hosts {
		for _, v := range []string{h.NodeID, h.Name, h.IP, h.SSHUser, h.SSHKey, h.SSHPass, h.OS, h.Conn} {
			if !printable(v) {
				return fmt.Errorf("%w (node %q)", errHostValue, strings.Map(func(r rune) rune {
					if r != ' ' && !unicode.IsPrint(r) {
						return '?'
					}
					return r
				}, h.NodeID))
			}
		}
	}
	return nil
}

// yamlUnsafe: Ansible이 템플릿으로 풀지 않는 YAML 문자열. 작은따옴표 안에서는 작은따옴표 두 개가 하나다.
// 제어 문자는 hostValuesOK가 먼저 막는다.
func yamlUnsafe(s string) string { return "!unsafe '" + strings.ReplaceAll(s, "'", "''") + "'" }

// renderTargets: 실행용 인벤토리(YAML). 호스트 이름은 별칭이고 값은 모두 !unsafe다. 연결은 모든 노드가 내장 ssh다
// (ansiblerun.go: host var로 고정해야 delegate_to: localhost가 깨지지 않는다). Windows 노드는 부르는 쪽이 먼저 막는다.
func renderTargets(hosts []inventory.Host) ([]runSlot, []byte, error) {
	if err := hostValuesOK(hosts); err != nil {
		return nil, nil, err
	}
	var b bytes.Buffer
	b.WriteString("# pqcaton: runtime-only inventory for one observation. Removed when the run ends.\n")
	b.WriteString("targets:\n  hosts:\n")
	var slots []runSlot
	for i, h := range hosts {
		alias := "n" + strconv.Itoa(i+1)
		slots = append(slots, runSlot{Alias: alias, Node: h.NodeID, OS: h.OS})
		fmt.Fprintf(&b, "    %s:\n", alias)
		put := func(k, v string) {
			if v != "" {
				fmt.Fprintf(&b, "      %s: %s\n", k, yamlUnsafe(v))
			}
		}
		put("pqcaton_node", h.NodeID)
		put("ansible_host", h.IP)
		fmt.Fprintf(&b, "      ansible_port: %d\n", h.Port)
		put("ansible_user", h.SSHUser)
		b.WriteString("      ansible_connection: ansible.builtin.ssh\n")
		put("ansible_ssh_private_key_file", h.SSHKey)
		put("ansible_ssh_pass", h.SSHPass)
	}
	return slots, b.Bytes(), nil
}

// windowsNodes: 접근 정보의 Windows 노드(노드 ID). 이번 판의 01은 Windows 노드에 서명 키를 넘기지 않으므로 실행 전에 막는다.
func windowsNodes(hosts []inventory.Host) []string {
	var out []string
	for _, h := range hosts {
		if h.OS == inventory.OSWindows || h.Conn == inventory.ConnWinRM {
			out = append(out, h.NodeID)
		}
	}
	return out
}

// Stuck — 새 관측을 막는 지난 실행(「실행 ID: PID… 까닭」)과, 끝내지 못하고 남긴 프로세스(남길 때 찾은 PID와 시작 시각).
// 비면 막는 것이 없다. 프로세스의 지금 상태는 부르는 쪽이 읽는다.
func (r *Runner) Stuck() ([]string, []StuckProc) {
	if r.cfg.ResultsDir == "" {
		return nil, nil
	}
	var out []string
	var procs []StuckProc
	// 지금 화면의 실행이 「회수 필요」인데 디스크에는 그렇게 적지 못했으면(마지막 기록 실패) 그것도 센다. 폴더를 못 읽어도 센다.
	seen := map[string]bool{}
	if st := r.Status(); st != nil && st.State == StateStuck {
		out = append(out, fmt.Sprintf("%s: %v %s", st.ID, st.Stuck, st.StuckWhy))
		procs = append(procs, recordedProcs(st.StuckProcs, st.Stuck)...)
		seen[st.ID] = true
	}
	r.mu.Lock()
	for id, why := range r.unrecorded {
		if !seen[id] {
			out = append(out, fmt.Sprintf("%s: the recovered run record could not be written (%s)", id, why))
			seen[id] = true
		}
	}
	r.mu.Unlock()
	sort.Strings(out)
	ents, err := os.ReadDir(r.runsDir())
	if err != nil {
		return out, procs
	}
	for _, e := range ents {
		if seen[e.Name()] {
			continue
		}
		if m := readManifest(filepath.Join(r.runsDir(), e.Name()), e.Name()); e.IsDir() && m.State == StateStuck {
			out = append(out, fmt.Sprintf("%s: %v %s", m.ID, m.Stuck, m.StuckWhy))
			procs = append(procs, recordedProcs(m.StuckProcs, m.Stuck)...)
		} else if e.IsDir() && m.KeysLeft != "" {
			out = append(out, fmt.Sprintf("%s: %s", m.ID, m.KeysLeft))
		}
	}
	return out, procs
}

// recordedProcs: 남긴 프로세스. 시작 시각을 남기지 않은 옛 기록은 PID만 든다(같은 프로세스인지 확인할 수 없다).
func recordedProcs(procs []StuckProc, pids []int) []StuckProc {
	if len(procs) > 0 {
		return procs
	}
	var out []StuckProc
	for _, pid := range pids {
		out = append(out, StuckProc{PID: pid})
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

// ── 실행 ────────────────────────────────────────────────────────────────────

// ErrBusy — 이미 관측이 돌고 있거나 마무리 중이다.
var ErrBusy = errors.New("an observation is already running")

// ErrConfig — Config에 실행에 꼭 필요한 함수(LoadHosts · CheckHosts)가 없다. 아무것도 만들거나 띄우지 않았다.
var ErrConfig = errors.New("the observation is not configured: LoadHosts and CheckHosts are required")

// ErrStuck — 지난 실행이 「회수 필요」다(프로세스가 남았거나 마지막 기록을 쓰지 못했다). 부르는 쪽(화면)을 다시 시작해 복구해야 한다.
var ErrStuck = errors.New("the last observation needs reclaiming")

// runsDir: 실행 자리들. results/ 옆(작업 폴더 모드면 작업 폴더의 observations/)이다.
//
// **상태 폴더 안에 두지 않는다.** 결과를 맞바꾸면 이전 results/가 실행 자리로 오는데, 거기에는 운영자가 넣은 것이
// 무엇이든 있을 수 있다(넓은 권한 · 링크). 상태 폴더는 그런 것을 「안전하지 않은 파일」로 보고 화면을 띄우지 않는다.
// results/와 같은 폴더에 있어야 맞바꿀 수 있기도 하다(같은 파일 시스템).
func (r *Runner) runsDir() string { return filepath.Join(filepath.Dir(r.cfg.ResultsDir), RunsFolder) }

// Start — 관측을 띄운다(window는 네트워크 관측 구간의 초). 작업 자리를 만들고 인벤토리 · 플레이북 · 변수를 쓰고 `ansible-playbook`을 부른다.
// 끝나기를 기다리지 않는다. 띄우기 전에 실패하면 그 실행은 「실패」로 남고 까닭이 로그에 적힌다(화면이 그대로
// 보인다). 오류로 돌려주는 것은 이미 돌고 있을 때뿐이다.
func (r *Runner) Start(window int) error { return r.start(window, nil) }

// start: Start와 StartNodes가 함께 쓰는 길. sel이 nil이면 접근 정보의 노드를 모두 관측한다. 아니면 고른 노드만 관측하고 나머지는
// 지금 결과에서 이어 받는다(carry.go). 시작 요청 뒤에 접근 정보나 지금 결과가 바뀌어 그 계획이 서지 않으면 실행은 「실패」로 남는다.
func (r *Runner) start(window int, sel *selection) error {
	// 선언된 노드만 관측한다. 접근 정보를 실행 직전에 다시 읽는 함수와 그것을 선언과 대조하는 함수가 둘 다 있어야 한다. 하나라도
	// 없으면 실행 자리도 감독도 만들지 않는다.
	if r.cfg.LoadHosts == nil || r.cfg.CheckHosts == nil {
		return ErrConfig
	}
	r.mu.Lock()
	if r.job != nil && !r.job.closed() {
		r.mu.Unlock()
		return ErrBusy
	}
	if len(r.unrecorded) > 0 || (r.job != nil && (r.job.unrecorded != "" || r.job.m.State == StateStuck || r.job.m.KeysLeft != "")) {
		r.mu.Unlock()
		return ErrStuck
	}
	id, err := runID()
	if err != nil {
		r.mu.Unlock()
		return err
	}
	j := &runJob{m: runManifest{ID: id, State: StateRunning, Started: time.Now(), Window: window},
		dir: filepath.Join(r.runsDir(), id), done: make(chan struct{})}
	r.job = j
	r.mu.Unlock()

	fail := func(err error) error {
		r.mu.Lock()
		r.appendLocked("pqcaton: " + err.Error())
		j.m.State, j.m.Ended = StateFailed, time.Now()
		r.mu.Unlock()
		r.closeRun(j)
		return nil
	}
	if r.cfg.OnStart != nil {
		r.cfg.OnStart(id)
	}
	hosts, err := r.cfg.LoadHosts()
	if err != nil {
		return fail(fmt.Errorf("cannot read %s: %w", r.hostsName(), err))
	}
	for _, h := range hosts {
		if h.SSHPass != "" {
			j.secrets = append(j.secrets, h.SSHPass)
		}
	}
	sort.Slice(j.secrets, func(a, b int) bool { return len(j.secrets[a]) > len(j.secrets[b]) })
	// 일부 관측: 인벤토리에는 고른 노드만 싣는다. 고르지 않은 노드는 점검 · 관측 · 정리 어디에도 들어가지 않는다.
	var plan carryPlan
	if sel != nil {
		var rerr error
		hosts, plan, rerr = planCarry(r.cfg.ResultsDir, hosts, sel.nodes, r.resultsManifest())
		if rerr == nil && len(plan.from) > 0 && plan.base.ID != sel.base {
			rerr = fmt.Errorf("the current results changed after the start was asked (run %s, now %s)", sel.base, plan.base.ID)
		}
		if rerr != nil {
			return fail(fmt.Errorf("%w; nothing was started", rerr))
		}
	}
	slots, targets, err := renderTargets(hosts)
	if err != nil {
		return fail(err)
	}
	j.m.Nodes = slots
	for _, d := range []string{"next", runCheckDir, runCollectorLogs} {
		if err := os.MkdirAll(filepath.Join(j.dir, d), 0o700); err != nil {
			return fail(err)
		}
	}
	if j.logFile, err = os.OpenFile(filepath.Join(j.dir, runLog), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil {
		return fail(err)
	}
	if len(plan.from) > 0 {
		carried, err := copyCarry(r.cfg.ResultsDir, j.dir, plan)
		if err != nil {
			return fail(fmt.Errorf("%w; nothing was started", err))
		}
		r.mu.Lock()
		j.m.Base, j.m.Carried = plan.base.ID, carried
		r.mu.Unlock()
		for _, c := range carried {
			r.logf("pqcaton: %s (%s) is not observed this time; its results from run %s are carried over", c.Node, c.Alias, c.Run)
		}
	}
	// 인벤토리를 쓰기 전에, **인벤토리에 실을 바로 그 접근 정보**를 지금 선언과 한 번 더 견준다(targets.go). 시작 요청의
	// 검사와 이 자리 사이에 파일이 바뀌었어도 선언에 없는 노드에는 접속하지 않는다. 실행 자리와 로그를 만든 뒤에 본다:
	// 그래야 이 실행이 「실패」로 기록되고 까닭이 로그에 남는다.
	if err := r.cfg.CheckHosts(hosts); err != nil {
		return fail(fmt.Errorf("%w; nothing was started", err))
	}
	if win := windowsNodes(hosts); len(win) > 0 {
		return fail(fmt.Errorf("Windows nodes are not observed from the screen in this version (%s); nothing was started", strings.Join(win, ", ")))
	}
	jar := isFile(filepath.Join(r.cfg.Collectors, "collector.jar"))
	keySources, privs, err := r.runKeySources(neededCollectorIDs(jar))
	if err != nil {
		return fail(fmt.Errorf("%w; nothing was started", err))
	}
	if v := readCollectorVerify(r.cfg.KeyHome, r.cfg.CollectorVerify); v.State != KeyOK {
		return fail(fmt.Errorf("the trusted collector public keys cannot be used (%s); nothing was started", v.State))
	}
	j.m.CollectorKeys, j.m.KeyHome = keySources, r.cfg.KeyHome
	j.secrets = append(j.secrets, privs...) // 로그 가림(키는 로그에 나오지 않아야 한다. 나오면 가린다)
	sort.Slice(j.secrets, func(a, b int) bool { return len(j.secrets[a]) > len(j.secrets[b]) })
	rv := runVars()
	for k, v := range map[string]any{
		"results_dir": filepath.Join(j.dir, "next"), "bin_root": r.cfg.Collectors, "check_dir": filepath.Join(j.dir, runCheckDir),
		"logs_dir": filepath.Join(j.dir, runCollectorLogs), "jar_present": jar, "netcap_window": window, "run_id": id,
	} {
		rv[k] = v
	}
	vars, _ := json.Marshal(rv)
	// 기록을 먼저 쓴다. 인벤토리를 쓴 뒤 서버가 죽어도 다음 시작이 이 자리를 「돌던 것」으로 알아본다.
	if err := writeStartManifest(j.dir, j.m); err != nil {
		return fail(errors.New("the run record could not be written (" + writeFailure(err) + ")"))
	}
	for _, f := range []struct {
		name string
		body []byte
	}{{runInventory, targets}, {"observe.yml", observePlaybook}, {"cleanup.yml", cleanupPlaybook}, {runCheckBook, checkPlaybook}, {"vars.json", vars}} {
		if err := os.WriteFile(filepath.Join(j.dir, f.name), f.body, 0o600); err != nil {
			return fail(err)
		}
	}
	ansible, err := exec.LookPath(r.ansible())
	if err != nil {
		return fail(err)
	}
	exe, err := r.exe()
	if err != nil {
		return fail(err)
	}
	cmd := exec.Command(exe, superviseFlag, j.dir, ansible)
	cmd.Dir = j.dir
	// 감독도 표지를 갖는다. 감독이 살아 있는 동안 그 묶음은 표지 프로세스가 있는 묶음이라, 환경을 읽을 수 없는 그 구성원도
	// 이 실행의 것으로 증명된다.
	cmd.Env = append(r.env(), runMarker(j.m.ID))
	ownGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fail(err)
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	r.logf("pqcaton: %s -i %s -e @vars.json observe.yml (%d nodes, network window %ds)", ansible, runInventory, len(hosts), window)
	// 감독이 자기를 기록한 뒤에야 Ansible을 띄운다. 화면이 어떻게 끝나든 표준 입력이 닫혀 감독이 마무리한다.
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	r.mu.Lock()
	j.cmd, j.stdin = cmd, stdin
	r.mu.Unlock()

	read := make(chan struct{})
	go func() {
		defer close(read)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			r.mu.Lock()
			r.appendLocked(sc.Text())
			r.mu.Unlock()
		}
	}()
	go func() {
		err := cmd.Wait()
		_ = pw.Close()
		<-read
		r.mu.Lock()
		if j.detached {
			r.mu.Unlock()
			close(j.done)
			return
		}
		_ = j.stdin.Close()
		j.m.Exit = cmd.ProcessState.ExitCode()
		switch {
		case j.stopRequested:
			j.m.State = StateStopped
		case err != nil:
			j.m.State = StateFailed
		default:
			j.m.State = StateDone
		}
		r.mu.Unlock()
		r.finishRun(j)
	}()
	return nil
}

// finishRun: 끝난 실행의 결과를 세대로 다루고 비밀을 지운다. 끝나면 done을 닫는다.
func (r *Runner) finishRun(j *runJob) {
	// 감독이 강제로 끝났으면(중지가 늦어 KILL) 표지를 가진 프로세스가 남았을 수 있다. 다 끝내기 전에는 아무것도 하지 않는다.
	stuck, err := reapMarked(runMark{Marker: runMarker(j.m.ID), Suspect: []int{j.cmd.Process.Pid}}, stopGrace)
	if why := reaped(stuck, err); why != "" {
		r.mu.Lock()
		j.m.State, j.m.Stuck, j.m.StuckProcs, j.m.StuckWhy, j.m.Ended = StateStuck, pidsOf(stuck), stuckProcs(stuck), why, time.Now()
		r.appendLocked("pqcaton: " + why + "; nothing was cleaned up. Stop them, then restart the screen")
		m := j.m
		if j.logFile != nil {
			_ = j.logFile.Close()
			j.logFile = nil
		}
		r.mu.Unlock()
		r.writeFinal(j, m)
		close(j.done)
		return
	}
	next := filepath.Join(j.dir, "next")
	// 서명은 운영자가 신뢰하도록 둔 공개 키(verify.pub)로만 검증한다. 지금 다시 읽는다.
	trusted := readCollectorVerify(r.cfg.KeyHome, r.cfg.CollectorVerify)
	// 이어 받은 파일은 **이번 관측이 잘 끝났을 때만** 합친다. 합친 파일도 시작 때의 지문과 견주고, 새 파일과 같은 확인(서명은
	// 지금 신뢰하는 키로)을 거친다. 별칭이 c…라 이번 관측의 n… 자리를 채울 수 없다: 이번에 빠진 결과는 그대로 빠진 것이다.
	r.mu.Lock()
	slots, carried := j.m.Nodes, j.m.Carried
	ran := j.m.State == StateDone
	r.mu.Unlock()
	var carryMissing []string
	if ran && len(carried) > 0 {
		carryMissing = mergeCarry(j.dir, next, carried)
		slots = append(append([]runSlot(nil), slots...), carried...)
	}
	files, missing, signed, digests := expectedResults(next, slots, trusted)
	missing = append(missing, carryMissing...)
	sort.Strings(missing)
	received, carriedFiles := countFiles(files, carried)
	r.collectorLogs(j)
	r.mu.Lock()
	for _, line := range signed {
		r.appendLocked(line)
	}
	j.m.Files, j.m.Missing = files, missing
	if j.m.State == StateDone && len(missing) > 0 {
		j.m.State = StateIncomplete
	}
	state := j.m.State
	r.mu.Unlock()

	// 끝까지 돌지 못한 실행은 노드에 스테이징 폴더가 남았을 수 있다. 인벤토리가 아직 있을 때 한 번 지운다.
	if state != StateDone {
		cleaned, why := runCleanup(j.dir, j.m.ID, r.ansible(), func(line string) { r.logf("%s", line) })
		if why != "" {
			r.mu.Lock()
			j.m.State, j.m.StuckWhy, j.m.Ended = StateStuck, why, time.Now()
			r.appendLocked("pqcaton: " + why + "; nothing was cleaned up. Stop them, then restart the screen")
			m := j.m
			if j.logFile != nil {
				_ = j.logFile.Close()
				j.logFile = nil
			}
			r.mu.Unlock()
			r.writeFinal(j, m)
			close(j.done)
			return
		}
		r.mu.Lock()
		j.m.NodeCleanup = cleaned
		r.mu.Unlock()
	}
	var notes []string
	if state == StateDone {
		committed, note := r.promote(j, received, carriedFiles, digests)
		notes = append(notes, note...)
		if !committed {
			state = StateFailed
		}
	} else {
		_ = os.Rename(next, filepath.Join(j.dir, "partial"))
		note := fmt.Sprintf("pqcaton: not used as the current results (%s); what arrived is kept for diagnosis in %s",
			state, filepath.Join(j.dir, "partial"))
		if len(missing) > 0 {
			note += "; missing or not valid: " + strings.Join(missing, ", ")
		}
		notes = append(notes, note)
	}
	r.mu.Lock()
	j.m.State, j.m.Ended, j.m.Received = state, time.Now(), received
	j.m.CarriedFiles = 0 // 올리지 못한 세대는 이어 받은 것이 없다
	if state == StateDone {
		j.m.CarriedFiles = carriedFiles
	}
	for _, n := range notes {
		r.appendLocked(n)
	}
	r.appendLocked(fmt.Sprintf("pqcaton: finished (%s, exit %d)", state, j.m.Exit))
	r.mu.Unlock()
	r.closeRun(j)
}

// promote: 받은 세대를 지금 결과로 올린다. **dirswap이 성공한 순간이 커밋이다.**
//
//   - 교환 전에 실패하면 지금 결과는 그대로이고 받은 것은 partial/로 간다(committed=false).
//   - 교환한 뒤의 일(next/에 든 이전 결과를 previous/로 옮기기)이 실패해도 새 결과는 이미 지금 결과다. 실행은 성공으로
//     두고, 이전 결과의 보관만 「정리 필요」로 적는다. 다음 시작이 results/의 기록과 실행 기록을 견주어 마친다.
//
// 교환하기 전에 실행 기록을 「교환 중」으로 남긴다. 그 사이에 끊기면 다음 시작이 results/의 기록으로 교환이 일어났는지 안다.
func (r *Runner) promote(j *runJob, received, carriedFiles int, digests map[string]string) (bool, []string) {
	next := filepath.Join(j.dir, "next")
	r.mu.Lock()
	m := j.m
	r.mu.Unlock()
	m.State, m.Received, m.CarriedFiles, m.Ended = StateDone, received, carriedFiles, time.Now()
	// 이어 받는 세대는 맞바꾸기 직전에 지금 결과가 시작 때의 그것인지 한 번 더 본다(실행 ID, 이어 받은 노드의 파일 목록과 내용).
	// 달라졌으면 새 세대를 올리지 않는다: 그 사이에 들어온 결과를 덮지 않는다. 잠금 없이 results/를 쓰는 다른 프로세스가 이
	// 대조와 맞바꾸기 사이에 끼어드는 것까지는 막지 못한다.
	if len(m.Carried) > 0 {
		if why := baseChanged(r.cfg.ResultsDir, m); why != "" {
			_ = os.Rename(next, filepath.Join(j.dir, "partial"))
			return false, []string{"pqcaton: not used as the current results: " + why + "; the current results stay as they are"}
		}
	}
	// 관측한 노드의 파일 이름과 지문을 세대의 기록에 남긴다(다음 일부 관측이 견준다). 지문은 expectedResults가 **서명을 확인한
	// 바로 그 바이트**에서 계산한 것이다. 디렉터리를 다시 읽지 않는다.
	m.Nodes = withDigests(m.Nodes, digests)
	err := writeManifestAs(filepath.Join(next, currentMark), m)
	if err == nil {
		r.mu.Lock()
		j.m.Swapping = true
		// 맞바꾼 직후에 끊기면 복구가 이 기록을 읽는다. 두 수는 지금 세대의 기록과 같아야 한다.
		j.m.Received, j.m.CarriedFiles = received, carriedFiles
		pre := j.m
		r.mu.Unlock()
		err = writeSwapManifest(j.dir, pre)
	}
	if err == nil {
		err = swapDirs(next, r.cfg.ResultsDir)
	}
	if err != nil {
		_ = os.Rename(next, filepath.Join(j.dir, "partial"))
		return false, []string{"pqcaton: the results could not become current (" + writeFailure(err) + "), so the earlier results stay"}
	}
	notes := []string{fmt.Sprintf("pqcaton: %d result files are now the current results", received+carriedFiles)}
	if carriedFiles > 0 {
		notes[0] += fmt.Sprintf(" (%d received in this run, %d carried over)", received, carriedFiles)
	}
	r.mu.Lock()
	j.m.Swapping = false
	r.mu.Unlock()
	if err := keepPrevious(j.dir); err != nil {
		r.mu.Lock()
		j.m.PreviousPending = true
		r.mu.Unlock()
		notes = append(notes, "pqcaton: the earlier results are still in "+next+" and could not be kept as previous/ ("+
			err.Error()+"); the next start finishes this")
	} else {
		notes = append(notes, "pqcaton: the earlier results are kept in "+filepath.Join(j.dir, "previous"))
	}
	return true, notes
}

// swapDirs · keepPrevious: 교환과 그 뒤의 일. 시험이 실패를 주입한다.
var (
	swapDirs     = dirswap
	keepPrevious = finishSwap
)

// finishSwap: 교환 뒤 next/에 남은 이전 결과를 previous/로 옮긴다. 이미 옮겼으면 아무것도 하지 않는다.
func finishSwap(dir string) error {
	next := filepath.Join(dir, "next")
	if !isDir(next) {
		return nil
	}
	return os.Rename(next, filepath.Join(dir, "previous"))
}

// runCleanup: 정리 플레이북을 cleanupLimit 안에서 돌린다. 출력은 logf로 남기고, 다 지웠으면 "done", 아니면 "failed"다.
// **정리가 남긴 프로세스도 회수한다** — 정리용 Ansible도 같은 실행 표지를 물려받으므로, 끝난 뒤 그 표지로 남은 자식을
// 찾아 끝낸다. 끝내지 못하거나 확인하지 못하면 둘째 값에 그 까닭을 돌려준다(부르는 쪽은 인벤토리를 지우지 않는다).
// 실행 중인 관측의 끝(finishRun)과, 비정상 종료 뒤의 다음 시작(recoverRuns)이 함께 쓴다.
func runCleanup(dir, id, ansible string, logf func(string)) (string, string) {
	if !remoteStarted(dir, readManifest(dir, id)) {
		logf("pqcaton: the observation did not start on the nodes (only the node check ran, which leaves nothing there), so there is nothing to clean up on them")
		return cleanupNotNeeded, ""
	}
	if !isFile(filepath.Join(dir, runInventory)) {
		logf("pqcaton: no inventory left to reach the nodes, so their staging folders were not removed")
		return "failed", ""
	}
	if !isFile(filepath.Join(dir, "cleanup.yml")) {
		if err := os.WriteFile(filepath.Join(dir, "cleanup.yml"), cleanupPlaybook, 0o600); err != nil {
			logf("pqcaton: node cleanup did not start: " + err.Error())
			return "failed", ""
		}
	}
	if !isFile(filepath.Join(dir, runConfigName)) {
		if err := writeRunConfig(dir); err != nil {
			logf("pqcaton: node cleanup did not start: " + writeFailure(err))
			return "failed", ""
		}
	}
	logf("pqcaton: removing the staging folders from the nodes")
	cmd := exec.Command(ansible, "-i", runInventory, "-e", "@vars.json", "cleanup.yml")
	cmd.Dir = dir
	cmd.Env = ansibleEnv(dir, runMarker(id))
	ownGroup(cmd)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		logf("pqcaton: node cleanup did not start: " + err.Error())
		return "failed", ""
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(cleanupLimit):
		kill(cmd)
		err = <-done
		logf(fmt.Sprintf("pqcaton: node cleanup took longer than %s and was stopped", cleanupLimit))
	}
	for _, line := range strings.Split(strings.TrimRight(out.String(), "\n"), "\n") {
		logf(line)
	}
	if why := reaped(reapMarked(runMark{Marker: runMarker(id), Suspect: []int{cmd.Process.Pid}}, stopGrace)); why != "" {
		return "", "after the node cleanup, " + why
	}
	if err != nil {
		logf(fmt.Sprintf("pqcaton: node cleanup did not finish everywhere (%v); a node may keep %s", err, stagingPaths(id)))
		return "failed", ""
	}
	return "done", ""
}

// cleanupNotNeeded: 관측이 노드에서 시작되지 않아 노드 정리를 하지 않았다(실패가 아니다).
const cleanupNotNeeded = "not-needed"

// stagingPaths: 노드에 남을 수 있는 스테이징 폴더. 화면과 안내서가 같은 말을 쓴다.
func stagingPaths(id string) string {
	return "/tmp/pqcaton-observe-" + id
}

// runSecretFiles: 실행이 끝나면 실행 자리에서 지우는 파일. 인벤토리(접근 비밀)와 실행용 파일 · 설정이다. 임시 서명 키의 기록
// (run-keys.json)은 여기 없다: 그 폴더를 지운 뒤에만 지운다(removeRunKeys).
var runSecretFiles = []string{runInventory, "vars.json", "observe.yml", "cleanup.yml", runCheckBook, runConfigName}

// closeRun: 비밀이 실린 파일을 지우고 기록을 남긴 뒤 done을 닫는다. 실패해도 done은 닫는다.
func (r *Runner) closeRun(j *runJob) {
	// 감독이 이미 지웠어야 한다. 감독이 죽었거나 지우지 못했으면 여기서 다시 지우고, 그래도 못 지우면 「회수 필요」로 남긴다.
	if why := removeRunKeys(j.dir); why != "" {
		r.mu.Lock()
		j.m.KeysLeft = why
		r.appendLocked("pqcaton: " + why + "; no new observation starts until it is removed (restarting the screen tries again)")
		r.mu.Unlock()
	}
	for _, name := range runSecretFiles {
		if err := os.Remove(filepath.Join(j.dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			r.logf("pqcaton: could not remove %s: %v", name, err)
		}
	}
	_ = os.RemoveAll(filepath.Join(j.dir, runPluginsNone))
	r.mu.Lock()
	m := j.m
	if j.logFile != nil {
		_ = j.logFile.Close()
		j.logFile = nil
	}
	r.mu.Unlock()
	r.writeFinal(j, m)
	close(j.done)
}

// writeFinalManifest: 마지막 기록을 쓰는 함수. 시험이 쓰기 실패를 넣는다.
var writeFinalManifest = writeManifest

// writeStartManifest · writeSwapManifest: 시작할 때와 결과를 바꾸기 직전에 기록을 쓰는 함수. 시험이 쓰기 실패를 넣는다.
// 둘 다 쓰지 못하면 오류의 분류(writeFailure)만 실행 로그에 남기고 그 실행은 「실패」로 끝난다. 그 뒤의 마지막 기록은
// writeFinal의 규칙을 따른다.
var writeStartManifest, writeSwapManifest = writeManifest, writeManifest

// writeFinal: 실행의 마지막 기록을 쓴다. **쓰지 못하면 끝난 것으로 치지 않는다.** done은 닫히지만(화면이 기다리다 멈추지
// 않게) 그 실행은 「회수 필요」로 보이고, 새 관측은 받지 않는다(stuckRuns · startRun). 디스크에는 「실행 중」 기록이 남아,
// 화면을 다시 시작하면 시작 때의 복구가 마무리한다. 실행 자리가 없어진 것도 쓰지 못한 것이다.
func (r *Runner) writeFinal(j *runJob, m runManifest) {
	err := errRunFolderGone
	if isDir(j.dir) {
		err = writeFinalManifest(j.dir, m)
	}
	if err == nil {
		return
	}
	why := writeFailure(err)
	r.mu.Lock()
	j.unrecorded = why
	if r.job == j {
		r.appendLocked("pqcaton: the final run record could not be written (" + why + "); no new observation starts until the screen is restarted, which recovers it")
	}
	r.mu.Unlock()
}

// recordRecovered: 시작 때 복구가 바꾼 기록을 쓴다(writeFinal과 같은 규칙). 쓰지 못하면 그 실행을 「회수 필요」로 세어 새 관측을
// 받지 않고, 디스크의 옛 기록은 그대로 두어 다음 시작이 다시 복구한다.
func (r *Runner) recordRecovered(dir string, m runManifest, logf func(string)) bool {
	if err := writeFinalManifest(dir, m); err != nil {
		why := writeFailure(err)
		r.mu.Lock()
		if r.unrecorded == nil {
			r.unrecorded = map[string]string{}
		}
		r.unrecorded[m.ID] = why
		r.mu.Unlock()
		logf("pqcaton: the recovered run record could not be written (" + why + "); no new observation starts until the screen is restarted")
		return false
	}
	return true
}

// writeFailure: 기록 쓰기 오류를 화면과 로그에 보일 안전한 분류로. 오류의 원문(경로 등)은 보이지 않는다.
func writeFailure(err error) string {
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "no space left on the disk"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, syscall.EROFS):
		return "read-only file system"
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errRunFolderGone):
		return "the run folder is gone"
	}
	return "the write failed"
}

// errRunFolderGone: 마지막 기록을 쓸 실행 자리가 없어졌다.
var errRunFolderGone = errors.New("the run folder is gone")

// collectorOf: 결과 파일의 종류(이름 끝)와 그 파일을 낸 수집기.
var collectorOf = map[string]string{
	"-openssl.json": "openssl-collector", "-net.json": "network-collector",
	"-jca.jsonl": "jvm-collector", "-cng.json": "cng-collector",
}

// expectedResults: 받은 세대가 지금 결과가 될 만한가. 노드마다 있어야 하는 결과(Linux는 OpenSSL과 네트워크, Windows는
// CNG. JCA는 JVM이 있는 노드에서만 나온다)가 다 왔는지 보고, **받은 파일을 모두 상류 디코더로 읽어** 깨진 것이 없는지,
// 봉투의 노드가 그 별칭의 노드인지, 수집기가 파일 종류와 맞는지 본다. 하나라도 어긋나면 그 까닭을 missing에 적는다
// (세대는 partial로 간다). 빈 파일은 지우고 받은 것으로 치지 않는다.
//
// **서명도 본다.** 결과마다 신뢰할 공개 키(trusted)로 상류 sign.VerifyBound를 돌린다(적재 `pqcota-ingest`와 같은 판정). 하나라도
// 서명 검증을 지나지 못하면 그 까닭(signatureProblem)을 missing에 적어 세대 전체를 지금 결과로 쓰지 않는다. 통과한 결과는
// 맞은 키의 지문을 signed에 적는다(화면 로그). digests는 확인을 모두 통과한 파일마다 **확인에 쓴 바이트**의 SHA-256이다(세대의
// 기록이 남기는 지문).
func expectedResults(dir string, slots []runSlot, trusted collectorVerify) (files, missing, signed []string, digests map[string]string) {
	digests = map[string]string{}
	if trusted.State != KeyOK {
		missing = append(missing, "the trusted collector public keys cannot be used ("+string(trusted.State)+"), so no signature could be checked")
	}
	byAlias := map[string]runSlot{}
	for _, sl := range slots {
		byAlias[sl.Alias] = sl
	}
	ents, _ := os.ReadDir(dir)
	have := map[string]bool{}
	for _, e := range ents {
		name := e.Name()
		fi, err := e.Info()
		if err != nil || strings.HasPrefix(name, ".") {
			continue
		}
		if !fi.Mode().IsRegular() {
			missing = append(missing, name+": not a plain file")
			continue
		}
		if fi.Size() == 0 {
			_ = os.Remove(filepath.Join(dir, name))
			continue
		}
		files = append(files, name)
		var alias, kind string
		for suf := range collectorOf {
			if strings.HasSuffix(name, suf) {
				alias, kind = strings.TrimSuffix(name, suf), suf
			}
		}
		sl, ok := byAlias[alias]
		if !ok {
			missing = append(missing, name+": not a result this run asked for")
			continue
		}
		label := sl.Node + " (" + strings.TrimPrefix(strings.TrimSuffix(strings.TrimSuffix(kind, ".json"), ".jsonl"), "-") + ")"
		if sl.From != "" {
			// 이어 받은 결과다. 복구 안내가 어느 노드를 다시 골라 관측하면 되는지 보이게 한다.
			label += " carried over from run " + sl.Run
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			missing = append(missing, label+": "+err.Error())
			continue
		}
		res, flaws := resultio.Decode(b)
		switch {
		case len(flaws) > 0:
			missing = append(missing, label+": not a collection result ("+flaws[0].Error()+")")
			continue
		case len(res) == 0:
			missing = append(missing, label+": no collection result in it")
			continue
		}
		bad := ""
		for _, r := range res {
			env := r.GetEnvelope()
			if env.GetTargetNodeId() != sl.Node {
				bad = fmt.Sprintf("for node %q, not this node", env.GetTargetNodeId())
				break
			}
			if env.GetCollectorId() != collectorOf[kind] {
				bad = fmt.Sprintf("from %q, not %s", env.GetCollectorId(), collectorOf[kind])
				break
			}
		}
		if bad == "" && trusted.State == KeyOK {
			var fps []string
			for _, r := range res {
				why, fp := signatureProblem(trusted.Keys, r)
				if why != "" {
					bad = why
					break
				}
				if !contains(fps, fp) {
					fps = append(fps, fp)
				}
			}
			if bad == "" {
				signed = append(signed, fmt.Sprintf("pqcaton: %s: signature checked (key %s)", label, strings.Join(fps, ", ")))
			}
		}
		if bad != "" {
			missing = append(missing, label+": "+bad)
			continue
		}
		have[name] = true
		digests[name] = digest(b)
	}
	sort.Strings(files)
	for _, sl := range slots {
		need := []string{"-openssl.json", "-net.json"}
		if sl.OS == inventory.OSWindows {
			need = []string{"-cng.json"}
		}
		for _, suf := range need {
			if !have[sl.Alias+suf] && !isFile(filepath.Join(dir, sl.Alias+suf)) {
				missing = append(missing, sl.Node+" ("+strings.TrimPrefix(strings.TrimSuffix(suf, ".json"), "-")+")")
			}
		}
	}
	sort.Strings(missing)
	return files, missing, signed, digests
}

// collectorLogs: 수집기가 표준 오류로 남긴 것을 실행 로그에 옮긴다(노드 · 수집기마다). 서명 작업은 no_log라 Ansible 출력에는
// 실패 까닭이 나오지 않는다. 상류 수집기는 오류에 키를 싣지 않고, 실리더라도 로그 가림이 지운다.
func (r *Runner) collectorLogs(j *runJob) {
	dir := filepath.Join(j.dir, runCollectorLogs)
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	byAlias := map[string]string{}
	for _, sl := range j.m.Nodes {
		byAlias[sl.Alias] = sl.Node
	}
	for _, e := range ents {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		text := strings.TrimSpace(string(b))
		if err != nil || text == "" {
			continue
		}
		alias, kind, _ := strings.Cut(strings.TrimSuffix(e.Name(), ".txt"), "-")
		node := byAlias[alias]
		if node == "" {
			node = alias
		}
		for _, line := range strings.Split(text, "\n") {
			r.logf("pqcaton: %s (%s) collector: %s", node, kind, line)
		}
	}
}

func writeManifest(dir string, m runManifest) error {
	return writeManifestAs(filepath.Join(dir, runManifestFile), m)
}

func writeManifestAs(p string, m runManifest) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// ── 멈추기 · 끝내기 · 다시 시작 ────────────────────────────────────────────

// Stop — 돌고 있는 관측을 멈춘다. 프로세스 묶음에 끝내라고 알리고, stopGrace 안에 끝나지 않으면 강제로
// 끝낸다. 정리가 끝났음을 알리는 채널을 돌려준다(돌고 있지 않으면 nil).
func (r *Runner) Stop() <-chan struct{} {
	r.mu.Lock()
	j := r.job
	if j == nil || j.m.State != StateRunning || j.cmd == nil || j.cmd.Process == nil {
		r.mu.Unlock()
		return nil
	}
	j.stopRequested = true
	cmd, done := j.cmd, j.done
	r.appendLocked("pqcaton: stop requested")
	r.mu.Unlock()
	terminate(cmd)
	go func() {
		select {
		case <-done:
		case <-time.After(stopGrace):
			kill(cmd)
		}
	}()
	return done
}

// Shutdown — 부르는 쪽(화면)이 끝날 때 부른다. 실행을 멈추고 **정리까지 끝나기를 기다린다** — 먼저 끝나면 Ansible 자식과
// 비밀이 실린 인벤토리가 남는다. 강제로 끝낸 뒤에도 마냥 기다리지는 않는다(그때 남은 것은 다음 시작이 지운다).
func (r *Runner) Shutdown() {
	done := r.Stop()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(stopGrace + cleanupLimit + 5*time.Second):
		fmt.Fprintln(r.log(), "observation: did not finish cleaning up; the next start removes what is left")
	}
}

// Recover — 부르는 쪽(화면)이 시작할 때 부른다. 화면이 실행 도중에 비정상으로 끝나 남은 자리를 마친다.
//
//  1. 감독이 아직 살아 있으면(기록의 PID와 시작 시각이 같으면) 마무리를 하고 있는 것이다. 끝나기를 기다리고, 너무
//     오래 걸리면 끝내라고 알리고, 그래도 남으면 강제로 끝낸다. 감독의 기록이 없으면 Ansible도 뜬 적이 없다.
//  2. 이 실행의 표지를 가진 프로세스를 모두 찾아 끝낸다(감독이 강제로 죽어 Ansible이나 그 자식이 남은 경우).
//     **끝내지 못하면 아무것도 지우거나 옮기지 않는다** — 그 프로세스가 아직 실행 자리를 쓸 수 있다. 「회수 필요」로
//     적고 새 관측 시작을 막으며, 화면이 PID와 스테이징 폴더를 보인다.
//  3. 감독이 이미 마무리했으면 그대로 둔다. 아니면 results/와 맞바꾸던 중이었는지 가려 마치거나, 남은 인벤토리로
//     노드 정리를 시도하고, 인벤토리를 지우고, 받던 것을 partial/로 격리하고, 「중단됨」으로 적는다.
//
// 가장 최근 실행을 화면에 보일 상태로 둔다.
func (r *Runner) Recover() {
	ents, err := os.ReadDir(r.runsDir())
	if err != nil {
		return
	}
	var last *runJob
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(r.runsDir(), e.Name())
		m := readManifest(dir, e.Name())
		logf := func(line string) {
			fmt.Fprintf(r.log(), "observation %s: %s\n", m.ID, line)
			appendRunLog(dir)(line)
		}
		// 임시 서명 키가 남았으면 먼저 지운다. 실행 상태와 따로 다룬다: 지우지 못하면 KeysLeft로 남겨 새 관측을 막는다.
		// 감독이 아직 살아 있으면 그가 지울 차례이므로 기다린 뒤에 한다.
		if isFile(filepath.Join(dir, runKeysVars)) || m.KeysLeft != "" {
			waitSupervisor(dir, logf)
			why := removeRunKeys(dir)
			if why != m.KeysLeft {
				m.KeysLeft = why
				if r.recordRecovered(dir, m, logf) && why == "" {
					logf("pqcaton: removed the temporary signing keys the interrupted run left")
				}
			}
			if why != "" {
				logf("pqcaton: " + why + "; no new observation starts until it is removed")
			}
		}
		_, invErr := os.Stat(filepath.Join(dir, runInventory))
		switch {
		case m.State == StateDone && m.PreviousPending:
			if err := finishSwap(dir); err == nil {
				m.PreviousPending = false
				if r.recordRecovered(dir, m, logf) {
					logf("pqcaton: the earlier results are now kept in previous/")
				}
			}
		case m.State == StateRunning || m.State == StateStuck || invErr == nil:
			waitSupervisor(dir, logf)
			mark := runMark{Marker: runMarker(m.ID)}
			if rec := readSupervisor(dir); rec != nil {
				mark.Suspect = []int{rec.PGID}
			}
			if left, err := findMarked(mark); err == nil && len(left) > 0 {
				var pids []int
				for _, p := range left {
					pids = append(pids, p.PID)
				}
				logf(fmt.Sprintf("pqcaton: stopping processes %v left by the interrupted run", pids))
			}
			stuck, err := reapMarked(mark, stopGrace)
			if why := reaped(stuck, err); why != "" {
				m.State, m.Stuck, m.StuckProcs, m.StuckWhy = StateStuck, pidsOf(stuck), stuckProcs(stuck), why
				r.recordRecovered(dir, m, logf)
				logf("pqcaton: " + why + "; nothing was cleaned up. Stop them, then restart the screen")
				break
			}
			m = readManifest(dir, e.Name()) // 감독이 마무리했으면 그 기록을 따른다
			_, invErr = os.Stat(filepath.Join(dir, runInventory))
			if m.State != StateRunning && m.State != StateStuck && invErr != nil {
				break
			}
			m.Stuck, m.StuckProcs, m.StuckWhy = nil, nil, ""
			if cur := r.resultsManifest(); m.Swapping && cur != nil && cur.ID == m.ID {
				// 교환은 끝났다. 새 결과가 지금 결과다. 받은 수와 이어 받은 수는 지금 세대의 기록을 따른다.
				m.State, m.Swapping = StateDone, false
				m.Received, m.CarriedFiles = cur.Received, cur.CarriedFiles
				if err := finishSwap(dir); err != nil {
					m.PreviousPending = true
				}
				logf("pqcaton: the screen stopped right after the results became current; finished keeping the earlier results")
			} else {
				m.Swapping = false
				if invErr == nil {
					cleaned, why := runCleanup(dir, m.ID, r.ansible(), logf)
					if why != "" {
						m.State, m.StuckWhy = StateStuck, why
						r.recordRecovered(dir, m, logf)
						logf("pqcaton: " + why + "; nothing was cleaned up. Stop them, then restart the screen")
						break
					}
					m.NodeCleanup = cleaned
				} else if m.NodeCleanup == "" {
					m.NodeCleanup = "failed"
					if !remoteStarted(dir, m) {
						m.NodeCleanup = cleanupNotNeeded
					}
				}
				if isDir(filepath.Join(dir, "next")) {
					_ = os.Rename(filepath.Join(dir, "next"), filepath.Join(dir, "partial"))
				}
				m.State = StateInterrupted
				logf("pqcaton: interrupted when the screen stopped; the inventory was removed")
			}
			removeRunSecrets(dir)
			r.recordRecovered(dir, m, logf)
		}
		if last == nil || m.Started.After(last.m.Started) {
			j := &runJob{m: m, dir: dir, done: make(chan struct{})}
			close(j.done)
			if b, err := os.ReadFile(filepath.Join(dir, runLog)); err == nil {
				lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
				if len(lines) > maxLogLines {
					j.dropped, lines = len(lines)-maxLogLines, lines[len(lines)-maxLogLines:]
				}
				j.log = lines
			}
			last = j
		}
	}
	r.mu.Lock()
	r.job = last
	r.mu.Unlock()
}

// readManifest: 실행 기록. 읽지 못하면 이름만 채운 빈 기록이다.
func readManifest(dir, name string) runManifest {
	var m runManifest
	if b, err := os.ReadFile(filepath.Join(dir, runManifestFile)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m.ID == "" {
		m.ID = name
	}
	return m
}

// supervisorWait: 살아 있는 감독이 스스로 마무리하기를 기다리는 시간(노드 정리 시간을 넉넉히 준다). 시험이 줄인다.
var supervisorWait = stopGrace + cleanupLimit + 10*time.Second

// waitSupervisor: 기록의 감독이 살아 있으면(PID와 시작 시각이 같으면) 끝나기를 기다리고, 그래도 남으면 끝내라고 알리고,
// 마지막에는 강제로 끝낸다. 같은 PID가 다른 프로세스에 다시 쓰였으면 건드리지 않는다.
func waitSupervisor(dir string, logf func(string)) {
	rec := readSupervisor(dir)
	if rec == nil || rec.PID <= 0 || rec.Start == "" {
		return
	}
	alive := func() bool { cur, err := procStart(rec.PID); return err == nil && cur == rec.Start }
	if !alive() {
		return
	}
	logf(fmt.Sprintf("pqcaton: the supervisor (pid %d) of the interrupted run is still finishing; waiting for it", rec.PID))
	for _, step := range []struct {
		signal bool
		force  bool
		limit  time.Duration
	}{{false, false, supervisorWait}, {true, false, stopGrace}, {true, true, 5 * time.Second}} {
		if step.signal {
			_ = signalProc(markedProc{PID: rec.PID, Start: rec.Start}, step.force)
		}
		deadline := time.Now().Add(step.limit)
		for alive() && time.Now().Before(deadline) {
			time.Sleep(100 * time.Millisecond)
		}
		if !alive() {
			return
		}
	}
}

// reapMarked: 화면 쪽에서 표지 프로세스를 끝내는 함수. 시험이 끝내지 못하는 경우를 주입한다.
var reapMarked = reapRun

// resultsManifest: results/가 지금 어느 실행의 결과인가(그 실행의 기록). 관측을 돌린 적이 없으면 nil이다.
func (r *Runner) resultsManifest() *runManifest {
	b, err := os.ReadFile(filepath.Join(r.cfg.ResultsDir, currentMark))
	if err != nil {
		return nil
	}
	var m runManifest
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return &m
}

func runID() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return time.Now().UTC().Format("20060102T150405") + "-" + hex.EncodeToString(b), nil
}
