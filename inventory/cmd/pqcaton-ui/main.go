// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Command pqcaton-ui — 리뷰 큐와 선언을 사람이 다루는 화면.
//
// **파일에서 읽고 파일에 쓰는 껍데기다.** 화면 자체는 `pkg/inventory/ui`에 있고, 확정
// 관문은 `pkg/inventory/review`에 있다 — 컨트롤 플레인이 같은 화면과 같은 관문을
// 쓰고, 다른 것은 「어디서 읽고 누가 들어오나」뿐이다.
//
//	pqcaton-ui <session.json> [-decl declaration.json] [-results 디렉터리]
//	           [-layers corp.csv,prod.csv] [-base asset-scope.csv] [-scope scope-session.json]
//	           [-addr 127.0.0.1:8765] [-judgments 파일] [-org 이름]
//	           [-plan 파일] [-scope-out 파일]
//
// **탭 순서가 절차 순서다** — 선언 → 스코프 → 대조 → 리뷰 큐. 쓰는 사람이 다음에 무엇을
// 할지 화면이 알려 준다. 입력을 주지 않은 자리는 만들지 않는다.
//
// **라우팅은 chi, 화면은 templ, 부분 갱신은 htmx다.** 셋 다 허용적 라이선스이고
// 링크되는 모듈은 둘만 는다(전이 의존이 없다). htmx는 바이너리에 담겨 나가므로 망이
// 끊긴 기계에서도 그대로 뜬다 — 그리고 우리 라이선스 관문이 그 파일까지 본다.
//
// **루프백에서만 열린다.** 리뷰 큐에는 어느 노드가 무엇을 쓰는지가 그대로 있다 — 곧 그
// 조직의 공격면이다. 이 화면에는 인증이 없으므로 -addr가 루프백이 아니면 시작하지 않는다
// (checkBind). 다른 기계에서 쓰려면 SSH로 포트를 넘긴다. 열린 뒤에도 요청은 출처를 본다
// (guard.go): Host는 모든 요청에서, Origin과 CSRF 토큰은 바꾸는 요청에서 본다.
//
// **산출물은 여전히 파일이다.** 화면이 생겨도 무엇을 근거로 무엇을 정했는지가 사라지지
// 않는다 — 편집한 세션 파일과 선언, 확정 계획, 판정 원장이 그대로 남는다.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"

	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/collectorver"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// serveHTTP: 열린 포트로 화면을 낸다. 시험이 바꿔 끼워 처리기를 받아 간다.
var serveHTTP = http.Serve

// run: 시작부터 끝까지. 종료 코드를 돌려준다.
func run(args []string, stdout, stderr io.Writer) int {
	// 관측 감독 모드. 화면이 자기 바이너리를 이렇게 띄운다(supervise.go). 사용자가 부르는 플래그가 아니다.
	if len(args) == 3 && args[0] == observerun.SuperviseFlag {
		return observerun.Supervise(args[1], args[2])
	}
	// 이력 적재 모드(ingest.go). 화면이 자기 바이너리를 이렇게 띄운다. 적재용 연결 정보는 표준 입력으로 받는다.
	if len(args) == 2 && args[0] == ingestRunFlag {
		return ingestMain(args[1])
	}
	// 04의 실행 감독 모드(provsupervise.go). 이것도 화면이 띄운다.
	if len(args) == 3 && args[0] == provSuperviseFlag {
		return provSupervise(args[1], args[2])
	}
	c, err := parseStart(args, stderr)
	if errors.Is(err, errUsage) {
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "❌", err)
		return 1
	}
	// 떠 있는 화면을 연다(실행기). 새로 띄우지 않는다.
	if c.open {
		if err := openRunning(c.stateDirOf(), c.noBrowser, stderr); err != nil {
			fmt.Fprintln(stderr, "❌", err)
			return 1
		}
		return 0
	}
	// 복구 상태 보기는 화면을 열지 않는다. 서버가 떠 있어도 볼 수 있다(읽기만 한다).
	if c.recoverStatus {
		dir := c.stateDir
		if dir == "" && c.session != "" {
			dir = c.stateDirOf()
		}
		if dir == "" {
			fmt.Fprintln(stderr, "usage: pqcaton-ui [<session.json> | -workspace <dir>] -recover-status [-state-dir <dir>] [-diagnostics <file>]")
			return 2
		}
		if err := printRecoverStatus(stdout, dir, c.diagnostics); err != nil {
			fmt.Fprintln(stderr, "❌", err)
			return 1
		}
		return 0
	}
	// **주소부터 본다.** 파일을 읽기 전에 막아야 열리지 않을 화면 때문에 입력을 건드리지 않는다.
	if err := checkBind(c.addr); err != nil {
		fmt.Fprintln(stderr, "❌", err)
		return 2
	}
	s := c.server()
	if c.workspace == "" {
		if code := checkExplicit(&c, stderr); code != 0 {
			return code
		}
		s = c.server()
	} else {
		// 작업 폴더 모드: 깨진 입력은 시작을 막지 않고 진단 전용 화면으로 연다. 데스크톱에서 띄운 사람은
		// 표준오류를 볼 수 없다.
		s.diag = s.diagInputs()
		if s.orgFromDecl && len(s.diag) == 0 {
			if d, err := decl.Load(s.decl); err == nil {
				s.adoptOrg(d.Org)
			}
		}
	}
	// 승인 키: 명시한 키가 잘못됐으면 아무것도 열지 않고 멈춘다. 기본 위치의 키는 한 줄씩 알리기만 한다(keys.go).
	if err := s.checkKeysAtStart(stderr); err != nil {
		fmt.Fprintln(stderr, "❌", err)
		return 1
	}
	if err := s.openState(c.stateDir); err != nil {
		if errors.Is(err, store.ErrBusy) {
			if err := openRunning(c.stateDirOf(), c.noBrowser, stderr); err != nil {
				fmt.Fprintln(stderr, "❌", err)
				return 1
			}
			return 0
		}
		fmt.Fprintln(stderr, "❌", err)
		return 1
	}
	// **pqcota 이력 없이는 시작하지 않는다.** PQCOTA_DSN이 없거나, 연결 · 필수 조회가 실패하면 포트를 열거나 주소 파일을
	// 쓰기 전에 멈춘다. 떠 있는 화면을 여는 길(위)은 새로 시작하는 것이 아니라 여기를 지나지 않는다.
	if err := s.connectUpstream(); err != nil {
		fmt.Fprintln(stderr, "❌", err)
		if s.st != nil {
			s.st.Close()
		}
		return 1
	}
	defer s.upstream.Close()
	if len(s.diag) > 0 {
		ref := newRef()
		for _, p := range s.diag {
			fmt.Fprintf(stderr, "error ref=%s cannot read the %s %s: %v\n", ref, p.role, p.path, p.err)
		}
		fmt.Fprintln(stderr, "   The screen opens for diagnostics only: saving is stopped until the files are fixed and the screen is restarted.")
		s.diagRef = ref
	}
	// **포트를 먼저 연다.** 그 뒤에 주소를 적고 브라우저를 연다 — 브라우저가 먼저 뜨면 빈 페이지를 본다.
	ln, addr, err := listen(c.addr)
	if err != nil {
		fmt.Fprintln(stderr, "❌", err)
		return 1
	}
	s.addr = addr
	if s.st != nil {
		if err := recordAddr(s.st.Dir, addr); err != nil {
			fmt.Fprintln(stderr, "warning: could not record the screen address:", err)
		}
	}
	url := "http://" + addr + "/"
	where := "session " + c.session
	if c.workspace != "" {
		where = "workspace " + c.workspace
	}
	fmt.Fprintf(stderr, "screen: %s  (%s)\n", url, where)
	s.stderr = stderr
	// 확인 불가 수집기를 허용했으면 시작할 때 한 번 그 목록을 적는다. 관측을 시작할 때도 다시 적는다(startRun).
	if s.allowUnverified && s.hosts != "" && s.st != nil {
		logAllowed(stderr, "start", s.preflight())
	}
	if !c.noBrowser {
		openBrowser(url, stderr)
	}
	// **끝낼 때(Ctrl+C · systemctl stop) 적어 둔 주소를 지운다.** 남겨 두면 다시 띄울 때 실행기가 아직 열리지
	// 않은 낡은 주소를 먼저 연다. 실행 잠금은 프로세스가 끝나면 풀린다.
	stopped := make(chan struct{})
	sig := stopSignal()
	go func() {
		if _, ok := <-sig; !ok {
			return
		}
		if s.st != nil {
			_ = os.Remove(filepath.Join(s.st.Dir, addrFile))
		}
		// 돌고 있는 관측도 끝내고 **정리가 끝나기를 기다린다.** 먼저 끝나면 Ansible 자식과 비밀이 실린 인벤토리가 남는다.
		s.obs().Shutdown()
		s.shutdownProv()
		close(stopped)
		_ = ln.Close()
	}()
	err = serveHTTP(ln, s.handler())
	select {
	case <-stopped:
		if s.st != nil {
			s.st.Close()
		}
		fmt.Fprintln(stderr, "screen stopped")
		return 0
	default:
	}
	if err != nil {
		fmt.Fprintln(stderr, "❌", err)
		return 1
	}
	return 0
}

// stopSignal: 화면을 끝내는 신호(Ctrl+C · SIGTERM). 시험이 바꿔 낀다.
var stopSignal = func() <-chan os.Signal {
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	return c
}

// checkExplicit: 명시 모드의 입력 검사. v0.22까지와 같다 — 터미널에서 띄우는 길이라 표준오류로 알리고 멈춘다.
func checkExplicit(c *startConfig, stderr io.Writer) int {
	if c.session == "" {
		fmt.Fprintln(stderr, "usage: pqcaton-ui [-workspace <dir>] | <session.json> [-decl declaration.json] [-results <dir>] [-layers <layer.csv>,...] [-base <in-force.csv>] [-addr 127.0.0.1:8765] [-judgments <file>] [-org <name>] [-plan <file>]")
		return 2
	}
	if _, err := review.Load(c.session); err != nil {
		// **입력이 있으면 화면이 직접 연다.** 선언과 관측 결과가 곧 리뷰 큐의 입력이다.
		if c.decl == "" || c.results == "" {
			fmt.Fprintln(stderr, "❌ cannot read the review session:", err)
			fmt.Fprintln(stderr, "   Give it the declaration and the results and the screen raises one itself: -decl declaration.json -results <results-dir>")
			fmt.Fprintln(stderr, "   Or start with a workspace folder instead: pqcaton-ui -workspace <dir>")
			return 1
		}
	}
	if c.decl != "" {
		if _, err := decl.Load(c.decl); err != nil {
			fmt.Fprintln(stderr, "❌ cannot read the declaration file:", err)
			fmt.Fprintln(stderr, "   A workspace folder lets the screen create an empty declaration: pqcaton-ui -workspace <dir>")
			return 1
		}
	}
	if c.results != "" && c.decl == "" {
		// **선언 없이는 대조할 것이 없다.**
		fmt.Fprintln(stderr, "❌ -results needs -decl — reconciliation means matching against a declaration")
		return 2
	}
	if len(c.layers) > 0 && c.scope == "" {
		// **계층을 줬으면 세션은 화면이 만든다.**
		c.scope = defaultScopeSession
	}
	if c.scope != "" && len(c.layers) == 0 {
		if _, err := scope.LoadSession(c.scope); err != nil {
			fmt.Fprintln(stderr, "❌ cannot read the scope session:", err)
			fmt.Fprintln(stderr, "   Give it the layer CSVs and the screen raises one itself: -layers corp.csv,prod.csv -base asset-scope.csv")
			return 1
		}
	}
	if _, err := scope.LoadLayers(c.layers); err != nil {
		fmt.Fprintln(stderr, "❌ cannot read the layer CSVs:", err)
		return 1
	}
	// 정책은 읽을 수 있는지만 본다. **보관하지 않는다** - 쓸 때마다 읽는다(assetPolicy).
	if _, err := review.LoadAssetPolicy(c.scopeAssets); err != nil {
		fmt.Fprintln(stderr, "❌", err)
		return 2
	}
	return 0
}

