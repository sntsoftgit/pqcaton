// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

var web01 = []string{"web-01"}

// noHistoryBuild — 이력을 확인하지 못했을 때의 머지. 재현의 보장 기준이다(이슈 #13 결정 2).
func noHistoryBuild(t *testing.T, s merge.Store) *merge.View {
	t.Helper()
	v, err := merge.Build(ctx, s, merge.Unreachable(s.Org(), errDown), web01, merge.SingleKey(pkNone))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func kinds(r *merge.Rows) []merge.CommitKind {
	var out []merge.CommitKind
	for i, c := range r.Commits {
		if c.Seq != int64(i+1) || c.RowsAdded <= 0 || c.At.IsZero() {
			return append(out, "bad")
		}
		out = append(out, c.Kind)
	}
	return out
}

func itemKeys(v *merge.View) []string {
	var out []string
	for _, it := range v.Merged.Items {
		out = append(out, string(it.Kind)+":"+it.ItemKey)
	}
	return out
}

// IC-MG127 — **머지 기록을 더한 쓰기마다 장부 줄이 하나이고 순번은 1부터 빈틈이 없다.** 종류는 실제로 더한 행으로 정한다. 아무것도
// 더하지 않은 쓰기(다시 흡수, 다시 연결)는 장부에 남지 않는다. 줄마다 더한 기록의 대상(노드 · 관측 · 항목)을 읽을 수 있다.
func TestLedgerOneLinePerWrite(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg127")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			seq := absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto", "libssl"))
			mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, seq)
			rm, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, build(t, s, led).Merged, libssl), "kim", "retired"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); err != nil {
				t.Fatal(err)
			}
			rs := []merge.RunSource{{RunID: "run-1", Source: merge.SourceID{HashRule: "r", Hash: "a"}, NodeID: "web-01", FileName: "f.json",
				FileSHA256: "x", RunStartedNs: 7, LinkedBy: "kim"}}
			for range 2 {
				if _, err := s.LinkRunSources(ctx, rs); err != nil {
					t.Fatal(err)
				}
			}
			r := rows(t, s)
			want := []merge.CommitKind{merge.CommitAbsorb, merge.CommitRemoval, merge.CommitRemovalCancel, merge.CommitRunSource}
			if got := kinds(r); !reflect.DeepEqual(got, want) || r.Head != 4 {
				t.Fatalf("ledger %v (head %d), want %v", got, r.Head, want)
			}
			if got := r.TargetsOf(1); !reflect.DeepEqual(got.Nodes, web01) || !reflect.DeepEqual(got.Observations, []int64{seq}) {
				t.Fatalf("targets of the absorb %+v", got)
			}
			if got := r.TargetsOf(2); !reflect.DeepEqual(got.Items, []string{"asset:" + libssl}) {
				t.Fatalf("targets of the removal %+v", got)
			}
		})
	}
}

// IC-MG128 — **흡수가 「이미 흡수됨」이어도 보존 자료를 채웠으면 장부에 preserve 줄이 남는다.** 반환값이 아니라 더한 행으로 정한다.
func TestReabsorbThatPreservesIsACommit(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg128")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
			seq := lastSeq(t, led, "web-01")
			a := &merge.Absorber{Store: s, Ledger: led}
			if err := merge.AbsorbWithoutPreservation(ctx, a, seq); err != nil {
				t.Fatal(err)
			}
			if oc := mustAbsorb(t, a, seq); oc.Absorbed {
				t.Fatalf("the second absorb should only preserve: %+v", oc)
			}
			if got := kinds(rows(t, s)); !reflect.DeepEqual(got, []merge.CommitKind{merge.CommitAbsorb, merge.CommitPreserve}) {
				t.Fatalf("ledger %v", got)
			}
		})
	}
}

