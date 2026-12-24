// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package scope_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

func ex(runtime, lib, app, note string) kscope.AssetRule {
	return kscope.AssetRule{Exclude: true, Runtime: runtime, Lib: lib, AppKey: app, Note: note}
}
func inc(runtime, lib, app, note string) kscope.AssetRule {
	return kscope.AssetRule{Runtime: runtime, Lib: lib, AppKey: app, Note: note}
}

func finding(lib, app string) *discoveryv1.Finding {
	return &discoveryv1.Finding{
		CryptoRuntime:    commonv1.CryptoRuntime_CRYPTO_RUNTIME_OPENSSL,
		EvidenceStrength: commonv1.EvidenceStrength_EVIDENCE_STRENGTH_CONFIRMED,
		RuntimeAxes:      &discoveryv1.Finding_Openssl{Openssl: &discoveryv1.OpensslAxes{Lib: lib}},
		AppKeys:          []string{app},
	}
}

// IC-S1 — **상속은 규칙 이어붙이기다.** pqcota의 「매치되는 마지막 규칙이 결정한다」를
// 그대로 쓰므로
// 판정 규칙이 세상에 하나만 존재한다. 우리가 잠금을 따로 두면 내려보낸 CSV를 pqcota가 집행한
// 결과와 우리 화면이 어긋난다.
func TestMergeLetsLowerLayerWin(t *testing.T) {
	조직 := scope.Layer{Name: "corp", Rules: []kscope.AssetRule{ex("openssl", "libcrypto*", "", "전사 제외")}}
	노드군 := scope.Layer{Name: "pay", Rules: []kscope.AssetRule{inc("openssl", "libcrypto*", "", "결제는 본다")}}

	p := scope.Merge(조직, 노드군)
	if !p.Managed("", finding("libcrypto.so.3", "/opt/pay")) {
		t.Error("하위 계층의 include 가 상위 exclude 를 되돌리지 못했다")
	}
	// 순서를 뒤집으면 결과도 뒤집힌다 — 「마지막 규칙이 결정한다」가 그대로 상속 규칙이라는
	// 증거다.
	if scope.Merge(노드군, 조직).Managed("", finding("libcrypto.so.3", "/opt/pay")) {
		t.Error("순서를 뒤집었는데도 include 가 이겼다")
	}
}

// IC-S2 — **바뀐 것만 리뷰에 올린다.** 매번 전부 다시 승인하게 하면 아무도 안 본다.
func TestDiffOnlyChanges(t *testing.T) {
	base := &kscope.AssetPolicy{Rules: []kscope.AssetRule{ex("openssl", "libssl*", "", "옛 규칙")}}
	layers := []scope.Layer{{Name: "corp", Rules: []kscope.AssetRule{
		ex("openssl", "libssl*", "", "설명만 고쳤다"), // 그대로 — 올라오면 안 된다
		ex("jca", "*", "/usr/bin/java", "새 제외"), // 추가
	}}}

	got := scope.Diff(base, layers)
	if len(got) != 1 {
		t.Fatalf("변경 %d건: %+v", len(got), got)
	}
	if !got[0].Added || got[0].Layer != "corp" {
		t.Errorf("추가로 잡히지 않았다: %+v", got[0])
	}
	if !got[0].Audited {
		t.Error("exclude 추가는 근거 필수여야 한다 — 「안 본다」는 감사 대상이다")
	}
}

// IC-S3 — **사라진 규칙도 리뷰 대상이다.** 다만 근거 필수는 아니다 — 제외를 거두는 것은
// 인벤토리가 넓어지는 방향이라 성격이 다르다.
func TestDiffReportsRemoval(t *testing.T) {
	base := &kscope.AssetPolicy{Rules: []kscope.AssetRule{ex("openssl", "libssl*", "", "")}}
	got := scope.Diff(base, nil)
	if len(got) != 1 || got[0].Added {
		t.Fatalf("제거가 잡히지 않았다: %+v", got)
	}
	if got[0].Audited {
		t.Error("제외를 거두는 것까지 근거 필수로 두면 넓히는 방향이 막힌다")
	}
}

