// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"reflect"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// IC-MG113 — **기록 저장소의 보존 자료로 pqcota 이력을 복원한다(이슈 #9 요구 6).** 조건 X → Y → X로 되돌린 관측을 포함해, 보존한
// 관측을 빈 이력에 노드마다 원래 순서로 복원한다. 보존 자료 없이 흡수한 관측(이 판 전의 흡수)과 반영에서 제외한 관측은 빼고 까닭을
// 알린다. 복원 뒤 확인(관측 키 · 스냅샷 지문 · 노드별 순서 · 미반영 0건)이 맞고, 복원한 이력으로 만든 머지는 원래 이력의 머지와
// 버전 · 항목 · 근거 위치가 같다. 이력이 매긴 새 번호는 기록 번호(원래 번호)로 옮겨 읽는다. 다시 돌리면 이미 복원한 관측은 그대로
// 둔다. 복원 뒤 보통 적재한 관측은 원래 번호와 겹치지 않는 기록 번호로 미반영에 나오고 흡수된다. 원래 이력은 이제 기록보다
// 뒤처진 이력이라 미반영 확인이 「확인하지 못함」(history-mismatch)이다. 상류는 메모리와 실제 Postgres(새 스키마, 번호가 1부터)로 돈다.
func TestRestoreFromTheRecordStore(t *testing.T) {
	worlds8(t, func(t *testing.T, w world8) {
		ctx := context.Background()
		old := w.history(t)
		x, y := policyFile(t, ruleSSL, ruleGnu), policyFile(t, ruleGnu, ruleSSL)
		a := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
		ingestUnder(t, old, "x1", x, a)
		ingestUnder(t, old, "y", y, a)
		ingestUnder(t, old, "x2", x, a) // 되돌림 관측
		ingestUnder(t, old, "d", x, opensslResult("db-01", 1700000200, "libcrypto"))
		ingestUnder(t, old, "p", x, opensslResult("app-01", 1700000300, "libssl"))
		appSeq := lastSeq(t, old, "app-01")
		ingestUnder(t, old, "z", policyFile(t, ruleGnu), opensslResult("ops-01", 1700000400, "libssl"))
		opsSeq := lastSeq(t, old, "ops-01")

		ab := &merge.Absorber{Store: w.store, Ledger: old, Policies: []merge.Policy{x, y}}
		for _, n := range []string{"web-01", "db-01"} {
			if _, err := ab.AbsorbNode(ctx, n); err != nil {
				t.Fatal(err)
			}
		}
		if err := merge.AbsorbWithoutPreservation(ctx, ab, appSeq); err != nil {
			t.Fatal(err)
		}
		ex := &merge.Excluder{Store: w.store, Ledger: old, Current: x}
		pre, err := ex.Preview(ctx, opsSeq)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ex.Exclude(ctx, opsSeq, pre.Fingerprint, "kim", "the policy file is lost"); err != nil {
			t.Fatal(err)
		}
		nodes, keys := []string{"app-01", "db-01", "ops-01", "web-01"}, merge.SingleKey(pkOf(x))
		before, err := merge.Build(ctx, w.store, old, nodes, keys)
		if err != nil || !before.Check.Checked {
			t.Fatalf("before: %+v %v", before.Check, err)
		}

		fresh := w.history(t)
		r := &merge.Restorer{Store: w.store, Target: fresh.(merge.RestoreTarget)}
		res, err := r.Restore(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Restored) != 4 || !reflect.DeepEqual(res.Skipped, []merge.SkippedObservation{
			{NodeID: "app-01", Seq: appSeq, Reason: merge.SkipNotPreserved}, {NodeID: "ops-01", Seq: opsSeq, Reason: merge.SkipExcluded}}) {
			t.Fatalf("restored %+v, skipped %+v", res.Restored, res.Skipped)
		}
		if err := r.Verify(ctx, res, keys); err != nil {
			t.Fatal(err)
		}
		after, err := merge.Build(ctx, w.store, fresh, nodes, keys)
		if err != nil || !after.Check.Checked || after.Version != before.Version || !reflect.DeepEqual(after.Merged.Items, before.Merged.Items) ||
			!reflect.DeepEqual(after.Locations, before.Locations) {
			t.Fatalf("after the restore: %+v, version %s vs %s, %v", after.Check, after.Version, before.Version, err)
		}
		var seqs []int64
		for _, o := range after.Upstream[3].Observations {
			seqs = append(seqs, o.Seq)
		}
		var want []int64
		for _, o := range before.Upstream[3].Observations {
			want = append(want, o.Seq)
		}
		if !reflect.DeepEqual(seqs, want) {
			t.Fatalf("web-01 reads %v, recorded %v", seqs, want)
		}

		again, err := r.Restore(ctx)
		if err != nil || again.Base != res.Base || len(again.Restored) != 4 {
			t.Fatalf("again: %+v %v", again, err)
		}
		for _, x := range again.Restored {
			if !x.AlreadyPresent {
				t.Fatalf("restored twice: %+v", x)
			}
		}

		ingestUnder(t, fresh, "n", x, opensslResult("web-01", 1700000900, "libcrypto"))
		v, err := merge.Build(ctx, w.store, fresh, nodes, keys)
		if err != nil || !v.Check.Checked || len(v.Upstream[3].Unabsorbed) != 1 || v.Upstream[3].Unabsorbed[0] < res.Base {
			t.Fatalf("a load after the restore: %+v, %+v, %v", v.Check, v.Upstream[3], err)
		}
		next := v.Upstream[3].Unabsorbed[0]
		// 작업 폴더는 이력 번호를 낸다. 기록 번호로 옮겨야 흡수 · 제외에 넘길 수 있다.
		wf, _, err := merge.WorkFolder(fresh.(merge.WorkLedger), []*discoveryv1.CollectionResult{opensslResult("web-01", 1700000900, "libcrypto")}, x.Policy)
		if err != nil || len(wf) != 1 || wf[0].Status != merge.LoadLoaded || wf[0].ObservationSeq == next {
			t.Fatalf("work folder: %+v %v", wf, err)
		}
		if err := merge.RecordNumbers(ctx, w.store, fresh, wf); err != nil || wf[0].ObservationSeq != next {
			t.Fatalf("record numbers: %+v (want %d) %v", wf, next, err)
		}
		if _, err := (&merge.Absorber{Store: w.store, Ledger: fresh, Policies: []merge.Policy{x, y}}).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		v, err = merge.Build(ctx, w.store, fresh, nodes, keys)
		if err != nil || !v.Check.Checked || len(v.Upstream[3].Unabsorbed) != 0 || v.Version == after.Version {
			t.Fatalf("after absorbing it: %+v, %+v, %v", v.Check, v.Upstream[3], err)
		}
		found := false
		for _, a := range rows(t, w.store).Absorptions {
			found = found || a.Seq == next
		}
		if !found {
			t.Fatalf("no absorption recorded as %d", next)
		}

		o, err := merge.Build(ctx, w.store, old, nodes, keys)
		if err != nil || o.Check.Class() != "history-mismatch" {
			t.Fatalf("the original history: %+v %v", o.Check, err)
		}
	})
}
