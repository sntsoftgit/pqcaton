// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// CallbackPlugin — 실행 자리에 놓는 전용 callback. 표준 출력용이라 불러오지 못하면 Ansible이 첫 작업 전에 멈춘다.
//
//go:embed callback/pqcaton_events.py
var CallbackPlugin []byte

// CallbackName — 설정의 stdout_callback에 적는 이름. 파일 이름도 이것이다.
const CallbackName = "pqcaton_events"

// GatherTask — play마다 Ansible이 먼저 돌리는 작업의 이름. 읽기만 한다.
const GatherTask = "Gathering Facts"

// 감독이 실행을 끝낸 까닭. 비면 Ansible이 스스로 끝났다.
const (
	EndStall    = "stall"     // 어떤 노드가 작업을 시작한 뒤 상한 동안 결과가 없었다
	EndStopped  = "stopped"   // 운영자가 중지했다
	EndOrphaned = "orphaned"  // 화면이 사라졌다
	EndNotReady = "not-ready" // callback의 준비 신호를 받지 못해 원격 작업을 허용하지 않았다
	EndLost     = "lost"      // 감독이 결과를 남기지 못하고 끝났다(다음 시작이 적는다)
	EndRecord   = "record"    // callback이 기록을 더 쓰지 못해 실행을 끝냈다(ExitRecord)
	EndNoGrant  = "no-grant"  // 적용 권한을 소비하지 못해 원격 작업을 허용하지 않았다(없음 · 이미 쓰임 · 만료 · 입력이 다름)
	// EndNotAllowed: 권한을 소비했지만 허용을 전하지 못했다. 원격 작업은 없었고 권한은 소비된 채다.
	EndNotAllowed = "not-allowed"
	// EndVersion: 부를 ansible-playbook이 지원하는 판이 아니거나 판을 읽을 수 없어 띄우지 않았다.
	EndVersion = "ansible-version"
)

// ExitRecord — callback이 기록을 쓰지 못해 Ansible을 끝낼 때의 종료 코드. 감독이 이것을 EndRecord로 적는다.
const ExitRecord = 251

// Result — 감독이 실행 끝에 적는 것.
type Result struct {
	Exit   int       `json:"exit"`
	Reason string    `json:"reason,omitempty"`
	Ended  time.Time `json:"ended"`
}

// 작업 하나의 결과.
const (
	TaskOK          = "ok"
	TaskChanged     = "changed"
	TaskFailed      = "failed"
	TaskSkipped     = "skipped"
	TaskUnreachable = "unreachable"
	TaskNoResult    = "no-result"   // 시작은 기록됐고 결과는 없다
	TaskNotStarted  = "not-started" // 시작이 기록되지 않았다
)

// 실패한 까닭(이슈 #12). callback이 failed · unreachable 결과에 붙이는 닫힌 목록이다. Ansible과 컨트롤러의 ssh가 내는 정해진 문장과
// 결과의 칸 구조로만 고르고, 메시지는 기록하지 않는다. 문장은 ansible-core 2.16.3으로 실측했다(testdata/ansible-core-2.16.3-failures.jsonl).
const (
	ReasonBecomePassword = "become-password" // 권한 상승(sudo)이 비밀번호를 요구함. 노드의 sudoers(NOPASSWD)
	ReasonBecomeFailed   = "become-failed"   // 그 밖의 권한 상승 실패(틀린 sudo 비밀번호 등). 노드의 sudo 설정
	ReasonSSHPassMissing = "sshpass-missing" // 비밀번호 접속인데 컨트롤러에 sshpass가 없음
	ReasonAuth           = "auth"            // SSH 인증 거부(비밀번호 · 키 · 계정)
	ReasonHostKey        = "host-key"        // 호스트 키 검증 실패(모름 · 바뀜). 컨트롤러의 known_hosts
	ReasonConnect        = "connect"         // 연결 거부 · 이름 풀이 실패
	ReasonTimeout        = "timeout"         // 접속이나 작업이 시간 안에 끝나지 않음
	ReasonModule         = "module"          // 접속과 권한 상승은 됐고 모듈이 노드에서 실패함
	ReasonOther          = "other"           // 위에 들지 않음. Ansible을 직접 돌려 확인한다
)

// Reasons — 실패 까닭의 닫힌 목록.
var Reasons = []string{ReasonBecomePassword, ReasonBecomeFailed, ReasonSSHPassMissing, ReasonAuth, ReasonHostKey, ReasonConnect,
	ReasonTimeout, ReasonModule, ReasonOther}

