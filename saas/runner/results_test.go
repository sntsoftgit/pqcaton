// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package runner_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sntsoftgit/pqcaton/saas/runner"
)

// put — 결과 디렉터리에 파일 하나를 놓는다.
func put(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// sentIDs — 마지막 요청에 실린 결과들의 id를 실린 차례대로.
func sentIDs(t *testing.T, body map[string]any) string {
	t.Helper()
	items, _ := body["results"].([]any)
	ids := make([]string, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("결과가 객체가 아니다: %#v", it)
		}
		id, _ := m["id"].(string)
		ids = append(ids, id)
	}
	return strings.Join(ids, " ")
}

func exists(t *testing.T, parts ...string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(parts...))
	return err == nil
}

// logLines — JSON 로그에서 그 메시지의 줄들.
func logLines(t *testing.T, buf *bytes.Buffer, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("로그가 JSON이 아니다: %q", l)
		}
		if m["msg"] == msg {
			out = append(out, m)
		}
	}
	return out
}

// RUN-25 — **결과를 확장자가 아니라 내용으로 가른다.** `.jsonl`도 읽는다.
//
// 참조 플레이북은 JVM 결과를 `<노드>-jca.jsonl`로 쓴다. `.json`만 읽으면 JVM 결과만 빠지고
// 아무 표시도 없어, 운영자는 JVM 자산이 없는 것으로 읽는다.
func TestResultsAreSplitByContentNotExtension(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"두 형식이 섞임", map[string]string{"a.json": `{"id":"1"}`, "b.jsonl": "{\"id\":\"2\"}\n{\"id\":\"3\"}\n"}, "1 2 3"},
		{"jsonl만", map[string]string{"b.jsonl": "{\"id\":\"1\"}\n{\"id\":\"2\"}\n"}, "1 2"},
		{"한 줄짜리 jsonl", map[string]string{"b.jsonl": "{\"id\":\"1\"}\n"}, "1"},
		{"들여쓴 결과 하나가 든 jsonl", map[string]string{"b.jsonl": "{\n  \"id\": \"1\"\n}\n"}, "1"},
		{"결과 여럿이 든 json", map[string]string{"a.json": "{\"id\":\"1\"}\n{\"id\":\"2\"}\n"}, "1 2"},
		{"끝 줄바꿈 없음", map[string]string{"b.jsonl": "{\"id\":\"1\"}\n{\"id\":\"2\"}"}, "1 2"},
		{"빈 줄", map[string]string{"b.jsonl": "\n{\"id\":\"1\"}\n  \n{\"id\":\"2\"}\n\n"}, "1 2"},
		{"Windows 줄바꿈", map[string]string{"b.jsonl": "{\"id\":\"1\"}\r\n\r\n{\"id\":\"2\"}\r\n"}, "1 2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &plane{}
			cfg, cl := setup(t, p.start(t))
			for n, body := range c.files {
				put(t, cfg.ResultsDir, n, body)
			}
			rep, err := runner.RunOnce(cfg, cl, quiet())
			if err != nil {
				t.Fatalf("실행: %v", err)
			}
			if got := sentIDs(t, p.gotBody); got != c.want {
				t.Fatalf("보낸 결과가 다르다: %q, 기대 %q", got, c.want)
			}
			if rep.Files != len(c.files) || rep.Results != len(strings.Fields(c.want)) || rep.Bad != 0 {
				t.Fatalf("파일 수와 결과 수를 갈라 세지 않았다: %+v", rep)
			}
			for n := range c.files {
				if !exists(t, cfg.ResultsDir, "sent", n) {
					t.Fatalf("보낸 파일을 옮기지 않았다: %s", n)
				}
			}
		})
	}
}

