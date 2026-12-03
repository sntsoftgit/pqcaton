// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package observerun

// 일부 관측(StartNodes): 고른 노드만 관측하고 나머지는 이어 받는다(carry.go).

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// threeHosts: 시험 접근 정보를 세 노드(web · db · app)로 바꾼다.
const threeHosts = "node_id,name,ip,port,ssh_user,ssh_key,ssh_pass,os,connection\n" +
	"web,Web,10.0.0.2,22,deploy,/home/me/.ssh/id_ed25519,,linux,ssh\n" +
	"db,DB,10.0.0.9,22,deploy,,s3cret-pw,linux,ssh\n" +
	"app,App,10.0.0.7,22,deploy,/home/me/.ssh/id_ed25519,,linux,ssh\n"

func setHosts(t *testing.T, tr *testRun, csv string) {
	t.Helper()
	if err := os.WriteFile(tr.hosts, []byte(csv), 0o600); err != nil {
		t.Fatal(err)
	}
}

// startNodesAndWait: 고른 노드로 시작하고 끝나기를 기다린다.
func startNodesAndWait(t *testing.T, r *Runner, nodes ...string) *Status {
	t.Helper()
	if err := r.StartNodes(5, nodes); err != nil {
		t.Fatalf("StartNodes(%v) = %v", nodes, err)
	}
	return waitRun(t, r)
}

// origins: 지금 결과의 노드 → 출처 실행.
func origins(t *testing.T, r *Runner) map[string]string {
	t.Helper()
	src := r.ResultsSource()
	if src == nil {
		t.Fatal("no results source")
	}
	out := map[string]string{}
	for _, o := range src.Origins {
		out[o.Node] = o.Run
	}
	return out
}

// targetLines: 가짜 ansible-playbook이 플레이북마다 남긴 인벤토리의 노드(차례대로). 시험 안에서 이 줄부터 읽는다.
func targetLines(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(os.Getenv("FAKE_OUT"), "targets.txt"))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// onlyNode: 그 줄의 인벤토리에 그 노드 하나만 있다.
func onlyNode(line, node string) bool {
	_, nodes, ok := strings.Cut(line, "NODES=")
	return ok && reflect.DeepEqual(strings.Fields(nodes), []string{node})
}

func resetTargets(t *testing.T) {
	t.Helper()
	_ = os.Remove(filepath.Join(os.Getenv("FAKE_OUT"), "targets.txt"))
}

// snapshot: results/의 파일 이름과 내용.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, n := range names(t, dir) {
		out[n] = readFile(t, filepath.Join(dir, n))
	}
	return out
}

// IC-US1 — A · B · C 전체 관측 → A만 → 직전에 이어 받은 B만. 마지막 세대의 출처는 A 둘째, B 셋째, C 첫째 실행이다. 고르지 않은
// 노드는 점검 · 관측 인벤토리에 없고, Received는 이번에 받은 파일만 센다.
func TestPartialObservationChain(t *testing.T) {
	tr := runReady(t, "")
	setHosts(t, tr, threeHosts)
	first := startAndWait(t, tr.Runner)
	if first.State != StateDone {
		t.Fatalf("first run = %s\n%s", first.State, first.Log)
	}
	firstEnded := tr.ResultsSource().Ended

	resetTargets(t)
	second := startNodesAndWait(t, tr.Runner, "web")
	if second.State != StateDone {
		t.Fatalf("second run = %s, missing %v\n%s", second.State, second.Missing, second.Log)
	}
	for _, l := range targetLines(t) {
		if !onlyNode(l, "web") {
			t.Errorf("a node that was not chosen reached the inventory: %q", l)
		}
	}
	if second.Received != 2 || second.CarriedFiles != 4 {
		t.Errorf("second run received %d, carried %d; want 2 and 4", second.Received, second.CarriedFiles)
	}
	if got := []Node{{"n1", "web"}}; !reflect.DeepEqual(second.Nodes, got) {
		t.Errorf("second run nodes = %v", second.Nodes)
	}
	if len(second.Carried) != 2 || second.Carried[0].Node != "db" || second.Carried[0].Alias != "c1" ||
		second.Carried[0].Run != first.ID || second.Carried[1].Node != "app" || second.Carried[1].Alias != "c2" {
		t.Errorf("second run carried = %+v", second.Carried)
	}

	resetTargets(t)
	third := startNodesAndWait(t, tr.Runner, "db")
	if third.State != StateDone {
		t.Fatalf("third run = %s, missing %v\n%s", third.State, third.Missing, third.Log)
	}
	for _, l := range targetLines(t) {
		if !onlyNode(l, "db") {
			t.Errorf("a node that was not chosen reached the inventory: %q", l)
		}
	}
	// 직전에 c1이던 db가 이번에는 n1이다.
	if got := []Node{{"n1", "db"}}; !reflect.DeepEqual(third.Nodes, got) {
		t.Errorf("third run nodes = %v", third.Nodes)
	}
	want := map[string]string{"web": second.ID, "db": third.ID, "app": first.ID}
	if got := origins(t, tr.Runner); !reflect.DeepEqual(got, want) {
		t.Errorf("origins = %v, want %v", got, want)
	}
	src := tr.ResultsSource()
	if src.ID != third.ID || src.Received != 2 || src.CarriedFiles != 4 || len(src.Nodes) != 3 {
		t.Errorf("results source = %+v", src)
	}
	// app을 두 번 이어 받아도 관측 시각은 첫째 실행의 것이다.
	for _, o := range src.Origins {
		if o.Node == "app" && (!o.Carried || !o.At.Equal(firstEnded)) {
			t.Errorf("app origin = %+v, first run ended %v", o, firstEnded)
		}
	}
	files := names(t, tr.results)
	for _, n := range []string{"n1-openssl.json", "n1-net.json", "c1-openssl.json", "c1-net.json", "c2-openssl.json", "c2-net.json"} {
		if !contains(files, n) {
			t.Errorf("results lack %s: %v", n, files)
		}
	}
}

