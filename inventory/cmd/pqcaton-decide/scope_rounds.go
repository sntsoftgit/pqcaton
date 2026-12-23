// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 정책 회차의 명령 길. 화면과 같은 절차(rulesetround.Open)와 **같은 대조 함수**(upstream.Reconcile)를 쓴다.
//
//   - baseline: 정책 기록이 없는 옛 세션에서, 지금 정책을 기준선으로 채택하는 회차를 연다.
// 정책의 활성화는 회차를 열지 않는다(이슈 #15). activate.go에 있다.
//
// **pqcota 이력 대조는 언제나 한다.** pqcaton은 pqcota가 연결되어 동작하는 환경에서만 실행하며(PQCOTA_DSN), 운영자 진술은
// 대조를 대신하지 못한다. -verify-upstream은 호환을 위해 받지만 동작을 고르지 않는다. -confirm-ingest는 지원을 끝냈고 주면
// 아무것도 쓰지 않고 멈춘다.
//
// 순서: (1) 입력 스냅샷을 뜬다, (2) 그 입력과 정책으로 pqcota 이력을 대조한다(전체 10초), (3) 실패하면 쓰지 않는다, (4) 곧바로
// 실행 잠금을 잡는다, (5) 1의 스냅샷이 그대로인지 다시 잰다, (6) 그대로일 때만 한 트랜잭션으로 쓴다. 대조가 끝난 뒤부터 쓰기가
// 끝날 때까지의 pqcota 변경은 감지하지 못한다(upstream/reconcile.go).

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// openUpstream — pqcota 이력(조회용). 시험이 메모리 이력으로 바꾼다.
var openUpstream = upstream.OpenPg

// errConfirmIngest — -confirm-ingest(운영자 진술)는 v0.28.0에서 지원을 끝냈다.
var errConfirmIngest = errors.New("-confirm-ingest is no longer supported: an operator statement does not replace the pqcota history " +
	"reconciliation, which always runs (set " + upstream.DSNEnv + "); nothing was written")

// reconcileUpstream — 결과 폴더를 policyPath로 대조한 노드별 지문이 pqcota 이력(PQCOTA_DSN, 조직 upstreamOrg)의 노드별 최신
// 스냅샷과 모두 같은가. 화면과 같은 upstream.Reconcile이다. 오류에는 연결 정보를 싣지 않는다.
func reconcileUpstream(sessPath, declPath, resultsDir, policyPath, upstreamOrg, org string) (*review.UpstreamCheck, error) {
	// 조회하기 전에 조직을 맞춘다: -upstream-org는 판정 조직과 같아야 하고, 판정 세션도 그 조직이어야 한다.
	uorg, err := upstream.OrgFor(upstreamOrg, org)
	if err != nil {
		return nil, fmt.Errorf("%w; nothing was written", err)
	}
	sf, err := review.Load(sessPath)
	if err != nil {
		return nil, err
	}
	d, err := decl.Load(declPath)
	if err != nil {
		return nil, err
	}
	l, orgName, err := openUpstream(os.Getenv(upstream.DSNEnv), uorg)
	if err != nil {
		return nil, fmt.Errorf("%w; nothing was written", err)
	}
	defer l.Close()
	if err := upstream.SameOrg(orgName, org, sf.Scope); err != nil {
		return nil, fmt.Errorf("%w; nothing was written", err)
	}
	res, err := upstream.Reconcile(l, orgName, d, resultsDir, policyPath, time.Now())
	if err != nil {
		// 빠진 노드를 되돌림(같은 결과 · 더 최신 결과 · 판별 불가)과 미적재로 갈라 모두 안내한다. ErrRevert만 보고 고르면
		// 섞인 경우에 한쪽 안내가 빠진다.
		var me *upstream.MissingError
		if errors.As(err, &me) {
			return nil, fmt.Errorf("%w; before going on, %s; nothing was written", err, me.Remedy())
		}
		if errors.Is(err, upstream.ErrMissing) {
			return nil, fmt.Errorf("%w; ingest these results with this policy (pqcota-ingest -scope-assets) before going on; nothing was written", err)
		}
		return nil, fmt.Errorf("%w; nothing was written", err)
	}
	fmt.Fprintf(os.Stderr, "pqcota history: all %d snapshots under this policy matched the latest for their node at %s\n",
		len(res.Refs), res.At.UTC().Format(time.RFC3339))
	return res.Record(), nil
}

// openScopeRound — 회차를 연다. 입력 스냅샷(1) → pqcota 이력 대조(2 · 3) → 실행 잠금(4) → 잠금 안의 재확인과 쓰기(5 · 6).
// policyPath는 대조에 쓰는 정책이다.
func openScopeRound(req rulesetround.Request, declPath, resultsDir, scopeAssets, policyPath, upstreamOrg, stateDir string) (rulesetround.Result, error) {
	if stateDir == "" {
		stateDir = store.DefaultDir(req.OldPath)
	}
	targets, err := rulesetround.Targets(req)
	if err != nil {
		return rulesetround.Result{}, err
	}
	chk, err := rulesetround.Snapshot(rulesetround.Inputs(req.OldPath, declPath, resultsDir, scopeAssets))
	if err != nil {
		return rulesetround.Result{}, err
	}
	if req.Upstream, err = reconcileUpstream(req.OldPath, declPath, resultsDir, policyPath, upstreamOrg, req.Org); err != nil {
		return rulesetround.Result{}, err
	}
	st, err := store.OpenCommand(stateDir, targets, store.Options{})
	if err != nil {
		return rulesetround.Result{}, err
	}
	defer st.Close()
	return rulesetround.Open(st, req, chk, store.CommandWait)
}

func baselineRound(oldPath, declPath, resultsDir, scopeAssets, orgName, stateDir, upstreamOrg string, confirm bool) error {
	if confirm {
		return errConfirmIngest
	}
	if declPath == "" || resultsDir == "" {
		return errors.New("baseline needs -decl and -results: the new session is rebuilt from the results under the current policy")
	}
	digest, err := invscope.PolicyFileDigest(scopeAssets)
	if err != nil {
		return err
	}
	req := rulesetround.Request{OldPath: oldPath, OutPath: oldPath, Org: orgName, NewID: review.NewSessionID(), Baseline: digest,
		Rebuild: func() (review.Session, error) {
			sf, _, err := sessionFromResults(declPath, orgName, resultsDir, scopeAssets)
			return sf, err
		}}
	res, err := openScopeRound(req, declPath, resultsDir, scopeAssets, scopeAssets, upstreamOrg, stateDir)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "baseline round %s under %s (%s)\n   archive: %s\n   report:  %s\n", res.NewSessionID, digest, rulesetround.BasisUpstream, res.Archive, res.Report)
	fmt.Fprintln(os.Stderr, "   earlier conclusions are reference values only (\"previous\"); judge each item again before close")
	return nil
}
