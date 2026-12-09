// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// IC-RC4 — **발행할 판의 판별 표에는 미발행 줄이 없다.** 개발 중에는 맨 위의 `main(미발행)` · `main (unreleased)` 줄이 다음 판의
// 조합을 적지만, 발행할 때 그 줄이 남아 있으면 발행판의 판별 표가 아직 내지 않은 조합을 맨 위에 둔다. 두 판 어느 쪽에
// 남아 있어도 rc compat(release-check의 notes-and-versions 단계)이 막고, 판 줄로 바꾸면 통과한다. 표 본문에서 그 낱말을 설명하는 문장은 줄이 아니므로 막지 않는다.
func TestCompatTableHasNoUnreleasedRowAtRelease(t *testing.T) {
	head := "| pqcaton | Pinned pqcota | Ruleset | End-to-end | Conditions |\n|---|---|---|---|---|\n"
	released := "| v0.35.0 | v0.21.0 | `pqcota-enrich/v4` | v0.21.0 | ok |\n| v0.34.0 | v0.20.0 | `pqcota-enrich/v4` | v0.20.0 | ok |\n"
	for _, row := range []string{"| main (unreleased) | v0.21.0 | `pqcota-enrich/v4` | at release | next |\n",
		"| main(미발행) | v0.21.0 | `pqcota-enrich/v4` | 발행 때 | 다음 판 |\n"} {
		if err := checkCompatReleasable(head + row + released); err == nil {
			t.Errorf("an unreleased row passed: %q", row)
		}
	}
	prose := "When the top row is `main (unreleased)`, it is the next version.\n\n" + head + released
	if err := checkCompatReleasable(prose); err != nil {
		t.Errorf("a released table was refused: %v", err)
	}

	repo := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(repo, "docs", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("compatibility.md", head+released)
	write("compatibility.ko.md", head+"| main(미발행) | v0.21.0 | `pqcota-enrich/v4` | 발행 때 | 다음 판 |\n"+released)
	if err := checkCompatFiles(repo); err == nil || !strings.Contains(err.Error(), "compatibility.ko.md") {
		t.Errorf("an unreleased row left in the Korean table passed: %v", err)
	}
	write("compatibility.ko.md", head+released)
	if err := checkCompatFiles(repo); err != nil {
		t.Errorf("released tables were refused: %v", err)
	}
}
