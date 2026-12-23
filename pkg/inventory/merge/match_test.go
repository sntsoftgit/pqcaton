// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// world8 — 기록 저장소 하나와, 번호가 저마다 1부터 시작하는 이력 여럿.
type world8 struct {
	org     org.ID
	store   merge.Store
	history func(t *testing.T) upLedger
	// legacy — 출처 없는 옛 관측을 만들 수 있다. 상류의 메모리 원장은 출처 없이 적재하면 관측을 남기지 않는다.
	legacy bool
}

// worlds8 — Postgres 쪽은 이력마다 스키마를 새로 만든다. 번호가 실제 일련번호(BIGSERIAL)에서 다시 1부터 나온다.
func worlds8(t *testing.T, f func(t *testing.T, w world8)) {
	kinds := storeKinds()
	t.Run("mem", func(t *testing.T) {
		o := uniqOrg("mg88")
		f(t, world8{o, kinds[0].open(t, o), func(t *testing.T) upLedger { return ledgerIn(t, o) }, false})
	})
	t.Run("pg", func(t *testing.T) {
		o, super := uniqOrg("mg88"), superDSN(t)
		f(t, world8{o, kinds[1].open(t, o), func(t *testing.T) upLedger {
			schema := fmt.Sprintf("mg88_%d", time.Now().UnixNano())
			c, err := pgx.Connect(ctx, super)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				c.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") //nolint:errcheck
				c.Close(context.Background())
			})
			if _, err := c.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
				t.Fatal(err)
			}
			sep := "?"
			if strings.Contains(super, "?") {
				sep = "&"
			}
			h, err := history.NewPgStoreIn(ctx, super+sep+"search_path="+schema, string(o))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(h.Close)
			return h
		}, true})
	})
}

// wantMismatch — err가 저장소 불일치이고 무엇이 어긋났는지 담고 있는가.
func wantMismatch(t *testing.T, what string, err error, want merge.HistoryMismatchError) {
	t.Helper()
	var got *merge.HistoryMismatchError
	if !errors.Is(err, merge.ErrHistoryMismatch) || !errors.As(err, &got) || *got != want {
		t.Errorf("%s: want %+v, got %v", what, want, err)
	}
}

// historyUnused — 확인하지 못한 머지가 이력을 어디에도 쓰지 않았는가: 노드의 관측 · 미반영 · 정리 표시가 없고, 흡수 안 한
// 결과는 「확인하지 못함」이다.
func historyUnused(t *testing.T, v *merge.View) {
	t.Helper()
	if v.Check.Checked {
		t.Error("the check passed")
	}
	for _, n := range v.Upstream {
		if len(n.Observations)+len(n.Unabsorbed)+len(n.Retention)+len(n.PrunedExclusions)+len(n.Legacy) != 0 {
			t.Errorf("the history was used: %+v", n)
		}
	}
	for _, u := range v.Merged.Unprocessed {
		if u.State == merge.NotAbsorbed && u.Upstream != merge.UpstreamUnchecked {
			t.Errorf("an unabsorbed result was judged: %+v", u)
		}
	}
}

