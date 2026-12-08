// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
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

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// policyNone — 규칙이 없는 정책(A). 정책 B(reconcilePolicyB)와 지문이 다르다.
const policyNone = "action,runtime,lib,app_key,note\n"

// ingestPg — 결과 폴더를 정책 파일로 Postgres 이력에 적재한다.
func ingestPg(t *testing.T, st *history.PgStore, results, policyPath, prefix string) {
	t.Helper()
	loaded, flaws := resultio.LoadDir(results)
	if len(flaws) != 0 {
		t.Fatal(flaws)
	}
	p, err := review.LoadAssetPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	opts := ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: st, AssetPolicy: p}
	if _, err := ingest.IngestWith(loaded, opts); err != nil {
		t.Fatal(err)
	}
}

// recollect — results 폴더에서 node의 결과를 같은 내용 · 새 수집 시각(unix 초)으로 바꿔 쓴다. 같은 노드를 다시 관측한 것과
// 같다(내용이 같으면 스냅샷 지문도 같다).
func recollect(t *testing.T, results, node string, unix int64) {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(results, "*.json"))
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var r discoveryv1.CollectionResult
		if err := protojson.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		if r.GetEnvelope().GetTargetNodeId() != node {
			continue
		}
		r.GetEnvelope().CollectedAt = timestamppb.New(time.Unix(unix, 0).UTC())
		if b, err = protojson.Marshal(&r); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatalf("no result for %s in %s", node, results)
}

