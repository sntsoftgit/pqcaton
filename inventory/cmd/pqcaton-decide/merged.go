// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// openMergedHistory · openMergedStore — 머지 기반 세션이 읽는 두 저장소. 시험이 메모리 구현으로 바꾼다. 세션을 열고 다시
// 검토하고 확정하는 일은 머지를 **읽기만** 한다: 기록 저장소는 조회 전용으로 열고, 흡수는 absorb 명령의 일이다.
var (
	openMergedHistory = func(dsn, orgName string) (absorbHistory, error) {
		return upstream.OpenPgHistory(dsn, orgName)
	}
	openMergedStore = func(ctx context.Context, dsn string, o org.ID) (absorbStore, error) {
		return merge.OpenPgStoreReadOnly(ctx, dsn, o)
	}
)

// errMergedWith — -merged에 결과 폴더나 이 기계의 이름표를 함께 주었다. 어느 관측으로 세션을 세우는지 모호하다.
var errMergedWith = errors.New("-merged reconciles the merge: give the declaration only " +
	"(no -results, no label for this machine)")

// mergedReport — 두 저장소를 조회 전용으로 열고 활성 정책으로 머지 기반 보고서를 만든다. scopeAssets는 정책을 고르지 않는다: 주면 활성
// 정책과 같은지만 본다(이슈 #15). 오류에는 연결 정보를 싣지 않는다.
func mergedReport(d decl.Declaration, scopeAssets, orgName, upstreamOrg string) (*report.Result, *merge.ActivePolicy, error) {
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return nil, nil, err
	}
	if d.OrgOrDefault() != orgName {
		return nil, nil, fmt.Errorf("%w (declaration: %s, -org: %s)", report.ErrMergeOrg, d.OrgOrDefault(), orgName)
	}
	var miss []string
	if os.Getenv(upstream.DSNEnv) == "" {
		miss = append(miss, upstream.DSNEnv+" (the pqcota history)")
	}
	if os.Getenv(decision.DSNEnv) == "" {
		miss = append(miss, decision.DSNEnv+" (the pqcaton record store, a read-only account is enough)")
	}
	if len(miss) > 0 {
		return nil, nil, fmt.Errorf("-merged needs %s", strings.Join(miss, " and "))
	}
	// 이력을 열지 못해도 머지는 기록 저장소만으로 만든다(이슈 #9). 미반영 확인만 「확인하지 못함」이 된다.
	var hist absorbHistory
	hist, err = openMergedHistory(os.Getenv(upstream.DSNEnv), uorg)
	if err != nil {
		hist = merge.Unreachable(org.ID(uorg), fmt.Errorf("%w: %s", merge.ErrHistoryUnreachable, upstream.Classify(err)))
	}
	defer hist.Close()
	ctx, cancel := context.WithTimeout(context.Background(), upstream.Timeout)
	st, err := openMergedStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	cancel()
	if err != nil {
		return nil, nil, fmt.Errorf("opening the pqcaton record store: %s", recordStoreError(err))
	}
	defer st.Close()
	active, err := merge.ActiveFor(context.Background(), st, scopeAssets)
	if err != nil {
		return nil, nil, mergedError(err)
	}
	r, err := report.BuildMerged(context.Background(), st, hist, d, active.Policy)
	if err != nil {
		return nil, nil, mergedError(err)
	}
	return r, active, nil
}

// mergedError — 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 연결 정보 없는 분류로.
func mergedError(err error) error {
	for _, known := range []error{merge.ErrSchemaNotReady, merge.ErrSchemaNeedsTransition, merge.ErrOrgMismatch, merge.ErrHistoryChanged, merge.ErrHistoryMismatch,
		report.ErrMergeOrg, decision.ErrRLSInert, org.ErrEmpty, merge.ErrNoActivePolicy, merge.ErrPolicyFileDiffers, merge.ErrPreservedCorrupt} {
		if errors.Is(err, known) {
			return err
		}
	}
	if f := (*merge.PolicyFileError)(nil); errors.As(err, &f) {
		return err
	}
	if errors.Is(err, merge.ErrQueryFailed) {
		return fmt.Errorf("%w: %s", merge.ErrQueryFailed, upstream.Classify(err))
	}
	return errors.New(merge.ClassifyStore(err))
}

