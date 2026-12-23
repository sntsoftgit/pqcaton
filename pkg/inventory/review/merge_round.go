// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review

import (
	"errors"
	"fmt"
)

// MergeRoundInput — 입력 전환 회차의 까닭. 결과 폴더로 연 세션을 적재 이력의 최신 머지 기반 세션으로 넘겼다. 규칙 판과
// 정책은 그대로이므로 규칙 전환(RulesetChange) · 정책 회차(ScopeChange)와 따로 적는다.
const MergeRoundInput = "merge-input"

// MergeChangeRef — 입력 전환 회차의 기록. 보고서는 세션 파일과 같은 폴더의 그 이름이다.
type MergeChangeRef struct {
	Reason        string `json:"reason"` // 늘 [MergeRoundInput]
	FromSessionID string `json:"from_session_id"`
	// MergeVersion — 회차를 열 때의 머지 버전. 그 뒤 재검토하면 세션의 머지 기록([MergeRef])은 새 버전이 되고, 이 값은 그대로다.
	MergeVersion string `json:"merge_version"`
	Report       string `json:"report"`
	Archive      string `json:"archive,omitempty"`
}

// ErrMergeRound — 이 세션에서는 입력 전환 회차를 열 수 없다. 아무것도 쓰지 않는다.
var ErrMergeRound = errors.New("cannot open a round that changes the input to the merge")

// ErrMergeRoundRuleset — 이전 세션의 상류 규칙 판이 지금과 다르다. 규칙 전환 회차가 먼저다. [ErrMergeRound]를 감싼다.
var ErrMergeRoundRuleset = fmt.Errorf("%w: the upstream ruleset changed since the session was opened", ErrMergeRound)

// ErrMergeRoundUnabsorbed — 이력에는 있으나 흡수하지 않은 관측이 있다. 흡수가 먼저다. [ErrMergeRound]를 감싼다.
var ErrMergeRoundUnabsorbed = fmt.Errorf("%w: the pqcota history has observations that are not absorbed", ErrMergeRound)

// CheckMergeRoundFrom — 세션 old에서 입력 전환 회차를 열 수 있는가. 머지를 만들기 전에 알 수 있는 것만 본다.
//
// 규칙 판은 상류 쪽만 견준다. 규칙 전환 회차([RulesetRound])가 상류 규칙 판이 바뀌었을 때만 열리므로, 계획 규칙 판까지 같아야
// 한다고 하면 그것만 다른 옛 세션은 갈 회차가 없다. 이 회차는 결론을 참고값으로만 옮기고 두 판을 보고서에 적는다.
func CheckMergeRoundFrom(old Session) error {
	switch {
	case old.Merge != nil:
		return fmt.Errorf("%w: the session is already opened from the merge; run pqcaton-decide rereview", ErrMergeRound)
	case UpstreamRuleset(old.RulesetVersion) != UpstreamRuleset(RulesetVersion):
		return fmt.Errorf("%w (%s, the tool now runs %s); open a ruleset change round first (pqcaton-decide new-round with -results)",
			ErrMergeRoundRuleset, old.RulesetVersion, RulesetVersion)
	case old.ScopePolicyDigestV1 == "":
		return &ScopeChanged{Lock: ScopeLockBaseline}
	}
	return nil
}

// CheckMergeRound — old에서 지금 머지로 세운 세션 b로 넘길 수 있는가. 화면의 확인과 저장소 잠금 안의 확인이 같은 이 함수를 쓴다.
func CheckMergeRound(old Session, b *Built) error {
	if err := CheckMergeRoundFrom(old); err != nil {
		return err
	}
	switch {
	case b == nil || b.Session.Merge == nil:
		return fmt.Errorf("%w: %w", ErrMergeRound, ErrNotMerged)
	case b.Session.ScopePolicyDigestV1 != old.ScopePolicyDigestV1:
		return &ScopeChanged{Lock: ScopeLockUnactivated, Session: old.ScopePolicyDigestV1, Active: b.Session.ScopePolicyDigestV1}
	case b.Unabsorbed > 0:
		return fmt.Errorf("%w (%d); run pqcaton-decide absorb, then open the round again", ErrMergeRoundUnabsorbed, b.Unabsorbed)
	case b.Unreprocessed > 0:
		return fmt.Errorf("%w: %d absorbed observation(s) are not reprocessed yet; run pqcaton-decide reprocess, then open the round again",
			ErrMergeRound, b.Unreprocessed)
	}
	return nil
}

const mergeReportNote = "The input of this session changed from a results folder to the merge of the pqcota history. The ruleset and " +
	"the asset-scope policy are the same. The merge keeps detections of earlier results and counts its basis by another rule, so an " +
	"entry that looks removed, added or changed may come from the change of input alone. Entries the merge does not have are listed " +
	"here and are not carried. Conclusions of the old session are carried only as reference values (previous), also where the " +
	"evidence looks the same; nothing here was judged against the merge."

// MergeRound — 결과 폴더 세션 old를 머지로 세운 세션 rebuilt에 넘긴다. [RulesetRound]와 같이 옛 값은 참고값으로만 붙고, 머지에
// 없는 항목은 새 세션에 없고 보고서에만 남는다. 열 수 있는지는 [CheckMergeRound]가 먼저 본다.
func MergeRound(old, rebuilt Session, newID, reportName, archiveName string) (Session, RulesetChangeReport) {
	next := carryAsPrevious(old, rebuilt, newID)
	next.MergeChange = &MergeChangeRef{Reason: MergeRoundInput, FromSessionID: old.SessionID, MergeVersion: rebuilt.Merge.Version,
		Report: reportName, Archive: archiveName}
	r := reportOf(old, next, archiveName)
	r.Note, r.Reason, r.MergeVersion = mergeReportNote, MergeRoundInput, rebuilt.Merge.Version
	return next, r
}
