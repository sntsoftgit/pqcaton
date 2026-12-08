// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	reconcileA := func() error {
		_, err := upstream.Reconcile(st, org, d, results, policyA, now)
		return err
	}
	split := func(when string, stale, absent []string) *upstream.MissingError {
		t.Helper()
		err := reconcileA()
		var me *upstream.MissingError
		if !errors.As(err, &me) || !errors.Is(err, upstream.ErrMissing) {
			t.Fatalf("%s: reconciling A = %v, want a MissingError", when, err)
		}
		if strings.Join(me.Stale, ",") != strings.Join(stale, ",") || strings.Join(me.Absent, ",") != strings.Join(absent, ",") {
			t.Fatalf("%s: stale %v · not loaded %v, want stale %v · not loaded %v", when, me.Stale, me.Absent, stale, absent)
		}
		if got := errors.Is(err, upstream.ErrRevert); got != (len(stale) > 0) {
			t.Errorf("%s: ErrRevert = %v, want %v", when, got, len(stale) > 0)
		}
		return me
	}

	// web-01은 A로 적재한 뒤 B가 최신이 되고, db-01은 A로 적재한 적이 없다.
	ingestStore(t, st, webOnly, policyA, "a1")
	time.Sleep(pause)
	ingestStore(t, st, results, policyB, "b1")
	me := split("web-01 under A then B, db-01 under B only", []string{"web-01"}, []string{"db-01"})
	rem := me.Remedy()
	for _, want := range []string{"collect web-01 again", "ingest the results of db-01"} {
		if !strings.Contains(rem, want) {
			t.Errorf("remedy %q does not say %q", rem, want)
		}
	}
	if !strings.Contains(me.Error(), "not the latest (nodes: web-01)") || !strings.Contains(me.Error(), "not loaded under this policy (nodes: db-01)") {
		t.Errorf("error %q does not name both groups", me.Error())
	}

	// 미적재 안내만 따르면(지금 결과를 A로 적재) db-01은 풀리지만 web-01은 처음 관측이 재사용되어 남는다.
	time.Sleep(pause)
	ingestStore(t, st, results, policyA, "a2")
	split("after ingesting the current results under A", []string{"web-01"}, nil)

	// 두 안내를 다 따르면(web-01을 새로 관측해 두 노드의 결과를 A로 적재) 통과한다.
	recollect(t, results, "web-01", 1700000200)
	time.Sleep(pause)
	ingestStore(t, st, results, policyA, "a3")
	if err := reconcileA(); err != nil {
		t.Fatalf("after collecting web-01 again and ingesting both under A: %v, want it to pass", err)
	}
}

// IC-S31 — **되돌림과 미적재가 섞이면 노드를 갈라 두 안내를 함께 낸다.** web-01은 정책 A로 적재한 뒤 B가 최신이 되었고
// db-01은 A로 적재한 적이 없다. A로 대조하면 *MissingError가 web-01을 「적재했지만 최신 아님」, db-01을 「적재 안 됨」으로
// 나눠 싣고(ErrMissing · ErrRevert), Remedy가 「web-01을 다시 수집해 적재」와 「db-01의 결과를 적재」를 함께 말한다. 미적재
// 안내만 따르면 db-01은 풀리지만 web-01은 남고(같은 결과의 재적재는 재사용된다), web-01을 새로 관측해 두 노드를 A로 적재하면
// 통과한다. 메모리 저장소로 늘 재고, Postgres는 아래 시험이 잰다.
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
