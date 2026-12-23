// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

func mergeRef() *review.MergeRef {
	return &review.MergeRef{Version: "mv-1", DeclarationDigest: "decl-1", ProcessingKey: "pk-1",
		Nodes: []string{"n1"}, BasisRule: review.BasisRuleMergeV1}
}

// IC-MG46 — 결과 폴더로 연 옛 세션의 근거 해시는 그대로다. 원장 행과 델타 비교가 그 해시를 들고 있어, 계산식을 한
// 자리로 모으면서 값이 움직이면 옛 세션의 모든 서명이 한꺼번에 지워진다. 옛 계산식을 시험에 따로 적어 견준다.
func TestOldSessionBasisIsUnchanged(t *testing.T) {
	it := base()
	want := decision.HashBasis("ruleset="+rules, "state=UNDECLARED", "conf=0.60", "policy=openssl/libssl",
		"evidence=fp-1", "rescan=false")
	if got := review.BasisOf(it, rules); got != want {
		t.Fatalf("옛 계산식의 해시가 움직였다: %s, 기대 %s", got, want)
	}
	sf := review.Session{RulesetVersion: rules}
	if got := sf.Basis(it); got != want {
		t.Errorf("머지 기록이 없는 세션의 Basis가 BasisOf와 다르다: %s", got)
	}
	// 머지 칸은 결과 폴더 세션에서 비어 있다. 혹시 차 있어도 옛 계산식에는 들어가지 않는다.
	it.Unconfirmed, it.Removals = []string{"legacy-observation"}, []int64{7}
	if got := sf.Basis(it); got != want {
		t.Errorf("머지 기록이 없는 세션이 머지 칸을 셌다: %s", got)
	}
}

// IC-MG46 — merge-v1 세션에서는 확인 못 함 이유와 제거 순번이 근거다. 머지에서는 같은 검출이 최근 결과에서 빠지거나
// 제거가 새로 걸려도 관측 지문이 그대로라, 이 둘을 세지 않으면 사람이 본 적 없는 상태 변화가 서명을 살려 둔다.
func TestMergeBasisCountsUnconfirmedAndRemovals(t *testing.T) {
	sf := review.Session{RulesetVersion: rules, Merge: mergeRef()}
	it := base()
	was := sf.Basis(it)
	if was == review.BasisOf(it, rules) {
		t.Error("merge-v1 세션의 해시가 옛 계산식과 같다 — 계산식 판이 근거에 들지 않는다")
	}
	for _, tc := range []struct {
		what string
		edit func(*review.Item)
	}{
		{"확인 못 함 이유", func(i *review.Item) { i.Unconfirmed = []string{"ruleset-differs"} }},
		{"제거 순번", func(i *review.Item) { i.Removals = []int64{3} }},
	} {
		moved := base()
		tc.edit(&moved)
		if sf.Basis(moved) == was {
			t.Errorf("%s가 바뀌었는데 근거가 그대로다", tc.what)
		}
	}
	// 취소로 제거 하나가 빠진 것도 다른 근거다.
	a, b := base(), base()
	a.Removals, b.Removals = []int64{3, 5}, []int64{3}
	if sf.Basis(a) == sf.Basis(b) {
		t.Error("제거 하나가 취소되었는데 근거가 그대로다")
	}
}

// IC-MG46 — 서명 무효화도 같은 계산식을 쓴다. 이유가 그대로면 서명이 남고, 바뀌면 지워진다. 계산식 판이 다른 두
// 세션(결과 폴더 ↔ 머지)은 Carry가 아예 얹지 않는다(IC-MG53).
func TestMergeBasisDrivesTheSignature(t *testing.T) {
	it := base()
	it.Unconfirmed = []string{"no-matching-policy"}
	prev := review.Session{RulesetVersion: rules, Merge: mergeRef(), Signature: "sig", Items: []review.Item{it}}
	next := func(items ...review.Item) review.Session {
		return review.Session{RulesetVersion: rules, Merge: mergeRef(), PolicyDecisions: map[string]string{}, Items: items}
	}
	if got := review.Carry(prev, next(it)); got.Signature != "sig" {
		t.Error("머지 근거가 그대로인데 서명이 사라졌다")
	}
	moved := it
	moved.Unconfirmed = nil
	if got := review.Carry(prev, next(moved)); got.Signature != "" {
		t.Error("확인 못 함이 풀렸는데 서명이 남았다")
	}
}

