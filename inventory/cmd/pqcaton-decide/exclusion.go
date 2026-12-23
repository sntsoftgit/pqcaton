// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// exclusionErrors — 관측 반영 제외가 낸 문장. 연결 정보가 없으므로 그대로 보인다.
var exclusionErrors = []error{merge.ErrExclusionTarget, merge.ErrExclusionChanged, merge.ErrExclusionCancelTarget,
	merge.ErrExclusionCancelled, merge.ErrInvalid, merge.ErrHistoryMismatch}

func exclusionError(err error) error {
	for _, known := range exclusionErrors {
		if errors.Is(err, known) {
			return err
		}
	}
	return errors.New(recordStoreError(err))
}

func positiveSeq(s, what string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%q is not %s", s, what)
	}
	return n, nil
}

// excludeArgs — exclude-observation의 입력.
type excludeArgs struct {
	seq                  string
	policies             []string // 받되 쓰지 않는다(이슈 #15)
	scopeAssets          string   // 같다
	orgName, upstreamOrg string
	operator, reason     string
	confirm              string
	dry                  bool
}

// excludeObservation — 이력의 관측 하나를 반영에서 제외한다(이슈 #7). -dry-run은 판단과 지문만 내고, -confirm은 그 지문이 지금도
// 같을 때만 쓴다.
func excludeObservation(w io.Writer, a excludeArgs) error {
	seq, err := positiveSeq(a.seq, "an observation number of the pqcota history (pqcaton-report -merged lists them)")
	if err != nil {
		return err
	}
	switch {
	case a.dry == (a.confirm != ""):
		return errors.New("exclude-observation needs either -dry-run, which shows what would be lost and a fingerprint, or -confirm with that fingerprint")
	case !a.dry && (strings.TrimSpace(a.operator) == "" || strings.TrimSpace(a.reason) == ""):
		return errors.New("exclude-observation -confirm needs -operator and -reason")
	}
	uorg, err := upstream.OrgFor(a.upstreamOrg, a.orgName)
	if err != nil {
		return fmt.Errorf("%w; nothing was read or written", err)
	}
	notePolicyUnused(w, append([]string{a.scopeAssets}, a.policies...)...)
	if err := missingDSN(); err != nil {
		return err
	}
	hist, err := openAbsorbHistory(os.Getenv(upstream.DSNEnv), uorg)
	if err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	defer hist.Close()
	ctx := context.Background()
	// 미리 보기는 조회 전용으로 연다: 표를 만들지도 않는다.
	var st absorbStore
	if a.dry {
		st, err = openMergedStore(ctx, os.Getenv(decision.DSNEnv), org.ID(a.orgName))
	} else {
		st, err = openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(a.orgName))
	}
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()
	e := &merge.Excluder{Store: st, Ledger: hist}

	if a.dry {
		x, err := e.Preview(ctx, seq)
		if err != nil {
			return exclusionError(err)
		}
		fmt.Fprintf(w, "observation %d of node %s cannot be processed (%s)\n", seq, x.NodeID, x.NotReproduced)
		for _, t := range x.Targets {
			fmt.Fprintln(w, "  ", report.StandInText(t, t.Judgment))
		}
		fmt.Fprintf(w, "not confirmed to be covered by what is absorbed: %d of %d result(s)\n", len(x.Uncovered()), len(x.Targets))
		fmt.Fprintln(w, "nothing was written. To accept this and exclude the observation, run the same command with -operator, -reason and")
		fmt.Fprintf(w, "  -confirm %s\n", x.Fingerprint)
		return nil
	}
	x, err := e.Exclude(ctx, seq, a.confirm, a.operator, a.reason)
	if err != nil {
		return exclusionError(err)
	}
	fmt.Fprintf(w, "exclusion %d recorded: observation %d of node %s is not used by the merge (%d of %d result(s) not confirmed to be covered)\n",
		x.Seq, seq, x.NodeID, len(x.Uncovered()), len(x.Targets))
	fmt.Fprintln(w, "the merge version changed; rereview the sessions opened from the merge. To undo: pqcaton-decide cancel-exclusion", x.Seq)
	return nil
}