// IC-US2 — 고른 노드의 필수 결과가 이번에 빠지면, 직전 세대에 그 파일이 있어도 「불완전」이다. 별칭 차례가 바뀐 경우(app을 골라
// n1)에도 같다. results/는 그대로다.
func TestOldFilesDoNotCoverAMissingResult(t *testing.T) {
	tr := runReady(t, "")
	setHosts(t, tr, threeHosts)
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	before := snapshot(t, tr.results)
	t.Setenv("FAKE_MODE", "incomplete")
	t.Setenv("FAKE_SKIP", "n1")
	s := startNodesAndWait(t, tr.Runner, "app")
	if s.State != StateIncomplete {
		t.Fatalf("state = %s, want incomplete\n%s", s.State, s.Log)
	}
	if !contains(s.Missing, "app (net)") {
		t.Errorf("missing = %v, want app (net)", s.Missing)
	}
	if got := snapshot(t, tr.results); !reflect.DeepEqual(got, before) {
		t.Error("the current results changed after an incomplete run")
	}
	if !isDir(filepath.Join(runDir(t, tr.Runner), "partial")) {
		t.Error("the received files were not set aside in partial/")
	}
}

// IC-US3 — 시작 전 거절: 빈 선택 · 접근 정보에 없는 노드 · 실행 기록 없는 지금 결과. 실행을 만들지 않는다. 모두 고르면 지금
// 결과가 없어도(첫 관측) Start와 같은 결과다.
func TestStartNodesRefusesBeforeARun(t *testing.T) {
	tr := runReady(t, "")
	setHosts(t, tr, threeHosts)
	var re *RefusedError
	if err := tr.StartNodes(5, nil); !errors.As(err, &re) || re.Reason != RefuseEmpty {
		t.Errorf("empty choice = %v", err)
	}
	if err := tr.StartNodes(5, []string{"web", "ghost", "nope"}); !errors.As(err, &re) || re.Reason != RefuseUnknown ||
		!reflect.DeepEqual(re.Nodes, []string{"ghost", "nope"}) {
		t.Errorf("unknown nodes = %v", err)
	}
	// results/에는 화면 밖에서 둔 파일만 있다(실행 기록 없음).
	if err := tr.StartNodes(5, []string{"web"}); !errors.As(err, &re) || re.Reason != RefuseNoBase {
		t.Errorf("no recorded results = %v", err)
	}
	if tr.Status() != nil || isDir(tr.runsDir()) {
		t.Fatal("a refused start made a run")
	}

	s := startNodesAndWait(t, tr.Runner, "app", "web", "db", "web")
	if s.State != StateDone || len(s.Carried) != 0 || s.CarriedFiles != 0 {
		t.Fatalf("choosing every node = %s, carried %v\n%s", s.State, s.Carried, s.Log)
	}
	viaNodes := names(t, tr.results)

	other := runReady(t, "")
	setHosts(t, other, threeHosts)
	full := startAndWait(t, other.Runner)
	if full.State != StateDone {
		t.Fatalf("Start = %s", full.State)
	}
	if got := names(t, other.results); !reflect.DeepEqual(got, viaNodes) {
		t.Errorf("StartNodes(all) = %v, Start = %v", viaNodes, got)
	}
	if !reflect.DeepEqual(s.Nodes, full.Nodes) || s.Received != full.Received {
		t.Errorf("StartNodes(all) nodes %v received %d; Start nodes %v received %d", s.Nodes, s.Received, full.Nodes, full.Received)
	}
}

