// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package decision

import (
	"errors"
	"fmt"
	"strings"
)

// Missing — 확정을 막은 것 하나.
//
// **문장이 아니라 값이다.** 같은 거절을 명령은 영어로 내고 화면은 보는 사람의 말로
// 내야 한다 — 여기에 문장을 담으면 그 둘 중 하나는 남의 말로 뜬다.
type Missing struct {
	// Code — [MissingReviewer] | [MissingSignature] | [MissingConclusion] | [MissingPlanField].
	Code string
	// Subject · Detail — 무엇이 빠졌나. 항목 id와, 그 항목을 알아볼 곁말(상태·계층).
	Subject, Detail string
	// Reason — [MissingPlanField]의 사유 코드(Plan*). 화면은 Detail(영어 문장)이 아니라 이것으로 말을 고른다.
	Reason string
}

// 계획 칸 거절의 사유. PlanL3 뒤에는 빠진 칸 이름(activation.activate 등)이 붙는다.
const (
	PlanExcluded = "excluded"
	// PlanManagementUnknown — 관리 여부를 현재 정책으로 확인할 수 없는 자산이다(이슈 #15).
	PlanManagementUnknown = "management-unknown"
	PlanNoLevel           = "no-level"
	PlanBadLevel          = "bad-level"
	PlanNoKind            = "no-kind"
	PlanBadKind           = "bad-kind"
	PlanNoTarget          = "no-target"
	// PlanInstallsUnconfirmed — 설치가 둘 이상인데 「전부에 적용」을 지금 목록으로 확인하지 않았다.
	PlanInstallsUnconfirmed = "installs-unconfirmed"
	// PlanPerInstallation — 설치마다 다른 조치를 골랐다. 이 판은 표현하지 못한다.
	PlanPerInstallation = "per-installation"
	// PlanNoSnapshot — 머지 기반 세션에서 근거의 상류 스냅샷을 댈 수 없다(현재 처리 조건으로 재현해 흡수한 관측이 없거나 그
	// 스냅샷을 상류에서 읽을 수 없다). 계획이 「어느 스냅샷 상태에서 나온 조치인가」를 답하지 못한다.
	PlanNoSnapshot = "no-snapshot"
	PlanL3         = "l3:"
	// PlanJCA — L3의 JCA provider 주입인데 조각이 provider를 바르게 등록하지 않는다(이슈 #19). 뒤에 까닭의 코드(jcareg.Problem*)가 붙는다.
	PlanJCA = "jca:"
	// PlanJCAPlaceUnconfirmed — 조각의 번호를 노드의 java.security와 견주었다는 확인이 없거나, 지금 조각 · 관측 목록의 것이 아니다.
	PlanJCAPlaceUnconfirmed = "jca-place-unconfirmed"
)

const (
	// MissingSignature · MissingReviewer — 서명 · 승인자가 비었다. 확정은 둘 다 요구하고([Approval]), 빈 칸만 알린다.
	//
	// **거절문은 실제로 빈 칸만 말해야 한다.** 승인자를 채웠는데 「승인자와 서명」이라고 하면, 그 사람은
	// 무엇을 더 채워야 하는지 알 수 없다.
	MissingSignature = "signature"
	MissingReviewer  = "reviewer"
	// MissingApproval — 앞 판(v0.39.0까지)의 자산 스코프 세션이 「승인자와 서명」을 한데 알리던 코드. 더는 내지 않는다.
	// 그 코드를 읽는 쪽이 남아 있을 수 있어 값과 문장은 둔다.
	MissingApproval   = "approval"
	MissingConclusion = "conclusion"
	// MissingPlanField — 계획에 고른 항목의 계획 칸이 비었거나 고를 수 없는 항목을 골랐다. 결론과
	// 다른 축이다 - 자동통과 항목은 결론 없이도 계획에 들어가지만 이 검사는 지난다.
	MissingPlanField = "plan-field"
)

// NotFinalized — 확정이 관문을 지나지 못했다. **무엇이 남았는지를 들고 있다.**
//
// 문장으로 감싸 버리면 화면이 그것을 다시 말로 옮길 수 없다 — 그래서 사유를 값으로
// 들고 다니고, 영어 문장은 [NotFinalized.Error]가 만든다.
type NotFinalized struct {
	Err     error
	Missing []Missing
}

func (e *NotFinalized) Unwrap() error { return e.Err }

// Error — 명령이 읽는 영어 문장. **여기가 영어의 유일한 자리다.**
func (e *NotFinalized) Error() string {
	var b strings.Builder
	b.WriteString(e.Err.Error())
	for _, m := range e.Missing {
		b.WriteString("\n   · " + EnglishMissing(m))
	}
	return b.String()
}

// EnglishMissing — 빠진 것 하나를 영어로.
func EnglishMissing(m Missing) string {
	switch m.Code {
	case MissingSignature:
		return "the signature is not filled in"
	case MissingReviewer:
		return "the reviewer is not filled in"
	case MissingApproval:
		return "the approver and signature are not filled in"
	case MissingConclusion:
		if m.Detail == "" {
			return fmt.Sprintf("no record of why this was decided: %s", m.Subject)
		}
		return fmt.Sprintf("no record of why this was decided: %s (%s)", m.Subject, m.Detail)
	case MissingPlanField:
		return fmt.Sprintf("cannot be planned as selected: %s", m.Detail)
	}
	return m.Code
}

// Approval — 승인자 · 서명 가운데 빈 것(공백뿐인 값 포함). 판정 세션과 자산 스코프 세션이 같은 함수를 쓴다.
func Approval(reviewer, signature string) []Missing {
	var out []Missing
	if strings.TrimSpace(reviewer) == "" {
		out = append(out, Missing{Code: MissingReviewer})
	}
	if strings.TrimSpace(signature) == "" {
		out = append(out, Missing{Code: MissingSignature})
	}
	return out
}

// MissingOf — 오류에서 빠진 것들을 꺼낸다. 화면이 그 말로 다시 그리는 자리다.
func MissingOf(err error) []Missing {
	var nf *NotFinalized
	if errors.As(err, &nf) {
		return nf.Missing
	}
	return nil
}