// openState — 상태 디렉토리를 열고 이 서버가 유일한 작성자가 된다. 그다음 남은 준비 파일을 보고,
// 남은 트랜잭션을 복구하고, 입력에서 세운 세션을 파일로 남긴다.
//
// 저장을 지원하지 않는 플랫폼이면 보기 전용으로 연다. 네트워크 파일시스템 같은 다른 거절은 열지
// 않는다. **복구 필요가 남아 있으면 복구 상태로 연다.** 실행 잠금은 쥔 채로(명령도 막힌다) 정적
// 파일을 뺀 모든 요청에 503 복구 페이지를 낸다(recoveryGate). 어긋난 파일을 읽어 그린 화면은 믿을 수
// 없고, 그 위의 저장은 더 나쁘다. 세션도 파일로 남기지 않는다.
//
// 세션을 파일로 남기지 못하면 **시작하지 않는다.** 그대로 열면 읽을 때마다 세션 ID가 새로 나서
// 확정의 동일성이 서지 않는다.
func (s *server) openState(dir string) error {
	if dir == "" {
		dir = store.DefaultDir(s.path)
	}
	st, err := store.Open(dir, s.storeOpts)
	if errors.Is(err, store.ErrUnsupported) && runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		fmt.Fprintln(os.Stderr, "warning: saving is not supported on this platform; the screen is view-only")
		return nil
	}
	if err != nil {
		return err
	}
	if err := st.AcquireRun(); err != nil {
		st.Close()
		return err
	}
	if err := st.CheckOrphans(s.targetDirs()); err != nil {
		st.Close()
		return err
	}
	if err := st.Recover(lockWait); err != nil {
		if !errors.Is(err, store.ErrNeedsRecovery) {
			st.Close()
			return err
		}
		fmt.Fprintln(os.Stderr, "❌", err)
		fmt.Fprintln(os.Stderr, "   The screen opens in recovery mode: every page answers 503 until this is resolved and the screen is restarted.")
		s.st, s.recovering = st, true
		s.obs().Recover()
		s.recoverProv()
		return nil
	}
	s.st = st
	// 지난번에 관측 도중 끝났으면 접근 비밀이 담긴 인벤토리가 남아 있다. 무엇보다 먼저 지운다.
	s.obs().Recover()
	s.recoverProv()
	// 진단 전용이면 깨진 입력으로 세션을 세우지 않는다(화면이 까닭을 보인다).
	if len(s.diag) > 0 {
		return nil
	}
	if err := s.materialize(); err != nil {
		st.Close()
		s.st = nil
		return fmt.Errorf("could not write the session raised from the inputs, so the screen does not start: %w", err)
	}
	fmt.Fprintf(os.Stderr, "state: %s\n", st.Dir)
	return nil
}

// recoveryGate — 복구 상태면 정적 파일(CSS · JS)을 뺀 모든 요청이 처리기에 닿지 않는다. 화면(GET)은 복구 상태
// 화면(503)이고, 진단 파일만 내려받을 수 있다. 저장 요청은 503 거절이다.
func (s *server) recoveryGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !s.recovering || strings.HasPrefix(r.URL.Path, ui.StaticPath) || r.URL.Path == ui.HealthPath:
			next.ServeHTTP(w, r)
		case r.Method == http.MethodGet && r.URL.Path == ui.RecoveryDiagPath:
			s.recoveryDiagnostics(w, r)
		case r.Method == http.MethodGet:
			s.recoveryPage(w, r)
		default:
			s.refuse(w, r, http.StatusServiceUnavailable, ui.RefusedRecovery, "/", nil)
		}
	})
}

// recoveryPage — 남은 기록마다 파일 이름 · 하려던 일 · 지금 상태를 보인다. 전체 경로와 해시는 싣지 않는다
// (진단 파일에 있다). 고치는 버튼은 없다.
func (s *server) recoveryPage(w http.ResponseWriter, r *http.Request) {
	v := ui.NewRecovery(s.page(r, "", ""))
	if s.st != nil {
		rep, err := s.st.Status()
		if err != nil {
			v.Ref = logRef(r, err)
		} else {
			v.DiagHref = ui.RecoveryDiagPath
			for _, rec := range rep.Records {
				rr := ui.RecoveryRecord{Kind: rec.Record.Kind, Started: rec.Record.Created.UTC().Format("2006-01-02 15:04 UTC")}
				for _, it := range rec.Items {
					rr.Items = append(rr.Items, ui.RecoveryItem{File: filepath.Base(it.AbsPath), Kind: it.Kind, Verdict: it.Verdict})
				}
				v.Records = append(v.Records, rr)
			}
		}
	}
	writePage(w, http.StatusServiceUnavailable, func(out io.Writer) error { return ui.RenderRecovery(out, v) })
}

// recoveryDiagnostics — 진단 파일(-recover-status -diagnostics와 같은 JSON)을 내려받게 한다. 아무것도 쓰지 않는다.
func (s *server) recoveryDiagnostics(w http.ResponseWriter, r *http.Request) {
	if s.st == nil {
		notFound(w, r)
		return
	}
	b, err := s.st.Diagnostics()
	if err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInternal, err)
		return
	}
	name := "pqcaton-diagnostics-" + time.Now().UTC().Format("20060102-150405") + ".json"
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

// splitArgs — 위치 인자와 플래그를 가른다. 첫 플래그부터 뒤는 전부 플래그로 넘긴다.
func splitArgs(args []string) (pos, flags []string) {
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			return pos, args[i:]
		}
		pos = append(pos, args[i])
	}
	return pos, nil
}

// loopback — 이 주소가 이 기계 안에서만 닿는가.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "" {
		return false // 빈 호스트는 전 인터페이스다
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// defaultScopeSession — 계층만 주고 세션 파일을 안 줬을 때 쓸 이름.
const defaultScopeSession = "scope-session.json"

// splitPaths — 쉼표로 준 경로 목록. **순서를 지킨다** — 계층 상속이 그 순서다.
func splitPaths(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

type server struct {
	path    string
	decl    string
	results string
	scope   string
	// layers — 자산 스코프 계층 CSV들, 준 순서대로. 있으면 화면에서 규칙을 고친다.
	layers    []string
	base      string
	judgments string
	// org — 판정이 묶이는 조직. 요청이 동시에 읽으므로 orgName으로 읽는다. orgFromDecl이면 선언의 조직을
	// 따른다(작업 폴더 모드에서 -org를 주지 않았을 때). 명시 모드는 -org 그대로다(v0.22와 같다).
	org         string
	orgMu       sync.RWMutex
	orgFromDecl bool
	planOut     string
	scopeOut    string
	// scopeAssets: 자산 스코프 정책 파일의 경로. rev가 덮는 입력이다.
	scopeAssets string
	// hosts: 접근 정보(hosts.csv). 작업 폴더 모드에서만 있고, 없으면 관측 화면을 닫는다.
	hosts string
	// collectors: 수집기 폴더(-collectors, 작업 폴더 모드의 기본은 그 안의 collectors). run: 관측 실행 하나.
	collectors string
	// collectorKeys · collectorVerify: 수집기 서명 키 폴더와 신뢰할 공개 키 파일(collectorkeys.go). 둘 다 작업 폴더 밖이다.
	collectorKeys, collectorVerify string
	run                            *observerun.Runner
	runOnce                        sync.Once
	// fakeRun: 시험이 화면에 보일 실행 상태를 넣는다(실행부를 띄우지 않고 진행 표시를 잰다). 제품에서는 nil이다.
	fakeRun func() *ui.RunStatus
	prov    provRunner
	// collectorPin: 수집기가 맞춰야 하는 상류 판(collectorPin()). allowUnverified: -allow-unverified-collectors.
	// checkCollector: 수집기 하나를 판정한다(nil 이면 collectorver.CheckGo). 시험이 바꾼다.
	collectorPin    string
	allowUnverified bool
	// upstream: 시작할 때 연 pqcota 이력(조회용). 시작 뒤 연결이 끊기면 그 작업이 실패한다. upstreamOrg: -upstream-org(비면
	// 판정 조직), upstreamOrgName: 연 이력이 묶인 조직.
	upstream                     upstream.Store
	upstreamOrg, upstreamOrgName string
	checkCollector               func(path, rel, want, wantSum string) collectorver.File
	// stderr: 허용한 확인 불가 수집기처럼 화면 밖에도 남겨야 하는 것을 적는다. nil 이면 적지 않는다.
	stderr io.Writer
	// approvalKey: 승인 서명 키 파일(-approval-key, 없으면 기본 위치). 서명할 때마다 다시 읽고 점검한다. keySource · keyWhere:
	// 그 자리를 어디서 정했나와 화면에 보일 자리. verifyKey 들: 확인용 공개 키(approval.pub)의 같은 셋. 규칙은 keys.go.
	approvalKey  string
	keySource    ui.KeySource
	keyWhere     string
	verifyKey    string
	verifySource ui.KeySource
	verifyWhere  string
	// st: 상태 디렉토리. nil이면 보기 전용이다(저장을 지원하지 않는 플랫폼).
	st *store.State
	// recovering: 시작할 때 복구 필요가 남아 있었다. 다시 띄울 때까지 모든 화면이 503이다.
	recovering bool
	// addr: 듣는 주소. dsnFromEnv: pqcota 연결 정보를 환경 변수에서 읽었는가(아니면 pqcota.env). 둘 다 설정 화면이 보인다.
	// 연결 정보의 값은 어디에도 두지 않는다.
	addr       string
	dsnFromEnv bool
	// dsnReadVar: 조회에 쓴 연결 정보의 변수 이름(PQCOTA_READONLY_DSN 또는 PQCOTA_DSN).
	dsnReadVar string
	// ingest: 화면에서 하는 이력 적재(ingest.go).
	ingest ingestRunner
	// workspace: 작업 폴더 모드면 그 폴더(아니면 빈 값). diag · diagRef: 작업 폴더 모드에서 시작할 때 읽지 못한
	// 입력과 그 참조 번호. 있으면 진단 전용 모드다 — 모든 화면이 503이고 저장하지 않는다.
	workspace string
	diag      []diagProblem
	diagRef   string
	// storeOpts: 상태 디렉토리를 열 때의 선택 사항. 테스트가 실패 주입 훅을 단다.
	storeOpts store.Options
	// afterModel: 화면 모델을 만든 직후에 불린다(snapshot). 테스트가 그 틈에 파일을 바꾼다.
	afterModel func()
	// afterSnapshot: 스냅샷이 짝을 지은 직후(화면을 그리기 전)에 불린다. 테스트가 그 뒤에 파일을 바꿔,
	// 화면이 묶음 밖에서 다시 읽지 않는지 본다.
	afterSnapshot func()
	// wait: 대상 잠금을 기다리는 시간. 0이면 lockWait.
	wait time.Duration
	// key: 확인 토큰의 서명 키(confirm.go). clock: 지금 시각. 테스트가 바꾼다.
	keyOnce sync.Once
	key     []byte
	clock   func() time.Time
}

// handler — 주소와 처리기를 잇는다.
//
// **메서드를 라우터가 가른다.** 예전에는 처리기마다 `POST 인가`를 손으로 물었고, 그
// 물음을 빠뜨린 자리는 GET으로도 확정이 돌 수 있었다 — 새로고침 한 번에 확정이 다시
// 타는 길이다. 여기서는 `r.Post`로 등록하지 않은 주소에 POST가 닿지 않는다.
//
// Recoverer를 두는 이유: 화면 하나가 터져도 나머지 절차는 계속 다뤄야 한다. 리뷰 중에
// 서버가 죽으면 적던 판정이 통째로 날아간다.
func (s *server) handler() http.Handler {
	r := chi.NewRouter()
	// **순서가 곧 보호다**(guard.go). 머리글이 맨 바깥이라 403과 panic 응답에도 붙는다. 쿠키
	// 둘(CSRF · 말)은 Host 검사를 지난 요청에만 낸다.
	r.Use(securityHeaders)
	r.Use(recoverPanic)
	r.Use(hostGuard)
	r.Use(csrfCookie)
	r.Use(postGuard)
	// 고른 말을 기억한다. 화면을 옮길 때마다 다시 고르게 하지 않는다.
	r.Use(rememberLang)
	// 복구 상태면 정적 파일 말고는 처리기에 닿지 않는다.
	r.Use(s.recoveryGate)
	r.Use(s.diagGate)

	// 라우터에 없는 주소와 방식도 새 껍데기의 오류 페이지로 그린다.
	r.NotFound(notFound)
	r.MethodNotAllowed(methodNotAllowed)

	// 화면이 브라우저로 내보내는 것(스타일 · htmx). 바이너리에 담겨 있다.
	r.Handle(ui.StaticPath+"*", ui.Static())

	// **첫 화면은 절차의 첫 자리다.** 선언이 있으면 거기서 시작하고, 없으면 리뷰 큐다.
	r.Get("/", s.home)
	r.Get(ui.HealthPath, s.health)
	r.Get(ui.ScreenDecl, s.declEdit)
	r.Get(ui.RowPath, s.declRow)
	r.Get(ui.RemovePath, s.declRemove)
	r.Post("/decl/save", s.declSave)
	r.Get(ui.NodeDeletePath, s.nodeDeleteConfirm)
	r.Post(ui.NodeDeletePath, s.nodeDelete)
	r.Post(ui.DeclCreatePath, s.declCreate)
	r.Post(ui.LayerCreatePath, s.layerCreate)
	r.Get(ui.ScreenScope, s.scopeEdit)
	r.Get(ui.ScopeRowPath, s.scopeRow)
	r.Get(ui.RuleRemovePath, s.scopeRuleRemove)
	r.Post("/scope/rules", s.scopeRules)
	r.Post("/scope/save", s.scopeSave)
	r.Post("/scope/finalize/confirm", s.scopeConfirm)
	r.Post("/scope/finalize", s.scopeFinalize)
	r.Get(ui.ScreenObserve, s.observe)
	r.Post(ui.HostsSavePath, s.hostsSave)
	r.Get(ui.RunPath, s.runStatusFragment)
	r.Post(ui.RunPath, s.runStart)
	r.Post(ui.RunStopPath, s.runStop)
	r.Get(ui.ScreenApprove, s.approve)
	r.Post(ui.SignConfirmPath, s.approveSignConfirm)
	r.Post(ui.SignPath, s.approveSign)
	r.Post(ui.ArchivePath, s.approveArchive)
	r.Post(ui.GeneratePath, s.approveGenerate)
	r.Get(ui.IngestPath, s.ingestStatus)
	r.Post(ui.IngestConfirmPath, s.ingestConfirm)
	r.Post(ui.IngestPath, s.ingestStart)
	r.Get(ui.ProvRunPath, s.provStatus)
	r.Post(ui.ProvPreviewPath, s.provPreview)
	r.Post(ui.ProvStopPath, s.provStop)
	r.Post(ui.ProvRecheckPath, s.provRecheck)
	r.Post(ui.ProvApplyConfirmPath, s.provApplyConfirm)
	r.Post(ui.ProvApplyPath, s.provApply)
	r.Get(ui.ScreenSurvey, s.survey)
	r.Get(ui.SurveyPicturePath, s.surveyPicture)
	r.Get(ui.SurveyDotPath, s.surveyDOT)
	r.Get(ui.ScreenHistTopo, s.histTopology)
	r.Get(ui.HistTopoDotPath, s.histTopologyDOT)
	r.Get(ui.HistTopoPicturePath, s.histTopologyPicture)
	r.Get(ui.ScreenInventory, s.inventory)
	r.Get(ui.ScreenSettings, s.settings)
	r.Get(ui.ScreenReview, s.review)
	r.Post("/save", s.save)
	r.Post("/finalize/confirm", s.finalizeConfirm)
	r.Post("/finalize", s.finalize)
	r.Post(ui.ReviewNewPath, s.reviewNew)
	r.Post(ui.ReviewRulesetRoundPath, s.reviewRulesetRound)
	r.Post(ui.ReviewScopeBaselinePath, s.reviewScopeBaseline)
	r.Post(ui.ReviewScopeActivateConfirmPath, s.scopeActivateConfirm)
	r.Post(ui.ReviewScopeActivatePath, s.scopeActivate)
	r.Post(ui.ScopeNewPath, s.scopeNew)

	// 옛 주소(v0.21의 `-next`, v0.22의 `/classic/…`). 옛 화면은 v0.23.0에서 없어졌고, 북마크가 죽지 않게
	// 301로 지금 화면에 넘긴다.
	for from, to := range ui.MovedScreens() {
		r.Get(from, moved(to))
	}
	return r
}

// moved — 옮긴 주소. **질의 문자열은 그대로 붙인다** — `?lang=en`으로 저장한 북마크가 말을 잃지 않게.
func moved(to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dst := to
		if r.URL.RawQuery != "" {
			dst += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, dst, http.StatusMovedPermanently)
	}
}

