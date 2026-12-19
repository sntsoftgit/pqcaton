// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// revertStore — 적재할 수 있고 대조할 수 있는 상류 저장소(메모리 · Postgres).
type revertStore interface {
	history.Store
	upstream.Lookup
}

// ingestStore — 결과 폴더를 정책 파일로 st에 적재한다.
func ingestStore(t *testing.T, st history.Store, results, policyPath, prefix string) {
	t.Helper()
	loaded, flaws := resultio.LoadDir(results)
	if len(flaws) != 0 {
		t.Fatal(flaws)
	}
	p, err := review.LoadAssetPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.IngestWith(loaded, ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: st, AssetPolicy: p}); err != nil {
		t.Fatal(err)
	}
}

// checkMixedRevert — IC-S31의 본문. pause는 적재 사이의 간격이다(Postgres는 적재 시각이 초 단위로 갈려야 순서가 선다).
func checkMixedRevert(t *testing.T, st revertStore, org string, pause time.Duration) {
	t.Helper()
	dir, d, policyB, _ := reconcileWorld(t, false)
	results := filepath.Join(dir, "results")
	policyA := filepath.Join(dir, "policy-a.csv")
	if err := os.WriteFile(policyA, []byte(policyNone), 0o644); err != nil {
		t.Fatal(err)
	}
	webOnly := filepath.Join(dir, "web-only")
	if err := os.Mkdir(webOnly, 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(results, "r0.json")) // web-01
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(webOnly, "r0.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC)
	reconcileIn := func(dir string) error {
		_, err := upstream.Reconcile(st, org, d, dir, policyA, now)
		return err
	}
	reconcileA := func() error { return reconcileIn(results) }
	splitIn := func(dir, when string, stale, absent, reload, newer []string) *upstream.MissingError {
		t.Helper()
		err := reconcileIn(dir)
		var me *upstream.MissingError
		if !errors.As(err, &me) || !errors.Is(err, upstream.ErrMissing) {
			t.Fatalf("%s: reconciling A = %v, want a MissingError", when, err)
		}
		if strings.Join(me.Stale, ",") != strings.Join(stale, ",") || strings.Join(me.Absent, ",") != strings.Join(absent, ",") {
			t.Fatalf("%s: stale %v · not loaded %v, want stale %v · not loaded %v", when, me.Stale, me.Absent, stale, absent)
		}
		if strings.Join(me.Reload, ",") != strings.Join(reload, ",") || strings.Join(me.Newer, ",") != strings.Join(newer, ",") {
			t.Fatalf("%s: same results %v · newer results %v, want %v · %v", when, me.Reload, me.Newer, reload, newer)
		}
		if got := errors.Is(err, upstream.ErrRevert); got != (len(stale) > 0) {
			t.Errorf("%s: ErrRevert = %v, want %v", when, got, len(stale) > 0)
		}
		return me
	}
	split := func(when string, stale, absent, reload, newer []string) *upstream.MissingError {
		t.Helper()
		return splitIn(results, when, stale, absent, reload, newer)
	}

	// web-01은 A로 적재한 뒤 B가 최신이 되고, db-01은 A로 적재한 적이 없다.
	ingestStore(t, st, webOnly, policyA, "a1")
	time.Sleep(pause)
	ingestStore(t, st, results, policyB, "b1")
	me := split("web-01 under A then B, db-01 under B only", []string{"web-01"}, []string{"db-01"}, []string{"web-01"}, nil)
	rem := me.Remedy()
	for _, want := range []string{"ingest these results of web-01 again", "ingest the results of db-01"} {
		if !strings.Contains(rem, want) {
			t.Errorf("remedy %q does not say %q", rem, want)
		}
	}
	if !strings.Contains(me.Error(), "not the latest (nodes: web-01)") || !strings.Contains(me.Error(), "not loaded under this policy (nodes: db-01)") {
		t.Errorf("error %q does not name both groups", me.Error())
	}

	// 두 안내를 따르면(지금 결과를 A로 적재) 통과한다. web-01은 같은 결과의 X → Y → X라 pqcota v0.27.0이 새 관측을 만들어
	// 최신을 옮긴다.
	time.Sleep(pause)
	ingestStore(t, st, results, policyA, "a2")
	if err := reconcileA(); err != nil {
		t.Fatalf("after ingesting the current results under A: %v, want it to pass", err)
	}

	// web-01을 새로 관측해 B로 적재하면 최신은 새 결과의 B다. 옛 결과를 든 폴더로 대조하면 그 결과는 A로 이미 적재돼 있어
	// 「다시 보내도 풀리지 않음」이고, 새 결과를 든 폴더로 대조하면 「다시 적재하면 풀림」이다. 새 결과를 A로 적재하면 통과한다.
	old := filepath.Join(dir, "old-results")
	if err := os.CopyFS(old, os.DirFS(results)); err != nil {
		t.Fatal(err)
	}
	recollect(t, results, "web-01", 1700000200)
	time.Sleep(pause)
	ingestStore(t, st, results, policyB, "b2")
	// db-01은 같은 결과를 B로 다시 받아 최신이 B로 옮겨졌다. 어느 폴더로 대조해도 다시 적재하면 풀린다.
	both := []string{"db-01", "web-01"}
	me = splitIn(old, "older results after collecting web-01 again under B", both, nil, []string{"db-01"}, []string{"web-01"})
	if rem := me.Remedy(); !strings.Contains(rem, "ingest the results of the latest observation of web-01") || strings.Contains(rem, "ingest these results of web-01") {
		t.Errorf("remedy %q does not tell to ingest the results of the latest observation of web-01", rem)
	}
	split("newer results after collecting web-01 again under B", both, nil, both, nil)
	time.Sleep(pause)
	ingestStore(t, st, results, policyA, "a3")
	if err := reconcileA(); err != nil {
		t.Fatalf("after ingesting the newer results under A: %v, want it to pass", err)
	}
}

// IC-S31 — **되돌림과 미적재가 섞이면 노드를 갈라 두 안내를 함께 낸다.** web-01은 정책 A로 적재한 뒤 B가 최신이 되었고
// db-01은 A로 적재한 적이 없다. A로 대조하면 *MissingError가 web-01을 「적재했지만 최신 아님」 가운데 같은 결과의 되돌림으로,
// db-01을 「적재 안 됨」으로 나눠 싣고(ErrMissing · ErrRevert), Remedy가 「web-01의 이 결과를 다시 적재」와 「db-01의 결과를
// 적재」를 함께 말한다. 지금 결과를 A로 적재하면 통과한다(pqcota v0.27.0의 X → Y → X). 그 뒤 web-01을 새로 관측해 B로 적재하면
// 옛 결과를 든 폴더의 A 대조는 「다시 보내도 풀리지 않음」(Newer)이고, 새 결과를 든 폴더는 「다시 적재하면 풀림」(Reload)이다. 새
// 결과를 A로 적재하면 통과한다. 메모리 저장소로 늘 재고, Postgres는 아래 시험이 잰다.
func TestMixedRevertNamesBothRemedies(t *testing.T) {
	checkMixedRevert(t, history.NewMemStore(), "default", 0)
}

// IC-S31 (Postgres) — 같은 경우를 실제 pqcota Postgres 이력에서. PQCOTA_TEST_DSN이 있을 때만 돈다.
func TestMixedRevertNamesBothRemediesOnPostgres(t *testing.T) {
	dsn := os.Getenv("PQCOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("PQCOTA_TEST_DSN is not set: the Postgres mixed revert test is skipped")
	}
	org := "pqcaton-s31-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	st, err := history.NewPgStoreIn(context.Background(), dsn, org)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	checkMixedRevert(t, st, org, 1100*time.Millisecond)
}

// checkSameContentOlderResult — IC-S34의 본문.
func checkSameContentOlderResult(t *testing.T, st revertStore, org string, pause time.Duration) {
	t.Helper()
	dir, d, policyB, _ := reconcileWorld(t, false)
	results := filepath.Join(dir, "results")
	policyA := filepath.Join(dir, "policy-a.csv")
	if err := os.WriteFile(policyA, []byte(policyNone), 0o644); err != nil {
		t.Fatal(err)
	}
	r1 := filepath.Join(dir, "r1")
	if err := os.CopyFS(r1, os.DirFS(results)); err != nil {
		t.Fatal(err)
	}
	recollect(t, results, "web-01", 1700000200) // r2: r1과 내용이 같고 수집 시각만 늦다
	now := time.Date(2026, 12, 19, 1, 2, 3, 0, time.UTC)

	ingestStore(t, st, r1, policyA, "a1")
	time.Sleep(pause)
	ingestStore(t, st, results, policyA, "a2")
	time.Sleep(pause)
	ingestStore(t, st, results, policyB, "b1")

	_, err := upstream.Reconcile(st, org, d, r1, policyA, now)
	var me *upstream.MissingError
	if !errors.As(err, &me) || !errors.Is(err, upstream.ErrRevert) {
		t.Fatalf("reconciling the folder of r1 under A = %v, want a revert", err)
	}
	if !slices.Contains(me.Newer, "web-01") || slices.Contains(me.Reload, "web-01") {
		t.Fatalf("web-01: loading again %v · sending again does not help %v, want web-01 in the second", me.Reload, me.Newer)
	}
	// 그 안내가 맞다: r1을 A로 다시 보내도 web-01의 최신은 B 그대로다.
	before, err := st.Latest("web-01")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(pause)
	ingestStore(t, st, r1, policyA, "a3")
	after, err := st.Latest("web-01")
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID {
		t.Fatalf("sending r1 again under A moved the latest of web-01 (%s → %s); the remedy would be wrong", before.ID, after.ID)
	}
	if _, err := upstream.Reconcile(st, org, d, r1, policyA, now); !errors.Is(err, upstream.ErrRevert) {
		t.Fatalf("after sending r1 again under A: %v, want still a revert", err)
	}
	// 가장 최근 관측의 결과(r2)를 A로 적재하면 통과한다.
	time.Sleep(pause)
	ingestStore(t, st, results, policyA, "a4")
	if _, err := upstream.Reconcile(st, org, d, results, policyA, now); err != nil {
		t.Fatalf("after ingesting r2 under A: %v, want it to pass", err)
	}
}

// IC-S34 — **되돌림은 대조한 결과 폴더의 원천 결과로 가른다.** 내용이 같고 수집 시각만 다른 r1 · r2를 정책 A로 적재한 뒤 r2를 B로
// 적재하면 두 결과의 A 관측이 같은 스냅샷을 쓴다. 결과 폴더에 r1을 두고 A로 대조하면 web-01은 「다시 보내도 풀리지 않음」(Newer)이다.
// 실제로 r1을 A로 다시 보내도 최신은 B 그대로이고 여전히 되돌림이다. 가장 최근 관측의 결과 r2를 A로 적재하면 통과한다.
func TestRevertJudgedByTheFolderResults(t *testing.T) {
	checkSameContentOlderResult(t, history.NewMemStore(), "default", 0)
}

// IC-S34 (Postgres) — 같은 경우를 실제 pqcota Postgres 이력에서. PQCOTA_TEST_DSN이 있을 때만 돈다.
func TestRevertJudgedByTheFolderResultsOnPostgres(t *testing.T) {
	dsn := os.Getenv("PQCOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("PQCOTA_TEST_DSN is not set: the Postgres revert test is skipped")
	}
	org := "pqcaton-s34-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	st, err := history.NewPgStoreIn(context.Background(), dsn, org)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	checkSameContentOlderResult(t, st, org, 1100*time.Millisecond)
}