// IC-US4 — 고르지 않은 노드에 이어 받을 결과가 없으면 시작 전에 그 노드를 모두 돌려준다. 그 노드를 선택에 더하면 시작한다.
// 접근 정보에서 뺀 노드는 새 세대에서 빠진다.
func TestNodesWithoutResultsMustBeChosen(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	setHosts(t, tr, threeHosts+"cache,Cache,10.0.0.8,22,deploy,/k,,linux,ssh\n")
	var re *RefusedError
	err := tr.StartNodes(5, []string{"web"})
	if !errors.As(err, &re) || re.Reason != RefuseNotCarried || !reflect.DeepEqual(re.Nodes, []string{"app", "cache"}) {
		t.Fatalf("StartNodes(web) = %v", err)
	}
	s := startNodesAndWait(t, tr.Runner, "web", "app", "cache")
	if s.State != StateDone {
		t.Fatalf("with them chosen = %s\n%s", s.State, s.Log)
	}
	// db를 접근 정보에서 빼고 web만 다시 본다: db는 세대에서 빠진다.
	setHosts(t, tr, "node_id,name,ip,port,ssh_user,ssh_key,ssh_pass,os,connection\n"+
		"web,Web,10.0.0.2,22,deploy,/k,,linux,ssh\napp,App,10.0.0.7,22,deploy,/k,,linux,ssh\n")
	if s := startNodesAndWait(t, tr.Runner, "web"); s.State != StateDone {
		t.Fatalf("after removing db = %s\n%s", s.State, s.Log)
	}
	if got := origins(t, tr.Runner); len(got) != 2 || got["db"] != "" {
		t.Errorf("origins after removing db = %v", got)
	}
}

