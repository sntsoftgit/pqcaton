// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

func buildRange(t *testing.T, s merge.Store, from, to int64, nodes []string, keys merge.Keys) *merge.ReplayView {
	t.Helper()
	rv, err := merge.BuildRange(ctx, s, from, to, merge.FixedNodes(nodes), keys)
	if err != nil {
		t.Fatalf("range %d-%d: %v", from, to, err)
	}
	return rv
}

func rangeRows(t *testing.T, r *merge.Rows, from, to int64) *merge.Rows {
	t.Helper()
	out, err := r.Range(from, to)
	if err != nil {
		t.Fatalf("range %d-%d: %v", from, to, err)
	}
	return out
}

func removedKeys(v *merge.View) []string {
	var out []string
	for _, it := range v.Merged.Removed {
		out = append(out, string(it.Kind)+":"+it.ItemKey)
	}
	return out
}

// IC-MG138 — **처음부터의 구간(1 ~ E)은 순번 E의 재현과 같다**(이슈 #14 요구 1, 결정 1). 장부의 모든 E에서 구간 사본이 At(E)와 같고,
// 구간 재현의 버전 · 항목 · 식별(시작 순번 1)이 BuildAt(E)와 같다.
func TestRangeFromTheStartIsTheReplayAt(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg138")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto", "libssl"))
			rm, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, build(t, s, led).Merged, libssl), "kim", "retired"))
			if err != nil {
				t.Fatal(err)
			}
			absorbResult(t, led, s, "b", opensslResult("web-01", 1700000900, "libcrypto"))
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); err != nil {
				t.Fatal(err)
			}
			all := rows(t, s)
			for _, c := range all.Commits {
				at, err := all.At(c.Seq)
				if err != nil {
					t.Fatal(err)
				}
				if got := rangeRows(t, all, 1, c.Seq); !reflect.DeepEqual(merge.WithoutLedger(got), merge.WithoutLedger(at)) ||
					!reflect.DeepEqual(got.Commits, at.Commits) {
					t.Fatalf("commit %d: the range from 1 differs from the records up to it", c.Seq)
				}
				want, err := merge.BuildAt(ctx, s, c.Seq, merge.FixedNodes(web01), merge.SingleKey(pkNone))
				if err != nil {
					t.Fatal(err)
				}
				got := buildRange(t, s, 1, c.Seq, web01, merge.SingleKey(pkNone))
				if got.Version != want.Version || !reflect.DeepEqual(itemKeys(got.View), itemKeys(want.View)) ||
					!reflect.DeepEqual(got.Identity, want.Identity) || got.Identity.From != 1 || got.From != 1 {
					t.Fatalf("commit %d: range %s %+v, replay %s %+v", c.Seq, got.Version, got.Identity, want.Version, want.Identity)
				}
			}
		})
	}
}

