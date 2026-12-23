// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// workPolicy — 머지가 아닌 세션(결과 폴더 · 이 기계 스캔)에 거는 정책(이슈 #15 결정 9). 기록 저장소가 있으면 활성 정책이고, 없으면 파일이다.
type workPolicy struct {
	policy *scope.AssetPolicy
	digest string
	active *merge.ActivePolicy // 활성 정책이면 그 기록. 파일의 정책이면 nil이고, 그 세션의 확정은 고정 기록을 남기지 못한다
}

// loadWorkPolicy — PQCATON_DSN이 있으면 활성 정책을 읽는다. scopeAssets는 그때 정책을 고르지 않고 활성 정책과 같은지만 본다. 활성화 기록이
// 없으면 멈춘다: 파일로 물러서면 같은 명령이 DB를 준 날과 안 준 날에 다른 정책으로 돈다.
func loadWorkPolicy(scopeAssets, orgName string) (workPolicy, error) {
	dsn := os.Getenv(decision.DSNEnv)
	if dsn == "" {
		p, err := review.LoadAssetPolicy(scopeAssets)
		if err != nil {
			return workPolicy{}, err
		}
		return workPolicy{policy: p, digest: invscope.PolicyDigest(p)}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), upstream.Timeout)
	defer cancel()
	st, err := openMergedStore(ctx, dsn, org.ID(orgName))
	if err != nil {
		return workPolicy{}, fmt.Errorf("opening the pqcaton record store for the active policy: %s", recordStoreError(err))
	}
	defer st.Close()
	a, err := merge.ActiveFor(ctx, st, scopeAssets)
	if err != nil {
		return workPolicy{}, mergedError(err)
	}
	return workPolicy{policy: a.Policy, digest: a.Digest, active: a}, nil
}

// resultsOrg — 활성 정책을 읽을 조직. -org를 주지 않았으면 선언(또는 그것으로 세운 세션)의 조직이다. 세션을 세우는 규칙과 같다(review.FromResultsWith).
func resultsOrg(declared, orgName string) string {
	if declared != "" && (orgName == "" || orgName == decl.DefaultOrg) {
		return declared
	}
	return orgName
}

// source — 세션에 적을 정책의 출처([review.Session.PolicySource]).
func (w workPolicy) source() string {
	if w.active == nil {
		return ""
	}
	return review.PolicySourceActive
}

// needRecordStore — 활성 정책으로 판정한 세션은 기록 저장소 없이 재검토 · 새 회차 · 확정을 하지 않는다. 파일의 정책이 내용까지 같아도 그렇다:
// 그대로 확정하면 고정 기록이 남지 않고, 재검토하면 활성 정책으로 판정했다는 기록이 지워진다. 이미 확정한 세션의 확인은 여기까지 오지 않는다.
func needRecordStore(sf review.Session) error {
	if sf.PolicySource != review.PolicySourceActive || os.Getenv(decision.DSNEnv) != "" {
		return nil
	}
	return fmt.Errorf("%w: the session was judged under the active policy in the pqcaton record store, so it needs that store: set %s. "+
		"Nothing was written; -scope-assets does not replace it", review.ErrScopePolicy, decision.DSNEnv)
}

// closeCheck — 확정 검사가 통과한 결과. 계획과 영수증의 근거다.
type closeCheck struct {
	digest string              // 확정에 쓴 정책의 적용 지문
	active *merge.ActivePolicy // 활성 정책으로 확정하면 그 기록. 이때만 확정을 고정한다
	merge  *store.ReceiptMerge // 머지 세션이면 견준 머지
}

// staleUnderActive — 세션이 활성 정책과 다른 정책으로 판정됐다.
func staleUnderActive(sf review.Session, a *merge.ActivePolicy) error {
	how := "rereview the session under the active policy (pqcaton-decide rereview)"
	if sf.Merge == nil {
		how = "rereview the session under the active policy (pqcaton-decide rereview -results)"
	}
	return fmt.Errorf("%w: the session was judged under %s, but activation %d made %s the active policy. Nothing was finalized; %s",
		review.ErrScopePolicy, orNone(sf.ScopePolicyDigestV1), a.Seq, a.Digest, how)
}

