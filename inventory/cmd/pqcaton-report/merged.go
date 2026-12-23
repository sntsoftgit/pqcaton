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
	"strings"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// mergedHistory · mergedStore — 머지 보고서가 읽는 두 저장소. 시험이 메모리 구현으로 바꾼다.
type (
	mergedHistory interface {
		report.MergeHistory
		Close()
	}
	mergedStore interface {
		merge.Store
		Close()
	}
)

var (
	openMergedHistory = func(dsn, orgName string) (mergedHistory, error) {
		return upstream.OpenPgHistory(dsn, orgName)
	}
	// 보고서는 **조회 전용**으로 연다: 표를 만들거나 보완하지 않고, 연결도 읽기 전용 트랜잭션이다.
	openMergedStore = func(ctx context.Context, dsn string, o org.ID) (mergedStore, error) {
		return merge.OpenPgStoreReadOnly(ctx, dsn, o)
	}
)

// errMergedArgs — -merged에 선언 말고 다른 것을 함께 주었다. 결과 폴더와 머지 중 어느 것을 보는지 모호하다.
var errMergedArgs = errors.New("-merged reads the merge, not a results folder: give the declaration only, " +
	"and put the options before it (pqcaton-report -merged [-org <name>] [-dot <file>] <declaration.json>)")

// mergedArgs — -merged의 위치 인자는 선언 하나다. 폴더이거나 둘 이상이면 거절한다.
func mergedArgs(args []string) error {
	if len(args) != 1 {
		return errMergedArgs
	}
	if fi, err := os.Stat(args[0]); err == nil && fi.IsDir() {
		return fmt.Errorf("%w; %s is a folder", errMergedArgs, args[0])
	}
	return nil
}

// upstreamNote — 미반영 확인에 실패한 까닭을 연결 정보 없이. 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 분류로.
func upstreamNote(c merge.UpstreamCheck) string {
	if errors.Is(c.Err, merge.ErrQueryFailed) && !errors.Is(c.Err, merge.ErrHistoryUnreachable) {
		return merge.ErrQueryFailed.Error() + ": " + upstream.Classify(c.Err)
	}
	if c.Err == nil {
		return "not checked"
	}
	return c.Err.Error()
}

// policyArgs — 정책에 관한 입력. 머지의 정책은 활성화 기록이 정한다(이슈 #15).
type policyArgs struct {
	file   string // PQCATON_SCOPE_ASSETS. 정책을 고르지 않는다: 활성 정책과 같은지만 본다
	digest string // -policy: 재현에 쓸, 전에 활성화한 정책의 적용 지문. 비면 활성 정책
}

// policy — 쓸 정책과, 지금의 활성 정책. digest를 주지 않으면 둘이 같다.
func (a policyArgs) policy(ctx context.Context, st merge.Store) (use, active *merge.ActivePolicy, err error) {
	if active, err = merge.ActiveFor(ctx, st, a.file); err != nil || a.digest == "" {
		return active, active, err
	}
	use, err = merge.ActivatedAs(ctx, st, a.digest)
	return use, active, err
}

// resultsPolicy — 결과 폴더 보고서의 정책과 그 출처를 적은 줄(이슈 #15 결정 9). PQCATON_DSN이 있으면 활성 정책이고, 없으면 file이다.
func resultsPolicy(file, orgName string) (*scope.AssetPolicy, string, error) {
	dsn := os.Getenv(decision.DSNEnv)
	if dsn == "" {
		p, err := review.LoadAssetPolicy(file)
		if err != nil {
			return nil, "", err
		}
		from := "no file given"
		if file != "" {
			from = "file " + file
		}
		return p, fmt.Sprintf("asset-scope policy: %s (%s), not an activated policy: %s is not set, so what is managed here is not what the merge or the "+
			"finalizations on record say", invscope.PolicyDigest(p), from, decision.DSNEnv), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), upstream.Timeout)
	defer cancel()
	st, err := openMergedStore(ctx, dsn, org.ID(orgName))
	if err != nil {
		return nil, "", fmt.Errorf("opening the pqcaton record store for the active policy: %w", storeError(err))
	}
	defer st.Close()
	a, err := merge.ActiveFor(ctx, st, file)
	if err != nil {
		return nil, "", storeError(err)
	}
	return a.Policy, fmt.Sprintf("asset-scope policy: %s, activation %d (approved by %s)", a.Digest, a.Seq, a.Approver), nil
}