// IC-S4 — **note는 동일성이 아니다.** 사람이 읽으라고 붙인 설명이라 문구를 다듬었다고
// 재승인을 받게 하면 리뷰가 잡음으로 찬다.
func TestRuleIDIgnoresNote(t *testing.T) {
	a := scope.RuleID(ex("openssl", "libssl*", "", "처음 쓴 설명"))
	b := scope.RuleID(ex("openssl", "libssl*", "", "다듬은 설명"))
	if a != b {
		t.Errorf("note 가 동일성에 섞였다: %q vs %q", a, b)
	}
	if a == scope.RuleID(inc("openssl", "libssl*", "", "")) {
		t.Error("exclude 와 include 가 같은 규칙으로 보인다")
	}
}

// IC-S5 — **나가는 형식은 pqcota 것 그대로다.** 우리 형식을 만들면 「거버넌스가 확정한 정책을
// pqcota가 집행한다」가 코드로는 거짓이 된다. 써서 다시 읽어 같은 판정이 나오는지로 잰다.
func TestWriteCSVRoundTripsThroughUpstream(t *testing.T) {
	p := &kscope.AssetPolicy{Rules: []kscope.AssetRule{
		ex("openssl", "libcrypto*", "/usr/bin/python*", "python 런타임"),
		inc("openssl", "libssl.so.3", "", "결제 게이트웨이 — 위 제외의 예외"),
	}}
	var buf bytes.Buffer
	if err := scope.WriteCSV(&buf, p); err != nil {
		t.Fatal(err)
	}
	back, err := kscope.LoadAssetPolicy(strings.NewReader(buf.String()))
	if err != nil {
		t.Fatalf("pqcota가 우리 CSV 를 읽지 못했다: %v", err)
	}
	if len(back.Rules) != len(p.Rules) {
		t.Fatalf("규칙 %d개로 돌아왔다, want %d\n%s", len(back.Rules), len(p.Rules), buf.String())
	}
	for i := range p.Rules {
		if scope.RuleID(back.Rules[i]) != scope.RuleID(p.Rules[i]) {
			t.Errorf("%d번 규칙이 달라졌다: %s → %s", i,
				scope.RuleID(p.Rules[i]), scope.RuleID(back.Rules[i]))
		}
	}
}

// IC-S6 — **뺀 것을 이름으로 낸다.** pqcota는 수만 센다(`ExcludedByScope`) — 잡음을 거르는
// 것이 목적이라 그것으로 충분하다. 사고 뒤에 "왜 이게 인벤토리에 없었나"에 답하려면
// 무엇이 빠졌는지 말할 수 있어야 한다.
func TestExcludedFromNamesWhatWasDropped(t *testing.T) {
	p := &kscope.AssetPolicy{Rules: []kscope.AssetRule{ex("openssl", "libcrypto*", "", "")}}
	got := scope.ExcludedFrom(p, "web-gw", []*discoveryv1.Finding{
		finding("libcrypto.so.3", "/usr/bin/python"), // 빠진다
		finding("libssl.so.3", "/opt/pay"),           // 남는다
	})
	if len(got) != 1 {
		t.Fatalf("제외 %d건: %+v", len(got), got)
	}
	if got[0].Subject() != "web-gw/openssl/libcrypto.so.3" {
		t.Errorf("대상 키 = %q", got[0].Subject())
	}
	if !got[0].StillObserved {
		t.Error("관측된 finding 을 걸러낸 것이므로 지금도 관측되는 것이다")
	}
}

// 제외 자산과 그것을 뺀 규칙. 재검토는 규칙으로 승인을 찾는다.
const ruleA = "exclude:openssl/libssl*/*"

func dropped(rule string) []scope.Excluded {
	return []scope.Excluded{{Node: "n", Runtime: "openssl", Asset: "libssl", Rule: rule}}
}