// checkResultsClose — 머지가 아닌 세션의 확정 검사: 정책을 견주고, 결과 폴더 세션이면 계획에 고른 항목의 근거를 pqcota 이력에서 찾는다.
func checkResultsClose(sf review.Session, orgName, upstreamOrg, scopeAssets string) (closeCheck, error) {
	if err := needRecordStore(sf); err != nil {
		return closeCheck{}, err
	}
	wp, err := loadWorkPolicy(scopeAssets, orgName)
	if err != nil {
		return closeCheck{}, err
	}
	if wp.active != nil && sf.ScopePolicyDigestV1 != "" && sf.ScopePolicyDigestV1 != wp.digest {
		return closeCheck{}, staleUnderActive(sf, wp.active)
	}
	if err := review.CheckScopePolicy(sf, wp.digest); err != nil {
		return closeCheck{}, err
	}
	return closeCheck{digest: wp.digest, active: wp.active}, checkPlanEvidence(sf, orgName, upstreamOrg)
}

// checkPlanEvidence — PQCOTA_DSN이 있을 때만 본다. 이 기계를 스캔한 세션은 pqcota에 적재한 적이 없어 보지 않는다. 주었는데 읽지 못하면 확정하지
// 않는다: 확인했는지 아닌지가 갈리지 않는 확정을 남기지 않는다.
func checkPlanEvidence(sf review.Session, orgName, upstreamOrg string) error {
	dsn := os.Getenv(upstream.DSNEnv)
	if dsn == "" || !strings.HasPrefix(sf.Scope, "org://") || len(review.Selected(sf)) == 0 {
		return nil
	}
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return err
	}
	l, hist, err := openUpstream(dsn, uorg)
	if err != nil {
		return fmt.Errorf("checking the plan's evidence: %w; nothing was finalized. Without %s it is not checked here, and pqcota checks it when it takes the plan",
			err, upstream.DSNEnv)
	}
	defer l.Close()
	if err := upstream.SameOrg(hist, orgName, sf.Scope); err != nil {
		return err
	}
	if err := upstream.CheckPlanEvidence(l, sf); err != nil {
		return fmt.Errorf("%w; nothing was finalized", err)
	}
	return nil
}

// pinFinalization — 확정을 기록 저장소에 고정하고 영수증에 적을 활성화를 돌려준다(이슈 #15 결정 8). 파일을 쓰기 **전에** 부른다: 고정 기록 없는
// 확정이 생기지 않는다. 검사한 뒤 다른 정책이 활성화됐으면 여기서 거절된다. 파일의 정책으로 한 확정은 고정하지 못한다(nil).
func pinFinalization(sf review.Session, payload, orgName string, c closeCheck) (*store.ReceiptActivation, error) {
	if c.active == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), upstream.Timeout)
	defer cancel()
	st, err := openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return nil, fmt.Errorf("opening the pqcaton record store to record the finalization: %s; nothing was finalized", recordStoreError(err))
	}
	defer st.Close()
	in := merge.FinalizationInput{SessionID: sf.SessionID, PayloadSHA256: payload, PolicyDigest: c.digest, Items: review.PinnedItems(sf)}
	if c.merge != nil {
		in.MergeVersion = c.merge.Version
	}
	f, err := st.PinFinalization(ctx, in)
	switch {
	case errors.Is(err, merge.ErrActivePolicyChanged):
		return nil, fmt.Errorf("%w: %w. Nothing was finalized; rereview the session under the active policy", review.ErrScopePolicy, err)
	case errors.Is(err, merge.ErrNoActivePolicy), errors.Is(err, merge.ErrPinConflict), errors.Is(err, merge.ErrInvalid), errors.Is(err, merge.ErrPreservedCorrupt):
		return nil, fmt.Errorf("%w; nothing was finalized", err)
	case err != nil:
		return nil, fmt.Errorf("recording the finalization in the pqcaton record store: %s; nothing was finalized (the account needs SELECT and INSERT on %s)",
			recordStoreError(err), merge.FinalizationTable)
	}
	return &store.ReceiptActivation{Seq: f.Activation, FileSHA256: f.FileSHA256}, nil
}
