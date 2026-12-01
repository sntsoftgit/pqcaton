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
// details라 스크립트 없이 열리고, 처음에는 모두 닫혀 있으며, 화면 낭독기에 「접속 준비와 관측 도움말」처럼 구역 이름까지 전한다
// (앞 번호는 뺀다). 구역 설명은 도움말 안에만 있다. 도움말을 모두 걷어 낸 화면에 대상 노드 수, 관측할 노드 수, 접근 정보 양식과
// 저장 단추, 「대상 노드와 기대 상태 고치기」가 남아 있다. 상단의 「이 화면 도움말 펼치기」는 hidden으로 그려진다
// (스크립트가 돌 때만 보인다). 아직 적용하지 않은 04에는 그 단추가 없다.
func TestObserveHelpIsFoldedAndNamed(t *testing.T) {
	s, _ := fullServer(t)
	for _, c := range []struct{ lang, access, hosts, lede, toggle, edit string }{
		{"ko", `aria-label="접속 준비와 관측 도움말"`, `aria-label="접근 정보 도움말"`, "작업 폴더의 hosts.csv에 저장합니다", "이 화면 도움말 펼치기", "대상 노드와 기대 상태 고치기"},
		{"en", `aria-label="Help: Access and observation"`, `aria-label="Help: Access"`, "This is saved to hosts.csv in the workspace", "Show this screen&#39;s help", "Edit the target nodes and expected state"},
	} {
		body := get(t, s, ui.ScreenObserve+"?lang="+c.lang).Body.String()
		for _, want := range []string{c.access, c.hosts, `data-help-all hidden`, c.toggle} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: 01 lacks %s", c.lang, want)
			}
		}
		tags := helpOpenTag.FindAllString(body, -1)
		if len(tags) < 5 {
			t.Errorf("%s: 01 has %d help blocks, want the sections' help", c.lang, len(tags))
		}
		for _, tag := range tags {
			if strings.Contains(tag, " open") {
				t.Errorf("%s: a help block is drawn open: %s", c.lang, tag)
			}
		}
		if n := len(helpBodies.FindAllString(body, -1)); n < 5 {
			t.Errorf("%s: %d section helps next to a title, want at least 5", c.lang, n)
		}
		// 접힌 것을 모두 걷어 낸 화면: 설명은 없고 상태와 동작은 있다.
		closed := detailsBlocks.ReplaceAllString(body, "")
		if strings.Contains(closed, c.lede) {
			t.Errorf("%s: the section explanation is shown outside the help", c.lang)
		}
		for _, want := range []string{"data-decl-counts", "data-decl-edit", c.edit, `class="metric`, `action="` + ui.HostsSavePath + `"`, `data-targets="rows"`} {
			if !strings.Contains(closed, want) {
				t.Errorf("%s: with every help closed, 01 lacks %s", c.lang, want)
			}
		}
	}
	if body := get(t, everyScreen(t), ui.ScreenApprove+"?lang=ko").Body.String(); strings.Contains(body, "data-help-all") {
		t.Error("04 has the button that opens every help; the folding is not applied there yet")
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