// IC-MG88 — **같은 번호가 다른 관측이면 그 이력을 어디에도 쓰지 않는다(이슈 #8).** 머지 만들기는 기록 저장소만으로 머지를 돌려주고
// 미반영 확인을 「확인하지 못함」(저장소 불일치)으로 둔다(이슈 #9). 그 밖의 길은 결과를 내지 않는다. 이력을 새로 만들어 번호가 다시 1부터
// 매겨진 경우들: 일반 관측, 옛 관측의 내용만 다름, 옛 관측과 일반 관측, 다른 노드로 가거나 다른 노드에서 온 번호(옛 관측 포함), 반영
// 제외의 번호. 머지의 확인 결과 ·
// 노드 흡수 · 관측 하나의 흡수 · 제외 미리 보기와 기록이 모두 같은 종류의 오류로 조직 · 번호 · 기록의 노드 · 지금 노드를 알리고,
// 기록 저장소의 행은 하나도 바뀌지 않는다. 앞 관측이 새것이어도 노드 흡수는 그것을 먼저 쓰지 않는다.
func TestReplacedHistoryIsAMismatch(t *testing.T) {
	const a, b = int64(1700000100), int64(1700000900)
	for _, c := range []struct {
		name     string
		old, new func(t *testing.T, w world8, h upLedger)
		seq      int64
		want     merge.HistoryMismatchError
	}{
		{"observation", func(t *testing.T, w world8, h upLedger) {
			twoResults(t, h)
			absorbAll(t, w.store, h)
		}, func(t *testing.T, _ world8, h upLedger) {
			ingestUnder(t, h, "n", merge.Policy{}, opensslResult("web-01", a+7, "libgnutls"))
			ingestUnder(t, h, "m", merge.Policy{}, opensslResult("web-01", b+7, "libgnutls"))
		}, 1, merge.HistoryMismatchError{Seq: 1, RecordedNode: "web-01", HistoryNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchObservationKey}},

		{"legacy content", func(t *testing.T, w world8, h upLedger) {
			appendLegacy(t, h, opensslResult("web-01", a, "libssl"))
			absorbAll(t, w.store, h)
		}, func(t *testing.T, _ world8, h upLedger) {
			appendLegacy(t, h, opensslResult("web-01", a, "libgnutls"))
		}, 1, merge.HistoryMismatchError{Seq: 1, RecordedNode: "web-01", HistoryNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchSnapshot}},

		{"legacy to observation", func(t *testing.T, w world8, h upLedger) {
			appendLegacy(t, h, opensslResult("web-01", a, "libssl"))
			absorbAll(t, w.store, h)
		}, func(t *testing.T, _ world8, h upLedger) {
			ingestUnder(t, h, "n", merge.Policy{}, opensslResult("web-01", a, "libssl"))
		}, 1, merge.HistoryMismatchError{Seq: 1, RecordedNode: "web-01", HistoryNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchObservationKey}},

		// 새 이력에서 1번은 db-01의 것이고 web-01의 관측은 2번이다. 2번은 기록에 없으므로 1번을 이력에서 따로 찾아야 안다.
		{"number moved away", func(t *testing.T, w world8, h upLedger) {
			ingestUnder(t, h, "o", merge.Policy{}, opensslResult("web-01", a, "libssl"))
			absorbAll(t, w.store, h)
		}, func(t *testing.T, _ world8, h upLedger) {
			ingestUnder(t, h, "n", merge.Policy{}, opensslResult("db-01", a, "libssl"))
			ingestUnder(t, h, "m", merge.Policy{}, opensslResult("web-01", b, "libssl"))
		}, 1, merge.HistoryMismatchError{Seq: 1, RecordedNode: "web-01", HistoryNode: "db-01", Record: merge.MismatchAbsorption, Field: merge.MismatchNode}},

		// 옛 관측의 번호가 다른 노드의 옛 관측으로 갔다. 그 관측은 대상 노드의 것이 아니라 스냅샷을 읽어 두지 않는다.
		{"legacy number moved away", func(t *testing.T, w world8, h upLedger) {
			appendLegacy(t, h, opensslResult("web-01", a, "libssl"))
			absorbAll(t, w.store, h)
		}, func(t *testing.T, _ world8, h upLedger) {
			appendLegacy(t, h, opensslResult("db-01", a, "libssl"))
			appendLegacy(t, h, opensslResult("web-01", b, "libssl"))
		}, 1, merge.HistoryMismatchError{Seq: 1, RecordedNode: "web-01", HistoryNode: "db-01", Record: merge.MismatchAbsorption, Field: merge.MismatchNode}},

		// 기록의 노드는 db-01이고 머지의 대상은 web-01뿐이다. 노드로 거른 기록만 보면 놓친다.
		{"number moved here", func(t *testing.T, w world8, h upLedger) {
			ingestUnder(t, h, "x", merge.Policy{}, opensslResult("web-01", a-900, "libssl"))
			ingestUnder(t, h, "o", merge.Policy{}, opensslResult("db-01", a, "libssl"))
			if _, err := (&merge.Absorber{Store: w.store, Ledger: h}).AbsorbNode(ctx, "db-01"); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, _ world8, h upLedger) {
			ingestUnder(t, h, "n", merge.Policy{}, opensslResult("web-01", a, "libssl"))
			ingestUnder(t, h, "m", merge.Policy{}, opensslResult("web-01", b, "libssl"))
		}, 2, merge.HistoryMismatchError{Seq: 2, RecordedNode: "db-01", HistoryNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchNode}},

		// 새 관측도 옛 제외와 같은 번호다. 제외를 그대로 적용하면 흡수가 조용히 건너뛴다.
		{"exclusion", func(t *testing.T, w world8, h upLedger) {
			seq := excludable(t, h, "x", opensslResult("web-01", a, "libssl"))
			mustExclude(t, &merge.Excluder{Store: w.store, Ledger: h}, seq)
		}, func(t *testing.T, _ world8, h upLedger) {
			excludable(t, h, "n", opensslResult("web-01", b, "libssl"))
		}, 1, merge.HistoryMismatchError{Seq: 1, RecordedNode: "web-01", HistoryNode: "web-01", Record: merge.MismatchExclusion, Field: merge.MismatchObservationKey}},
	} {
		t.Run(c.name, func(t *testing.T) {
			worlds8(t, func(t *testing.T, w world8) {
				if strings.HasPrefix(c.name, "legacy") && !w.legacy {
					return // 이 쌍에서는 만들 수 없는 경우다. Postgres에서 돈다
				}
				oldH, newH := w.history(t), w.history(t)
				c.old(t, w, oldH)
				if _, err := merge.Build(ctx, w.store, oldH, []string{"web-01"}, merge.SingleKey(pkNone)); err != nil {
					t.Fatalf("the history it was recorded from: %v", err)
				}
				c.new(t, w, newH)
				before := rows(t, w.store)
				want := c.want
				want.Org = w.org

				v, err := merge.Build(ctx, w.store, newH, []string{"web-01"}, merge.SingleKey(pkNone))
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				wantMismatch(t, "Build", v.Check.Err, want)
				historyUnused(t, v)
				wantMismatch(t, "CheckHistory", merge.CheckHistory(ctx, w.store, newH, []string{"web-01"}), want)
				ab := &merge.Absorber{Store: w.store, Ledger: newH}
				outs, err := ab.AbsorbNode(ctx, "web-01")
				wantMismatch(t, "AbsorbNode", err, want)
				if len(outs) != 0 {
					t.Errorf("AbsorbNode went on: %+v", outs)
				}
				_, err = ab.Absorb(ctx, c.seq)
				wantMismatch(t, "Absorb", err, want)
				// 제외는 web-01의 관측에 건다. 어긋난 번호가 그 노드의 것이 아니어도 그 노드의 기록이 맞지 않으면 멈춘다.
				ex := &merge.Excluder{Store: w.store, Ledger: newH}
				seq := lastSeq(t, newH, "web-01")
				_, err = ex.Preview(ctx, seq)
				wantMismatch(t, "Preview", err, want)
				_, err = ex.Exclude(ctx, seq, "sha", "보안팀", "까닭")
				wantMismatch(t, "Exclude", err, want)

				if after := rows(t, w.store); !reflect.DeepEqual(before, after) {
					t.Errorf("the record store changed:\n%+v\n%+v", before, after)
				}
			})
		})
	}
}

