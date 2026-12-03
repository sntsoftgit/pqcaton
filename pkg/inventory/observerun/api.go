// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package observerun — 01 관측의 실행부. 고객망의 노드에 SSH로 붙어 공식 수집기를 돌리고(Ansible), 멈추고, 노드를 정리하고,
// 받은 결과를 확인해(서명 포함) 작업 폴더의 results/와 맞바꾼다. 화면은 이 패키지를 불러 요청을 넘기고 상태를 그린다.
//
// **고객망에서 실제로 하는 일은 모두 여기 있다.** 노드에 보내는 플레이북, 실행용 인벤토리, Ansible 설정과 환경의 격리, 임시
// 서명 키, 노드 점검(sudo 기록 정책), 프로세스 회수, 결과의 서명 검증과 교체, 비정상 종료 뒤의 복구다. 화면 쪽에는 시작 · 중지
// 요청과 확인, 시작 전 점검의 표시, 페이지 이동만 남는다.
//
// 실행 하나는 작업 폴더의 observations/<실행 ID>/ 에 기록(manifest.json)과 로그를 남긴다. 기록의 모양은 화면 서버 안에 있던
// 때와 같다. 이미 디스크에 있는 기록을 그대로 읽는다.
package observerun

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
)

// Config — 실행부가 부르는 쪽에서 받는 것. 실제 배포에서 부르는 쪽이 정해야 하는 값만 있다.
type Config struct {
	// ResultsDir — 작업 폴더의 results/. 실행 자리는 그 옆의 observations/다(같은 파일 시스템이어야 맞바꿀 수 있다).
	ResultsDir string
	// Collectors — 확인한 공식 수집기 폴더(아키텍처별 실행 파일과 collector.jar).
	Collectors string
	// CollectorKeys · CollectorVerify — 수집기 서명 키 폴더(<수집기 ID>.key)와 신뢰할 공개 키 파일. KeyHome — 키가 들어가면 안 되는
	// 작업 폴더.
	CollectorKeys, CollectorVerify, KeyHome string
	// LoadHosts — 접근 정보. **실행 직전에 다시 읽는다**(시작 전 점검과 시작 사이에 파일이 바뀌었을 수 있다).
	LoadHosts func() ([]inventory.Host, error)
	// CheckHosts — 실행 직전에, 인벤토리에 실을 바로 그 접근 정보를 선언과 대조한다. 오류면 아무 노드에도 접속하지 않고 그 실행은
	// 「실패」로 남는다. LoadHosts와 함께 필수다. 둘 중 하나라도 없으면 Start가 ErrConfig를 돌려준다.
	CheckHosts func([]inventory.Host) error
	// Ansible — 부를 ansible-playbook. nil이면 PATH의 ansible-playbook이다. Exe — 감독으로 다시 띄울 바이너리(부르는 쪽의 실행
	// 파일). 그 바이너리는 SuperviseFlag를 받으면 Supervise를 불러야 한다. nil이면 지금 도는 실행 파일이다.
	Ansible func() string
	Exe     func() (string, error)
	// Env — 감독에 물려줄 환경. nil이면 지금 환경이다. 부르는 쪽이 비밀(연결 정보 등)을 빼서 준다.
	Env func() []string
	// OnStart — 실행 ID가 정해진 직후에 부른다(부르는 쪽의 진단 줄). nil이면 부르지 않는다.
	OnStart func(id string)
	// Log — 복구 · 종료의 진단 줄. nil이면 표준 오류다.
	Log io.Writer
}

// New — 실행부 하나. 시작할 때 Recover를 불러 지난 실행을 마친다.
func New(cfg Config) *Runner { return &Runner{cfg: cfg} }

func (r *Runner) ansible() string {
	if r.cfg.Ansible != nil {
		if a := r.cfg.Ansible(); a != "" {
			return a
		}
	}
	return ansibleCommand
}

func (r *Runner) exe() (string, error) {
	if r.cfg.Exe != nil {
		return r.cfg.Exe()
	}
	return os.Executable()
}

func (r *Runner) env() []string {
	if r.cfg.Env != nil {
		return r.cfg.Env()
	}
	return os.Environ()
}

func (r *Runner) log() io.Writer {
	if r.cfg.Log != nil {
		return r.cfg.Log
	}
	return os.Stderr
}

func (r *Runner) hostsName() string { return "the access details" }

