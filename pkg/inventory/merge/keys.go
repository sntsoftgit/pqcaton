// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

// NodeKeysPrefix — 노드마다 처리 조건이 다를 때 대표 키의 표지. 상류 처리 조건(16진수 64자)과 겹치지 않는다.
const NodeKeysPrefix = "pqcaton-processing-nodes/v1:"

// Keys — 머지를 읽는 조건: 규칙 판과 정책, 그리고 그것으로 계산한 노드별 상류 처리 조건(pqcota v0.27.0부터 정책의 node 칸 때문에
// 노드마다 다를 수 있다).
//
// 관리 · 제외는 검출 기록에 보존한 값에 정책을 걸어 정한다(이슈 #15). 상류 처리 조건은 판정 값이 없는 옛 기록을 읽는 데만 쓴다.
//
// Default는 node 규칙이 가리키지 않는 노드의 키이고, ByNode는 Default와 다른 노드만 담는다. node 규칙이 없는 정책이면 ByNode가
// 비고 Default는 v0.38.0까지 쓰던 처리 조건과 같은 값이다(상류가 그렇게 맞췄다). 노드는 상류가 쓰는 원천 노드 ID(결과의
// target_node_id)다. 선언의 표시 이름이 아니다.
type Keys struct {
	Default string            `json:"default"`
	ByNode  map[string]string `json:"by_node,omitempty"`

	ruleset string             // 비면 이 빌드가 링크한 규칙 판
	policy  *scope.AssetPolicy // 정책 없음이면 nil
	known   bool               // 정책을 안다. 처리 조건만 받은 것(SingleKey)은 정책 없음의 조건일 때만 안다
}

// SingleKey — 모든 노드가 pk 하나인 처리 조건. 시험이 쓴다. 처리 조건에서 정책을 되살릴 수는 없으므로, pk가 「정책 없음」의 처리
// 조건이 아니면 판정 값이 있는 자산의 관리 여부는 「확인할 수 없음」이 된다. 정책이 있으면 [CurrentKeys]를 쓴다.
func SingleKey(pk string) Keys {
	return Keys{Default: pk, known: pk == normalize.ProcessingKey(normalize.RulesetVersion, "", nil)}
}

// KeysOf — 규칙 판 ruleset과 정책 pol(nil이면 정책 없음)의 노드별 처리 조건. 상류 normalize.ProcessingKey와 같은 값이다.
func KeysOf(ruleset string, pol *scope.AssetPolicy) Keys {
	k := Keys{Default: normalize.ProcessingKey(ruleset, "", pol), ruleset: ruleset, policy: pol, known: true}
	if pol == nil {
		return k
	}
	for node := range pol.NamedNodes() {
		if pk := normalize.ProcessingKey(ruleset, node, pol); pk != k.Default {
			if k.ByNode == nil {
				k.ByNode = map[string]string{}
			}
			k.ByNode[node] = pk
		}
	}
	return k
}

// CurrentKeys — 이 빌드가 링크한 규칙 판과 정책 pol의 처리 조건.
func CurrentKeys(pol *scope.AssetPolicy) Keys { return KeysOf(normalize.RulesetVersion, pol) }

// Ruleset — 규칙 판.
func (k Keys) Ruleset() string {
	if k.ruleset == "" {
		return normalize.RulesetVersion
	}
	return k.ruleset
}

// PolicyDigest — 정책의 적용 지문(scope.PolicyDigest). 정책을 모르면 처리 조건을 대신 적는다. 실제 지문과 겹치지 않는다.
func (k Keys) PolicyDigest() string {
	if !k.known {
		return "unknown-policy:" + k.Representative()
	}
	return invscope.PolicyDigest(k.policy)
}

// For — 노드 node의 처리 조건.
func (k Keys) For(node string) string {
	if pk, ok := k.ByNode[node]; ok {
		return pk
	}
	return k.Default
}

// Uniform — 모든 노드의 처리 조건이 같다.
func (k Keys) Uniform() bool { return len(k.ByNode) == 0 }

// Representative — 처리 조건을 값 하나로 나타낸다. 모든 노드가 같으면 그 키 자체라서 v0.38.0까지의 세션 · 머지 버전 · 판단
// 지문과 바이트가 같다. 노드마다 다르면 [NodeKeysPrefix]에 Default와 정렬한 「노드 = 키」 목록의 SHA-256을 붙인다.
func (k Keys) Representative() string {
	if k.Uniform() {
		return k.Default
	}
	var b strings.Builder
	b.WriteString("default\x00" + k.Default + "\n")
	for _, n := range slices.Sorted(maps.Keys(k.ByNode)) {
		b.WriteString("node\x00" + n + "\x00" + k.ByNode[n] + "\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return NodeKeysPrefix + hex.EncodeToString(sum[:])
}

// NodeMap — 기록에 남기는 노드별 키(Default와 다른 노드만). 모든 노드가 같으면 nil이다.
func (k Keys) NodeMap() map[string]string {
	if k.Uniform() {
		return nil
	}
	return maps.Clone(k.ByNode)
}