// readReason — 기록의 까닭 칸을 읽는다. 없으면(옛 기록) 빈 값, 목록에 없는 값은 other다.
func readReason(s string) string {
	if s == "" {
		return ""
	}
	for _, r := range Reasons {
		if s == r {
			return s
		}
	}
	return ReasonOther
}

// 건너뛴 까닭. callback이 skipped 결과에 붙인다. 이 밖의 값과 빈 값은 허용하는 건너뛰기가 아니다.
const (
	SkipCheckMode   = "check_mode"  // --check라서 돌리지 않았다
	SkipConditional = "conditional" // when이 거짓이다
	SkipOther       = "other"
)

// NodeState — 실행 기록이 말하는 노드의 상태. 재확인 결과로는 바뀌지 않는다.
type NodeState string

const (
	NodeNotRun      NodeState = "not-run"     // 이 실행이 이 노드에 아무 작업도 시작하지 않았다
	NodeDone        NodeState = "done"        // 모든 작업의 성공이 기록됐다
	NodePartial     NodeState = "partial"     // 끝난 변경 작업이 있고 뒤가 실패했거나 시작되지 않았다
	NodeFailed      NodeState = "failed"      // 실패했고 끝난 변경 작업이 없다
	NodeUnreachable NodeState = "unreachable" // 변경 작업 전에 접속하지 못했다
	NodeUnknown     NodeState = "unknown"     // 시작한 작업의 결과를 받지 못했다
	NodeSkipped     NodeState = "skipped"     // 건너뛴 작업이 있다
	// NodeUnverified: 미리 보기에서 허용한 건너뛰기만 있고 나머지는 모두 성공했다. 건너뛴 것은 확인하지 못했다([Verdict.Unverified]).
	NodeUnverified NodeState = "unverified"
)

// 노드 상태에 붙는 이유. 기록에서 근거를 댈 수 있는 것만이다. 모듈의 메시지는 어디에도 없다.
const (
	WhyUnreachable = "unreachable"
	WhyTaskFailed  = "task-failed"
	WhyStalled     = "stalled"
	WhyStopped     = "stopped"
	WhyRecordCut   = "record-cut"
	WhySkipped     = "skipped"
)

// Outcome — 실행 전체의 판정.
type Outcome string

const (
	// 미리 보기
	PreviewReady    Outcome = "ready"      // 기대한 작업이 모두 ok · changed이고 바뀔 것이 있다. 적용 권한을 낼 수 있다
	PreviewNoChange Outcome = "no-change"  // 기대한 작업이 빠짐없이 ok다. 적용할 변경이 없다
	PreviewPartial  Outcome = "incomplete" // 빠지거나 건너뛰었거나 실패했거나 기록이 온전하지 않다
	// PreviewReadyCommands: L3 명령을 뺀 나머지는 모두 확인했다. 명령은 미리 보기가 돌리지 않아 결과를 모른다. 파일이 모두 같아도 명령은
	// 적용할 때마다 돌므로 no-change가 아니다. 적용 권한을 낼 수 있다([Verdict.CanApply]).
	PreviewReadyCommands Outcome = "ready-commands"
	// 적용
	ApplyDone    Outcome = "applied"
	ApplyPartial Outcome = "not-applied"
)

// TaskVerdict · NodeVerdict · Verdict — 화면이 그리는 판정.
type TaskVerdict struct {
	Name   string
	Status string
	// Reason — Status가 failed · unreachable일 때 callback이 붙인 까닭([Reasons]). 옛 기록이면 비고, 모르는 값은 other다.
	Reason string
	// Kind — 기대한 작업의 종류([Task.Kind]). Gathering Facts는 비었다. 중간에 멈춘 노드에서 어느 L3 명령까지 끝났고(ok · changed) 어느
	// 명령이 시작되지 않았는지(not-started)를 이것과 Status로 가린다.
	Kind string
	// Unverified — 허용한 건너뛰기다. 성공한 것이 아니라 확인하지 못한 것이다.
	Unverified bool
}

// Unverified — 미리 보기(와 --check로 하는 재확인)가 확인하지 못한 작업 하나. KindCommand면 그 명령이 돌지 않았다. KindProviderCheck면
// 컨트롤러에 있는 모듈의 해시는 부르는 쪽이 검증했지만 **노드에 있는 파일의 해시는 확인하지 않았다**.
type Unverified struct {
	Node string
	// Index — 그 노드의 [NodeVerdict.Tasks]에서의 자리. 같은 이름의 작업이 여럿일 수 있다.
	Index int
	Task  string
	Kind  string
}

