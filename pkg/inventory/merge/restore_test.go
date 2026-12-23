// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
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
		ingestRuleset(t, old, "z", oldRuleset, x, opensslResult("ops-01", 1700000400, "libssl"))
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
		nodes, keys := []string{"app-01", "db-01", "ops-01", "web-01"}, merge.CurrentKeys(x.Policy)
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

// restoreInto — 빈 이력 h에 기록 저장소를 복원하고 확인까지 마친다.
func restoreInto(t *testing.T, s merge.Store, h upLedger, keys merge.Keys) merge.RestoreResult {
	t.Helper()
	r := &merge.Restorer{Store: s, Target: h.(merge.RestoreTarget)}
	res, err := r.Restore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Verify(context.Background(), res, keys); err != nil {
		t.Fatal(err)
	}
	return res
}

// IC-MG115 — **복원한 관측을 보존 정리가 모두 지워도 그 이력을 복원한 이력으로 알아본다(이슈 #9 요구 6).** 복원 뒤 새 결과를
// 적재해 흡수하고, 복원한 관측이 하나도 남지 않게 정리한다. 이력 판별은 정리 뒤에도 남는 상류의 복원 기록으로 하므로, 그 뒤 머지는
// 미반영 확인을 마치고(뒤처짐 · 불일치로 오판하지 않는다) 흡수한 관측을 기록 번호로 읽는다. 정리 뒤에 적재한 관측도 앞의 기록 번호와
// 겹치지 않는 번호로 미반영에 나오고 흡수된다. 메모리와 Postgres.
func TestRestoredHistoryAfterPruningEveryRestoredObservation(t *testing.T) {
	worlds8(t, func(t *testing.T, w world8) {
		ctx := context.Background()
		old := w.history(t)
		x, y := policyFile(t, ruleSSL, ruleGnu), policyFile(t, ruleGnu, ruleSSL)
		a := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
		ingestUnder(t, old, "x1", x, a)
		ingestUnder(t, old, "y", y, a)
		ingestUnder(t, old, "x2", x, a)
		ab := func(l merge.Ledger) *merge.Absorber {
			return &merge.Absorber{Store: w.store, Ledger: l, Policies: []merge.Policy{x, y}}
		}
		if _, err := ab(old).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		nodes, keys := []string{"web-01"}, merge.CurrentKeys(x.Policy)

		fresh := w.history(t)
		res := restoreInto(t, w.store, fresh, keys)
		ingestUnder(t, fresh, "n1", x, opensslResult("web-01", 1700000500, "libcrypto"))
		if _, err := ab(fresh).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		prune(t, fresh)
		for _, r := range res.Restored {
			if o, err := fresh.Observation(r.HistorySeq); err != nil || o != nil {
				t.Fatalf("restored observation %d (history %d) is still there: %v", r.Seq, r.HistorySeq, err)
			}
		}

		v, err := merge.Build(ctx, w.store, fresh, nodes, keys)
		if err != nil || !v.Check.Checked || len(v.Upstream[0].Unabsorbed) != 0 {
			t.Fatalf("after pruning every restored observation: %+v, %+v, %v", v.Check, v.Upstream, err)
		}
		if err := merge.CheckHistory(ctx, w.store, fresh, nodes); err != nil {
			t.Fatal(err)
		}
		ingestUnder(t, fresh, "n2", x, opensslResult("web-01", 1700000600, "libssl"))
		v, err = merge.Build(ctx, w.store, fresh, nodes, keys)
		if err != nil || !v.Check.Checked || len(v.Upstream[0].Unabsorbed) != 1 || v.Upstream[0].Unabsorbed[0] < res.Base {
			t.Fatalf("a load after the prune: %+v, %+v, %v", v.Check, v.Upstream, err)
		}
		if _, err := ab(fresh).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		if v, err = merge.Build(ctx, w.store, fresh, nodes, keys); err != nil || !v.Check.Checked || len(v.Upstream[0].Unabsorbed) != 0 {
			t.Fatalf("after absorbing it: %+v, %+v, %v", v.Check, v.Upstream, err)
		}
	})
}

