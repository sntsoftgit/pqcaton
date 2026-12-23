// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// reprocess — v0.43.0까지 흡수한 관측을 기록 저장소의 보존 원문으로 정책 없이 다시 처리한다(이슈 #15 결정 3). 조직 하나가 커밋 하나이고,
// 다시 돌리면 없는 것만 쓴다. 기록 저장소만 있으면 된다. -dry-run은 아무것도 쓰지 않고, PQCOTA_DSN이 있으면 원문이 이력에만 있는 관측도
// 가른다.
func reprocess(w io.Writer, orgName, upstreamOrg string, dry bool) error {
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return fmt.Errorf("%w; nothing was read or written", err)
	}
	if os.Getenv(decision.DSNEnv) == "" {
		return fmt.Errorf("set %s (the pqcaton record store); nothing was read or written", decision.DSNEnv)
	}
	ctx := context.Background()
	open := openAbsorbStore
	if dry {
		open = openMergedStore // 조회 전용: 표를 만들지도 않는다
	}
	st, err := open(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()
	var l merge.Ledger
	if dsn := os.Getenv(upstream.DSNEnv); dsn != "" {
		hist, err := openAbsorbHistory(dsn, uorg)
		if err == nil {
			defer hist.Close()
			l = hist
		} else {
			fmt.Fprintf(w, "the pqcota history could not be opened (%s)\n", upstream.Classify(err))
		}
	}
	p, err := merge.PlanReprocess(ctx, st, l)
	if err != nil {
		return fmt.Errorf("reading the merge store: %s; nothing was written", recordStoreError(err))
	}
	writePlan(w, orgName, p)
	if dry {
		fmt.Fprintln(w, "dry run: nothing was written")
		return nil
	}
	n, err := merge.Reprocess(ctx, st)
	if err != nil {
		return fmt.Errorf("reprocessing: %s; nothing was written", recordStoreError(err))
	}
	if n == 0 {
		fmt.Fprintln(w, "nothing to reprocess")
		return nil
	}
	fmt.Fprintf(w, "reprocessed %d observation(s) in one commit; the merge version changed, so rereview the sessions opened from the merge\n", n)
	return nil
}

func writePlan(w io.Writer, orgName string, p *merge.ReprocessPlan) {
	fmt.Fprintf(w, "observations of organization %s in the pqcaton record store:\n", orgName)
	for _, x := range []struct {
		seqs []int64
		what string
	}{
		{p.Done, "already processed without a policy; the current policy applies when the merge is read"},
		{p.Ready, "reprocessed from the original results kept in the record store"},
		{p.Snapshots, "loaded without sources: reprocessed from the kept snapshot. What the policy left out when it was loaded is not in it"},
		{p.Refillable, "the originals are only in the pqcota history: run pqcaton-decide absorb, which fills them in and reprocesses them"},
		{p.DetectionsOnly, "no original left, only the old detection records: where they do not tell, whether an asset is managed stays unknown"},
		{p.Nothing, "no original and no detection record: only that an observation was made is known"},
		{p.RulesetDiffers, "processed under another ruleset: not a target of reprocessing"},
	} {
		if len(x.seqs) > 0 {
			fmt.Fprintf(w, "  %d · %s\n", len(x.seqs), x.what)
		}
	}
	if p.HistoryUnchecked && len(p.DetectionsOnly)+len(p.Nothing) > 0 {
		fmt.Fprintf(w, "  the pqcota history was not checked (%s): some of those without an original may still have it there\n", upstream.DSNEnv)
	}
}