// buildMerged — 두 저장소를 열고 활성 정책으로 머지 기반 보고서를 만든다. 오류에는 연결 정보를 싣지 않는다.
func buildMerged(d decl.Declaration, pol policyArgs, orgName, upstreamOrg string) (*report.Result, *merge.ActivePolicy, error) {
	var r *report.Result
	var use *merge.ActivePolicy
	err := withStores(d, orgName, upstreamOrg, func(st mergedStore, hist mergedHistory) error {
		ctx := context.Background()
		var err error
		if use, _, err = pol.policy(ctx, st); err != nil {
			return err
		}
		r, err = report.BuildMerged(ctx, st, hist, d, use.Policy)
		return err
	})
	return r, use, err
}

// replayed — 재현한 보고서와 그것이 쓴 정책, 지금 머지와의 견줌(못 견주었으면 그 까닭).
type replayed struct {
	r           *report.Result
	policy      *merge.ActivePolicy
	diff        report.ReplayDiff
	notCompared string
}

// buildReplay — 순번 at의 머지를 재현한 보고서(이슈 #13). **기록 저장소만 연다**(결정 2): PQCOTA_DSN이 없어도 된다. 최신 칸이면
// 지금 머지와 견주는데, 지금 머지는 이력을 읽어 만들므로 PQCOTA_DSN이 있고 이력을 열 수 있을 때만 견준다. 못 견주면 그 까닭을 남긴다.
func buildReplay(d decl.Declaration, pol policyArgs, orgName, upstreamOrg string, from, at int64, transition *int64) (replayed, error) {
	var out replayed
	err := withRecordStore(d, orgName, func(st mergedStore) error {
		ctx := context.Background()
		use, active, err := pol.policy(ctx, st)
		if err != nil {
			return err
		}
		policy := use.Policy
		out.policy = use
		var r *report.Result
		if transition != nil {
			r, err = report.BuildReplayRangeAt(ctx, st, d, policy, from, at, *transition)
		} else {
			r, err = report.BuildReplayRange(ctx, st, d, policy, from, at)
		}
		if err != nil {
			return err
		}
		out.r = r
		// 지금 머지와 견주는 것은 처음부터의 최신 칸뿐이다(구간 재현은 지금 머지와 견줄 대상이 아니다).
		if r.Replay.At != r.Replay.Head || r.Replay.From != 1 {
			return nil
		}
		if use.Digest != active.Digest {
			out.notCompared = "the replay uses " + use.Digest + ", which is not the active policy"
			return nil
		}
		if transition != nil {
			out.notCompared = "the replay is fixed to reprocessing commit " + fmt.Sprint(*transition)
			return nil
		}
		uorg, err := upstream.OrgFor(upstreamOrg, orgName)
		if err != nil {
			return err
		}
		if os.Getenv(upstream.DSNEnv) == "" {
			out.notCompared = upstream.DSNEnv + " is not set"
			return nil
		}
		hist, err := openMergedHistory(os.Getenv(upstream.DSNEnv), uorg)
		if err != nil {
			out.notCompared = "the pqcota history could not be opened: " + upstream.Classify(err)
			return nil
		}
		defer hist.Close()
		cur, err := report.BuildMerged(ctx, st, hist, d, policy)
		if err != nil {
			return err
		}
		if c := cur.UpstreamCheck(); !c.Checked {
			out.notCompared = "the latest merge could not check the pqcota history (" + c.Class() + ")"
			return nil
		}
		// 장부 순번이 그대로여도 그 사이에 다른 정책이 활성화되었으면 cur은 지금 머지가 아니다. cur을 만든 뒤에 본다.
		now, err := merge.Active(ctx, st)
		if err != nil {
			return err
		}
		if now.Digest != use.Digest {
			out.notCompared = fmt.Sprintf("the active policy changed to %s (activation %d) after the replay was made", now.Digest, now.Seq)
			return nil
		}
		out.diff = report.CompareReplay(r, cur)
		out.notCompared = out.diff.NotCompared
		return nil
	})
	return out, err
}