// mergedInputs — 머지 기반 세션의 입력: 선언 · 활성 정책 · 그것으로 만든 보고서.
type mergedInputs struct {
	decl   decl.Declaration
	active *merge.ActivePolicy
	report *report.Result
}

func loadMerged(declPath, scopeAssets, orgName, upstreamOrg string) (mergedInputs, error) {
	var in mergedInputs
	d, err := decl.Load(declPath)
	if err != nil {
		return in, err
	}
	r, active, err := mergedReport(d, scopeAssets, orgName, upstreamOrg)
	if err != nil {
		return in, err
	}
	return mergedInputs{decl: d, active: active, report: r}, nil
}

// sessionFromMerge — 머지 기반 세션을 세운다(설계안 5.11 셋째 단계). 대조는 머지 보고서와 같은 계산이다.
func sessionFromMerge(declPath, orgName, upstreamOrg, scopeAssets string) (*review.Built, mergedInputs, error) {
	in, err := loadMerged(declPath, scopeAssets, orgName, upstreamOrg)
	if err != nil {
		return nil, in, err
	}
	b, err := review.FromMerged(in.report, in.decl, orgName, in.active.Policy)
	if err != nil {
		return nil, in, err
	}
	return b, in, nil
}

// warnMerged — 머지 세션을 열거나 다시 셀 때 사람이 알아야 하는 것: 흡수하지 않은 관측, 반영에서 제외한 관측, 처리하지 못한 결과, 원문 조회 불가.
func warnMerged(r *report.Result) {
	warnUnchecked(r)
	if n := r.UnabsorbedCount(); n > 0 {
		fmt.Fprintf(os.Stderr, "⚠ %d observation(s) in the pqcota history are not absorbed yet; this session cannot be finalized "+
			"until they are (pqcaton-decide absorb), then rereview\n", n)
	}
	if n := len(r.Unreprocessed()); n > 0 {
		fmt.Fprintf(os.Stderr, "⚠ %d absorbed observation(s) are not reprocessed yet, so the current policy cannot be applied to them; this session "+
			"cannot be finalized until they are (pqcaton-decide reprocess, or absorb if their originals are only in the pqcota history), then rereview\n", n)
	}
	warnExclusions(r)
	if n := len(r.UnmigratedRemovals()); n > 0 {
		fmt.Fprintf(os.Stderr, "⚠ %d old edge removal(s) could not be moved to the current edge key; this session cannot be finalized "+
			"until they are cancelled (pqcaton-decide cancel-removal, listed by pqcaton-report -merged)\n", n)
	}
	if n := len(r.Merge.Merged.UnmigratedEdges); n > 0 {
		fmt.Fprintf(os.Stderr, "⚠ %d old edge detection(s) could not be moved to the current edge key and are left out; see pqcaton-report -merged\n", n)
	}
	if n := len(r.Merge.Merged.Unprocessed); n > 0 {
		fmt.Fprintf(os.Stderr, "⚠ %d result(s) could not be processed under the current conditions; see pqcaton-report -merged\n", n)
	}
	if n := len(r.Merge.Unavailable); n > 0 {
		fmt.Fprintf(os.Stderr, "⚠ %d result(s) used by the merge can no longer be read from the pqcota history\n", n)
	}
}

// openMerged — `open <declaration.json> -merged`. 결과 폴더 · 이 기계 스캔과 함께 쓰면 거절한다.
func openMerged(pos []string, resultsDir, orgName, upstreamOrg, scopeAssets string, view bool) error {
	if len(pos) != 1 || resultsDir != "" {
		return errMergedWith
	}
	b, in, err := sessionFromMerge(pos[0], orgName, upstreamOrg, scopeAssets)
	if err != nil {
		return err
	}
	for _, w := range b.Warnings {
		fmt.Fprintln(os.Stderr, "⚠", w)
	}
	warnMerged(in.report)
	if view {
		fmt.Fprint(os.Stderr, "\n", reconcile.RenderView(b.Assets), "\n")
	}
	sf := b.Session
	fmt.Fprintf(os.Stderr, "merge %s · %d node(s) · %d to review (%d mandatory) · %d policies · %d auto-pass candidates\n",
		sf.Merge.Version, len(sf.Merge.Nodes), len(sf.Items), countMandatory(sf.Items), len(sf.PolicyDecisions), len(sf.Autopass))
	return write(sf)
}