// IC-MG116 — **잃은 이력을 다른 빈 이력에 다시 복원하면, 가장 최근에 복원한 이력만 쓴다(이슈 #9 요구 6).** 첫 복원 뒤 아무것도
// 흡수하지 않아 기록이 가리키는 가장 큰 번호가 그대로여도, 두 번째 복원의 Base는 첫 복원의 Base보다 크다. 같은 내용을 같은 번호로
// 복원해 번호 짝이 같아도 상류가 매긴 복원 시각으로 두 이력을 가른다. 두 이력의 새 적재는 Base가 달라도 같은 기록 번호가 될 수
// 있으므로, 앞선 복원 이력은 맞지 않는 이력(`superseded-restore`)이다: 그 이력에 새로 적재한 관측을 흡수 · 반영 제외하려 하면 쓰기
// 전에 멈추고, 머지는 기록 저장소로 만들되 미반영 확인은 `history-mismatch`이며, 다시 복원하는 것도 거절한다. 두 이력에 차례로
// 적재해 흡수해도 기록 저장소에는 가장 최근 이력의 것만 남는다. 복원 직후의 원래 이력도 같다: 새로 적재한 관측의 흡수 · 반영
// 제외를 쓰기 전에 거절한다(`superseded-restore`, 복원 번호 0). 가장 최근 이력의 재실행은 이미 복원했다고 알리고 Base를 바꾸지
// 않는다. 메모리와 Postgres.
func TestSecondRestoreIntoAnotherEmptyHistory(t *testing.T) {
	worlds8(t, func(t *testing.T, w world8) {
		ctx := context.Background()
		old := w.history(t)
		x := policyFile(t, ruleSSL, ruleGnu)
		ingestUnder(t, old, "x1", x, opensslResult("web-01", 1700000100, "libcrypto"))
		ingestUnder(t, old, "x2", x, opensslResult("web-01", 1700000200, "libssl"))
		ab := func(l merge.Ledger) *merge.Absorber {
			return &merge.Absorber{Store: w.store, Ledger: l, Policies: []merge.Policy{x}}
		}
		if _, err := ab(old).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		nodes, keys := []string{"web-01"}, merge.CurrentKeys(x.Policy)
		before, err := merge.Build(ctx, w.store, old, nodes, keys)
		if err != nil {
			t.Fatal(err)
		}

		first, second := w.history(t), w.history(t)
		r1 := restoreInto(t, w.store, first, keys)

		// 복원 직후의 원래 이력: 새로 적재해도 흡수 · 반영 제외를 쓰기 전에 거절한다. 그 번호는 복원 이력의 새 적재와 겹칠 수 있다.
		notLatest := func(what string, err error, restore, latest int64) {
			t.Helper()
			var m *merge.HistoryMismatchError
			if !errors.As(err, &m) || m.Field != merge.MismatchSuperseded || m.RestoreBase != restore || m.LatestBase != latest {
				t.Fatalf("%s: %v", what, err)
			}
		}
		ingestUnder(t, old, "o1", x, opensslResult("web-01", 1700000800, "libcrypto", "libssl"))
		was := rows(t, w.store)
		_, err = ab(old).AbsorbNode(ctx, "web-01")
		notLatest("absorb on the original history", err, 0, r1.Base)
		_, err = ab(old).Absorb(ctx, lastSeq(t, old, "web-01"))
		notLatest("absorbing one observation of the original history", err, 0, r1.Base)
		_, err = (&merge.Excluder{Store: w.store, Ledger: old, Current: x}).Preview(ctx, lastSeq(t, old, "web-01"))
		notLatest("exclusion preview on the original history", err, 0, r1.Base)
		notLatest("record numbers on the original history", merge.RecordNumbers(ctx, w.store, old, []merge.WorkNode{{ObservationSeq: 1}}), 0, r1.Base)
		if now := rows(t, w.store); len(now.Absorptions) != len(was.Absorptions) || len(now.AbsorbExclusions) != len(was.AbsorbExclusions) {
			t.Fatalf("the original history wrote: %d → %d absorptions", len(was.Absorptions), len(now.Absorptions))
		}
		if v, err := merge.Build(ctx, w.store, old, nodes, keys); err != nil || v.Check.Class() != "history-mismatch" || v.Version != before.Version {
			t.Fatalf("merge on the original history: %+v %v", v.Check, err)
		}

		r2 := restoreInto(t, w.store, second, keys)
		if r2.Base <= r1.Base {
			t.Fatalf("second restore reused base %d (first %d)", r2.Base, r1.Base)
		}
		again, err := (&merge.Restorer{Store: w.store, Target: second.(merge.RestoreTarget)}).Restore(ctx)
		if err != nil || again.Base != r2.Base || len(again.Restored) != 2 || !again.Restored[0].AlreadyPresent {
			t.Fatalf("rerun on the second history: %+v %v", again, err)
		}
		superseded := func(what string, err error) {
			t.Helper()
			notLatest(what+" on the first history", err, r1.Base, r2.Base)
		}

		// 두 이력에 차례로 적재한다. 같은 이력 번호가 되어, Base만 다른 번호 옮김이면 기록 번호가 겹칠 수 있다.
		ingestUnder(t, first, "n1", x, opensslResult("web-01", 1700000900, "libcrypto", "libssl"))
		ingestUnder(t, second, "n2", x, opensslResult("web-01", 1700000900, "libcrypto", "libssl"))
		was = rows(t, w.store)
		_, err = ab(first).AbsorbNode(ctx, "web-01")
		superseded("absorb", err)
		_, err = (&merge.Excluder{Store: w.store, Ledger: first, Current: x}).Preview(ctx, lastSeq(t, first, "web-01")+r1.Base)
		superseded("exclusion preview", err)
		superseded("history check", merge.CheckHistory(ctx, w.store, first, nodes))
		_, err = (&merge.Restorer{Store: w.store, Target: first.(merge.RestoreTarget)}).Restore(ctx)
		superseded("restore", err)
		superseded("record numbers", merge.RecordNumbers(ctx, w.store, first, []merge.WorkNode{{ObservationSeq: 1}}))
		if now := rows(t, w.store); len(now.Absorptions) != len(was.Absorptions) || len(now.Epochs) != len(was.Epochs) {
			t.Fatalf("the first history wrote: %d → %d absorptions", len(was.Absorptions), len(now.Absorptions))
		}
		v, err := merge.Build(ctx, w.store, first, nodes, keys)
		if err != nil || v.Check.Class() != "history-mismatch" || v.Version != before.Version {
			t.Fatalf("merge on the first history: %+v, version %s vs %s, %v", v.Check, v.Version, before.Version, err)
		}
		superseded("merge check", v.Check.Err)

		if _, err := ab(second).AbsorbNode(ctx, "web-01"); err != nil {
			t.Fatal(err)
		}
		v, err = merge.Build(ctx, w.store, second, nodes, keys)
		if err != nil || !v.Check.Checked || len(v.Upstream[0].Unabsorbed) != 0 || v.Version == before.Version {
			t.Fatalf("merge on the second history: %+v, %+v, %v", v.Check, v.Upstream, err)
		}
		_, err = ab(first).AbsorbNode(ctx, "web-01")
		superseded("absorb after the second absorbed", err)
	})
}

