// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

// files — 폴더 아래 파일 전부의 바이트.
func files(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// IC-MG91 — **이력이 교체되면 흡수 · 반영 제외는 저장소 불일치로 멈추고 파일 · 원장 · 기록 저장소를 바꾸지 않는다(이슈 #8).** 머지
// 세션 하나를 원장까지 확정하고 둘째 세션을 서명까지 채워 둔 뒤, 같은 조직의 새 이력(번호가 다시 1부터)으로 바꾼다. absorb ·
// exclude-observation이 같은 종류의 오류로 번호와 노드를 알리고 재검토를 안내하지 않는다. absorb는 선언 노드가 새 이력에 없어도
// 불일치를 먼저 알리고, 앞 노드를 먼저 흡수하지 않는다. **머지 세션 명령(open · delta · close)은 멈추지 않는다(이슈 #9).** 머지를
// 기록 저장소만으로 만들어 버전이 그대로이고, 미반영 확인은 「확인하지 못함」(history-mismatch)이며, 확정 영수증에 그것이 남는다.
func TestReplacedHistoryStopsTheCommands(t *testing.T) {
	led, st := absorbWorld(t)
	declPath := writeFile(t, "declaration.json", `{"scope":["app-01","web-01"],"nodes":[{"name":"app-01","ips":[]},{"name":"web-01","ips":[]}]}`)
	ingestHost(t, led, "a0", "web-01", "web-01.corp.example", 1700000100)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	state, ledger := filepath.Join(dir, ".pqcaton"), filepath.Join(dir, "judgments.jsonl")
	save := func(name string, sf review.Session) string {
		p := filepath.Join(dir, name)
		if err := review.Save(p, sf); err != nil {
			t.Fatal(err)
		}
		return p
	}
	signed := func() review.Session {
		b, _, err := sessionFromMerge(declPath, "local", "", "")
		if err != nil {
			t.Fatal(err)
		}
		sf := b.Session
		planned(&sf)
		return sf
	}
	done := save("done.json", signed())
	if err := closeSession(done, ledger, "local", filepath.Join(dir, "plan.json"), state, "", declPath, ""); err != nil {
		t.Fatal(err)
	}
	open := save("open.json", signed())

	// 새 이력: 1번은 다른 결과다. app-01은 2번으로, 기록에 없는 새 관측이다.
	swap := func(h *history.MemStore) {
		openAbsorbHistory = func(_, _ string) (absorbHistory, error) { return memHistory{h}, nil }
		openMergedHistory = openAbsorbHistory
	}
	fresh, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	ingestHost(t, fresh, "b0", "web-01", "web-01.corp.example", 1700000900)
	ingestHost(t, fresh, "b1", "app-01", "app-01.corp.example", 1700000900)
	swap(fresh)

	ctx := context.Background()
	before := files(t, dir)
	recs, err := st.Rows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	absorbNow := func() error { return absorb(&bytes.Buffer{}, declPath, nil, "local", "") }
	check := func(name string, run func() error, node string) {
		t.Helper()
		_, err := stdout(t, run)
		var m *merge.HistoryMismatchError
		if !errors.Is(err, merge.ErrHistoryMismatch) || !errors.As(err, &m) || m.Org != "local" || m.Seq != 1 || m.HistoryNode != node {
			t.Errorf("%s: want a mismatch, got %v", name, err)
			return
		}
		if s := err.Error(); !strings.Contains(s, "observation 1 is recorded for node web-01") || !strings.Contains(s, "of node "+node) ||
			strings.Contains(s, "rereview") {
			t.Errorf("%s: %s", name, s)
		}
		rows, err := st.Rows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(recs, rows) {
			t.Errorf("%s changed the record store", name)
		}
		if !reflect.DeepEqual(before, files(t, dir)) {
			t.Errorf("%s changed a file", name)
		}
	}
	check("absorb", absorbNow, "web-01")
	check("exclude-observation", func() error {
		return excludeObservation(&bytes.Buffer{}, excludeArgs{seq: "1", dry: true, orgName: "local"})
	}, "web-01")

	// 머지 세션 명령은 기록 저장소만으로 머지를 만들고 이 이력은 쓰지 않는다(이슈 #9). 미반영 확인만 「확인하지 못함」이다.
	in, err := loadMerged(declPath, "", "local", "")
	if err != nil {
		t.Fatal(err)
	}
	if c := in.report.UpstreamCheck(); c.Checked || c.Class() != "history-mismatch" || in.report.Merge.Version != sfOpen(t, open).Merge.Version {
		t.Fatalf("the merge on a replaced history: %+v, version %s", c, in.report.Merge.Version)
	}
	for _, run := range []struct {
		name string
		fn   func() error
	}{
		{"open", func() error { return openMerged([]string{declPath}, "", "local", "", "", false) }},
		{"delta", func() error { return deltaMerged([]string{ledger, declPath}, "", "local", "", "") }},
	} {
		if _, err := stdout(t, run.fn); err != nil {
			t.Errorf("%s: %v", run.name, err)
		}
	}
	if err := closeSession(open, ledger, "local", filepath.Join(dir, "plan2.json"), state, "", declPath, ""); err != nil {
		t.Fatalf("close on a replaced history: %v", err)
	}
	rc := receiptIn(t, state, sfOpen(t, open).SessionID)
	if rc.Merge == nil || rc.Merge.UpstreamChecked || rc.Merge.UpstreamNotChecked != "history-mismatch" {
		t.Fatalf("receipt %+v", rc.Merge)
	}
	if rows, err := st.Rows(ctx); err != nil || !reflect.DeepEqual(recs, rows) {
		t.Errorf("the merge session commands changed the record store: %v", err)
	}
	before = files(t, dir)

	// 선언한 노드가 하나도 없는 새 이력이면 「이어지는 노드가 없다」가 아니라 불일치다.
	gone, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	ingestHost(t, gone, "c0", "db-01", "db-01.corp.example", 1700000900)
	swap(gone)
	check("absorb without a declared node", absorbNow, "db-01")

	// 원래 이력으로 돌아오면 확인한다.
	swap(led)
	if in, err := loadMerged(declPath, "", "local", ""); err != nil || !in.report.UpstreamCheck().Checked {
		t.Errorf("back on the first history: %v", err)
	}
}

func sfOpen(t *testing.T, path string) review.Session {
	t.Helper()
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return sf
}

// receiptIn — 상태 디렉토리 state에서 세션 id의 확정 영수증.
func receiptIn(t *testing.T, state, sessionID string) *store.Receipt {
	t.Helper()
	st, err := store.Open(state, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rc, err := st.Finalized(store.Identity{Kind: "review", Org: "local", SessionID: sessionID})
	if err != nil || rc == nil {
		t.Fatalf("receipt %v %v", rc, err)
	}
	return rc
}
