// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// IC-MG106 — **흡수는 원천 결과 원문 · 스냅샷 · 관측 메타데이터 · 적재 시도를 함께 보존한다(이슈 #9 요구 1).** 보존한 원문은 다시
// 계산한 식별 · 내용 지문이 기록과 같고, 메타는 이력의 값(관측 키 · 원천 묶음 키 · 적재 시각 · 시도)과 같다. 출처 없는 옛 관측은
// 스냅샷과 메타만 보존한다.
func TestAbsorbPreservesOriginals(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			o := uniqOrg("pres")
			led, st := p.ledger(t, o), p.store(t, o)
			pol := policyFile(t, ruleSSL)
			a, b := opensslResult("web-01", 1700000100, "libcrypto"), netResult("web-01", 1700000200, "10.0.0.2", 5432)
			ingestUnder(t, led, "p", pol, a, b)
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: []merge.Policy{pol}}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			// 출처 없는 옛 관측: 다른 조직의 원장을 옛 관측처럼 읽게 해 흡수한다.
			lo := uniqOrg("pres-legacy")
			lled, lst := ledgerIn(t, lo), p.store(t, lo)
			ingestUnder(t, lled, "l", pol, opensslResult("db-01", 1700000300, "libcrypto"))
			if _, err := (&merge.Absorber{Store: lst, Ledger: legacyLedger{lled}}).Absorb(ctx, lastSeq(t, lled, "db-01")); err != nil {
				t.Fatal(err)
			}
			lr := rows(t, lst)
			if len(lr.Observations) != 1 || lr.Observations[0].ObservationKey != "" || lr.Observations[0].SourcesKey != "" ||
				lr.Observations[0].Attempts != nil || lr.Observations[0].SnapshotDigest == "" || lr.Absorptions[0].SnapshotDigest != lr.Observations[0].SnapshotDigest {
				t.Fatalf("legacy preservation: %+v", lr.Observations)
			}
			if snap, err := merge.SnapshotOf(ctx, lst, lr.Observations[0]); err != nil || snap == nil {
				t.Fatalf("legacy snapshot: %v", err)
			}

			r := rows(t, st)
			if len(r.Observations) != 1 {
				t.Fatalf("want one preserved observation, got %+v", r.Observations)
			}
			for _, po := range r.Observations {
				up, err := led.Observation(po.Seq)
				if err != nil || up == nil {
					t.Fatal(err)
				}
				snap, err := led.ByID(up.SnapshotID)
				if err != nil || snap == nil {
					t.Fatal(err)
				}
				if po.NodeID != up.NodeID || po.ObservationKey != up.ObservationKey || po.ProcessingKey != up.ProcessingKey ||
					!po.LoadedAt.Equal(micro(up.LoadedAt)) || po.SnapshotID != up.SnapshotID || po.SnapshotDigest != history.ContentHashV1(snap) {
					t.Fatalf("preserved %+v, history %+v", po, up)
				}
				// 이 원장(상류 v0.29.0)은 v2를 저장하므로 원문은 v2 칸에 있다.
				_, v2, _, _ := led.StoredFingerprints(up.SnapshotID)
				kept, err := merge.SnapshotOf(ctx, st, po)
				if err != nil || kept == nil || history.ContentHashV1(kept) != po.SnapshotDigest || po.SnapshotDigestV2 != v2 || v2 == "" ||
					history.ContentHashV2(kept) != v2 {
					t.Fatalf("preserved snapshot of %d: %v", po.Seq, err)
				}
				srcs, err := led.ObservationSources(po.Seq)
				if err != nil {
					t.Fatal(err)
				}
				var recv []history.ReceivedSource
				var ids []merge.SourceID
				for _, s := range srcs {
					recv = append(recv, history.ReceivedSource{SourceResult: s})
					ids = append(ids, merge.SourceID{HashRule: s.HashRule, Hash: s.Hash})
				}
				if po.SourcesKey != history.SourcesKey(recv) {
					t.Fatal("sources key differs")
				}
				atts, _ := led.ObservationAttempts(po.Seq)
				if len(po.Attempts) != len(atts) || po.Attempts[0].Outcome != history.OutcomeCreated ||
					len(po.Attempts[0].Sources) != len(srcs) || po.Attempts[0].Sources[0].Receipts[0].Copies < 1 {
					t.Fatalf("attempts %+v", po.Attempts)
				}
				got, err := st.PreservedSources(ctx, ids)
				if err != nil || len(got) != len(ids) {
					t.Fatalf("preserved sources: %d of %d, %v", len(got), len(ids), err)
				}
				for _, id := range ids {
					full, _ := led.SourceResult(id.HashRule, id.Hash)
					g := got[id]
					if !proto.Equal(g.Result, full.Result) || !g.StoredAt.Equal(micro(full.StoredAt)) || g.NodeID != full.NodeID ||
						g.Collector != full.CollectorID || !g.CollectedAt.Equal(micro(full.CollectedAt)) {
						t.Fatalf("preserved source %s differs", id)
					}
				}
			}
		})
	}
}