// IC-MG117 — **pqcota v0.27.0이 만든 되돌림 키(직전 관측의 번호로 만든 v1)도 복원한 이력의 작업 폴더가 알아본다(이슈 #9).** 조건
// X → Y → X로 적재해 흡수한 기록이 v0.27.0 꼴이다. 다른 노드의 관측이 먼저 있는 빈 이력에 복원하면 관측 번호가 원래와 달라진다.
// 작업 폴더는 v1 키를 원래 번호(OriginalSeq)로 계산해, 그 결과 묶음을 마지막 X(되돌림 관측)의 적재로 보고 그 번호를 낸다. 첫 X를
// 고르거나 「적재 안 됨」으로 내지 않는다. 그 번호는 RecordNumbers로 원래 번호가 된다.
func TestWorkFolderOnARestoredV027Return(t *testing.T) {
	ctx := context.Background()
	o := uniqOrg("mg117")
	old, st := ledgerIn(t, o), storeKinds()[0].open(t, o)
	x, y := policyFile(t, ruleSSL, ruleGnu), policyFile(t, ruleGnu, ruleSSL)
	a := opensslResult("web-01", 1700000100, "libcrypto")
	ingestUnder(t, old, "x1", x, a)
	ingestUnder(t, old, "y", y, a)
	ingestUnder(t, old, "x2", x, a)
	back := lastSeq(t, old, "web-01")
	if _, err := (&merge.Absorber{Store: st, Ledger: old, Policies: []merge.Policy{x, y}}).AbsorbNode(ctx, "web-01"); err != nil {
		t.Fatal(err)
	}
	merge.AsV027(st)

	fresh := ledgerIn(t, o)
	ingestUnder(t, fresh, "d1", x, opensslResult("db-01", 1700000200, "libcrypto"))
	ingestUnder(t, fresh, "d2", x, opensslResult("db-01", 1700000300, "libssl"))
	res := restoreInto(t, st, fresh, merge.CurrentKeys(x.Policy))
	var hist int64
	for _, r := range res.Restored {
		if r.Seq == back {
			hist = r.HistorySeq
		}
	}
	if hist == 0 || hist == back {
		t.Fatalf("the return observation %d was restored as %d: %+v", back, hist, res)
	}
	wf, _, err := merge.WorkFolder(fresh, []*discoveryv1.CollectionResult{a}, x.Policy)
	if err != nil || len(wf) != 1 || wf[0].Status != merge.LoadLoaded || wf[0].ObservationSeq != hist {
		t.Fatalf("work folder: %+v (want loaded as %d) %v", wf, hist, err)
	}
	if err := merge.RecordNumbers(ctx, st, fresh, wf); err != nil || wf[0].ObservationSeq != back {
		t.Fatalf("record numbers: %+v (want %d) %v", wf, back, err)
	}
}