// 관측 구간(초)의 기본값과 범위. RunsFolder — 실행 자리들의 폴더 이름(results/ 옆).
const (
	DefaultWindow = defaultWindow
	MinWindow     = minWindow
	MaxWindow     = maxWindow
	RunsFolder    = "observations"
	// SuperviseFlag — 감독 모드로 띄울 때 바이너리에 주는 첫 인자. 그 뒤에 실행 자리와 ansible-playbook 경로가 온다.
	SuperviseFlag = superviseFlag
	// StopGrace — 끝내라고 알린 뒤 강제로 끝내기까지 기다리는 시간.
	StopGrace = stopGrace
)

// Playbooks — 노드에 보내는 플레이북(플레이 이름 → 내용). 화면이 로그의 작업 이름을 진행 단계로 읽을 때 그 이름의 근거다.
// 돌려주는 것은 사본이다. 부르는 쪽이 고쳐도 실행에 쓰는 원문은 그대로다.
func Playbooks() map[string][]byte {
	return map[string][]byte{"pqcaton observation check": bytes.Clone(checkPlaybook), "pqcaton observation": bytes.Clone(observePlaybook),
		"pqcaton observation cleanup": bytes.Clone(cleanupPlaybook)}
}

// Supervise — 감독 모드. 부르는 쪽의 바이너리가 SuperviseFlag를 받으면 그 뒤의 두 인자로 이것을 부르고, 돌려준 값으로 끝난다.
func Supervise(dir, ansible string) int { return supervise(dir, ansible) }

// State — 실행의 상태. 값은 기록 파일(manifest.json)에 적히는 글자 그대로다.
type State string

const (
	StateRunning State = "running"
	StateDone    State = "done"
	StateFailed  State = "failed"
	StateStopped State = "stopped"
	// StateIncomplete — ansible-playbook은 0으로 끝났지만 어느 노드의 결과가 빠졌다.
	StateIncomplete State = "incomplete"
	// StateInterrupted — 부르는 쪽(화면)이 실행 도중에 끝났다. 감독이나 다음 시작이 남은 것을 정리했다.
	StateInterrupted State = "interrupted"
	// StateFinishing — 프로세스는 끝났고 노드 정리 · 프로세스 회수 · 마지막 기록을 하는 중이다. 기록에는 쓰지 않는다.
	StateFinishing State = "finishing"
	// StateStuck — 이 실행의 프로세스를 끝내지 못했거나 마지막 기록을 쓰지 못했다. 아무것도 지우거나 옮기지 않았고, 새 관측을
	// 시작하지 않는다.
	StateStuck State = "stuck"
)

// Status — 실행 하나의 지금 모습.
type Status struct {
	ID             string
	State          State
	Started, Ended time.Time
	// Log — 로그(비밀을 가린 것). Dropped — 앞에서 버린 줄 수(파일에는 다 남는다).
	Log      string
	Dropped  int
	Received int
	Exit     int
	Window   int
	// Missing — 결과가 오지 않았거나 맞지 않는 자리(와 그 까닭).
	Missing []string
	// NodeCleanup — 끝까지 돌지 못한 실행 뒤 노드 정리의 결과(done · failed · not-needed).
	NodeCleanup string
	// Stuck · StuckWhy · StuckProcs — 끝내지 못했거나 확인하지 못한 이 실행의 프로세스(PID, 그리고 찾을 때의 시작 시각)와 그 까닭.
	Stuck      []int
	StuckWhy   string
	StuckProcs []StuckProc
	// Nodes — 이 실행의 인벤토리에 넣은 노드(로그에 찍히는 별칭과 노드 ID). 이 노드에만 점검 · 관측 · 정리가 붙는다. 노드마다
	// 접속이 됐는지는 실행 결과(Missing · 로그)가 알려 준다.
	Nodes []Node
	// Carried — 일부 관측(StartNodes)에서 고르지 않아, 지금 결과에서 이어 받는 노드. 인벤토리에 넣지 않으므로 접속하지 않는다.
	// 별칭은 c1, c2…다(이 세대에서만 쓴다). CarriedFiles — 이어 받은 결과 파일 수. Received에는 세지 않는다.
	Carried      []CarriedNode
	CarriedFiles int
}

// CarriedNode — 이어 받은 노드 하나. Run · At은 그 노드를 **실제로 관측한** 실행과 그 실행이 끝난 시각이다. 여러 번 이어 받아도
// 바뀌지 않는다.
type CarriedNode struct {
	Alias, Node string
	Run         string
	At          time.Time
}

// Node — 실행용 인벤토리의 별칭과 그것이 가리키는 노드 ID.
type Node struct {
	Alias, Node string
}

