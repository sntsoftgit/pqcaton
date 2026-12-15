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

// IC-MG91 — **이력이 교체되면 명령은 저장소 불일치로 멈추고 파일 · 원장 · 기록 저장소를 바꾸지 않는다(이슈 #8).** 머지 세션 하나를
// 원장까지 확정하고 둘째 세션을 서명까지 채워 둔 뒤, 같은 조직의 새 이력(번호가 다시 1부터)으로 바꾼다. open · rereview · close ·
// new-round · delta(모두 -merged)와 absorb · exclude-observation이 같은 종류의 오류로 번호와 노드를 알린다. close는 재검토하라고
// 안내하지 않는다: 재검토로 풀리지 않는다. absorb는 선언 노드가 새 이력에 없어도 불일치를 먼저 알리고, 앞 노드를 먼저 흡수하지 않는다.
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
	// 결과 폴더로 연 세션과 같은 꼴: 머지 기록이 없다.
	folder := signed()
	folder.Merge = nil
	old := save("folder.json", folder)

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
	check("open", func() error { return openMerged([]string{declPath}, "", "local", "", "", false) }, "web-01")
	check("rereview", func() error { return rereview(open, declPath, "", "local", "", "", state) }, "web-01")
	check("close", func() error {
		return closeSession(open, ledger, "local", filepath.Join(dir, "plan2.json"), state, "", declPath, "")
	}, "web-01")
	check("new-round", func() error {
		return newRoundMerged(old, declPath, "", "", "local", "", filepath.Join(dir, "next.json"), "", state)
	}, "web-01")
	check("delta", func() error { return deltaMerged([]string{ledger, declPath}, "", "local", "", "") }, "web-01")
	check("absorb", absorbNow, "web-01")
	check("exclude-observation", func() error {
		return excludeObservation(&bytes.Buffer{}, excludeArgs{seq: "1", dry: true, orgName: "local"})
	}, "web-01")

	// 선언한 노드가 하나도 없는 새 이력이면 「이어지는 노드가 없다」가 아니라 불일치다.
	gone, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	ingestHost(t, gone, "c0", "db-01", "db-01.corp.example", 1700000900)
	swap(gone)
	check("absorb without a declared node", absorbNow, "db-01")

	// 원래 이력으로 돌아오면 전과 같다.
	swap(led)
	if err := closeSession(open, ledger, "local", filepath.Join(dir, "plan2.json"), state, "", declPath, ""); err != nil {
		t.Errorf("back on the first history: %v", err)
	}
}
