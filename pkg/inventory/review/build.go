// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// 이 파일은 **관측 결과에서 리뷰 세션을 세우는 일** 하나만 한다.
//
// 명령(`pqcaton-decide open -results`)과 화면(`pqcaton-ui`)이 같은 세션을 만들어야 한다.
// 따로 계산하면 화면에서 본 UNDECLARED와 명령이 올린 리뷰 큐가 달라지고, 사람이 본 것과
// 판정하는 것이 어긋난다 — 오류가 아니라 그럴듯한 결과가 나오는 자리다.
package review

import (
	"fmt"
	"os"
	"sort"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

// Built — 세운 세션과, 그것을 세우며 알게 된 것.
type Built struct {
	Session Session
	// Assets — 대조 결과 전체. 콘솔 표(`-view`)가 쓴다.
	Assets []reconcile.Reconciled
	// Warnings — 세션은 나왔지만 사람이 알아야 하는 것.
	//
	// **찍지 않고 돌려준다.** 명령은 표준오류로 내고 화면은 알림 상자에 넣는다 — 여기서
	// 찍어 버리면 화면에서는 아무도 못 본다. 그리고 **문장이 아니라 값이다** — 명령에는
	// 영어로, 화면에는 보는 사람의 말로 적는다.
	Warnings []Warning
	// Org — 실제로 쓴 조직. 선언이 말한 것일 수 있다.
	Org string
	// Confirmed · Undeclared · Unobserved — 한 줄 요약에 쓴다.
	Confirmed, Undeclared, Unobserved int
	// Nodes — 관측된 노드 수.
	Nodes int
	// Unabsorbed — 머지 기반([FromMerged])에서만: 대상 노드의 pqcota 이력에 있으나 흡수하지 않은 관측의 수. 0이 아니면 확정할
	// 수 없고([CheckMerge]) 입력 전환 회차도 열 수 없다([CheckMergeRound]).
	Unabsorbed int
	// Unreprocessed — 머지 기반에서만: 다시 처리할 수 있는데 하지 않은 흡수 관측의 수(이슈 #15). 막는 것은 Unabsorbed와 같다.
	Unreprocessed int
}

// Warning — 세션은 나왔지만 사람이 알아야 하는 것 하나.
type Warning struct {
	Code   string
	Count  int
	Detail string
}

const (
	WarnDeclProblems     = "declaration_has_problems"
	WarnUnreadableResult = "result_unreadable"
	// WarnNameConflict — 관측 노드의 이름들이 서로 다른 선언 노드로 이어져 잇지 않았다. Detail은 report.NameConflict.Detail이다.
	WarnNameConflict = "node_name_conflict"
)

// English — 명령이 읽는 문장. **여기가 영어의 유일한 자리다.**
func (w Warning) English() string {
	switch w.Code {
	case WarnDeclProblems:
		// **화면은 어느 자리인지 말하지 않는다** — 선언 화면은 적는 자리다. 어느 자리인지는
		// `pqcaton-report`가 파일 안쪽 표기로 알린다.
		return fmt.Sprintf("%d places where the declaration does not add up — `pqcaton-report` names them", w.Count)
	case WarnUnreadableResult:
		return "skipped (unreadable): " + w.Detail
	case WarnNameConflict:
		return w.Detail + " (" + report.NameConflictAdvice + ")"
	}
	return w.Code
}

// LoadAssetPolicy — 자산 스코프 정책 파일(scope-assets.csv)을 읽는다. 빈 경로면 정책 없음(nil).
// 상류와 같은 파서다 — 다르게 읽으면 같은 파일이 두 가지로 판정된다.
func LoadAssetPolicy(path string) (*scope.AssetPolicy, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening the asset scope: %w", err)
	}
	defer f.Close()
	return scope.LoadAssetPolicy(f)
}

// FromResults — 모아 둔 관측 결과와 선언으로 리뷰 세션을 세운다.
//
// **대조는 `report`가 한다.** 대조 화면이 보는 것과 같은 계산이다.
func FromResults(resultsDir string, d decl.Declaration, orgName string) (*Built, error) {
	return FromResultsWith(resultsDir, d, orgName, nil)
}