// RUN-26 — **한 줄이라도 깨졌으면 그 파일에서는 아무것도 보내지 않는다.**
//
// 일부만 보내면 그 노드에서 나머지 JVM이 없어진 것으로 보인다. 다른 파일은 보낸다. 줄 번호는
// 빈 줄까지 센 실제 번호이고, 로그에 결과의 내용을 남기지 않는다.
func TestOneBrokenLineHoldsBackTheWholeFile(t *testing.T) {
	cases := []struct {
		name, body string
		line       float64
	}{
		{"가운데 줄", "{\"id\":\"1\"}\n\n{\"id\":\"secret-host\"\n{\"id\":\"3\"}\n", 3},
		{"끝에서 잘림", "{\"id\":\"1\"}\r\n{\"id\":\"secret-ho", 2},
		{"빈 파일", "", 0},
		{"공백뿐", " \r\n\n", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &plane{}
			cfg, cl := setup(t, p.start(t))
			put(t, cfg.ResultsDir, "a.json", `{"id":"ok"}`)
			put(t, cfg.ResultsDir, "b.jsonl", c.body)

			var buf bytes.Buffer
			rep, err := runner.RunOnce(cfg, cl, slog.New(slog.NewJSONHandler(&buf, nil)))
			if err != nil {
				t.Fatalf("실행: %v", err)
			}
			if got := sentIDs(t, p.gotBody); got != "ok" {
				t.Fatalf("깨진 파일의 일부를 보냈거나 다른 파일을 막았다: %q", got)
			}
			if rep.Files != 1 || rep.Results != 1 || rep.Bad != 1 {
				t.Fatalf("집계가 다르다: %+v", rep)
			}
			if raw, err := os.ReadFile(filepath.Join(cfg.ResultsDir, "bad", "b.jsonl")); err != nil || string(raw) != c.body {
				t.Fatalf("증거가 그대로 남지 않았다: %v", err)
			}
			lines := logLines(t, &buf, "nothing in this result file was sent")
			if len(lines) != 1 || lines[0]["line"] != c.line || lines[0]["file"] != filepath.Join(cfg.ResultsDir, "b.jsonl") {
				t.Fatalf("파일과 줄 번호를 알리지 않았다: %v", lines)
			}
			if strings.Contains(buf.String(), "secret-ho") {
				t.Fatalf("로그에 결과의 내용이 남았다: %s", buf.String())
			}
		})
	}
}

// script — 정한 상태 코드로 차례로 답하는 컨트롤 플레인. 다 쓰면 200이다. 요청마다 실린 id를 적는다.
type script struct {
	codes []int
	got   []string
}

