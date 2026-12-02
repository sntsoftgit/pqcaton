// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui_test

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// IC-X11 — 이 리포가 실제로 싣고 있는 htmx가 목록에 있고, 값이 그 옆 LICENSE 원문과
// 맞는지 잰다. **파일을 갈아 끼우면서 목록을 안 고치는 날**을 여기서 잡는다.
//
// htmx는 화면이 싣는 것이라 화면 패키지가 잰다. 라이선스 관문의 엔진(tools/checklicenses)은
// 공개 코어에 있고, 목록(licenses.txt)은 리포마다 둔다.
func TestVendoredHTMXIsRecorded(t *testing.T) {
	const p = "pkg/inventory/ui/static/htmx.min.js"
	f, err := os.Open("../../../licenses.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fs := strings.Fields(sc.Text()); len(fs) == 2 && fs[0] == p {
			got = fs[1]
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if got != "0BSD" {
		t.Fatalf("licenses.txt 의 %s = %q — LICENSE.htmx 는 Zero-Clause BSD 다", p, got)
	}
	lic, err := os.ReadFile("static/LICENSE.htmx")
	if err != nil {
		t.Fatalf("근거가 될 LICENSE 원문이 없다: %v", err)
	}
	if !strings.Contains(string(lic), "Zero-Clause BSD") {
		t.Fatal("LICENSE.htmx 가 Zero-Clause BSD 가 아니다 — licenses.txt 값을 다시 볼 것")
	}
}