// IC-MG89 — **저장소는 쓰는 트랜잭션 안에서도 견준다(이슈 #8).** 앞의 확인을 지나온 뒤 다른 이력의 흡수나 제외가 같은 번호를 먼저
// 썼으면, 저장소는 「이미 흡수됨」이나 「제외됨」이 아니라 불일치로 답하고 아무것도 쓰지 않는다. 같은 관측을 다시 흡수하면 전과 같이
// 「이미 흡수됨」이고, 같은 관측의 제외는 ErrObservationExcluded다.
func TestStoreComparesTheObservationWhileWriting(t *testing.T) {
	worlds8(t, func(t *testing.T, w world8) {
		h := w.history(t)
		absorbed := absorbResult(t, h, w.store, "a", opensslResult("web-01", 1700000100, "libssl"))
		excluded := excludable(t, h, "x", opensslResult("web-01", 1700000200, "libssl"))
		mustExclude(t, &merge.Excluder{Store: w.store, Ledger: h}, excluded)
		before := rows(t, w.store)

		same := before.Absorptions[0]
		if wrote, err := w.store.Absorb(ctx, &merge.AbsorbInput{Absorption: same}); wrote || err != nil {
			t.Errorf("the same observation again: %v %v", wrote, err)
		}
		x := before.AbsorbExclusions[0]
		mine := merge.Absorption{Seq: excluded, NodeID: x.NodeID, ObservationKey: x.ObservationKey, ProcessingKey: x.ObservedProcessingKey,
			Ruleset: x.ObservedRuleset, Reason: merge.ReasonRulesetDiffers}
		if _, err := w.store.Absorb(ctx, &merge.AbsorbInput{Absorption: mine}); !errors.Is(err, merge.ErrObservationExcluded) {
			t.Errorf("the excluded observation itself: %v", err)
		}

		for _, c := range []struct {
			field merge.MismatchField
			edit  func(*merge.Absorption)
		}{
			{merge.MismatchNode, func(a *merge.Absorption) { a.NodeID = "db-01" }},
			{merge.MismatchObservationKey, func(a *merge.Absorption) { a.ObservationKey = "other" }},
			{merge.MismatchProcessingKey, func(a *merge.Absorption) { a.ProcessingKey = "other" }},
			{merge.MismatchRuleset, func(a *merge.Absorption) { a.Ruleset = "other" }},
		} {
			for seq, was := range map[int64]merge.Absorption{absorbed: same, excluded: mine} {
				a, kind := was, merge.MismatchAbsorption
				if seq == excluded {
					kind = merge.MismatchExclusion
				}
				c.edit(&a)
				wrote, err := w.store.Absorb(ctx, &merge.AbsorbInput{Absorption: a})
				wantMismatch(t, string(kind)+" "+string(c.field), err, merge.HistoryMismatchError{Org: w.org, Seq: seq, RecordedNode: "web-01",
					HistoryNode: a.NodeID, Record: kind, Field: c.field})
				if wrote {
					t.Error("it says it wrote")
				}
			}
		}
		// 제외도 잠금 안에서 본다: 다른 관측의 흡수 기록이 있으면 「이미 흡수됨」이 아니다.
		bad := x
		bad.ObservationSeq = absorbed
		_, err := w.store.ExcludeObservation(ctx, bad.NodeID, func(*merge.Rows) (merge.AbsorbExclusion, error) { return bad, nil })
		wantMismatch(t, "ExcludeObservation", err, merge.HistoryMismatchError{Org: w.org, Seq: absorbed, RecordedNode: "web-01",
			HistoryNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchObservationKey})
		if after := rows(t, w.store); !reflect.DeepEqual(before, after) {
			t.Errorf("the record store changed:\n%+v\n%+v", before, after)
		}
	})
}

