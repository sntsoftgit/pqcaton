// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"errors"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// ErrHistoryUnreachable — pqcota 이력을 열지 못했다. 이 오류를 감싼 [Unreachable]을 넘기면 미반영 확인이 이 까닭으로 실패한다.
var ErrHistoryUnreachable = errors.New("the pqcota history could not be opened")

// Class — 미반영 확인 결과의 분류. 확인했으면 빈 값이다. 영수증 · 화면 · 경고가 같은 낱말을 쓴다. 연결 정보는 들지 않는다.
func (c UpstreamCheck) Class() string {
	switch {
	case c.Checked:
		return ""
	case errors.Is(c.Err, ErrReplayNoHistory):
		return "replay-no-history"
	case errors.Is(c.Err, ErrHistoryUnreachable):
		return "history-unreachable"
	case errors.Is(c.Err, ErrHistoryMismatch):
		return "history-mismatch"
	case errors.Is(c.Err, ErrHistoryChanged):
		return "history-changed"
	default:
		return "history-query-failed"
	}
}

// UnreachableHistory — 열지 못한 이력. 모든 조회가 같은 오류로 실패한다. 이력에 닿지 못해도 반영한 관측의 머지를 만들 수 있게,
// [Build]와 보고서에 이력 대신 넘긴다(이슈 #9 요구 4 · 5). 미반영 관측 확인은 「확인하지 못함」이 된다.
type UnreachableHistory struct {
	org org.ID
	err error
}

// Unreachable — 조직 o의 이력을 열지 못했다(err). err에는 연결 정보를 싣지 않는다.
func Unreachable(o org.ID, err error) *UnreachableHistory {
	return &UnreachableHistory{org: o, err: err}
}

func (u *UnreachableHistory) Org() org.ID              { return u.org }
func (u *UnreachableHistory) Nodes() ([]string, error) { return nil, u.err }
func (u *UnreachableHistory) Observations(string) ([]history.Observation, error) {
	return nil, u.err
}
func (u *UnreachableHistory) Observation(int64) (*history.Observation, error) { return nil, u.err }
func (u *UnreachableHistory) ObservationSources(int64) ([]history.SourceResult, error) {
	return nil, u.err
}
func (u *UnreachableHistory) ObservationAttempts(int64) ([]history.LoadAttempt, error) {
	return nil, u.err
}
func (u *UnreachableHistory) StoredFingerprints(string) (string, string, bool, error) {
	return "", "", false, u.err
}
func (u *UnreachableHistory) SourceResult(string, string) (*history.SourceResult, error) {
	return nil, u.err
}
func (u *UnreachableHistory) ByID(string) (*history.Snapshot, error) { return nil, u.err }
func (u *UnreachableHistory) RetentionEvents(string) ([]history.RetentionEvent, error) {
	return nil, u.err
}
func (u *UnreachableHistory) Close() {}