// EvalOptions — 부르는 쪽이 밝히는 것(이슈 #16). 비면 어떤 건너뛰기도 허용하지 않는다.
type EvalOptions struct {
	// Commands — L3 명령을 다룬다: 명령을 보이고 확인받으며, 미리 보기가 명령을 돌리지 않는다는 것을 안다.
	Commands bool
	// Verified — 기대 해시를 **배치 전에** 컨트롤러에서 검증한 provider들([Provider.ID]). 여기에 없는 provider의 확인 작업은 건너뛰면 안 된다.
	Verified []string
	// JCA — L3 명령과 JCA provider가 함께 있는 노드의 확인(이슈 #19). 그런 노드가 있는데 이것이 없거나 지금의 계획 · 플레이북과 맞지 않으면
	// 완료로 판정하지 않는다.
	JCA *JCACheck
}

type NodeVerdict struct {
	Node  string
	State NodeState
	Why   string
	// Reason — 이 노드에서 처음 failed · unreachable로 끝난 작업의 까닭. 그런 작업이 없거나 옛 기록이면 비었다.
	Reason string
	Tasks  []TaskVerdict
}

type Verdict struct {
	Check   bool
	Outcome Outcome
	// RecordWhole — 기록이 이 실행의 것이고 처음부터 끝(end)까지 이어진다.
	RecordWhole bool
	// End — 감독이 끝낸 까닭(Result.Reason).
	End string
	// Began — 기록에 실행의 시작(begin)이 있다. callback은 감독의 허용을 받은 뒤에만 이것을 쓴다. 없으면 원격 작업이 없었다.
	Began bool
	Nodes []NodeVerdict
	// Unverified — 허용한 건너뛰기의 목록. 결과가 ready나 no-change여도 있을 수 있다. 비었으면 모두 확인했거나 허용한 것이 없다.
	Unverified []Unverified
	// RegistrationUnchecked — 적용에서, L3 명령과 JCA provider가 함께 있는 노드들. **provider가 등록됐는지는 확인하지 않았다**: 파일을 놓고
	// 명령이 성공한 것까지만 안다. 등록은 재시작한 뒤 다시 관측해 jcareg.CheckRegistration으로 확인한다.
	RegistrationUnchecked []string
	// PlaybookNeeded — v0.45.0보다 앞의 판이 저장한 plays라, L3 명령과 함께 놓은 provider가 JCA의 것인지 알 수 없는 노드들. 하나라도 있으면
	// 완료로 판정하지 않는다. 그 실행의 플레이북 원문을 [ParsePlaybook]으로 다시 읽은 plays로 판정한다. 원문이 JCA면 확인도 필요하다.
	PlaybookNeeded []string
}

// CanApply — 이 미리 보기로 적용 권한을 낼 수 있는가.
func (v Verdict) CanApply() bool {
	return v.Check && (v.Outcome == PreviewReady || v.Outcome == PreviewReadyCommands)
}

type event struct {
	Seq    int      `json:"seq"`
	Run    string   `json:"run"`
	Ev     string   `json:"ev"`
	Check  bool     `json:"check"`
	Hosts  []string `json:"hosts"`
	Task   string   `json:"task"`
	Name   string   `json:"name"`
	Host   string   `json:"host"`
	Status string   `json:"status"`
	Reason string   `json:"reason"`
	Skip   string   `json:"skip"`
}

// Header — 감독이 기록 파일을 만들며 쓰는 첫 줄. callback은 이 파일에 덧붙이기만 한다.
func Header(run string) []byte {
	b, _ := json.Marshal(map[string]any{"seq": 0, "run": run, "ev": "open"})
	return append(b, '\n')
}

// Ready — 기록에 이 실행의 준비 신호(둘째 줄)가 있는가. 감독은 이것을 본 뒤에만 실행을 허용한다.
func Ready(record []byte, run string) bool {
	lines := strings.Split(string(record), "\n")
	if len(lines) < 3 { // 두 줄과 끝의 빈 조각
		return false
	}
	var e event
	return json.Unmarshal([]byte(lines[1]), &e) == nil && e.Seq == 1 && e.Run == run && e.Ev == "ready"
}