// rememberLang — 주소로 말을 고르면 쿠키에 남긴다.
//
// **주소에 실린 말이 쿠키보다 우선한다**(ui.PickLang). 여기서는 그 선택을 기억만 한다 —
// 「행 추가」처럼 조각만 받아 오는 요청도 같은 말로 오게 하려는 것이다.
func rememberLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if v := r.URL.Query().Get(ui.LangParam); v != "" {
			if l := ui.PickLang(r); string(l) == strings.ToLower(v) {
				ui.SetLang(w, l)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// home — 절차의 첫 자리로 보낸다.
func (s *server) home(w http.ResponseWriter, r *http.Request) {
	// 첫 화면은 01 관측이다. 관측 화면이 열리지 않는 서버(선언도 작업 폴더도 없다)는 판정으로 간다.
	to := "/review"
	if s.screens().Observe {
		to = ui.ScreenObserve
	}
	http.Redirect(w, r, to+"?"+r.URL.RawQuery, http.StatusSeeOther)
}

// page — 화면 한 장의 공통 부분. **말은 요청이 정한다** — 화면만 두 말을 쓰고,
// 이 명령이 표준오류로 찍는 것은 영어 하나다.
func (s *server) page(r *http.Request, here, subtitle string) ui.Page {
	l := ui.PickLang(r)
	mode := ui.ModeWrite
	switch {
	case s.recovering:
		mode = ui.ModeRecovery
	case len(s.diag) > 0:
		mode = ui.ModeDiagnostic
	case s.st == nil:
		mode = ui.ModeViewOnly
	}
	return ui.Page{
		Title: ui.ScreenTitle(here, l), Subtitle: subtitle,
		Lang: l, LangHref: ui.SwitchHref(r, l.Other()),
		// 알림은 코드로 온다. 문장은 여기서 그 말로 만든다(주소에 실려 온 글을 그대로 보이지 않는다).
		Message: ui.NoticeLines(l, ui.DecodeNotices(r.URL.Query().Get(ui.MsgParam)), s.fileName, ""),
		Problem: ui.NoticeLines(l, ui.DecodeNotices(r.URL.Query().Get(ui.ProblemParam)), s.fileName, "\n"),
		CSRF:    csrfToken(r),
		Self:    here, Mode: mode,
		SettingsHref: s.settingsHref(),
		// rev는 여기서 재지 않는다. 화면 모델과 같은 시점에 잰 값(snapshot)을 처리기가 넣는다.
	}
}

// sub — 부제. 「무엇을 보고 있나」라 값은 그대로 두고 이름표만 그 말로 옮긴다.
func sub(parts ...string) string { return strings.Join(parts, " · ") }

// ── 리뷰 큐 ────────────────────────────────────────────────────────────────

// reviewSession — 리뷰 세션을 읽는다. **관측 결과가 있으면 그것이 정답지다.**
//
// 큐는 관측에서 파생된 것이라, 결과가 늘었는데 세션이 그대로면 화면이 옛 큐를 보여
// 준다 — 방금 나타난 UNDECLARED가 판정 대상에 없는 상태다. 그래서 읽을 때마다 다시 세우고,
// 사람이 적은 판정은 [review.Carry]가 들고 간다. 파일에 쓰는 것은 저장·확정할 때뿐이다.
func (s *server) reviewSession() (review.Session, []review.Warning, error) {
	prev, err := review.Load(s.path)
	loadErr := err
	if err != nil && (s.results == "" || !os.IsNotExist(err)) {
		return prev, nil, err
	}
	if s.results == "" {
		return prev, nil, nil
	}
	d, err := decl.Load(s.decl)
	if err != nil {
		return prev, nil, err
	}
	policy, err := s.assetPolicy()
	if err != nil {
		return prev, nil, err
	}
	b, err := review.FromResultsWith(s.results, d, s.orgName(), policy)
	if err != nil {
		return prev, nil, err
	}
	return carryStored(prev, loadErr, b.Session), b.Warnings, nil
}

// carryStored: 저장된 세션을 다시 세운 세션으로 옮긴다. **파일이 없는 것과 규칙 판이 빈 옛 파일을 여기서 가른다.**
// 값만으로는 둘이 같은 얼굴이라 review.Carry가 가르지 못한다. 파일이 없으면(loadErr가 「없음」) 새 세션이다.
// 파일이 있는데 규칙 판이 비었으면 옛 빌드가 연 세션이라 옮기지 않고 그대로 돌려준다. 옮기면 옛 결론이 지금
// 규칙의 근거에 실리고, 저장하면서 오늘의 규칙 판이 찍혀 「어느 규칙으로 본 판정인가」의 증거가 사라진다.
func carryStored(prev review.Session, loadErr error, next review.Session) review.Session {
	// 파일이 없으면 다시 세운 세션이 곧 새 세션이다. 빈 세션을 Carry에 넘기면 정책 지문이 비어 있어 옮기지 않고 빈 것을 돌려준다.
	if loadErr != nil {
		return next
	}
	if prev.RulesetVersion == "" {
		return prev
	}
	return review.Carry(prev, next)
}

func (s *server) review(w http.ResponseWriter, r *http.Request) {
	if s.needsDecl(w, r) {
		return
	}
	var wd *world
	rev, err := s.snapshotScreen(ui.ScreenReview, func() error {
		wd = s.load()
		return wd.reviewErr
	})
	if err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
		return
	}
	sf, warn := wd.review, wd.reviewWarn
	page := s.nextPage(r, ui.ScreenReview, s.path, s.steps(wd))
	// 세션의 스코프는 `org://이름`이다. 위쪽 맥락 줄에는 다른 화면과 같은 모양으로
	// 조직 이름만 적는다 — 한 껍데기에서 같은 자리가 화면마다 다르면 다른 값으로 읽힌다.
	page.Org = strings.TrimPrefix(sf.Scope, "org://")
	page.Warnings = ui.Warnings(page.Lang, warn)
	page.Rev = rev
	v := ui.NewReviewView(sf, page)
	v.Finalized = wd.reviewFinal.Locked()
	v.ScopeLock = s.scopeLockOf(sf)
	if v.ScopeLock == "" {
		if o, err := s.activationOffer(); err == nil {
			v.Activation = o
		}
	}
	if c := sf.RulesetChange; c != nil && c.Report != "" && filepath.Base(c.Report) == c.Report {
		if b, err := os.ReadFile(filepath.Join(filepath.Dir(s.path), c.Report)); err == nil {
			if rep, err := review.DecodeReport(b); err == nil {
				v.Report = &rep
			}
		}
	}
	html(w, r, func(out io.Writer) error { return ui.RenderReview(out, v) })
}

// applyReview — 폼 값을 지금 세션에 얹는다. **읽고 얹는다** — 화면이 자기 사본을 들고 있으면 그 사이
// 파일을 고친 사람의 편집이 사라진다. 저장소의 잠금 안에서 불린다.
func (s *server) applyReview(r *http.Request) (review.Session, error) {
	sf, _, err := s.reviewSession()
	if err != nil {
		return sf, err
	}
	// 정책 잠금을 규칙 판보다 먼저 본다. 정책 기록이 없는 세션은 기준선 회차가 규칙도 함께 넘긴다.
	if err := s.sameScopePolicy(sf); err != nil {
		return sf, err
	}
	if err := sameUpstreamRuleset(sf); err != nil {
		return sf, err
	}
	return ui.ApplyReview(sf, r.PostForm), nil
}

// sameScopePolicy: 저장된 세션을 지금 활성 정책으로 이어 쓸 수 있는가. 정책 기록이 없으면 기준선 회차가, 활성화 기록 없이
// 정책이 바뀌었으면 이전 정책 복원이나 정식 활성화가 넘어가는 길이다(review.ScopeChanged). 저장 · 확정 · 회차가 모두 본다.
func (s *server) sameScopePolicy(sf review.Session) error {
	active, err := scope.PolicyFileDigest(s.scopeAssets)
	if err != nil {
		return err
	}
	if l := review.ScopeLock(sf, active); l != "" {
		return &review.ScopeChanged{Lock: l, Session: sf.ScopePolicyDigestV1, Active: active}
	}
	return nil
}

// scopeLockOf: 화면과 카드가 보일 정책 잠금. 활성 정책을 읽지 못하면 잠그지 않고 빈 값이다(그때는 저장 · 확정이
// 읽기 오류로 막힌다). 결과 없이 세션 파일만 쓰는 서버도 같은 판정이다.
func (s *server) scopeLockOf(sf review.Session) string {
	active, err := scope.PolicyFileDigest(s.scopeAssets)
	if err != nil {
		return ""
	}
	return review.ScopeLock(sf, active)
}

// reviewScopeBaseline: 정책 기록이 없는 옛 세션에서 기준선 회차를 연다(POST). 활성화와 같은 순서로 pqcota 이력을 지금
// scope-assets.csv로 대조하고(운영자 진술은 받지 않는다), 일치할 때만 열며, 대조는 scope-baseline 처리 기록과 전환 보고서에
// 남는다. 정책 파일이 없으면 규칙 0개 정책을 채택하고, 형식 오류 · 읽기 실패는 열지 않는다. 같은 옛 세션에서 두 번 열 수 없다.
func (s *server) reviewScopeBaseline(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenReview
	if !s.writable(w, r, back) {
		return
	}
	if s.results == "" || s.decl == "" {
		errorPage(w, r, http.StatusConflict, ui.ErrInputMissing, nil)
		return
	}
	// (1) 입력 스냅샷: 화면이 본 rev. 지금 입력이 이미 다르면 대조하지 않고 멈춘다.
	chk := s.check(r)
	if !s.unchanged(chk) {
		s.refuse(w, r, http.StatusConflict, ui.RefusedStale, back, nil)
		return
	}
	active, err := scope.PolicyFileDigest(s.scopeAssets)
	if err != nil {
		fmt.Fprintln(os.Stderr, "scope baseline:", err)
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
		return
	}
	req := rulesetround.Request{OldPath: s.path, OutPath: s.path, Org: s.orgName(), NewID: review.NewSessionID(), Baseline: active,
		Rebuild: func() (review.Session, error) {
			d, err := decl.Load(s.decl)
			if err != nil {
				return review.Session{}, err
			}
			policy, err := s.assetPolicy()
			if err != nil {
				return review.Session{}, err
			}
			b, err := review.FromResultsWith(s.results, d, s.orgName(), policy)
			if err != nil {
				return review.Session{}, err
			}
			return b.Session, nil
		}}
	// (2) · (3) pqcota 이력 대조(지금 정책). 실패하면 아무것도 쓰지 않는다.
	res, err := s.reconcileUpstream(s.scopeAssets)
	if err != nil {
		if !s.upstreamRefuse(w, r, back, err) {
			s.fail(w, r, back, err, file(ui.PickLang(r), "policy", s.scopeAssets))
		}
		return
	}
	req.Upstream = recordOf(res)
	// (4) ~ (6) 곧바로 잠그고, 잠금 안에서 1의 rev를 다시 잰 뒤 쓴다.
	if _, err := rulesetround.Open(s.st, req, chk, s.waitTime()); err != nil {
		if errors.Is(err, rulesetround.ErrNotBaseline) {
			s.refuse(w, r, http.StatusConflict, ui.RefusedStale, back, nil)
			return
		}
		s.fail(w, r, back, err, file(ui.PickLang(r), "session", s.path))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeRulesetRoundOpened)}, nil)
}

