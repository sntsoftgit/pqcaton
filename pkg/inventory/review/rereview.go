// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review

import (
	"errors"
	"fmt"
	"slices"
)

// ErrRereview — 재검토로 넘길 수 없는 두 세션이다. 규칙 판이 다르거나 입력의 종류(머지 · 결과 폴더)가 다르면 새 회차의 일이고, 정책
// 기록이 없는 세션은 기준선 회차의 일이다.
var ErrRereview = errors.New("rereview")

// RereviewReport — 재검토가 무엇을 그대로 두고 무엇을 참고값으로 옮겼는지.
type RereviewReport struct {
	DeclarationChanged bool // 선언 지문이 바뀌어 결론 전체를 참고값으로 옮겼다
	MergeChanged       bool // 머지 버전 · 처리 조건 · 대상 노드가 바뀌었다
	PolicyChanged      bool // 자산 스코프 정책의 적용 지문이 바뀌었다. 항목이 모두 그대로여도 서명은 지운다(이슈 #15)
	Kept               int  // 근거가 같아 결론과 계획 칸을 그대로 둔 항목
	Moved              int  // 근거가 바뀌어 사람의 값을 참고값으로 옮긴 항목
	New                int  // 새로 오른 항목
	Gone               int  // 다시 센 머지에서 빠진 항목
	PoliciesKept       int
	PoliciesMoved      int
	SignatureDropped   bool
}

// Changed — 무엇이든 바뀌었나. 바뀌었으면 서명은 남지 않는다.
func (r RereviewReport) Changed() bool {
	return r.DeclarationChanged || r.MergeChanged || r.PolicyChanged || r.Moved > 0 || r.New > 0 || r.Gone > 0 || r.PoliciesMoved > 0
}

// Rereview — 세션 prev를 같은 세션 id로 다시 센 next 위에 옮긴다(설계안 5.11 셋째 단계). 둘 다 머지 기반이거나 둘 다 결과 폴더
// 기반이어야 한다. [Carry]와 다른 점은
// **근거가 바뀐 항목의 결론을 옮기지 않는 것**이다. Carry는 화면이 같은 입력을 다시 그릴 때의 넘김이라 결론을 그대로 두고 서명만
// 지운다. 재검토는 머지가 바뀐 뒤의 넘김이라, 사람이 본 적 없는 근거에 결론이 붙으면 그 항목은 「판정됨」으로 확정을 지나간다.
//
//   - 항목: 근거 지문([Session.Basis])이 같으면 결론과 계획 칸을 그대로 둔다. 다르면 사람의 값을 참고값(Previous)으로 옮기고
//     현재 칸은 비운다. 새 항목은 비어 있다.
//   - 정책 결론: 정책이 그대로이고, 그 정책에 속한 판정 항목의 집합이 같고, 그 항목의 근거 지문이 모두 같을 때만 그대로 둔다.
//     아니면 PreviousPolicyDecisions로 옮긴다. 일괄 결론은 그 집합을 보고 내린 것이다.
//   - 선언 지문이 바뀌면 결론 전체를 참고값으로 옮긴다. 선언은 판정의 기준이라, 같은 근거라도 다른 기준으로 본 것이 된다.
//     결과 폴더 세션은 선언 지문을 적지 않으므로 항목의 상태(근거 지문에 든다)로만 드러난다.
//   - 무엇이든 바뀌면 서명을 지운다. 검토자 이름은 남긴다.
//
// 정책이 다른 세션도 넘긴다(이슈 #15 결정 7). 관리 여부는 근거 지문에 들어 있어 그것이 바뀐 항목만 결론을 잃는다. next가 활성 정책으로
// 세운 것인지는 부르는 쪽이 본다. 규칙 판이 다르거나 prev에 정책 기록이 없으면 넘기지 않는다(새 회차 · 기준선 회차의 일이다).
func Rereview(prev, next Session) (Session, RereviewReport, error) {
	var rep RereviewReport
	if (prev.Merge == nil) != (next.Merge == nil) {
		return prev, rep, fmt.Errorf("%w: the session and what it is reconciled against again are not of the same kind (the merge, or a results folder); "+
			"changing the input to the merge is a new round (new-round -merged)", ErrRereview)
	}
	if prev.Scope != next.Scope {
		return prev, rep, fmt.Errorf("%w: the session is of %s and the reconciliation is of %s", ErrRereview, prev.Scope, next.Scope)
	}
	if prev.RulesetVersion != next.RulesetVersion {
		return prev, rep, fmt.Errorf("%w: the session was judged under %s and the tool now runs %s; open a new round (new-round)",
			ErrRereview, prev.RulesetVersion, next.RulesetVersion)
	}
	if prev.ScopePolicyDigestV1 == "" {
		return prev, rep, fmt.Errorf("%w: %w", ErrRereview, &ScopeChanged{Lock: ScopeLockBaseline})
	}
	rep.PolicyChanged = prev.ScopePolicyDigestV1 != next.ScopePolicyDigestV1
	if prev.Merge != nil {
		rep.DeclarationChanged = prev.Merge.DeclarationDigest != next.Merge.DeclarationDigest
		rep.MergeChanged = prev.Merge.Version != next.Merge.Version || prev.Merge.ProcessingKey != next.Merge.ProcessingKey ||
			!slices.Equal(prev.Merge.Nodes, next.Merge.Nodes)
	}

	out := next
	out.SessionID, out.Reviewer, out.Signature = prev.SessionID, prev.Reviewer, ""
	out.Items = append([]Item(nil), next.Items...)
	out.Autopass = append([]Item(nil), next.Autopass...)
	out.RulesetChange, out.ScopeChange, out.MergeChange = prev.RulesetChange, prev.ScopeChange, prev.MergeChange

	was := map[string]Item{}
	for _, it := range All(prev) {
		was[it.ID] = it
	}
	same := map[string]bool{} // 근거가 같고 선언도 같은 항목
	for _, it := range All(out) {
		old, seen := was[it.ID]
		if !seen {
			rep.New++
			continue
		}
		delete(was, it.ID)
		if !rep.DeclarationChanged && prev.Basis(old) == out.Basis(it) {
			same[it.ID] = true
			rep.Kept++
			update(&out, it.ID, func(n *Item) { keepHuman(n, old) })
			continue
		}
		if hasHumanValues(old) {
			rep.Moved++
			p := previousOf(old, prev)
			update(&out, it.ID, func(n *Item) { n.Previous = &p })
		} else if old.Previous != nil {
			update(&out, it.ID, func(n *Item) { n.Previous = old.Previous })
		}
	}
	rep.Gone = len(was)
	for _, id := range prev.LegacyAutopass {
		if !slices.ContainsFunc(All(out), func(it Item) bool { return it.ID == id }) {
			out.LegacyAutopass = append(out.LegacyAutopass, id)
		}
	}

	out.PolicyDecisions = map[string]string{}
	for pol := range next.PolicyDecisions {
		out.PolicyDecisions[pol] = ""
	}
	out.PreviousPolicyDecisions = nil
	for pol, c := range prev.PreviousPolicyDecisions {
		setPrevPolicy(&out, pol, c)
	}
	for pol, c := range prev.PolicyDecisions {
		if c == "" {
			continue
		}
		if _, still := out.PolicyDecisions[pol]; still && !rep.DeclarationChanged && samePolicyMembers(prev, out, pol, same) {
			out.PolicyDecisions[pol] = c
			rep.PoliciesKept++
			continue
		}
		setPrevPolicy(&out, pol, c)
		rep.PoliciesMoved++
	}
	if prev.Signature != "" && rep.Changed() {
		rep.SignatureDropped = true
	}
	if !rep.Changed() {
		out.Signature = prev.Signature
	}
	return out, rep, nil
}

