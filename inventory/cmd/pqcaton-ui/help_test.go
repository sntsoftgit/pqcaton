// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

var (
	helpOpenTag   = regexp.MustCompile(`<details[^>]*data-help[^>]*>`)
	helpBodies    = regexp.MustCompile(`(?s)<details class="help" data-help>.*?</details>`)
	detailsBlocks = regexp.MustCompile(`(?s)<details[^>]*>.*?</details>`)
)

// IC-U261 — **01 관측의 개념 설명은 접혀 있고, 제목 · 지금 상태 · 다음 동작은 접힌 채로 보인다.** 구역 제목 옆의 도움말은
// details라 스크립트 없이 열리고, 처음에는 모두 닫혀 있으며, 화면 낭독기에 「대상 노드 도움말」처럼 구역 이름까지 전한다
// (앞 번호는 뺀다). 구역 설명과 저장되는 파일의 이야기는 도움말 안에만 있다. 도움말을 모두 걷어 낸 화면에 대상 노드 수, 관측할
// 노드 수, 노드 표(줄마다 노드 ID와 상태, 접속 정보의 칸)와 저장 단추, 「노드 추가 · 이름 변경 · 기대 상태 편집」이 남아 있다.
// 상단의 「이 화면 도움말 펼치기」는 hidden으로 그려진다(스크립트가 돌 때만 보인다).
func TestObserveHelpIsFoldedAndNamed(t *testing.T) {
	s, _ := fullServer(t)
	for _, c := range []struct{ lang, nodes, run, lede, toggle, edit string }{
		{"ko", `aria-label="대상 노드 도움말"`, `aria-label="관측 실행 도움말"`, "작업 폴더의 hosts.csv에 저장합니다", "이 화면 도움말 펼치기", "노드 추가 · 이름 변경 · 기대 상태 편집"},
		{"en", `aria-label="Help: Target nodes"`, `aria-label="Help: Run the observation"`, "This is saved to hosts.csv in the workspace", "Show this screen&#39;s help", "Add a node · rename · edit the expected state"},
	} {
		body := get(t, s, ui.ScreenObserve+"?lang="+c.lang).Body.String()
		for _, want := range []string{c.nodes, c.run, `data-help-all hidden`, c.toggle, c.lede} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: 01 lacks %s", c.lang, want)
			}
		}
		tags := helpOpenTag.FindAllString(body, -1)
		if len(tags) < 3 {
			t.Errorf("%s: 01 has %d help blocks, want the sections' help", c.lang, len(tags))
		}
		for _, tag := range tags {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.lang, tag)
			}
		}
		// 접힌 것을 모두 걷어 낸 화면: 설명은 없고 상태와 동작은 있다.
		closed := detailsBlocks.ReplaceAllString(body, "")
		if strings.Contains(closed, c.lede) {
			t.Errorf("%s: the section explanation is shown outside the help", c.lang)
		}
		for _, want := range []string{"data-decl-counts", "data-decl-edit", c.edit, `class="metric`, `action="` + ui.HostsSavePath + `"`, `data-target-node=`, `data-target-text`} {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, 01 lacks %s", c.lang, want)
			}
		}
	}
}

// IC-U273 — **01의 노드는 한 표에 한 번 나온다.** 줄 하나가 노드 하나이고, 노드 ID 바로 옆에 짧은 상태(준비됨 · 접속 정보 미입력 ·
// 관측됨 · 관측 실패)가, 그 뒤에 접속 정보의 칸이 온다. 칸의 이름은 「표시 이름」 · 「접속 IP」다. 「대상 노드의 접속 준비」라는
// 둘째 표는 없다.
func TestObserveShowsEachNodeOnce(t *testing.T) {
	s, _ := fullServer(t)
	body := get(t, s, ui.ScreenObserve+"?lang=ko").Body.String()
	head := regexp.MustCompile(`(?s)<thead role="rowgroup">.*?</thead>`).FindString(body)
	var cols []string
	for _, m := range regexp.MustCompile(`<th[^>]*>([^<]*)</th>`).FindAllStringSubmatch(head, -1) {
		cols = append(cols, m[1])
	}
	if got := strings.Join(cols, "|"); !strings.HasPrefix(got, "노드 ID|상태|표시 이름|접속 IP|") {
		t.Errorf("the columns of the node table = %s", got)
	}
	if strings.Contains(body, `data-targets="rows"`) || strings.Contains(body, "대상 노드의 접속 준비</h3>") {
		t.Error("01 still has a second table of the same nodes")
	}
	rows := regexp.MustCompile(`(?s)<tr role="row" data-target-node="([^"]+)" data-target-state="([^"]*)"[^>]*>.*?</tr>`).FindAllStringSubmatch(body, -1)
	if len(rows) == 0 {
		t.Fatal("the node table has no rows")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if seen[r[1]] {
			t.Errorf("the node %s is drawn twice", r[1])
		}
		seen[r[1]] = true
		id := strings.Index(r[0], `data-host-node=`)
		state := strings.Index(r[0], `data-target-text`)
		ip := strings.Index(r[0], `name="host.ip.`)
		if id < 0 || state < id || ip < state {
			t.Errorf("the row of %s is not the node ID, then the state, then the access fields", r[1])
		}
		if strings.Contains(r[0], "지금 결과는") || strings.Contains(r[0], "KST") {
			t.Errorf("the row of %s repeats the time of the results", r[1])
		}
	}
}