// deltaMerged — `delta <judgments.jsonl> <declaration.json> -merged`. 머지 기반 세션에서 확정한 판정을 지금의 머지와 견준다.
// 근거는 open -merged와 같은 경로로 세운 세션의 계산식(merge-v1)으로 센다. 결과 폴더 · 이 기계의 이름표와 함께 쓰면 거절한다.
func deltaMerged(pos []string, resultsDir, orgName, upstreamOrg, scopeAssets string) error {
	if len(pos) != 2 || resultsDir != "" {
		return errMergedWith
	}
	if orgName == "" {
		d, err := decl.Load(pos[1])
		if err != nil {
			return err
		}
		orgName = d.OrgOrDefault()
	}
	return delta(pos[0], orgName, false, func(orgName string) (review.Session, error) {
		b, in, err := sessionFromMerge(pos[1], orgName, upstreamOrg, scopeAssets)
		if err != nil {
			return review.Session{}, err
		}
		warnMerged(in.report)
		return b.Session, nil
	})
}

// rereview — `rereview <session.json> -decl <declaration.json> [-results <폴더>] [-o 새 파일]`. 머지를 다시 세어(결과 폴더 세션이면 그 폴더를
// 다시 대조해) 같은 세션 id로 넘긴다. 정책이 바뀐 세션도 넘기고, 새 정책은 활성 정책이다
// ([review.Rereview]). 쓰기는 상태 디렉토리를 거쳐 한 트랜잭션이고, 덮어쓰는 파일의 옛 바이트는 옆에 .prev로 남는다.
func rereview(path, declPath, resultsDir, out, orgName, upstreamOrg, scopeAssets, stateDir string) error {
	if declPath == "" {
		return errors.New("rereview needs -decl: the observations are reconciled again against the declaration")
	}
	if out == "" {
		out = path
	}
	if stateDir == "" {
		stateDir = store.DefaultDir(path)
	}
	prev, err := review.Load(path)
	if err != nil {
		return err
	}
	if orgName, err = prev.OrgFor(orgName); err != nil {
		return err
	}
	if err := needRecordStore(prev); err != nil {
		return err
	}
	switch {
	case prev.Merge == nil && resultsDir == "":
		return fmt.Errorf("%w: %s was not opened from the merge (open -merged): give -results <results-dir> to reconcile the results folder again, "+
			"or open a new round (new-round -merged) to change its input to the merge", review.ErrRereview, path)
	case prev.Merge != nil && resultsDir != "":
		return fmt.Errorf("%w: %s was opened from the merge, which is reconciled again without -results", review.ErrRereview, path)
	}
	_, statErr := os.Stat(out)
	existed := statErr == nil
	targets := []string{out}
	st, err := store.OpenCommand(stateDir, targets, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	// 다시 세는 사이에 세션 · 선언 · 정책 파일이 바뀌면 아무것도 쓰지 않는다.
	chk, err := rulesetround.Snapshot(rulesetround.Inputs(path, declPath, resultsDir, scopeAssets))
	if err != nil {
		return err
	}
	var rep review.RereviewReport
	var in mergedInputs
	from := "the results in " + resultsDir
	id := store.Identity{Kind: "review", Org: orgName, SessionID: prev.SessionID}
	err = st.SaveChecked(id, targets, chk, store.CommandWait, func() ([]store.Change, error) {
		// 이 조직의 영수증은 SaveChecked가 보았다. 앞 판이 기본 조직으로 남긴 영수증도 확정이므로 close와 같이 본다.
		if old, err := localReceipt(st, orgName, prev.SessionID); err != nil {
			return nil, err
		} else if old {
			return nil, fmt.Errorf("%w (its receipt is recorded under %q, by v0.43.0 or earlier closing without -org); open a new session to make changes",
				store.ErrSessionFinalized, decl.DefaultOrg)
		}
		prev, err := review.Load(path) // 잠금 안에서 다시 읽는다
		if err != nil {
			return nil, err
		}
		if err := needRecordStore(prev); err != nil {
			return nil, err
		}
		var now review.Session
		if resultsDir != "" {
			if now, _, err = sessionFromResults(declPath, orgName, resultsDir, scopeAssets); err != nil {
				return nil, err
			}
		} else {
			b, got, err := sessionFromMerge(declPath, orgName, upstreamOrg, scopeAssets)
			if err != nil {
				return nil, err
			}
			in, now = got, b.Session
			from = "merge " + now.Merge.Version
		}
		next, r, err := review.Rereview(prev, now)
		if err != nil {
			return nil, err
		}
		rep = r
		raw, err := review.Encode(next)
		if err != nil {
			return nil, err
		}
		return []store.Change{{Path: out, Content: raw, Backup: true}}, nil
	})
	if err != nil {
		return err
	}
	if in.report != nil {
		warnMerged(in.report)
	}
	fmt.Fprintf(os.Stderr, "rereviewed %s (%s): %d kept · %d moved to previous · %d new · %d gone · policies %d kept, %d moved\n",
		prev.SessionID, from, rep.Kept, rep.Moved, rep.New, rep.Gone, rep.PoliciesKept, rep.PoliciesMoved)
	if rep.DeclarationChanged {
		fmt.Fprintln(os.Stderr, "   the declaration changed: every conclusion went to \"previous\" (reference values); judge each item again")
	}
	if rep.PolicyChanged {
		fmt.Fprintln(os.Stderr, "   the asset-scope policy changed: items whose management or evidence is the same kept their conclusion, but the approval has to be given again")
	}
	if rep.SignatureDropped {
		fmt.Fprintln(os.Stderr, "   the signature was removed; sign again after judging")
	}
	if existed {
		fmt.Fprintf(os.Stderr, "   written to %s (the bytes it replaced are kept as %s.prev)\n", out, out)
	} else {
		fmt.Fprintf(os.Stderr, "   written to %s\n", out)
	}
	return nil
}

// newRoundMerged — `new-round <old-session.json> -decl <declaration.json> -merged -o <new-session.json>`. 결과 폴더로 연 세션을 같은
// 규칙 · 정책에서 머지 기반 새 회차로 넘긴다. 화면과 같은 함수(rulesetround.PreviewMerge · Open)를 쓴다. 두 저장소는 읽기만 한다.
func newRoundMerged(oldPath, declPath, resultsDir, scopeAssets, orgName, upstreamOrg, out, reportPath, stateDir string) error {
	if resultsDir != "" {
		return errMergedWith
	}
	if declPath == "" || out == "" {
		return errors.New("new-round -merged needs -decl and -o: the new session is reconciled from the merge, " +
			"and it is written to a file as one transaction with the report")
	}
	if stateDir == "" {
		stateDir = store.DefaultDir(oldPath)
	}
	var in mergedInputs
	req := rulesetround.Request{OldPath: oldPath, OutPath: out, ReportPath: reportPath, Org: orgName, NewID: review.NewSessionID(),
		Merge: &rulesetround.MergeInput{Rebuild: func() (*review.Built, error) {
			b, got, err := sessionFromMerge(declPath, orgName, upstreamOrg, scopeAssets)
			in = got
			return b, err
		}}}
	// 파일 입력의 지문을 먼저 재고 미리 본다. 그 뒤 잠금 안에서 파일과 머지를 다시 견주어, 하나라도 바뀌었으면 아무것도 쓰지 않는다.
	chk, err := rulesetround.Snapshot(rulesetround.Inputs(oldPath, declPath, "", scopeAssets))
	if err != nil {
		return err
	}
	pre, err := rulesetround.PreviewMerge(req)
	if err != nil {
		return err
	}
	req.Merge.Version = pre.Merge.Version
	targets, err := rulesetround.Targets(req)
	if err != nil {
		return err
	}
	st, err := store.OpenCommand(stateDir, targets, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	res, err := rulesetround.Open(st, req, chk, store.CommandWait)
	if err != nil {
		return err
	}
	warnMerged(in.report)
	fmt.Fprintf(os.Stderr, "new round %s from the merge %s\n   to review: %d (%d mandatory), was %d (%d mandatory)\n   session: %s\n   report:  %s\n",
		res.NewSessionID, pre.Merge.Version, pre.New.Items, pre.New.Mandatory, pre.Old.Items, pre.Old.Mandatory, out, res.Report)
	if res.Archive != "" {
		fmt.Fprintf(os.Stderr, "   the old session was moved to %s\n", res.Archive)
	}
	fmt.Fprintln(os.Stderr, "   earlier conclusions are reference values only (\"previous\"); judge each item again before close")
	fmt.Fprintln(os.Stderr, "   delta -merged can compare after this session is finalized into the ledger")
	return nil
}

// warnUnchecked — pqcota 이력에서 미반영 관측을 확인하지 못했으면 알린다(이슈 #9). 머지는 기록 저장소만으로 만들었고 확정도
// 막지 않는다. 확정하면 영수증에 확인하지 못한 것과 그 분류가 남는다.
func warnUnchecked(r *report.Result) {
	c := r.UpstreamCheck()
	if c.Checked {
		return
	}
	fmt.Fprintf(os.Stderr, "⚠ observations not absorbed yet could not be checked in the pqcota history (%s: %s); the merge is built "+
		"from the record store alone, and a finalization records that this was not checked\n", c.Class(), upstreamNote(c))
}

// upstreamNote — 확인하지 못한 까닭을 연결 정보 없이. 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 분류로.
func upstreamNote(c merge.UpstreamCheck) string {
	if errors.Is(c.Err, merge.ErrQueryFailed) && !errors.Is(c.Err, merge.ErrHistoryUnreachable) {
		return merge.ErrQueryFailed.Error() + ": " + upstream.Classify(c.Err)
	}
	if c.Err == nil {
		return "not checked"
	}
	return c.Err.Error()
}

// checkMergedClose — 확정 검사. 머지 기반 세션이면 머지를 조회 전용으로 다시 만들어 세션의 기록과 견주고([review.CheckMerge]), 아니면
// [checkResultsClose]다. 기록 저장소를 읽지 못하면 확정하지 않는다: 지금의 머지를 모르면 세션이 맞는지도 모른다. pqcota 이력은 머지 세션의
// 미반영 확인에만 쓰고, 확인하지 못해도 확정한다(이슈 #9). 정책은 활성 정책이다(이슈 #15).
func checkMergedClose(sf review.Session, declPath, orgName, upstreamOrg, scopeAssets string) (closeCheck, error) {
	if sf.Merge == nil {
		return checkResultsClose(sf, orgName, upstreamOrg, scopeAssets)
	}
	if declPath == "" {
		return closeCheck{}, fmt.Errorf("%w: a session opened from the merge needs -decl <declaration.json> to be finalized", review.ErrMergeStale)
	}
	in, err := loadMerged(declPath, scopeAssets, orgName, upstreamOrg)
	if err != nil {
		return closeCheck{}, fmt.Errorf("%w: rebuilding the merge failed, so the session cannot be checked: %w", review.ErrMergeStale, err)
	}
	if sf.ScopePolicyDigestV1 != in.active.Digest {
		return closeCheck{}, staleUnderActive(sf, in.active)
	}
	now, err := review.MergeRefOf(in.report, in.decl)
	if err != nil {
		return closeCheck{}, err
	}
	if err := review.CheckMerge(sf, now, in.report.UnabsorbedCount(), len(in.report.UnmigratedRemovals())); err != nil {
		return closeCheck{}, err
	}
	warnUnchecked(in.report)
	warnExclusions(in.report)
	c := in.report.UpstreamCheck()
	return closeCheck{digest: in.active.Digest, active: in.active,
		merge: &store.ReceiptMerge{Version: now.Version, UpstreamChecked: c.Checked, UpstreamNotChecked: c.Class()}}, nil
}

func orNone(digest string) string {
	if digest == "" {
		return "no recorded policy"
	}
	return digest
}