// sameUpstreamRuleset: 세션이 지금 도구와 같은 상류 규칙 판인가. 다르거나 비었으면 그 세션 파일은 다시 쓰지
// 않는다(옮기지 않고 저장된 세션을 그대로 돌려준 경우다. carryStored). 저장 · 확정 · 새 회차가 모두 이것을 본다.
// 파일이 없는 경우는 여기까지 오지 않는다: 결과가 있으면 새 세션이 지금 규칙 판을 들고, 없으면 읽기에서 멈춘다.
func sameUpstreamRuleset(sf review.Session) error {
	if review.UpstreamRuleset(sf.RulesetVersion) != review.UpstreamRuleset(review.RulesetVersion) {
		return &review.RulesetChanged{Session: sf.RulesetVersion, Tool: review.RulesetVersion}
	}
	return nil
}

// reviewID: 리뷰 세션의 동일성. 파일에 적힌 세션 ID다.
func (s *server) reviewID() store.Identity {
	sf, _ := review.Load(s.path)
	return store.Identity{Kind: kindReview, Org: s.orgName(), SessionID: sessionName(sf.SessionID)}
}

func (s *server) save(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenReview
	if !s.writable(w, r, back) {
		return
	}
	err := s.st.SaveChecked(s.reviewID(), []string{s.path}, s.check(r), s.waitTime(), func() ([]store.Change, error) {
		sf, err := s.applyReview(r)
		if err != nil {
			return nil, err
		}
		b, err := review.Encode(sf)
		return []store.Change{{Path: s.path, Content: b}}, err
	})
	if err != nil {
		s.fail(w, r, back, err, file(ui.PickLang(r), "session", s.path))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeSaved)}, nil)
}

// finalize — **명령과 같은 검사를 거친다.** 여기서 따로 판정하지 않는다(review.Outputs가
// review.Finalize를 부른다). 확인 페이지(confirm.go)를 거친 요청만 받는다.
//
// 세션 · 계획(앞 판은 .prev로) · 판정 원장 · 영수증이 한 트랜잭션이다. 같은 세션을 같은 내용으로
// 다시 확정하면 아무것도 다시 쓰지 않는다.
func (s *server) finalize(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenReview
	l := ui.PickLang(r)
	files := []ui.FileRef{file(l, "session", s.path), file(l, "plan", s.planOut)}
	if !s.writable(w, r, back) {
		return
	}
	withJudg := s.judgments != ""
	targets := s.reviewTargets()
	if withJudg {
		files = append(files, file(l, "ledger", s.judgments))
	}
	// 확인 페이지가 서명한 지문. 잠금 안에서 다시 만들어 견준다 - 그 사이 파일이 바뀌었으면 쓰지 않는다.
	id := s.reviewID()
	payload, ok := s.confirmed(w, r, kindReview, back, id)
	if !ok {
		return
	}
	var written review.Output
	out, err := s.st.FinalizeChecked(id, targets, s.check(r), payload, s.waitTime(), func() (store.Parts, error) {
		sf, err := s.applyReview(r)
		if err != nil {
			return store.Parts{}, err
		}
		o, err := review.Outputs(sf, s.orgName(), withJudg, time.Now().Unix())
		if err != nil {
			return store.Parts{}, err
		}
		p, err := review.PayloadSHA256(sf, s.orgName(), withJudg)
		if err != nil {
			return store.Parts{}, err
		}
		// 이 계획을 만든 활성 정책의 지문. 영수증(형식 2)에 계획과 한 트랜잭션으로 적고, 04가 지금 활성 정책과 견준다.
		// 세션과 같은 잠금 안에서 같은 파일을 읽는다. 그 사이 파일이 바뀌면 rev 재확인이 쓰기를 막는다.
		pd, err := scope.PolicyFileDigest(s.scopeAssets)
		if err != nil {
			return store.Parts{}, err
		}
		// 세션이 세워질 때 읽은 정책과 지금 정책을 대조한다. 명령의 close와 같은 관문이다.
		if err := review.CheckScopePolicy(sf, pd); err != nil {
			return store.Parts{}, err
		}
		written = o
		parts := store.Parts{PayloadSHA256: p, ScopePolicy: pd, Replace: []store.Change{
			{Path: s.path, Content: o.Session}, {Path: s.planOut, Content: o.Plan, Backup: true}}}
		if withJudg && len(o.Judgments) > 0 {
			parts.Append = []store.Addition{{Path: s.judgments, Data: o.Judgments}}
		}
		return parts, nil
	})
	if err != nil {
		s.fail(w, r, back, err, files...)
		return
	}
	switch out.Status {
	case store.OutcomeAlready:
		redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeFinalizedAlready)}, nil)
	case store.OutcomeSuperseded:
		redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeFinalizedSuperseded)}, nil)
	default:
		msg := []ui.Notice{ui.N(ui.NoticeFinalizedPlan, len(written.Result.Plan.GetActions()), "plan")}
		if withJudg {
			msg = append(msg, ui.N(ui.NoticeJudgmentsSaved, written.Judged, "ledger"))
		}
		redirect(w, r, back, msg, nil)
	}
}

// ── 자산 스코프 ────────────────────────────────────────────────────────────

// scopeSession — 스코프 세션을 읽는다. **계층 파일이 있으면 그것이 정답지다.**
//
// 세션은 계층에서 파생된 것이라, 파일을 고쳐 놓고 세션을 안 고치면 화면이 옛 변경을
// 보여 준다. 그래서 읽을 때마다 계층에서 다시 세운다 — 사람이 적은 판정은 [scope.Reopen]
// 이 들고 간다. 파일에 쓰는 것은 저장·확정할 때뿐이다.
func (s *server) scopeSession() (scope.Session, []scope.LayerFile, error) {
	layers := s.layerFiles()
	sf, err := scope.LoadSession(s.scope)
	if err != nil && (len(layers) == 0 || !os.IsNotExist(err)) {
		return sf, nil, err
	}
	if len(layers) == 0 {
		return sf, nil, nil
	}
	files, err := scope.LoadLayers(layers)
	if err != nil {
		return sf, nil, err
	}
	var base *kscope.AssetPolicy
	if s.base != "" {
		if base, err = scope.LoadPolicyFile(s.base); err != nil {
			return sf, nil, err
		}
	}
	return scope.Reopen(sf, scope.Layers(files), base, s.orgName()), files, nil
}

func (s *server) scopeEdit(w http.ResponseWriter, r *http.Request) {
	if s.scope == "" {
		missingInput(w, r, "scope-session")
		return
	}
	if s.scopeMissing() {
		// **GET은 만들지 않는다.** 만들기 폼만 보이고, 만드는 것은 그 POST다(layerCreate).
		wd := s.load()
		p := s.nextPage(r, ui.ScreenScope, s.scope, s.steps(wd))
		html(w, r, func(out io.Writer) error { return ui.RenderLayerCreate(out, ui.LayerCreateView{Page: p}) })
		return
	}
	var wd *world
	rev, err := s.snapshotScreen(ui.ScreenScope, func() error {
		wd = s.load()
		return wd.scopeErr
	})
	if err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
		return
	}
	sf, files := wd.scope, wd.scopeFiles
	page := s.nextPage(r, ui.ScreenScope, s.scope, s.steps(wd))
	page.Org = sf.Org
	page.Rev = rev
	v := ui.NewScopeView(sf, page)
	if len(files) > 0 {
		v = v.Editable(files)
	}
	v.Finalized = wd.scopeFinal.Locked()
	// 자산 스코프를 방금 확정했고(확정 알림) 그 정책이 03과 같은 판정으로 활성화를 기다리면 다음 단계를 잇는다.
	if ui.HasNotice(r.URL.Query().Get(ui.MsgParam), ui.NoticeFinalizedPolicy) {
		if o, err := s.activationOffer(); err == nil && o != nil {
			v.ActivationNext = true
		}
	}
	html(w, r, func(out io.Writer) error { return ui.RenderScope(out, v) })
}