// Source — 지금 results/를 만든 실행(가장 최근의 성공 실행). 지금 돌고 있거나 실패한 실행과 다를 수 있다.
type Source struct {
	ID    string
	Ended time.Time
	// Nodes — 이 세대에 든 노드 전체(이번에 관측한 노드와 이어 받은 노드). Received — 그 실행이 받은 결과 파일 수(이어 받은 것은
	// CarriedFiles에 따로 센다).
	Nodes        []string
	Received     int
	CarriedFiles int
	// Origins — 노드마다 그 결과를 실제로 관측한 실행. Nodes와 같은 차례다. 이어 받기가 없던 기록은 모든 노드가 이 실행이다.
	Origins []Origin
	// Files — 이 세대의 기록에 적힌 결과 파일(이름 · 노드 · 지문). 노드 차례, 그 안에서 이름 차례다. 지문이 없는 옛 기록은 이름과
	// 노드만 있다. 지금 results/가 이 기록과 같은지는 ResultsDrift가 본다.
	Files []SourceFile
}

// Origin — 노드 하나의 결과가 어느 관측에서 왔는가. Carried면 이 세대가 지난 세대에서 이어 받은 것이다.
type Origin struct {
	Node    string
	Run     string
	At      time.Time
	Carried bool
}

// ResultsSource — results/가 어느 실행의 결과인가. 화면에서 관측을 돌린 적이 없거나 results/를 밖에서 채웠으면 nil이다.
func (r *Runner) ResultsSource() *Source {
	m := r.resultsManifest()
	if m == nil {
		return nil
	}
	src := &Source{ID: m.ID, Ended: m.Ended, Received: m.Received, CarriedFiles: m.CarriedFiles, Files: m.sourceFiles()}
	for _, o := range m.origins() {
		src.Nodes = append(src.Nodes, o.Node)
		src.Origins = append(src.Origins, o)
	}
	return src
}

// RefuseReason — 일부 관측을 시작하지 않은 까닭. 이때는 실행을 만들지 않는다(기록도 로그도 없다).
type RefuseReason string

const (
	// RefuseEmpty — 고른 노드가 없다. 전체 관측은 Start로 한다.
	RefuseEmpty RefuseReason = "no-node-chosen"
	// RefuseUnknown — 고른 노드가 지금 접근 정보에 없다(Nodes가 그 노드들).
	RefuseUnknown RefuseReason = "unknown-node"
	// RefuseNoBase — 지금 results/에 실행 기록이 없다(화면 밖에서 채웠거나 비었다). 이어 받을 근거가 없다.
	RefuseNoBase RefuseReason = "no-recorded-results"
	// RefuseNotCarried — 고르지 않은 노드 가운데 지금 결과에 그 노드의 결과가 없는 것(Nodes). 이번 선택에 더하면 시작할 수 있다.
	RefuseNotCarried RefuseReason = "nothing-to-carry"
)

// RefusedError — StartNodes가 실행을 만들기 전에 거절했다. Nodes는 까닭에 걸린 노드 ID다(차례대로).
type RefusedError struct {
	Reason RefuseReason
	Nodes  []string
}

func (e *RefusedError) Error() string {
	switch e.Reason {
	case RefuseEmpty:
		return "no node was chosen; nothing was started"
	case RefuseUnknown:
		return "not in the access details: " + strings.Join(e.Nodes, ", ") + "; nothing was started"
	case RefuseNoBase:
		return "the current results have no run record, so nothing can be carried over; observe every node instead"
	case RefuseNotCarried:
		return "no current result to carry over for: " + strings.Join(e.Nodes, ", ") + "; choose them too"
	}
	return "refused: " + string(e.Reason)
}

// ── 키와 신뢰 ─────────────────────────────────────────────────────────────

// KeyState — 키 파일 하나의 판정. 값은 화면의 키 상태와 같은 글자다.
type KeyState string

const (
	KeyOK             KeyState = "ok"
	KeyNotGiven       KeyState = "not-given"
	KeyUnreadable     KeyState = "unreadable"
	KeyOpen           KeyState = "open"
	KeyInside         KeyState = "inside"
	KeyBad            KeyState = "bad"
	KeyLink           KeyState = "link"
	KeyOwner          KeyState = "owner"
	KeyLinks          KeyState = "links"
	KeyMissing        KeyState = "missing"
	KeyMismatch       KeyState = "mismatch"
	KeyHasPrivate     KeyState = "has-private"
	KeyUnwritable     KeyState = "writable"
	KeyNotCollector   KeyState = "not-collector"
	KeyOtherCollector KeyState = "other-collector"
	KeyLegacyList     KeyState = "legacy-list"
)

