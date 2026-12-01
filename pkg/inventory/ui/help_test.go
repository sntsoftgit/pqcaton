// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

// IC-U262 — **막힌 점검은 까닭과 바로 할 일 한 줄을 보이고, 긴 절차만 「해결 방법」에 접는다.** 서명 키가 빠진 점검 항목은
// 접힌 것을 걷어 내도 한 줄(「빠진 수집기 ID의 서명 키를 옆에 적힌 폴더에 두십시오」)이 남고, 긴 절차(umask 077)는 「해결 방법」
// 안에 있다. 「해결 방법」은 전체 펼치기의 대상이 아니다(data-help가 없다). 이미 한 줄인 항목(Ansible 없음)은 접지 않는다.
func TestBlockedCheckShowsOneLineAndFoldsTheProcedure(t *testing.T) {
	v := ui.ObserveView{Page: ui.Page{Lang: ui.KO}, Remote: true, Run: ui.ObserveRun{Writable: true, Checks: []ui.RunCheck{
		{Item: ui.RunCollectorKeys, Blocking: true},
		{Item: ui.RunAnsible, Blocking: true},
	}}}
	var b strings.Builder
	if err := ui.RenderObserve(&b, v); err != nil {
		t.Fatal(err)
	}
	page := b.String()
	details := regexp.MustCompile(`(?s)<details[^>]*>.*?</details>`)
	item := func(it ui.RunItem) string {
		got := regexp.MustCompile(`(?s)<li data-check="` + string(it) + `".*?</li>`).FindString(page)
		if got == "" {
			t.Fatalf("01 has no %s check", it)
		}
		return got
	}
	keys := item(ui.RunCollectorKeys)
	closed := details.ReplaceAllString(keys, "")
	if !strings.Contains(closed, "빠진 수집기 ID의 서명 키를 옆에 적힌 폴더에 두십시오") || strings.Contains(closed, "umask 077") {
		t.Errorf("the blocked check does not keep one line outside and the procedure inside:\n%s", keys)
	}
	fix := regexp.MustCompile(`(?s)<details class="tip fix" data-fix>.*?</details>`).FindString(keys)
	if !strings.Contains(fix, "해결 방법") || !strings.Contains(fix, "umask 077") {
		t.Errorf("the procedure is not under the fix block:\n%s", keys)
	}
	if strings.Contains(fix, "data-help") {
		t.Error("the fix block would be opened by the open-all button")
	}
	if ansible := item(ui.RunAnsible); strings.Contains(ansible, "<details") || !strings.Contains(ansible, "Ansible을 설치하십시오") {
		t.Errorf("a check whose advice is already one line is folded, or lost its advice:\n%s", ansible)
	}
}