// IC-U263 — **02 대조의 설명은 접혀 있고, 수 · 상태 · 판정 큐로 가는 길은 접힌 채로 보인다.** 화면 제목과 상자 넷(관측 · 암호
// 자산 · 통신 엣지 · 토폴로지)의 도움말은 처음에 모두 닫혀 있고 이름이 전달된다(「암호 자산 도움말」). 상태 낱말의 뜻과 수를
// 세는 방식은 도움말 안에만 있다. 접힌 것을 걷어 낸 화면에 세 상태의 수, 자산 표의 행별 상태, 상단의 전체 펼치기 단추(hidden)가
// 남아 있다.
func TestSurveyHelpIsFoldedAndNamed(t *testing.T) {
	s := everyScreen(t)
	for _, c := range []struct{ lang, page, assets, states string }{
		{"ko", `aria-label="대조 도움말"`, `aria-label="암호 자산 도움말"`, "선언했고 관측된 것"},
		{"en", `aria-label="Help: Reconciliation"`, `aria-label="Help: Crypto assets"`, "is declared and observed"},
	} {
		body := get(t, s, ui.ScreenSurvey+"?lang="+c.lang).Body.String()
		for _, want := range []string{c.page, c.assets, `data-help-all hidden`, c.states, `data-survey-box="edges"`, `data-survey-box="topology"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: 02 lacks %s", c.lang, want)
			}
		}
		// 화면의 제목은 「02 · 대조」 하나이고, 화면을 설명하는 제목 문장은 없다.
		if !strings.Contains(body, `<h2 class="eyebrow">`) || strings.Contains(body, "선언과 관측을 대조한 결과입니다") || strings.Contains(body, "The declaration reconciled with the observation") {
			t.Errorf("%s: the title of 02 is not the screen name alone", c.lang)
		}
		tags := helpOpenTag.FindAllString(body, -1)
		if len(tags) < 6 {
			t.Errorf("%s: 02 has %d help blocks, want the title, the detail heading and the four boxes", c.lang, len(tags))
		}
		for _, tag := range tags {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.lang, tag)
			}
		}
		closed := detailsBlocks.ReplaceAllString(body, "")
		if strings.Contains(closed, c.states) {
			t.Errorf("%s: the meaning of the states is shown outside the help", c.lang)
		}
		for _, want := range []string{`class="metrics"`, "UNDECLARED", "UNOBSERVED", "CONFIRMED", `data-survey-box="assets"`, `data-survey-dot`} {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, 02 lacks %s", c.lang, want)
			}
		}
	}
}

// IC-U264 — **03 판정의 설명은 접혀 있고, 결론을 적고 저장 · 확정하는 자리는 접힌 채로 보인다.** 화면 제목과 「정책별 결론과 확정」의
// 도움말은 처음에 닫혀 있고 이름이 전달된다. 큐를 읽는 법과 확정 조건의 설명은 도움말 안에만 있다. 접힌 것을 걷어 낸 화면에
// 남은 것을 알리는 상자, 승인자 · 서명 칸, 「저장만」과 「확정하고 계획 내보내기」가 남아 있다.
func TestReviewHelpIsFoldedAndNamed(t *testing.T) {
	s := everyScreen(t)
	for _, c := range []struct{ lang, page, edit, lede string }{
		{"ko", `aria-label="판정(리뷰 큐) 도움말"`, `aria-label="정책별 결론과 확정 도움말"`, "확정은 모든 필수 결론과 승인 서명이 채워진 뒤에만 가능합니다."},
		{"en", `aria-label="Help: Judgment (review queue)"`, `aria-label="Help: Conclusions and finalization"`, "Finalizing is possible only after every required conclusion"},
	} {
		body := get(t, s, ui.ScreenReview+"?lang="+c.lang).Body.String()
		for _, want := range []string{c.page, c.edit, `data-help-all hidden`, c.lede} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: 03 lacks %s", c.lang, want)
			}
		}
		for _, tag := range helpOpenTag.FindAllString(body, -1) {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.lang, tag)
			}
		}
		closed := detailsBlocks.ReplaceAllString(body, "")
		if strings.Contains(closed, c.lede) {
			t.Errorf("%s: the explanation is shown outside the help", c.lang)
		}
		for _, want := range []string{`class="next`, `class="metrics"`, `name="reviewer"`, `name="signature"`, `formaction="/save"`, `formaction="/finalize/confirm"`} {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, 03 lacks %s", c.lang, want)
			}
		}
	}
}