// Trust — 신뢰할 공개 키 파일의 판정. State가 KeyOK일 때만 Keys(수집기 ID → 허용하는 공개 키)가 있다.
type Trust struct {
	Path  string
	State KeyState
	Keys  map[string][]string
}

// ReadTrust — 신뢰할 공개 키를 읽어 판정한다. home은 키가 들어가면 안 되는 작업 폴더다.
func ReadTrust(home, path string) Trust {
	v := readCollectorVerify(home, path)
	return Trust{Path: v.Path, State: v.State, Keys: v.Keys}
}

// SigningKey — 수집기 서명 키 하나의 판정. State가 KeyOK일 때만 Public이 있다(개인 키는 내보내지 않는다).
type SigningKey struct {
	ID, Path string
	State    KeyState
	Public   string
}

// SigningKeys — 이번 관측이 서명 키를 넘길 수집기(collector.jar가 있으면 JVM 포함)마다 서명 키를 판정한다.
func (r *Runner) SigningKeys() []SigningKey {
	var out []SigningKey
	for _, id := range neededCollectorIDs(isFile(filepath.Join(r.cfg.Collectors, "collector.jar"))) {
		k := readCollectorKey(r.cfg.KeyHome, r.cfg.CollectorKeys, id)
		out = append(out, SigningKey{ID: k.ID, Path: k.Path, State: k.State, Public: k.Public})
	}
	return out
}

// TrustProblems — 서명 키와 신뢰할 공개 키가 맞물리는지. 한 공개 키가 둘 이상의 수집기 ID 아래 있거나(상류가 그 ID들을 구별하지
// 못한다), 쓸 만한 서명 키의 공개 키가 자기 ID 아래 없으면 그 까닭을 돌려준다. 비면 맞물린다.
func TrustProblems(t Trust, keys []SigningKey) []string {
	return trustProblems(t, keys)
}

// SignatureProblem — 결과 하나의 서명을 신뢰할 공개 키로 확인한다(적재 `pqcota-ingest`와 같은 판정). 통과하면 첫째 값이 비고 둘째
// 값이 맞은 키의 지문이다.
func SignatureProblem(keys map[string][]string, r *discoveryv1.CollectionResult) (string, string) {
	return signatureProblem(keys, r)
}

// CheckKeyFile — 키 파일 하나의 공통 규칙(링크가 아니고, 작업 폴더 밖이고, 이 사용자의 것이고, 하드 링크가 하나뿐). 승인 키도 같은
// 규칙을 쓴다.
func CheckKeyFile(home, path string) (os.FileInfo, KeyState) { return fileProblemIn(home, path) }

// CheckKeyFolder — 수집기 서명 키 폴더의 규칙(링크가 아니고, 이 사용자의 것이고, 소유자만 들어가고, 작업 폴더 밖).
func CheckKeyFolder(home, dir string) KeyState { return dirProblem(home, dir) }

// Inside — p가 dir 안에 있는가(링크를 푼 실제 경로로).
func Inside(dir, p string) bool { return inside(dir, p) }

// PublicKeyIn · PrivateKeyIn — 키 파일에서 공개 키 줄(PQCOTA_VERIFY_KEY=) · 개인 키 줄(PQCOTA_SIGN_KEY=)의 값.
func PublicKeyIn(b []byte) string  { return publicKeyIn(b) }
func PrivateKeyIn(b []byte) string { return privateKeyIn(b) }

// ── 접근 정보 ─────────────────────────────────────────────────────────────

// ErrHostValue — 접근 정보의 값에 인쇄할 수 없는 문자가 있다.
var ErrHostValue = errHostValue

// HostValuesOK — 접근 정보의 모든 값이 인쇄할 수 있는 문자인가(실행용 인벤토리의 구조를 벗어나지 않는다).
func HostValuesOK(hosts []inventory.Host) error { return hostValuesOK(hosts) }

// WindowsNodes — 관측하지 않는 Windows 노드(노드 ID). 있으면 관측을 시작하지 않는다.
func WindowsNodes(hosts []inventory.Host) []string { return windowsNodes(hosts) }

// YAMLUnsafe — Ansible이 템플릿으로 풀지 않는 YAML 문자열.
func YAMLUnsafe(s string) string { return yamlUnsafe(s) }
