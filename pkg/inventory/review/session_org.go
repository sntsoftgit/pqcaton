// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review

import (
	"errors"
	"fmt"
	"strings"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
)

// PolicySourceActive — [Session.PolicySource]의 값: 기록 저장소의 활성 정책으로 판정했다.
const PolicySourceActive = "active"

// ErrSessionOrg — 준 조직이 세션의 조직과 다르다.
var ErrSessionOrg = errors.New("the session belongs to another organization")

// OrgName — 세션이 적은 조직. 적지 않은 세션(이 칸이 생기기 전에 이 기계를 스캔한 세션)이면 빈 값이다.
func (sf Session) OrgName() string {
	if o, ok := strings.CutPrefix(sf.Scope, "org://"); ok {
		return o
	}
	return sf.Org
}

// OrgFor — 세션을 다루는 명령이 쓸 조직. **하나로 정해 정책 조회 · 근거 검사 · 고정 기록 · 영수증 · 판정 원장에 같은 값을 쓴다.** 세션의 것이
// 먼저이고, given(명시한 조직)이 그와 다르면 ErrSessionOrg다. 세션이 적지 않았으면 given, 그것도 비면 기본 조직이다.
func (sf Session) OrgFor(given string) (string, error) {
	own := sf.OrgName()
	switch {
	case own == "" && given == "":
		return decl.DefaultOrg, nil
	case own == "":
		return given, nil
	case given != "" && given != own:
		return "", fmt.Errorf("%w: the session is of %q and -org is %q", ErrSessionOrg, own, given)
	}
	return own, nil
}