// lateHistory — 첫 관측 목록 조회에서 마지막 관측을 빠뜨리는 원장. 목록을 읽은 뒤에 적재된 것과 같다.
type lateHistory struct {
	upLedger
	calls *int
}

func (l lateHistory) Observations(node string) ([]history.Observation, error) {
	obs, err := l.upLedger.Observations(node)
	if *l.calls++; *l.calls == 1 && err == nil && len(obs) > 0 {
		obs = obs[:len(obs)-1]
	}
	return obs, err
}

// seqHistory — 번호로 관측을 찾을 때마다 먼저 before가 도는 원장.
type seqHistory struct {
	upLedger
	before func(call int)
	calls  *int
}

func (s seqHistory) Observation(seq int64) (*history.Observation, error) {
	*s.calls++
	s.before(*s.calls)
	return s.upLedger.Observation(seq)
}

// IC-MG90 — **정상인 저장소는 전과 같다(이슈 #8).** 같은 내용을 같은 차례로 되살린 이력은 주소와 적재 시각이 달라도 머지 버전까지
// 같고, 다시 흡수하면 모두 「이미 흡수됨」이다. 옛 관측은 스냅샷 id가 달라도 내용이 같으면 같은 관측이다. 보존 정리로 번호나
// 스냅샷이 사라진 이력은 흡수든 제외든 불일치가 아니다. 읽는 사이에 정리되거나 새 관측이 들어오면 다시 읽을 뿐, 불일치로 알리지
// 않는다. 취소한 제외의 번호는 견주지 않는다.
func TestRestoredAndPrunedHistoryStillMatch(t *testing.T) {
	worlds8(t, func(t *testing.T, w world8) {
		fill := func(h upLedger) {
			if w.legacy {
				appendLegacy(t, h, opensslResult("web-01", 1700000050, "libcrypto", "libssl"))
			}
			twoResults(t, h)
		}
		total := 2
		if w.legacy {
			total = 3
		}
		h := w.history(t)
		fill(h)
		absorbAll(t, w.store, h)
		first := build(t, w.store, h)

		restored := w.history(t)
		fill(restored)
		if v := build(t, w.store, restored); v.Version != first.Version || len(v.Upstream[0].Unabsorbed) != 0 {
			t.Errorf("a restored history: version %s, was %s; %+v", v.Version, first.Version, v.Upstream[0])
		}
		outs, err := (&merge.Absorber{Store: w.store, Ledger: restored}).AbsorbNode(ctx, "web-01")
		if err != nil || len(outs) != total || slices.ContainsFunc(outs, func(o merge.Outcome) bool { return o.Absorbed }) {
			t.Errorf("absorbing from a restored history: %+v %v", outs, err)
		}

		calls := 0
		if v := build(t, w.store, lateHistory{h, &calls}); v.Attempts != 2 || v.Version != first.Version {
			t.Errorf("an observation that arrived while reading: %d attempts, %s", v.Attempts, v.Version)
		}

		mustExclude(t, &merge.Excluder{Store: w.store, Ledger: h}, excludable(t, h, "x", opensslResult("web-01", 1700000060, "libgnutls")))
		ingestUnder(t, h, "z", merge.Policy{}, opensslResult("web-01", 1700001900, "libz"))
		prune(t, h) // 흡수한 것과 제외한 것이 모두 정리되고 새 관측 하나만 남는다
		calls = 0
		v := build(t, w.store, seqHistory{h, func(int) {}, &calls})
		if n := v.Upstream[0]; len(n.Unabsorbed) != 1 || len(n.PrunedExclusions) != 1 || v.Attempts != 1 || calls != total+1 {
			t.Errorf("a pruned history: %d attempts, %d lookups by number, %+v", v.Attempts, calls, n)
		}
		absorbAll(t, w.store, h)

		// 번호로 찾는 사이에 정리되면 처음부터 다시 읽는다.
		ingestUnder(t, h, "w", merge.Policy{}, opensslResult("web-01", 1700002900, "libfoo"))
		absorbAll(t, w.store, h)
		calls = 0
		v = build(t, w.store, seqHistory{h, func(c int) {
			if c == 1 {
				prune(t, h)
			}
		}, &calls})
		if v.Attempts != 2 || len(v.Upstream[0].Observations) != 1 {
			t.Errorf("pruned during the lookups: %d attempts, %+v", v.Attempts, v.Upstream[0].Observations)
		}

		// 취소한 제외는 유효하지 않다. 그 번호가 다른 관측이어도 막지 않는다.
		only := w.history(t)
		s2, err := merge.NewMemStore(w.org)
		if err != nil {
			t.Fatal(err)
		}
		e := &merge.Excluder{Store: s2, Ledger: only}
		y := mustExclude(t, e, excludable(t, only, "y", opensslResult("web-01", 1700000060, "libssl")))
		if _, err := e.Cancel(ctx, y.Seq, "보안팀", "되돌린다"); err != nil {
			t.Fatal(err)
		}
		other := w.history(t)
		ingestUnder(t, other, "o", merge.Policy{}, opensslResult("web-01", 1700000070, "libssl"))
		if v := build(t, s2, other); !reflect.DeepEqual(v.Upstream[0].Unabsorbed, []int64{1}) {
			t.Errorf("a cancelled exclusion still counts: %+v", v.Upstream[0])
		}
	})
}

