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

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// absorbHistory — 흡수가 읽는 pqcota 이력(관측 원장 · 노드 목록).
type absorbHistory interface {
	report.MergeHistory
	Close()
}

// absorbStore — 흡수가 쓰는 머지 저장소.
type absorbStore interface {
	merge.Store
	Close()
}

// openAbsorbHistory · openAbsorbStore — 시험이 메모리 구현으로 바꾼다.
var (
	openAbsorbHistory = func(dsn, orgName string) (absorbHistory, error) {
		return upstream.OpenPgHistory(dsn, orgName)
	}
	openAbsorbStore = func(ctx context.Context, dsn string, o org.ID) (absorbStore, error) {
		return merge.NewPgStore(ctx, dsn, o)
	}
	// transitionStore — prepare-store가 표를 갖추기 전에 v0.41.0 이하의 표를 커밋 장부로 바꾼다(이슈 #13).
	transitionStore = merge.Transition
)

// ErrNoTargets — 상류 이력에 선언 노드로 이어지는 노드가 없다.
var ErrNoTargets = errors.New("no node in the pqcota history links to a node of the declaration (by name, observed_as, or the host names its results carry)")

// missingDSN — 두 연결 설정 가운데 비어 있는 것의 이름. 값은 싣지 않는다.
func missingDSN() error {
	var miss []string
	if os.Getenv(upstream.DSNEnv) == "" {
		miss = append(miss, upstream.DSNEnv+" (the pqcota history)")
	}
	if os.Getenv(decision.DSNEnv) == "" {
		miss = append(miss, decision.DSNEnv+" (the pqcaton record store)")
	}
	if len(miss) == 0 {
		return nil
	}
	return fmt.Errorf("set %s; nothing was read or written", strings.Join(miss, " and "))
}

// absorb — 선언 노드에 이어지는 상류 노드의 관측을 머지 저장소로 흡수한다(설계안 5.11 둘째 단계). 정책은 쓰지 않는다: 모든
// 자산을 기록하고 정책은 머지를 읽을 때 적용한다(이슈 #15). 받은 정책 파일은 읽을 수 있는지만 본다. 결과는 노드마다 새로 흡수한 수 · 이미 흡수된 수 · 재현하지 못한 수와 그 이유로 나눠 적는다. 재현하지
// 못한 관측은 기록으로 보존되지만 처리 조건을 재현한 것으로 세지 않는다. 그 검출은 머지에 들지 않고, 옛 관측만 「확인 불가」
// 근거로 든다.
func absorb(w io.Writer, declPath string, policyPaths []string, orgName, upstreamOrg string) error {
	return absorbWith(w, declPath, policyPaths, orgName, upstreamOrg, "")
}