// IC-S7 — **제외는 영구 면제가 아니다.** 자산을 뺀 규칙의 마지막 기록이 정한다. 유효한 승인은 그대로 두고(매번 전부 올리면 아무도 안
// 본다), 만료 · 철회 · 기록 없음은 다시 올린다. 종류 없는 v0.44.0까지의 규칙 기록은 추가인지 철회인지 알 수 없어 다시 확인받는다.
func TestReviewFollowsTheLastRecordOfTheRule(t *testing.T) {
	const now, ttl = int64(1_000_000), int64(100)
	row := func(subject string, kind decision.RecordKind, ago int64) decision.Judgment {
		return decision.Judgment{Subject: subject, RecordKind: kind, DecidedAt: now - ago}
	}
	added, removed := decision.RecordScopeAdded, decision.RecordScopeRemoved
	for name, c := range map[string]struct {
		prior []decision.Judgment
		want  string
	}{
		"유효한 승인":   {[]decision.Judgment{row(ruleA, added, 100)}, ""},
		"만료된 승인":   {[]decision.Judgment{row(ruleA, added, 101)}, scope.ReasonStale},
		"철회":       {[]decision.Judgment{row(ruleA, added, 9), row(ruleA, removed, 5)}, scope.ReasonWithdrawn},
		"철회 뒤 재추가": {[]decision.Judgment{row(ruleA, added, 500), row(ruleA, removed, 300), row(ruleA, added, 5)}, ""},
		"철회 뒤 재추가한 승인의 만료": {[]decision.Judgment{row(ruleA, removed, 300), row(ruleA, added, 200)}, scope.ReasonStale},
		"일반 자산 판정만":        {[]decision.Judgment{row("n/openssl/libssl", decision.RecordJudgment, 1), row("n/openssl/libssl", "", 1)}, scope.ReasonNeverJudged},
		"승인 뒤 자산 판정":       {[]decision.Judgment{row(ruleA, added, 9), row("n/openssl/libssl", decision.RecordJudgment, 1)}, ""},
		"종류 없는 옛 기록":       {[]decision.Judgment{row(ruleA, "", 1)}, scope.ReasonUnverifiable},
		"옛 기록 뒤 새 승인":      {[]decision.Judgment{row(ruleA, "", 9), row(ruleA, added, 1)}, ""},
		"다른 규칙의 승인":        {[]decision.Judgment{row("exclude:openssl/*/*", added, 1)}, scope.ReasonNeverJudged},
		"기록 없음":            {nil, scope.ReasonNeverJudged},
	} {
		t.Run(name, func(t *testing.T) {
			got := scope.Review(dropped(ruleA), c.prior, now, ttl)
			switch {
			case c.want == "" && len(got) != 0:
				t.Fatalf("raised again: %+v", got)
			case c.want != "" && (len(got) != 1 || got[0].Reason != c.want):
				t.Fatalf("got %+v, want %s", got, c.want)
			case c.want != "" && scope.EnglishReason(c.want) == c.want:
				t.Fatalf("no sentence for %s", c.want)
			}
		})
	}
}

// IC-S15 — **계획 선택 행은 판정이 아니다.** 원장에 그 행만 있는 제외는 「승인이 아예 없다」로 올라오고, 승인 뒤에 쌓여도 승인을 덮지
// 않는다.
func TestPlanSelectionRowDoesNotCountAsJudged(t *testing.T) {
	now := int64(1_000_000)
	plan := decision.Judgment{Subject: ruleA, DecidedAt: now - 1, RecordKind: decision.RecordPlanSelection}
	if got := scope.Review(dropped(ruleA), []decision.Judgment{plan}, now, 100); len(got) != 1 || got[0].Reason != scope.ReasonNeverJudged {
		t.Fatalf("계획 선택 행이 판정으로 읽혔다: %+v", got)
	}
	ok := decision.Judgment{Subject: ruleA, DecidedAt: now - 2, RecordKind: decision.RecordScopeAdded}
	if got := scope.Review(dropped(ruleA), []decision.Judgment{ok, plan}, now, 100); len(got) != 0 {
		t.Fatalf("계획 선택 행이 승인을 덮었다: %+v", got)
	}
}