// IC-MG90 — 정리로 스냅샷만 읽을 수 없는 옛 관측은 나머지 식별만 견준다. 흡수할 때 이미 스냅샷이 없던 기록도 그렇다.
func TestLegacyWithoutASnapshotIsNotAMismatch(t *testing.T) {
	worlds8(t, func(t *testing.T, w world8) {
		h := w.history(t)
		if !w.legacy {
			return
		}
		appendLegacy(t, h, opensslResult("web-01", 1700000050, "libssl"))
		absorbAll(t, w.store, h)
		if a := rows(t, w.store).Absorptions; len(a) != 1 || a[0].SnapshotDigest == "" {
			t.Fatalf("a legacy absorption: %+v", a)
		}
		if err := merge.CheckHistory(ctx, w.store, noSnapshots{h}, []string{"web-01"}); err != nil {
			t.Errorf("the snapshot is gone: %v", err)
		}
		s2, err := merge.NewMemStore(w.org)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (&merge.Absorber{Store: s2, Ledger: noSnapshots{h}}).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		if err := merge.CheckHistory(ctx, s2, h, []string{"web-01"}); err != nil {
			t.Errorf("absorbed without a snapshot: %v", err)
		}
	})
}

// IC-MG90 — 조직이 다르거나 조회가 실패하면 불일치가 아니라 그 오류다.
func TestCheckHistoryFailures(t *testing.T) {
	led := ledgerIn(t, "mg90")
	s, err := merge.NewMemStore("mg90")
	if err != nil {
		t.Fatal(err)
	}
	if err := merge.CheckHistory(ctx, s, ledgerIn(t, "someone-else"), []string{"web-01"}); !errors.Is(err, merge.ErrOrgMismatch) {
		t.Errorf("another organization: %v", err)
	}
	if err := merge.CheckHistory(ctx, s, failingHistory{led}, []string{"web-01"}); !errors.Is(err, merge.ErrQueryFailed) {
		t.Errorf("a failed query: %v", err)
	}
}

