// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package runner — 고객망에서 도는 러너.
//
// 하는 일은 **연결확인과 관측 결과를 밖으로 올려 보내는 것 하나뿐**이다. 대상 노드에 붙어
// collector를 반입·실행·회수하는 일은 pqcota의 참조 플레이북이 한다 — 자체 원격 실행 엔진을
// 두지 않는다는 그쪽 규정을 그대로 따른다.
//
// 상태를 갖지 않는다. 스케줄에 깨어나 [RunOnce]를 한 번 돌고 끝난다 — 죽으면 다음 스케줄에
// 다시 뜨면 그만이다. **컨트롤 플레인에 할 일을 묻지 않는다**: 스케줄이 곧 관측 주기이고,
// 무엇을 볼지는 운영자가 채운 인벤토리가 정한다.
package runner

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Version — 러너 버전. 컨트롤 플레인이 옛 러너를 거를 때 본다.
const Version = "0.1.0"

// 결과 디렉터리 아래 세 자리. sent와 bad는 성격이 반대라 보존 기간도 다르다.
const (
	// sentDir — 올린 것. 정말 들어갔는지의 **원본 근거는 컨트롤 플레인에 있다**(적재됐거나
	// 거절 사유가 남는다). 여기 사본은 며칠짜리 확인용이라 짧게 둔다.
	sentDir = "sent"
	// badDir — 못 올린 것. 올라간 적이 없어 **여기 사본이 유일한 증거다** — 왜 깨졌는지
	// 보려면 그것이 남아 있어야 한다. 그래서 더 길게 둔다.
	badDir = "bad"
	// unsentDir — 아직 못 보낸 것. 실행마다 `unsent/<시각>/`에 따로 둔다. **보존 기간이 없다** —
	// 어디에도 올라간 적이 없으므로 도구가 지우지 않는다.
	unsentDir = "unsent"
)

// roundLayout — 회차 디렉터리의 이름. UTC이고 자릿수가 고정이라 이름순이 시간순이다.
const roundLayout = "20060102T150405.000000000Z"

// isRound — 러너가 만든 회차 디렉터리의 이름인가. **아니면 읽지도 지우지도 않는다** — 사람이
// 따로 둔 디렉터리일 수 있고, 거기 든 것을 밖으로 보내라고 한 사람은 없다.
func isRound(name string) bool {
	t, err := time.Parse(roundLayout, name)
	return err == nil && t.Format(roundLayout) == name
}

// 보존 기간 기본값(일). 0이면 지우지 않는다.
const (
	DefaultSentKeepDays = 7
	DefaultBadKeepDays  = 30
)

// Config — 러너 설정. 설치 플레이북이 파일로 놓고, 운영자가 대상 목록을 채운다.
type Config struct {
	// API — 컨트롤 플레인 주소. 러너가 **밖으로 거는** 유일한 상대다.
	API string
	// Token — 러너 토큰. **조직과 영역이 여기서 유도된다** — 러너는 둘 다 주장하지 않는다.
	Token string
	// RunnerID — 누가 가져갔나. 비면 호스트이름을 쓴다.
	//
	// 지금은 러너가 스스로 대는 값이다. 토큰이 조직·영역 단위라 유도할 수 없다 —
	// `register`가 러너를 토큰에 묶으면 그때 닫힌다.
	RunnerID string
	// ResultsDir — 플레이북이 결과 JSON을 모아 두는 곳.
	ResultsDir string
	// SentKeepDays — 올린 결과를 며칠 두나.
	//
	// **짧게 둔다.** 고객 노드의 암호 자산 정보라 러너에 쌓일수록 반출 위험이 커지고,
	// 디스크가 차면 플레이북이 결과를 못 쓴다.
	SentKeepDays int
	// BadKeepDays — 못 올린 결과를 며칠 두나. `sent`보다 길다(위 [badDir]).
	BadKeepDays int

	// Playbook — 스케줄마다 돌릴 플레이북. pqcota의 참조 플레이북을 그대로 쓴다.
	// 비면 돌리지 않는다 — 결과를 올리는 일만 한다.
	Playbook string
	// Inventory — 그 플레이북에 넘길 대상 목록. **운영자가 채운 파일이다.**
	Inventory string
	// Ansible — 부를 명령. 비면 [DefaultAnsible].
	Ansible string

	// AddrKey — 주소를 토큰으로 바꿀 조직 단위 키(§6.3.1).
	//
	// **이 키는 러너에만 있다.** 우리 쪽에서는 토큰을 주소로 되돌릴 수 없고, 같은
	// 주소는 늘 같은 토큰이 되므로 영역 간에 같은 상대를 이어 붙일 수 있다.
	// 없으면 토큰이 안 붙는다 — 그 대가는 [RunOnce]가 로그로 알린다.
	AddrKey string
}

