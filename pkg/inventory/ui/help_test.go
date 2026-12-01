// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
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

// IC-U270 — **검색 조건은 자산 표와 엣지 표만 좁히고, 위쪽의 지표와 「주의가 필요한 항목」은 인벤토리 전체를 센다.** 정책이 뺀
// 자산 넷 가운데 셋이 재검토 대상일 때, 검색어 하나 · 상태까지 건 조건 · 결과가 0건인 조건 · 조건 없음의 네 경우 모두 지표의
// 재검토 수와 주의 카드의 수가 같고 「인벤토리 전체 기준」이 한 번 적힌다. 표의 결과 수만 조건을 따른다. 주의 카드의 「고치러
// 가기」는 그 구역(안 보고 있는 것)을 가리키고 그 구역은 조건과 무관하게 넷을 다 보인다.
func TestInventorySearchNarrowsOnlyTheTables(t *testing.T) {
	ex := []scope.Excluded{
		{Node: "web", Runtime: "openssl", Asset: "libssl", StillObserved: true},
		{Node: "web", Runtime: "openssl", Asset: "libcrypto", StillObserved: true},
		{Node: "db", Runtime: "jca", Asset: "provider"},
		{Node: "db", Runtime: "openssl", Asset: "libssl"},
	}
	var need []scope.ReviewItem
	for _, e := range ex[:3] {
		need = append(need, scope.ReviewItem{Excluded: e, Reason: "never_judged"})
	}
	for _, c := range []struct {
		name   string
		f      ui.Filter
		assets int
	}{
		{"no filter", ui.Filter{}, 3},
		{"words", ui.Filter{Q: "libssl"}, -1},
		{"words and a state", ui.Filter{Q: "libssl", State: "CONFIRMED"}, -1},
		{"nothing matches", ui.Filter{Q: "no-such-thing"}, 0},
	} {
		for _, l := range []ui.Lang{ui.KO, ui.EN} {
			v := ui.NewInventoryView(surveyResult(false), c.f, ui.Page{Title: "t", Lang: l}).WithUnseen(ex, need)
			if s := v.Summary(); s.Unseen != 3 || s.Assets != 3 || len(v.Unseen) != 4 {
				t.Errorf("%s: the summary follows the search: %+v, %d rows of exclusions", c.name, s, len(v.Unseen))
			}
			if c.assets >= 0 && len(v.Assets) != c.assets {
				t.Errorf("%s: the asset table has %d rows, want %d", c.name, len(v.Assets), c.assets)
			}
			var b strings.Builder
			if err := ui.RenderInventory(&b, v); err != nil {
				t.Fatal(err)
			}
			page := b.String()
			for _, want := range []string{`data-attention-card="unseen" data-attention-count="3"`, `data-attention="unseen" href="#inventory-unseen"`, `<fieldset id="inventory-unseen">`} {
				if !strings.Contains(page, want) {
					t.Errorf("%s (%s): the page lacks %s", c.name, l, want)
				}
			}
			if n := strings.Count(page, "data-inventory-basis"); n != 1 {
				t.Errorf("%s (%s): the basis of the numbers is written %d times, want once", c.name, l, n)
			}
			if strings.Contains(page, "지금 걸리는 것이 없습니다") || strings.Contains(page, "Nothing is flagged right now") {
				t.Errorf("%s (%s): the page says nothing is flagged although three exclusions need a look", c.name, l)
			}
		}
	}
}

// IC-U271 — **이력의 앱별 통신 화면도 설명을 접어 둔다.** 화면 제목과 상자 셋(출처 · 노드별 요약 · 그림)의 도움말은 처음에 닫혀
// 있고 이름이 전달되며, 읽는 법 · 기록 수의 뜻 · 라이브러리 표의 뜻 · 그림의 범위는 도움말 안에만 있다. 접힌 것을 걷어 낸
// 화면에 조회한 조직, 노드별 비교 결과, 등록된 엔드포인트의 수, 노드 · 기록 · 잇지 못한 상대의 수, 노드 고르기, DOT 내려받기가
// 남아 있다. 전체 펼치기 단추가 hidden으로 그려진다. 노드 고르기 양식은 요약 구역의 자리로 돌아온다(고른 노드의 요약이 바로 보인다).
func TestHistoryTopologyHelpIsFolded(t *testing.T) {
	details := regexp.MustCompile(`(?s)<details[^>]*>.*?</details>`)
	for _, c := range []struct {
		lang                          ui.Lang
		title, source, read, lib, org string
	}{
		{ui.KO, `aria-label="이력에서 앱별 통신 보기 도움말"`, `aria-label="출처 도움말"`, "시각으로는 판단하지 않습니다.", "그 연결이 이 라이브러리를 썼다는 근거가 아닙니다.", "조회한 조직(판정 조직)"},
		{ui.EN, `aria-label="Help: App connections from the history"`, `aria-label="Help: Source"`, "never by the time.", "That is not evidence that the connection used them.", "Organization queried"},
	} {
		v := ui.NewHistTopoView(histTopology(), "demo-corp", nil, "", ui.Page{Title: "x", Lang: c.lang})
		page := renderHist(t, v)
		for _, want := range []string{c.title, c.source, `data-help-all hidden`, c.read, c.lib} {
			if !strings.Contains(page, want) {
				t.Errorf("%s: the page lacks %s", c.lang, want)
			}
		}
		if strings.Contains(page, "data-help open") {
			t.Errorf("%s: a help block is drawn open", c.lang)
		}
		if n := strings.Count(page, c.lib); n != 1 {
			t.Errorf("%s: the note on the library table is written %d times, want once", c.lang, n)
		}
		closed := details.ReplaceAllString(page, "")
		for _, gone := range []string{c.read, c.lib} {
			if strings.Contains(closed, gone) {
				t.Errorf("%s: an explanation is shown outside the help: %s", c.lang, gone)
			}
		}
		for _, want := range []string{c.org, `data-hist-org`, `data-compare=`, `data-hist-endpoints="2"`, `data-hist-counts`, `id="hist-node"`, `data-hist-dot`, `data-hist-summary="pay-db"`,
			`data-hist-box="summary" id="hist-summary"`, `action="/survey/history#hist-summary"`} {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, the page lacks %s", c.lang, want)
			}
		}
	}
}