// IC-MG129 — **순번 N의 재현은 그때 이력을 확인하지 못하고 만든 머지와 같다**(이슈 #13 요구 3, 결정 2). 버전과 항목이 같고, 재현은
// 이력을 읽지 않으므로 미반영 확인은 「replay-no-history」다. 식별에는 조직 · 순번 · 계산식 판 · 처리 조건 지문 · 대상 노드가 든다.
func TestReplayMatchesTheMergeWithoutHistory(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg129")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			type then struct {
				version string
				items   []string
			}
			var seen []then
			record := func() {
				v := noHistoryBuild(t, s)
				seen = append(seen, then{v.Version, itemKeys(v)})
			}
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto", "libssl"))
			record()
			absorbResult(t, led, s, "b", opensslResult("web-01", 1700000900, "libcrypto"))
			record()
			rm, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, build(t, s, led).Merged, libssl), "kim", "retired"))
			if err != nil {
				t.Fatal(err)
			}
			record()
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); err != nil {
				t.Fatal(err)
			}
			record()
			if seen[0].version == seen[2].version || seen[2].version == seen[3].version {
				t.Fatal("the steps should change the merge")
			}
			for i, want := range seen {
				n := int64(i + 1)
				rv, err := merge.BuildAt(ctx, s, n, merge.FixedNodes(web01), merge.SingleKey(pkNone))
				if err != nil {
					t.Fatal(err)
				}
				if rv.Version != want.version || !reflect.DeepEqual(itemKeys(rv.View), want.items) {
					t.Fatalf("commit %d: replayed %s %v, then %s %v", n, rv.Version, itemKeys(rv.View), want.version, want.items)
				}
				id := rv.Identity
				if rv.At != n || rv.Head != 4 || rv.Commit.Seq != n || rv.Check.Class() != "replay-no-history" || id.Org != o || id.Seq != n ||
					id.VersionRule != merge.VersionRule || id.ReplayRule != merge.ReplayRule || id.KeysDigest != merge.KeysDigest(merge.SingleKey(pkNone)) ||
					!reflect.DeepEqual(id.Nodes, web01) {
					t.Fatalf("commit %d: %+v %+v", n, rv.Commit, id)
				}
			}
			if merge.KeysDigest(merge.SingleKey(pkNone)) == merge.KeysDigest(merge.SingleKey(pkOf(policyFile(t, ruleSSL)))) {
				t.Fatal("the keys digest should tell the processing conditions apart")
			}
		})
	}
}

// IC-MG130 — **재현한 머지는 열람 전용이다**(요구 5, 결정 6). 머지와 항목에 재현 표지가 붙는다. 그 항목으로 만든 제거를 저장소가 쓰지 않고, 장부도 늘지 않는다. 지금
// 머지의 같은 항목은 그대로 쓸 수 있다.
func TestReplayIsReadOnly(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg130")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libssl"))
			rv, err := merge.BuildAt(ctx, s, 1, merge.FixedNodes(web01), merge.SingleKey(pkNone))
			if err != nil {
				t.Fatal(err)
			}
			it := item(t, rv.Merged, libssl)
			if !it.IsReplay() || rv.View.Replay() != rv {
				t.Fatal("a replayed item and its view should carry the mark")
			}
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(it, "kim", "retired")); !errors.Is(err, merge.ErrReplayReadOnly) {
				t.Fatalf("removing a replayed item: %v", err)
			}
			if r := rows(t, s); r.Head != 1 || len(r.Removals) != 0 {
				t.Fatalf("a refused removal wrote: head %d, %d removal(s)", r.Head, len(r.Removals))
			}
			latest := build(t, s, led)
			now := item(t, latest.Merged, libssl)
			if now.IsReplay() || latest.Replay() != nil {
				t.Fatal("the latest merge is not a replay")
			}
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(now, "kim", "retired")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// IC-MG131 — **타임라인의 칸은 버전이 같은 순번 구간이다**(결정 7). 대상 밖 노드의 흡수처럼 버전을 바꾸지 않은 줄은 앞 칸에 접히고,
// 마지막 칸의 끝은 Head다. 쪽은 칸 단위로 나누고, Next로 다음 쪽을 읽으면 칸의 경계가 처음부터 센 것과 같다.
func TestTimelineFoldsCommitsThatKeepTheVersion(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg131")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libssl"))
			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-02", 1700000200, "libssl"))
			mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "web-02"))
			absorbResult(t, led, s, "c", opensslResult("web-01", 1700000900, "libcrypto"))
			absorbResult(t, led, s, "d", opensslResult("web-01", 1700001900, "libcrypto", "libz"))

			tl, err := merge.BuildTimeline(ctx, s, merge.FixedNodes(web01), merge.SingleKey(pkNone), 0, 10)
			if err != nil {
				t.Fatal(err)
			}
			span := func(sl []merge.Slot) [][2]int64 {
				var out [][2]int64
				for _, x := range sl {
					out = append(out, [2]int64{x.Start, x.End})
				}
				return out
			}
			if got := span(tl.Slots); !reflect.DeepEqual(got, [][2]int64{{4, 4}, {3, 3}, {1, 2}}) || tl.Head != 4 || tl.Next != 0 {
				t.Fatalf("slots %v head %d next %d", got, tl.Head, tl.Next)
			}
			// 칸마다 시작 줄과 접힌 줄의 번호 · 종류 · 시각 · 대상, 그리고 End 재현의 식별이 실린다.
			first := tl.Slots[2]
			if f := first.Folded; len(f) != 1 || f[0].Seq != 2 || f[0].Kind != merge.CommitAbsorb || f[0].At.IsZero() ||
				!reflect.DeepEqual(f[0].Targets.Nodes, []string{"web-02"}) || len(f[0].Targets.Observations) != 1 {
				t.Fatalf("folded %+v", first.Folded)
			}
			if first.Kind != merge.CommitAbsorb || first.Commit.Seq != 1 || first.Commit.At.IsZero() || first.Commit.RowsAdded == 0 ||
				!reflect.DeepEqual(first.Commit.Targets.Nodes, web01) || first.Identity.Seq != 2 || first.Identity.Org != o ||
				first.Identity.ReplayRule != merge.ReplayRule || !reflect.DeepEqual(first.Identity.Nodes, web01) {
				t.Fatalf("slot %+v", first)
			}
			var pages [][2]int64
			before := int64(0)
			for {
				p, err := merge.BuildTimeline(ctx, s, merge.FixedNodes(web01), merge.SingleKey(pkNone), before, 2)
				if err != nil {
					t.Fatal(err)
				}
				pages = append(pages, span(p.Slots)...)
				if p.Next == 0 {
					break
				}
				before = p.Next
			}
			if !reflect.DeepEqual(pages, span(tl.Slots)) {
				t.Fatalf("paged %v, whole %v", pages, span(tl.Slots))
			}
			for _, sl := range tl.Slots {
				rv, err := merge.BuildAt(ctx, s, sl.End, merge.FixedNodes(web01), merge.SingleKey(pkNone))
				if err != nil || rv.Version != sl.Version {
					t.Fatalf("slot %d-%d: %v", sl.Start, sl.End, err)
				}
			}
		})
	}
}