// 설정 파일의 키. 이름은 설치 문서와 같은 것을 쓴다 — 두 곳에 두면 어긋난다.
const (
	keyAPI        = "PQCATON_API"
	keyToken      = "PQCATON_TOKEN"
	keyRunnerID   = "PQCATON_RUNNER_ID"
	keyResultsDir = "PQCATON_RESULTS_DIR"
	keySentKeep   = "PQCATON_SENT_KEEP_DAYS"
	keyBadKeep    = "PQCATON_BAD_KEEP_DAYS"
	keyPlaybook   = "PQCATON_PLAYBOOK"
	keyInventory  = "PQCATON_INVENTORY"
	keyAnsible    = "PQCATON_ANSIBLE"
	keyAddrKey    = "PQCATON_ADDR_KEY"
)

var (
	// ErrNoToken — 토큰이 없다. 조직을 유도할 수 없으므로 아무것도 못 한다.
	ErrNoToken = errors.New("no token")
	// ErrNoAPI — 컨트롤 플레인 주소가 없다.
	ErrNoAPI = errors.New("no control plane address")
)

// LoadConfig — `KEY=value` 파일을 읽는다.
//
// **토큰을 명령줄에 두지 않기 위한 형식이다.** 명령줄에 넣으면 셸 히스토리와 `ps`에 남는다.
// 파일은 0600으로 두고 이 함수가 읽는다.
func LoadConfig(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer f.Close()

	c := Config{SentKeepDays: DefaultSentKeepDays, BadKeepDays: DefaultBadKeepDays}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`)

		var perr error
		switch k {
		case keyAPI:
			c.API = v
		case keyToken:
			c.Token = v
		case keyRunnerID:
			c.RunnerID = v
		case keyResultsDir:
			c.ResultsDir = v
		case keySentKeep:
			c.SentKeepDays, perr = days(v)
		case keyBadKeep:
			c.BadKeepDays, perr = days(v)
		case keyPlaybook:
			c.Playbook = v
		case keyInventory:
			c.Inventory = v
		case keyAnsible:
			c.Ansible = v
		case keyAddrKey:
			c.AddrKey = v
		}
		if perr != nil {
			return Config{}, fmt.Errorf("%s: %w", k, perr)
		}
	}
	if err := sc.Err(); err != nil {
		return Config{}, err
	}
	return c, c.check()
}

// days — 보존 기간. 음수는 거절한다 — 오타를 "지우지 않음"으로 삼키면 디스크가 표시 없이 찬다.
func days(v string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0, fmt.Errorf("not a number of days: %q", v)
	}
	if n < 0 {
		return 0, fmt.Errorf("negative: %d", n)
	}
	return n, nil
}

func (c *Config) check() error {
	if c.Token == "" {
		return ErrNoToken
	}
	if c.API == "" {
		return ErrNoAPI
	}
	if c.RunnerID == "" {
		h, err := os.Hostname()
		if err != nil {
			return fmt.Errorf("cannot determine the runner id: %w", err)
		}
		c.RunnerID = h
	}
	return nil
}

// Report — 한 번 돈 결과.
type Report struct {
	Files    int  // 올린 결과 파일 수
	Results  int  // 올린 결과 수. 한 파일에 여럿이 들 수 있어 Files와 다를 수 있다
	Bad      int  // 읽을 수 없어 치운 파일 수
	Played   bool // 플레이북을 돌렸나
	Accepted int  // 컨트롤 플레인이 적재한 수
	Pending  int  // 컨트롤 플레인이 받아들였고 아직 적재하지 않은 수

	// 연결확인. 올린 수와 그 판정이다(§6.3).
	Enrollments int
	Enrolled    int
	Held        int
}

// RunOnce — 한 번 돈다. 스케줄이 이것을 부른다.
//
// **스케줄이 곧 관측 주기다.** 컨트롤 플레인에 할 일을 묻지 않는다 — 무엇을 볼지는 운영자가
// 채운 인벤토리가 정하고, 언제 볼지는 이 프로세스를 깨우는 스케줄이 정한다. 그래서 러너는
// **말할 줄만 알면 된다.**
//
// 올리는 자리는 둘이고 **서로 독립이다.** 하나가 실패해도 다른 하나는 올라간다 — 연결확인이
// 안 올라갔다고 이미 끝난 관측까지 묵힐 이유가 없다.
func RunOnce(c Config, cl *Client, log *slog.Logger) (Report, error) {
	var rep Report

	// **같은 결과 디렉터리를 쓰는 실행은 하나뿐이다.** 스케줄이 관측 시간보다 촘촘하면
	// 이전 실행이 아직 도는 채로 다음이 뜬다(cron은 그것을 보지 않는다).
	release, err := lock(c.ResultsDir)
	if err != nil {
		return rep, err // ErrAlreadyRunning이면 부르는 쪽이 실패로 세지 않는다
	}
	defer release()
	defer sweepBoth(c, log) // 실패해도 청소는 한다 — 디스크가 차면 관측이 멈춘다

	var playErr error
	if c.Playbook != "" {
		// 못 보낸 결과가 밀려 있어도 **새 관측은 계속한다.** 전송이 막혔다고 관측까지 멈추면
		// 그동안의 상태는 나중에도 알 수 없다. 다만 밀린 것을 지킬 수 없으면 돌리지 않는다.
		if err := setAsideUnsent(c, log); err != nil {
			playErr = fmt.Errorf("the playbook was not run — it would overwrite results that were not sent yet: %w", err)
			log.Error("could not set aside unsent results", "err", err)
		} else if playErr = runPlaybook(c, log); playErr == nil {
			rep.Played = true
		}
		// 실패해도 계속한다. **반쯤 나온 결과라도 올린다** — 버리면 그 관측은 사라지고,
		// 무엇이 왜 안 됐는지는 컨트롤 플레인의 완전성 맵에서 봐야 한다.
	}

	if c.ResultsDir == "" {
		// **읽을 자리를 정해 주지 않았으면 아무것도 읽지 않는다.** 빈 값에 하위 이름을 이어
		// 붙이면 현재 작업 디렉터리의 `unsent`·`enroll`이 되어, 정하지 않은 자리의 파일이 나간다.
		return rep, playErr
	}
	if err := sendEnrollments(c, cl, &rep, log); err != nil {
		log.Error("could not send the connectivity check — the next run will send it again", "err", err)
	}
	if err := sendResults(c, cl, &rep, log); err != nil {
		return rep, errors.Join(err, playErr)
	}
	return rep, playErr
}

// setAsideUnsent — 아직 보내지 못한 결과를 `unsent/<시각>/`으로 옮긴다. **플레이북을 돌리기
// 전에** 부른다.
//
// 플레이북은 같은 노드의 결과를 늘 같은 이름으로 쓴다. 지난 실행에서 못 보낸 파일을 그
// 자리에 두면 새 관측이 덮어써, 다시 보낼 것이 없어진다. 실행이 도중에 죽어 남은 파일도 같다.
func setAsideUnsent(c Config, log *slog.Logger) error {
	files, err := resultFiles(c.ResultsDir)
	if err != nil || len(files) == 0 {
		return err
	}
	dst := filepath.Join(c.ResultsDir, unsentDir, time.Now().UTC().Format(roundLayout))
	if err := moveTo(dst, files); err != nil {
		return err
	}
	log.Info("set aside results that were not sent yet, so the playbook does not overwrite them",
		"files", len(files), "dir", dst)
	return nil
}

// sendResults — 관측 결과를 올리고 옮긴다. 지난 실행이 못 보낸 것을 오래된 회차부터, 새 것을 끝에.
//
// **회차마다 따로 보낸다.** 한 요청에 모으면 밀릴수록 커져, 받는 쪽의 본문 상한을 넘는 날부터
// 하나도 못 올린다. 실패하면 거기서 멈춘다 — 뒤 회차를 먼저 보내면 순서가 뒤집힌다. 다만 그
// 회차의 **내용** 때문에 거절된 것이면 남겨 두고 다음으로 간다. 다시 보내도 같은 답이라, 멈추면
// 새 관측이 영영 못 올라간다.
func sendResults(c Config, cl *Client, rep *Report, log *slog.Logger) error {
	rounds, err := unsentRounds(c.ResultsDir)
	var errs []error
	if err != nil {
		// 밀린 회차를 읽지 못해도 지금 있는 결과는 보낸다. 오류는 끝에서 함께 알린다.
		errs = append(errs, fmt.Errorf("unsent results: %w", err))
	}
	for _, dir := range append(rounds, c.ResultsDir) {
		stop, err := sendRound(c, cl, dir, rep, log)
		if err != nil {
			errs = append(errs, err)
		}
		if stop {
			break
		}
		if dir != c.ResultsDir {
			_ = os.Remove(dir) // 비었을 때만 지워진다
		}
	}
	return errors.Join(errs...)
}

// unsentRounds — 아직 못 보낸 회차들을 오래된 차례로. 러너가 만든 이름만 본다. 이름이 시각이라 이름순이 곧 시간순이다.
func unsentRounds(dir string) ([]string, error) {
	base := filepath.Join(dir, unsentDir)
	entries, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && isRound(e.Name()) {
			out = append(out, filepath.Join(base, e.Name()))
		}
	}
	return out, nil
}

// sendRound — 한 디렉터리의 결과를 한 요청으로 올린다. stop이면 뒤 회차도 보내지 않는다.
func sendRound(c Config, cl *Client, dir string, rep *Report, log *slog.Logger) (stop bool, err error) {
	files, err := resultFiles(dir)
	if err != nil {
		return false, fmt.Errorf("results directory: %w", err)
	}
	// 회차마다 파일 이름이 같으므로 `sent/<시각>/`처럼 회차를 나눠 옮긴다. 이름 앞에 시각을
	// 붙이면 긴 이름이 파일시스템의 상한을 넘어 옮기지 못하고, 매번 다시 보내게 된다.
	round := ""
	if dir != c.ResultsDir {
		round = filepath.Base(dir)
	}
	payloads, good, bad := read(files)
	if len(bad) > 0 {
		// **하나가 깨졌다고 나머지를 버리지 않는다.** 다만 알리지 않고 넘기지도 않는다 —
		// 그대로 두면 다음 실행마다 같은 파일에 걸려 그 디렉터리가 영영 안 올라간다.
		rep.Bad += len(bad)
		paths := make([]string, 0, len(bad))
		for _, b := range bad {
			// 몇 번째 줄인지까지만 알린다. **내용은 찍지 않는다** — 관측 결과가 로그에 남는다.
			log.Warn("nothing in this result file was sent", "file", b.path, "line", b.line, "reason", b.reason)
			paths = append(paths, b.path)
		}
		log.Warn("setting aside an unreadable result — someone has to look at why it is broken",
			"files", paths, "moved_to", filepath.Join(c.ResultsDir, badDir))
		if err := moveTo(filepath.Join(c.ResultsDir, badDir, round), paths); err != nil {
			log.Error("could not set it aside — the next run will trip on it again", "err", err)
		}
	}
	if len(payloads) == 0 {
		return false, nil
	}

	res, err := cl.SendResults(c.RunnerID, payloads)
	if err != nil {
		// **파일을 그대로 둔다.** 다음 실행이 다시 올린다 — 같은 결과는 멱등이 접는다.
		return !refusedContent(err), fmt.Errorf("sending results from %s: %w", dir, err)
	}
	rep.Files += len(good)
	rep.Results += len(payloads)
	rep.Accepted += res.Accepted
	rep.Pending += res.Pending

	// 올린 것은 옮긴다. 안 옮기면 매번 다시 올리게 되고, 멱등이 접어 주더라도
	// 그만큼 러너와 경계가 헛일을 한다.
	if err := moveTo(filepath.Join(c.ResultsDir, sentDir, round), good); err != nil {
		log.Error("could not move a sent result — it will be sent again on the next run", "err", err)
	}
	// **`off_scope`를 함께 찍는다.** 이 값이 없으면 `accepted:0`만 보이고, 왜 안
	// 들어왔는지는 컨트롤 플레인 DB를 열어야 안다 — 운영자 눈에는 아무 일도 안 일어난
	// 것으로 보인다.
	//
	// `pending`도 같은 까닭이다. 확인을 거쳐 나중에 적재하는 쪽은 정상으로 받고도 나머지
	// 값을 모두 0으로 준다. 그 줄만 보면 결과가 사라진 것과 구분되지 않는다.
	//
	// `unverified`는 찍지 않는다. 서명을 요구하지 않으므로 **전부 미검증으로 세어져**
	// 늘 결과 수와 같다 — 늘 켜져 있는 경고등은 아무것도 알리지 못한다.
	log.Info("results sent", "files", len(good), "results", len(payloads),
		"accepted", res.Accepted, "pending", res.Pending,
		"duplicate", res.Duplicate, "rejected", res.Rejected, "off_scope", res.OffScope)
	return false, nil
}

// sendEnrollments — 연결확인을 올리고 옮긴다.
func sendEnrollments(c Config, cl *Client, rep *Report, log *slog.Logger) error {
	enr, err := readEnrollments(c.ResultsDir, c.AddrKey)
	if err != nil {
		return fmt.Errorf("enrollment directory: %w", err)
	}
	if enr.SawAddr && c.AddrKey == "" {
		// 알리지 않고 넘기면, 영역 간 엣지를 이어 붙일 표가 없다는 것을 **몇 달 뒤에**
		// 안다. 그때는 전 노드를 다시 등재해야 한다(§6.3.1).
		log.Warn("an address is present but "+keyAddrKey+" is missing — enrolling without an address token",
			"dir", filepath.Join(c.ResultsDir, enrollDir))
	}
	if len(enr.Bad) > 0 {
		rep.Bad += len(enr.Bad)
		log.Warn("setting aside an unreadable connectivity check", "files", enr.Bad)
		if err := move(filepath.Join(c.ResultsDir, enrollDir), badDir, enr.Bad); err != nil {
			log.Error("could not set it aside — the next run will trip on it again", "err", err)
		}
	}
	if len(enr.Items) == 0 {
		return nil
	}

	res, err := cl.SendEnrollments(c.RunnerID, enr.Items)
	if err != nil {
		return fmt.Errorf("sending connectivity checks: %w", err)
	}
	rep.Enrollments, rep.Enrolled, rep.Held = len(enr.Items), res.Enrolled, res.Held
	if err := move(filepath.Join(c.ResultsDir, enrollDir), sentDir, enr.Good); err != nil {
		log.Error("could not move a sent connectivity check — it will be sent again on the next run", "err", err)
	}
	log.Info("connectivity checks sent", "sent", rep.Enrollments, "enrolled", res.Enrolled,
		"held", res.Held, "failed", res.FailedNodes,
		"refused", res.Refused, "refused_reason", res.RefusedReason)
	return nil
}

// badFile — 보내지 않고 치울 파일. line은 JSON이 아닌 첫 줄(1부터)이고, 파일 전체의 문제면 0이다.
type badFile struct {
	path   string
	line   int
	reason string
}

// read — 파일을 읽어 보낼 것과 치울 것으로 가른다.
//
// 러너는 **내용을 해석하지 않는다.** JSON인지만 본다 — 계약을 아는 쪽은 collector와 수신
// API이고, 러너가 중간에서 해석하면 버전이 어긋날 때 러너가 먼저 깨진다.
//
// **파일이 단위다.** 한 줄이라도 깨졌으면 그 파일에서는 아무것도 보내지 않는다. 일부만
// 보내면 그 노드에서 나머지 JVM이 없어진 것으로 보인다.
func read(files []string) (payloads []json.RawMessage, good []string, bad []badFile) {
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			bad = append(bad, badFile{path: f, reason: err.Error()})
			continue
		}
		items, line, reason := splitResults(raw)
		if reason != "" {
			bad = append(bad, badFile{path: f, line: line, reason: reason})
			continue
		}
		payloads = append(payloads, items...)
		good = append(good, f)
	}
	return payloads, good, bad
}

// splitResults — 파일 하나에 든 결과들. **확장자가 아니라 내용으로 가른다**(pqcota의
// resultio.Decode와 같은 차례다). 파일 전체를 먼저 보아야 들여쓴 결과 하나를 줄로 쪼개지 않는다.
//
// 못 읽으면 reason을 채운다. line은 빈 줄까지 센 실제 줄 번호다. bufio.Scanner를 쓰지 않는
// 것은 한 줄이 64KiB를 넘으면 멈추기 때문이다.
func splitResults(raw []byte) (items []json.RawMessage, line int, reason string) {
	if json.Valid(raw) {
		return []json.RawMessage{raw}, 0, ""
	}
	for i, l := range bytes.Split(raw, []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		if !json.Valid(l) {
			return nil, i + 1, "not valid JSON"
		}
		items = append(items, json.RawMessage(l))
	}
	if len(items) == 0 {
		return nil, 0, "no result in it"
	}
	return items, 0, ""
}

// resultFiles — 관측 결과 파일. JVM 결과는 한 줄에 하나씩 `*.jsonl`로 온다.
func resultFiles(dir string) ([]string, error) { return filesIn(dir, ".json", ".jsonl") }

// jsonFiles — 그 디렉터리의 `*.json`. 연결확인은 파일 하나에 노드 하나라 이것만 본다.
func jsonFiles(dir string) ([]string, error) { return filesIn(dir, ".json") }

// filesIn — 그 확장자의 파일을 이름순으로. 하위 디렉터리는 보지 않는다(`sent`·`bad`·`enroll`이 거기 있다).
func filesIn(dir string, exts ...string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // 아직 한 번도 안 돌았다. 오류가 아니다
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !slices.Contains(exts, filepath.Ext(e.Name())) {
			continue
		}
		out = append(out, filepath.Join(dir, e.Name()))
	}
	return out, nil
}

func move(dir, sub string, files []string) error {
	return moveTo(filepath.Join(dir, sub), files)
}

// moveTo — 파일을 이름 그대로 dst로 옮긴다.
//
// 수정 시각을 옮긴 때로 바꾼다. [sweep]이 그 시각으로 보존 기간을 재므로, 그대로 두면 오래
// 밀려 있던 결과가 `sent`·`bad`로 가자마자 지워진다.
func moveTo(dst string, files []string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		to := filepath.Join(dst, filepath.Base(f))
		if err := os.Rename(f, to); err != nil {
			return err
		}
		now := time.Now()
		_ = os.Chtimes(to, now, now) // 못 바꿔도 옮긴 것은 옮긴 것이다
	}
	return nil
}

// sweepBoth — 두 자리를 각자의 보존 기간으로 청소한다. **등재 쪽도 같이 본다** —
// 빠뜨리면 그 디렉터리만 표시 없이 쌓여 디스크가 찬다.
func sweepBoth(c Config, log *slog.Logger) {
	if c.ResultsDir == "" {
		return // 현재 작업 디렉터리의 `sent`·`bad`를 지우지 않는다
	}
	for _, base := range []string{c.ResultsDir, filepath.Join(c.ResultsDir, enrollDir)} {
		sweep(filepath.Join(base, sentDir), c.SentKeepDays, log)
		sweep(filepath.Join(base, badDir), c.BadKeepDays, log)
	}
	// 회차 디렉터리는 관측 결과에만, 한 단계만 만든다. 청소도 딱 거기까지다.
	sweepRounds(filepath.Join(c.ResultsDir, sentDir), c.SentKeepDays, log)
	sweepRounds(filepath.Join(c.ResultsDir, badDir), c.BadKeepDays, log)
}

// sweepRounds — dir 바로 아래 회차 디렉터리들을 청소하고, 비면 지운다.
func sweepRounds(dir string, keepDays int, log *slog.Logger) {
	if keepDays <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return // 아직 없다. 오류가 아니다
	}
	for _, e := range entries {
		if !e.IsDir() || !isRound(e.Name()) {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		sweep(sub, keepDays, log)
		_ = os.Remove(sub) // 비었을 때만 지워진다
	}
}

// sweep — 보존 기간이 지난 것을 지운다. 0이면 지우지 않는다. **바로 아래 파일만** 본다.
//
// **지운 사실을 남긴다.** 표시 없이 사라지면, 나중에 그 결과를 찾는 사람이 *"올라가지 않았나"*와
// *"보존 기간이 지났나"*를 구분할 수 없다.
func sweep(dir string, keepDays int, log *slog.Logger) {
	if keepDays <= 0 || dir == "" {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return // 아직 없다. 오류가 아니다
	}
	cutoff := time.Now().AddDate(0, 0, -keepDays)
	var gone int
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || e.IsDir() || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			log.Error("could not delete", "file", e.Name(), "err", err)
			continue
		}
		gone++
	}
	if gone > 0 {
		log.Info("deleted results past their retention period", "dir", dir, "files", gone, "keep_days", keepDays)
	}
}
