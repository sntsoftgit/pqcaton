// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// journeys — 여정의 두 판과, 시험이 읽는 절의 제목.
var journeys = []struct{ file, trial, closing string }{
	{"journey.md", "## Running it once with commands", "#### Closing the old records"},
	{"journey.ko.md", "## 명령으로 한 바퀴", "#### 옛 기록 닫기"},
}

// section — 제목 줄부터 다음 제목 줄 앞까지.
func section(t *testing.T, file, title string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../../../docs", file))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "\n"+title+"\n")
	if !ok {
		t.Fatalf("%s has no section %q", file, title)
	}
	if i := regexp.MustCompile(`(?m)^#{2,4} `).FindStringIndex(rest); i != nil {
		rest = rest[:i[0]]
	}
	return rest
}

// IC-W64 — **여정의 「명령으로 한 바퀴」는 적힌 그대로 끝까지 돈다.** 두 판의 명령 블록을 이어 셸로 실행한다. 확정한 계획과 acme의 판정 원장이
// 남고 delta까지 성공한다.
func TestJourneyTrialRunsAsWritten(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the trial scans this machine through /proc, which only Linux has")
	}
	bin := filepath.Join(t.TempDir(), "pqcaton-decide")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	for _, j := range journeys {
		t.Run(j.file, func(t *testing.T) {
			var script strings.Builder
			for _, m := range regexp.MustCompile("(?ms)^```bash\n(.*?)^```").FindAllStringSubmatch(section(t, j.file, j.trial), -1) {
				script.WriteString(m[1])
			}
			for _, w := range []string{" open ", " close ", " delta "} {
				if !strings.Contains(script.String(), "pqcaton-decide"+w) {
					t.Fatalf("the trial has no%scommand:\n%s", w, script.String())
				}
			}
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(bin, filepath.Join(dir, "bin", "pqcaton-decide")); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-eu", "-c", script.String())
			cmd.Dir = dir
			cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool {
				return strings.HasPrefix(e, "PQCATON_") || strings.HasPrefix(e, "PQCOTA_")
			})
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("the trial failed: %v\n%s", err, out)
			}
			if !strings.Contains(read(t, filepath.Join(dir, "judgments.jsonl")), `"org":"acme"`) || read(t, filepath.Join(dir, "plan.json")) == "" {
				t.Fatal("the trial left no plan or no judgments of acme")
			}
		})
	}
}

// IC-MG187 — **옛 기록을 닫는 SQL은 머지 표를 하나도 빠뜨리지 않는다.** 두 판의 REVOKE와 행 수 확인이 다루는 표가 이 판의 머지 표와 같다. 표를
// 더하고 안내를 고치지 않으면 닫은 저장소에 계속 쓸 수 있다.
func TestClosingOldRecordsNamesEveryMergeTable(t *testing.T) {
	name := regexp.MustCompile(`pqcaton_\w+`)
	for _, j := range journeys {
		text := section(t, j.file, j.closing)
		var revoked, counted []string
		for _, m := range regexp.MustCompile(`REVOKE INSERT ON ([^;]*?) FROM`).FindAllStringSubmatch(text, -1) {
			revoked = append(revoked, name.FindAllString(m[1], -1)...)
		}
		for _, m := range regexp.MustCompile(`count\(\*\) FROM (\w+)`).FindAllStringSubmatch(text, -1) {
			counted = append(counted, name.FindAllString(m[1], -1)...)
		}
		slices.Sort(revoked)
		slices.Sort(counted)
		if want := merge.TableNames(); !slices.Equal(revoked, want) || !slices.Equal(counted, want) {
			t.Errorf("%s\nREVOKE %v\ncount  %v\nwant   %v", j.file, revoked, counted, want)
		}
	}
}