// IC-MG132 — **장부에 없는 순번은 재현하지 않는다.** 0과 Head 뒤는 ErrReplaySeq다. 쪽 크기가 0이면 ErrInvalid다.
func TestReplayOutsideTheLedgerIsRefused(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg132")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			if _, err := merge.BuildAt(ctx, s, 1, merge.FixedNodes(web01), merge.SingleKey(pkNone)); !errors.Is(err, merge.ErrReplaySeq) {
				t.Fatalf("an empty ledger: %v", err)
			}
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libssl"))
			for _, n := range []int64{0, 2, -1} {
				if _, err := merge.BuildAt(ctx, s, n, merge.FixedNodes(web01), merge.SingleKey(pkNone)); !errors.Is(err, merge.ErrReplaySeq) {
					t.Fatalf("commit %d: %v", n, err)
				}
			}
			if _, err := merge.BuildTimeline(ctx, s, merge.FixedNodes(web01), merge.SingleKey(pkNone), 0, 0); !errors.Is(err, merge.ErrInvalid) {
				t.Fatalf("an empty page: %v", err)
			}
		})
	}
}

// IC-MG133 — **여러 프로세스가 동시에 써도 순번은 빈틈 없이 커밋 순서다**(결정 1: 조직별 커밋 잠금). 쓰기마다 줄이 하나다.
func TestConcurrentWritersGetGaplessCommits(t *testing.T) {
	super := superDSN(t)
	o := uniqOrg("mg133")
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	stores := make([]*merge.PgStore, n)
	for i := range n {
		stores[i] = openPg(t, super, o)
	}
	for i, s := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.LinkRunSources(ctx, []merge.RunSource{{RunID: "run-" + string(rune('a'+i)), Source: merge.SourceID{HashRule: "r", Hash: "a"},
				NodeID: "web-01", FileName: "f.json", FileSHA256: "x", RunStartedNs: 7, LinkedBy: "kim"}})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	r := rows(t, openPg(t, super, o))
	if got := kinds(r); len(got) != n || slices.Contains(got, "bad") || r.Head != n {
		t.Fatalf("ledger %v head %d", got, r.Head)
	}
}

// 전환 시험 전용 롤. 배포 값이 아니다.
const (
	ownerRole  = "pqcaton_merge_owner_test"
	bypassRole = "pqcaton_merge_bypass_test"
)