// IC-MG46 — 모르는 계산식 판의 세션은 읽지 않는다. 읽으면 옛 식으로 해시해 새 판이 세던 변화를 놓친다.
func TestDecodeRefusesUnknownBasisRule(t *testing.T) {
	sf := review.Session{RulesetVersion: rules, PolicyDecisions: map[string]string{}, Merge: mergeRef()}
	raw, err := review.Encode(sf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := review.Decode(raw); err != nil {
		t.Fatalf("알려진 판을 거절했다: %v", err)
	}
	bad := strings.Replace(string(raw), review.BasisRuleMergeV1, "pqcaton-basis/merge-v9", 1)
	if _, err := review.Decode([]byte(bad)); !errors.Is(err, review.ErrMergeRef) {
		t.Errorf("모르는 계산식 판을 읽었다: %v", err)
	}
	unsorted := *mergeRef()
	unsorted.Nodes = []string{"n2", "n1"}
	sf.Merge = &unsorted
	raw, _ = review.Encode(sf)
	if _, err := review.Decode(raw); !errors.Is(err, review.ErrMergeRef) {
		t.Errorf("정렬되지 않은 노드 목록을 읽었다: %v", err)
	}
}

func mergedSession(items ...review.Item) review.Session {
	sf := review.Session{RulesetVersion: rules, SessionID: "s-1", ScopePolicyDigestV1: "policy-1", Merge: mergeRef(),
		PolicyDecisions: map[string]string{}, Items: items}
	for _, it := range items {
		sf.PolicyDecisions[it.Policy] = ""
	}
	return sf
}

func item(id, pol string) review.Item {
	return review.Item{ID: id, Policy: pol, State: "UNDECLARED", Conf: 0.6, Fingerprint: "fp-" + id, Mandatory: true}
}

// IC-MG49 — **재검토는 근거가 같은 항목의 결론만 그대로 둔다(설계안 5.11 셋째 단계).** a는 근거가 같아 결론이 남고, b는 확인 못
// 함 이유가 생겨 결론이 참고값으로 간다. 새 항목 c는 비고, 빠진 d는 센다. 정책 결론은 소속 항목이 모두 같은 p만 남고, 근거가
// 바뀐 항목이 속한 q는 참고값으로 간다. 소속 집합이 같아도 한 항목의 근거가 바뀐 s도 그렇다. 무엇이든 바뀌었으니 서명은
// 지워지고 세션 id와 검토자는 남는다. 선언 지문이 바뀌면 근거가 같아도 결론 전체가 참고값으로 간다. 아무것도 바뀌지 않으면
// 서명까지 남는다. 규칙 판이 다르거나, 한쪽만 머지 기반이거나, 조직이 다르거나, 옛 세션에 정책 기록이 없으면 넘기지 않는다. 정책이 다른
// 세션은 IC-MG174가 잰다.
func TestRereviewKeepsOnlyUnchangedJudgments(t *testing.T) {
	a, b, d := item("a", "p"), item("b", "q"), item("d", "r")
	a.Conclusion, b.Conclusion, d.Conclusion = "keep", "replace", "keep"
	prev := mergedSession(a, b, d)
	prev.PolicyDecisions["p"], prev.PolicyDecisions["q"] = "keep", "replace"
	prev.Reviewer, prev.Signature = "보안팀", "sig"

	nb := item("b", "q")
	nb.Unconfirmed = []string{"ruleset-differs"}
	next := mergedSession(item("a", "p"), nb, item("c", "q"))
	next.SessionID = "s-new"
	got, rep, err := review.Rereview(prev, next)
	if err != nil {
		t.Fatal(err)
	}
	find := func(sf review.Session, id string) review.Item {
		for _, it := range review.All(sf) {
			if it.ID == id {
				return it
			}
		}
		t.Fatalf("no item %s", id)
		return review.Item{}
	}
	if got.SessionID != "s-1" || got.Reviewer != "보안팀" || got.Signature != "" || !rep.SignatureDropped {
		t.Errorf("identity/signature: id %s reviewer %s signature %q report %+v", got.SessionID, got.Reviewer, got.Signature, rep)
	}
	if it := find(got, "a"); it.Conclusion != "keep" || it.Previous != nil {
		t.Errorf("a should keep its conclusion: %+v", it)
	}
	if it := find(got, "b"); it.Conclusion != "" || it.Previous == nil || it.Previous.Conclusion != "replace" || it.Previous.SessionID != "s-1" {
		t.Errorf("b should move to previous: %+v", it)
	}
	if it := find(got, "c"); it.Conclusion != "" || it.Previous != nil {
		t.Errorf("new c should be empty: %+v", it)
	}
	if got.PolicyDecisions["p"] != "keep" || got.PolicyDecisions["q"] != "" || got.PreviousPolicyDecisions["q"] != "replace" {
		t.Errorf("policies %v previous %v", got.PolicyDecisions, got.PreviousPolicyDecisions)
	}
	if rep.Kept != 1 || rep.Moved != 1 || rep.New != 1 || rep.Gone != 1 || rep.PoliciesKept != 1 || rep.PoliciesMoved != 1 {
		t.Errorf("report %+v", rep)
	}

	// 소속 집합이 같아도 한 항목의 근거가 바뀌면 정책 결론은 참고값으로 간다. 일괄 결론은 그 근거들을 보고 내린 것이다.
	e, f := item("e", "s"), item("f", "s")
	same := mergedSession(e, f)
	same.PolicyDecisions["s"] = "replace"
	nf := item("f", "s")
	nf.Removals = []int64{9}
	got, rep, err = review.Rereview(same, mergedSession(item("e", "s"), nf))
	if err != nil || got.PolicyDecisions["s"] != "" || got.PreviousPolicyDecisions["s"] != "replace" || rep.PoliciesMoved != 1 {
		t.Errorf("a changed member kept the policy conclusion: %v %v %+v %v", got.PolicyDecisions, got.PreviousPolicyDecisions, rep, err)
	}

	// 선언이 바뀌면 근거가 같아도 결론 전체가 참고값으로 간다.
	moved := mergedSession(item("a", "p"), item("b", "q"), item("d", "r"))
	moved.Merge.DeclarationDigest = "decl-2"
	got, rep, err = review.Rereview(prev, moved)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.DeclarationChanged || rep.Kept != 0 || rep.Moved != 3 || got.PolicyDecisions["p"] != "" || got.PreviousPolicyDecisions["p"] != "keep" {
		t.Errorf("a changed declaration should move every conclusion: %+v %v", rep, got.PolicyDecisions)
	}

	// 아무것도 바뀌지 않으면 서명까지 남는다.
	got, rep, err = review.Rereview(prev, mergedSession(item("a", "p"), item("b", "q"), item("d", "r")))
	if err != nil || rep.Changed() || got.Signature != "sig" || find(got, "b").Conclusion != "replace" || got.PolicyDecisions["q"] != "replace" {
		t.Errorf("nothing changed, yet %+v signature %q err %v", rep, got.Signature, err)
	}

	for _, tc := range []struct {
		what string
		edit func(*review.Session)
	}{
		{"규칙 판", func(s *review.Session) { s.RulesetVersion = "pqcota-enrich/v2+pqcaton-plan/v1" }},
		{"조직", func(s *review.Session) { s.Scope = "org://other" }},
		{"머지 기록", func(s *review.Session) { s.Merge = nil }},
	} {
		n := mergedSession(item("a", "p"))
		tc.edit(&n)
		if _, _, err := review.Rereview(prev, n); !errors.Is(err, review.ErrRereview) {
			t.Errorf("%s가 다른데 넘겼다: %v", tc.what, err)
		}
	}
	old := prev
	old.ScopePolicyDigestV1 = ""
	if _, _, err := review.Rereview(old, mergedSession(item("a", "p"))); !errors.Is(err, review.ErrRereview) || !errors.Is(err, review.ErrScopeChanged) {
		t.Errorf("정책 기록이 없는 세션을 넘겼다: %v", err)
	}
}

// IC-MG174 — **정책이 바뀐 세션도 재검토로 넘기고, 서명은 언제나 지운다(이슈 #15 결정 7).** 관리 여부가 바뀐 항목만 결론을 잃고 나머지는 결론과
// 계획 칸을 지킨다. 항목이 모두 그대로여도 서명은 남지 않아 다시 서명하기 전에는 확정할 수 없다. 넘긴 세션의 정책은 새 정책이다. 머지 세션과
// 결과 폴더 세션이 같다.
func TestRereviewUnderAnotherPolicy(t *testing.T) {
	for _, merged := range []bool{true, false} {
		sess := func(policy string, items ...review.Item) review.Session {
			sf := mergedSession(items...)
			sf.RulesetVersion, sf.ScopePolicyDigestV1 = review.RulesetVersion, policy // 관리 축은 계획 규칙 v3부터 근거다
			if !merged {
				sf.Merge = nil
			}
			return sf
		}
		managed := func(id, m string) review.Item {
			it := item(id, id)
			it.Managed = m
			return it
		}
		a, b := managed("a", string(reconcile.Managed)), managed("b", string(reconcile.Managed))
		a.Conclusion, a.Plan, b.Conclusion = "replace", true, "keep"
		prev := sess("policy-1", a, b)
		prev.PolicyDecisions["a"], prev.PolicyDecisions["b"] = "replace", "keep"
		prev.Reviewer, prev.Signature = "kim", "sig"

		got, rep, err := review.Rereview(prev, sess("policy-2", managed("a", string(reconcile.Managed)), managed("b", string(reconcile.ExcludedByPolicy))))
		if err != nil || !rep.PolicyChanged || rep.Kept != 1 || rep.Moved != 1 || got.ScopePolicyDigestV1 != "policy-2" || got.Signature != "" {
			t.Fatalf("merged %v: %+v signature %q policy %s: %v", merged, rep, got.Signature, got.ScopePolicyDigestV1, err)
		}
		if x, y := got.Items[0], got.Items[1]; x.Conclusion != "replace" || !x.Plan || y.Conclusion != "" || y.Previous == nil || y.Previous.Conclusion != "keep" ||
			got.PolicyDecisions["a"] != "replace" || got.PolicyDecisions["b"] != "" {
			t.Fatalf("merged %v: only b changed its management: %+v %v", merged, got.Items, got.PolicyDecisions)
		}

		got, rep, err = review.Rereview(prev, sess("policy-2", managed("a", string(reconcile.Managed)), managed("b", string(reconcile.Managed))))
		if err != nil || rep.Kept != 2 || rep.Moved != 0 || !rep.Changed() || !rep.SignatureDropped || got.Signature != "" || got.Reviewer != "kim" {
			t.Fatalf("merged %v: every item is the same, yet the approval is of the old policy: %+v %q %v", merged, rep, got.Signature, err)
		}
		if _, err := review.Finalize(got); err == nil {
			t.Fatalf("merged %v: finalized without signing again", merged)
		}
		if got, rep, err = review.Rereview(prev, sess("policy-1", managed("a", string(reconcile.Managed)), managed("b", string(reconcile.Managed)))); err != nil ||
			rep.Changed() || got.Signature != "sig" {
			t.Fatalf("merged %v: nothing changed: %+v %q %v", merged, rep, got.Signature, err)
		}
	}
}

// IC-MG53 — **화면의 다시 그리기(Carry)는 머지 기록이 다른 세션 위에 얹지 않는다.** 머지 세션을 결과 폴더로 다시 세운 세션에
// 얹으면 머지 기록이 사라져 확정 검사를 건너뛰고, 머지가 바뀐 뒤에 얹으면 근거가 바뀐 결론이 남는다. 저장된 세션을 그대로
// 돌려준다(규칙 판이 다를 때와 같다). 머지 기록이 같으면 전처럼 옮긴다.
func TestCarryDoesNotCrossMerges(t *testing.T) {
	a := item("a", "p")
	a.Conclusion = "keep"
	prev := mergedSession(a)
	prev.Signature = "sig"

	plain := review.Session{RulesetVersion: rules, SessionID: "s-new", PolicyDecisions: map[string]string{"p": ""}, Items: []review.Item{item("a", "p")}}
	if got := review.Carry(prev, plain); got.Merge == nil || got.SessionID != "s-1" {
		t.Errorf("a results-folder rebuild dropped the merge record: %+v", got.Merge)
	}
	moved := mergedSession(item("a", "p"))
	moved.Merge.Version = "mv-2"
	if got := review.Carry(prev, moved); got.Merge.Version != "mv-1" {
		t.Errorf("a newer merge was carried over without rereview: %+v", got.Merge)
	}
	same := mergedSession(item("a", "p"))
	same.SessionID = "s-new"
	if got := review.Carry(prev, same); got.SessionID != "s-1" || got.Items[0].Conclusion != "keep" || got.Signature != "sig" {
		t.Errorf("the same merge should carry as before: %+v", got)
	}
}

// IC-MG54 — **머지 세션에서는 근거가 하나도 없는 항목도 계획에 넣지 못한다(설계안 5.11 셋째 단계).** 근거마다 스냅샷 지문을
// 보는 검사만 두면 빈 근거 목록이 그대로 통과해, 스냅샷 참조가 없는 계획이 나간다. 확정(Finalize)과 남은 일(Pending)이 같은
// 사유(PlanNoSnapshot)로 막는다. 결과 폴더 세션은 전처럼 근거 없이도 계획에 넣고, 머지 세션도 스냅샷을 가리키는 근거가 있거나
// 계획에서 빼면 확정한다.
func TestMergedPlanItemWithoutEvidenceIsRefused(t *testing.T) {
	if _, err := review.Finalize(judgedSession()); err != nil {
		t.Fatalf("a results-folder session without evidence was refused: %v", err)
	}
	sf := judgedSession()
	sf.Merge = mergeRef()
	if _, err := review.Finalize(sf); err == nil || !strings.Contains(err.Error(), "no observed evidence") {
		t.Fatalf("a merged plan item without evidence was finalized or refused for another reason: %v", err)
	}
	pending := review.Pending(sf)
	if len(pending) != 1 || pending[0].Reason != decision.PlanNoSnapshot || pending[0].Subject != sf.Items[0].ID {
		t.Errorf("Pending does not list the missing snapshot: %+v", pending)
	}

	withSnap := judgedSession()
	withSnap.Merge = mergeRef()
	withSnap.Items[0].Sources = []review.EvidenceSource{{FindingID: "f-1", Fingerprint: "fp-1", SourceNodeID: "n1",
		SnapshotDigest: strings.Repeat("a", 64), SnapshotRuleset: "r"}}
	withSnap.Items[0].FindingID, withSnap.Items[0].Fingerprint = "f-1", "fp-1"
	if _, err := review.Finalize(withSnap); err != nil {
		t.Errorf("evidence pointing to a snapshot was refused: %v", err)
	}
	unplanned := judgedSession()
	unplanned.Merge = mergeRef()
	unplanned.Items[0].Plan = false
	if _, err := review.Finalize(unplanned); err != nil {
		t.Errorf("an item left out of the plan was refused: %v", err)
	}
}

// IC-MG164 — **근거마다의 관리 여부는 세션에 남고 근거 해시에 든다(이슈 #15 검토).** 관리 근거와 관리 여부를 모르는 근거가 함께 있는
// 자산은 MANAGED다. 모르던 근거가 관리로 확인되면 항목의 관리 축은 그대로지만 근거가 바뀐 것이라, 재검토에서 결론은 참고값으로 가고
// 서명은 지워진다. 그대로면 결론이 남는다. 세션 파일을 거쳐도 표지가 남고, 표지가 없는 근거의 해시는 앞 판과 같은 바이트다. 화면은 모르는
// 근거를 관리 근거로 세지 않는다.
func TestUnknownEvidenceIsPartOfTheBasis(t *testing.T) {
	key := reconcile.AssetKey{Org: "acme", NodeID: "web-01", Runtime: "openssl", Component: "libssl"}
	eng, err := reconcile.For("acme")
	if err != nil {
		t.Fatal(err)
	}
	of := func(unknown bool) (reconcile.Reconciled, review.Item) {
		t.Helper()
		rs, err := eng.Reconcile(nil, []reconcile.Observed{
			{Key: key, Evidence: "confirmed", FindingID: "f-1", Fingerprint: "fp-1", Snapshot: reconcile.SnapshotLocation{SourceNodeID: "n1"}},
			{Key: key, Evidence: "confirmed", FindingID: "f-2", Fingerprint: "fp-2", ManagementUnknown: unknown,
				Snapshot: reconcile.SnapshotLocation{SourceNodeID: "n1"}},
		}, nil, nil)
		if err != nil || len(rs) != 1 {
			t.Fatalf("%+v %v", rs, err)
		}
		return rs[0], review.ItemOf(rs[0], true)
	}
	r, was := of(true)
	_, now := of(false)
	if was.Managed != string(reconcile.Managed) || now.Managed != was.Managed || was.Sources[0].ManagementUnknown || !was.Sources[1].ManagementUnknown {
		t.Fatalf("was %+v, now %+v", was, now)
	}
	if view := reconcile.RenderView([]reconcile.Reconciled{r}); !strings.Contains(view, "managed by 1 source(s), 1 more of unknown management") {
		t.Fatalf("the view:\n%s", view)
	}
	was.Conclusion = "replace"
	prev := mergedSession(was)
	prev.Reviewer, prev.Signature = "kim", "sig"
	raw, err := review.Encode(prev)
	if err != nil {
		t.Fatal(err)
	}
	if prev, err = review.Decode(raw); err != nil || !prev.Items[0].Sources[1].ManagementUnknown {
		t.Fatalf("the session file lost it: %v %+v", err, prev.Items)
	}
	got, rep, err := review.Rereview(prev, mergedSession(now))
	if err != nil || rep.Moved != 1 || got.Signature != "" || got.Items[0].Conclusion != "" || got.Items[0].Previous == nil {
		t.Fatalf("the evidence became managed, yet %+v %+v %v", rep, got.Items, err)
	}
	_, same := of(true)
	if got, rep, err = review.Rereview(prev, mergedSession(same)); err != nil || rep.Kept != 1 || got.Signature != "sig" {
		t.Fatalf("nothing changed, yet %+v %v", rep, err)
	}
	if raw, err = review.Encode(mergedSession(now)); err != nil || strings.Contains(string(raw), "management_unknown") {
		t.Fatalf("a known source carries the mark: %v", err)
	}
}