// scopeRules — 화면에서 고친 규칙을 계층 파일에 쓴다.
//
// **판정을 먼저 얹고 규칙을 쓴다.** 같은 폼에서 온 값이라, 규칙만 저장하면 그 사이에
// 적어 둔 결론이 날아간다. 계층 파일들과 세션이 한 트랜잭션이다.
func (s *server) scopeRules(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenScope
	layers := s.layerFiles()
	if len(layers) == 0 {
		missingInput(w, r, "layer")
		return
	}
	if !s.writable(w, r, back) {
		return
	}
	l := ui.PickLang(r)
	targets := append([]string{s.scope}, layers...)
	files := []ui.FileRef{file(l, "scope-session", s.scope)}
	for _, p := range layers {
		files = append(files, file(l, "layer", p))
	}
	var (
		was, next scope.Session
		edited    []scope.LayerFile
	)
	err := s.st.SaveChecked(s.scopeID(), targets, s.check(r), s.waitTime(), func() ([]store.Change, error) {
		sf, files, err := s.scopeSession()
		if err != nil {
			return nil, err
		}
		was = sf
		sf = ui.ApplyScope(sf, r.PostForm)
		// **저장할 수 없는 줄이 하나라도 있으면 쓰지 않는다.** 조건을 모두 비운 규칙을 지운 줄로 읽어 계층 파일에서
		// 빼지 않는다. 지우는 것은 「제거」로 표시한 줄뿐이다.
		var bad []ui.DeclFieldError
		if edited, bad = ui.ApplyLayers(files, r.PostForm); len(bad) > 0 {
			return nil, errRuleFields
		}
		var changes []store.Change
		for _, lf := range edited {
			b, err := scope.EncodeLayer(lf)
			if err != nil {
				return nil, err
			}
			changes = append(changes, store.Change{Path: lf.Path, Content: b})
		}
		// 규칙이 달라졌으니 변경을 다시 센다. 적어 둔 판정은 규칙 동일성으로 따라온다.
		var base *kscope.AssetPolicy
		if s.base != "" {
			if base, err = scope.LoadPolicyFile(s.base); err != nil {
				return nil, err
			}
		}
		next = scope.Reopen(sf, scope.Layers(edited), base, s.orgName())
		b, err := scope.EncodeSession(next)
		if err != nil {
			return nil, err
		}
		return append(changes, store.Change{Path: s.scope, Content: b}), nil
	})
	if errors.Is(err, errRuleFields) {
		s.scopeRefused(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, back, err, files...)
		return
	}
	n := 0
	for _, lf := range edited {
		n += len(lf.Layer.Rules)
	}
	msg := []ui.Notice{ui.N(ui.NoticeRulesSaved, n, len(edited), len(next.Changes), next.AuditedCount())}
	if next.Signature == "" && was.Signature != "" {
		// **말하지 않으면 사람은 서명이 남아 있다고 여긴다.**
		msg = append(msg, ui.N(ui.NoticeSignatureCleared))
	}
	redirect(w, r, back, msg, nil)
}

// errRuleFields: 규칙 양식에 저장을 막는 줄이 있다(조건이 모두 빈 규칙).
var errRuleFields = errors.New("the rule form has rows that cannot be saved")

// scopeRuleRemove — 규칙 줄의 「제거」와 「되돌리기」. **서버는 아무것도 바꾸지 않는다**(그래서 GET이다). 그 줄에 적혀 있던
// 값을 그대로 들고 표시만 바꾼 줄을 돌려준다. 파일에서 빠지는 것은 「규칙 저장」을 누를 때다.
func (s *server) scopeRuleRemove(w http.ResponseWriter, r *http.Request) {
	n := len(s.layerFiles())
	if n == 0 {
		missingInput(w, r, "layer")
		return
	}
	q := r.URL.Query()
	layer, err := strconv.Atoi(q.Get("layer"))
	if err != nil || layer < 0 || layer >= n {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	i, err := strconv.Atoi(q.Get("i"))
	if err != nil || i < 0 || i > maxRows {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	row := ui.RuleRowFromForm(q, layer, i, q.Get("undo") != "1")
	html(w, r, func(out io.Writer) error { return ui.RenderRuleState(out, ui.PickLang(r), layer, i, row) })
}

// scopeRow — 규칙 표의 「행 추가」.
func (s *server) scopeRow(w http.ResponseWriter, r *http.Request) {
	n := len(s.layerFiles())
	if n == 0 {
		missingInput(w, r, "layer")
		return
	}
	layer, err := strconv.Atoi(r.URL.Query().Get("layer"))
	if err != nil || layer < 0 || layer >= n {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	if err != nil || i < 0 || i > maxRows {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	html(w, r, func(out io.Writer) error { return ui.RenderRuleRow(out, ui.PickLang(r), layer, i) })
}

// applyScope — 폼 값을 지금 세션에 얹는다. 저장소의 잠금 안에서 불린다.
func (s *server) applyScope(r *http.Request) (scope.Session, error) {
	sf, _, err := s.scopeSession()
	if err != nil {
		return sf, err
	}
	return ui.ApplyScope(sf, r.PostForm), nil
}

// scopeID: 스코프 세션의 동일성.
func (s *server) scopeID() store.Identity {
	sf, _ := scope.LoadSession(s.scope)
	return store.Identity{Kind: kindScope, Org: s.orgName(), SessionID: sessionName(sf.SessionID)}
}

func (s *server) scopeSave(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenScope
	if s.scope == "" || s.scopeMissing() {
		missingInput(w, r, "scope-session")
		return
	}
	if !s.writable(w, r, back) {
		return
	}
	err := s.st.SaveChecked(s.scopeID(), []string{s.scope}, s.check(r), s.waitTime(), func() ([]store.Change, error) {
		if err := s.rulesPending(r); err != nil {
			return nil, err
		}
		sf, err := s.applyScope(r)
		if err != nil {
			return nil, err
		}
		b, err := scope.EncodeSession(sf)
		return []store.Change{{Path: s.scope, Content: b}}, err
	})
	if errors.Is(err, errRulesPending) {
		s.scopeRefused(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, back, err, file(ui.PickLang(r), "scope-session", s.scope))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeSaved)}, nil)
}

// errRulesPending: 양식의 규칙이 계층 파일과 다른데 규칙을 쓰지 않는 버튼(「저장만」 · 「확정」)으로 왔다.
var errRulesPending = errors.New("the form carries rule edits that are not saved to the layer files")

// rulesPending — 양식에 저장하지 않은 규칙 편집이 있으면 errRulesPending. 저장소의 잠금이나 스냅샷 안에서 부른다.
//
// 「저장만」은 세션만 쓰고 화면을 파일에서 다시 그린다. 규칙을 고친 채 누르면 고친 규칙이 알림 없이 사라졌다. 화면
// 아래에 붙어 있는 줄이 그 버튼이라 더 쉽게 눌린다.
func (s *server) rulesPending(r *http.Request) error {
	_, files, err := s.scopeSession()
	if err != nil {
		return err
	}
	edited, err := ui.RulesEdited(files, r.PostForm)
	if err != nil {
		return err
	}
	if edited {
		return errRulesPending
	}
	return nil
}

// scopeRefused — 「규칙 저장」 · 「저장만」 · 「확정」을 거절한 스코프 화면(422). 「대상 노드와 기대 상태」 화면의 declRefused와 같다: 돌려보내지 않고 그 자리에서
// 그려, 고친 규칙 · 적은 결론 · 승인 칸을 요청에 실려 온 그대로 보인다. 아무것도 쓰지 않았으므로 받은 rev를 그대로 싣는다.
func (s *server) scopeRefused(w http.ResponseWriter, r *http.Request) {
	wd := s.load()
	if wd.scopeErr != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, wd.scopeErr)
		return
	}
	page := s.nextPage(r, ui.ScreenScope, s.scope, s.steps(wd))
	page.Org = wd.scope.Org
	page.Rev = r.PostForm.Get(ui.RevField)
	// 규칙 줄은 틀린 줄과 「제거」로 표시한 줄까지 적은 그대로 그린다. 저장을 막은 줄이 있으면 그 줄을 짚는다.
	v := ui.NewScopeView(ui.ApplyScope(wd.scope, r.PostForm), page).EditableForm(wd.scopeFiles, r.PostForm)
	v.RulesUnsaved = len(v.FieldErrors) == 0
	var buf bytes.Buffer
	if err := ui.RenderScope(&buf, v); err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInternal, fmt.Errorf("rendering: %w", err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_, _ = w.Write(buf.Bytes())
}

// scopeFinalize — **명령과 같은 검사를 거친다.** 세션 · 정책 CSV(앞 판은 .prev로) · 판정 원장 ·
// 영수증이 한 트랜잭션이다.
func (s *server) scopeFinalize(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenScope
	if s.scope == "" || s.scopeMissing() {
		missingInput(w, r, "scope-session")
		return
	}
	if !s.writable(w, r, back) {
		return
	}
	l := ui.PickLang(r)
	withJudg := s.judgments != ""
	targets := s.scopeTargets()
	files := []ui.FileRef{file(l, "scope-session", s.scope), file(l, "policy", s.scopeOut)}
	if withJudg {
		files = append(files, file(l, "ledger", s.judgments))
	}
	id := s.scopeID()
	payload, ok := s.confirmed(w, r, kindScope, back, id)
	if !ok {
		return
	}
	var written scope.Output
	out, err := s.st.FinalizeChecked(id, targets, s.check(r), payload, s.waitTime(), func() (store.Parts, error) {
		sf, err := s.applyScope(r)
		if err != nil {
			return store.Parts{}, err
		}
		o, err := scope.Outputs(sf, s.orgName(), withJudg, time.Now().Unix())
		if err != nil {
			return store.Parts{}, err
		}
		p, err := scope.PayloadSHA256(sf, s.orgName(), withJudg)
		if err != nil {
			return store.Parts{}, err
		}
		written = o
		parts := store.Parts{PayloadSHA256: p, Replace: []store.Change{
			{Path: s.scope, Content: o.Session}, {Path: s.scopeOut, Content: o.Policy, Backup: true}}}
		if withJudg && len(o.Judgments) > 0 {
			parts.Append = []store.Addition{{Path: s.judgments, Data: o.Judgments}}
		}
		return parts, nil
	})
	if err != nil {
		s.fail(w, r, back, err, files...)
		return
	}
	switch out.Status {
	case store.OutcomeAlready:
		redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeFinalizedAlready)}, nil)
	case store.OutcomeSuperseded:
		redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeFinalizedSuperseded)}, nil)
	default:
		msg := []ui.Notice{ui.N(ui.NoticeFinalizedPolicy, len(written.Result.Policy.Rules), "policy")}
		if withJudg {
			msg = append(msg, ui.N(ui.NoticeJudgmentsSaved, written.Judged, "ledger"))
		}
		redirect(w, r, back, msg, nil)
	}
}

// ── 대조 ───────────────────────────────────────────────────────────────────

// survey — 관측을 모아 선언과 대조한 것을 보여 준다. **계산은 report 패키지가 한다** —
// 명령(`pqcaton-report`)이 글로 찍는 것과 같은 것을 표로 그린다.
func (s *server) survey(w http.ResponseWriter, r *http.Request) {
	if s.needsDecl(w, r) {
		return
	}
	if s.results == "" {
		missingInput(w, r, "results")
		return
	}
	var wd *world
	if _, err := s.snapshotScreen(ui.ScreenSurvey, func() error {
		wd = s.load()
		return wd.resErr
	}); err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
		return
	}
	res := wd.res
	page := s.nextPage(r, ui.ScreenSurvey, s.results, s.steps(wd))
	page.Org = res.Org
	v := ui.NewSurveyView(res, page).WithSource(s.surveySource(wd))
	// 잘 끝난 마지막 관측의 요약과 로그는 여기서 보인다(01은 여기로 오는 단추만 둔다).
	if s.hosts != "" {
		if st := s.runStatus(); st != nil && st.Folded() {
			v.LastRun = st
		}
	}
	// 자산 스코프와 이력 적재(전에는 01에 있었다).
	if s.scope != "" || s.hosts != "" {
		ov := ui.ObserveView{Page: page, Remote: s.hosts != ""}
		ov.Scope = s.observeScope(page.Lang, s.steps(wd))
		if s.hosts != "" && s.results != "" {
			// 적재 확인의 rev는 접근 정보의 것이다(01에 있을 때와 같다). 02의 rev를 그대로 실으면 적재 양식이 늘 「화면이
			// 오래됐다」로 거절된다. 그 구역의 모델과 같은 시점의 rev를 잰다.
			rev, err := s.snapshot(ui.IngestConfirmPath, func() error {
				ov.HasResults, ov.Ingest = true, s.ingestView(r.URL.Query().Get(ui.IngestRunParam))
				ov.Policy = s.policyView()
				return nil
			})
			if err != nil {
				errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
				return
			}
			ov.Page.Rev = rev
		}
		v.ScopeIngest = &ov
	}
	// 03과 같은 판정이다. 할 수 없으면(같은 정책 · 확정하지 않은 후보 · 잠긴 세션) 알리지 않는다.
	if o, err := s.activationOffer(); err == nil {
		v.Activation = o
	}
	html(w, r, func(out io.Writer) error { return ui.RenderSurvey(out, v) })
}

// surveyPicture — 02의 대조 그림 조각. **02 화면은 `dot`을 돌리지 않고 뜬다**: 먼저 읽을 것은 대조 결과와 판정할 항목 수이고,
// 그림이 느려도 표와 03으로 가는 길은 바로 쓸 수 있어야 한다. 이력 화면과 같은 renderDOT(검사 · 시간 · 크기 상한)을 지난다.
// 그리지 못하면 까닭과 DOT 원문을 준다. 끼워 넣는 쪽이 오류 응답을 싣지 않으므로 그때도 200이다.
func (s *server) surveyPicture(w http.ResponseWriter, r *http.Request) {
	l := ui.PickLang(r)
	var dot, svg, state string
	wd := s.load()
	unreadable := s.results == "" || wd.resErr != nil || wd.res == nil
	if !unreadable {
		dot = reconcile.RenderTopologyDOT(wd.res.Edges, wd.res.Uncovered, wd.res.UnconfirmedEdges)
		svg, state = renderDOT(dot)
	}
	html(w, r, func(out io.Writer) error { return ui.RenderSurveyPicture(out, l, svg, state, dot, unreadable) })
}

