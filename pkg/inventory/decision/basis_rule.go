// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package decision

import (
	"errors"
	"fmt"
)

// 판정 행의 근거 계산식 판(설계안 5.11 셋째 단계). 근거 해시는 세션에 따라 다른 계산식으로 센다. 결과 폴더 · 이 기계
// 스캔으로 연 세션은 옛 계산식(빈 값)이고, 머지 기반 세션은 [BasisRuleMergeV1]이다. 행에 이 판을 남겨 두어야 델타가
// 다른 계산식의 해시끼리 견주는 입력 실수를 「근거가 모두 바뀌었다」로 내지 않고 잡는다.

// BasisRuleMergeV1 — 머지 기반 세션의 근거 계산식 판. review.BasisRuleMergeV1과 같은 값이다(review가 이것을 쓴다).
const BasisRuleMergeV1 = "pqcaton-basis/merge-v1"

// ErrBasisRule — 이 빌드가 모르는 근거 계산식 판이다. 읽거나 쓰면 다른 식의 해시를 같은 식으로 견주게 된다.
var ErrBasisRule = errors.New("unknown judgment basis rule")

// CheckBasisRule — 이 빌드가 아는 판인가. 빈 값(옛 계산식)과 [BasisRuleMergeV1]만 안다.
func CheckBasisRule(rule string) error {
	if rule == "" || rule == BasisRuleMergeV1 {
		return nil
	}
	return fmt.Errorf("%w: %q (this build knows the results-folder rule and %s)", ErrBasisRule, rule, BasisRuleMergeV1)
}

// ErrBasisRuleMismatch — 델타가 견줄 판정 행과 지금 세션의 근거 계산식이 다르다. 견주면 바뀌지 않은 근거도 모두 바뀐
// 것으로 나온다.
var ErrBasisRuleMismatch = errors.New("the judgments were recorded under another basis rule")

// CheckDeltaRule — [DeltaReview]가 실제로 견줄 판정 행(대상별 최신 판정 가운데 지금 근거에 대상이 있는 것)의 계산식이
// 지금 세션의 계산식 rule과 같은지 본다. 견주지 않는 과거 행은 보지 않는다. 계산식을 바꾼 뒤 새로 판정한 원장(옛 판정과
// 새 판정이 섞인 원장)도 최신 판정이 맞으면 통과한다.
func CheckDeltaRule(prior []Judgment, currentBasis map[string]string, rule string) error {
	n, other := 0, ""
	for _, j := range LatestPerSubject(prior) {
		if _, compared := currentBasis[j.Subject]; !compared || j.BasisRule == rule {
			continue
		}
		if n == 0 {
			other = j.BasisRule
		}
		n++
	}
	if n == 0 {
		return nil
	}
	return fmt.Errorf("%w: %d judgment(s) were recorded under %s, the current session counts %s",
		ErrBasisRuleMismatch, n, ruleName(other), ruleName(rule))
}

// ruleName — 사람이 읽을 계산식 이름. 빈 값은 결과 폴더 · 이 기계 스캔의 계산식이다.
func ruleName(rule string) string {
	if rule == "" {
		return "the results-folder rule"
	}
	return rule
}
