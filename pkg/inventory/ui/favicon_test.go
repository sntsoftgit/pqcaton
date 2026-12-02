// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// IC-UI79 — **화면의 파비콘은 화면이 고정한 공개 코어 판의 파비콘과 바이트까지 같다.** 공개 코어의 그림 생성기
// (tools/brandgen)는 docs/images/favicon.svg만 만든다. 화면 쪽 사본은 go.mod가 고정한 공개 코어 모듈에서 그 파일을
// 찾아 맞댄다. 옆에 체크아웃된 리포나 다른 판을 읽으면 분리한 뒤에도 틀린 판으로 통과할 수 있다.
func TestFaviconMatchesThePinnedCore(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}\t{{.Version}}", "github.com/sntsoftgit/pqcaton").Output()
	if err != nil {
		t.Fatalf("the pinned core module: %v", err)
	}
	dir, ver, _ := strings.Cut(strings.TrimSpace(string(out)), "\t")
	if dir == "" {
		t.Fatalf("go list gave no folder for the core module: %q", out)
	}
	want, err := os.ReadFile(filepath.Join(dir, "docs", "images", "favicon.svg"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("static", "favicon.svg"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("static/favicon.svg differs from docs/images/favicon.svg of the core %s (%s)", ver, dir)
	}
	t.Logf("compared with the core %s at %s", ver, dir)
}