// IC-MG139 — **S 전에 처음 쓴 원천을 구간 안의 관측이 다시 가져와도, 구간 재현은 그 결과 · 검출 · 실행 연결을 잃지 않는다**(결정 1 · 2).
// S 전에 커밋한 그 원천의 실행 연결은 들고, E 뒤에 커밋한 실행 연결은 들지 않는다. 구간 밖에서만 흡수한 관측은 들지 않는다. 구간 안에
// 커밋한 실행 연결은 흡수가 없는 원천의 것이어도 든다.
func TestRangeKeepsSharedRowsOfItsAbsorbs(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg139")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			r1 := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			r2 := opensslResult("web-01", 1700000900, "libcrypto")
			first := absorbResult(t, led, s, "a", r1) // 1
			link := func(r result, run string) {
				t.Helper()
				if _, err := s.LinkRunSources(ctx, []merge.RunSource{{RunID: run, Source: idOf(r), NodeID: "web-01", FileName: "f.json",
					FileSHA256: "x", RunStartedNs: 7, LinkedBy: "kim"}}); err != nil {
					t.Fatal(err)
				}
			}
			link(r1, "run-1")                              // 2
			second := absorbResult(t, led, s, "b", r1, r2) // 3
			link(r2, "run-2")                              // 4
			all := rows(t, s)
			if all.Head != 4 {
				t.Fatalf("ledger %+v", all.Commits)
			}

			r := rangeRows(t, all, 3, 3)
			if len(r.Absorptions) != 1 || r.Absorptions[0].Seq != second {
				t.Fatalf("absorptions %+v (first %d)", r.Absorptions, first)
			}
			has := func(rs []merge.ResultRecord, id merge.SourceID) bool {
				return slices.ContainsFunc(rs, func(x merge.ResultRecord) bool { return x.Source == id })
			}
			if !has(r.Results, idOf(r1)) || !has(r.Results, idOf(r2)) {
				t.Fatalf("results %+v", r.Results)
			}
			if !slices.ContainsFunc(r.Detections, func(d merge.DetectionRecord) bool { return d.Source == idOf(r1) && d.ItemKey == libssl }) {
				t.Fatal("the detection the shared source brought is missing")
			}
			runs := func(r *merge.Rows) []string {
				var out []string
				for _, x := range r.RunSources {
					out = append(out, x.RunID)
				}
				slices.Sort(out)
				return out
			}
			if got := runs(r); !reflect.DeepEqual(got, []string{"run-1"}) {
				t.Fatalf("run links up to commit 3: %v", got)
			}
			if got := runs(rangeRows(t, all, 3, 4)); !reflect.DeepEqual(got, []string{"run-1", "run-2"}) {
				t.Fatalf("run links up to commit 4: %v", got)
			}
			rv := buildRange(t, s, 3, 3, web01, merge.SingleKey(pkNone))
			if !slices.Contains(itemKeys(rv.View), "asset:"+libssl) || len(rv.NoAbsorbInRange) != 0 || rv.Identity.From != 3 {
				t.Fatalf("range 3-3: %v %v %+v", itemKeys(rv.View), rv.NoAbsorbInRange, rv.Identity)
			}
			// 흡수가 없는 구간(실행 연결만): 결과는 없고, 그 구간에 커밋한 연결은 사건으로 든다.
			if r := rangeRows(t, all, 4, 4); len(r.Absorptions) != 0 || len(r.Results) != 0 || !reflect.DeepEqual(runs(r), []string{"run-2"}) {
				t.Fatalf("range 4-4 %+v", r)
			}
		})
	}
}

// IC-MG140 — **제거와 반영 제외는 E 시점에 유효한 것을 건다**(이슈 「정한 것」). S 전에 제거한 항목은 S ~ E 재현에 되살아나지 않고,
// S 전에 제거하고 구간 안에서 취소한 항목은 나온다. S 전에 한 반영 제외는 E까지 유효하고, 구간 안에서 취소하면 풀린다.
func TestRangeAppliesRemovalsAndExclusionsAsOfTheEnd(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg140")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			r1 := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			absorbResult(t, led, s, "a", r1)                                                                              // 1
			rm, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, build(t, s, led).Merged, libssl), "kim", "retired")) // 2
			if err != nil {
				t.Fatal(err)
			}
			e := &merge.Excluder{Store: s, Ledger: led}
			x := mustExclude(t, e, excludable(t, led, "x", opensslResult("web-01", 1700000500, "libcrypto")))                             // 3
			absorbResult(t, led, s, "b", r1, opensslResult("web-01", 1700000900, "libcrypto"))                                            // 4
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); err != nil { // 5
				t.Fatal(err)
			}
			if _, err := e.Cancel(ctx, x.Seq, "보안팀", "파일을 찾았다"); err != nil { // 6
				t.Fatal(err)
			}

			before := buildRange(t, s, 4, 4, web01, merge.SingleKey(pkNone))
			if slices.Contains(itemKeys(before.View), "asset:"+libssl) || !slices.Contains(removedKeys(before.View), "asset:"+libssl) {
				t.Fatalf("a removal before the range came back: items %v, removed %v", itemKeys(before.View), removedKeys(before.View))
			}
			if n := len(before.Merged.AbsorbExclusions); n != 1 {
				t.Fatalf("an exclusion before the range should hold at commit 4: %d", n)
			}
			after := buildRange(t, s, 4, 6, web01, merge.SingleKey(pkNone))
			if !slices.Contains(itemKeys(after.View), "asset:"+libssl) || len(after.Merged.AbsorbExclusions) != 0 {
				t.Fatalf("cancelled in the range: items %v, exclusions %d", itemKeys(after.View), len(after.Merged.AbsorbExclusions))
			}
		})
	}
}

