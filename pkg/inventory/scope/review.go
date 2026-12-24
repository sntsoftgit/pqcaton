// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package scope

import (
	"fmt"
	"sort"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// Excluded — 정책이 뺀 자산 하나.
//
// **pqcota는 제외분을 세기만 한다**(`Snapshot.ExcludedByScope`) — 잡음을 거르는 것이 목적이라
// 그것으로 충분하다. 거버넌스는 셈이 아니라 **이름**이 필요하다. 사고 뒤에 "왜 이게
// 인벤토리에 없었나"에 답하려면 무엇이 어느 규칙으로 빠졌는지 말할 수 있어야 한다.
type Excluded struct {
	Node     string
	Runtime  string
	Asset    string
	Evidence string // confirmed | inferred-high | inferred-low | "" (unknown)

	// Rule — 이 자산을 뺀 규칙의 ID([RuleID]). 승인은 규칙에 남으므로 재검토([Review])가 이 값으로 승인을 찾는다.
	Rule string

	// StillObserved — 지금도 관측되는가.
	//
	// **여기 있는 것은 전부 그렇다.** 관측된 finding을 정책에 통과시켜 걸러낸 것이므로,
	// 이 목록은 곧 **실재하는데 우리가 안 보고 있는 것**이다. 그래서 재검토 대상이다.
	StillObserved bool
}

// ExcludedFrom — 한 노드의 관측 finding을 정책에 통과시켜 **빠지는 것을 이름으로** 낸다.
//
// 판정은 pqcota의 `Managed`가 한다 — 여기서 glob을 다시 구현하면 내려보낸 CSV를 pqcota가
// 집행한 결과와 우리 화면이 어긋난다.
func ExcludedFrom(p *kscope.AssetPolicy, node string, findings []*discoveryv1.Finding) []Excluded {
	var out []Excluded
	for _, f := range findings {
		if p.Managed(node, f) { // node는 결과의 대상 노드 ID다(정책의 node 칸과 같은 기준)
			continue
		}
		rt, asset := name(f)
		if rt == "" {
			continue // 우리가 이름을 붙일 수 없는 런타임은 세지 않는다
		}
		out = append(out, Excluded{
			Node: node, Runtime: rt, Asset: asset,
			Evidence: evidence(f.GetEvidenceStrength()), Rule: excludedBy(p, node, f), StillObserved: true,
		})
	}
	return out
}

// excludedBy — 정책이 뺀 자산 f를 실제로 뺀 규칙의 ID. 상류는 일치하는 마지막 규칙을 따르므로, 빠진 자산이면 그 규칙은 뒤에서부터 처음
// 일치하는 exclude다(더 뒤에 일치하는 include가 있으면 빠지지 않았다). include 하나만 든 정책은 일치하지 않아도 관리 대상이라 답하므로
// 건너뛴다. 일치 여부는 규칙 하나만 든 정책으로 상류에 묻는다. glob을 다시 구현하지 않는다.
func excludedBy(p *kscope.AssetPolicy, node string, f *discoveryv1.Finding) string {
	for i := len(p.Rules) - 1; i >= 0; i-- {
		if r := p.Rules[i]; r.Exclude && !(&kscope.AssetPolicy{Rules: []kscope.AssetRule{r}}).Managed(node, f) {
			return RuleID(r)
		}
	}
	return ""
}

// Subject — 이 제외 자산을 가리키는 키. `reconcile`의 자산 키와 같은 모양이다. 사람이 읽는 이름이고 승인을 찾는 키가 아니다([Excluded.Rule]).
func (e Excluded) Subject() string { return e.Node + "/" + e.Runtime + "/" + e.Asset }

func (e Excluded) before(o Excluded) bool {
	if a, b := e.Subject(), o.Subject(); a != b {
		return a < b
	}
	return e.Rule < o.Rule
}

// ReviewItem — 제외분 재검토 큐의 한 줄.
type ReviewItem struct {
	Excluded
	// Reason — 왜 지금 다시 보라는가.
	Reason string
}

// 재검토 사유. **문장이 아니라 코드다** — 명령에는 영어로, 화면에는 보는 사람의 말로 적는다.
const (
	ReasonNeverJudged = "never_judged"
	ReasonStale       = "approval_stale"
	// ReasonWithdrawn — 그 규칙의 마지막 기록이 철회다. 다시 넣은 것을 승인한 기록이 없다.
	ReasonWithdrawn = "approval_withdrawn"
	// ReasonUnverifiable — v0.44.0까지의 기록뿐이라 추가 승인인지 철회인지, 또는 어느 규칙의 기록인지 알 수 없다.
	ReasonUnverifiable = "approval_unverifiable"
)

// EnglishReason — 명령이 읽는 문장. **여기가 영어의 유일한 자리다.**
func EnglishReason(code string) string {
	switch code {
	case ReasonNeverJudged:
		return "no judgment ever approved this exclusion"
	case ReasonStale:
		return "the approval is stale — things may have changed while it was set aside"
	case ReasonWithdrawn:
		return "the approval of this rule was withdrawn, and it was not approved again"
	case ReasonUnverifiable:
		return "the record of this rule is from v0.44.0 or earlier and cannot tell whether this rule was added or withdrawn; approve it again"
	}
	return code
}

// ExcludedFromResults — 관측 결과 전부에서 **정책이 뺀 자산**을 모은다.
//
// 명령(`pqcaton-scope review`)과 화면이 같은 계산을 써야 한다 — 따로 계산하면 화면에서 본
// 「안 보고 있는 것」과 명령이 세는 것이 어긋난다.
func ExcludedFromResults(p *kscope.AssetPolicy, results []*discoveryv1.CollectionResult) ([]Excluded, error) {
	var out []Excluded
	for _, res := range results {
		node := res.GetEnvelope().GetTargetNodeId()
		fs, err := normalize.DeriveFindings(res, "", "")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", node, err)
		}
		out = append(out, ExcludedFrom(p, node, fs)...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].before(out[j]) })
	return out, nil
}

