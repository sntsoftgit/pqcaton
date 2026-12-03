// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package observerun

// 지금 results/와 그 기록의 대조(drift.go). readResult를 바꿔 끼우는 시험은 병렬로 돌리지 않는다.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

func drift(t *testing.T, r *Runner) *Drift {
	t.Helper()
	d, err := r.ResultsDrift()
	if err != nil || d == nil {
		t.Fatalf("ResultsDrift = %v, %v", d, err)
	}
	return d
}

func states(d *Drift) map[string]DriftState {
	out := map[string]DriftState{}
	for _, n := range d.Nodes {
		out[n.Node] = n.State
	}
	return out
}

func nodeDrift(t *testing.T, d *Drift, node string) NodeDrift {
	t.Helper()
	for _, n := range d.Nodes {
		if n.Node == node {
			return n
		}
	}
	t.Fatalf("no node %s in %+v", node, d)
	return NodeDrift{}
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// legacyRecord: 지금 세대의 기록을 지문 전의 모양으로 다시 쓴다(노드 항목은 alias · node · os뿐, 받은 파일 이름은 files).
func legacyRecord(t *testing.T, tr *testRun) {
	t.Helper()
	mark := filepath.Join(tr.results, currentMark)
	var m map[string]any
	if err := json.Unmarshal([]byte(readFile(t, mark)), &m); err != nil {
		t.Fatal(err)
	}
	var nodes []map[string]any
	for _, n := range m["nodes"].([]any) {
		e := n.(map[string]any)
		nodes = append(nodes, map[string]any{"alias": e["alias"], "node": e["node"], "os": e["os"]})
	}
	b, _ := json.Marshal(map[string]any{"id": m["id"], "state": "done", "started": m["started"], "ended": m["ended"],
		"exit": 0, "window": 5, "nodes": nodes, "files": m["files"], "received": m["received"]})
	write(t, mark, string(b))
}

// IC-US13 — 관측 직후와 이어 받은 세대 직후 모든 노드가 「기록과 같음」이다. 기록이 없으면 nil이다. Source.Files는 노드마다
// 이름과 지문을 돌려주고, 지문은 그 파일의 바이트와 같다.
func TestDriftRightAfterObservation(t *testing.T) {
	tr := runReady(t, "")
	if d, err := tr.ResultsDrift(); d != nil || err != nil {
		t.Fatalf("before any run (results filled outside) = %+v, %v", d, err)
	}
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	d := drift(t, tr.Runner)
	if want := map[string]DriftState{"web": DriftSame, "db": DriftSame}; !reflect.DeepEqual(states(d), want) || len(d.Unknown) != 0 {
		t.Errorf("after a full run = %+v", d)
	}
	src := tr.ResultsSource()
	if len(src.Files) != 4 {
		t.Fatalf("source files = %+v", src.Files)
	}
	for _, f := range src.Files {
		if b, err := os.ReadFile(filepath.Join(tr.results, f.Name)); err != nil || digest(b) != f.SHA256 || f.Node == "" {
			t.Errorf("source file %+v does not match", f)
		}
	}
	if s := startNodesAndWait(t, tr.Runner, "web"); s.State != StateDone {
		t.Fatalf("partial run = %s", s.State)
	}
	d = drift(t, tr.Runner)
	if want := map[string]DriftState{"web": DriftSame, "db": DriftSame}; !reflect.DeepEqual(states(d), want) {
		t.Errorf("after a carrying run = %+v", d)
	}
	if got := tr.ResultsSource().Files; len(got) != 4 || got[2].Name != "c1-net.json" || got[2].Node != "db" || got[2].SHA256 == "" {
		t.Errorf("carrying source files = %+v", got)
	}
}

// IC-US14 — 기록된 파일의 내용을 바꾸면(이름 · 개수 그대로) 그 노드가 「내용이 다름」이다. 이어 받은 노드(c…)도 같다. 한 노드에
// 여러 가지가 겹치면 상태는 앞선 것 하나이고 목록은 모두 채운다.
func TestDriftChangedContent(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	write(t, filepath.Join(tr.results, "n1-net.json"), `{"envelope":{}}`)
	write(t, filepath.Join(tr.results, "n1-jca.jsonl"), `{"envelope":{}}`)
	if err := os.Remove(filepath.Join(tr.results, "n1-openssl.json")); err != nil {
		t.Fatal(err)
	}
	web := nodeDrift(t, drift(t, tr.Runner), "web")
	if web.State != DriftChanged || !reflect.DeepEqual(web.Changed, []string{"n1-net.json"}) ||
		!reflect.DeepEqual(web.Missing, []string{"n1-openssl.json"}) || !reflect.DeepEqual(web.Extra, []string{"n1-jca.jsonl"}) {
		t.Errorf("web = %+v", web)
	}

	other := runReady(t, "")
	if s := startAndWait(t, other.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	if s := startNodesAndWait(t, other.Runner, "web"); s.State != StateDone {
		t.Fatalf("partial run = %s", s.State)
	}
	write(t, filepath.Join(other.results, "c1-openssl.json"), `{"envelope":{}}`)
	if db := nodeDrift(t, drift(t, other.Runner), "db"); db.State != DriftChanged || !reflect.DeepEqual(db.Changed, []string{"c1-openssl.json"}) {
		t.Errorf("carried db = %+v", db)
	}
}

// IC-US15 — 파일을 더하면 「기록 밖 파일」, 지우면 「기록에 있는데 없음」이다. 기록된 이름 자리에 디렉터리나 심볼릭 링크가 있으면
// 보통 파일이 아니므로(결과 로더도 읽지 않는다) 없는 것이다.
func TestDriftExtraAndMissing(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	write(t, filepath.Join(tr.results, "n1-jca.jsonl"), `{"envelope":{}}`)
	if web := nodeDrift(t, drift(t, tr.Runner), "web"); web.State != DriftExtra || !reflect.DeepEqual(web.Extra, []string{"n1-jca.jsonl"}) {
		t.Errorf("web = %+v", web)
	}
	if err := os.Remove(filepath.Join(tr.results, "n2-net.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(tr.results, "n2-net.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	write(t, target, readFile(t, filepath.Join(tr.results, "n2-openssl.json")))
	if err := os.Remove(filepath.Join(tr.results, "n2-openssl.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(tr.results, "n2-openssl.json")); err != nil {
		t.Fatal(err)
	}
	db := nodeDrift(t, drift(t, tr.Runner), "db")
	if db.State != DriftMissing || !reflect.DeepEqual(db.Missing, []string{"n2-net.json", "n2-openssl.json"}) {
		t.Errorf("db = %+v", db)
	}
}

// IC-US16 — 지문이 없는 옛 기록: 이름이 모두 맞으면 「내용 확인 불가」이고, 더하거나 지우면 지금처럼 이름으로 「기록 밖 파일」 ·
// 「기록에 있는데 없음」이다. 이름의 출처는 기록의 files이고 Source.Files는 지문이 비어 있다.
func TestDriftOnALegacyRecord(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	legacyRecord(t, tr)
	write(t, filepath.Join(tr.results, "n1-net.json"), `{"envelope":{}}`) // 내용이 바뀌어도 잴 수 없다
	d := drift(t, tr.Runner)
	if want := map[string]DriftState{"web": DriftUnverifiable, "db": DriftUnverifiable}; !reflect.DeepEqual(states(d), want) {
		t.Errorf("legacy record = %+v", d)
	}
	src := tr.ResultsSource()
	if len(src.Files) != 4 {
		t.Fatalf("legacy source files = %+v", src.Files)
	}
	for _, f := range src.Files {
		if f.SHA256 != "" || f.Node == "" {
			t.Errorf("legacy source file = %+v", f)
		}
	}
	write(t, filepath.Join(tr.results, "n1-jca.jsonl"), `{"envelope":{}}`)
	if err := os.Remove(filepath.Join(tr.results, "n2-net.json")); err != nil {
		t.Fatal(err)
	}
	d = drift(t, tr.Runner)
	if web := nodeDrift(t, d, "web"); web.State != DriftExtra || !reflect.DeepEqual(web.Extra, []string{"n1-jca.jsonl"}) {
		t.Errorf("legacy web = %+v", web)
	}
	if db := nodeDrift(t, d, "db"); db.State != DriftMissing || !reflect.DeepEqual(db.Missing, []string{"n2-net.json"}) {
		t.Errorf("legacy db = %+v", db)
	}
}

// IC-US17 — 어느 노드의 것인지 알 수 없는 파일은 노드가 아니라 Unknown에 모인다: 기록에 없는 별칭과, 결과 파일의 이름 끝 넷에 맞지
// 않는 이름. 결과 로더가 읽지 않는 파일(점으로 시작 · 다른 확장자)은 보지 않는다.
func TestDriftUnknownFiles(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	for _, n := range []string{"old-openssl.json", "n9-net.json", "x.json", "n1-notes.json", ".hidden.json", "notes.txt"} {
		write(t, filepath.Join(tr.results, n), `{}`)
	}
	d := drift(t, tr.Runner)
	if want := []string{"n1-notes.json", "n9-net.json", "old-openssl.json", "x.json"}; !reflect.DeepEqual(d.Unknown, want) {
		t.Errorf("unknown = %v, want %v", d.Unknown, want)
	}
	if want := map[string]DriftState{"web": DriftSame, "db": DriftSame}; !reflect.DeepEqual(states(d), want) {
		t.Errorf("nodes = %+v", d.Nodes)
	}
}

// IC-US18 — 파일을 읽지 못하면 오류이고 「내용이 다름」으로 치지 않는다(읽기 실패는 읽기 함수를 바꿔 끼워 만든다: 권한으로 만든
// 실패는 root에서 일어나지 않는다).
func TestDriftReadFailureIsAnError(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	old := readResult
	readResult = func(string) ([]byte, error) { return nil, errors.New("injected read failure") }
	t.Cleanup(func() { readResult = old })
	d, err := tr.ResultsDrift()
	readResult = old
	if err == nil || d != nil || errors.Is(err, ErrResultsChanged) {
		t.Errorf("ResultsDrift with a read failure = %+v, %v", d, err)
	}
}

// IC-US19 — 대조하는 동안 세대가 다른 실행으로 맞바뀌면 한 번 다시 세고, 그래도 바뀌면 ErrResultsChanged다(다른 읽기 오류와
// 구분된다). 한 번만 바뀌었으면 다시 센 결과를 돌려준다. 맞바뀜이 읽기 오류(앞 세대에만 있던 이름의 「파일 없음」)로 나타나도
// 같다: 실행 ID가 바뀌었으면 읽기 오류가 아니라 맞바뀜이다.
func TestDriftSeesASwapInBetween(t *testing.T) {
	tr := runReady(t, "")
	if s := startAndWait(t, tr.Runner); s.State != StateDone {
		t.Fatalf("first run = %s", s.State)
	}
	mark := filepath.Join(tr.results, currentMark)
	swapMark := func(n int) {
		var m map[string]any
		if err := json.Unmarshal([]byte(readFile(t, mark)), &m); err != nil {
			t.Fatal(err)
		}
		m["id"] = "20261203T000000-" + strconv.Itoa(100000000000+n)
		b, _ := json.Marshal(m)
		write(t, mark, string(b))
	}
	old := readResult
	t.Cleanup(func() { readResult = old })
	calls := 0
	readResult = func(p string) ([]byte, error) { calls++; swapMark(calls); return old(p) }
	if d, err := tr.ResultsDrift(); !errors.Is(err, ErrResultsChanged) || d != nil {
		t.Errorf("always swapping = %+v, %v", d, err)
	}
	swaps := 0
	readResult = func(p string) ([]byte, error) {
		if swaps == 0 {
			swaps++
			swapMark(999)
		}
		return old(p)
	}
	d, err := tr.ResultsDrift()
	if err != nil || d == nil || d.ID != "20261203T000000-100000000999" {
		t.Errorf("swapped once = %+v, %v", d, err)
	}

	// 맞바뀜이 읽기 오류로 나타난다: 기록의 ID를 바꾼 뒤 「파일 없음」을 돌려준다.
	gone := func(p string) ([]byte, error) { return nil, &os.PathError{Op: "open", Path: p, Err: os.ErrNotExist} }
	calls = 0
	readResult = func(p string) ([]byte, error) { calls++; swapMark(500 + calls); return gone(p) }
	if d, err := tr.ResultsDrift(); !errors.Is(err, ErrResultsChanged) || d != nil {
		t.Errorf("always swapping with a read error = %+v, %v", d, err)
	}
	swaps = 0
	readResult = func(p string) ([]byte, error) {
		if swaps == 0 {
			swaps++
			swapMark(777)
			return gone(p)
		}
		return old(p)
	}
	d, err = tr.ResultsDrift()
	readResult = old
	if err != nil || d == nil || d.ID != "20261203T000000-100000000777" {
		t.Errorf("swapped once with a read error = %+v, %v", d, err)
	}
	// ID가 그대로인 읽기 오류는 그대로 읽기 오류다(IC-US18).
}
