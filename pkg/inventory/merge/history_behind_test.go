// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// IC-MG104 — **이력이 기록보다 뒤처지면 그 이력을 어디에도 쓰지 않는다(이슈 #9).** 머지는 기록 저장소만으로 만들고 미반영 확인은
// 「확인하지 못함」과 그 까닭(뒤처짐)이다. 흡수 · 반영 제외는 결과를 내지 않고 쓰지 않는다. 예전 백업에서 되돌린 이력은 남은 번호가
// 모두 기록과 같은 관측이라 #8의 검사를 지난다. 그래도 기록이 가리키는 그 노드의 가장 큰 번호가 이력의 가장 큰 번호보다 크면 뒤처진
// 것이다(정리는 노드의 최신 관측을 지우지 않는다). 흡수 기록 · 반영 제외 모두 그렇고, 노드의 관측이 하나도 없으면 그 번호는 0이다.
// 되돌린 이력에 남은 관측을 하나씩 직접 흡수해도(이미 흡수한 것이든 아니든) 같은 오류이고 쓰지 않는다.
func TestHistoryBehindTheRecordStore(t *testing.T) {
	const a, b = int64(1700000100), int64(1700000900)
	for _, c := range []struct {
		name     string
		old, bak func(t *testing.T, w world8, h upLedger)
		want     merge.HistoryMismatchError
	}{
		{"absorption", func(t *testing.T, w world8, h upLedger) {
			twoResults(t, h)
			absorbAll(t, w.store, h)
		}, func(t *testing.T, _ world8, h upLedger) {
			ingestUnder(t, h, "a", merge.Policy{}, opensslResult("web-01", a, "libcrypto", "libssl"))
		}, merge.HistoryMismatchError{Seq: 2, RecordedNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchBehind, HistoryLatest: 1}},

		{"exclusion", func(t *testing.T, w world8, h upLedger) {
			ingestUnder(t, h, "a", merge.Policy{}, opensslResult("web-01", a, "libcrypto", "libssl"))
			absorbAll(t, w.store, h)
			mustExclude(t, &merge.Excluder{Store: w.store, Ledger: h}, excludable(t, h, "x", opensslResult("web-01", b, "libssl")))
		}, func(t *testing.T, _ world8, h upLedger) {
			ingestUnder(t, h, "a", merge.Policy{}, opensslResult("web-01", a, "libcrypto", "libssl"))
		}, merge.HistoryMismatchError{Seq: 2, RecordedNode: "web-01", Record: merge.MismatchExclusion, Field: merge.MismatchBehind, HistoryLatest: 1}},

		// 1 · 3은 흡수했고 2는 흡수하지 않았다. 백업에는 1 · 2만 있다: 남은 2는 흡수한 적 없는 관측이다.
		{"unabsorbed left", func(t *testing.T, w world8, h upLedger) {
			firstResults(t, h, 3)
			ab := &merge.Absorber{Store: w.store, Ledger: h}
			mustAbsorb(t, ab, 1)
			mustAbsorb(t, ab, 3)
		}, func(t *testing.T, _ world8, h upLedger) {
			firstResults(t, h, 2)
		}, merge.HistoryMismatchError{Seq: 3, RecordedNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchBehind, HistoryLatest: 2}},

		{"no observation left", func(t *testing.T, w world8, h upLedger) {
			twoResults(t, h)
			absorbAll(t, w.store, h)
		}, func(*testing.T, world8, upLedger) {
			// 빈 이력이다. 다른 노드의 관측을 넣으면 번호 1이 겹쳐 노드 불일치가 먼저 잡힌다.
		}, merge.HistoryMismatchError{Seq: 2, RecordedNode: "web-01", Record: merge.MismatchAbsorption, Field: merge.MismatchBehind, HistoryLatest: 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			worlds8(t, func(t *testing.T, w world8) {
				oldH, bak := w.history(t), w.history(t)
				c.old(t, w, oldH)
				c.bak(t, w, bak)
				before := rows(t, w.store)
				want := c.want
				want.Org = w.org

				v, err := merge.Build(ctx, w.store, bak, []string{"web-01"}, merge.SingleKey(pkNone))
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				wantMismatch(t, "Build", v.Check.Err, want)
				historyUnused(t, v)
				if e := v.Check.Err; e != nil && (!strings.Contains(e.Error(), "the history is behind the record store") || strings.Contains(e.Error(), "postgres://")) {
					t.Errorf("message: %v", e)
				}
				wantMismatch(t, "CheckHistory", merge.CheckHistory(ctx, w.store, bak, []string{"web-01"}), want)
				outs, err := (&merge.Absorber{Store: w.store, Ledger: bak}).AbsorbNode(ctx, "web-01")
				wantMismatch(t, "AbsorbNode", err, want)
				if len(outs) != 0 {
					t.Errorf("AbsorbNode went on: %+v", outs)
				}
				// 남은 관측을 하나씩 직접 흡수한다. 이미 흡수한 것도, 흡수한 적 없는 것도 거절된다.
				left, err := bak.Observations("web-01")
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range left {
					_, err := (&merge.Absorber{Store: w.store, Ledger: bak}).Absorb(ctx, o.Seq)
					wantMismatch(t, fmt.Sprintf("Absorb(%d)", o.Seq), err, want)
				}
				if c.name == "unabsorbed left" && len(left) != 2 {
					t.Fatalf("the backup keeps %d observations, want 1 and 2", len(left))
				}
				if c.name != "no observation left" {
					ex := &merge.Excluder{Store: w.store, Ledger: bak}
					_, err = ex.Preview(ctx, lastSeq(t, bak, "web-01"))
					wantMismatch(t, "Preview", err, want)
				}
				if after := rows(t, w.store); !reflect.DeepEqual(before, after) {
					t.Errorf("the record store changed:\n%+v\n%+v", before, after)
				}
				// 다른 노드의 머지는 막지 않는다. 뒤처짐은 노드마다 본다.
				if _, err := merge.Build(ctx, w.store, bak, []string{"db-01"}, merge.SingleKey(pkNone)); err != nil {
					t.Errorf("another node's merge: %v", err)
				}
			})
		})
	}
}

// firstResults — web-01의 관측 셋(1 · 2 · 3) 가운데 앞에서부터 n개를 적재한다. 같은 내용을 같은 차례로 적재하므로 백업은 앞의 n개와
// 같은 관측이다.
func firstResults(t *testing.T, h upLedger, n int) {
	t.Helper()
	rs := []struct {
		prefix string
		sec    int64
		libs   []string
	}{{"a", 1700000100, []string{"libcrypto", "libssl"}}, {"b", 1700000500, []string{"libcrypto"}}, {"c", 1700000900, []string{"libssl"}}}
	for _, r := range rs[:n] {
		ingestUnder(t, h, r.prefix, merge.Policy{}, opensslResult("web-01", r.sec, r.libs...))
	}
}