// Review — 제외된 자산을 스코프 확정이 남긴 원장과 맞대어 **다시 봐야 할 것만** 낸다.
//
// **제외는 영구 면제가 아니다.** 한 번 뺀 자산이 그대로 잊히면, 그 사이 그 자산이 위험해져도
// 인벤토리는 아무 말도 하지 않는다 — 「제외 ≠ 부재」가 적재 시점에만 참이고 시간 축에서는
// 거짓이 되는 자리다.
//
// **승인은 자산이 아니라 자산을 뺀 규칙([Excluded.Rule])에서 찾는다.** 사람이 승인한 것이 그 규칙이다. 같은 원장에 그 자산의
// 판정(pqcaton-decide close)이 있어도 제외의 승인이 아니다. 그 규칙의 마지막 기록이 정한다: 추가 승인이면 ttl을 넘겼는지 보고,
// 철회면 승인이 없는 것이며, 종류가 없는 기록(v0.44.0까지)은 추가인지 철회인지 알 수 없어 다시 확인받는다. 다른 규칙과 겹칠 수 있던
// 옛 키([ambiguousRuleID])에 종류 없는 기록이 있을 때도 그렇다. 어느 규칙을 승인한 것인지 알 수 없다. 그 키에 종류가 적힌 기록은 이
// 판이 다른 규칙에 관해 쓴 것이므로 보지 않는다.
//
// 유효한 승인은 그대로 둔다 — 매번 전부 올리면 아무도 안 본다. prior는 오래된 것부터다.
func Review(ex []Excluded, prior []decision.Judgment, now, ttlSeconds int64) []ReviewItem {
	latest := map[string]decision.Judgment{}
	kindless := map[string]bool{}
	for _, j := range prior {
		switch j.Kind() {
		case decision.RecordScopeAdded, decision.RecordScopeRemoved, decision.RecordJudgment:
			latest[j.Subject] = j
			if j.Kind() == decision.RecordJudgment {
				kindless[j.Subject] = true
			}
		}
	}

	var out []ReviewItem
	for _, e := range ex {
		reason := ReasonNeverJudged
		if j, ok := latest[e.Rule]; ok && e.Rule != "" {
			switch j.Kind() {
			case decision.RecordScopeRemoved:
				reason = ReasonWithdrawn
			case decision.RecordScopeAdded:
				reason = ""
				if now-j.DecidedAt > ttlSeconds {
					reason = ReasonStale
				}
			default:
				reason = ReasonUnverifiable
			}
		} else if kindless[ambiguousRuleID(e.Rule)] {
			reason = ReasonUnverifiable
		}
		if reason != "" {
			out = append(out, ReviewItem{Excluded: e, Reason: reason})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].before(out[j].Excluded) })
	return out
}

func name(f *discoveryv1.Finding) (runtime, asset string) {
	switch f.GetCryptoRuntime() {
	case commonv1.CryptoRuntime_CRYPTO_RUNTIME_OPENSSL:
		return reconcile.RuntimeOpenSSL, f.GetOpenssl().GetLib()
	case commonv1.CryptoRuntime_CRYPTO_RUNTIME_JCA:
		return reconcile.RuntimeJCA, reconcile.ComponentJCA
	case commonv1.CryptoRuntime_CRYPTO_RUNTIME_WIN_CNG:
		return reconcile.RuntimeCNG, reconcile.ComponentCNG
	}
	return "", ""
}

func evidence(e commonv1.EvidenceStrength) string {
	switch e {
	case commonv1.EvidenceStrength_EVIDENCE_STRENGTH_CONFIRMED:
		return "confirmed"
	case commonv1.EvidenceStrength_EVIDENCE_STRENGTH_INFERRED_HIGH:
		return "inferred-high"
	case commonv1.EvidenceStrength_EVIDENCE_STRENGTH_INFERRED_LOW:
		return "inferred-low"
	}
	return ""
}
