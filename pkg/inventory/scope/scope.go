// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package scope — 자산 스코프 거버넌스 (설계 §1.6).
//
// **규칙의 정의와 판정은 pqcota의 코드가 한다.** pqcota의 `kscope.AssetPolicy`가 규칙 형식이고,
// 어느 자산이 관리 대상인지도 그 코드가 정한다. pqcaton은 적재할 때가 아니라 읽을 때 활성 정책으로 부른다(이슈 #15). 이 패키지는 그것을 재구현하지 않는다 —
// pqcota 타입을 그대로 쓰고, 그 위에 **조직에서만 필요한 것**을 얹는다:
//
//   - 계층 상속 — 조직 → 환경 → 노드군을 겹친다
//   - 변경 리뷰 — 무엇이 늘고 줄었는지 골라 리뷰-확정 상태기계에 태운다
//   - 배포 — 확정된 정책을 pqcota의 집행기가 읽는 CSV로 낸다
//
// **「이 자산은 안 본다」는 결정은 감사 대상이다.** 혼자 쓰면 자기 책임이지만 조직은
// 누가·언제·왜 뺐는지 남겨야 한다 — 사고 뒤에 "왜 이게 인벤토리에 없었나"에 답해야 하기
// 때문이다. 그 기록은 판정 원장(`decision`)이 맡는다.
package scope

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	// pqcota의 스코프 커널. **우리 패키지와 이름이 같아 별칭을 둔다** — 규칙 형식과 판정은
	// 저쪽에 있고, 여기는 그 위의 거버넌스만 둔다.
	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
)

// Layer — 정책 계층 하나. 조직 → 환경(prod/dev) → 노드군 순으로 겹친다.
//
// 이름은 **일괄 판정의 기준**이다(§3.4) — 한 계층에서 온 규칙들은 한 번에 판정된다. 수천 대를
// 규칙 한 줄씩 승인하는 리뷰는 끝나지 않는다.
type Layer struct {
	Name  string
	Rules []kscope.AssetRule
}

// Merge — 계층을 준 순서대로 이어 붙인다.
//
// **상속 규칙을 따로 만들지 않는다.** pqcota가 이미 "매치되는 마지막 규칙이 결정"이라고
// 정해 두었으므로, 상위를 앞에 하위를 뒤에 두면 그대로 하위 우선이 된다 — 판정 규칙이
// 세상에 하나만 존재한다. 우리가 잠금을 따로 두면 내려보낸 CSV를 pqcota가 집행한 결과와
// 우리 화면이 어긋난다.
//
// 하위가 상위의 제외를 include로 되돌릴 수 있다는 뜻이기도 하다. **그것을 막는 자리는
// 여기가 아니라 리뷰-확정 관문이다** — 하위 정책 변경도 승인을 거친다.
func Merge(layers ...Layer) *kscope.AssetPolicy {
	p := &kscope.AssetPolicy{}
	for _, l := range layers {
		p.Rules = append(p.Rules, l.Rules...)
	}
	return p
}

// Change — 정책 변경 하나. 리뷰가 다루는 단위다.
type Change struct {
	Layer string           // 어느 계층에서 왔나. 일괄 판정의 기준
	Rule  kscope.AssetRule //
	Added bool             // true=이번에 생김, false=이번에 사라짐

	// Audited — 결론 없이는 확정할 수 없는 변경인가.
	//
	// **exclude 추가가 그것이다.** 인벤토리에서 빼는 결정이라, 나중에 "왜 이게 인벤토리에
	// 없었나"에 답할 수 있어야 한다. 규칙이 사라지는 쪽(제외를 거두는 것)은 인벤토리가
	// 넓어지는 방향이라 같은 무게가 아니다.
	Audited bool
}

