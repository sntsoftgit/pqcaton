// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui

import "regexp"

// 구역 도움말. 개념과 배경 설명은 제목 옆의 ?(details)에 접어 두고, 화면에는 제목 · 지금 상태 · 다음 동작을 남긴다.
// 막힌 까닭과 바로 할 일 한 줄, 되돌릴 수 없는 동작의 경고는 접지 않는다. 긴 절차는 「해결 방법」에 접는다(fix).

var partNumber = regexp.MustCompile(`^\d+\.\s+`)

// helpLabel — 도움말 단추가 화면 낭독기에 전하는 이름. 구역 제목의 앞 번호(「2. 」)는 뺀다.
func helpLabel(l Lang, title string) string {
	return tHelpFor.F(l, partNumber.ReplaceAllString(title, ""))
}

// withHelpAll — 상단에 화면의 도움말을 한꺼번에 여닫는 단추를 둔 Page.
func (p Page) withHelpAll() Page {
	p.HelpAll = true
	return p
}