type noSnapshots struct{ upLedger }

func (noSnapshots) ByID(string) (*history.Snapshot, error) { return nil, nil }

// IC-MG126 — **옛 관측의 이력 일치는 보존한 v2까지 견준다(v0.41.0).** 출처 없는 옛 관측 1번을 흡수한 뒤 이력을 새로 만들어 같은
// 번호에 v1은 같고 v2가 다른(JCA 칸만 다른) 옛 관측이 오면, 머지 확인 · 이력 확인 · 노드 흡수 · 관측 흡수가 모두 스냅샷 불일치로
// 멈춘다. 같은 내용의 옛 관측이면 통과한다. v2를 보존하지 않은 기록(흡수 때 이력에 v2가 없었다)은 종전대로 v1만 견주어 통과한다.
// 상류의 메모리 원장은 출처 없는 적재를 관측으로 남기지 않으므로 Postgres에서만 돈다.
func TestLegacyMatchComparesStoredV2(t *testing.T) {
	const a = int64(1700000100)
	for _, c := range []struct {
		name     string
		stored   bool   // 흡수 때 이력이 v2를 저장했다
		now      string // 새 이력의 JCA 칸
		mismatch bool
	}{
		{"v2 differs", true, "b", true},
		{"same content", true, "a", false},
		{"no v2 recorded", false, "b", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			worlds8(t, func(t *testing.T, w world8) {
				if !w.legacy {
					return
				}
				wrap := func(h upLedger, summary string, stored bool) *jcaLedger {
					appendLegacy(t, h, opensslResult("web-01", a, "libssl"))
					return &jcaLedger{upLedger: h, real: map[string]string{}, legacy: true,
						summary: map[int64]string{1: summary}, stored: map[int64]bool{1: stored}}
				}
				oldH := wrap(w.history(t), "a", c.stored)
				if _, err := (&merge.Absorber{Store: w.store, Ledger: oldH}).AbsorbNode(ctx, "web-01"); err != nil {
					t.Fatal(err)
				}
				if got := rows(t, w.store).Observations[0].SnapshotDigestV2 != ""; got != c.stored {
					t.Fatalf("stored v2 kept: %v", got)
				}
				newH := wrap(w.history(t), c.now, true)
				v, err := merge.Build(ctx, w.store, newH, []string{"web-01"}, merge.SingleKey(pkNone))
				if err != nil {
					t.Fatal(err)
				}
				_, absorbErr := (&merge.Absorber{Store: w.store, Ledger: newH}).Absorb(ctx, 1)
				_, nodeErr := (&merge.Absorber{Store: w.store, Ledger: newH}).AbsorbNode(ctx, "web-01")
				errs := map[string]error{"Build": v.Check.Err, "CheckHistory": merge.CheckHistory(ctx, w.store, newH, []string{"web-01"}),
					"Absorb": absorbErr, "AbsorbNode": nodeErr}
				if !c.mismatch {
					for what, err := range errs {
						if errors.Is(err, merge.ErrHistoryMismatch) {
							t.Errorf("%s: %v", what, err)
						}
					}
					return
				}
				want := merge.HistoryMismatchError{Org: w.org, Seq: 1, RecordedNode: "web-01", HistoryNode: "web-01",
					Record: merge.MismatchAbsorption, Field: merge.MismatchSnapshot}
				for what, err := range errs {
					wantMismatch(t, what, err, want)
				}
			})
		})
	}
}