// FromResultsWith — 자산 스코프 정책을 걸어 세운다. 정책은 관리 · 제외만 정하고, 근거가 가리키는 스냅샷은 정책 없이 적재한 것이다
// (`report.BuildWith`).
func FromResultsWith(resultsDir string, d decl.Declaration, orgName string, policy *scope.AssetPolicy) (*Built, error) {
	if _, err := orgFor(d, orgName); err != nil {
		return nil, err
	}
	r, err := report.BuildWith(resultsDir, d, policy)
	if err != nil {
		return nil, err
	}
	b, err := FromReport(r, d, orgName)
	if err != nil {
		return nil, err
	}
	// 대조에 건 그 정책의 지문을 세션에 박는다. 확정이 다시 읽은 정책과 견준다.
	b.Session.ScopePolicyDigestV1 = invscope.PolicyDigest(policy)
	return b, nil
}

// orgFor — 세션의 조직. **선언에 조직이 적혀 있다.** 따로 주지 않았으면 선언의 것을 쓰고, 둘이
// 다르면 세우지 않는다.
func orgFor(d decl.Declaration, orgName string) (string, error) {
	if orgName == "" || orgName == decl.DefaultOrg {
		orgName = d.OrgOrDefault()
	}
	if d.Org != "" && d.Org != orgName {
		return "", fmt.Errorf("the declaration belongs to organization %q but reconciliation was asked for %q", d.Org, orgName)
	}
	return orgName, nil
}

// FromReport — 이미 만든 대조 결과로 세운다. 화면은 요청 하나에서 대조를 한 번만 하고, 대조 화면 ·
// 단계 카드 · 리뷰 큐가 그 결과를 함께 쓴다. r은 d와 같은 선언 · 같은 정책으로 만든 것이어야 한다.
func FromReport(r *report.Result, d decl.Declaration, orgName string) (*Built, error) {
	if r.IsReplay() {
		return nil, merge.ErrReplayReadOnly
	}
	orgName, err := orgFor(d, orgName)
	if err != nil {
		return nil, err
	}
	out := &Built{Org: orgName}
	// **앞뒤가 안 맞으면 알린다.** 노드↔IP가 틀리면 CONFIRMED여야 할 것이 UNDECLARED로 올라온다.
	if p := decl.Check(d); len(p) > 0 {
		out.Warnings = append(out.Warnings, Warning{Code: WarnDeclProblems, Count: len(p)})
	}
	for _, sk := range r.Skipped {
		out.Warnings = append(out.Warnings, Warning{Code: WarnUnreadableResult, Detail: sk})
	}
	for _, c := range r.NameConflicts {
		out.Warnings = append(out.Warnings, Warning{Code: WarnNameConflict, Detail: c.Detail()})
	}
	autopass, queue := reconcile.BuildReviewQueue(r.Assets)

	sf := Session{Note: Note, Scope: "org://" + orgName, PolicyDecisions: map[string]string{},
		RulesetVersion: RulesetVersion, SessionID: NewSessionID()}
	for _, it := range queue {
		item := ItemOf(it.Rec, it.Mandatory)
		sf.Items = append(sf.Items, item)
		if _, ok := sf.PolicyDecisions[item.Policy]; !ok {
			sf.PolicyDecisions[item.Policy] = ""
		}
	}
	// 자동통과도 항목이다 - 판정은 요구하지 않지만 계획 칸을 든다. 순서는 ID 순으로 고정한다.
	for _, a := range autopass {
		sf.Autopass = append(sf.Autopass, ItemOf(a, false))
	}
	sort.Slice(sf.Autopass, func(i, j int) bool { return sf.Autopass[i].ID < sf.Autopass[j].ID })

	out.Session, out.Assets, out.Nodes = sf, r.Assets, len(r.SeenBy)
	out.Confirmed, out.Undeclared, out.Unobserved = r.Counts()
	return out, nil
}