// buildTimeline — 머지 타임라인 한 쪽. 기록 저장소만 연다.
func buildTimeline(d decl.Declaration, pol policyArgs, orgName string, before int64, limit int) (*merge.Timeline, error) {
	var t *merge.Timeline
	err := withRecordStore(d, orgName, func(st mergedStore) error {
		ctx := context.Background()
		use, _, err := pol.policy(ctx, st)
		if err != nil {
			return err
		}
		t, err = report.TimelineOf(ctx, st, d, use.Policy, before, limit)
		return err
	})
	return t, err
}

// withRecordStore — 기록 저장소만 조회 전용으로 열어 f를 부른다. 오류에는 연결 정보를 싣지 않는다.
func withRecordStore(d decl.Declaration, orgName string, f func(mergedStore) error) error {
	if d.OrgOrDefault() != orgName {
		return fmt.Errorf("%w (declaration: %s, -org: %s)", report.ErrMergeOrg, d.OrgOrDefault(), orgName)
	}
	if os.Getenv(decision.DSNEnv) == "" {
		return fmt.Errorf("-at and -timeline need %s (the pqcaton record store, a read-only account is enough)", decision.DSNEnv)
	}
	ctx, cancel := context.WithTimeout(context.Background(), upstream.Timeout)
	st, err := openMergedStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	cancel()
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s", storeError(err))
	}
	defer st.Close()
	if err := f(st); err != nil {
		return storeError(err)
	}
	return nil
}

// withStores — 두 저장소를 열어 f를 부른다. f의 오류도 연결 정보 없이 돌려준다.
func withStores(d decl.Declaration, orgName, upstreamOrg string, f func(mergedStore, mergedHistory) error) error {
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return err
	}
	if d.OrgOrDefault() != orgName {
		return fmt.Errorf("%w (declaration: %s, -org: %s)", report.ErrMergeOrg, d.OrgOrDefault(), orgName)
	}
	var miss []string
	if os.Getenv(upstream.DSNEnv) == "" {
		miss = append(miss, upstream.DSNEnv+" (the pqcota history)")
	}
	if os.Getenv(decision.DSNEnv) == "" {
		miss = append(miss, decision.DSNEnv+" (the pqcaton record store, a read-only account is enough)")
	}
	if len(miss) > 0 {
		return fmt.Errorf("-merged needs %s", strings.Join(miss, " and "))
	}
	// 이력을 열지 못해도 머지는 기록 저장소만으로 만든다(이슈 #9). 미반영 확인만 「확인하지 못함」이 된다.
	var hist mergedHistory
	hist, err = openMergedHistory(os.Getenv(upstream.DSNEnv), uorg)
	if err != nil {
		hist = merge.Unreachable(org.ID(uorg), fmt.Errorf("%w: %s", merge.ErrHistoryUnreachable, upstream.Classify(err)))
	}
	defer hist.Close()
	ctx, cancel := context.WithTimeout(context.Background(), upstream.Timeout)
	st, err := openMergedStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	cancel()
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s", storeError(err))
	}
	defer st.Close()
	if err := f(st, hist); err != nil {
		return storeError(err)
	}
	return nil
}