// keepHuman — 근거가 같은 항목에 사람이 적은 값을 그대로 옮긴다. [Carry]가 옮기는 칸과 같다.
func keepHuman(n *Item, old Item) {
	n.Conclusion, n.Plan, n.Level, n.Kind = old.Conclusion, old.Plan, old.Level, old.Kind
	n.TargetAlgorithm, n.FIPS, n.Config, n.RollbackNote = old.TargetAlgorithm, old.FIPS, old.Config, old.RollbackNote
	n.InstallationsConfirmed = append([]string(nil), old.InstallationsConfirmed...)
	n.PerInstallation, n.Previous = old.PerInstallation, old.Previous
	n.ProviderClass, n.JCAPlaceConfirmed = old.ProviderClass, old.JCAPlaceConfirmed
	n.Pre, n.Activate, n.Deactivate, n.Restart = old.Pre, old.Activate, old.Deactivate, old.Restart
}

func setPrevPolicy(sf *Session, pol, c string) {
	if sf.PreviousPolicyDecisions == nil {
		sf.PreviousPolicyDecisions = map[string]string{}
	}
	sf.PreviousPolicyDecisions[pol] = c
}

// samePolicyMembers — 정책 pol에 속한 판정 항목의 집합이 두 세션에서 같고, 그 항목이 모두 근거가 같은가.
func samePolicyMembers(prev, next Session, pol string, same map[string]bool) bool {
	members := func(sf Session) []string {
		var ids []string
		for _, it := range sf.Items {
			if it.Policy == pol {
				ids = append(ids, it.ID)
			}
		}
		slices.Sort(ids)
		return ids
	}
	a, b := members(prev), members(next)
	if !slices.Equal(a, b) {
		return false
	}
	for _, id := range b {
		if !same[id] {
			return false
		}
	}
	return true
}