// IC-U265 — **04 프로비저닝의 설명은 접혀 있고, 무엇을 승인하는지와 지금 할 수 있는 일은 접힌 채로 보인다.** 화면 제목과
// 「승인 서명」의 도움말은 처음에 닫혀 있고 이름이 전달된다. 서명 · 원본 계획의 관계와 단일 키의 설명은 도움말 안에만 있다.
// 접힌 것을 걷어 낸 화면에 승인할 계획의 조치 표(노드 · 조치 종류 · 목표 알고리즘 · 수준), 계획 파일의 상태, 승인 키의 점검 줄,
// 「플레이북 생성」 구역이 남아 있다.
func TestApproveHelpIsFoldedAndNamed(t *testing.T) {
	s := everyScreen(t)
	for _, c := range []struct{ lang, page, sign, lede, key string }{
		{"ko", `aria-label="프로비저닝 도움말"`, `aria-label="승인 서명 도움말"`, "원본 계획(plan.json)은 그대로입니다.", "단일 키 · 단일 승인자"},
		{"en", `aria-label="Help: Provisioning"`, `aria-label="Help: Approval signature"`, "which stays as it is.", "single key, single approver"},
	} {
		body := get(t, s, ui.ScreenApprove+"?lang="+c.lang).Body.String()
		for _, want := range []string{c.page, c.sign, `data-help-all hidden`, c.lede, c.key} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: 04 lacks %s", c.lang, want)
			}
		}
		for _, tag := range helpOpenTag.FindAllString(body, -1) {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.lang, tag)
			}
		}
		closed := detailsBlocks.ReplaceAllString(body, "")
		for _, gone := range []string{c.lede, c.key} {
			if strings.Contains(closed, gone) {
				t.Errorf("%s: an explanation is shown outside the help: %s", c.lang, gone)
			}
		}
		for _, want := range []string{`data-plan-file="plan"`, "ML-KEM (FIPS 203)", `id="approve-sign"`, `id="approve-generate"`, `class="checks"`} {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, 04 lacks %s", c.lang, want)
			}
		}
	}
}

// IC-U266 — **01에서 여는 두 화면(대상 노드와 기대 상태 · 자산 스코프)도 설명을 접어 둔다.** 화면 제목과 고치는 자리의 도움말은
// 처음에 닫혀 있고 이름이 전달되며, 양식 안의 「도움말」도 무엇의 도움말인지 전한다. 화면을 설명하는 문장은 도움말 안에만 있다.
// 접힌 것을 걷어 낸 화면에 지표, 적는 칸, 저장 단추가 남아 있고, 상단의 전체 펼치기 단추가 hidden으로 그려진다.
func TestDeclAndScopeHelpIsFolded(t *testing.T) {
	s := everyScreen(t)
	for _, c := range []struct {
		screen, title, edit, lede string
		stay                      []string
	}{
		{ui.ScreenDecl, `aria-label="대상 노드와 기대 상태 도움말"`, `aria-label="선언 고치기 도움말"`, "대조 전에 이름을 맞추면",
			[]string{`class="metrics"`, `action="/decl/save"`, `name="org"`}},
		{ui.ScreenScope, `aria-label="암호 자산 스코프 도움말"`, `aria-label="규칙과 판정 도움말"`, "규칙 원본은 계층별 CSV에 남고",
			[]string{`class="metrics"`, `name="reviewer"`, `name="signature"`}},
	} {
		body := get(t, s, c.screen+"?lang=ko").Body.String()
		for _, want := range []string{c.title, c.edit, `data-help-all hidden`, c.lede} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %s", c.screen, want)
			}
		}
		for _, tag := range helpOpenTag.FindAllString(body, -1) {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.screen, tag)
			}
		}
		if strings.Contains(body, `<details class="tip" data-help><summary>`) && c.screen == ui.ScreenDecl {
			t.Errorf("%s: a help inside the form does not say what it is the help of", c.screen)
		}
		closed := detailsBlocks.ReplaceAllString(body, "")
		if strings.Contains(closed, c.lede) {
			t.Errorf("%s: the explanation is shown outside the help", c.screen)
		}
		for _, want := range c.stay {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, the page lacks %s", c.screen, want)
			}
		}
	}
}

