// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// IC-MG77 — **명령 `new-round -merged`로 결과 폴더 세션을 확정한 뒤에도 머지 기반으로 넘겨 다시 확정한다(이슈 #6).** 실제 결과
// 폴더에서 연 세션을 원장까지 확정하고, 같은 결과를 이력에 적재한다. 흡수하기 전에는 거절하고 파일이 늘지 않는다. 흡수하면 새
// 회차가 열리고, 원장과 확정된 옛 세션의 바이트는 그대로다. 새 세션을 확정하기 전의 `delta -merged`는 새 회차를 먼저 확정하라고
// 안내하며 멈추고, 결론과 서명을 다시 채워 같은 원장에 확정하면 멈추지 않는다. 회차의 기록은 재검토해도 남는다. 결과 폴더와 함께
// 준 -merged, -decl이나 -o 없는 호출은 거절한다.
func TestNewRoundMergedCommand(t *testing.T) {
	led, _ := absorbWorld(t)
	dir := t.TempDir()
	results := filepath.Join(dir, "results")
	if err := os.Mkdir(results, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := protojson.Marshal(hostResult("web-01", "web-01.corp.example", 1700000100))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(results, "web-01.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ingestHost(t, led, "a0", "web-01", "web-01.corp.example", 1700000100) // 계획의 근거가 이력에 있어야 확정한다(이슈 #15)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	sf, _, err := session(declPath, "", "local", results, "")
	if err != nil || len(sf.Items) == 0 {
		t.Fatalf("the results-folder session: %+v %v", sf.Items, err)
	}
	planned(&sf)
	old := filepath.Join(dir, "session.json")
	if err := review.Save(old, sf); err != nil {
		t.Fatal(err)
	}
	ledger, state := filepath.Join(dir, "judgments.jsonl"), filepath.Join(dir, ".pqcaton")
	if err := closeSession(old, ledger, "local", filepath.Join(dir, "plan.json"), state, "", "", ""); err != nil {
		t.Fatal(err)
	}
	oldBytes, rows := read(t, old), read(t, ledger)

	out := filepath.Join(dir, "merged.json")
	run := func() error { return newRoundMerged(old, declPath, "", "", "local", "", out, "", state) }
	count := func() int { e, _ := os.ReadDir(dir); return len(e) }
	n := count()
	if err := run(); !errors.Is(err, review.ErrMergeRoundUnabsorbed) || !strings.Contains(err.Error(), "absorb") {
		t.Fatalf("an unabsorbed observation: %v", err)
	}
	if err := newRoundMerged(old, declPath, results, "", "local", "", out, "", state); !errors.Is(err, errMergedWith) {
		t.Errorf("-merged with -results: %v", err)
	}
	if newRoundMerged(old, "", "", "", "local", "", out, "", state) == nil || newRoundMerged(old, declPath, "", "", "local", "", "", "", state) == nil {
		t.Error("new-round -merged without -decl or -o did something")
	}
	if count() != n || read(t, old) != oldBytes {
		t.Fatal("a refused round wrote something")
	}

	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if read(t, old) != oldBytes || read(t, ledger) != rows {
		t.Error("the finalized session or the ledger changed")
	}
	next, err := review.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	if next.Merge == nil || next.Merge.BasisRule != review.BasisRuleMergeV1 || next.MergeChange == nil ||
		next.MergeChange.FromSessionID != sf.SessionID || next.MergeChange.MergeVersion != next.Merge.Version || next.Signature != "" {
		t.Fatalf("the new session: merge %+v, change %+v", next.Merge, next.MergeChange)
	}
	if it := next.Items[0]; it.Conclusion != "" || it.Plan || it.Previous == nil || !it.Previous.Plan {
		t.Errorf("current or reference values: %+v / %+v", it, it.Previous)
	}

	merged := func() error { return deltaMerged([]string{ledger, declPath}, "", "local", "", "") }
	if _, err := stdout(t, merged); !errors.Is(err, decision.ErrBasisRuleMismatch) || !strings.Contains(err.Error(), "finalize the new session") {
		t.Errorf("delta before the new session is finalized: %v", err)
	}
	if err := rereview(out, declPath, "", "", "local", "", "", state); err != nil {
		t.Fatal(err)
	}
	again, err := review.Load(out)
	if err != nil || again.MergeChange == nil || *again.MergeChange != *next.MergeChange {
		t.Fatalf("the round record after a rereview: %+v %v", again.MergeChange, err)
	}
	planned(&again)
	if err := review.Save(out, again); err != nil {
		t.Fatal(err)
	}
	if err := closeSession(out, ledger, "local", filepath.Join(dir, "plan2.json"), state, "", declPath, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(read(t, ledger), rows) {
		t.Error("the ledger rows of the old session changed")
	}
	got, err := stdout(t, merged)
	var need []decision.Judgment
	if err != nil || json.Unmarshal([]byte(got), &need) != nil || len(need) != 0 {
		t.Errorf("delta after the new session is finalized: %v\n%s", err, got)
	}
}