// IC-MG140(옛 통신 키) — **S 전에 옛 통신 키로 쓴 제거도 E 시점에 유효하면 구간 재현에 걸린다.** 제거를 옮기는 데 쓰는 원문은 E까지
// 보존한 것을 읽되(구간 밖 원천 결과의 것도), 그 원천 결과가 구간의 근거가 되지는 않는다. 새 키 기록의 같은 구간과 항목 · 제거 효력이
// 같고, 옮기지 못한 제거 · 붙잡은 항목이 없다.
func TestRangeMovesOldKeyRemovalsBeforeIt(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg140e")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			piped := appEdge("web-01", "nginx|worker", "exe-path")
			r1 := edgeResult("web-01", 1700000100, piped)
			r2 := edgeResult("web-01", 1700000900, piped, appEdge("web-01", "postgres", "exe-path"))
			absorbResult(t, led, s, "a", r1)                                  // 1
			removeItem(t, s, build(t, s, led), normalize.EdgeIdentity(piped)) // 2: r1의 근거를 덮는 제거
			absorbResult(t, led, s, "b", r2)                                  // 3: 같은 통신을 다른 원천 결과가 검출
			key := normalize.EdgeIdentity(piped)

			want := buildRange(t, s, 3, 3, web01, merge.SingleKey(pkNone))
			old := oldKeyStore{Store: s, t: t, upTo: 1 << 40}
			got, err := merge.BuildRange(ctx, old, 3, 3, merge.FixedNodes(web01), merge.SingleKey(pkNone))
			if err != nil {
				t.Fatal(err)
			}
			m := got.Merged
			if len(m.UnmigratedRemovals) != 0 || len(m.UnmigratedEdges) != 0 || len(m.Held) != 0 {
				t.Fatalf("not moved: removals %+v, edges %+v, held %d", m.UnmigratedRemovals, m.UnmigratedEdges, len(m.Held))
			}
			if !slices.Equal(edgeKeys(m.Items), edgeKeys(want.Merged.Items)) || !slices.Equal(edgeKeys(m.Removed), edgeKeys(want.Merged.Removed)) {
				t.Fatalf("items %v / %v, removed %v / %v", edgeKeys(m.Items), edgeKeys(want.Merged.Items), edgeKeys(m.Removed),
					edgeKeys(want.Merged.Removed))
			}
			found, ok := got.Lookup(merge.ItemEdge, key)
			if !ok || found.Item.Removal == nil {
				t.Fatalf("the removal before the range does not apply to %s", key)
			}
			for _, e := range found.Item.Evidence {
				if e.Detection.Source == idOf(r1) {
					t.Fatal("the result outside the range became evidence")
				}
			}
		})
	}
}

// IC-MG141 — **앞 판의 처리 · 검출은 구간 안 흡수의 (원천, 처리 조건) 짝으로 거른다**(결정 1, 검토 1차). 같은 원천을 S 전에 정책 A로,
// 구간 안에서 정책 B로만 흡수했으면 구간 사본에는 (원천, B)만 있다. B의 기록에도 정책이 뺀 자산까지 들어 있으므로, 읽는 정책이 A(없음)이면
// 그 원천은 처리한 결과이고 libssl은 관리 대상이다(이슈 #15 결정 4).
func TestRangeKeepsOnlyTheProcessingOfItsAbsorbs(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg141")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			r1 := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			ab := &merge.Absorber{Store: s, Ledger: led}
			ingestUnder(t, led, "a", merge.Policy{}, r1)
			absorbV043(t, ab, lastSeq(t, led, "web-01"), true) // 1: 정책 A(없음)
			b := policyFile(t, ruleSSL)
			ingestUnder(t, led, "b", b, r1, opensslResult("web-01", 1700000900, "libcrypto"))
			if a := absorbV043(t, ab, lastSeq(t, led, "web-01"), true, b); !a.Reproduced {
				t.Fatal("the observation under B should be reproduced") // 2: 정책 B
			}
			all := rows(t, s)
			pks := func(r *merge.Rows) []string {
				var out []string
				for _, p := range r.Processing {
					if p.Source == idOf(r1) {
						out = append(out, p.ProcessingKey)
					}
				}
				slices.Sort(out)
				return out
			}
			if got, want := pks(rangeRows(t, all, 1, 2)), []string{pkNone, pkOf(b)}; !reflect.DeepEqual(got, slices.Sorted(slices.Values(want))) {
				t.Fatalf("processing up to 2: %v", got)
			}
			r := rangeRows(t, all, 2, 2)
			if got := pks(r); !reflect.DeepEqual(got, []string{pkOf(b)}) {
				t.Fatalf("processing in 2-2: %v", got)
			}
			if slices.ContainsFunc(r.Detections, func(d merge.DetectionRecord) bool { return d.ProcessingKey == pkNone }) {
				t.Fatal("a detection under A, which the range did not absorb, is in the range")
			}
			rv := buildRange(t, s, 2, 2, web01, merge.SingleKey(pkNone))
			if len(rv.Merged.Unprocessed) != 0 || item(t, rv.Merged, libssl).Management != merge.ManagementManaged {
				t.Fatalf("under A the range has %v, unprocessed %+v", itemKeys(rv.View), rv.Merged.Unprocessed)
			}
		})
	}
}

