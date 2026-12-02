// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package observerun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// v033Record — 화면 서버 안에 실행부가 있던 v0.33.0이 쓴 실행 기록의 모양(manifest.json · results/.pqcaton-run). 칸 이름과 값을
// 글자 그대로 적는다. 실행부를 공개 패키지로 옮긴 뒤에도 이미 디스크에 있는 이 기록을 그대로 읽어야 한다.
const v033Record = `{
  "id": "%ID%",
  "state": "%STATE%",
  "started": "2026-11-26T01:02:03Z",
  "ended": "2026-11-26T01:03:04Z",
  "exit": %EXIT%,
  "window": 60,
  "nodes": [
    {"alias": "n1", "node": "web", "os": "linux"},
    {"alias": "n2", "node": "db", "os": "linux"}
  ],
  "files": ["n1-net.json", "n1-openssl.json", "n2-net.json", "n2-openssl.json"],
  "received": 4%EXTRA%
}
`

func record(id, state, exit, extra string) string {
	return strings.NewReplacer("%ID%", id, "%STATE%", state, "%EXIT%", exit, "%EXTRA%", extra).Replace(v033Record)
}

// IC-U286 — **공개 패키지로 옮긴 실행부가 v0.33.0의 실행 기록을 그대로 읽는다.** v0.33.0이 남긴 실행 자리 셋(잘 끝난 실행 · 멈춘
// 실행 · 「회수 필요」로 남긴 실행)과 results/의 세대 표지를 그대로 두고 실행부를 새로 만들어 복구하면,
//
//   - results/를 만든 실행(ResultsSource)은 잘 끝난 실행이고 그 노드 · 받은 파일 수가 기록 그대로다. 가장 최근 실행(Status)과
//     다를 수 있다.
//   - 가장 최근 실행은 기록의 시각으로 가린다. 기록의 상태 · 노드(별칭과 노드 ID) · 종료 코드가 그대로 보인다.
//   - 복구하기 전에는 「회수 필요」 기록이 새 관측을 막는 것으로 세어지고, 남긴 프로세스(PID와 시작 시각)가 그대로 나온다.
//   - 복구는 그 실행의 프로세스가 남지 않았음을 확인하고 그 기록을 「중단됨」으로 마무리한다(화면 안에 있던 때와 같다). 그 뒤에는
//     막는 것이 없다.
//   - 복구는 끝난 실행의 기록을 바꾸지 않는다(바이트까지).
func TestVersion033RecordsAreRead(t *testing.T) {
	s := runReady(t, "ok")
	runs := s.runsDir()
	put := func(id, body string) string {
		t.Helper()
		dir := filepath.Join(runs, id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, runManifestFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	done := record("20261126T010203-aaaaaaaaaaaa", "done", "0", "")
	doneDir := put("20261126T010203-aaaaaaaaaaaa", done)
	if err := os.WriteFile(filepath.Join(s.results, currentMark), []byte(done), 0o600); err != nil {
		t.Fatal(err)
	}
	stopped := strings.Replace(record("20261126T020203-bbbbbbbbbbbb", "stopped", "143", `, "node_cleanup": "done"`),
		`"started": "2026-11-26T01:02:03Z"`, `"started": "2026-11-26T02:02:03Z"`, 1)
	stoppedDir := put("20261126T020203-bbbbbbbbbbbb", stopped)
	put("20261125T010203-cccccccccccc", strings.Replace(record("20261125T010203-cccccccccccc", "stuck", "0",
		`, "stuck": [4242], "stuck_why": "processes [4242] did not end", "stuck_procs": [{"pid": 4242, "start": "12345"}]`),
		`"started": "2026-11-26T01:02:03Z"`, `"started": "2026-11-25T01:02:03Z"`, 1))

	r := New(s.cfg)
	stuck, procs := r.Stuck()
	if len(stuck) != 1 || !strings.Contains(stuck[0], "20261125T010203-cccccccccccc") || len(procs) != 1 || procs[0] != (StuckProc{PID: 4242, Start: "12345"}) {
		t.Errorf("the stuck v0.33.0 record before recovery = %v %v", stuck, procs)
	}
	r.Recover()

	src := r.ResultsSource()
	if src == nil || src.ID != "20261126T010203-aaaaaaaaaaaa" || strings.Join(src.Nodes, ",") != "web,db" || src.Received != 4 ||
		src.Ended.Format("2006-01-02T15:04:05Z") != "2026-11-26T01:03:04Z" {
		t.Errorf("the results source read from a v0.33.0 record = %+v", src)
	}
	st := r.Status()
	if st == nil || st.ID != "20261126T020203-bbbbbbbbbbbb" || st.State != StateStopped || st.Exit != 143 || st.NodeCleanup != "done" ||
		len(st.Nodes) != 2 || st.Nodes[1] != (Node{Alias: "n2", Node: "db"}) {
		t.Errorf("the latest run read from a v0.33.0 record = %+v", st)
	}
	if stuck, _ := r.Stuck(); len(stuck) != 0 {
		t.Errorf("still blocked after recovery: %v", stuck)
	}
	if m := readManifest(filepath.Join(runs, "20261125T010203-cccccccccccc"), ""); m.State != StateInterrupted || len(m.Stuck) != 0 {
		t.Errorf("the stuck v0.33.0 record after recovery = %+v, want interrupted", m)
	}
	for dir, want := range map[string]string{doneDir: done, stoppedDir: stopped} {
		if got := readFile(t, filepath.Join(dir, runManifestFile)); got != want {
			t.Errorf("recovery rewrote a finished v0.33.0 record in %s", filepath.Base(dir))
		}
	}
}