// IC-MG134 · IC-MG144 — **v0.41.0 이하의 표를 한 트랜잭션으로 커밋 장부로 바꾼다**(결정 5). 옛 표는 이 판이 열지 않고 전환을 안내한다. 일반
// 소유자는 강제된 행 수준 보안 때문에 바꾸지 못하고 아무것도 바뀌지 않는다. 소유자이면서 BYPASSRLS인 롤과 슈퍼유저는 바꾼다: 기존
// 행이 있는 조직마다 순번 1의 전환 줄이 생기고, 그 칸의 재현은 전환 전 기록으로 만든 머지와 같다. 전환 뒤 옛 판의 쓰기는 막히고,
// 이 판의 쓰기는 순번 2부터 이어 간다. 두 번째 전환은 바꿀 것이 없다.
func TestTransitionOnPostgres(t *testing.T) {
	super := superDSN(t)
	admin, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	for _, s := range []string{
		`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '` + ownerRole + `') THEN
		   CREATE ROLE ` + ownerRole + ` LOGIN PASSWORD '` + rolePass + `'; END IF; END $$`,
		`ALTER ROLE ` + ownerRole + ` NOSUPERUSER NOBYPASSRLS`,
		`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '` + bypassRole + `') THEN
		   CREATE ROLE ` + bypassRole + ` LOGIN PASSWORD '` + rolePass + `'; END IF; END $$`,
		`ALTER ROLE ` + bypassRole + ` NOSUPERUSER BYPASSRLS`,
	} {
		if _, err := admin.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	withPath := func(dsn, schema string) string {
		if strings.Contains(dsn, "?") {
			return dsn + "&search_path=" + schema
		}
		return dsn + "?search_path=" + schema
	}
	// legacy — 새 스키마에 두 조직의 기록을 쓰고, 표를 v0.41.0의 꼴로 되돌린다. 조직마다 그때의 머지(이력 없이)와 기록을 돌려준다.
	legacy := func(t *testing.T, owner string) (string, map[org.ID]*merge.View, map[org.ID]*merge.Rows) {
		schema := strings.ReplaceAll(string(uniqOrg("pqcaton_mg134")), "-", "_")
		t.Cleanup(func() { admin.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`) }) //nolint:errcheck
		if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
			t.Fatal(err)
		}
		dsn := withPath(super, schema)
		views, before := map[org.ID]*merge.View{}, map[org.ID]*merge.Rows{}
		for i, o := range []org.ID{uniqOrg("acme"), uniqOrg("beta")} {
			led := ledgerIn(t, o)
			s := openPg(t, dsn, o)
			for _, r := range []result{opensslResult("web-01", 1700000100+int64(i), "libcrypto", "libssl"), opensslResult("web-01", 1700000900+int64(i), "libcrypto")} {
				ingestUnder(t, led, fmt.Sprint(r.Envelope.CollectedAt.Seconds), merge.Policy{}, r)
				absorbV043(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "web-01"), true)
			}
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, build(t, s, led).Merged, libssl), "kim", "retired")); err != nil {
				t.Fatal(err)
			}
			views[o], before[o] = noHistoryBuild(t, s), merge.WithoutLedger(rows(t, s))
		}
		stmts := append(asV043SQL(schema), `DROP TABLE `+schema+`.pqcaton_merge_commits`)
		old := func(tb string) bool {
			return tb != "pqcaton_merge_commits" && tb != "pqcaton_merge_processed_observations"
		}
		for _, tb := range merge.TableNames() {
			if old(tb) {
				stmts = append(stmts, `ALTER TABLE `+schema+`.`+tb+` DROP COLUMN merge_seq`)
			}
		}
		if owner != "" {
			stmts = append(stmts, `GRANT USAGE, CREATE ON SCHEMA `+schema+` TO `+owner)
			for _, tb := range merge.TableNames() {
				if old(tb) {
					stmts = append(stmts, `ALTER TABLE `+schema+`.`+tb+` OWNER TO `+owner)
				}
			}
		}
		for _, q := range stmts {
			if _, err := admin.Exec(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		return schema, views, before
	}
	check := func(t *testing.T, schema string, convert string, views map[org.ID]*merge.View, before map[org.ID]*merge.Rows) {
		dsn := withPath(super, schema)
		for o := range views {
			if _, err := merge.NewPgStore(ctx, dsn, o); !errors.Is(err, merge.ErrSchemaNeedsTransition) {
				t.Fatalf("opening the old tables: %v", err)
			}
			if _, err := merge.OpenPgStoreReadOnly(ctx, dsn, o); !errors.Is(err, merge.ErrSchemaNeedsTransition) {
				t.Fatalf("opening the old tables for reading: %v", err)
			}
		}
		rep, err := merge.Transition(ctx, withPath(convert, schema))
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Converted || len(rep.Tables) != len(merge.TableNames())-2 || len(rep.Orgs) != 2 {
			t.Fatalf("transition %+v", rep)
		}
		if again, err := merge.Transition(ctx, withPath(convert, schema)); err != nil || again.Converted {
			t.Fatalf("a second transition: %+v %v", again, err)
		}
		for o, v := range views {
			s := openPg(t, dsn, o)
			r := rows(t, s)
			if r.Head != 1 || r.Commits[0].Kind != merge.CommitTransition || int64(r.Commits[0].RowsAdded) != rep.Orgs[o] {
				t.Fatalf("%s: ledger %+v", o, r.Commits)
			}
			if !reflect.DeepEqual(merge.WithoutLedger(r), before[o]) {
				t.Fatalf("%s: the records changed in the transition", o)
			}
			rv, err := merge.BuildAt(ctx, s, 1, merge.FixedNodes(web01), merge.SingleKey(pkNone))
			if err != nil || rv.Version != v.Version || !reflect.DeepEqual(itemKeys(rv.View), itemKeys(v)) {
				t.Fatalf("%s: the transition point replays %v %v, the merge was %s", o, rv, err, v.Version)
			}
			if _, err := s.LinkRunSources(ctx, []merge.RunSource{{RunID: "run-1", Source: merge.SourceID{HashRule: "r", Hash: "a"},
				NodeID: "web-01", FileName: "f.json", FileSHA256: "x", RunStartedNs: 7, LinkedBy: "kim"}}); err != nil {
				t.Fatal(err)
			}
			r = rows(t, s)
			if r.Head != 2 || r.Commits[1].Kind != merge.CommitRunSource {
				t.Fatalf("%s: after the transition %+v", o, r.Commits)
			}
			// IC-MG144: 전환 전 행(순번 0)은 장부 1번 칸이다. 1부터의 구간에는 들어 At과 같고, 2부터의 구간에는 들지 않는다.
			at2, _ := r.At(2)
			if from1, err := r.Range(1, 2); err != nil || !reflect.DeepEqual(merge.WithoutLedger(from1), merge.WithoutLedger(at2)) {
				t.Fatalf("%s: the range from 1 after the transition: %v", o, err)
			}
			if from2, err := r.Range(2, 2); err != nil || len(from2.Absorptions) != 0 || len(from2.Results) != 0 || len(at2.Absorptions) == 0 {
				t.Fatalf("%s: the range from 2 holds records from before the transition: %v", o, err)
			}
		}
		// 옛 판의 쓰기(merge_seq 없이)는 막힌다.
		_, err = admin.Exec(ctx, `INSERT INTO `+schema+`.pqcaton_merge_run_sources (org, run_id, hash_rule, result_hash, node_id, file_name,
			file_sha256, carried_from_run, run_started_ns, linked_by) VALUES ('old', 'r', 'r', 'a', 'n', 'f', 'x', '', 1, 'kim')`)
		if err == nil || !strings.Contains(err.Error(), "pqcaton_merge_seq_set") {
			t.Fatalf("a write of an old release: %v", err)
		}
	}

	t.Run("owner-without-bypassrls", func(t *testing.T) {
		schema, _, _ := legacy(t, ownerRole)
		if _, err := merge.Transition(ctx, withPath(roleDSN(t, super, ownerRole), schema)); !errors.Is(err, merge.ErrTransitionRole) {
			t.Fatalf("a plain owner: %v", err)
		}
		var cols int
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = $1 AND column_name = 'merge_seq'`,
			schema).Scan(&cols); err != nil || cols != 0 {
			t.Fatalf("a refused transition changed the tables: %d %v", cols, err)
		}
	})
	t.Run("owner-with-bypassrls", func(t *testing.T) {
		schema, views, before := legacy(t, bypassRole)
		check(t, schema, roleDSN(t, super, bypassRole), views, before)
	})
	t.Run("superuser", func(t *testing.T) {
		schema, views, before := legacy(t, "")
		check(t, schema, super, views, before)
	})
}
