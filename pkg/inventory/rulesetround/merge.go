// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package rulesetround

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// MergeInput — **입력 전환 회차**의 입력. 결과 폴더로 연 세션을 같은 규칙 · 정책에서 머지 기반 새 세션에 넘긴다.
//
// 머지는 파일이 아니라 두 저장소에서 나오므로 입력 지문(store.Check)이 덮지 못한다. 그래서 확인한 머지 버전을 따로 받아 잠금
// 안에서 다시 만든 머지와 견준다. 세션 · 선언 · 정책 파일은 전처럼 store.Check가 덮는다([Inputs]에 결과 폴더는 비운다).
type MergeInput struct {
	// Version — 확인한 머지 버전([MergePreview].Merge.Version). 비면 열지 않는다.
	Version string
	// Rebuild — 지금의 머지로 세션을 세운다(review.FromMerged). 미리 보기와 저장소의 잠금 안에서 부른다.
	Rebuild func() (*review.Built, error)
}

// ErrNoMergeVersion — 확인한 머지 버전 없이 입력 전환 회차를 열려 했다.
var ErrNoMergeVersion = errors.New("a round that changes the input to the merge needs the merge version that was confirmed")

// errMixedRound — 한 회차에서 두 가지를 함께 바꾸지 않는다.
var errMixedRound = errors.New("a round that changes the input to the merge cannot also change the asset-scope policy")

// MergePreview — 입력 전환 회차를 열기 전에 보일 값. 아무것도 쓰지 않는다.
type MergePreview struct {
	FromSessionID string
	// Archive · Report — 쓸 자리. 보관본은 새 세션을 다른 자리에 쓰면 빈다(옛 파일이 제자리에 남는다).
	Archive, Report string
	// Old · New — 이전 세션과 새 세션의 판정 대상 수.
	Old, New QueueSize
	// Merge — 새 세션의 머지 기록. Version을 그대로 [MergeInput].Version에 넣어 연다.
	Merge review.MergeRef
}

// QueueSize — 판정 대상 수. Mandatory는 Items 가운데 결론이 있어야 확정되는 것이다.
type QueueSize struct{ Items, Mandatory, Autopass int }

func queueSize(sf review.Session) QueueSize {
	q := QueueSize{Items: len(sf.Items), Autopass: len(sf.Autopass)}
	for _, it := range sf.Items {
		if it.Mandatory {
			q.Mandatory++
		}
	}
	return q
}

// PreviewMerge — 입력 전환 회차를 열 수 있는지 [Open]과 같은 조건으로 보고, 확인 페이지에 보일 값을 돌려준다. req.Merge.Version은
// 보지 않는다. 열 수 없으면 Open이 낼 오류 그대로다. 저장소를 보지 않으므로 「이미 회차를 열었다」와 「보관 자리에 파일이 있다」는
// Open만 안다.
func PreviewMerge(req Request) (MergePreview, error) {
	var p MergePreview
	if req.Merge == nil || req.Merge.Rebuild == nil {
		return p, errors.New("not a round that changes the input to the merge")
	}
	if req.Baseline != "" || req.Activation != nil {
		return p, errMixedRound
	}
	old, raw, err := load(req.OldPath)
	if err != nil {
		return p, err
	}
	if err := review.CheckMergeRoundFrom(old); err != nil {
		return p, err
	}
	if err := sameOrg(old.Scope, req.Org, "", false); err != nil {
		return p, err
	}
	b, err := rebuildMerged(old, req)
	if err != nil {
		return p, err
	}
	archive, report := req.names(old, raw)
	if !same(req.OldPath, req.OutPath) {
		archive = ""
	}
	return MergePreview{FromSessionID: old.SessionID, Archive: archive, Report: report, Old: queueSize(old), New: queueSize(b.Session),
		Merge: *b.Session.Merge}, nil
}

// rebuildMerged — 지금의 머지로 세션을 세우고 old에서 넘길 수 있는지 본다.
func rebuildMerged(old review.Session, req Request) (*review.Built, error) {
	b, err := req.Merge.Rebuild()
	if err != nil {
		return nil, err
	}
	if err := review.CheckMergeRound(old, b); err != nil {
		return nil, err
	}
	return b, sameOrg(old.Scope, req.Org, b.Session.Scope, true)
}

// mergeNames — 입력 전환 회차의 보관본과 보고서 자리. 다른 회차와 이름이 겹치지 않는다.
func mergeNames(oldPath, outPath string, old review.Session, oldBytes []byte) (archive, report string) {
	key := old.SessionID
	if !safeKey.MatchString(key) {
		key = strings.TrimPrefix(internalID(oldPath, "", oldBytes), "unnamed-")[:12]
	}
	base := strings.TrimSuffix(filepath.Base(oldPath), filepath.Ext(oldPath))
	outBase := strings.TrimSuffix(filepath.Base(outPath), filepath.Ext(outPath))
	return filepath.Join(filepath.Dir(oldPath), base+".merge-input-"+key+".json"),
		filepath.Join(filepath.Dir(outPath), outBase+".merge-input-report-"+key+".json")
}