// Diff — 지금 쓰는 정책과 제안된 계층 합본을 견줘 **바뀐 것만** 낸다.
//
// 전부를 매번 다시 승인하게 하면 아무도 안 본다(델타 리뷰와 같은 이유다). 규칙의 동일성은
// [RuleID]가 정하고, note는 동일성에서 뺀다 — 설명을 고쳤다고 재승인을 받을 일은 아니다.
func Diff(base *kscope.AssetPolicy, layers []Layer) []Change {
	old := map[string]bool{}
	if base != nil {
		for _, r := range base.Rules {
			old[RuleID(r)] = true
		}
	}
	now := map[string]string{} // 규칙 id → 어느 계층
	var order []string
	for _, l := range layers {
		for _, r := range l.Rules {
			id := RuleID(r)
			if _, seen := now[id]; !seen {
				order = append(order, id)
			}
			now[id] = l.Name
		}
	}

	byID := map[string]kscope.AssetRule{}
	for _, l := range layers {
		for _, r := range l.Rules {
			byID[RuleID(r)] = r
		}
	}

	var out []Change
	for _, id := range order {
		if old[id] {
			continue
		}
		r := byID[id]
		out = append(out, Change{Layer: now[id], Rule: r, Added: true, Audited: r.Exclude})
	}
	// 사라진 규칙. 정렬해서 내는 것은 base의 순서가 계층과 무관하기 때문이다.
	var gone []string
	if base != nil {
		for _, r := range base.Rules {
			if _, still := now[RuleID(r)]; !still {
				gone = append(gone, RuleID(r))
				byID[RuleID(r)] = r
			}
		}
	}
	sort.Strings(gone)
	for _, id := range gone {
		out = append(out, Change{Layer: LayerRemoved, Rule: byID[id], Added: false})
	}
	return out
}

// LayerRemoved — 사라진 규칙이 묶이는 자리. **계층 이름 자리에 들어가는 값이라 코드다** —
// 화면이 보는 사람의 말로 옮긴다.
const LayerRemoved = "(removed)"

// RuleID — 규칙 하나의 동일성. 판정 원장의 대상 키가 된다.
//
// **note는 넣지 않는다.** 사람이 읽으라고 붙인 설명이라, 문구를 다듬었다고 같은 규칙이
// 다른 규칙으로 보여서는 안 된다. 빈 칸은 pqcota와 같이 `*`로 읽는다.
//
// **node 칸이 있는 규칙은 다른 형식이다**(pqcota v0.27.0). 옛 형식은 늘 `include:` · `exclude:`로 시작하므로, node 규칙은
// [NodeRuleIDPrefix]로 시작하는 JSON 배열 `[동작, 런타임, 라이브러리, 앱 키, node]`로 쓴다. 옛 형식 뒤에 덧붙이면 앱 키에 그
// 글자가 든 옛 규칙과 같은 문자열이 될 수 있다. JSON은 칸 경계가 섞이지 않는다. node는 빈 값만 「모든 노드」이고 `*`는 실제 노드
// ID라 `*`로 바꾸지 않는다.
//
// **런타임이나 라이브러리 칸에 `/`가 든 규칙도 다른 형식이다**([QuotedRuleIDPrefix]와 JSON 배열 `[동작, 런타임, 라이브러리, 앱 키]`).
// 옛 형식은 칸을 `/`로 이으므로, 라이브러리 `a/`에 앱 키 `b`인 규칙과 라이브러리 `a`에 앱 키 `/b`인 규칙이 같은 문자열이 된다. 그러면
// [Diff]가 둘을 바꾼 것을 놓치고 [Review]가 한쪽의 승인을 다른 쪽의 것으로 읽는다. 앞의 두 칸에 `/`가 없으면 앱 키에 `/`가 들어도
// 경계가 하나로 정해지므로 옛 형식을 그대로 쓴다. 그런 규칙은 판정 원장의 대상 키가 이어진다.
func RuleID(r kscope.AssetRule) string {
	act := "include"
	if r.Exclude {
		act = "exclude"
	}
	if r.Node != "" {
		b, err := json.Marshal([5]string{act, star(r.Runtime), star(r.Lib), star(r.AppKey), r.Node})
		if err != nil {
			panic(err) // 문자열 배열은 실패하지 않는다
		}
		return NodeRuleIDPrefix + string(b)
	}
	cells := [4]string{act, star(r.Runtime), star(r.Lib), star(r.AppKey)}
	if strings.Contains(cells[1], "/") || strings.Contains(cells[2], "/") {
		b, err := json.Marshal(cells)
		if err != nil {
			panic(err) // 문자열 배열은 실패하지 않는다
		}
		return QuotedRuleIDPrefix + string(b)
	}
	return joinedRuleID(cells)
}

