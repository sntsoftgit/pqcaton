// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package resultid — 원천 결과 식별. pqcota 원장(history.ObservationLedger)은 받은 결과 하나를 (해시 규칙, 해시)로 식별한다.
// 계산은 상류 공개 함수(history.ResultHash)를 그대로 부른다. pqcota v0.26.1부터 새로 받는 결과는 v2 규칙이고, 그 전에 저장된
// 행은 v1 규칙 그대로 남는다. 상류는 같은 결과를 다시 받으면 v1 행에도 잇는다. 그래서 원장을 볼 수 있는 자리는 [Resolve]로
// 상류와 같은 순서로 식별을 고른다.
//
// 다른 pqcaton 패키지를 들여오지 않는 작은 패키지로 둔다. upstream은 보고서 · 판정을 들여오므로, 머지(merge)가 upstream을
// 들여오면 머지 기반 대조(report)와 순환한다. upstream은 이 패키지를 별칭으로 다시 낸다.
package resultid

import (
	"bytes"
	"fmt"
	"time"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/sign"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// HashRule — 새로 받는 원천 결과의 해시 규칙(history.ResultHashRule, v2).
const HashRule = history.ResultHashRule

// HashRuleV1 — pqcota v0.26.0까지 저장된 원천 결과의 해시 규칙(history.ResultHashRuleV1).
const HashRuleV1 = history.ResultHashRuleV1

// ID — 원천 결과 하나의 식별. 상류 원장의 (hash_rule, result_hash)와 같다.
type ID struct {
	HashRule string
	Hash     string
}

// Of — 결과 하나의 새 규칙(v2) 식별. 원장을 볼 수 없는 자리, 그리고 아직 저장되지 않은 결과의 식별이다. 서명 필드는 들어가지
// 않으므로 같은 내용을 다른 키로 서명한 결과는 같은 식별이다.
func Of(r *discoveryv1.CollectionResult) ID {
	return must(HashRule, r)
}

// OfV1 — 결과 하나의 옛 규칙(v1) 식별.
func OfV1(r *discoveryv1.CollectionResult) ID {
	return must(HashRuleV1, r)
}

// OfRule — 규칙 rule로 계산한 식별. 모르는 규칙이면 오류다.
func OfRule(rule string, r *discoveryv1.CollectionResult) (ID, error) {
	h, err := history.ResultHash(rule, r)
	if err != nil {
		return ID{}, err
	}
	return ID{HashRule: rule, Hash: h}, nil
}

func must(rule string, r *discoveryv1.CollectionResult) ID {
	id, err := OfRule(rule, r)
	if err != nil {
		panic(err) // 이 패키지가 고른 두 규칙은 상류가 안다
	}
	return id
}

// Lookup — 원장에서 원천 결과 행 하나를 읽는다. 없으면 (nil, nil). history.ObservationLedger.SourceResult와 같다.
type Lookup func(rule, hash string) (*history.SourceResult, error)

// ErrConflict — 고른 원장 행과 받은 결과가 해시는 같은데 내용(v2 정준형)이 다르다. 상류 적재라면 history.ErrSourceConflict로
// 그 노드를 쓰지 않는 경우다. errors.Is(err, history.ErrSourceConflict)도 참이다.
var ErrConflict = fmt.Errorf("%w (pqcaton)", history.ErrSourceConflict)

// ConflictError — [ErrConflict]의 자세한 내용. 결과 본문은 담지 않는다.
type ConflictError struct {
	NodeID   string
	Stored   ID
	StoredAt time.Time
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("%s: node %s, stored %s:%s (first kept %s)", ErrConflict.Error(), e.NodeID, e.Stored.HashRule, e.Stored.Hash,
		e.StoredAt.UTC().Format(time.RFC3339))
}

func (e *ConflictError) Unwrap() error { return ErrConflict }

// Resolve — 받은 결과 r의 원장 식별을 상류 적재(history.resolveAliases)와 같은 순서로 고른다.
//
//  1. v2 해시의 행이 있으면 그 행.
//  2. 없고 v1 해시의 행이 있으면 그 v1 행.
//  3. 둘 다 없으면 v2 식별이고 stored는 false다.
//
// 1이든 2든 행을 고르면 저장된 결과와 받은 결과를 v2 정준형으로 맞댄다. 다르면 *ConflictError다. 해시가 같다는 것만으로 같은
// 결과로 보지 않는다(v1 해시는 다른 결과가 같을 수 있고, 저장된 행이 바뀌었을 수도 있다).
func Resolve(r *discoveryv1.CollectionResult, lookup Lookup) (id ID, stored bool, err error) {
	v2 := Of(r)
	row, err := lookup(v2.HashRule, v2.Hash)
	if err != nil {
		return ID{}, false, err
	}
	if row == nil {
		v1 := OfV1(r)
		if row, err = lookup(v1.HashRule, v1.Hash); err != nil {
			return ID{}, false, err
		}
	}
	if row == nil {
		return v2, false, nil
	}
	got := ID{HashRule: row.HashRule, Hash: row.Hash}
	if row.Result == nil || !bytes.Equal(sign.CanonicalV2(row.Result), sign.CanonicalV2(r)) {
		return ID{}, false, &ConflictError{NodeID: r.GetEnvelope().GetTargetNodeId(), Stored: got, StoredAt: row.StoredAt}
	}
	return got, true, nil
}