// surveyDOT — 02의 대조 그림의 DOT. `dot`이 없어도, 그림 조각을 받지 않는 브라우저에서도 받을 수 있다.
func (s *server) surveyDOT(w http.ResponseWriter, r *http.Request) {
	wd := s.load()
	if s.results == "" || wd.resErr != nil || wd.res == nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, fmt.Errorf("survey topology: %w", wd.resErr))
		return
	}
	w.Header().Set("Content-Type", "text/vnd.graphviz; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="pqcaton-topology.dot"`)
	_, _ = io.WriteString(w, reconcile.RenderTopologyDOT(wd.res.Edges, wd.res.Uncovered, wd.res.UnconfirmedEdges))
}

// ── 인벤토리 조회 ──────────────────────────────────────────────────────────

// inventory — 찾아보는 자리. **절차의 한 단계가 아니다.**
//
// 대조 화면은 지금 대조한 것을 전부 늘어놓는다 — 수천 대에서는 그 자체가 못 쓰는
// 화면이다. 여기서는 조건을 걸어 찾고, 자산 하나의 판정 이력을 열고, 정책이 뺀 것과 근거가
// 바뀐 판정을 본다. **전부 손에 든 파일에서 나온다.**
func (s *server) inventory(w http.ResponseWriter, r *http.Request) {
	if s.needsDecl(w, r) {
		return
	}
	if s.results == "" {
		missingInput(w, r, "results")
		return
	}
	var (
		wd *world
		v  ui.InventoryView
	)
	// **본문도 묶음 안에서 만든다.** 정책 · 원장은 조회 본문만 읽는 파일이라, 묶음 밖에서 읽으면 카드와
	// 본문이 다른 시점을 보인다.
	if _, err := s.snapshotScreen(ui.ScreenInventory, func() (err error) {
		wd = s.load()
		if wd.resErr != nil {
			return wd.resErr
		}
		// **조회는 절차 카드에 넣지 않는다** — 단계가 아니라 아무 때나 들어오는 자리다.
		// 그래도 위쪽 카드는 그대로 세워 둔다. 어디서 들어왔든 절차가 어디까지 왔는지는
		// 보여야 한다.
		page := s.nextPage(r, ui.ScreenInventory, s.results, s.steps(wd))
		page.Org = wd.res.Org
		v = ui.NewInventoryView(wd.res, ui.FilterFrom(r.URL.Query()), page)
		if v, err = s.withPolicy(v); err != nil {
			return err
		}
		v, err = s.withLedger(v, wd.res, r.URL.Query().Get("subject"))
		return err
	}); err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
		return
	}
	html(w, r, func(out io.Writer) error { return ui.RenderInventory(out, v) })
}

// withPolicy — 「안 보고 있는 것」. 확정된 정책 CSV가 있어야 셀 수 있다.
func (s *server) withPolicy(v ui.InventoryView) (ui.InventoryView, error) {
	pol, err := scope.LoadPolicyFile(s.scopeOut)
	if err != nil {
		// **없는 것은 오류가 아니다.** 아직 정책을 확정하지 않았을 뿐이고, 화면은 그
		// 절에서 무엇을 주면 열리는지 알린다.
		if os.IsNotExist(err) {
			return v, nil
		}
		return v, err
	}
	results, _, err := report.LoadResults(s.results)
	if err != nil {
		return v, err
	}
	// **명령(`pqcaton-scope review`)과 같은 계산이다.**
	ex, err := scope.ExcludedFromResults(pol, results)
	if err != nil {
		return v, err
	}
	prior, err := s.ledger()
	if err != nil {
		return v, err
	}
	return v.WithUnseen(ex, scope.Review(ex, prior, time.Now().Unix(), defaultTTLDays*24*60*60)), nil
}

// withLedger — 판정 이력과 「근거가 바뀐 판정」.
func (s *server) withLedger(v ui.InventoryView, res *report.Result, subject string) (ui.InventoryView, error) {
	if s.judgments == "" {
		return v, nil
	}
	all, err := s.ledger()
	if err != nil {
		return v, err
	}
	// 지금 관측이 만드는 근거. **명령의 delta와 같은 계산이라야** 화면과 명령이 같은
	// 것을 「바뀌었다」고 알린다.
	basis := map[string]string{}
	for _, rec := range res.Assets {
		basis[review.Key(rec.Key)] = decision.HashBasis(string(rec.State), rec.Key.Runtime)
	}
	return v.WithLedger(all, basis, subject), nil
}

// ledger — 원장을 통째로 읽는다. 없으면 빈 목록이다.
func (s *server) ledger() ([]decision.Judgment, error) {
	if s.judgments == "" {
		return nil, nil
	}
	store, err := decision.NewFileJudgmentStore(org.ID(s.orgName()), s.judgments)
	if err != nil {
		return nil, err
	}
	saved, err := store.All()
	if err != nil {
		return nil, err
	}
	out := make([]decision.Judgment, 0, len(saved))
	for _, j := range saved {
		out = append(out, *j)
	}
	return out, nil
}

// defaultTTLDays — 제외 승인의 유효기간. `pqcaton-scope`와 같은 값이라야 화면과 명령이
// 같은 것을 「오래됐다」고 알린다.
const defaultTTLDays = 180

// ── 선언 ───────────────────────────────────────────────────────────────────

// declEdit — 선언 화면.
func (s *server) declEdit(w http.ResponseWriter, r *http.Request) {
	// 작업 폴더에 선언이 아직 없으면 만들기를 낸다. GET은 아무것도 만들지 않는다.
	if s.workspace != "" && !s.declReady() {
		p := s.nextPage(r, ui.ScreenDecl, s.decl, s.steps(s.load()))
		html(w, r, func(out io.Writer) error {
			return ui.RenderDeclCreate(out, ui.DeclCreateView{Page: p, Org: s.orgName()})
		})
		return
	}
	s.declScreen(w, r)
}

// nextPage — 다음 판 껍데기가 쓰는 값을 얹는다.
//
// **절차 카드는 여기서 만든다.** 상태를 아는 화면부터 채우는데, 지금은 선언 하나다 —
// 카드 하나를 채우려면 그 화면의 계산을 매 요청마다 돌려야 하고, 대조는 계산이 무겁다.
func (s *server) nextPage(r *http.Request, here, subtitle string, st ui.StepState) ui.Page {
	p := s.page(r, here, subtitle)
	p.Org = s.orgName()
	p.Results = s.results
	p.Steps = ui.StepsFor(p.Lang, here, s.screens(), st)
	// 관측 화면이 없으면(작업 폴더 없이 띄웠다) 자산 스코프 화면으로 가는 길을 번호 없는 링크로 둔다.
	if sc := s.screens(); sc.Scope && !sc.Observe {
		p.ScopeHref, p.ScopeText = ui.ScreenScope, ui.ScreenTitle(ui.ScreenScope, p.Lang)
	}
	if s.screens().Inventory {
		p.InventoryHref = ui.ScreenInventory
		p.InventoryText = ui.InventoryLabel(p.Lang)
	}
	if (here == ui.ScreenSurvey || here == ui.ScreenReview) && s.resultsEmpty() {
		p.EmptyResults = s.results
	}
	return p
}

// resultsEmpty: 관측 결과 폴더에 파일이 하나도 없는가(숨은 파일은 세지 않는다). 읽지 못하면 비었다고 하지 않는다.
func (s *server) resultsEmpty() bool {
	if s.results == "" {
		return false
	}
	ents, err := os.ReadDir(s.results)
	if err != nil {
		return false
	}
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), ".") {
			return false
		}
	}
	return true
}

func (s *server) declScreen(w http.ResponseWriter, r *http.Request) {
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	var wd *world
	rev, err := s.snapshotScreen(ui.ScreenDecl, func() error {
		wd = s.load()
		return wd.declErr
	})
	if err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInputBroken, err)
		return
	}
	d, seen, unmatched := wd.decl, wd.seen, wd.unmatched
	// **부제에는 파일만 적는다.** 조직은 위쪽 맥락 줄에 이미 있어서, 그대로 두면
	// 같은 값이 한 화면에 두 번 나온다.
	page := s.nextPage(r, ui.ScreenDecl, s.decl, s.steps(wd))
	page.Org = d.OrgOrDefault()
	page.Rev = rev
	v := ui.NewDeclView(d, page).WithObserved(seen, unmatched)
	v.Access = s.declAccess(page, wd)
	// 노드 하나만 고치는 화면: 주소의 노드가 선언에 있을 때만.
	if want := r.URL.Query().Get(ui.NodeParam); want != "" {
		for _, n := range d.Nodes {
			if n.Name == want {
				v.Focus = want
			}
		}
		// 새 노드 하나를 더하는 화면: 맨 끝에 빈 노드 줄과 그 접속 정보 줄을 하나씩 둔다.
		if want == ui.NodeNew {
			v.Focus, v.Adding = ui.NodeNew, true
			v.Nodes = append(v.Nodes, ui.DeclNode{})
		}
		if v.Focus != "" && v.Access != nil {
			v.Access.Single = true
			for i := range v.Access.Hosts {
				if v.Access.Hosts[i].NodeID != v.Focus {
					v.Access.Hosts[i].Hidden = true
				}
			}
			if v.Adding {
				v.Access.Hosts = append(v.Access.Hosts, ui.HostRow{NewFor: strconv.Itoa(len(v.Nodes) - 1), Declared: true})
			}
		}
		// 그 노드의 기대 통신만 보인다(다른 노드 사이의 통신은 숨겨 싣는다).
		if v.Focus != "" {
			v = v.WithNodeEdges(v.Focus, d.Edges)
		}
	}
	html(w, r, func(out io.Writer) error { return ui.RenderDecl(out, v) })
}

// declAccess: 노드를 고치는 화면에 함께 싣는 접속 정보 양식. 작업 폴더 모드가 아니면(접근 정보의 자리가 없다) nil이다.
// 양식의 rev는 접근 정보 저장이 견주는 것(01 관측의 입력)이다.
func (s *server) declAccess(page ui.Page, wd *world) *ui.ObserveView {
	if s.hosts == "" {
		return nil
	}
	// 접근 정보의 rev는 읽기 전과 뒤에 재어 같을 때만 싣는다. 다르면(읽는 사이 파일이 바뀌었다) 빈 값이고, 그 양식의
	// 저장은 「화면이 오래됐다」로 거절된다.
	before, _ := store.Rev(s.hostsInputs())
	hosts, err := s.loadHosts()
	if err != nil {
		return nil
	}
	page.Rev = ""
	if after, err := store.Rev(s.hostsInputs()); err == nil && after == before {
		page.Rev = after
	}
	page.Self = ui.ScreenDecl
	v := ui.NewObserveView(hosts, page)
	v.Remote = true
	names, declKnown := s.declaredNodes()
	v.Hosts = ui.HostFormRows(names, declKnown, hosts, s.hostLines(len(hosts)))
	v.Targets = s.observeTargets(hosts, wd)
	return &v
}

// observedFrom — 노드마다 **관측된** 자산. 컴포넌트 칸의 후보다. 대조 결과는 부르는 쪽이 이미 만든 것을 받는다.
//
// **관측 결과에 적힌 이름이 곧 맞는 이름이다.** 대조는 글자 그대로 같을 때만 맞는데, 관측 이름은
// `.so` 뒤가 떼인 채로 온다 — 사람이 대조 화면을 보고 옮겨 적으면 거기서 틀린다.
//
// 결과를 읽지 못해도 선언 화면은 열려야 한다. 후보는 거들 뿐이고, 없으면 손으로 적는다.
// unmatched — 관측에는 있는데 어느 선언 노드에도 붙지 않은 노드 이름. 「관측 이름」 칸의
// 후보다. 붙지 않았다는 것은 그 노드의 자산이 통째로 UNDECLARED로 오른다는 뜻이고, 그것은
// 선언이 틀려서가 아니라 이름이 서로 달라서다.
func observedFrom(d decl.Declaration, res *report.Result) (map[string][]ui.DeclAsset, []string) {
	declared := map[string]bool{}
	for _, n := range d.Nodes {
		declared[n.Name] = true
	}
	out := map[string][]ui.DeclAsset{}
	odd := map[string]bool{}
	for _, a := range res.Assets {
		if a.State == reconcile.Unobserved {
			continue // 선언만 있고 관측되지 않은 것은 후보가 아니다
		}
		out[a.Key.NodeID] = append(out[a.Key.NodeID],
			ui.DeclAsset{Runtime: a.Key.Runtime, Component: a.Key.Component})
		if !declared[a.Key.NodeID] {
			odd[a.Key.NodeID] = true
		}
	}
	for node := range res.SeenBy {
		if !declared[node] {
			odd[node] = true
		}
	}
	names := make([]string, 0, len(odd))
	for n := range odd {
		names = append(names, n)
	}
	return out, names
}