// IC-U267 — **인벤토리 · 판정 이력과 설정 화면도 설명을 접어 둔다.** 화면 제목의 도움말은 처음에 닫혀 있고 이름이 전달되며,
// 화면을 설명하는 문장은 도움말 안에만 있다. 접힌 것을 걷어 낸 인벤토리에 지표와 검색 양식이, 설정에 값 · 상태 · 바꾸는 법의
// 표가 남아 있다. 두 화면의 상단에 전체 펼치기 단추가 hidden으로 그려진다.
func TestInventoryAndSettingsHelpIsFolded(t *testing.T) {
	s := everyScreen(t)
	for _, c := range []struct {
		screen, title, lede string
		stay                []string
	}{
		{ui.ScreenInventory, `aria-label="인벤토리·판정 이력 도움말"`, "이 화면은 단계가 아니라 언제든 근거를 확인하는 자리입니다.",
			[]string{`class="metrics"`, `action="` + ui.ScreenInventory + `"`}},
		{ui.ScreenSettings, `aria-label="설정 도움말"`, "화면을 띄울 때 정해진 값과 그 상태입니다.",
			[]string{`class="settings"`, `data-setting=`}},
	} {
		body := get(t, s, c.screen+"?lang=ko").Body.String()
		for _, want := range []string{c.title, `data-help-all hidden`, c.lede} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %s", c.screen, want)
			}
		}
		for _, tag := range helpOpenTag.FindAllString(body, -1) {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.screen, tag)
			}
		}
		closed := detailsBlocks.ReplaceAllString(body, "")
		if strings.Contains(closed, c.lede) {
			t.Errorf("%s: the explanation is shown outside the help", c.screen)
		}
		for _, want := range c.stay {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, the page lacks %s", c.screen, want)
			}
		}
	}
}

// IC-U268 — **자산의 「이력」은 그 자산의 판정 이력 구역으로 간다.** 링크의 주소가 이력 구역의 자리를 가리키고, 그 주소로 연
// 화면에 그 자리가 있으며 구역의 제목이 어느 자산인지 적는다. 판정이 없는 자산이면 없다는 안내가 접힌 것 밖에 보인다.
func TestAssetHistoryLinkGoesToTheHistory(t *testing.T) {
	s := everyScreen(t)
	body := get(t, s, ui.ScreenInventory+"?lang=ko").Body.String()
	href := regexp.MustCompile(`href="(/inventory\?[^"]*subject=[^"#]*#inventory-history)"`).FindStringSubmatch(body)
	if href == nil {
		t.Fatal("no asset row links to the history section")
	}
	page := get(t, s, strings.ReplaceAll(strings.SplitN(href[1], "#", 2)[0], "&amp;", "&")).Body.String()
	section := regexp.MustCompile(`(?s)<fieldset id="inventory-history" data-history-subject="([^"]+)">.*?</fieldset>`).FindStringSubmatch(page)
	if section == nil {
		t.Fatal("the page opened by the link has no history section at that place")
	}
	closed := detailsBlocks.ReplaceAllString(section[0], "")
	if !strings.Contains(closed, "<legend>판정 이력") || !strings.Contains(closed, section[1]) {
		t.Errorf("the history section does not name its asset: %s", closed)
	}
	if !strings.Contains(closed, "<table") && !strings.Contains(closed, "이 자산에 내려진 판정이 없습니다") {
		t.Errorf("the history section shows neither records nor that there are none: %s", closed)
	}
}

// IC-U269 — **인벤토리의 찾기 줄은 검색어 칸 · 상태 선택 · 단추가 한 묶음이고 표가 아니다.** 좁은 화면에서 검색어 칸이 한 줄을
// 다 쓰게 하려는 것이다(스타일이 정한다). 검색한 뒤에 검색어와 고른 상태가 양식에 그대로 남는다.
func TestInventorySearchRowKeepsWhatWasSearched(t *testing.T) {
	s := everyScreen(t)
	row := regexp.MustCompile(`(?s)<div class="search-row" data-search-row>.*?</div>`)
	plain := row.FindString(get(t, s, ui.ScreenInventory+"?lang=ko").Body.String())
	if plain == "" || strings.Contains(plain, "<table") || !strings.Contains(plain, `name="q"`) || !strings.Contains(plain, `name="state"`) {
		t.Fatalf("the search row is not one group of the field, the state and the button:\n%s", plain)
	}
	got := row.FindString(get(t, s, ui.ScreenInventory+"?lang=ko&q=libssl&state=CONFIRMED").Body.String())
	if !strings.Contains(got, `value="libssl"`) || !strings.Contains(got, `<option value="CONFIRMED" selected`) {
		t.Errorf("after a search the row does not keep the words and the state:\n%s", got)
	}
	css := get(t, s, "/static/app.css").Body.String()
	if !strings.Contains(css, ".search-row input[type=text] { flex-basis: 100%; }") {
		t.Error("the style does not give the search field a full line on a narrow screen")
	}
}