// IC-S36 — **제외한 자산마다 실제로 뺀 규칙을 적는다.** 일치하는 마지막 규칙이 정하므로 뒤의 exclude가 앞의 것을 이기고, node 규칙은 그
// 노드에만 걸린다. include로 되돌렸다가 다시 뺀 자산은 다시 뺀 규칙이고, 일치하지 않는 include는 건너뛴다. include로 끝난 자산은
// 제외가 아니다.
func TestExcludedNamesTheDecidingRule(t *testing.T) {
	f := finding("libssl", "/usr/sbin/sshd")
	wide := kscope.AssetRule{Exclude: true, Runtime: "openssl"}
	narrow := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libssl*"}
	onWeb := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libssl*", Node: "web"}
	back := kscope.AssetRule{Runtime: "openssl", Lib: "libssl"}
	other := kscope.AssetRule{Runtime: "jca"}
	for name, c := range map[string]struct {
		node  string
		rules []kscope.AssetRule
		want  *kscope.AssetRule
	}{
		"뒤 규칙이 정한다":           {"web", []kscope.AssetRule{wide, narrow}, &narrow},
		"순서가 반대면 앞의 넓은 규칙":    {"web", []kscope.AssetRule{narrow, wide}, &wide},
		"node 규칙은 그 노드에서":     {"web", []kscope.AssetRule{wide, onWeb}, &onWeb},
		"다른 노드는 앞 규칙":         {"db", []kscope.AssetRule{wide, onWeb}, &wide},
		"되돌렸다가 다시 뺐다":         {"web", []kscope.AssetRule{wide, back, narrow}, &narrow},
		"일치하지 않는 include가 뒤에": {"web", []kscope.AssetRule{wide, other}, &wide},
		"include로 끝났다":        {"web", []kscope.AssetRule{wide, back}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := scope.ExcludedFrom(&kscope.AssetPolicy{Rules: c.rules}, c.node, []*discoveryv1.Finding{f})
			if c.want == nil {
				if len(got) != 0 {
					t.Fatalf("got %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || got[0].Rule != scope.RuleID(*c.want) {
				t.Fatalf("got %+v, want the rule %s", got, scope.RuleID(*c.want))
			}
		})
	}
}

// IC-S39 — **칸의 경계만 다른 두 규칙은 서로 다른 규칙이다.** 라이브러리 `libcrypto.so.3/`에 앱 키 `usr/bin/x`인 규칙과 라이브러리
// `libcrypto.so.3`에 앱 키 `/usr/bin/x`인 규칙은 칸을 `/`로 이으면 같은 글자가 된다. 둘을 바꾸면 변경 두 건이고, 한쪽의 승인은 다른 쪽의 승인이
// 아니다. v0.44.0까지 두 규칙이 함께 쓰던 키의 기록은 어느 쪽 것인지 알 수 없으므로, 식별값이 바뀐 쪽은 확인할 수 없다고 올라온다.
func TestRulesThatDifferOnlyInCellBoundaries(t *testing.T) {
	a := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.3/", AppKey: "usr/bin/x"}
	b := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.3", AppKey: "/usr/bin/x"}
	const shared = "exclude:openssl/libcrypto.so.3//usr/bin/x"
	if got := scope.RuleID(b); got != shared {
		t.Fatalf("a rule without a slash in the runtime or library changed its identity: %q", got)
	}
	ids := map[string]kscope.AssetRule{}
	for _, r := range []kscope.AssetRule{a, b,
		{Exclude: true, Runtime: "openssl/libcrypto.so.3", AppKey: "usr/bin/x"},
		{Exclude: true, Runtime: "openssl/libcrypto.so.3", Lib: "/usr", AppKey: "bin/x"},
		{Exclude: true, Runtime: scope.RuleID(a)},
		{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.3/", AppKey: "usr/bin/x", Node: "db"},
		{Runtime: "openssl", Lib: "libcrypto.so.3/", AppKey: "usr/bin/x"},
	} {
		if was, dup := ids[scope.RuleID(r)]; dup {
			t.Fatalf("%+v and %+v share the identity %q", was, r, scope.RuleID(r))
		}
		ids[scope.RuleID(r)] = r
	}

	policy := func(r kscope.AssetRule) *kscope.AssetPolicy {
		return &kscope.AssetPolicy{Rules: []kscope.AssetRule{r}}
	}
	for _, c := range [][2]kscope.AssetRule{{a, b}, {b, a}} {
		if ch := scope.Diff(policy(c[0]), []scope.Layer{{Name: "corp", Rules: []kscope.AssetRule{c[1]}}}); len(ch) != 2 {
			t.Errorf("replacing %+v with %+v gives %+v, want one added and one removed", c[0], c[1], ch)
		}
	}

	const now, ttl = int64(1_000_000), int64(100)
	reason := func(r kscope.AssetRule, subject string, kind decision.RecordKind) string {
		t.Helper()
		got := scope.Review([]scope.Excluded{{Node: "web", Runtime: "openssl", Asset: "x", Rule: scope.RuleID(r)}},
			[]decision.Judgment{{Subject: subject, RecordKind: kind, DecidedAt: now}}, now, ttl)
		if len(got) == 0 {
			return ""
		}
		return got[0].Reason
	}
	added := decision.RecordScopeAdded
	for name, c := range map[string]struct{ got, want string }{
		"approving a covers a":                      {reason(a, scope.RuleID(a), added), ""},
		"approving b covers b":                      {reason(b, scope.RuleID(b), added), ""},
		"approving a does not cover b":              {reason(b, scope.RuleID(a), added), scope.ReasonNeverJudged},
		"approving b does not cover a":              {reason(a, scope.RuleID(b), added), scope.ReasonNeverJudged},
		"a record of v0.44.0 under the shared key":  {reason(a, shared, decision.RecordJudgment), scope.ReasonUnverifiable},
		"a record of v0.44.0 under the key of both": {reason(b, shared, decision.RecordJudgment), scope.ReasonUnverifiable},
	} {
		if c.got != c.want {
			t.Errorf("%s: %q, want %q", name, c.got, c.want)
		}
	}
	// b를 새로 승인해도, 그 전에 두 규칙이 함께 쓰던 키의 기록이 a를 승인한 것이었는지는 여전히 알 수 없다.
	if got := scope.Review([]scope.Excluded{{Node: "web", Runtime: "openssl", Asset: "x", Rule: scope.RuleID(a)}}, []decision.Judgment{
		{Subject: shared, DecidedAt: now - 1}, {Subject: shared, RecordKind: added, DecidedAt: now}}, now, ttl); len(got) != 1 || got[0].Reason != scope.ReasonUnverifiable {
		t.Errorf("a record of v0.44.0 followed by an approval of b: %+v", got)
	}
	// 실제로 자산을 빼는 것은 b다. 재검토에는 b의 식별값이 간다.
	ex := scope.ExcludedFrom(&kscope.AssetPolicy{Rules: []kscope.AssetRule{b, a}}, "web", []*discoveryv1.Finding{finding("libcrypto.so.3", "/usr/bin/x")})
	if len(ex) != 1 || ex[0].Rule != scope.RuleID(b) {
		t.Fatalf("excluded %+v, want by %s", ex, scope.RuleID(b))
	}
}

// IC-S40 — **v0.44.0까지의 판이 연 세션은, 규칙을 가릴 수 없으면 새로 확정하지 않는다.** 그 판은 칸의 경계만 다른 두 규칙을 바꾼 것을 변경으로
// 올리지 못했으므로, 변경이 비어 있어도 거절한다. 다시 열 때 결론 · 계층 결론 · 서명도 옮기지 않는다. 겹칠 수 없는 규칙만 든 옛 세션과 이 판이
// 연 세션은 그대로 확정한다.
func TestSessionsOfEarlierReleasesThatCannotTellRulesApart(t *testing.T) {
	a := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.3/", AppKey: "usr/bin/x"}
	b := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.3", AppKey: "/usr/bin/x"}
	plain := kscope.AssetRule{Exclude: true, Runtime: "openssl", Lib: "libssl*"}
	const shared = "exclude:openssl/libcrypto.so.3//usr/bin/x"
	layer := func(r ...kscope.AssetRule) []scope.Layer { return []scope.Layer{{Name: "corp", Rules: r}} }
	base := func(r ...kscope.AssetRule) *kscope.AssetPolicy { return &kscope.AssetPolicy{Rules: r} }
	// earlier — 앞 판이 연 꼴로 되돌린다: 판 표지가 없고 식별값은 두 규칙이 함께 쓰던 키다.
	earlier := func(sf scope.Session) scope.Session {
		sf.RuleIDFormat, sf.Reviewer, sf.Signature = 0, "kim", "ok"
		for i := range sf.Changes {
			if sf.Changes[i].ID == scope.RuleID(a) {
				sf.Changes[i].ID, sf.Changes[i].Rule = shared, shared
			}
			sf.Changes[i].Conclusion = "approved"
		}
		for l := range sf.LayerDecisions {
			sf.LayerDecisions[l] = "approved"
		}
		return sf
	}
	missed := earlier(scope.NewSession(layer(b), base(a), "acme"))
	missed.Changes, missed.LayerDecisions = nil, map[string]string{} // 앞 판은 이 교체를 변경으로 올리지 못했다
	for name, c := range map[string]struct {
		sf   scope.Session
		want error
	}{
		"a rule with a slash in the library": {earlier(scope.NewSession(layer(a), nil, "acme")), scope.ErrRuleIdentity},
		"a rule it could be taken for":       {earlier(scope.NewSession(layer(b), nil, "acme")), scope.ErrRuleIdentity},
		"a replacement it did not see":       {missed, scope.ErrRuleIdentity},
		"a withdrawal":                       {earlier(scope.NewSession(layer(plain), base(plain, a), "acme")), scope.ErrRuleIdentity},
		"a path in a rule for one node":      {earlier(scope.NewSession(layer(onNode(b, "db"), onNode(a, "db")), nil, "acme")), nil},
		"rules that cannot be mixed up":      {earlier(scope.NewSession(layer(plain), nil, "acme")), nil},
	} {
		o, err := scope.Outputs(c.sf, "acme", true, 1)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if err != nil && (len(o.Judgments) != 0 || len(o.Policy) != 0) {
			t.Errorf("%s: refused, but gave something to write", name)
		}
		// 확정을 거치지 않고 원장에 쓰는 공개 함수도 같다. 거절하면 원장 파일도 생기지 않는다.
		ledger, decided := filepath.Join(t.TempDir(), "judgments.jsonl"), map[string]string{}
		for _, ch := range c.sf.Changes {
			decided[ch.ID] = "approved"
		}
		n, err := scope.SaveJudgments(ledger, "acme", c.sf, decided)
		_, serr := os.Stat(ledger)
		if !errors.Is(err, c.want) || (n == 0) != (c.want != nil) || os.IsNotExist(serr) != (c.want != nil) {
			t.Errorf("%s: SaveJudgments wrote %d rows: %v (ledger: %v)", name, n, err, serr)
		}
		if _, err := scope.PayloadSHA256(c.sf, "acme", true); err != nil {
			t.Errorf("%s: a finalized one can no longer be recognized: %v", name, err)
		}
	}
	now := scope.NewSession(layer(a, b), nil, "acme")
	now.Reviewer, now.Signature, now.LayerDecisions["corp"] = "kim", "ok", "approved"
	if o, err := scope.Outputs(now, "acme", true, 1); err != nil || o.Judged != 2 {
		t.Errorf("a session of this release: %d rows, %v", o.Judged, err)
	}

	next := scope.Reopen(earlier(scope.NewSession(layer(a, plain), nil, "acme")), layer(b, plain), nil, "acme")
	if next.RuleIDFormat != scope.RuleIDFormat || next.LayerDecisions["corp"] != "" || next.Signature != "" || next.Changes[0].Conclusion != "" || next.Changes[1].Conclusion != "approved" {
		t.Errorf("reopening carried the approval of another rule: %+v", next)
	}
	if next = scope.Reopen(missed, layer(b), base(a), "acme"); next.Signature != "" || len(next.Changes) != 2 {
		t.Errorf("reopening a session that missed a replacement: %+v", next)
	}
}