// prepareStore — 기록 저장소의 표만 갖춘다. 흡수하지 않는다: absorb로 표를 만들게 하면 제외하려던 관측이 「재현하지 못함」으로
// 먼저 흡수되고, 그 관측은 더는 제외할 수 없다.
func prepareStore(w io.Writer, orgName string) error {
	if os.Getenv(decision.DSNEnv) == "" {
		return fmt.Errorf("set %s (the pqcaton record store); nothing was written", decision.DSNEnv)
	}
	ctx := context.Background()
	tr, err := transitionStore(ctx, os.Getenv(decision.DSNEnv))
	if err != nil {
		return fmt.Errorf("converting the pqcaton record store: %s", recordStoreError(err))
	}
	if tr.Converted {
		fmt.Fprintf(w, "converted %d table(s) of an earlier release; releases before v0.44.0 can no longer read or write the merge in this store\n", len(tr.Tables))
		if len(tr.Orgs) > 0 {
			fmt.Fprintf(w, "the records already there are the transition point (commit 1) of the commit ledger of %d organization(s)\n", len(tr.Orgs))
		}
	}
	st, err := openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return fmt.Errorf("preparing the pqcaton record store: %s", recordStoreError(err))
	}
	defer st.Close()
	fmt.Fprintln(w, "the tables of the pqcaton record store are in place; nothing was absorbed")
	if l, err := st.PolicyActivations(ctx); err != nil {
		return fmt.Errorf("reading the active policy: %s", recordStoreError(err))
	} else if len(l) == 0 {
		fmt.Fprintf(w, "organization %s has no active asset-scope policy yet: record the one in use with pqcaton-decide activate-scope -adopt "+
			"<scope-assets.csv> -operator <name> -org %s, or -adopt-none if there is none\n", orgName, orgName)
	}
	p, err := merge.PlanReprocess(ctx, st, nil)
	if err != nil {
		return fmt.Errorf("reading the merge store: %s", recordStoreError(err))
	}
	if n := len(p.Ready) + len(p.Snapshots); n > 0 {
		fmt.Fprintf(w, "%d observation(s) of organization %s were absorbed by an earlier release; run pqcaton-decide reprocess -org %s so that "+
			"the current asset-scope policy can be applied to them (each organization needs its own run)\n", n, orgName, orgName)
	}
	return nil
}

// cancelExclusion — 반영 제외를 취소한다. 대상 관측이 이력에 있으면 다시 확정을 막는다.
func cancelExclusion(w io.Writer, seqArg, orgName, operator, reason string) error {
	seq, err := positiveSeq(seqArg, "the number of an exclusion (pqcaton-report -merged lists them)")
	if err != nil {
		return err
	}
	if strings.TrimSpace(operator) == "" || strings.TrimSpace(reason) == "" {
		return errors.New("cancel-exclusion needs -operator and -reason")
	}
	if os.Getenv(decision.DSNEnv) == "" {
		return fmt.Errorf("set %s (the pqcaton record store); nothing was read or written", decision.DSNEnv)
	}
	ctx := context.Background()
	st, err := openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()
	x, err := (&merge.Excluder{Store: st}).Cancel(ctx, seq, operator, reason)
	if err != nil {
		return exclusionError(err)
	}
	fmt.Fprintf(w, "cancellation %d recorded: exclusion %d no longer applies. If observation %d of node %s is still in the pqcota history, "+
		"it is unabsorbed again and blocks finalizing until it is absorbed\n", x.Seq, seq, x.ObservationSeq, x.NodeID)
	return nil
}

// notePolicyUnused — 준비 명령에 준 정책 파일은 쓰지 않는다고 알린다. 활성화 여부에 따라 결과가 달라지지 않는다(이슈 #15).
func notePolicyUnused(w io.Writer, files ...string) {
	if slices.ContainsFunc(files, func(f string) bool { return f != "" }) {
		fmt.Fprintln(w, "the asset-scope policy file given is not used: the policy is applied when the merge is read (pqcaton-decide activate-scope)")
	}
}

// warnExclusions — 머지 세션을 열거나 다시 세거나 확정할 때, 사람이 반영에서 뺀 관측을 미반영과 따로 알린다.
func warnExclusions(r *report.Result) {
	ex := r.AbsorbExclusions()
	if len(ex) == 0 {
		return
	}
	in, gone := 0, 0
	for _, n := range ex {
		in += len(n.InHistory)
		gone += len(n.Pruned)
	}
	fmt.Fprintf(os.Stderr, "⚠ %d observation(s) are excluded from absorbing and not used by the merge (%d more were pruned after they were excluded):\n", in, gone)
	for _, n := range ex {
		for _, x := range n.InHistory {
			report.WriteExclusion(os.Stderr, "   ", x, "")
		}
		for _, x := range n.Pruned {
			report.WriteExclusion(os.Stderr, "   ", x, " (pruned)")
		}
	}
}
