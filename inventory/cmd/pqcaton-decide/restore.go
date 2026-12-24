// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// skipNote — 복원에서 뺀 까닭을 사람이 읽는 말로.
var skipNote = map[string]string{
	merge.SkipLegacy:       "loaded without sources; kept in the record store only",
	merge.SkipNotPreserved: "absorbed before v0.40.0, so no original is kept in the record store",
	merge.SkipReturnBasis:  "the basis of its key (the observation before it) was not kept",
	merge.SkipIncomplete:   "part of its kept original (results, snapshot or load attempts) is missing",
	merge.SkipExcluded:     "excluded from absorbing, so it was never kept",
}

// restoreHistory — 기록 저장소(PQCATON_DSN)의 보존 자료로 pqcota 이력(PQCOTA_DSN)을 복원한다(이슈 #9 요구 6). 이력 계정에는 쓰기
// 권한이 있어야 한다. 노드마다 원래 순서로 복원하고, 뺀 관측과 까닭을 모두 적는다. 끝나면 복원 뒤 확인을 돌린다. -dry-run은 아무것도
// 쓰지 않고 복원할 것과 뺄 것만 적는다.
func restoreHistory(w io.Writer, orgName, upstreamOrg, scopeAssets string, allowBeforeRetention, dry bool) error {
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	notePolicyUnused(w, scopeAssets)
	if err := missingDSN(); err != nil {
		return err
	}
	hist, err := openAbsorbHistory(os.Getenv(upstream.DSNEnv), uorg)
	if err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	defer hist.Close()
	target, ok := hist.(merge.RestoreTarget)
	if !ok {
		return errors.New("this pqcota history cannot be restored into; nothing was written")
	}
	ctx := context.Background()
	// 미리 보기는 조회 전용으로 연다. 쓰기로 열면 표 소유자의 연결에서 표를 만들고 RLS 정책을 다시 건다.
	open := openAbsorbStore
	if dry {
		open = openMergedStore
	}
	st, err := open(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()

	r := &merge.Restorer{Store: st, Target: target, AllowBeforeRetention: allowBeforeRetention, DryRun: dry}
	res, err := r.Restore(ctx)
	printRestore(w, orgName, res, dry)
	if err != nil {
		if errors.Is(err, merge.ErrQueryFailed) {
			return fmt.Errorf("%w: %s", merge.ErrQueryFailed, upstream.Classify(err))
		}
		return err
	}
	if dry {
		fmt.Fprintln(w, "dry run: nothing was written")
		return nil
	}
	if err := r.Verify(ctx, res, merge.CurrentKeys(nil)); err != nil {
		if errors.Is(err, merge.ErrQueryFailed) {
			return fmt.Errorf("%w: %s", merge.ErrQueryFailed, upstream.Classify(err))
		}
		return err
	}
	fmt.Fprintln(w, "verified: every restored observation is in the history with its key and snapshot, in its node's order, "+
		"and no observation of those nodes is left unabsorbed")
	return nil
}

func printRestore(w io.Writer, orgName string, res merge.RestoreResult, dry bool) {
	verb := "restored"
	if dry {
		verb = "would restore"
	}
	fmt.Fprintf(w, "restore into the pqcota history of organization %s (records after the restore start at %d)\n", orgName, res.Base)
	for _, x := range res.Restored {
		switch {
		case dry:
			fmt.Fprintf(w, "  %s %s observation %d\n", verb, x.NodeID, x.Seq)
		case x.AlreadyPresent:
			fmt.Fprintf(w, "  already restored %s observation %d (history %d)\n", x.NodeID, x.Seq, x.HistorySeq)
		default:
			fmt.Fprintf(w, "  %s %s observation %d (history %d)\n", verb, x.NodeID, x.Seq, x.HistorySeq)
		}
	}
	for _, x := range res.Skipped {
		fmt.Fprintf(w, "  left out %s observation %d: %s (%s)\n", x.NodeID, x.Seq, x.Reason, skipNote[x.Reason])
	}
	fmt.Fprintf(w, "%d %s, %d left out\n", len(res.Restored), verb, len(res.Skipped))
}
