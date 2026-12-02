// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

// finalizeCandidate: 자산 스코프 화면의 확정이 하는 그대로 asset-scope.csv를 쓴다(그 출력을 적은 영수증과 한 트랜잭션).
func finalizeCandidate(t *testing.T, s *server, body string) {
	t.Helper()
	b := []byte(body)
	if _, err := s.st.FinalizeChecked(s.scopeID(), []string{s.scopeOut}, store.Check{}, store.Sum(b), time.Second, func() (store.Parts, error) {
		return store.Parts{PayloadSHA256: store.Sum(b), Replace: []store.Change{{Path: s.scopeOut, Content: b, Backup: true}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

// IC-U157 — **새 정책 활성화.** 자산 스코프 화면에서 확정한 정책이 활성 정책과 다르면 03은 그 사실과 01로 가는 링크를 보이고(활성화
// 양식은 없다) 01에 활성화 양식이 있다. pqcota를 새 정책으로 적재한 뒤 확인을 요청하면, 확인 페이지는 두 지문 · 바뀌는 파일 · 되돌리기 제한과 백업 위치를 적고 아무것도 쓰지 않는다. 활성화하면 활성 정책이 바뀌고 옛 정책과 옛 세션이 보관되며, 새 세션은 새 정책의 지문을 든다. 활성화 전에
// 확정한 계획은 04에서 서명되지 않는다. 같은 활성화를 다시 요청하면 409 `scope-same`이고, 자산 스코프 화면에서 확정한 뒤 손으로 고친 후보는
// 409 `scope-not-finalized`다.
func TestActivateTheFinalizedPolicy(t *testing.T) {
	s, _ := keyReady(t)
	observed(t, s.results, "web", "libssl.so.3", "/usr/sbin/nginx")
	observed(t, s.results, "web", "libcrypto.so.3", "/usr/bin/python3")
	setPolicy(t, s, policyA)
	old := savedSession(t, s)
	bindPlan(t, s, planJSON)
	finalizeCandidate(t, s, policyB)
	useUpstream(s, ingestedUnder(t, s, s.scopeOut, nil))

	page := get(t, s, ui.ScreenReview+"?lang=ko").Body.String()
	if hasForm(page, ui.ReviewScopeActivateConfirmPath) || !strings.Contains(page, `href="`+ui.ScreenSurvey+`#scope-activate"`) {
		t.Fatal("the review screen should point to 01 and carry no activation form")
	}
	dir := filepath.Dir(s.path)
	before := snapshotDir(t, dir)
	w := postFormLang(t, s, ui.ReviewScopeActivateConfirmPath, "ko", url.Values{})
	if w.Code != http.StatusOK {
		t.Fatalf("activation confirm = %d\n%s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	from, _ := scope.PolicyFileDigest(s.scopeAssets)
	to, _ := scope.PolicyFileDigest(s.scopeOut)
	for _, want := range []string{from, to, "v0.25.x 이하로 다시 열 수 없습니다", "운영자 안내서 7절", "scope-assets.activation-"} {
		if !strings.Contains(body, want) {
			t.Errorf("the confirmation page does not show %q", want)
		}
	}
	sameDir(t, before, snapshotDir(t, dir))

	if w := postFormLang(t, s, ui.ReviewScopeActivatePath, "ko", hiddenFields(body)); w.Code != http.StatusSeeOther {
		t.Fatalf("activate = %d\n%s", w.Code, w.Body.String())
	}
	if readFile(t, s.scopeAssets) != policyB {
		t.Error("the active policy was not replaced")
	}
	if a, _ := filepath.Glob(filepath.Join(filepath.Dir(s.scopeAssets), "scope-assets.activation-*.csv")); len(a) != 1 || readFile(t, a[0]) != policyA {
		t.Errorf("old policy archive: %v", a)
	}
	next, err := review.Load(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if next.SessionID == old.SessionID || next.ScopePolicyDigestV1 != to || s.scopeLockOf(next) != "" {
		t.Fatalf("new session: id %s digest %s", next.SessionID, next.ScopePolicyDigestV1)
	}
	rc, err := s.st.RoundReceiptOf(rulesetround.ScopeActivationReceipt, store.Identity{Kind: kindReview, Org: s.orgName(), SessionID: old.SessionID})
	if err != nil || rc == nil || rc.Round == nil || rc.Round.FromPolicy != from || rc.Round.ToSessionID != next.SessionID {
		t.Fatalf("scope-activation receipt: %+v %v", rc, err)
	}
	if code := signConfirm(t, s); code != http.StatusConflict {
		t.Errorf("signing a plan made before the activation = %d, want 409", code)
	}
	if w := postForm(t, s, ui.ReviewScopeActivateConfirmPath, url.Values{}); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), ui.RefusedScopeSame) {
		t.Errorf("activating the same policy again = %d, want 409 %s", w.Code, ui.RefusedScopeSame)
	}
	if err := os.WriteFile(s.scopeOut, []byte(policyA+"exclude,*,*,/opt/*,hand edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := postForm(t, s, ui.ReviewScopeActivateConfirmPath, url.Values{}); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), ui.RefusedScopeNotFinalized) {
		t.Errorf("activating a hand-edited candidate = %d, want 409 %s", w.Code, ui.RefusedScopeNotFinalized)
	}
}

// IC-U158 — **02도 자산 스코프 화면에서 확정한 정책이 아직 활성화되지 않았다고 알린다.** 03의 안내 상자와 같은 판정이다. 확정한 후보가
// 활성 정책과 다르면 02에 안내(두 지문, 이 대조가 활성 정책으로 한 것이라는 문장)와 01의 「활성화할 확정 정책」으로 가는 링크가 있고,
// 활성화 양식은 없다. 03에도 같은 안내 상자가 있다. 세션이 잠겼거나(활성화 기록 없이 바뀐 정책), 후보를 손으로
// 고쳤거나, 활성화한 뒤에는 알리지 않는다.
func TestSurveyTellsThePolicyIsNotActiveYet(t *testing.T) {
	s, _ := keyReady(t)
	observed(t, s.results, "web", "libssl.so.3", "/usr/sbin/nginx")
	observed(t, s.results, "web", "libcrypto.so.3", "/usr/bin/python3")
	setPolicy(t, s, policyA)
	savedSession(t, s)
	finalizeCandidate(t, s, policyB)
	useUpstream(s, ingestedUnder(t, s, s.scopeOut, nil))
	from, _ := scope.PolicyFileDigest(s.scopeAssets)
	to, _ := scope.PolicyFileDigest(s.scopeOut)

	// 02 자신의 안내는 같은 화면 아래의 구역으로 간다.
	link := `href="#scope-activate"`
	shown := func(t *testing.T, lang string) bool {
		t.Helper()
		page := get(t, s, ui.ScreenSurvey+"?lang="+lang).Body.String()
		// 활성화는 02 아래의 「재적재와 활성화」 구역에서 한다. 안내 상자에는 양식이 없고 그 구역으로 가는 링크만 있다.
		// 활성화 자체(확인 뒤의 주소)의 양식은 02에 없다.
		if hasForm(page, ui.ReviewScopeActivatePath) {
			t.Fatalf("%s: the reconciliation screen has the activation form itself", lang)
		}
		return strings.Contains(page, link)
	}
	for _, lang := range []string{"ko", "en"} {
		page := get(t, s, ui.ScreenSurvey+"?lang="+lang).Body.String()
		head := map[string]string{"ko": "자산 스코프 화면에서 확정한 정책이 아직 활성화되지 않았습니다", "en": "The policy finalized on the asset scope screen is not active yet"}[lang]
		if !shown(t, lang) || !strings.Contains(page, head) || !strings.Contains(page, from) || !strings.Contains(page, to) {
			t.Fatalf("%s: the reconciliation screen does not tell the finalized policy is not active yet", lang)
		}
	}
	if review := get(t, s, ui.ScreenReview+"?lang=ko").Body.String(); !strings.Contains(review, `id="scope-activate"`) {
		t.Fatal("the review screen has no notice box")
	}

	setPolicy(t, s, policyA+"exclude,*,*,/opt/legacy*,hand edit\n")
	if shown(t, "ko") {
		t.Error("the notice is shown for a session locked by a policy changed without activation")
	}
	setPolicy(t, s, policyA)
	if !shown(t, "ko") {
		t.Fatal("the notice did not come back after restoring the active policy")
	}

	finalized := readFile(t, s.scopeOut)
	if err := os.WriteFile(s.scopeOut, []byte(finalized+"exclude,*,*,/opt/*,hand edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if shown(t, "ko") {
		t.Error("the notice is shown for a candidate edited by hand after finalizing")
	}
	if err := os.WriteFile(s.scopeOut, []byte(finalized), 0o644); err != nil {
		t.Fatal(err)
	}
	if !shown(t, "ko") {
		t.Fatal("the notice did not come back after restoring the finalized candidate")
	}

	w := postFormLang(t, s, ui.ReviewScopeActivateConfirmPath, "ko", url.Values{})
	if w.Code != http.StatusOK {
		t.Fatalf("activation confirm = %d", w.Code)
	}
	if w := postFormLang(t, s, ui.ReviewScopeActivatePath, "ko", hiddenFields(w.Body.String())); w.Code != http.StatusSeeOther {
		t.Fatalf("activate = %d", w.Code)
	}
	if shown(t, "ko") {
		t.Error("the notice is still shown after the activation")
	}
}

// IC-U159 — **자산 스코프 화면에서 확정한 직후, 그 정책이 활성화를 기다릴 때만 다음 단계를 잇는다.** 확정 알림과 활성화 대기(03과 같은 판정)가
// 모두 있으면 자산 스코프 화면에 다음 단계와 두 링크(02의 현재 대조 · 01의 재적재와 활성화)가 있다. 알림이 없거나, 후보가 활성 정책과
// 같거나, 03이 잠겼으면(활성화 기록 없이 바뀐 정책) 없다. 03의 안내 상자와 02의 단추는 「01에서 재적재 · 활성화 보기」다.
func TestScopeFinalizeLeadsToTheActivationSteps(t *testing.T) {
	s, _ := keyReady(t)
	observed(t, s.results, "web", "libssl.so.3", "/usr/sbin/nginx")
	observed(t, s.results, "web", "libcrypto.so.3", "/usr/bin/python3")
	setPolicy(t, s, policyA)
	savedSession(t, s)
	finalizeCandidate(t, s, policyB)

	finalized := url.QueryEscape(ui.EncodeNotices([]ui.Notice{ui.N(ui.NoticeFinalizedPolicy, 2, "policy")}))
	survey, steps := `href="`+ui.ScreenSurvey+`"`, `href="`+ui.ScreenSurvey+`#scope-activate"`
	next := func(t *testing.T, lang, query string) (string, bool) {
		t.Helper()
		page := get(t, s, ui.ScreenScope+"?lang="+lang+query).Body.String()
		return page, strings.Contains(page, steps)
	}
	for _, lang := range []string{"ko", "en"} {
		page, ok := next(t, lang, "&"+ui.MsgParam+"="+finalized)
		want := map[string]string{"ko": "먼저 02에서 현재 활성 정책으로 계산한 대조 결과를 확인하십시오",
			"en": "First review the reconciliation produced with the currently active policy in 02"}[lang]
		if !ok || !strings.Contains(page, survey) || !strings.Contains(page, want) {
			t.Fatalf("%s: no next step after finalizing a policy that waits for activation", lang)
		}
		if strings.Index(page, survey) > strings.Index(page, steps) {
			t.Errorf("%s: the 02 link is not the first (main) action", lang)
		}
	}
	if _, ok := next(t, "ko", ""); ok {
		t.Error("the next step is shown without the finalize notice")
	}

	review := get(t, s, ui.ScreenReview+"?lang=ko").Body.String()
	if !strings.Contains(review, "02에서 재적재 · 활성화 보기") || !strings.Contains(review, steps) || strings.Contains(review, "activation-steps") {
		t.Error("the 03 notice box should point to 02 and show no steps of its own")
	}
	if page := get(t, s, ui.ScreenSurvey+"?lang=ko").Body.String(); !strings.Contains(page, ">재적재 · 활성화 보기<") || !strings.Contains(page, "activation-steps") {
		t.Error("the reconciliation screen's button is not 「재적재 · 활성화 보기」, or the steps are not on 02")
	}

	setPolicy(t, s, policyA+"exclude,*,*,/opt/legacy*,hand edit\n")
	if _, ok := next(t, "ko", "&"+ui.MsgParam+"="+finalized); ok {
		t.Error("the next step is shown while 03 is locked")
	}
	setPolicy(t, s, policyB)
	if _, ok := next(t, "ko", "&"+ui.MsgParam+"="+finalized); ok {
		t.Error("the next step is shown when the finalized policy is already the active one")
	}
}
