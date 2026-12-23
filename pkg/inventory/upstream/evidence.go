// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// ErrPlanEvidence — 계획에 고른 항목의 근거를 pqcota 이력에서 찾지 못했다. 그대로 확정하면 pqcota가 계획을 받지 않는다.
var ErrPlanEvidence = errors.New("pqcota history: the plan's evidence is not in it")

// CheckPlanEvidence — 결과 폴더 세션 sf에서 **계획에 고른 항목**의 근거마다, 가리키는 스냅샷이 이력에 있고 그 안에 그 finding이 있는가(이슈
// #15 결정 9). pqcota가 계획을 받을 때 보는 것과 같다. 고르지 않은 항목은 보지 않고, 스냅샷이 노드의 최신인지도 묻지 않는다. 조회 전체가
// Timeout 하나 안에 끝나야 한다. 빠진 것이 있으면 ErrPlanEvidence, 조회하지 못했으면 ErrUnreachable(분류만)이다.
//
// 정책으로 걸러 적재한 이력에는 정책 없이 정규화한 지문이 없어 그 노드의 근거가 모두 빠진다. 최신 결과를 정책 없이 한 번 적재하면 풀린다.
func CheckPlanEvidence(l Lookup, sf review.Session) error {
	var (
		missing []string
		nodes   []string
		qErr    error
	)
	if err := Within(Timeout, func() error {
		for _, it := range review.Selected(sf) {
			for _, s := range it.Sources {
				snap, err := merge.FindByContent(l, s.SourceNodeID, s.SnapshotRuleset, s.SnapshotDigest, s.SnapshotDigestV2)
				if err != nil {
					qErr = err
					return nil
				}
				if snap == nil || !slices.ContainsFunc(snap.Findings, func(f *discoveryv1.Finding) bool { return f.GetId() == s.FindingID }) {
					missing, nodes = append(missing, it.ID), append(nodes, s.SourceNodeID)
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if qErr != nil {
		return fmt.Errorf("%w: %s", ErrUnreachable, Classify(qErr))
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	slices.Sort(nodes)
	missing, nodes = slices.Compact(missing), slices.Compact(nodes)
	return fmt.Errorf("%w: %d item(s) in the plan (first: %s) point to snapshots of %s that are not there, or do not hold the asset. "+
		"Load the latest results of these nodes once without -scope-assets (pqcota-ingest); a history loaded with -scope-assets does not hold "+
		"what this session points to. Or leave the items out of the plan", ErrPlanEvidence, len(missing), missing[0], strings.Join(nodes, ", "))
}