// Carry — 다시 세운 세션에 **사람이 적은 것을 옮긴다.**
//
// 관측이 갱신되면 리뷰 큐도 갱신되어야 하지만, 그때마다 판정을 처음부터 다시 적게 하면
// 아무도 화면을 안 쓴다. 항목 동일성(ID)과 정책 이름을 식별자로 옮긴다.
//
// **정책에 못 보던 항목이 생겼으면 그 정책의 일괄 결론을 지운다.** 일괄 판정은 「이 정책의
// 항목들을 보고 내린 결론」인데, 새 항목은 사람이 본 적이 없다 — 그대로 두면 방금 나타난
// UNDECLARED가 누가 승인한 적 없는 근거를 달고 확정을 통과한다. 서명도 지운다: 서명은 그
// 큐에 대한 것이다.
//
// **리뷰 항목과 자동통과를 합쳐 ID로 찾는다.** 확신이 0.8을 넘나들면 같은 자산이 두 컬렉션
// 사이를 옮겨 다닌다 - 어느 컬렉션에 있었는지는 보지 않고, 사람이 고른 계획 칸은 따라간다.
// 쓰는 자리는 [update]다: [All]이 준 복사본에 쓰면 아무 일도 일어나지 않는다.
//
// 옛 식별자 목록(LegacyAutopass)은 새 세션에 같은 ID의 구조화 후보가 있으면 그것으로 치환된
// 셈이다(새 세션이 이미 들고 있다). 없으면 목록에 남기고 계획 불가를 알린다 - 알리지 않고 지우지 않는다.
func Carry(prev, next Session) Session {
	// **상류 규칙 판이 다르면 옮기지 않고 저장된 세션을 그대로 돌려준다.** 자산 ID와 스냅샷 지문이 다른 규칙으로
	// 셈해져, 옛 결론을 새 근거에 옮기면 사람이 본 적 없는 근거가 판정된 것처럼 된다. 결론이 차면 그 항목은
	// 「판정됨」이라 서명만 넣어도 확정을 지나간다. 저장된 세션은 옛 규칙 판을 그대로 들고 있으므로 확정이
	// [ErrRulesetChanged]로 막고, 화면은 그 파일을 다시 쓰지 않는다. 넘어가는 길은 새 회차다.
	if prev.RulesetVersion != "" && UpstreamRuleset(prev.RulesetVersion) != UpstreamRuleset(next.RulesetVersion) {
		return prev
	}
	// **자산 스코프 정책 지문이 다르거나 저장된 세션에 없으면 옮기지 않는다.** 규칙 판과 같은 기준이다. 정책이 다르면
	// 관리 대상과 스냅샷 지문이 달라져, 옛 결론이 사람이 본 적 없는 근거에 붙는다. 지문이 없는 옛 세션은 어떤 정책으로
	// 판정했는지 모르므로 빈 정책으로 읽지 않는다. 넘어가는 길은 기준선 회차나 정책 전환 회차다. 지문은 의미 지문이라
	// note · 공백만 바뀐 정책은 같다.
	if prev.ScopePolicyDigestV1 != next.ScopePolicyDigestV1 {
		return prev
	}
	// **머지 기록이 다르면 옮기지 않는다**(설계안 5.11). 머지 세션을 결과 폴더로 다시 세운 세션에 얹으면 머지 기록이 사라져
	// 확정 검사를 건너뛰고, 머지가 바뀐 뒤에 얹으면 근거가 바뀐 항목의 결론이 그대로 남는다. 넘어가는 길은 재검토([Rereview])다.
	if !sameMergeRef(prev.Merge, next.Merge) {
		return prev
	}
	// 정책의 출처와 조직은 지우지 않는다. 다시 세운 쪽이 적지 않았다고 지우면, 활성 정책으로 판정한 세션이 파일의 정책으로 한 것이 된다.
	if next.PolicySource == "" {
		next.PolicySource = prev.PolicySource
	}
	if next.Org == "" {
		next.Org = prev.Org
	}
	was := map[string]Item{}
	for _, it := range All(prev) {
		was[it.ID] = it
	}
	gained := map[string]bool{}
	for _, it := range next.Items {
		if _, seen := was[it.ID]; !seen {
			gained[it.Policy] = true
		}
	}
	for _, it := range All(next) {
		old, seen := was[it.ID]
		if !seen {
			continue
		}
		// 사람이 고른 것을 다 옮긴다. 하나라도 빠뜨리면 다시 열 때마다 검토자가 같은 선택을
		// 되풀이하게 되고, 그러다 놓친 칸이 확정에서 막힌다.
		update(&next, it.ID, func(n *Item) {
			n.Conclusion = old.Conclusion
			n.Plan = old.Plan
			n.Level = old.Level
			n.Kind = old.Kind
			n.TargetAlgorithm = old.TargetAlgorithm
			n.FIPS = old.FIPS
			n.Config = old.Config
			n.RollbackNote = old.RollbackNote
			// 확인은 목록째 옮긴다. 지금 목록과 다르면 확정이 무효로 읽는다(InstallationsConfirmedNow).
			n.InstallationsConfirmed = append([]string(nil), old.InstallationsConfirmed...)
			n.PerInstallation = old.PerInstallation
			// 자리의 확인도 옮긴다. 조각이나 관측 목록이 달라졌으면 확정이 무효로 읽는다(RequireJCAPlace).
			n.ProviderClass, n.JCAPlaceConfirmed = old.ProviderClass, old.JCAPlaceConfirmed
			n.Previous = old.Previous
			n.Pre, n.Activate = old.Pre, old.Activate
			n.Deactivate, n.Restart = old.Deactivate, old.Restart
		})
	}
	present := map[string]bool{}
	for _, it := range All(next) {
		present[it.ID] = true
	}
	for _, id := range prev.LegacyAutopass {
		if !present[id] {
			next.LegacyAutopass = append(next.LegacyAutopass, id)
		}
	}
	for pol := range next.PolicyDecisions {
		if gained[pol] {
			continue
		}
		if v, ok := prev.PolicyDecisions[pol]; ok {
			next.PolicyDecisions[pol] = v
		}
	}
	next.Reviewer = prev.Reviewer
	// 규칙 전환 · 정책 회차의 참고값과 기록은 다시 세워도 남는다. 화면은 읽을 때마다 다시 세운다. 정책 회차 기록
	// (ScopeChange)을 빠뜨리면 03이 그 회차의 근거(운영자 진술인지)를 보이지 못하고, 화면이 세션을 다시 쓰면 기록이 사라진다.
	next.PreviousPolicyDecisions, next.RulesetChange = prev.PreviousPolicyDecisions, prev.RulesetChange
	next.ScopeChange, next.MergeChange = prev.ScopeChange, prev.MergeChange
	// **세션의 동일성을 옮긴다.** 다시 연 것은 같은 세션이다 — 계획 id와 원장 행이 이 값으로
	// 이어지므로, 다시 열 때마다 바뀌면 원장에 같은 세션의 판정이 여러 id로 흩어진다.
	// 앞 세션에 id가 없으면(옛 빌드가 연 것) 새로 만든 것을 그대로 둔다 — 빈 값을 옮겨 오면
	// 확정에서 다시 열라며 막히는데, 지금 여는 것이 곧 그 「다시 열기」다.
	if prev.SessionID != "" {
		next.SessionID = prev.SessionID
	}
	// **근거가 달라지면 서명은 남지 않는다.** 서명은 「이 근거를 이 규칙으로 보고 승인했다」는
	// 뜻이다. 사람이 적은 것은 참고값으로 옮기되(위), 승인만은 옮기지 않는다.
	//
	// 무엇이 근거인지는 [BasisOf] 하나가 정한다. 전에는 여기서 ID와 상태만 비교해서, 같은
	// 규칙 아래 관측이 달라진 것을 통째로 놓쳤다 — 상류의 `finding_id`는 자산 동일성이라
	// 버전이 오르고 강화 판정이 달라져도 그대로이기 때문이다. 델타 리뷰는 걸리는데 승인
	// 서명은 살아남는 상태가 그 자리에서 났다.
	if sameBasis(prev, next) {
		next.Signature = prev.Signature
	}
	return next
}

// sameBasis — 두 세션이 같은 근거 위에 서 있나.
//
// 규칙 판을 따로 한 번 더 보는 것은 **큐가 비었을 때** 때문이다. 항목이 하나도 없으면
// 항목별 비교는 전부 참이라, 규칙이 바뀌어도 서명이 살아남는다.
//
// **자리(index)가 아니라 ID로 맞춘다.** 항목이 컬렉션을 옮기면 길이가 둘 다 달라지고 자리도
// 어긋난다. ID 집합이 다르거나 같은 ID의 근거가 다르면 다른 근거다. 자동통과의 근거만 바뀌어도
// 서명이 무효다 - 그 항목도 계획에 들어갈 수 있다.
func sameBasis(prev, next Session) bool {
	if prev.RulesetVersion != next.RulesetVersion || prev.BasisRule() != next.BasisRule() {
		return false
	}
	a, b := All(prev), All(next)
	if len(a) != len(b) {
		return false
	}
	was := map[string]string{}
	for _, it := range a {
		was[it.ID] = prev.Basis(it)
	}
	for _, it := range b {
		h, ok := was[it.ID]
		if !ok || h != next.Basis(it) {
			return false
		}
	}
	return true
}