// IC-MG107 — 같은 원천 결과와 같은 내용의 스냅샷을 두 관측으로 흡수해도 원문은 한 번만 저장한다(digest). 관측 메타는 관측마다다.
func TestPreservedOriginalsStoredOnce(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			o := uniqOrg("once")
			led, st := p.ledger(t, o), p.store(t, o)
			x, y := policyFile(t, ruleSSL, ruleGnu), policyFile(t, ruleGnu, ruleSSL)
			a := opensslResult("web-01", 1700000100, "libcrypto")
			ingestUnder(t, led, "x", x, a)
			ingestUnder(t, led, "y", y, a)
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: []merge.Policy{x, y}}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			if n := len(rows(t, st).Observations); n != 2 {
				t.Fatalf("want two preserved observations, got %d", n)
			}
			srcs, snaps, err := merge.PreservedCounts(ctx, st)
			if err != nil || srcs != 1 || snaps != 1 {
				t.Fatalf("want one source and one snapshot stored, got %d and %d (%v)", srcs, snaps, err)
			}
		})
	}
}

// IC-MG108 — **보존은 흡수 기록과 같은 트랜잭션이다(요구 3).** 보존 자료를 쓰다 실패하면 흡수 기록도 원문도 남지 않는다.
func TestPreservationIsAtomicWithAbsorption(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			o := uniqOrg("atomic")
			led, st := p.ledger(t, o), p.store(t, o)
			pol := policyFile(t, ruleSSL)
			ingestUnder(t, led, "p", pol, opensslResult("web-01", 1700000100, "libcrypto"))
			boom := errors.New("boom")
			merge.SetFailpoint(st, func(at string) error {
				if at == "preserved" {
					return boom
				}
				return nil
			})
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: []merge.Policy{pol}}
			if _, err := ab.Absorb(ctx, lastSeq(t, led, "web-01")); !errors.Is(err, boom) {
				t.Fatalf("want the injected failure, got %v", err)
			}
			merge.SetFailpoint(st, nil)
			r := rows(t, st)
			srcs, snaps, _ := merge.PreservedCounts(ctx, st)
			if len(r.Absorptions)+len(r.Observations)+len(r.Results)+srcs+snaps != 0 {
				t.Fatalf("a failed absorption left rows: %+v, %d sources, %d snapshots", r, srcs, snaps)
			}
		})
	}
}

// IC-MG109 — 보존 자료 없이 흡수한 기록(이 판 전의 흡수, 「이력 필요」)은 같은 관측을 다시 흡수하면 그때 이력에서 읽어 채운다.
// 흡수 기록은 새로 쓰지 않는다.
func TestReabsorbFillsPreservation(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			o := uniqOrg("fill")
			led, st := p.ledger(t, o), p.store(t, o)
			pol := policyFile(t, ruleSSL)
			ingestUnder(t, led, "p", pol, opensslResult("web-01", 1700000100, "libcrypto"))
			seq := lastSeq(t, led, "web-01")
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: []merge.Policy{pol}}
			if err := merge.AbsorbWithoutPreservation(ctx, ab, seq); err != nil {
				t.Fatal(err)
			}
			before := rows(t, st)
			if len(before.Absorptions) != 1 || len(before.Observations) != 0 {
				t.Fatalf("want an absorption without preservation: %+v", before)
			}
			oc, err := ab.Absorb(ctx, seq)
			if err != nil || oc.Absorbed {
				t.Fatalf("re-absorbing: %+v, %v", oc, err)
			}
			after := rows(t, st)
			if len(after.Observations) != 1 || after.Observations[0].Seq != seq || !after.Absorptions[0].AbsorbedAt.Equal(before.Absorptions[0].AbsorbedAt) {
				t.Fatalf("preservation not filled: %+v", after)
			}
			if srcs, snaps, _ := merge.PreservedCounts(ctx, st); srcs != 1 || snaps != 1 {
				t.Fatalf("originals not filled: %d, %d", srcs, snaps)
			}
		})
	}
}

// IC-MG110 — 보존한 원문의 digest를 다시 계산해 기록과 다르면 돌려주지 않는다(ErrPreservedCorrupt).
func TestCorruptPreservedOriginalIsRefused(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			o := uniqOrg("corrupt")
			led, st := p.ledger(t, o), p.store(t, o)
			pol := policyFile(t, ruleSSL)
			ingestUnder(t, led, "p", pol, opensslResult("web-01", 1700000100, "libcrypto"))
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: []merge.Policy{pol}}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			r := rows(t, st)
			po := r.Observations[0]
			src, digest := r.AbsorbedSources[0].Source, po.SnapshotDigestV2
			if digest == "" {
				t.Fatal("the history stored no v2")
			}
			if err := merge.CorruptPreserved(ctx, st, src, digest); err != nil {
				t.Fatal(err)
			}
			if _, err := st.PreservedSources(ctx, []merge.SourceID{src}); !errors.Is(err, merge.ErrPreservedCorrupt) {
				t.Fatalf("source: want ErrPreservedCorrupt, got %v", err)
			}
			if _, err := merge.SnapshotOf(ctx, st, po); !errors.Is(err, merge.ErrPreservedCorrupt) {
				t.Fatalf("snapshot: want ErrPreservedCorrupt, got %v", err)
			}
		})
	}
}