// storeError — 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 연결 정보 없는 분류로.
func storeError(err error) error {
	for _, known := range []error{merge.ErrSchemaNotReady, merge.ErrSchemaNeedsTransition, merge.ErrReplaySeq, merge.ErrInvalid, merge.ErrOrgMismatch, merge.ErrHistoryChanged, merge.ErrHistoryMismatch,
		report.ErrMergeOrg, decision.ErrRLSInert, org.ErrEmpty, merge.ErrNoActivePolicy, merge.ErrPolicyFileDiffers, merge.ErrPolicyNotActivated,
		merge.ErrPreservedCorrupt} {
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

// printMerged — 머지 기반 보고서에만 있는 절: 확인 못 함의 나눔, 과거 검출 · 미선언, 흡수 안내.
func printMerged(w io.Writer, r *report.Result, pol *merge.ActivePolicy, orgName, declPath string) {
	fmt.Fprintln(w, "\n──────── ④ From the merge — what the latest results no longer show ────────")
	plain, unconfirmed := r.UnobservedSplit()
	fmt.Fprintf(w, "  UNOBSERVED %d = not seen %d + seen only in earlier results %d (could not be confirmed now; still to be judged)\n",
		plain+unconfirmed, plain, unconfirmed)
	for _, a := range r.Assets {
		if len(a.Unconfirmed) > 0 {
			fmt.Fprintf(w, "    %-12s %-8s %-28s why: %s\n", a.Key.NodeID, a.Key.Runtime, a.Key.Component, strings.Join(a.Unconfirmed, ", "))
		}
	}
	for _, e := range r.Edges {
		if len(e.Unconfirmed) > 0 {
			fmt.Fprintf(w, "    %s → %s :%d %s  why: %s\n", e.Key.Src, e.Key.Dst, e.Key.Port, e.Key.Proto, strings.Join(e.Unconfirmed, ", "))
		}
	}

	fmt.Fprintf(w, "\n  detected earlier, not declared: %d (not reconciled and not mandatory to judge)\n", len(r.Past))
	for _, p := range r.Past {
		what := p.ItemKey
		switch {
		case p.Kind == merge.ItemAsset && p.Asset.NodeID != "":
			what = fmt.Sprintf("%s %s %s", p.Asset.NodeID, p.Asset.Runtime, p.Asset.Component)
		case p.Kind == merge.ItemEdge && p.Edge.Src != "":
			what = fmt.Sprintf("%s → %s :%d %s", p.Edge.Src, p.Edge.Dst, p.Edge.Port, p.Edge.Proto)
		}
		last := "no time on record"
		if p.LastNs != 0 {
			last = "last " + time.Unix(0, p.LastNs).UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(w, "    %-5s %s · %s · %s", p.Kind, what, last, p.State)
		if len(p.Why) > 0 {
			fmt.Fprintf(w, " (%s)", strings.Join(p.Why, ", "))
		}
		fmt.Fprintln(w)
	}

	if v := r.Merge; v != nil {
		if len(v.Unavailable) > 0 {
			fmt.Fprintf(w, "\n  %d result(s) the merge uses have no original kept in the record store (absorbed before v0.40.0) and can no longer be read in the pqcota history: the summaries and identifiers remain; the originals cannot be checked again\n", len(v.Unavailable))
		}
		for _, n := range v.Upstream {
			if n.PrunedBeforeAbsorb {
				fmt.Fprintf(w, "  ⚠ node %s: observations may have been pruned before they were absorbed\n", n.NodeID)
			}
		}
	}
	printPolicy(w, r, pol)
	printExclusions(w, r)
	printUnprocessed(w, r)
	printUnmigrated(w, r)
	if r.Replay != nil {
		return // 재현은 이력을 읽지 않는다. 그 사실은 ⑤에 적는다
	}
	if c := r.UpstreamCheck(); !c.Checked {
		fmt.Fprintf(w, "\n  ⚠ observations not absorbed yet could not be checked in the pqcota history (%s: %s); the merge above is built from the record store alone\n",
			c.Class(), upstreamNote(c))
		return
	}
	un := r.Unabsorbed()
	except := ""
	if len(r.AbsorbExclusions()) > 0 {
		except = ", except the excluded ones above,"
	}
	if len(un) == 0 {
		if r.Merge == nil || len(r.Merge.Merged.Unprocessed) == 0 {
			fmt.Fprintln(w, "\n  every observation of the target nodes in the pqcota history"+except+" is absorbed and processed under the current conditions")
		} else {
			fmt.Fprintln(w, "\n  every observation of the target nodes in the pqcota history"+except+" is absorbed, but the results listed above are not processed under the current conditions")
		}
		return
	}
	nodes := make([]string, 0, len(un))
	for n := range un {
		nodes = append(nodes, n)
	}
	slices.Sort(nodes)
	fmt.Fprintln(w, "\n  ⚠ observations in the pqcota history that are not absorbed yet - this report does not include them:")
	for _, n := range nodes {
		seqs := make([]string, 0, len(un[n]))
		for _, s := range un[n] {
			seqs = append(seqs, fmt.Sprint(s))
		}
		fmt.Fprintf(w, "    node %s: observation %s\n", n, strings.Join(seqs, ", "))
	}
	// 안내에는 조직 · 대상만. 연결 정보는 환경 변수 이름으로만 적는다.
	fmt.Fprintf(w, "  absorb them first (organization %s, nodes above); %s needs an account that can read the pqcota history, "+
		"%s one that can write the pqcaton record store:\n", orgName, upstream.DSNEnv, decision.DSNEnv)
	fmt.Fprintf(w, "    pqcaton-decide absorb %s -org %s\n", declPath, orgName)
}

// printPolicy — 관리 · 제외를 정한 정책과, 그 정책을 적용하지 못한 것(이슈 #15): 재처리하지 않은 관측, 출처 없는 옛 관측에서 적재할 때
// 빠진 자산.
func printPolicy(w io.Writer, r *report.Result, pol *merge.ActivePolicy) {
	if r.Merge == nil {
		return
	}
	m := r.Merge.Merged
	what := "file " + short(pol.FileSHA256)
	if pol.FileSHA256 == "" {
		what = "no policy"
	}
	fmt.Fprintf(w, "\n  asset-scope policy: %s, activation %d (%s, approved by %s, %s), applied now to every record; not the policy the observations were loaded under\n",
		m.PolicyDigest, pol.Seq, what, pol.Approver, pol.ActivatedAt.Format(time.RFC3339))
	if n := len(m.Unreprocessed); n > 0 {
		fmt.Fprintf(w, "  ⚠ %d observation(s) absorbed before v0.44.0 are not reprocessed yet: assets the policy left out then may be missing or of unknown "+
			"management, and a session opened from this merge cannot be finalized. Run pqcaton-decide reprocess (or absorb, if the originals are "+
			"only in the pqcota history)\n", n)
	}
	for _, x := range m.LegacyExclusions {
		what := fmt.Sprintf("%d asset(s) were left out by the policy in use then, and what they were is not on record", x.Excluded)
		if x.Excluded == 0 {
			what = "whether the policy in use then left assets out is not on record"
		}
		fmt.Fprintf(w, "  node %s: observation %d was loaded without sources; %s\n", x.NodeID, x.Seq, what)
	}
}

// printExclusions — 관측 반영 제외. 흡수하지 않은 관측과 따로 세고, 사유와 지금의 판단을 늘 보인다.
func printExclusions(w io.Writer, r *report.Result) {
	ex := r.AbsorbExclusions()
	if len(ex) == 0 {
		return
	}
	in, gone := 0, 0
	for _, n := range ex {
		in += len(n.InHistory)
		gone += len(n.Pruned)
	}
	fmt.Fprintf(w, "\n  ⚠ observations a person excluded from absorbing: %d in the pqcota history, %d pruned since - the merge does not use them:\n", in, gone)
	for _, n := range ex {
		for _, x := range n.InHistory {
			report.WriteExclusion(w, "    ", x, "")
		}
		for _, x := range n.Pruned {
			report.WriteExclusion(w, "    ", x, " (pruned)")
		}
	}
}

// printUnprocessed — 현재 처리 조건으로 처리하지 못한 결과(merge.Merged.Unprocessed). **그 결과의 검출은 이 보고서에 없다** -
// 자산이 없었던 것과 복원하지 못한 것을 가르도록 결과마다 상태와 이유를 적는다.
func printUnprocessed(w io.Writer, r *report.Result) {
	if r.Merge == nil || len(r.Merge.Merged.Unprocessed) == 0 {
		return
	}
	un := r.Merge.Merged.Unprocessed
	fmt.Fprintf(w, "\n  ⚠ results not processed under the current conditions: %d - their detections are not in this report:\n", len(un))
	for _, s := range un {
		var what string
		switch {
		case s.State == merge.Unreproduced:
			what = "cannot be restored: absorbed, but its processing conditions were not reproduced (" + strings.Join(s.Reasons, ", ") + ")"
		case s.Upstream == merge.UpstreamUnabsorbed:
			what = "no observation absorbed under the current conditions; the pqcota history has one (absorb it)"
		case s.Upstream == merge.UpstreamExcluded:
			what = "the observation that holds it under the current conditions is excluded from absorbing"
		case s.Upstream == merge.UpstreamNotLoaded:
			what = "no observation loaded under the current conditions in the pqcota history (collect it, or ingest it again under the current ruleset)"
		default:
			what = "no observation absorbed under the current conditions"
		}
		h := s.Source.Hash
		if len(h) > 12 {
			h = h[:12]
		}
		fmt.Fprintf(w, "    node %s · %s · result %s: %s\n", s.NodeID, s.UnitKey, h, what)
	}
}

// printUnmigrated — 옛 통신 키(v0.40.0까지)를 새 키로 옮기지 못한 것(v0.41.0). 옮기지 못한 제거는 그 머지로 연 세션의 확정을 막으므로
// 제거 순번 · 옛 키 · 까닭 · 붙잡은 항목과 푸는 명령을 적는다. 옮기지 못한 검출은 그 근거가 이 보고서에 없다는 것만 알린다.
func printUnmigrated(w io.Writer, r *report.Result) {
	if r.Merge == nil {
		return
	}
	m := r.Merge.Merged
	if len(m.UnmigratedRemovals) > 0 {
		fmt.Fprintf(w, "\n  ⚠ removals whose old edge key could not be moved to the current key: %d - a session opened from this merge cannot be finalized:\n",
			len(m.UnmigratedRemovals))
		for _, u := range m.UnmigratedRemovals {
			fmt.Fprintf(w, "    removal %d · node %s · old key %s · %s\n", u.Removal.Seq, u.Removal.NodeID, u.Removal.ItemKey, u.Reason)
			if len(u.Candidates) == 0 {
				fmt.Fprintf(w, "      holds node %s: no edge in the originals matches the old key\n", u.Removal.NodeID)
			}
			for _, k := range u.Candidates {
				fmt.Fprintf(w, "      holds %s\n", k)
			}
		}
		fmt.Fprintln(w, "    to release them: pqcaton-decide cancel-removal -seq <removal> -reason <text>, then remove what still has to go with "+
			"pqcaton-decide remove-item -edge <key> -reason <text>")
	}
	if len(m.UnmigratedEdges) > 0 {
		fmt.Fprintf(w, "\n  ⚠ edge detections whose old key could not be moved to the current key: %d - they are not in this report:\n",
			len(m.UnmigratedEdges))
		for _, u := range m.UnmigratedEdges {
			h := u.Source.Hash
			if len(h) > 12 {
				h = h[:12]
			}
			fmt.Fprintf(w, "    node %s · result %s · old key %s · %s\n", u.NodeID, h, u.ItemKey, u.Reason)
		}
	}
}

// printReplay — 재현 보고서의 머리말(이슈 #13): 어느 순번의 머지인지, 무엇을 읽지 않았는지, 최신 칸이면 지금 머지와의 차이.
func printReplay(w io.Writer, x replayed) {
	rv, diff, notCompared := x.r.Replay, x.diff, x.notCompared
	if rv.From > 1 {
		fmt.Fprintf(w, "\n──────── ⑤ Replay — the merge of commits %d to %d (the ledger ends at %d) ────────\n", rv.From, rv.At, rv.Head)
		f := rv.FromCommit
		fmt.Fprintf(w, "  from commit %d: %s, %d row(s), recorded %s\n", f.Seq, f.Kind, f.RowsAdded, f.At.Format(time.RFC3339))
	} else {
		fmt.Fprintf(w, "\n──────── ⑤ Replay — the merge as of commit %d of %d ────────\n", rv.At, rv.Head)
	}
	c := rv.Commit
	fmt.Fprintf(w, "  commit %d: %s, %d row(s), recorded %s\n", c.Seq, c.Kind, c.RowsAdded, c.At.Format(time.RFC3339))
	if rv.From == 1 && rv.FromCommit.Kind == merge.CommitTransition {
		fmt.Fprintln(w, "  includes commit 1, the transition point: every record kept before v0.42.0, whose order was never recorded")
	}
	if rv.From > 1 {
		fmt.Fprintln(w, "  only the absorbs and run links of these commits are replayed, with what they brought; removals and absorb exclusions "+
			"apply as they stood at the last commit")
		if len(rv.NoAbsorbInRange) > 0 {
			fmt.Fprintf(w, "  no observation absorbed in this range: %s (not the same as never observed)\n", strings.Join(rv.NoAbsorbInRange, ", "))
		}
	}
	if t := rv.Identity.Transition; t > 0 {
		fmt.Fprintf(w, "  observations absorbed before v0.44.0 are read as reprocessed up to commit %d; -transition %d gives this replay again after a later reprocess\n", t, t)
	}
	writeIdentity(w, "  ", rv.Identity, rv.Version)
	fmt.Fprintln(w, "  read-only: sessions, rereviews, finalizing and removals take the latest merge only")
	fmt.Fprintln(w, "  built from the record store alone: the pqcota history is not read, so observations not absorbed then are not listed, "+
		"and the targets come from the declaration and the records up to this commit")
	switch {
	case rv.At != rv.Head:
	case notCompared != "":
		fmt.Fprintf(w, "  not compared with the latest merge: %s\n", notCompared)
	case diff.Differs:
		fmt.Fprintf(w, "  ⚠ the latest merge differs (version %s): it reads the pqcota history", diff.CurrentVersion)
		if len(diff.WidenedNodes) > 0 {
			fmt.Fprintf(w, ", which adds node(s) %s", strings.Join(diff.WidenedNodes, ", "))
		}
		fmt.Fprintln(w, "; old edge keys moved with originals from the history also differ")
	case diff.Compared:
		fmt.Fprintln(w, "  the latest merge is the same")
	}
}

// writeIdentity — 재현의 식별(결정 3). 둘이 같으면 같은 머지다.
func writeIdentity(w io.Writer, indent string, id merge.ReplayIdentity, version string) {
	fmt.Fprintf(w, "%sidentity: organization %s · commits %d-%d · reprocessing %d · %s · %s · processing %s · declaration %s · policy %s · nodes %s · merge version %s\n",
		indent, id.Org, id.From, id.Seq, id.Transition, id.VersionRule, id.ReplayRule, short(id.KeysDigest), short(id.DeclDigest), short(id.PolicyDigest),
		strings.Join(id.Nodes, ", "), version)
}

// short — 지문의 앞 열두 자. 앞에 붙은 판 이름(「scope-policy-v1:」)은 뺀다.
func short(digest string) string {
	if i := strings.LastIndex(digest, ":"); i >= 0 {
		digest = digest[i+1:]
	}
	if digest == "" {
		return "-"
	}
	if len(digest) > 12 {
		return digest[:12]
	}
	return digest
}

// writeCommit — 장부 줄 하나: 번호 · 종류 · 더한 행 수 · 기록 시각 · 대상.
func writeCommit(w io.Writer, indent string, c merge.CommitRecord, t merge.CommitTargets) {
	fmt.Fprintf(w, "%scommit %d %s, %d row(s), %s", indent, c.Seq, c.Kind, c.RowsAdded, c.At.Format(time.RFC3339))
	var on []string
	if len(t.Nodes) > 0 {
		on = append(on, "nodes "+strings.Join(t.Nodes, ", "))
	}
	if len(t.Observations) > 0 {
		seqs := make([]string, 0, len(t.Observations))
		for _, s := range t.Observations {
			seqs = append(seqs, fmt.Sprint(s))
		}
		on = append(on, "observations "+strings.Join(seqs, ", "))
	}
	if len(t.Items) > 0 {
		on = append(on, "items "+strings.Join(t.Items, ", "))
	}
	if len(on) > 0 {
		fmt.Fprintf(w, " · %s", strings.Join(on, " · "))
	}
	fmt.Fprintln(w)
}

// printTimeline — 머지 타임라인(새 칸부터). 칸 하나는 머지 버전이 같은 순번 구간이고, 그 칸의 장부 줄을 모두 적는다.
func printTimeline(w io.Writer, t *merge.Timeline, declPath, orgName string) {
	fmt.Fprintf(w, "merge timeline of organization %s (the ledger ends at commit %d); each slot is a run of commits with the same merge version\n", orgName, t.Head)
	if len(t.Slots) == 0 {
		fmt.Fprintln(w, "  no commit yet")
		return
	}
	for _, s := range t.Slots {
		fmt.Fprintf(w, "\n  slot %d-%d · version %s\n", s.Start, s.End, s.Version)
		writeIdentity(w, "    ", s.Identity, s.Version)
		writeCommit(w, "    ", s.Commit.CommitRecord, s.Commit.Targets)
		for _, f := range s.Folded {
			writeCommit(w, "    ", f.CommitRecord, f.Targets)
		}
	}
	fmt.Fprintf(w, "\n  replay one: pqcaton-report -merged -org %s -at <the end of a slot, or any commit> %s\n", orgName, declPath)
	if t.Next != 0 {
		fmt.Fprintf(w, "  older slots: pqcaton-report -merged -org %s -timeline -before %d %s\n", orgName, t.Next, declPath)
	}
}