// absorbWith — absorb에 결과 폴더를 더한다. resultsDir가 있으면 그 폴더에 관측 실행이 남긴 기록으로 결과마다 실행 출처를
// 잇는다(이슈 #5 요구 4-h). 기록이 없는 폴더(외부 결과)는 잇지 않고 그렇다고 적는다.
func absorbWith(w io.Writer, declPath string, policyPaths []string, orgName, upstreamOrg, resultsDir string) error {
	uorg, err := upstream.OrgFor(upstreamOrg, orgName)
	if err != nil {
		return fmt.Errorf("%w; nothing was read or written", err)
	}
	d, err := decl.Load(declPath)
	if err != nil {
		return err
	}
	if d.OrgOrDefault() != orgName {
		return fmt.Errorf("%w (declaration: %s, -org: %s); nothing was read or written", report.ErrMergeOrg, d.OrgOrDefault(), orgName)
	}
	var pols []merge.Policy
	for _, p := range policyPaths {
		pol, err := merge.LoadPolicy(p)
		if err != nil {
			return err
		}
		pols = append(pols, pol)
	}
	if err := missingDSN(); err != nil {
		return err
	}
	hist, err := openAbsorbHistory(os.Getenv(upstream.DSNEnv), uorg)
	if err != nil {
		return fmt.Errorf("%w; nothing was written", err)
	}
	defer hist.Close()
	ctx := context.Background()
	st, err := openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()

	rows, err := st.Rows(ctx)
	if err != nil {
		return fmt.Errorf("reading the merge store: %s; nothing was written", recordStoreError(err))
	}
	targets, err := report.Targets(rows, hist, d.Nodes)
	if errors.Is(err, merge.ErrHistoryChanged) {
		return fmt.Errorf("%w; nothing was written", err)
	}
	if err != nil {
		return fmt.Errorf("%w: %s; nothing was written", upstream.ErrUnreachable, upstream.Classify(err))
	}
	// 기록이 이 이력의 것인지 모든 대상 노드를 먼저 본다. 노드마다 흡수하다 멈추면 앞 노드의 기록이 섞인다. 상류에 없는 이름도 넣는다:
	// 그 노드의 번호가 다른 노드의 것이 되었을 수 있다.
	if err := merge.CheckHistory(ctx, st, hist, targets); errors.Is(err, merge.ErrHistoryMismatch) {
		return fmt.Errorf("%w; nothing was written", err)
	} else if err != nil {
		return fmt.Errorf("%s; nothing was written", recordStoreError(err))
	}
	// 선언 이름 가운데 상류에 없는 것은 흡수할 것이 없다. 상류에 있는 것만 센다.
	ids, err := hist.Nodes()
	if err != nil {
		return fmt.Errorf("%w: %s; nothing was written", upstream.ErrUnreachable, upstream.Classify(err))
	}
	targets = slices.DeleteFunc(targets, func(t string) bool { return !slices.Contains(ids, t) })
	if len(targets) == 0 {
		return ErrNoTargets
	}

	fmt.Fprintf(w, "organization %s · %d node(s) in the pqcota history link to the declaration\n", orgName, len(targets))
	if len(pols) > 0 {
		fmt.Fprintf(w, "the %d policy file(s) given are not needed: absorbing records every asset, and the asset-scope policy is applied when the merge is read\n", len(pols))
	}
	a := &merge.Absorber{Store: st, Ledger: hist, DeferReprocess: true}
	var total absorbCount
	var refilled []int64
	for _, n := range targets {
		outs, err := a.AbsorbNode(ctx, n)
		for _, o := range outs {
			if o.Refilled {
				refilled = append(refilled, o.Seq)
			}
		}
		c := countAbsorb(outs)
		total.add(c)
		c.write(w, n)
		if err != nil {
			// 앞 관측의 흡수는 각자 한 트랜잭션으로 이미 끝났다. 무엇까지 썼는지 위에 적었다.
			return fmt.Errorf("absorbing node %s stopped: %s (the observations counted above were written)", n, recordStoreError(err))
		}
	}
	fmt.Fprintf(w, "total: %d newly absorbed · %d already absorbed · %d not reproduced\n", total.added, total.already, total.failed())
	if len(refilled) > 0 {
		n, err := merge.Reprocess(ctx, st, refilled...)
		if err != nil {
			return fmt.Errorf("the originals of %d observation(s) absorbed earlier were filled in from the history, but reprocessing them stopped: %s "+
				"(run pqcaton-decide reprocess to finish)", len(refilled), recordStoreError(err))
		}
		fmt.Fprintf(w, "filled in the originals of %d observation(s) absorbed earlier; %d reprocessed\n", len(refilled), n)
	}
	if resultsDir == "" {
		return nil
	}
	rs, skipped, err := observerun.RunSources(resultsDir, hist.SourceResult)
	switch {
	case errors.Is(err, observerun.ErrSourceLookup):
		// 원래 문구에는 연결 정보가 섞일 수 있어 분류만 적는다.
		return fmt.Errorf("linking run sources stopped: %s: %s (the observations counted above were written; no run source was linked)",
			observerun.ErrSourceLookup, upstream.Classify(err))
	case errors.Is(err, resultid.ErrConflict):
		return fmt.Errorf("linking run sources stopped: %w (the observations counted above were written; no run source was linked)", err)
	case err != nil:
		return fmt.Errorf("reading the run record: %w (the observations counted above were written; no run source was linked)", err)
	}
	for _, s := range skipped {
		fmt.Fprintf(w, "run source not linked: %s\n", s)
	}
	if rs == nil {
		fmt.Fprintf(w, "run sources: %s has no run record (results gathered outside an observation run); whether they joined a node's latest run cannot be checked\n", resultsDir)
		return nil
	}
	if len(rs) == 0 {
		fmt.Fprintf(w, "run sources: nothing linked from the run record of %s (see the reasons above)\n", resultsDir)
		return nil
	}
	n, err := st.LinkRunSources(ctx, rs)
	if err != nil {
		return fmt.Errorf("linking run sources stopped: %s (the observations above were written)", recordStoreError(err))
	}
	fmt.Fprintf(w, "run sources: %d newly linked · %d already linked (run %s)\n", n, len(rs)-n, rs[0].RunID)
	return nil
}

