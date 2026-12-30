// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// 관측 노드를 선언 노드에 잇는 규칙. 결과 폴더 · 머지 · 머지 대상 고르기가 모두 이 파일의 [linkNode]를 쓴다. 이름이 들어온 순서(파일 순서,
// 기록 순서)로 답이 달라지지 않는다.

// NameClaim — 관측 노드의 이름 하나와, 그 이름이 이어지는 선언 노드.
type NameClaim struct{ Name, Node string }

// NameConflict — 관측 노드 하나의 이름들이 서로 다른 선언 노드로 이어진다. 노드 이름을 바꿨거나, 다른 때의 결과가 남아 있거나, machine-id가 같은
// 복제 장비일 때다. **어느 쪽인지 고르지 않는다**: 그 노드의 자산과 통신은 관측 id 그대로 남는다. 사람이 맞는 선언 노드의 observed_as에 그 id를
// 적으면 풀린다.
type NameConflict struct {
	NodeID string // 관측 id
	Claims []NameClaim
}

// Detail — 「id: 이름 → 선언 노드, …」.
func (c NameConflict) Detail() string {
	var cs []string
	for _, x := range c.Claims {
		cs = append(cs, x.Name+" → "+x.Node)
	}
	return c.NodeID + ": " + strings.Join(cs, ", ")
}

// NameConflictAdvice — 이름이 충돌한 노드가 어떻게 나오고 무엇을 하면 풀리는지.
const NameConflictAdvice = "the names in its results belong to different declared nodes, so it was linked to none of them. " +
	"Its assets and connections stay under the observed id, and one connection can appear as two edges with different grades. " +
	"Write the observed id in observed_as of the right node in the declaration"

// String — 명령이 읽는 문장.
func (c NameConflict) String() string { return fmt.Sprintf("%s (%s)", c.Detail(), NameConflictAdvice) }

// linkNode — 관측 id와 그 노드의 다른 이름들(results: 결과마다의 이름, 순서는 뜻이 없다)을 선언 노드에 맞댄다.
//
//  1. id가 선언의 이름이나 observed_as와 같으면 그 노드다. 다른 이름은 보지 않는다.
//  2. 다른 이름들이 선언 노드 하나로만 이어지면 그 노드다. 한 결과 안에서 fqdn이 이어지면 그것을 줄인 호스트명은
//     세지 않는다(더 짧아 덜 분명한 이름이다). **다른 결과의 이름은 빼지 않는다**: 줄인 것이 아니라 그 결과가 들고 온 다른 이름이다.
//  3. 둘 이상으로 이어지면 고르지 않고 claims에 담는다. 아무것도 이어지지 않으면 둘 다 비어 있다.
func linkNode(id string, results [][]string, nodes []decl.Node) (node string, claims []NameClaim) {
	// **이름이 관측 이름보다 우선한다.** 그리고 겹친 관측 이름은 먼저 적힌 노드가 가진다 —
	// 겹친다는 사실 자체는 `decl.Check`가 짚는다(ObservedAsTwice). 여기서 뒤에 적힌
	// 것으로 뒤집으면 같은 파일이 순서만 바뀌어도 자산이 다른 노드에 붙는다.
	fold := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	byName := map[string]string{}
	claim := func(key, name string) {
		if key = fold(key); key == "" {
			return
		}
		if _, taken := byName[key]; !taken {
			byName[key] = strings.TrimSpace(name)
		}
	}
	for _, n := range nodes {
		claim(n.Name, n.Name)
	}
	for _, n := range nodes {
		for _, a := range n.ObservedAs {
			claim(a, n.Name)
		}
	}
	if n, ok := byName[fold(id)]; ok {
		return n, nil
	}
	for _, names := range results {
		for _, s := range names {
			s = strings.TrimSpace(s)
			n, ok := byName[fold(s)]
			if !ok || slices.ContainsFunc(names, func(f string) bool {
				_, linked := byName[fold(f)]
				short, _, dotted := strings.Cut(fold(f), ".")
				return linked && dotted && short == fold(s)
			}) {
				continue
			}
			claims = append(claims, NameClaim{Name: s, Node: n})
		}
	}
	slices.SortFunc(claims, func(a, b NameClaim) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Node, b.Node)) })
	claims = slices.Compact(claims)
	if len(claims) == 0 {
		return "", nil
	}
	if slices.ContainsFunc(claims, func(c NameClaim) bool { return c.Node != claims[0].Node }) {
		return "", claims
	}
	return claims[0].Node, nil
}

// linksAny — 관측 노드가 선언 노드에 이어지거나, 이름이 충돌해 고르지 못한 노드인가. 충돌한 노드도 머지의 대상이다: 빼면 알릴 수 없다.
func linksAny(id string, results [][]string, nodes []decl.Node) bool {
	n, claims := linkNode(id, results, nodes)
	return n != "" || len(claims) > 0
}

// nodeLinker — 관측 id를 선언 노드의 이름으로 바꾸는 함수와, ids 가운데 이름이 충돌한 노드들(id 순). 이어지지 않거나 충돌하면 id 그대로다.
func nodeLinker(ids []string, names map[string][][]string, nodes []decl.Node) (func(string) string, []NameConflict) {
	var conflicts []NameConflict
	for _, id := range ids {
		if _, claims := linkNode(id, names[id], nodes); len(claims) > 0 {
			conflicts = append(conflicts, NameConflict{NodeID: id, Claims: claims})
		}
	}
	slices.SortFunc(conflicts, func(a, b NameConflict) int { return cmp.Compare(a.NodeID, b.NodeID) })
	return func(id string) string {
		if n, _ := linkNode(id, names[id], nodes); n != "" {
			return n
		}
		return id
	}, conflicts
}

// ResolveAssetNode — 관측 결과 하나가 **선언의 어느 노드**의 것인가.
//
// 자산 대조는 노드 이름이 글자 그대로 같아야 맞는다. 그런데 collector는 자기가 붙인
// id(`node:<해시>`)나 호스트명으로 보낸다 — 이름이 서로 다르면 선언한 자산은 전부 미관측으로,
// 관측된 자산은 전부 UNDECLARED로 올라온다. **막히지 않고 그럴듯하게 틀린다.**
//
// 그래서 봉투가 들고 온 이름들(대상 노드 id · fqdn · 짧은 호스트명 · machine-id)을 선언의
// 이름 및 「관측 이름」(`observed_as`)과 맞대 본다. 대소문자는 가리지 않는다 — 호스트명은
// 오는 길에 대소문자가 곧잘 바뀐다.
//
// **어디에도 안 걸리거나 이름들이 서로 다른 선언 노드에 걸리면 관측이 부른 이름을 그대로 쓴다.** 화면이 그 이름으로
// UNDECLARED를 올리므로, 사람이 그것을 보고 「관측 이름」에 적어 넣을 수 있다. 여기서 억지로 하나를 고르면 남의 노드 자산이 붙는다.
//
// **한 노드의 결과가 여럿이면 결과마다 답이 다를 수 있다.** 대조([BuildWith] · [FromMerge])는 그 노드의 모든 결과의 이름을 모아 잇는다.
func ResolveAssetNode(res *discoveryv1.CollectionResult, nodes []decl.Node) string {
	id := res.GetEnvelope().GetTargetNodeId()
	if n, _ := linkNode(id, [][]string{merge.NodeNames(res)}, nodes); n != "" {
		return n
	}
	return id
}