// joinedRuleID — 칸을 `/`로 이은 옛 형식.
func joinedRuleID(c [4]string) string { return fmt.Sprintf("%s:%s/%s/%s", c[0], c[1], c[2], c[3]) }

// QuotedRuleIDPrefix — node 칸이 없고 런타임이나 라이브러리 칸에 `/`가 든 규칙의 동일성 표지. 옛 형식의 첫머리와 겹치지 않는다.
const QuotedRuleIDPrefix = "rule/v1:"

// ambiguousRuleID — [QuotedRuleIDPrefix] 규칙이 v0.44.0까지 쓰던 동일성. 그런 규칙이 아니면 빈 값이다. 다른 규칙과 겹칠 수 있어, 이 키의
// 기록은 그 규칙에 관한 것인지 알 수 없다.
func ambiguousRuleID(id string) string {
	raw, ok := strings.CutPrefix(id, QuotedRuleIDPrefix)
	var c [4]string
	if !ok || json.Unmarshal([]byte(raw), &c) != nil {
		return ""
	}
	return joinedRuleID(c)
}

// NodeRuleIDPrefix — node 칸이 있는 규칙의 동일성 표지. 옛 형식의 첫머리(`include:` · `exclude:`)와 겹치지 않는다.
const NodeRuleIDPrefix = "node-rule/v1:"

// mayHideAnotherRule — 옛 형식의 동일성 id를 규칙 하나로 되돌릴 수 없는가. 칸 셋을 `/` 둘로 잇는 형식이라, `/`가 더 있으면 어디가 칸의 경계인지
// 정해지지 않는다. 지금 판의 id는 앞의 두 칸에 `/`가 없을 때만 이 형식이므로 이 물음은 v0.44.0까지 쓴 id에만 뜻이 있다.
func mayHideAnotherRule(id string) bool {
	return (strings.HasPrefix(id, "include:") || strings.HasPrefix(id, "exclude:")) && strings.Count(id, "/") > 2
}

func star(s string) string {
	if strings.TrimSpace(s) == "" {
		return "*"
	}
	return s
}

// WriteCSV — 확정된 정책을 **pqcota의 집행기가 읽는 형식 그대로** 낸다.
//
// `pqcaton-decide activate-scope`가 이 파일을 활성 정책으로 적는다. 우리 형식을 따로 만들면 「거버넌스가 확정한
// 정책을 pqcota가 집행한다」가 코드로는 거짓이 된다.
//
// node 칸이 있는 규칙이 하나라도 있으면 여섯 칸 헤더(`action,runtime,lib,app_key,note,node`)로 쓴다. pqcota는 그 헤더일 때만
// node를 읽는다. 없으면 그 전처럼 다섯 칸이다. 쉼표가 든 note는 CSV 규칙대로 따옴표로 감싼다(pqcota v0.27.0은 다섯째 칸 뒤의
// 값을 거절한다).
func WriteCSV(w io.Writer, p *kscope.AssetPolicy) error {
	if p == nil {
		p = &kscope.AssetPolicy{}
	}
	withNode := HasNodeRules(p)
	cw := csv.NewWriter(w)
	header := []string{"action", "runtime", "lib", "app_key", "note"}
	if withNode {
		header = append(header, "node")
	}
	if err := cw.Write(header); err != nil {
		return err
	}
	for _, r := range p.Rules {
		act := "include"
		if r.Exclude {
			act = "exclude"
		}
		row := []string{act, r.Runtime, r.Lib, r.AppKey, r.Note}
		if withNode {
			row = append(row, r.Node)
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// HasNodeRules — 정책에 node 칸이 있는 규칙이 있는가. 이런 정책은 읽는 쪽(pqcota-ingest · pqcaton)이 모두 pqcota v0.27.0 이상이어야
// 뜻대로 집행된다. 그 전 판은 node 칸을 버리고 그 규칙을 모든 노드에 건다.
func HasNodeRules(p *kscope.AssetPolicy) bool {
	if p == nil {
		return false
	}
	for _, r := range p.Rules {
		if r.Node != "" {
			return true
		}
	}
	return false
}