// recordStoreError — 머지 저장소 오류를 연결 정보 없이. 표가 없다는 안내(ErrSchemaNotReady) · 조직 불일치처럼 이 패키지가 만든
// 문장은 그대로 두고, 드라이버 오류는 분류만 싣는다.
func recordStoreError(err error) string {
	switch {
	case errors.Is(err, merge.ErrSchemaNeedsOwner), errors.Is(err, merge.ErrSchemaNotReady), errors.Is(err, merge.ErrSchemaNeedsTransition),
		errors.Is(err, merge.ErrTransitionRole), errors.Is(err, merge.ErrTransitionOwner), errors.Is(err, merge.ErrPreservedCorrupt), errors.Is(err, merge.ErrTransitionMismatch), errors.Is(err, merge.ErrOrgMismatch), errors.Is(err, merge.ErrLedgerChanged),
		errors.Is(err, merge.ErrHistoryMismatch), errors.Is(err, merge.ErrHistoryChanged),
		errors.Is(err, decision.ErrRLSInert), errors.Is(err, org.ErrEmpty):
		return err.Error()
	case errors.Is(err, merge.ErrQueryFailed): // 흡수 · 제외는 이력도 읽는다. 어느 저장소의 오류인지 가려 적는다
		return merge.ErrQueryFailed.Error() + ": " + upstream.Classify(err)
	}
	return merge.ClassifyStore(err)
}

// absorbCount — 한 노드(또는 전체)의 흡수 결과.
type absorbCount struct {
	added, already int
	// excluded — 반영 제외가 유효해 건너뛴 관측. 흡수한 수에도 재현하지 못한 수에도 들지 않는다.
	excluded []int64
	// notReproduced — 재현하지 못한 관측(새로 흡수했든 전에 흡수했든). 이유 → seq.
	notReproduced map[string][]int64
	notices       []string
}

func countAbsorb(outs []merge.Outcome) absorbCount {
	c := absorbCount{notReproduced: map[string][]int64{}}
	for _, o := range outs {
		if o.Excluded {
			c.excluded = append(c.excluded, o.Seq)
			continue
		}
		if o.Absorbed {
			c.added++
		} else {
			c.already++
		}
		if !o.Reproduced && (!o.Refilled || o.Reason == merge.ReasonLegacy) { // 원문을 채운 것은 끝에서 재처리한다
			c.notReproduced[o.Reason] = append(c.notReproduced[o.Reason], o.Seq)
		}
		if n := o.Notice(); n != "" && !o.Refilled {
			c.notices = append(c.notices, n)
		}
	}
	return c
}

func (c absorbCount) failed() int {
	n := 0
	for _, s := range c.notReproduced {
		n += len(s)
	}
	return n
}

func (c *absorbCount) add(o absorbCount) {
	c.added += o.added
	c.already += o.already
	c.excluded = append(c.excluded, o.excluded...)
	if c.notReproduced == nil {
		c.notReproduced = map[string][]int64{}
	}
	for r, s := range o.notReproduced {
		c.notReproduced[r] = append(c.notReproduced[r], s...)
	}
}

func (c absorbCount) write(w io.Writer, node string) {
	fmt.Fprintf(w, "node %s: %d newly absorbed · %d already absorbed · %d not reproduced\n", node, c.added, c.already, c.failed())
	reasons := make([]string, 0, len(c.notReproduced))
	for r := range c.notReproduced {
		reasons = append(reasons, r)
	}
	slices.Sort(reasons)
	for _, r := range reasons {
		seqs := make([]string, 0, len(c.notReproduced[r]))
		for _, s := range c.notReproduced[r] {
			seqs = append(seqs, fmt.Sprint(s))
		}
		what := "kept as a record; its detections are not in the merge"
		if r == merge.ReasonLegacy {
			// 옛 관측은 스냅샷을 원천 결과 하나처럼 보존하고, 그 자산과 통신이 「확인 불가」 근거로 머지에 든다.
			what = "kept as a legacy snapshot; its assets and edges are in the merge as evidence that cannot be confirmed"
		}
		fmt.Fprintf(w, "   not reproduced (%s): observation %s - %s\n", r, strings.Join(seqs, ", "), what)
	}
	if len(c.excluded) > 0 {
		seqs := make([]string, 0, len(c.excluded))
		for _, s := range c.excluded {
			seqs = append(seqs, fmt.Sprint(s))
		}
		fmt.Fprintf(w, "   skipped: observation %s - excluded from absorbing (pqcaton-decide cancel-exclusion undoes it)\n", strings.Join(seqs, ", "))
	}
	for _, n := range c.notices {
		fmt.Fprintln(w, "   ⚠", n)
	}
}