// IC-MG142 — **대상 노드 가운데 구간에 흡수가 없는 노드를 따로 돌려준다**(결정 3). 대상은 E까지의 기록으로 고르므로 그 노드도 대상에 남는다.
func TestRangeNamesTargetsWithoutAbsorbs(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg142")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto")) // 1
			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-02", 1700000200, "libcrypto"))
			mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "web-02")) // 2
			nodes := []string{"web-01", "web-02"}
			rv := buildRange(t, s, 2, 2, nodes, merge.SingleKey(pkNone))
			if !reflect.DeepEqual(rv.NoAbsorbInRange, []string{"web-01"}) || !reflect.DeepEqual(rv.Nodes, nodes) {
				t.Fatalf("range 2-2: no absorb %v, targets %v", rv.NoAbsorbInRange, rv.Nodes)
			}
			if rv := buildRange(t, s, 1, 2, nodes, merge.SingleKey(pkNone)); len(rv.NoAbsorbInRange) != 0 {
				t.Fatalf("range 1-2: %v", rv.NoAbsorbInRange)
			}
		})
	}
}

// IC-MG143 — **같은 (S, E, 처리 조건, 대상)이면 그 뒤의 기록이 더해져도 같은 머지 · 식별이다**(요구 3). 식별의 시작 순번은 S이고 규칙은
// v3다. S > E, 장부에 없는 S · E는 ErrReplaySeq다. 구간 재현도 열람 전용이다(요구 4).
func TestRangeIdentityIsStable(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg143")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto", "libssl"))
			absorbResult(t, led, s, "b", opensslResult("web-01", 1700000900, "libcrypto", "libssl"))
			absorbResult(t, led, s, "c", opensslResult("web-01", 1700001700, "libcrypto", "libssl"))
			then := buildRange(t, s, 2, 3, web01, merge.SingleKey(pkNone))
			if then.Identity.From != 2 || then.Identity.Seq != 3 || then.Identity.ReplayRule != "pqcaton-merge-replay/v3" {
				t.Fatalf("identity %+v", then.Identity)
			}
			absorbResult(t, led, s, "d", opensslResult("web-01", 1700002500, "libcrypto"))
			now := buildRange(t, s, 2, 3, web01, merge.SingleKey(pkNone))
			if now.Version != then.Version || !reflect.DeepEqual(now.Identity, then.Identity) {
				t.Fatalf("the range changed after a later absorb: %s → %s", then.Version, now.Version)
			}
			if now.Version == buildRange(t, s, 1, 3, web01, merge.SingleKey(pkNone)).Version {
				t.Fatal("a range should differ from the replay from the start here")
			}
			for _, c := range [][2]int64{{3, 2}, {0, 2}, {2, 9}, {-1, 1}} {
				if _, err := merge.BuildRange(ctx, s, c[0], c[1], merge.FixedNodes(web01), merge.SingleKey(pkNone)); !errors.Is(err, merge.ErrReplaySeq) {
					t.Fatalf("range %d-%d: %v", c[0], c[1], err)
				}
			}
			it := item(t, now.Merged, libssl)
			if !it.IsReplay() || now.View.Replay() != now {
				t.Fatal("a range replay should carry the mark")
			}
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(it, "kim", "retired")); !errors.Is(err, merge.ErrReplayReadOnly) {
				t.Fatalf("a removal from a range replay: %v", err)
			}
		})
	}
}