// IC-US5 — 시작한 뒤 지금 결과가 바뀌면(이어 받을 파일의 내용 교체 · 파일 추가) 새 세대를 올리지 않는다. results/는 그때의
// 것으로 남는다.
func TestChangedBaseIsNotReplaced(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, results string)
	}{
		{"replaced", func(t *testing.T, results string) {
			if err := os.WriteFile(filepath.Join(results, "n2-net.json"), []byte(`{"envelope":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"added", func(t *testing.T, results string) {
			if err := os.WriteFile(filepath.Join(results, "n2-jca.jsonl"), []byte(`{"envelope":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"removed", func(t *testing.T, results string) {
			if err := os.Remove(filepath.Join(results, "n2-net.json")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := runReady(t, "")
			if s := startAndWait(t, tr.Runner); s.State != StateDone {
				t.Fatalf("first run = %s", s.State)
			}
			t.Setenv("FAKE_SLEEP", "2")
			if err := tr.StartNodes(5, []string{"web"}); err != nil {
				t.Fatal(err)
			}
			tc.change(t, tr.results)
			before := snapshot(t, tr.results)
			s := waitRun(t, tr.Runner)
			if s.State == StateDone {
				t.Fatalf("the run went through over a changed base\n%s", s.Log)
			}
			if !strings.Contains(s.Log, "not used as the current results") {
				t.Errorf("no reason in the log:\n%s", s.Log)
			}
			if got := snapshot(t, tr.results); !reflect.DeepEqual(got, before) {
				t.Error("the current results were replaced")
			}
		})
	}
}

// IC-US6 — 시작 때 복사한 파일이 실행 도중 바뀌면 합칠 때 지문이 맞지 않아 「불완전」이다.
func TestCarriedCopyIsPinnedAtStart(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	t.Setenv("FAKE_SLEEP", "2")
	if err := tr.StartNodes(5, []string{"web"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir(t, tr.Runner), carryDir, "c1-net.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := waitRun(t, tr.Runner)
	if s.State != StateIncomplete || !contains(s.Missing, "db (carried over from run "+tr.ResultsSource().ID+"): c1-net.json changed after the run started") {
		t.Errorf("state %s missing %v", s.State, s.Missing)
	}
}

// IC-US7 — 신뢰할 공개 키를 바꾸면 이어 받은 결과도 끝날 때의 키로 검증해 통과하지 못한다. 세대는 올리지 않고, 어느 노드의 이어
// 받은 결과인지 보인다.
func TestCarriedResultsAreCheckedWithTodaysKeys(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	base := tr.ResultsSource().ID
	before := snapshot(t, tr.results)
	keys, verify := collectorKeyDir(t, idOpenSSL, idNetwork, idJVM)
	tr.cfg.CollectorKeys, tr.cfg.CollectorVerify = keys, verify
	s := startNodesAndWait(t, tr.Runner, "web")
	if s.State != StateIncomplete {
		t.Fatalf("state = %s\n%s", s.State, s.Log)
	}
	found := false
	for _, m := range s.Missing {
		if strings.HasPrefix(m, "db (openssl) carried over from run "+base+": ") {
			found = true
		}
		if strings.HasPrefix(m, "web ") {
			t.Errorf("the newly observed node failed too: %s", m)
		}
	}
	if !found {
		t.Errorf("missing does not name the carried node: %v", s.Missing)
	}
	if got := snapshot(t, tr.results); !reflect.DeepEqual(got, before) {
		t.Error("the current results changed")
	}
}

// IC-US8 — 실패하거나 멈춘 일부 관측은 이어 받은 파일을 합치지 않고, 노드 정리도 고른 노드에만 붙는다. results/는 그대로다.
func TestFailedOrStoppedPartialRun(t *testing.T) {
	for _, mode := range []string{"fail", "hang"} {
		t.Run(mode, func(t *testing.T) {
			tr := runReady(t, "")
			if s := startAndWait(t, tr.Runner); s.State != StateDone {
				t.Fatalf("first run = %s", s.State)
			}
			before := snapshot(t, tr.results)
			resetTargets(t)
			t.Setenv("FAKE_MODE", mode)
			if err := tr.StartNodes(5, []string{"db"}); err != nil {
				t.Fatal(err)
			}
			if mode == "hang" {
				deadline := time.Now().Add(5 * time.Second)
				for !strings.Contains(tr.Status().Log, "HANGING") {
					if time.Now().After(deadline) {
						t.Fatal("the fake never started")
					}
					time.Sleep(20 * time.Millisecond)
				}
				<-tr.Stop()
			}
			s := waitRun(t, tr.Runner)
			if s.State == StateDone || s.CarriedFiles != 0 || s.Received > 1 {
				t.Fatalf("state %s received %d carried %d", s.State, s.Received, s.CarriedFiles)
			}
			for _, n := range names(t, filepath.Join(runDir(t, tr.Runner), "partial")) {
				if strings.HasPrefix(n, "c") {
					t.Errorf("a carried file was merged into a run that did not finish: %s", n)
				}
			}
			sawCleanup := false
			for _, l := range targetLines(t) {
				if strings.HasPrefix(l, "BOOK=cleanup.yml") {
					sawCleanup = true
				}
				if !onlyNode(l, "db") {
					t.Errorf("a node that was not chosen reached the inventory: %q", l)
				}
			}
			if !sawCleanup {
				t.Error("the node cleanup did not run")
			}
			if got := snapshot(t, tr.results); !reflect.DeepEqual(got, before) {
				t.Error("the current results changed")
			}
		})
	}
}

// IC-US9 — 이어 받기 전의 기록(carried · run 칸이 없는 전체 관측 기록)도 그대로 읽힌다. 모든 노드의 출처는 그 실행이고, 그
// 기록에서 일부 관측을 이어 갈 수 있다.
func TestRecordWithoutCarryFields(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	// 지금 기록을 이 기능 전의 모양(칸 이름과 값)으로 다시 쓴다.
	mark := filepath.Join(tr.results, currentMark)
	var m map[string]any
	if err := json.Unmarshal([]byte(readFile(t, mark)), &m); err != nil {
		t.Fatal(err)
	}
	// 노드 항목은 alias · node · os만 둔다(노드별 files와 지문이 없다).
	var nodes []map[string]any
	for _, n := range m["nodes"].([]any) {
		e := n.(map[string]any)
		nodes = append(nodes, map[string]any{"alias": e["alias"], "node": e["node"], "os": e["os"]})
	}
	old := map[string]any{"id": "20261101T000000-aaaaaaaaaaaa", "state": "done", "started": m["started"], "ended": "2026-11-01T00:05:00Z",
		"exit": 0, "window": 5, "nodes": nodes, "files": m["files"], "received": m["received"]}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(mark, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := tr.resultsManifest(); rec == nil || len(rec.Nodes) != 2 || len(rec.Nodes[0].Files) != 0 || len(rec.Nodes[1].Files) != 0 ||
		strings.Contains(string(b), "sha256") {
		t.Fatalf("the old record still has per-node files: %s", b)
	}
	src := tr.ResultsSource()
	if src == nil || len(src.Origins) != 2 || src.CarriedFiles != 0 {
		t.Fatalf("results source = %+v", src)
	}
	for _, o := range src.Origins {
		if o.Run != "20261101T000000-aaaaaaaaaaaa" || o.Carried || !o.At.Equal(time.Date(2026, 11, 1, 0, 5, 0, 0, time.UTC)) {
			t.Errorf("origin = %+v", o)
		}
	}
	s := startNodesAndWait(t, tr.Runner, "web")
	if s.State != StateDone || len(s.Carried) != 1 || s.Carried[0].Run != "20261101T000000-aaaaaaaaaaaa" {
		t.Fatalf("partial run from an old record = %s carried %+v\n%s", s.State, s.Carried, s.Log)
	}
	// 새 세대: db는 처음 관측한 실행 · 시각을 지키고, 이번에 읽은 파일의 지문이 생겼다. web도 지문이 있다.
	cur := tr.resultsManifest()
	if cur == nil || len(cur.Carried) != 1 || len(cur.Nodes) != 1 {
		t.Fatalf("new generation = %+v", cur)
	}
	db := cur.Carried[0]
	if db.Node != "db" || db.Run != "20261101T000000-aaaaaaaaaaaa" || !db.At.Equal(time.Date(2026, 11, 1, 0, 5, 0, 0, time.UTC)) {
		t.Errorf("carried db = %+v", db)
	}
	for _, sl := range []runSlot{db, cur.Nodes[0]} {
		if len(sl.Files) != 2 {
			t.Errorf("%s has files %+v, want two with digests", sl.Node, sl.Files)
		}
		for _, f := range sl.Files {
			if b, err := os.ReadFile(filepath.Join(tr.results, f.Name)); err != nil || len(f.SHA256) != 64 || digest(b) != f.SHA256 {
				t.Errorf("%s: %s digest %q does not match the file", sl.Node, f.Name, f.SHA256)
			}
		}
	}
}

// IC-US10 — 기록에는 db · app이 있지만 results/에서 그 결과 파일만 모두 지웠다. web만 고르면 시작 전에 db · app을 모두 돌려주고
// 실행 자리를 만들지 않는다.
func TestRecordWithoutFilesIsRefusedBeforeARun(t *testing.T) {
	tr := runReady(t, "")
	setHosts(t, tr, threeHosts)
	first := startAndWait(t, tr.Runner)
	if first.State != StateDone {
		t.Fatalf("first run = %s", first.State)
	}
	for _, n := range names(t, tr.results) {
		if strings.HasPrefix(n, "n2-") || strings.HasPrefix(n, "n3-") {
			if err := os.Remove(filepath.Join(tr.results, n)); err != nil {
				t.Fatal(err)
			}
		}
	}
	runs := names(t, tr.runsDir())
	var re *RefusedError
	err := tr.StartNodes(5, []string{"web"})
	if !errors.As(err, &re) || re.Reason != RefuseNotCarried || !reflect.DeepEqual(re.Nodes, []string{"db", "app"}) {
		t.Fatalf("StartNodes(web) = %v", err)
	}
	if got := names(t, tr.runsDir()); !reflect.DeepEqual(got, runs) || tr.Status().ID != first.ID {
		t.Error("a refused start made a run")
	}
}

// otherSigned: 그 노드 · 수집기의 서명이 맞는 다른 결과(수집기 판만 다르다). 지금 신뢰하는 키로 서명한다.
func otherSigned(t *testing.T, tr *testRun, collector, node string) []byte {
	t.Helper()
	text := readFile(t, filepath.Join(tr.cfg.CollectorKeys, collector+collectorKeyExt))
	var priv string
	for _, l := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(l, "PQCOTA_SIGN_KEY="); ok {
			priv = v
		}
	}
	kf := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(kf, []byte(priv), 0o600); err != nil {
		t.Fatal(err)
	}
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(helper, "-test-sign", kf, collector, node, "other").Output()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// IC-US11 — 세대 사이에 이어 받을 파일이 서명이 맞는 다른 결과로 바뀌었다. 지난 세대가 기록한 이름과 지문과 다르므로 그 바이트는
// 처음 관측한 실행의 출처를 물려받지 못한다. 새 세대를 올리지 않고 results/는 그대로다. 이어 받은 자리(c…)와 관측한 자리(n…)
// 모두 같다.
func TestReplacedCarryCandidateIsNotCarried(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(t *testing.T, tr *testRun) // 바꾸기 전에 만들 세대
		file   string                          // 바꿀 db의 파일
	}{
		{"carried slot", func(t *testing.T, tr *testRun) {
			if s := startNodesAndWait(t, tr.Runner, "web"); s.State != StateDone || s.Carried[0].Node != "db" {
				t.Fatalf("second run = %s carried %+v", s.State, s.Carried)
			}
		}, "c1-openssl.json"},
		{"observed slot", func(*testing.T, *testRun) {}, "n2-openssl.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := runReady(t, "")
			if s := startAndWait(t, tr.Runner); s.State != StateDone {
				t.Fatalf("first run = %s", s.State)
			}
			tc.before(t, tr)
			if err := os.WriteFile(filepath.Join(tr.results, tc.file), otherSigned(t, tr, idOpenSSL, "db"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := snapshot(t, tr.results)
			base := tr.ResultsSource().ID
			s := startNodesAndWait(t, tr.Runner, "web")
			if s.State != StateFailed || !strings.Contains(s.Log, "of db is not the one run "+base+" recorded") {
				t.Fatalf("state %s\n%s", s.State, s.Log)
			}
			if got := snapshot(t, tr.results); !reflect.DeepEqual(got, before) {
				t.Error("the current results changed")
			}
		})
	}
}

// IC-US12 — web은 새로 관측하고 db는 이어 받은 실행이 결과를 맞바꾼 직후에 끊겼다. 다음 시작의 복구 뒤 실행 기록과 ResultsSource의
// 받은 수 · 이어 받은 수가 각각 같다.
func TestRecoveryRightAfterACarryingSwap(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	var swapped []byte
	old := swapDirs
	swapDirs = func(a, b string) error {
		err := dirswap(a, b)
		swapped, _ = os.ReadFile(filepath.Join(filepath.Dir(a), runManifestFile)) // 맞바꾼 순간의 실행 기록
		return err
	}
	t.Cleanup(func() { swapDirs = old })
	s := startNodesAndWait(t, tr.Runner, "web")
	swapDirs = old
	if s.State != StateDone || swapped == nil {
		t.Fatalf("state %s", s.State)
	}
	// 끊긴 자리를 만든다: 실행 기록은 맞바꾼 순간의 것, 인벤토리는 아직 남았다.
	dir := runDir(t, tr.Runner)
	var m runManifest
	if err := json.Unmarshal(swapped, &m); err != nil {
		t.Fatal(err)
	}
	m.Received, m.CarriedFiles = 0, 0 // 이 보완 전의 기록처럼 두 수가 비었어도 복구가 채운다
	if err := writeManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, runInventory), []byte("targets: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !m.Swapping {
		t.Fatal("the record at the swap is not marked swapping")
	}
	fresh := New(tr.cfg)
	fresh.Recover()
	rec := readManifest(dir, m.ID)
	src := fresh.ResultsSource()
	if rec.State != StateDone || rec.Received != src.Received || rec.CarriedFiles != src.CarriedFiles ||
		src.Received != 2 || src.CarriedFiles != 2 {
		t.Errorf("record %s received %d carried %d; source received %d carried %d",
			rec.State, rec.Received, rec.CarriedFiles, src.Received, src.CarriedFiles)
	}
	if st := fresh.Status(); st == nil || st.Received != src.Received || st.CarriedFiles != src.CarriedFiles {
		t.Errorf("status after recovery = %+v", st)
	}
}
