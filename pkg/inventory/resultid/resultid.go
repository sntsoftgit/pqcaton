// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package resultid — 원천 결과 식별. pqcota v0.21.0의 원장(history.ObservationLedger)은 받은 결과 하나를 (정준화 규칙, 해시)로
// 식별한다. 상류는 이 계산을 공개 함수로 내지 않았다(ingest 안의 비공개 함수). 그래서 같은 식을 여기 둔다. 규칙 이름이 같다는
// 것만으로는 같은 값이 보장되지 않는다(같은 이름 아래 정규화 구현이 바뀔 수 있다). 그래서 상류로 적재한 뒤 원장에서 읽은
// 식별자와 이 계산이 같은지를 시험이 잰다(IC-S30, 메모리 저장소와 Postgres). 상류가 공개 함수를 내면 그것으로 바꾼다.
//
// 다른 것을 들여오지 않는 작은 패키지로 둔다. upstream은 보고서 · 판정을 들여오므로, 머지(merge)가 upstream을 들여오면
// 머지 기반 대조(report)와 순환한다. upstream은 이 패키지를 별칭으로 다시 낸다.
package resultid

import (
	"crypto/sha256"
	"fmt"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/sign"
)

// HashRule — 이 계산이 따르는 상류 규칙의 이름(history.ResultHashRule). 상류가 이름을 바꾸면 시험이 막는다.
const HashRule = "pqcota-result-canonical/v1"

// ID — 원천 결과 하나의 식별. 상류 원장의 (hash_rule, result_hash)와 같다.
type ID struct {
	HashRule string
	Hash     string
}

// Of — 결과 하나의 원천 결과 식별: sha256(sign.Canonical(r)). 서명 필드는 들어가지 않으므로 같은 내용을 다른 키로 서명한
// 결과는 같은 식별이다.
func Of(r *discoveryv1.CollectionResult) ID {
	return ID{HashRule: HashRule, Hash: fmt.Sprintf("%x", sha256.Sum256(sign.Canonical(r)))}
}