func (s *script) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.got = append(s.got, sentIDs(t, body))
		if len(s.codes) > 0 {
			code := s.codes[0]
			s.codes = s.codes[1:]
			if code != http.StatusOK {
				w.WriteHeader(code)
				return
			}
		}
		_, _ = io.WriteString(w, `{"accepted":1}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// observe — 참조 플레이북처럼 **늘 같은 이름으로** 결과를 쓰는 플레이북을 건다.
func observe(t *testing.T, cfg *runner.Config, ids ...string) {
	t.Helper()
	var lines string
	for _, id := range ids {
		lines += `{"id":"` + id + `"}` + "\n"
	}
	src := filepath.Join(t.TempDir(), "out")
	if err := os.WriteFile(src, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Playbook = "discover.yml"
	cfg.Ansible = fakeAnsible(t, t.TempDir(), "cat '"+src+"' > '"+filepath.Join(cfg.ResultsDir, "web-jca.jsonl")+"'")
}

// RUN-27 — 전송이 실패하면 **다음 실행이 그 파일의 결과를 모두 한 번씩** 보낸다. 플레이북이 같은
// 이름의 파일을 다시 만들어도 그렇다.
//
// 플레이북은 늘 같은 이름으로 쓴다. 못 보낸 파일을 그 자리에 두면 새 관측이 덮어써 사라진다.
func TestFailedUploadResendsEveryLineOnce(t *testing.T) {
	t.Run("플레이북이 같은 이름으로 다시 씀", func(t *testing.T) {
		s := &script{codes: []int{503}}
		cfg, cl := setup(t, s.start(t))
		observe(t, &cfg, "1", "2")
		if rep, err := runner.RunOnce(cfg, cl, quiet()); err == nil || rep.Files != 0 || rep.Results != 0 {
			t.Fatalf("보내지 못한 것을 보냈다고 셌다: %+v, %v", rep, err)
		}
		observe(t, &cfg, "3")
		rep, err := runner.RunOnce(cfg, cl, quiet())
		if err != nil {
			t.Fatalf("다시 실행: %v", err)
		}
		if got := strings.Join(s.got, "|"); got != "1 2|1 2|3" {
			t.Fatalf("이전 결과와 새 결과를 모두 한 번씩 보내지 않았다: %q", got)
		}
		if rep.Files != 2 || rep.Results != 3 || rep.Accepted != 2 {
			t.Fatalf("그 실행의 합계가 아니다: %+v", rep)
		}
		if sent, _ := filepath.Glob(filepath.Join(cfg.ResultsDir, "sent", "*", "web-jca.jsonl")); len(sent) != 1 || !exists(t, cfg.ResultsDir, "sent", "web-jca.jsonl") {
			t.Fatalf("보낸 사본이 서로 덮어썼다: %v", sent)
		}
		if left, _ := filepath.Glob(filepath.Join(cfg.ResultsDir, "unsent", "*")); len(left) != 0 {
			t.Fatalf("다 보낸 회차가 남았다: %v", left)
		}
	})
	t.Run("플레이북 없음", func(t *testing.T) {
		s := &script{codes: []int{503}}
		cfg, cl := setup(t, s.start(t))
		put(t, cfg.ResultsDir, "b.jsonl", "{\"id\":\"1\"}\n{\"id\":\"2\"}\n")
		if _, err := runner.RunOnce(cfg, cl, quiet()); err == nil {
			t.Fatal("실패했는데 오류가 안 났다")
		}
		if !exists(t, cfg.ResultsDir, "b.jsonl") {
			t.Fatal("실패했는데 결과를 치웠다")
		}
		if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
			t.Fatalf("다시 실행: %v", err)
		}
		if got := strings.Join(s.got, "|"); got != "1 2|1 2" {
			t.Fatalf("모든 결과를 한 번씩 보내지 않았다: %q", got)
		}
	})
}

// RUN-28 — 한 줄이 64KiB를 넘어도 잘리지 않는다. 자산이 많은 JVM은 한 줄이 그만큼 길다.
func TestLongLineIsSentWhole(t *testing.T) {
	p := &plane{}
	cfg, cl := setup(t, p.start(t))
	long := strings.Repeat("x", 300<<10)
	put(t, cfg.ResultsDir, "b.jsonl", "{\"id\":\""+long+"\"}\n{\"id\":\"2\"}\n")

	if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
		t.Fatalf("실행: %v", err)
	}
	if got := sentIDs(t, p.gotBody); got != long+" 2" {
		t.Fatalf("긴 줄이 온전히 가지 않았다: %d바이트", len(got))
	}
}

// RUN-29 — 연결확인은 `.json`만 읽는다. 결과 쪽을 넓힌 것이 **등재 디렉터리까지 번지지 않는다.**
func TestEnrollDirectoryStillReadsOnlyJSON(t *testing.T) {
	p := &plane{}
	cfg, cl := setup(t, p.start(t))
	enrollFileOn(t, cfg.ResultsDir, "web-01.json", `{"node_id":"web-01","fingerprint":"f1"}`)
	enrollFileOn(t, cfg.ResultsDir, "web-02.jsonl", `{"node_id":"web-02","fingerprint":"f2"}`)

	rep, err := runner.RunOnce(cfg, cl, quiet())
	if err != nil {
		t.Fatalf("실행: %v", err)
	}
	if got := enrollments(t, p.gotEnr); len(got) != 1 || got[0]["node_id"] != "web-01" || rep.Bad != 0 {
		t.Fatalf("연결확인의 읽는 범위가 달라졌다: %v, %+v", got, rep)
	}
	if !exists(t, cfg.ResultsDir, "enroll", "web-02.jsonl") {
		t.Fatal("읽지 않는 파일을 옮겼다")
	}
}

// RUN-31 — 밀린 회차가 있어도 **새 관측은 계속하고, 오래된 것부터 보낸다.**
//
// 503처럼 어느 회차를 보내도 같은 실패면 멈춘다. 뒤 회차를 먼저 보내면 순서가 뒤집힌다. 413처럼
// 그 회차의 내용이 문제면 남겨 두고 넘어간다. 멈추면 새 관측이 영영 못 올라간다.
func TestBacklogIsSentOldestFirst(t *testing.T) {
	t.Run("503이면 멈춘다", func(t *testing.T) {
		s := &script{codes: []int{503, 503}}
		cfg, cl := setup(t, s.start(t))
		for i, id := range []string{"1", "2", "3"} {
			observe(t, &cfg, id)
			rep, err := runner.RunOnce(cfg, cl, quiet())
			if !rep.Played {
				t.Fatalf("밀린 결과 때문에 관측을 멈췄다: %+v", rep)
			}
			if (err != nil) != (i < 2) {
				t.Fatalf("%d번째 실행의 끝이 다르다: %v", i+1, err)
			}
		}
		if got := strings.Join(s.got, "|"); got != "1|1|1|2|3" {
			t.Fatalf("오래된 것부터 보내지 않았다: %q", got)
		}
	})
	t.Run("413이면 넘어간다", func(t *testing.T) {
		s := &script{codes: []int{413, 413}}
		cfg, cl := setup(t, s.start(t))
		observe(t, &cfg, "1")
		if _, err := runner.RunOnce(cfg, cl, quiet()); err == nil {
			t.Fatal("거절됐는데 오류가 안 났다")
		}
		observe(t, &cfg, "2")
		rep, err := runner.RunOnce(cfg, cl, quiet())
		if err == nil || rep.Files != 1 {
			t.Fatalf("거절된 회차가 새 결과를 막았거나 실패가 숨었다: %+v, %v", rep, err)
		}
		if got := strings.Join(s.got, "|"); got != "1|1|2" {
			t.Fatalf("보낸 차례가 다르다: %q", got)
		}
		if left, _ := filepath.Glob(filepath.Join(cfg.ResultsDir, "unsent", "*", "web-jca.jsonl")); len(left) != 1 {
			t.Fatalf("거절된 회차를 남기지 않았다: %v", left)
		}
	})
}

// RUN-32 — 못 보낸 결과를 옮길 수 없으면 **플레이북을 돌리지 않는다.** 돌리면 덮어쓴다.
func TestPlaybookIsNotRunWhenUnsentResultsCannotBeKept(t *testing.T) {
	s := &script{}
	cfg, cl := setup(t, s.start(t))
	put(t, cfg.ResultsDir, "web-jca.jsonl", `{"id":"1"}`)
	put(t, cfg.ResultsDir, "unsent", "디렉터리가 아니다")
	observe(t, &cfg, "2")

	rep, err := runner.RunOnce(cfg, cl, quiet())
	if err == nil || rep.Played {
		t.Fatalf("지키지 못하는데 돌렸거나 숨겼다: %+v, %v", rep, err)
	}
	if got := strings.Join(s.got, "|"); got != "1" {
		t.Fatalf("남아 있던 결과를 그대로 보내지 않았다: %q", got)
	}
}

// RUN-33 — 보존 기간은 **옮긴 때부터** 센다. 오래 밀려 있던 결과가 옮기자마자 지워지지 않는다.
func TestRetentionCountsFromTheMove(t *testing.T) {
	s := &script{}
	cfg, cl := setup(t, s.start(t))
	cfg.SentKeepDays, cfg.BadKeepDays = 7, 30
	put(t, cfg.ResultsDir, "a.jsonl", `{"id":"1"}`)
	put(t, cfg.ResultsDir, "b.jsonl", `{"id":`)
	old := time.Now().AddDate(0, 0, -90)
	for _, n := range []string{"a.jsonl", "b.jsonl"} {
		if err := os.Chtimes(filepath.Join(cfg.ResultsDir, n), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
		t.Fatalf("실행: %v", err)
	}
	if !exists(t, cfg.ResultsDir, "sent", "a.jsonl") || !exists(t, cfg.ResultsDir, "bad", "b.jsonl") {
		t.Fatal("옮기자마자 지웠다")
	}
}

// round — 러너가 만드는 회차 디렉터리의 이름 하나.
const round = "20261231T010203.000000000Z"

// putIn — 하위 디렉터리를 만들고 파일을 놓는다.
func putIn(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, dir, name, body)
	return filepath.Join(dir, name)
}

// RUN-34 — **정해 준 자리의, 러너가 만든 회차만 읽는다.** 그 밖의 파일은 보내지도 옮기지도 지우지도 않는다.
//
// 결과 디렉터리가 비었을 때 하위 이름을 이어 붙이면 현재 작업 디렉터리의 파일이 밖으로 나간다.
func TestOnlyConfiguredPlacesAreRead(t *testing.T) {
	old := time.Now().AddDate(0, 0, -90)
	t.Run("결과 디렉터리를 정하지 않음", func(t *testing.T) {
		p := &plane{}
		cfg, cl := setup(t, p.start(t))
		cfg.ResultsDir, cfg.SentKeepDays, cfg.BadKeepDays = "", 7, 30
		cwd := t.TempDir()
		t.Chdir(cwd)
		files := []string{
			putIn(t, filepath.Join(cwd, "unsent", round), "web.jsonl", `{"id":"1"}`),
			putIn(t, filepath.Join(cwd, "enroll"), "web-01.json", `{"node_id":"web-01","fingerprint":"f1"}`),
			putIn(t, filepath.Join(cwd, "sent"), "mine.json", `{}`),
			putIn(t, filepath.Join(cwd, "bad"), "mine.json", `{}`),
			putIn(t, cwd, "web.jsonl", `{"id":"2"}`),
		}
		for _, f := range files {
			if err := os.Chtimes(f, old, old); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
			t.Fatalf("실행: %v", err)
		}
		if p.gotBody != nil || p.gotEnr != nil {
			t.Fatalf("정하지 않은 자리의 파일을 보냈다: %v %v", p.gotBody, p.gotEnr)
		}
		for _, f := range files {
			if !exists(t, f) {
				t.Fatalf("정하지 않은 자리의 파일을 치웠다: %s", f)
			}
		}
	})
	t.Run("러너가 만들지 않은 하위 디렉터리", func(t *testing.T) {
		p := &plane{}
		cfg, cl := setup(t, p.start(t))
		cfg.SentKeepDays, cfg.BadKeepDays = 7, 30
		var files []string
		for _, d := range []string{"unsent/manual", "unsent/20261231T010203Z", "unsent/20261331T010203.000000000Z", "sent/manual"} {
			f := putIn(t, filepath.Join(cfg.ResultsDir, filepath.FromSlash(d)), "web.jsonl", `{"id":"1"}`)
			if err := os.Chtimes(f, old, old); err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
			t.Fatalf("실행: %v", err)
		}
		if p.gotBody != nil {
			t.Fatalf("러너가 만들지 않은 디렉터리의 파일을 보냈다: %v", p.gotBody)
		}
		for _, f := range files {
			if !exists(t, f) {
				t.Fatalf("러너가 만들지 않은 디렉터리의 파일을 치웠다: %s", f)
			}
		}
	})
}

// RUN-35 — **파일 이름이 길어도** 옮기고 다시 보내지 않는다. 보낸 것과 깨진 것 양쪽이다.
//
// 이름 앞에 회차를 붙이면 파일시스템의 상한(대개 255바이트)을 넘어 옮기지 못한다. 그러면
// 200을 받고도 매번 다시 보낸다.
func TestLongFileNamesAreMovedOnce(t *testing.T) {
	s := &script{}
	cfg, cl := setup(t, s.start(t))
	good := strings.Repeat("g", 249) + ".jsonl"
	bad := strings.Repeat("b", 249) + ".jsonl"
	dir := filepath.Join(cfg.ResultsDir, "unsent", round)
	putIn(t, dir, good, `{"id":"1"}`)
	putIn(t, dir, bad, `{"id":`)

	for range 2 {
		if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
			t.Fatalf("실행: %v", err)
		}
	}
	if got := strings.Join(s.got, "|"); got != "1" {
		t.Fatalf("받아들인 결과를 다시 보냈다: %q", got)
	}
	if !exists(t, cfg.ResultsDir, "sent", round, good) || !exists(t, cfg.ResultsDir, "bad", round, bad) || exists(t, dir) {
		t.Fatal("회차별 자리로 옮기지 않았다")
	}
}

// RUN-36 — 보존 기간은 **회차 디렉터리 안에도** 적용한다. 지난 것만 지우고, 비면 디렉터리도 지운다.
//
// 러너가 회차를 만드는 자리에서만, 한 단계만이다. 연결확인이나 더 깊은 자리의 것은 러너가 두지 않았다.
func TestRetentionReachesIntoRounds(t *testing.T) {
	s := &script{}
	cfg, cl := setup(t, s.start(t))
	cfg.SentKeepDays, cfg.BadKeepDays = 7, 30
	at := func(f string, days int) string {
		when := time.Now().AddDate(0, 0, -days)
		if err := os.Chtimes(f, when, when); err != nil {
			t.Fatal(err)
		}
		return f
	}
	const other = "20261230T010203.000000000Z"
	sent, bad := filepath.Join(cfg.ResultsDir, "sent"), filepath.Join(cfg.ResultsDir, "bad")
	at(putIn(t, filepath.Join(sent, round), "a.json", `{}`), 10)
	gone := at(putIn(t, filepath.Join(sent, other), "a.json", `{}`), 10)
	kept := at(putIn(t, filepath.Join(sent, other), "b.json", `{}`), 1)
	proof := at(putIn(t, filepath.Join(bad, round), "a.json", `{`), 10)
	notOurs := []string{
		at(putIn(t, filepath.Join(cfg.ResultsDir, "enroll", "sent", round), "a.json", `{}`), 90),
		at(putIn(t, filepath.Join(cfg.ResultsDir, "enroll", "bad", round), "a.json", `{}`), 90),
		at(putIn(t, filepath.Join(sent, other, round), "a.json", `{}`), 90),
		at(putIn(t, filepath.Join(bad, round, round), "a.json", `{}`), 90),
	}

	if _, err := runner.RunOnce(cfg, cl, quiet()); err != nil {
		t.Fatalf("실행: %v", err)
	}
	if exists(t, sent, round) || exists(t, gone) {
		t.Fatal("보존 기간이 지난 회차가 남았다")
	}
	if !exists(t, kept) || !exists(t, proof) {
		t.Fatal("아직 둬야 할 것을 지웠다")
	}
	for _, f := range notOurs {
		if !exists(t, f) {
			t.Fatalf("러너가 만들지 않은 자리까지 청소했다: %s", f)
		}
	}
}
