// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// IC-MG114 — **pqcaton-decide restore-history는 잃은 pqcota 이력을 기록 저장소의 보존 자료로 다시 채운다(이슈 #9 요구 6).** 흡수한
// 뒤 이력을 빈 이력으로 바꾼다. -dry-run은 복원할 관측을 적고 이력에도 기록 저장소에도 쓰지 않는다. 실제로 돌리면 복원하고 확인을
// 통과했다고 적는다. 다시 돌리면 이미 복원했다고 적는다. 복원한 이력으로 연 머지 세션은 원래 이력으로 연 것과 머지 버전 · 근거의
// 스냅샷 지문이 같고, 미반영 확인을 마친다.
func TestRestoreHistoryCommand(t *testing.T) {
	led, st := absorbWorld(t)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	ingestHost(t, led, "a0", "web-01", "web-01.corp.example", 1700000100)
	ingestHost(t, led, "a1", "web-01", "web-01.corp.example", 1700000200)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	was, _, err := sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}

	fresh, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	openAbsorbHistory = func(_, _ string) (absorbHistory, error) { return memHistory{fresh}, nil }
	openMergedHistory = openAbsorbHistory

	var out bytes.Buffer
	if err := restoreHistory(&out, "local", "", "", false, true); err != nil {
		t.Fatal(err)
	}
	if n, _ := fresh.Nodes(); len(n) != 0 || !strings.Contains(out.String(), "would restore web-01 observation 1") ||
		!strings.Contains(out.String(), "nothing was written") {
		t.Fatalf("dry run wrote or said: %v\n%s", n, out.String())
	}
	if r, _ := st.Rows(context.Background()); len(r.Epochs) != 0 {
		t.Fatalf("dry run recorded an epoch: %+v", r.Epochs)
	}

	out.Reset()
	if err := restoreHistory(&out, "local", "", "", false, false); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "2 restored, 0 left out") || !strings.Contains(out.String(), "verified:") {
		t.Fatalf("restore said:\n%s", out.String())
	}
	out.Reset()
	if err := restoreHistory(&out, "local", "", "", false, false); err != nil || !strings.Contains(out.String(), "already restored web-01 observation 2") {
		t.Fatalf("again: %v\n%s", err, out.String())
	}

	now, in, err := sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !in.report.UpstreamCheck().Checked || now.Session.Merge.Version != was.Session.Merge.Version ||
		now.Session.Items[0].Sources[0].SnapshotDigest != was.Session.Items[0].Sources[0].SnapshotDigest {
		t.Fatalf("the merge on the restored history: %+v, version %s vs %s", in.report.UpstreamCheck(), now.Session.Merge.Version, was.Session.Merge.Version)
	}
}