// Pending — 시작은 기록됐고 결과가 없는 (노드, 작업 순번)들. 감독이 상한을 잴 때 쓴다. 키는 "노드\x00작업 ID"다.
func Pending(record []byte) []string {
	open := map[string]bool{}
	var order []string
	for _, line := range strings.Split(string(record), "\n") {
		var e event
		if line == "" || json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		k := e.Host + "\x00" + e.Task
		switch e.Ev {
		case "start":
			if !open[k] {
				open[k] = true
				order = append(order, k)
			}
		case "result":
			delete(open, k)
		}
	}
	var out []string
	for _, k := range order {
		if open[k] {
			out = append(out, k)
		}
	}
	return out
}

// Evaluate — 실행 기록에서 판정을 낸다. 기대하는 것(plays)은 실행 전에 플레이북에서 읽어 둔 것이다.
//
// **기록이 이 실행의 것인지부터 본다.** 줄마다 run이 이 실행의 ID이고 순번이 0부터 이어져야 한다. 어긋난 줄부터는 읽지
// 않는다. 그래서 같은 계획 · 같은 노드 · 같은 작업을 앞서 미리 본 기록으로는 이 실행을 승인할 수 없다.
//
// res가 nil이면 감독이 결과를 남기지 못한 것이다(EndLost).
//
// L3 명령이나 provider 모듈이 든 플레이북은 [EvaluateWith]로 판정한다. 여기서는 기록이 모두 성공이어도 PreviewPartial · ApplyPartial이고,
// 건너뛴 작업은 하나도 허용하지 않는다. 노드의 상태는 어느 쪽이든 기록에 적힌 대로다.
func Evaluate(run string, check bool, plays []Play, record []byte, res *Result) Verdict {
	return EvaluateWith(run, check, plays, record, res, EvalOptions{})
}

