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

// buildMerged — 두 저장소를 열고 머지 기반 보고서를 만든다. 오류에는 연결 정보를 싣지 않는다.
func buildMerged(d decl.Declaration, policy *scope.AssetPolicy, orgName, upstreamOrg string) (*report.Result, error) {
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return nil, err
	}
	if d.OrgOrDefault() != orgName {
		return nil, fmt.Errorf("%w (declaration: %s, -org: %s)", report.ErrMergeOrg, d.OrgOrDefault(), orgName)
	}
	var miss []string
	if os.Getenv(upstream.DSNEnv) == "" {
		miss = append(miss, upstream.DSNEnv+" (the pqcota history)")
	}
	if os.Getenv(decision.DSNEnv) == "" {
		miss = append(miss, decision.DSNEnv+" (the pqcaton record store, a read-only account is enough)")
	}
	if len(miss) > 0 {
		return nil, fmt.Errorf("-merged needs %s", strings.Join(miss, " and "))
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
		return nil, fmt.Errorf("opening the pqcaton record store: %s", storeError(err))
	}
	defer st.Close()
	r, err := report.BuildMerged(context.Background(), st, hist, d, policy)
	if err != nil {
		return nil, storeError(err)
	}
	return r, nil
}

// storeError — 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 연결 정보 없는 분류로.
func storeError(err error) error {
	for _, known := range []error{merge.ErrSchemaNotReady, merge.ErrOrgMismatch, merge.ErrHistoryChanged, merge.ErrHistoryMismatch,
		report.ErrMergeOrg, decision.ErrRLSInert, org.ErrEmpty} {
		if errors.Is(err, known) {
			return err
		}
	}
	if errors.Is(err, merge.ErrQueryFailed) {
		return fmt.Errorf("%w: %s", merge.ErrQueryFailed, upstream.Classify(err))
	}
	return errors.New(merge.ClassifyStore(err))
}

// printMerged — 머지 기반 보고서에만 있는 절: 확인 못 함의 나눔, 과거 검출 · 미선언, 흡수 안내.
func printMerged(w io.Writer, r *report.Result, orgName, policyPath, declPath string) {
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
	printExclusions(w, r)
	printUnprocessed(w, r)
	printUnmigrated(w, r)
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
	// 안내에는 조직 · 대상 · 정책만. 연결 정보는 환경 변수 이름으로만 적는다.
	pol := policyPath
	if pol == "" {
		pol = "[policy.csv ...]"
	}
	fmt.Fprintf(w, "  absorb them first (organization %s, nodes above, policy %s); %s needs an account that can read the pqcota history, "+
		"%s one that can write the pqcaton record store:\n", orgName, pol, upstream.DSNEnv, decision.DSNEnv)
	fmt.Fprintf(w, "    pqcaton-decide absorb %s %s -org %s\n", declPath, pol, orgName)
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
			what = "no observation loaded under the current conditions in the pqcota history (collect or ingest it under this policy)"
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