// IC-S26 — **노드의 최신은 마지막에 새로 만든 관측이다(Postgres).** 실제 pqcota Postgres 이력에 정책 A로 적재하면 최신이 A이고
// A의 대조가 통과한다. 정책 B로 적재하면 최신이 B이고, A는 이력에 있어도 최신이 아니므로 ErrMissing · ErrRevert다. **같은 결과를
// A로 다시 적재하면** pqcota v0.21.0부터 처음 A의 관측을 돌려주고(재사용) 최신은 B에 머문다. 그래서 A는 여전히 ErrRevert이고
// 문구에 두 노드가 다 적힌다. 한 노드만 새로 수집하고 다른 노드는 옛 결과를 이어 받아 A로 적재하면, 새로 수집한 노드만 A가 되고
// 이어 받은 노드는 B에 머물러 A가 그 노드만 적은 ErrRevert다. 두 노드를 모두 새로 수집해(collected_at만 다르다) A로 적재하면
// 스냅샷 본체는 새로 만들지 않고(노드의 스냅샷 수 그대로) 최신이 처음의 A가 되어 A의 대조가 통과하고, 이제 B가 ErrRevert다.
// 다른 조직의 이력으로 대조하면 A를 적재했어도 찾지 못하고(ErrMissing, 과거 결과가 아니므로 ErrRevert는 아니다) 조직
// 확인(SameOrg)이 ErrOrg다. PQCOTA_TEST_DSN이 있을 때만 돈다.
func TestLatestIsTheLastLoadedStateOnPostgres(t *testing.T) {
	dsn := os.Getenv("PQCOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("PQCOTA_TEST_DSN is not set: the Postgres reconciliation test is skipped")
	}
	ctx := context.Background()
	org := "pqcaton-s26-" + strconv.FormatInt(time.Now().UnixNano(), 36) // 실행마다 새 조직(이력은 append-only라 지우지 않는다)
	st, err := history.NewPgStoreIn(ctx, dsn, org)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	dir, d, policyB, _ := reconcileWorld(t, true)
	results := filepath.Join(dir, "results")
	policyA := filepath.Join(dir, "policy-a.csv")
	if err := os.WriteFile(policyA, []byte(policyNone), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 13, 1, 2, 3, 0, time.UTC)
	reconcile := func(l upstream.Lookup, policy string) error {
		_, err := upstream.Reconcile(l, org, d, results, policy, now)
		return err
	}
	passes := func(when, name, policy string) {
		t.Helper()
		if err := reconcile(st, policy); err != nil {
			t.Fatalf("%s: reconciling %s = %v, want it to pass", when, name, err)
		}
	}
	reverts := func(when, name, policy string) {
		t.Helper()
		if err := reconcile(st, policy); !errors.Is(err, upstream.ErrMissing) || !errors.Is(err, upstream.ErrRevert) {
			t.Fatalf("%s: reconciling %s = %v, want ErrMissing and ErrRevert", when, name, err)
		}
	}
	nodes := []string{"web-01", "db-01"}
	latest := func(node string) *history.Snapshot {
		t.Helper()
		s, err := st.Latest(node)
		if err != nil || s == nil {
			t.Fatalf("latest of %s: %v %v", node, s, err)
		}
		return s
	}
	count := func(node string) int {
		t.Helper()
		ss, err := st.Snapshots(node)
		if err != nil {
			t.Fatal(err)
		}
		return len(ss)
	}

	ingestPg(t, st, results, policyA, "a1")
	firstA := map[string]string{}
	for _, n := range nodes {
		firstA[n] = latest(n).ID
	}
	passes("after A", "A", policyA)

	time.Sleep(1100 * time.Millisecond)
	ingestPg(t, st, results, policyB, "b1")
	for _, n := range nodes {
		if latest(n).ID == firstA[n] {
			t.Fatalf("after B: the latest of %s is still A", n)
		}
	}
	passes("after B", "B", policyB)
	reverts("after A → B", "A", policyA)
	before := map[string]int{}
	latestB := map[string]string{}
	for _, n := range nodes {
		before[n] = count(n)
		latestB[n] = latest(n).ID
	}
	revertsOnly := func(when string, policy string, want ...string) {
		t.Helper()
		err := reconcile(st, policy)
		if !errors.Is(err, upstream.ErrMissing) || !errors.Is(err, upstream.ErrRevert) {
			t.Fatalf("%s: reconciling = %v, want ErrMissing and ErrRevert", when, err)
		}
		var me *upstream.MissingError
		if !errors.As(err, &me) || strings.Join(me.Stale, ",") != strings.Join(want, ",") || len(me.Absent) != 0 {
			t.Errorf("%s: %v, want only %v as loaded before but not the latest", when, err, want)
		}
		if got := "not the latest (nodes: " + strings.Join(want, ", ") + ")"; !strings.Contains(err.Error(), got) {
			t.Errorf("%s: %v, want it to name %s", when, err, got)
		}
	}

	// 같은 결과를 A로 다시: 처음 A의 관측을 돌려주고 최신은 B에 머문다.
	time.Sleep(1100 * time.Millisecond)
	ingestPg(t, st, results, policyA, "a2")
	for _, n := range nodes {
		if got := count(n); got != before[n] {
			t.Errorf("loading the same results under A again made a new snapshot of %s (%d → %d)", n, before[n], got)
		}
		if got := latest(n).ID; got != latestB[n] {
			t.Errorf("after A → B → (same results) A the latest of %s is %s, want B %s still", n, got, latestB[n])
		}
	}
	revertsOnly("after A → B → (same results) A", policyA, "db-01", "web-01")
	passes("after A → B → (same results) A", "B", policyB)

	// web-01만 새로 수집하고 db-01은 옛 결과를 이어 받는다: db-01은 B에 머문다.
	recollect(t, results, "web-01", 1700000200)
	time.Sleep(1100 * time.Millisecond)
	ingestPg(t, st, results, policyA, "a3")
	if got := latest("web-01").ID; got != firstA["web-01"] {
		t.Errorf("after collecting web-01 again the latest of web-01 is %s, want the first A %s", got, firstA["web-01"])
	}
	if got := latest("db-01").ID; got != latestB["db-01"] {
		t.Errorf("db-01 was carried over, yet its latest is %s, want B %s still", got, latestB["db-01"])
	}
	revertsOnly("after collecting only web-01 again", policyA, "db-01")

	// 두 노드를 모두 새로 수집해 A로: 최신이 처음의 A가 된다.
	recollect(t, results, "db-01", 1700000200)
	time.Sleep(1100 * time.Millisecond)
	ingestPg(t, st, results, policyA, "a4")
	for _, n := range nodes {
		if got := count(n); got != before[n] {
			t.Errorf("collecting %s again made a new snapshot body (%d → %d); want the first A reused", n, before[n], got)
		}
		if got := latest(n).ID; got != firstA[n] {
			t.Errorf("after collecting every node again the latest of %s is %s, want the first A %s", n, got, firstA[n])
		}
	}
	passes("after collecting every node again", "A", policyA)
	reverts("after collecting every node again", "B", policyB)

	// 다른 조직의 이력: A를 적재했어도 그 조직의 이력에는 없다.
	other, err := history.NewPgStoreIn(ctx, dsn, org+"-other")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := reconcile(other, policyA); !errors.Is(err, upstream.ErrMissing) || errors.Is(err, upstream.ErrRevert) {
		t.Errorf("another organization's history: err = %v, want ErrMissing only", err)
	}
	if err := upstream.SameOrg(string(other.Org()), org, "org://"+org); !errors.Is(err, upstream.ErrOrg) {
		t.Errorf("SameOrg with another organization's history = %v, want ErrOrg", err)
	}
}