// declRow — 「행 추가」. 빈 줄 하나와, 번호가 하나 오른 버튼을 돌려준다.
//
// **페이지를 다시 띄우지 않는 이유가 전부다** — 다시 띄우면 아직 저장하지 않은 편집이
// 날아간다. 줄이 몇 개 필요한지는 쓰기 전에는 알 수 없으니, 미리 열어 둔 빈 줄로는
// 모자란 날이 온다.
//
// 번호는 밖에서 오는 값이라 받는 대로 믿지 않는다.
func (s *server) declRow(w http.ResponseWriter, r *http.Request) {
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	kind := r.URL.Query().Get("kind")
	if !ui.ValidKind(kind) {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	i, err := strconv.Atoi(r.URL.Query().Get("i"))
	if err != nil || i < 0 || i > maxRows {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	// 자산은 어느 노드의 것인지가 함께 온다 — 그 번호도 밖에서 오는 값이다.
	node := 0
	if v := r.URL.Query().Get("node"); v != "" {
		if node, err = strconv.Atoi(v); err != nil || node < 0 || node > maxRows {
			errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
			return
		}
	}
	// 노드 화면의 두 통신 표는 줄의 식별자를 함께 쓰고, 표마다의 행 수를 따로 든다.
	if kind == ui.KindOwnEdge || kind == ui.KindInEdge {
		cnt := [2]int{}
		for j, name := range []string{"out", "in"} {
			if cnt[j], err = strconv.Atoi(r.URL.Query().Get(name)); err != nil || cnt[j] < 0 || cnt[j] > maxRows {
				errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
				return
			}
		}
		html(w, r, func(out io.Writer) error { return ui.RenderEdgeRow(out, ui.PickLang(r), kind, i, cnt[0], cnt[1]) })
		return
	}
	html(w, r, func(out io.Writer) error { return ui.RenderRow(out, ui.PickLang(r), kind, node, i) })
}

// declRemove — 「제거」. **빈 응답을 돌려준다** — 지우는 것은 브라우저가 하고(htmx가
// 그 줄을 빈 것으로 갈아 끼운다), 파일이 달라지는 것은 저장할 때뿐이다.
//
// 서버가 아무것도 바꾸지 않으므로 GET이다. 새로고침으로 무엇이 다시 일어나지 않는다.
func (s *server) declRemove(w http.ResponseWriter, r *http.Request) {
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
}

// maxRows — 한 표에 열어 줄 줄 수의 상한. 사람이 화면에서 손으로 넣는 자리라 이보다
// 많아질 일이 없다. 많다면 파일을 만들어 넣을 일이다.
const maxRows = 10000

// errDeclForm: 선언 양식에 저장을 막는 칸이 있다. 저장소의 build가 이것을 돌려주면 아무것도 쓰이지 않는다.
var errDeclForm = errors.New("the declaration form has fields that cannot be saved")

func (s *server) declSave(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenDecl
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	if !s.writable(w, r, back) {
		return
	}
	var (
		d         decl.Declaration
		bad       []ui.DeclFieldError
		hostPrev  []inventory.Host
		hostForm  url.Values
		hostIssue []ui.HostProblem
	)
	// 접속 정보가 같은 양식에 실려 왔으면 같은 저장에서 함께 쓴다(선언은 선언 파일에, 접속 정보는 hosts.csv에).
	withHosts := s.hosts != "" && ui.HasHostFields(r.PostForm)
	paths := []string{s.decl}
	if withHosts {
		paths = append(paths, s.hosts)
	}
	id := store.Identity{Kind: kindDecl, Org: s.orgName(), SessionID: "declaration"}
	err := s.st.SaveChecked(id, paths, s.check(r), s.waitTime(), func() ([]store.Change, error) {
		prev, err := decl.Load(s.decl)
		if err != nil {
			return nil, err
		}
		// **틀린 칸이 하나라도 있으면 쓰지 않는다.** 이름이나 IP를 비운 줄을 지운 것으로, 숫자가 아닌 포트를 0으로 읽어
		// 저장하지 않는다. rev는 이미 맞았으므로(이 build는 그 뒤에 불린다) 거절한 화면은 같은 rev로 다시 저장할 수 있다.
		// 양식을 연 뒤 접근 정보 파일이 바뀌었으면 저장하지 않는다(양식에 숨어 실린 옛 값이 그 변경을 덮는다).
		if withHosts {
			if cur, rerr := store.Rev(s.hostsInputs()); rerr != nil || cur != r.PostForm.Get(ui.HostsRevField) {
				return nil, fmt.Errorf("%w: the access details changed after this form was opened", store.ErrStale)
			}
		}
		// 노드 ID를 바꿨으면 그 노드의 통신 엣지도 같은 저장에서 새 ID를 따른다. 새 ID가 다른 노드와 겹치면 전체를 거절한다.
		// 노드 화면의 통신 줄은 보내는 쪽을 칸으로 받지 않는다. 그 노드의 ID로 채운다.
		if focus := r.PostForm.Get(ui.NodeParam); focus != "" {
			ui.OwnEdgesInForm(r.PostForm, focus)
		}
		if _, bad = ui.RenameInForm(r.PostForm); len(bad) > 0 {
			return nil, errDeclForm
		}
		// 노드 하나를 고치는 화면의 저장은 그 노드의 것만 바꾼다. 숨겨 실린 다른 줄에 전부터 있던 흠이 이 저장을 막지 않는다.
		if focus := r.PostForm.Get(ui.NodeParam); focus != "" {
			d, bad = ui.ApplyDeclNode(prev, r.PostForm, focus)
		} else {
			d, bad = ui.ApplyDecl(prev, r.PostForm)
		}
		if len(bad) > 0 {
			return nil, errDeclForm
		}
		b, err := decl.Encode(d)
		if err != nil {
			return nil, err
		}
		// **선언이 달라지지 않았으면 선언 파일을 쓰지 않는다.** 접속 정보만 고친 저장은 선언 파일의 바이트를 그대로 둔다
		// (다시 인코딩하면 끝의 줄바꿈 같은 것이 달라진다).
		var changes []store.Change
		if pb, perr := decl.Encode(prev); perr != nil || !bytes.Equal(pb, b) {
			changes = append(changes, store.Change{Path: s.decl, Content: b})
		}
		if !withHosts {
			if len(changes) == 0 {
				return nil, errNothingChanged
			}
			return changes, nil
		}
		// 접속 정보: 지금 파일을 다시 읽고, 양식의 줄을 저장할 선언에 맞춘 뒤(이름 변경 · 노드 제거) 적용한다. 고치지 않은
		// 행은 파일의 바이트를 그대로 둔다. 달라진 것이 없으면 쓰지 않는다.
		if hostPrev, err = s.loadHosts(); err != nil {
			return nil, err
		}
		raw, rerr := os.ReadFile(s.hosts)
		if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return nil, rerr
		}
		// 스코프 목록에만 있는 노드도 선언의 노드다(그 노드의 접속 행을 선언 밖의 것으로 보지 않는다).
		names := ui.DeclNodeNames(d)
		var olds []string
		hostForm, olds = ui.HostFormForDecl(r.PostForm, names)
		saved, from, problems := ui.ApplyHosts(hostPrev, hostForm, append(append([]string(nil), names...), olds...), true)
		if len(problems) > 0 {
			hostIssue = problems
			return nil, errHostsForm
		}
		hb, err := ui.EncodeHostsKeeping(raw, hostPrev, saved, from)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(hb, raw) {
			changes = append(changes, store.Change{Path: s.hosts, Content: hb})
		}
		if len(changes) == 0 {
			return nil, errNothingChanged
		}
		return changes, nil
	})
	// 바뀐 것이 없으면 아무 파일도 쓰지 않았다. 저장한 것으로 알리고 돌아간다.
	if errors.Is(err, errNothingChanged) {
		err = nil
	}
	if errors.Is(err, errDeclForm) {
		s.declRefused(w, r, nil, nil, bad)
		return
	}
	if errors.Is(err, errHostsForm) {
		s.declRefused(w, r, hostPrev, hostIssue, nil)
		return
	}
	if err != nil {
		s.fail(w, r, back, err, file(ui.PickLang(r), "declaration", s.decl))
		return
	}
	s.adoptOrg(d.Org)
	msg := []ui.Notice{ui.N(ui.NoticeDeclSaved, len(d.Nodes), len(d.Assets), len(d.Edges))}
	// **저장은 됐지만 앞뒤가 안 맞으면 그 사실을 함께 알린다.** 막지는 않는다.
	if p := decl.Check(d); len(p) > 0 {
		msg = append(msg, ui.N(ui.NoticeDeclStillOff, len(p)))
	}
	// 노드 하나를 고치는 화면에서 저장했으면 01의 노드 표로 돌아간다.
	if r.PostForm.Get(ui.NodeParam) != "" && s.hosts != "" {
		back = ui.ScreenObserve
	}
	redirect(w, r, back, msg, nil)
}

// errNothingChanged: 저장할 내용이 파일과 같다. 아무것도 쓰지 않는다(오류가 아니다).
var errNothingChanged = errors.New("nothing changed")

// errHostsForm: 함께 실려 온 접속 정보에 저장을 막는 줄이 있다. 아무것도 쓰이지 않는다.
var errHostsForm = errors.New("the access details in the form cannot be saved")

// declRefused — 저장을 거절한 선언 화면(422). **돌려보내지 않고 그 자리에서 그린다**: 돌려보내면 화면이 파일에서 다시
// 그려져 사람이 적은 값이 사라진다. 양식의 값은 요청에 실려 온 그대로이고, 절차 카드와 관측 후보만 파일에서 읽는다.
// 파일은 바뀌지 않았으므로 요청이 들고 온 rev를 그대로 싣는다.
func (s *server) declRefused(w http.ResponseWriter, r *http.Request, hostPrev []inventory.Host, hostIssue []ui.HostProblem, bad []ui.DeclFieldError) {
	wd := s.load()
	page := s.nextPage(r, ui.ScreenDecl, s.decl, s.steps(wd))
	if wd.declErr == nil {
		page.Org = wd.decl.OrgOrDefault()
	}
	page.Rev = r.PostForm.Get(ui.RevField)
	v := ui.NewDeclFormView(r.PostForm, page).WithObserved(wd.seen, wd.unmatched)
	// 노드 하나를 고치는 저장을 막는 것은 그 노드의 칸뿐이다. 숨겨 실린 다른 줄의 흠은 저장을 막지 않았으므로 짚지 않는다.
	if f := r.PostForm.Get(ui.NodeParam); f != "" {
		if wd.declErr == nil {
			v = v.WithNodeEdges(f, wd.decl.Edges)
		}
		if own := v.OwnErrors(f); len(own) > 0 || len(bad) == 0 {
			v.FieldErrors, v.Refused = own, true
		}
	}
	// 양식을 읽는 것만으로는 드러나지 않는 거절(다른 노드와 겹치는 노드 ID)도 그 칸의 오류로 보인다.
	if len(v.FieldErrors) == 0 && len(bad) > 0 {
		v.FieldErrors, v.Refused = bad, true
	}
	// 접속 정보의 칸도 받은 값 그대로 다시 그린다. 비밀번호는 양식에 없고 응답에도 싣지 않는다.
	if s.hosts != "" && ui.HasHostFields(r.PostForm) {
		if hostPrev == nil {
			hostPrev, _ = s.loadHosts()
		}
		ap := page
		ap.Rev = r.PostForm.Get(ui.HostsRevField)
		av := ui.ObserveView{Page: ap, Hosts: ui.HostRowsFrom(hostPrev, r.PostForm), Problems: hostIssue, Remote: true}
		av.Targets = s.observeTargets(hostPrev, nil)
		v.Access = &av
	}
	// 노드 하나만 다루는 화면에서 저장했더라도, 막은 칸이 숨겨진 다른 줄에 있으면 전체를 보인다(까닭이 보여야 한다).
	focus := r.PostForm.Get(ui.NodeParam)
	if focus != "" && v.ErrorsOutside(focus) {
		focus = ""
	}
	if focus != "" {
		v.Focus = focus
		if focus == ui.NodeNew {
			v.Adding = true
			if len(v.Nodes) == 0 || v.Nodes[len(v.Nodes)-1].Was != "" {
				v.Nodes = append(v.Nodes, ui.DeclNode{})
			}
		}
		if v.Access != nil {
			v.Access.Single = true
			for i := range v.Access.Hosts {
				if v.Access.Hosts[i].NewFor != "" {
					continue
				}
				if v.Access.Hosts[i].NodeID != focus && v.Access.Hosts[i].Was != focus {
					v.Access.Hosts[i].Hidden = true
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := ui.RenderDecl(&buf, v); err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInternal, fmt.Errorf("rendering: %w", err))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusUnprocessableEntity)
	_, _ = w.Write(buf.Bytes())
}

// health: 이 화면의 상태 디렉토리 ID. 실행기가 낡은 주소나 다른 화면을 열지 않게 견주는 값이다. 보기 전용
// (상태 디렉토리 없음)이면 빈 값이다.
func (s *server) health(w http.ResponseWriter, r *http.Request) {
	id := ""
	if s.st != nil {
		id = s.st.ID
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, id+"\n")
}

// reviewNew: 확정된 판정 세션에서 새 회차를 연다. 새 세션은 **새 ID**이고 승인 서명이 비어 있다. 결론과
// 계획 칸은 다시 세울 때의 규칙(review.Carry)대로 옮긴다. 세션 파일과 회차 표지를 한 트랜잭션으로 쓴다
// (store.OpenRound). 옛 세션의 영수증은 세션 파일을 넘겨준 것으로 남아 「복구 필요」로 읽히지 않는다.
func (s *server) reviewNew(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenReview
	if !s.writable(w, r, back) {
		return
	}
	// 규칙 판이 다른 세션은 확정 여부보다 먼저 거절한다. 같은 규칙 판의 새 회차는 결론을 옮기므로 이 길로 넘어가면 안 된다.
	if sf, _, err := s.reviewSession(); err == nil {
		if err := sameUpstreamRuleset(sf); err != nil {
			s.fail(w, r, back, err)
			return
		}
	}
	newID := review.NewSessionID()
	to := store.Identity{Kind: kindReview, Org: s.orgName(), SessionID: newID}
	err := s.st.OpenRound(s.reviewID(), to, []string{s.path}, s.check(r), s.waitTime(), func() ([]store.Change, error) {
		sf, _, err := s.reviewSession()
		if err != nil {
			return nil, err
		}
		if err := sameUpstreamRuleset(sf); err != nil {
			return nil, err
		}
		sf.SessionID, sf.Signature = newID, ""
		b, err := review.Encode(sf)
		return []store.Change{{Path: s.path, Content: b}}, err
	})
	if err != nil {
		s.fail(w, r, back, err, file(ui.PickLang(r), "session", s.path))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeRoundOpened)}, nil)
}

// reviewRulesetRound: 상류 규칙 판이 다른 판정 세션에서 규칙 전환 회차를 연다. 명령(pqcaton-decide new-round)과 같은
// 함수(rulesetround.Open)를 쓴다. 옛 세션 파일은 보관본으로 옮기고, 그 자리에 지금 규칙으로 다시 세운 새 세션을 쓰며,
// 변환 보고서와 회차 표지를 한 트랜잭션으로 남긴다. 이미 지금 규칙 판이면 아무것도 하지 않고 돌아간다.
func (s *server) reviewRulesetRound(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenReview
	if !s.writable(w, r, back) {
		return
	}
	if s.results == "" || s.decl == "" {
		errorPage(w, r, http.StatusConflict, ui.ErrInputMissing, nil)
		return
	}
	req := rulesetround.Request{OldPath: s.path, OutPath: s.path, Org: s.orgName(), NewID: review.NewSessionID(),
		Rebuild: func() (review.Session, error) {
			d, err := decl.Load(s.decl)
			if err != nil {
				return review.Session{}, err
			}
			policy, err := s.assetPolicy()
			if err != nil {
				return review.Session{}, err
			}
			b, err := review.FromResultsWith(s.results, d, s.orgName(), policy)
			if err != nil {
				return review.Session{}, err
			}
			return b.Session, nil
		}}
	_, err := rulesetround.Open(s.st, req, s.check(r), s.waitTime())
	if errors.Is(err, rulesetround.ErrSameRuleset) {
		redirect(w, r, back, nil, nil)
		return
	}
	if err != nil {
		s.fail(w, r, back, err, file(ui.PickLang(r), "session", s.path))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeRulesetRoundOpened)}, nil)
}