// EvaluateWith — [Evaluate]와 같고, 미리 보기에서 아래 두 건너뛰기를 허용한다(이슈 #16). 작업의 종류와 기록의 skip이 모두 맞아야 한다.
//
//	KindCommand        check_mode    opt.Commands
//	KindProviderCheck  conditional   그 provider가 opt.Verified에 있다
//
// 지원하지 않는 작업([Task.Why])이 하나라도 있으면 기록이 모두 성공이어도 완료로 판정하지 않는다: L3 명령은 opt.Commands, provider 작업은 그
// provider가 opt.Verified에 있어야 풀리고(적용에서도 같다), L3 노드의 JCA provider는 opt.JCA의 확인까지 맞아야 풀린다. 앞 판이 저장해
// 원문을 알 수 없는 L3 · provider 노드도 완료로 판정하지 않는다([Verdict.PlaybookNeeded]). 다른 까닭은 풀리지 않는다. 수동 단계는 plays에 없으므로 [Playbook.UnsupportedFor]로
// 먼저 가른다.
//
// 적용(check가 false)에서는 이 둘도 허용하지 않는다: 명령과 노드의 해시 확인까지 성공이 기록돼야 ApplyDone이다.
func EvaluateWith(run string, check bool, plays []Play, record []byte, res *Result, opt EvalOptions) Verdict {
	v := Verdict{Check: check}
	if res == nil {
		res = &Result{Exit: -1, Reason: EndLost}
	}
	v.End = res.Reason

	status := make([][]string, len(plays))
	reasons := make([][]string, len(plays))
	skips := make([][]string, len(plays))
	for i, p := range plays {
		status[i] = make([]string, len(p.Tasks)+1)
		reasons[i] = make([]string, len(p.Tasks)+1)
		skips[i] = make([]string, len(p.Tasks)+1)
		for j := range status[i] {
			status[i][j] = TaskNotStarted
		}
	}
	name := func(pi, ti int) string {
		if ti == 0 {
			return GatherTask
		}
		return plays[pi].Tasks[ti-1].Name
	}

	// damaged — 읽을 수 없는 줄이 있다(깨졌거나, 순번이 끊겼거나, 다른 실행의 것이거나, 기대와 다른 내용이다). 그 뒤에 무엇이
	// 있었는지 알 수 없으므로, 사건이 없는 노드도 「실행하지 않음」이라고 하지 못한다. 줄 끝에서 끊긴 것(쓰다 만 끝줄)은 damaged가
	// 아니다: 거기까지가 기록의 전부다.
	whole, sawEnd, began, checkSeen, damaged := true, false, false, false, false
	pi, ti := -1, -1
	lines := strings.Split(string(record), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	} else {
		whole = false // 끝줄이 줄바꿈으로 끝나지 않았다
		if n > 0 {
			lines = lines[:n-1]
		}
	}
	for i, line := range lines {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil || e.Seq != i || e.Run != run || sawEnd {
			whole, damaged = false, true
			break
		}
		bad := false
		switch e.Ev {
		case "open":
			bad = i != 0
		case "ready":
			bad = i != 1
		case "begin":
			bad = i != 2
			began, checkSeen = true, e.Check
		case "play":
			pi, ti = pi+1, -1
			bad = !began || pi >= len(plays) || len(e.Hosts) != 1 || e.Hosts[0] != plays[pi].Node
		case "task":
			// **작업을 알린 줄부터 「보냈을 수 있다」로 본다.** Ansible은 작업을 알린 뒤(v2_playbook_on_task_start)에야 노드에
			// 보낼 차례에 넣는다. callback은 이 줄을 디스크에 내린 뒤에 돌아오고, 쓰지 못하면 실행을 끝낸다. 그래서 이 줄이 없는
			// 작업은 보내지지 않았다. 이 줄 뒤에 기록이 끊겼으면 보내졌는지 알 수 없다.
			ti++
			bad = pi < 0 || pi >= len(plays) || ti >= len(status[pi]) || e.Name != name(pi, ti)
			if !bad {
				status[pi][ti] = TaskNoResult
			}
		case "start":
			bad = pi < 0 || ti < 0 || e.Host != plays[pi].Node || status[pi][ti] != TaskNoResult
		case "result":
			bad = pi < 0 || ti < 0 || e.Host != plays[pi].Node || status[pi][ti] != TaskNoResult
			if !bad {
				switch e.Status {
				case TaskOK, TaskChanged:
					status[pi][ti] = e.Status
				case TaskSkipped:
					status[pi][ti], skips[pi][ti] = e.Status, e.Skip
				case TaskFailed, TaskUnreachable:
					status[pi][ti], reasons[pi][ti] = e.Status, readReason(e.Reason)
				default:
					bad = true
				}
			}
		case "end":
			sawEnd = true
		default:
			bad = true
		}
		if bad {
			whole, damaged = false, true
			break
		}
	}
	v.RecordWhole = whole && sawEnd && began && checkSeen == check
	v.Began = began
	// 「실행하지 않음」의 근거: 기록이 읽을 수 있는 데까지가 전부이고(damaged가 아니고) 한 줄이라도 있거나, 감독이 원격 작업을
	// 허용하지 않았다. 근거는 순서다: callback은 감독의 허용을 받기 전에는 아무것도 시작하지 않고, play와 작업을 알리는 줄을
	// 디스크에 내린 뒤에야 Ansible이 그 작업을 노드에 보내며, 쓰지 못하면 보내기 전에 실행이 끝난다. 그래서 온전히 읽히는 기록에
	// 알린 줄이 없는 작업은 보내지지 않았다. 읽을 수 없는 줄이 있으면 이 근거가 서지 않는다.
	evidence := (!damaged && len(lines) > 0) || res.Reason == EndNotReady || res.Reason == EndNoGrant || res.Reason == EndNotAllowed || res.Reason == EndVersion

	// tolerated — 이 건너뛰기를 허용하는가. j는 Gathering Facts가 0인 자리다.
	tolerated := func(i, j int) bool {
		if !check || j == 0 || status[i][j] != TaskSkipped {
			return false
		}
		switch t := plays[i].Tasks[j-1]; t.Kind {
		case KindCommand:
			return opt.Commands && skips[i][j] == SkipCheckMode
		case KindProviderCheck:
			return skips[i][j] == SkipConditional && slices.Contains(opt.Verified, t.Provider)
		}
		return false
	}

	// supported — 부르는 쪽이 다루지 않는 작업이 하나도 없는가. 있으면 기록이 모두 성공이어도 완료로 판정하지 않는다.
	supported := true
	for _, p := range plays {
		if p.sourceless() {
			supported = false
			v.PlaybookNeeded = append(v.PlaybookNeeded, p.Node)
		}
		jca := false
		for _, t := range p.Tasks {
			jca = jca || t.Why == WhyJCA
			supported = supported && (t.Why == "" || t.Why == WhyL3 && opt.Commands ||
				(t.Why == WhyProvider || t.Why == WhyJCA) && slices.Contains(opt.Verified, t.Provider))
		}
		if jca && !check {
			v.RegistrationUnchecked = append(v.RegistrationUnchecked, p.Node)
		}
	}
	if slices.ContainsFunc(plays, func(p Play) bool {
		return slices.ContainsFunc(p.Tasks, func(t Task) bool { return t.Why == WhyJCA })
	}) {
		supported = supported && opt.JCA.verify(plays) == nil
	}

	allDone, anyChanged, commands := true, false, false
	for i, p := range plays {
		nv := NodeVerdict{Node: p.Node}
		has := map[string]bool{}
		doneChange, unverified := false, false
		for j, st := range status[i] {
			tv := TaskVerdict{Name: name(i, j), Status: st, Reason: reasons[i][j], Unverified: tolerated(i, j)}
			if j > 0 {
				tv.Kind = p.Tasks[j-1].Kind
			}
			commands = commands || tv.Kind == KindCommand
			nv.Tasks = append(nv.Tasks, tv)
			if tv.Unverified {
				unverified = true
				v.Unverified = append(v.Unverified, Unverified{Node: p.Node, Index: j, Task: tv.Name, Kind: tv.Kind})
				continue
			}
			if nv.Reason == "" && (st == TaskFailed || st == TaskUnreachable) {
				nv.Reason = reasons[i][j]
			}
			has[st] = true
			if j > 0 && (st == TaskOK || st == TaskChanged) {
				doneChange = true
			}
			anyChanged = anyChanged || st == TaskChanged
		}
		onlyGood := !has[TaskFailed] && !has[TaskSkipped] && !has[TaskUnreachable] && !has[TaskNoResult]
		switch {
		case onlyGood && !has[TaskNotStarted] && unverified:
			nv.State = NodeUnverified
		case onlyGood && !has[TaskNotStarted]:
			nv.State = NodeDone
		case onlyGood && !has[TaskOK] && !has[TaskChanged] && evidence:
			nv.State = NodeNotRun
		case onlyGood && !has[TaskOK] && !has[TaskChanged]:
			nv.State, nv.Why = NodeUnknown, WhyRecordCut
		case has[TaskNoResult]:
			nv.State, nv.Why = NodeUnknown, cutWhy(res.Reason)
		case has[TaskUnreachable] && !doneChange:
			nv.State, nv.Why = NodeUnreachable, WhyUnreachable
		case has[TaskUnreachable]:
			nv.State, nv.Why = NodePartial, WhyUnreachable
		case has[TaskFailed] && doneChange:
			nv.State, nv.Why = NodePartial, WhyTaskFailed
		case has[TaskFailed]:
			nv.State, nv.Why = NodeFailed, WhyTaskFailed
		case has[TaskSkipped]:
			nv.State, nv.Why = NodeSkipped, WhySkipped
		case evidence && (res.Reason == EndStall || res.Reason == EndStopped || res.Reason == EndOrphaned):
			// 작업 사이에서 감독이 끝냈다. 시작이 기록되지 않은 작업은 시작되지 않았다.
			nv.State, nv.Why = NodePartial, WhyStopped
		case evidence && res.Reason == EndRecord:
			// 작업 사이에서 callback이 기록을 쓰지 못해 끝냈다. 기록된 성공까지만 인정한다.
			nv.State, nv.Why = NodePartial, WhyRecordCut
		default:
			// 기록이 작업 사이에서 끊겼다. 뒤 작업이 기록 없이 돌았는지 알 수 없다.
			nv.State, nv.Why = NodeUnknown, WhyRecordCut
		}
		allDone = allDone && (nv.State == NodeDone || nv.State == NodeUnverified)
		v.Nodes = append(v.Nodes, nv)
	}

	good := supported && v.RecordWhole && res.Exit == 0 && res.Reason == "" && allDone && len(plays) > 0
	switch {
	case check && good && commands:
		v.Outcome = PreviewReadyCommands
	case check && good && anyChanged:
		v.Outcome = PreviewReady
	case check && good:
		v.Outcome = PreviewNoChange
	case check:
		v.Outcome = PreviewPartial
	case good:
		v.Outcome = ApplyDone
	default:
		v.Outcome = ApplyPartial
	}
	return v
}

func cutWhy(end string) string {
	switch end {
	case EndStall:
		return WhyStalled
	case EndStopped, EndOrphaned:
		return WhyStopped
	}
	return WhyRecordCut
}