// IC-MG111 — 되돌림 관측(조건 X → Y → X의 마지막 X)은 키를 만든 근거를 함께 보존한다: pqcota v0.28.0의 키면 직전 관측의 키
// (FromKey). 기본 키의 관측은 근거가 비어 있다.
func TestPreservesReturnBasis(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			o := uniqOrg("ret")
			led, st := p.ledger(t, o), p.store(t, o)
			x, y := policyFile(t, ruleSSL, ruleGnu), policyFile(t, ruleGnu, ruleSSL)
			a := opensslResult("web-01", 1700000100, "libcrypto")
			ingestUnder(t, led, "x1", x, a)
			ingestUnder(t, led, "y", y, a)
			ingestUnder(t, led, "x2", x, a)
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: []merge.Policy{x, y}}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			obs := rows(t, st).Observations
			if len(obs) != 3 {
				t.Fatalf("want three observations, got %d", len(obs))
			}
			if obs[0].FromKey != "" || obs[0].FromSeq != 0 || obs[1].FromKey != "" || obs[2].ReturnUnknown ||
				obs[2].FromKey != obs[1].ObservationKey || obs[2].FromSeq != 0 {
				t.Fatalf("return basis: %+v", obs)
			}
		})
	}
}

// IC-MG112 — **보존 자료 없이 흡수한 기록(이 판 전의 흡수)은 「이력 필요」로 보이고, 그 근거 위치는 이력을 확인한 때만 이력에서
// 읽는다.** 이력에 닿지 못하면 머지 · 버전은 그대로이고 미반영 확인은 「확인하지 못함」(history-unreachable)이며, 그 기록의 근거
// 위치는 없고 원문은 「조회 불가」다. 이력이 그 결과를 정리해도 「조회 불가」다. 보존 자료로 흡수한 결과는 어느 경우에도 조회
// 불가가 아니다.
func TestRecordsWithoutPreservationNeedTheHistory(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			led, s := p.open(t, "mg112")
			old := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			ingestUnder(t, led, "a", merge.Policy{}, old)
			seq := lastSeq(t, led, "web-01")
			if err := merge.AbsorbWithoutPreservation(ctx, &merge.Absorber{Store: s, Ledger: led}, seq); err != nil {
				t.Fatal(err)
			}
			v := build(t, s, led)
			if !v.Check.Checked || !reflect.DeepEqual(v.NeedsHistory, []int64{seq}) || len(v.Unavailable) != 0 || len(v.Locations) == 0 {
				t.Fatalf("checked: %+v, needs history %v, unavailable %v, %d locations", v.Check, v.NeedsHistory, v.Unavailable, len(v.Locations))
			}

			off := merge.Unreachable(led.Org(), fmt.Errorf("%w: connection or query failed", merge.ErrHistoryUnreachable))
			u, err := merge.Build(ctx, s, off, []string{"web-01"}, merge.SingleKey(pkNone))
			if err != nil {
				t.Fatal(err)
			}
			if u.Check.Checked || u.Check.Class() != "history-unreachable" || u.Version != v.Version || len(u.Locations) != 0 ||
				!reflect.DeepEqual(u.Unavailable, []merge.SourceID{idOf(old)}) || !reflect.DeepEqual(u.Merged.Items, v.Merged.Items) {
				t.Fatalf("unreachable: %+v, version %s vs %s, %d locations, unavailable %v", u.Check, u.Version, v.Version, len(u.Locations), u.Unavailable)
			}

			// 새 결과만 흡수한다. 노드를 통째로 흡수하면 옛 관측의 보존 자료도 채운다(IC-MG109).
			fresh := opensslResult("web-01", 1700000900, "libcrypto")
			ingestUnder(t, led, "b", merge.Policy{}, fresh)
			if _, err := (&merge.Absorber{Store: s, Ledger: led}).Absorb(ctx, lastSeq(t, led, "web-01")); err != nil {
				t.Fatal(err)
			}
			prune(t, led)
			v = build(t, s, led)
			if !reflect.DeepEqual(v.Unavailable, []merge.SourceID{idOf(old)}) || !reflect.DeepEqual(v.NeedsHistory, []int64{seq}) {
				t.Fatalf("after the prune: unavailable %v, needs history %v", v.Unavailable, v.NeedsHistory)
			}
			if u, _ := merge.Build(ctx, s, off, []string{"web-01"}, merge.SingleKey(pkNone)); slices.Contains(u.Unavailable, idOf(fresh)) {
				t.Fatalf("a preserved result is shown unavailable: %v", u.Unavailable)
			}
		})
	}
}