// scopeNew: 확정된 스코프 검토에서 새 회차를 연다. reviewNew와 같다(scope.Reopen의 규칙대로 옮긴다).
func (s *server) scopeNew(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenScope
	if s.scope == "" || s.scopeMissing() {
		missingInput(w, r, "scope-session")
		return
	}
	if !s.writable(w, r, back) {
		return
	}
	newID := decision.NewSessionID()
	to := store.Identity{Kind: kindScope, Org: s.orgName(), SessionID: newID}
	err := s.st.OpenRound(s.scopeID(), to, []string{s.scope}, s.check(r), s.waitTime(), func() ([]store.Change, error) {
		sf, _, err := s.scopeSession()
		if err != nil {
			return nil, err
		}
		sf.SessionID, sf.Signature = newID, ""
		b, err := scope.EncodeSession(sf)
		return []store.Change{{Path: s.scope, Content: b}}, err
	})
	if err != nil {
		s.fail(w, r, back, err, file(ui.PickLang(r), "scope-session", s.scope))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeScopeRoundOpened)}, nil)
}

// layerCreate: 작업 폴더에 빈 계층 CSV를 만든다. 같은 이름의 파일이 있으면 덮어쓰지 않고 409다. 만든 뒤 같은
// 요청에서 스코프 세션을 세운다(materialize).
func (s *server) layerCreate(w http.ResponseWriter, r *http.Request) {
	if s.workspace == "" {
		notFound(w, r)
		return
	}
	if !s.writable(w, r, ui.ScreenScope) {
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if !layerName.MatchString(name) {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	l := ui.PickLang(r)
	p := filepath.Join(s.workspace, wsLayers, name+".csv")
	b, err := scope.EncodeLayer(scope.LayerFile{Path: p, Layer: scope.Layer{Name: name}})
	if err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInternal, err)
		return
	}
	if err := s.st.Create([]store.Change{{Path: p, Content: b}}, s.waitTime()); err != nil {
		if errors.Is(err, store.ErrExists) {
			s.refuse(w, r, http.StatusConflict, ui.RefusedExists, ui.ScreenScope, []ui.FileRef{file(l, "layer", p)})
			return
		}
		s.fail(w, r, ui.ScreenScope, err, file(l, "layer", p))
		return
	}
	if err := s.materialize(); err != nil {
		s.fail(w, r, ui.ScreenScope, err, file(l, "scope-session", s.scope))
		return
	}
	redirect(w, r, ui.ScreenScope, []ui.Notice{ui.N(ui.NoticeLayerCreated, name)}, nil)
}

// layerName: 계층 이름. 화면의 입력 칸과 같은 식이다(ui.LayerNamePattern).
var layerName = regexp.MustCompile("^" + ui.LayerNamePattern + "$")

// ── 공통 ───────────────────────────────────────────────────────────────────

// redirect — POST 뒤에는 GET으로 보낸다. 새로고침이 같은 확정을 다시 태우지 않게 한다.

// fileName: 알림 · 거절에 적을 파일 이름(역할 → 이 서버의 파일). 전체 경로는 싣지 않는다.
func (s *server) fileName(role string) string {
	p := map[string]string{"plan": s.planOut, "ledger": s.judgments, "policy": s.scopeOut, "session": s.path,
		"scope-session": s.scope, "declaration": s.decl, "results": s.results, "hosts": s.hosts,
		"signed-plan": s.signedPath(), "playbook": s.provisionPath()}[role]
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

// missingInput: 이 화면에 필요한 파일을 주지 않았다(404). 역할만 보인다.
func missingInput(w http.ResponseWriter, r *http.Request, role string) {
	errorPage(w, r, http.StatusNotFound, ui.ErrInputMissing, nil, ui.FileRef{Role: ui.RoleLabel(ui.PickLang(r), role)})
}

// screens: 열리는 화면. 작업 폴더에 선언이 아직 없으면 대조 · 판정 · 조회는 닫는다(판정할 것이 없다).
func (s *server) screens() ui.Screens {
	declOK := s.workspace == "" || s.declReady()
	return ui.Screens{
		Decl: s.decl != "", Scope: s.scope != "", Observe: s.hosts != "" || s.decl != "", Remote: s.hosts != "", Approve: s.planOut != "",
		Survey: s.results != "" && declOK, Inventory: s.results != "" && declOK,
		NoReview: !declOK,
	}
}

// needsDecl: 작업 폴더에 선언이 아직 없으면 그 화면 대신 「필요한 파일 없음」을 낸다.
func (s *server) needsDecl(w http.ResponseWriter, r *http.Request) bool {
	if s.workspace == "" || s.declReady() {
		return false
	}
	missingInput(w, r, "declaration")
	return true
}

// diagGate: 진단 전용 모드면 정적 파일 말고는 모두 503 진단 페이지다. 읽지 못한 파일의 역할과 이름, 참조 번호를 보인다.
func (s *server) diagGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(s.diag) == 0 || strings.HasPrefix(r.URL.Path, ui.StaticPath) || r.URL.Path == ui.HealthPath {
			next.ServeHTTP(w, r)
			return
		}
		l := ui.PickLang(r)
		var files []ui.FileRef
		for _, p := range s.diag {
			files = append(files, file(l, p.role, p.path))
		}
		v := ui.NewRefused(s.page(r, "", ""), ui.RefusedDiagnostic, "/", files)
		v.Ref = s.diagRef
		writePage(w, http.StatusServiceUnavailable, func(out io.Writer) error { return ui.RenderRefused(out, v) })
	})
}

// declCreate: 작업 폴더에 빈 선언을 만든다(POST). 이미 있으면 덮어쓰지 않고 409다. 만든 뒤 관측 결과가 있으면
// 리뷰 세션도 같은 요청에서 세운다 — GET이 파일을 만들지 않게.
func (s *server) declCreate(w http.ResponseWriter, r *http.Request) {
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	if !s.writable(w, r, ui.ScreenDecl) {
		return
	}
	org := strings.TrimSpace(r.PostForm.Get("org"))
	// -org를 준 서버는 그 조직의 선언만 만든다. 다르면 세션이 서지 않는다(선언과 -org가 다른 조직을 말한다).
	if org == "" || len(org) > 100 || strings.ContainsAny(org, "\r\n\t/\\") || (!s.orgFromDecl && org != s.orgName()) {
		errorPage(w, r, http.StatusBadRequest, ui.ErrBadRequest, nil)
		return
	}
	b, err := decl.Encode(decl.Declaration{Org: org, Scope: []string{}, Nodes: []decl.Node{}, Assets: []decl.Asset{}, Edges: []decl.Edge{}})
	if err != nil {
		errorPage(w, r, http.StatusInternalServerError, ui.ErrInternal, err)
		return
	}
	l := ui.PickLang(r)
	if err := s.st.Create([]store.Change{{Path: s.decl, Content: b}}, s.waitTime()); err != nil {
		if errors.Is(err, store.ErrExists) {
			s.refuse(w, r, http.StatusConflict, ui.RefusedExists, ui.ScreenDecl, []ui.FileRef{file(l, "declaration", s.decl)})
			return
		}
		s.fail(w, r, ui.ScreenDecl, err, file(l, "declaration", s.decl))
		return
	}
	s.adoptOrg(org)
	if err := s.materialize(); err != nil {
		s.fail(w, r, ui.ScreenDecl, err, file(l, "session", s.path))
		return
	}
	redirect(w, r, ui.ScreenDecl, []ui.Notice{ui.N(ui.NoticeDeclCreated)}, nil)
}
