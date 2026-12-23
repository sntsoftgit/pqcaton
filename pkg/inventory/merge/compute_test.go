// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

const pkNow = "pk-now"

// book — 손으로 만드는 기록. 머지 계산은 기록만 보므로, 상류 적재 없이 경우를 정확히 만들 수 있다.
type book struct{ rows merge.Rows }

func src(h string) merge.SourceID { return merge.SourceID{HashRule: "r", Hash: h} }

// result — 결과 하나와 현재 조건의 처리 기록. ns가 0이면 시각 없는 결과다.
func (b *book) result(h, node, unit string, ns int64) merge.SourceID {
	s := src(h)
	b.rows.Results = append(b.rows.Results, merge.ResultRecord{Source: s, NodeID: node, Collector: unit, UnitKey: unit, CollectedAtNs: ns})
	b.rows.Processing = append(b.rows.Processing, merge.ProcessingRecord{Source: s, ProcessingKey: pkNow})
	return s
}

func (b *book) detect(s merge.SourceID, kind merge.ItemKind, key, evidence string, sum merge.DetectionSummary) {
	b.rows.Detections = append(b.rows.Detections, merge.DetectionRecord{Source: s, ProcessingKey: pkNow, Kind: kind, ItemKey: key,
		EvidenceID: evidence, NodeID: "web", Managed: true, Summary: sum})
}

// reversed — 기록의 순서를 뒤집은 사본. 머지는 적재 순서에 기대지 않아야 한다.
func reversed(r merge.Rows) merge.Rows {
	r.Results, r.Processing, r.Detections = slices.Clone(r.Results), slices.Clone(r.Processing), slices.Clone(r.Detections)
	slices.Reverse(r.Results)
	slices.Reverse(r.Processing)
	slices.Reverse(r.Detections)
	return r
}

func item(t *testing.T, m *merge.Merged, key string) merge.Item {
	t.Helper()
	for _, it := range m.Items {
		if it.ItemKey == key {
			return it
		}
	}
	t.Fatalf("item %q is not in the merge: %+v", key, m.Items)
	return merge.Item{}
}

func removed(m *merge.Merged, key string) bool {
	return slices.ContainsFunc(m.Removed, func(it merge.Item) bool { return it.ItemKey == key })
}

func day(d int) int64 { return time.Date(2026, 11, d, 0, 0, 0, 0, time.UTC).UnixNano() }

// IC-MG19 — **최근 결과는 기준 단위마다 collected_at으로 고르고, 최근 결과에 없는 항목도 빠지지 않는다.** 더 최근 결과에
// 없는 libssl은 머지에 남아 「확인 못 함」(최근 결과에 없음)이고 마지막 검출 시각은 옛 결과의 것이다. 늦게 적재한 옛 결과는
// 최근 결과를 밀어내지 않는다. 기록의 순서를 뒤집어도 머지는 같다(적재 순서를 쓰지 않는다).
func TestLatestResultPerUnitAndNothingDropped(t *testing.T) {
	var b book
	s1 := b.result("s1", "web", "openssl-collector", day(1))
	s2 := b.result("s2", "web", "openssl-collector", day(20))
	s0 := b.result("s0", "web", "openssl-collector", day(10)) // 나중에 적재한 옛 결과
	for _, s := range []merge.SourceID{s1, s0} {
		b.detect(s, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	}
	for _, s := range []merge.SourceID{s1, s2, s0} {
		b.detect(s, merge.ItemAsset, "libcrypto", "f-crypto", merge.DetectionSummary{})
	}
	m := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	if len(m.Units) != 1 || !reflect.DeepEqual(m.Units[0].Latest, []merge.SourceID{s2}) || m.Units[0].Conflict {
		t.Fatalf("units %+v", m.Units)
	}
	ssl := item(t, m, "libssl")
	if ssl.State != merge.StateNotConfirmed || !reflect.DeepEqual(ssl.Why, []string{merge.WhyNotInLatest}) ||
		ssl.LastNs != day(10) || ssl.FirstNs != day(1) || len(ssl.Evidence) != 2 {
		t.Fatalf("libssl %+v", ssl)
	}
	if c := item(t, m, "libcrypto"); c.State != merge.StateDetected || c.LastNs != day(20) {
		t.Fatalf("libcrypto %+v", c)
	}
	rev := reversed(b.rows)
	if got := merge.Compute(&rev, merge.SingleKey(pkNow)); !reflect.DeepEqual(got, m) {
		t.Fatalf("the merge depends on the record order:\n%+v\n%+v", got, m)
	}
}

// IC-MG20 — **같은 시각 다른 해시는 충돌이고, 나노초 차이는 충돌이 아니다.** 충돌한 단위의 항목은 「확인 못 함」(같은 시각 결과
// 충돌)이고 두 결과의 검출이 모두 근거로 남는다. 어느 쪽으로도 미검출을 정하지 않는다.
func TestSameTimeConflictAndNanoseconds(t *testing.T) {
	var b book
	a := b.result("a", "web", "openssl-collector", day(5))
	c := b.result("c", "web", "openssl-collector", day(5))
	b.detect(a, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	b.detect(c, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	b.detect(c, merge.ItemAsset, "libz", "f-z", merge.DetectionSummary{})
	m := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	if u := m.Units[0]; !u.Conflict || len(u.Latest) != 2 {
		t.Fatalf("conflict expected: %+v", u)
	}
	for _, key := range []string{"libssl", "libz"} {
		if it := item(t, m, key); it.State != merge.StateNotConfirmed || !reflect.DeepEqual(it.Why, []string{merge.WhyLatestConflict}) {
			t.Fatalf("%s: %+v", key, it)
		}
	}
	if it := item(t, m, "libssl"); len(it.Evidence) != 2 {
		t.Fatalf("both results stay as evidence: %+v", it.Evidence)
	}

	var n book
	early := n.result("e", "web", "openssl-collector", day(5))
	late := n.result("l", "web", "openssl-collector", day(5)+1)
	n.detect(early, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	n.detect(late, merge.ItemAsset, "libz", "f-z", merge.DetectionSummary{})
	m = merge.Compute(&n.rows, merge.SingleKey(pkNow))
	if u := m.Units[0]; u.Conflict || !reflect.DeepEqual(u.Latest, []merge.SourceID{late}) {
		t.Fatalf("one nanosecond apart is not a conflict: %+v", u)
	}
	if it := item(t, m, "libssl"); it.State != merge.StateNotConfirmed {
		t.Fatalf("libssl %+v", it)
	}
}

// IC-MG21 — **시각이 없거나 현재 조건으로 처리하지 못한 최근 결과는 미검출을 만들지 않는다.** 시각 없는 결과는 최근 결과로 고르지
// 않아 그것만 있는 항목은 「확인 불가」다. 최근 결과를 현재 조건으로 처리한 기록이 없으면 「확인 못 함」(최근 결과 미처리)이고,
// 그 결과는 처리 못 한 결과 목록에 상태와 이유와 함께 나온다.
func TestNoTimeAndUnprocessedLatest(t *testing.T) {
	var b book
	x := b.result("x", "web", "cng-collector", 0)
	b.detect(x, merge.ItemAsset, "ncrypt", "f-cng", merge.DetectionSummary{})
	old := b.result("o", "web", "openssl-collector", day(1))
	b.detect(old, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	// 더 최근 결과는 현재 조건으로 재현하지 못한 흡수로만 들어와 있다.
	nw := merge.SourceID{HashRule: "r", Hash: "n"}
	b.rows.Results = append(b.rows.Results, merge.ResultRecord{Source: nw, NodeID: "web", UnitKey: "openssl-collector", CollectedAtNs: day(9)})
	b.rows.Absorptions = append(b.rows.Absorptions, merge.Absorption{Seq: 4, NodeID: "web", ProcessingKey: pkNow,
		Ruleset: normalize.RulesetVersion, Reason: merge.ReasonNoPolicy})
	b.rows.AbsorbedSources = append(b.rows.AbsorbedSources, merge.AbsorbedSource{Seq: 4, Source: nw})
	m := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	if it := item(t, m, "ncrypt"); it.State != merge.StateUnverifiable || it.LastNs != 0 {
		t.Fatalf("ncrypt %+v", it)
	}
	if it := item(t, m, "libssl"); it.State != merge.StateNotConfirmed || !reflect.DeepEqual(it.Why, []string{merge.WhyLatestUnprocess}) {
		t.Fatalf("libssl %+v", it)
	}
	if len(m.Unprocessed) != 1 || m.Unprocessed[0].Source != nw || m.Unprocessed[0].State != merge.Unreproduced ||
		!reflect.DeepEqual(m.Unprocessed[0].Reasons, []string{merge.ReasonNoPolicy}) {
		t.Fatalf("unprocessed %+v", m.Unprocessed)
	}
	// 다른 처리 조건의 검출은 쓰지 않는다: 그 조건으로는 항목이 하나도 없다.
	if other := merge.Compute(&b.rows, merge.SingleKey("pk-other")); len(other.Items) != 0 || len(other.Unprocessed) != 3 {
		t.Fatalf("another processing key: %d items, %d unprocessed", len(other.Items), len(other.Unprocessed))
	}
}

// IC-MG22 — **JVM은 배포본마다 단위이고, 배포본을 알 수 없는 실패는 노드 경고다.** 약한 배포본 키는 단위에 표시된다. 실패는 단위를
// 만들지 않고 어느 배포본에도 붙지 않는다. 이어 받은 결과의 근거는 원래 실행으로 보인다(새 실행의 확인으로 세지 않는다).
func TestJVMUnitsGapsAndCarriedRuns(t *testing.T) {
	var b book
	a := b.result("a", "app", "jvm-collector/systemd-unit/pay.service", day(10))
	w := b.result("w", "app", "jvm-collector/jar-name/pay.jar", day(10))
	b.rows.Results[1].UnitWeak = true
	b.rows.Results = append(b.rows.Results, merge.ResultRecord{Source: src("g"), NodeID: "app", UnitKey: "jvm-collector", IsGap: true,
		CollectedAtNs: day(25), MissingLayers: []string{"COLLECTION_LAYER_JVM_INTROSPECTION"}})
	b.detect(a, merge.ItemAsset, "app/jca/pay.service", "f-a", merge.DetectionSummary{})
	b.detect(w, merge.ItemAsset, "app/jca/pay.jar", "f-w", merge.DetectionSummary{})
	b.rows.RunSources = []merge.RunSource{
		{RunID: "run-2", Source: a, NodeID: "app", CarriedFromRun: "run-1", LinkedBy: "kim"},
		{RunID: "run-2", Source: w, NodeID: "app", LinkedBy: "kim"},
	}
	m := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	weak := map[string]bool{}
	for _, u := range m.Units {
		weak[u.UnitKey] = u.Weak
	}
	if !reflect.DeepEqual(weak, map[string]bool{"jvm-collector/systemd-unit/pay.service": false, "jvm-collector/jar-name/pay.jar": true}) {
		t.Fatalf("units %+v", m.Units)
	}
	if len(m.Gaps) != 1 || m.Gaps[0].CollectedAtNs != day(25) || m.Gaps[0].NodeID != "app" {
		t.Fatalf("gaps %+v", m.Gaps)
	}
	for _, it := range m.Items {
		if it.State != merge.StateDetected {
			t.Fatalf("a gap is not attached to any deployment: %+v", it)
		}
	}
	if r := item(t, m, "app/jca/pay.service").Evidence[0].Runs; len(r) != 1 || r[0].ObservedRun() != "run-1" {
		t.Fatalf("carried evidence: %+v", r)
	}
	if r := item(t, m, "app/jca/pay.jar").Evidence[0].Runs; len(r) != 1 || r[0].ObservedRun() != "run-2" {
		t.Fatalf("fresh evidence: %+v", r)
	}
}

// IC-MG23 — **근거를 합치는 규칙.** 통신은 횟수를 더하고 처음 · 마지막 시각을 넓히며 협상 그룹은 가장 늦은 근거의 것이다(빈 값이어도
// 그대로). 자산은
// 근거 식별(finding id)마다 가장 늦은 결과의 요약이 현재 값이고, 근거 식별이 다르면 각각 남는다.
func TestEvidenceIsCombined(t *testing.T) {
	var b book
	s1 := b.result("s1", "web", "network-collector", day(1))
	s2 := b.result("s2", "web", "network-collector", day(5))
	b.detect(s1, merge.ItemEdge, "web>db:5432", "", merge.DetectionSummary{Count: 3, FirstSeenNs: 100, LastSeenNs: 200, Group: "X25519"})
	b.detect(s2, merge.ItemEdge, "web>db:5432", "", merge.DetectionSummary{Count: 2, FirstSeenNs: 300, LastSeenNs: 400, Group: "X25519MLKEM768"})
	o1 := b.result("o1", "web", "openssl-collector", day(1))
	o2 := b.result("o2", "web", "openssl-collector", day(5))
	b.detect(o1, merge.ItemAsset, "libssl", "f-usr", merge.DetectionSummary{FindingID: "f-usr", Path: "/usr/lib/libssl.so.3", Fingerprint: "old"})
	b.detect(o2, merge.ItemAsset, "libssl", "f-usr", merge.DetectionSummary{FindingID: "f-usr", Path: "/usr/lib/libssl.so.3", Fingerprint: "new"})
	b.detect(o1, merge.ItemAsset, "libssl", "f-opt", merge.DetectionSummary{FindingID: "f-opt", Path: "/opt/libssl.so.3", Fingerprint: "opt"})
	m := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	e := item(t, m, "web>db:5432")
	if want := (merge.DetectionSummary{Count: 5, FirstSeenNs: 100, LastSeenNs: 400, Group: "X25519MLKEM768"}); e.Summary != want {
		t.Fatalf("edge summary %+v", e.Summary)
	}
	// 최신 근거에 협상 그룹이 없으면 요약의 그룹도 빈 값이다. 옛 근거의 X25519를 가져오지 않는다. 기록 순서를 뒤집어도 같다.
	s3 := b.result("s3", "web", "network-collector", day(9))
	b.detect(s3, merge.ItemEdge, "web>db:5432", "", merge.DetectionSummary{Count: 4, FirstSeenNs: 500, LastSeenNs: 600})
	for _, r := range []merge.Rows{b.rows, reversed(b.rows)} {
		if e := item(t, merge.Compute(&r, merge.SingleKey(pkNow)), "web>db:5432"); e.Summary != (merge.DetectionSummary{Count: 9, FirstSeenNs: 100, LastSeenNs: 600}) {
			t.Fatalf("the latest evidence has no group: %+v", e.Summary)
		}
	}
	a := item(t, m, "libssl")
	got := map[string]string{}
	for _, c := range a.Current {
		got[c.Detection.EvidenceID] = c.Detection.Summary.Fingerprint
	}
	if !reflect.DeepEqual(got, map[string]string{"f-usr": "new", "f-opt": "opt"}) || len(a.Evidence) != 3 {
		t.Fatalf("asset current %v, evidence %d", got, len(a.Evidence))
	}
}

// IC-MG24 — **제거는 제거 당시 근거 범위에만 걸린다(예시 3 · 8).** 범위 안의 근거만 있으면 빠지고, 늦게 적재한 옛 결과로는 다시
// 나타나지 않는다. 경계와 같은 시각의 다른 결과는 숨기지 않고 확인 필요로, 경계 뒤의 결과는 「제거 뒤 다시 나타남」으로 보인다.
// 취소하면 모든 근거와 함께 보이고, 다시 빼면 새 제거다. 제거 기록은 저장소에 쓰고 다시 읽은 것으로 계산한다.
func TestRemovalScope(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			s := k.open(t, uniqOrg("mg24"))
			const e = "web>db:5432"
			var b book
			for _, d := range []struct {
				h  string
				ns int64
			}{{"s1", day(1)}, {"s2", day(5)}} {
				b.detect(b.result(d.h, "web", "network-collector", d.ns), merge.ItemEdge, e, "", merge.DetectionSummary{Count: 1})
			}
			compute := func() *merge.Merged {
				r := b.rows
				r.Removals = rows(t, s).Removals
				return merge.Compute(&r, merge.SingleKey(pkNow))
			}
			rm, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, compute(), e), "kim", "retired"))
			if err != nil || rm.LatestNs != day(5) || len(rm.Scope) != 2 {
				t.Fatalf("removal %+v %v", rm, err)
			}
			if m := compute(); !removed(m, e) || len(m.Items) != 0 {
				t.Fatalf("removed item still shows: %+v", m.Items)
			}
			b.detect(b.result("s0", "web", "network-collector", day(0)+1), merge.ItemEdge, e, "", merge.DetectionSummary{Count: 1})
			if m := compute(); !removed(m, e) {
				t.Fatal("an old result loaded late brought the item back")
			}
			b.detect(b.result("s2b", "web", "network-collector", day(5)), merge.ItemEdge, e, "", merge.DetectionSummary{Count: 1})
			it := item(t, compute(), e)
			if len(it.Evidence) != 1 || it.Evidence[0].Removal != merge.MarkSameTime || it.Removal == nil || it.Removal.Latest != rm.Seq {
				t.Fatalf("same time as the boundary: %+v", it)
			}
			b.detect(b.result("s4", "web", "network-collector", day(25)), merge.ItemEdge, e, "", merge.DetectionSummary{Count: 1})
			it = item(t, compute(), e)
			if len(it.Evidence) != 2 || it.Evidence[0].Removal != merge.MarkReappeared || it.Evidence[1].Removal != merge.MarkSameTime {
				t.Fatalf("after the boundary: %+v", it.Evidence)
			}
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); err != nil {
				t.Fatal(err)
			}
			it = item(t, compute(), e)
			if it.Removal != nil || len(it.Evidence) != 5 || it.Summary.Count != 5 {
				t.Fatalf("cancelled: %+v", it)
			}
			again, err := s.AppendRemoval(ctx, merge.RemovalFor(it, "kim", "retired again"))
			if err != nil || again.LatestNs != day(25) {
				t.Fatalf("again %+v %v", again, err)
			}
			if m := compute(); !removed(m, e) || !reflect.DeepEqual(m.Removed[0].Removal.Seqs, []int64{again.Seq}) {
				t.Fatalf("a new removal: %+v", m.Removed)
			}
		})
	}
}

// IC-MG25 — **견줄 시각이 없으면 숨기지 않는다. 근거의 동일성은 처리 조건과 무관하다.** 제거 범위 밖의 시각 없는 결과, 시각 없는
// 범위의 제거 뒤 들어온 결과는 「시각 비교 불가」로 보인다. 다른 처리 조건에서 만든 제거도 같은 (원천 결과, finding)을 숨긴다.
func TestRemovalWithoutTimeAndAcrossProcessingKeys(t *testing.T) {
	var b book
	s1 := b.result("s1", "web", "openssl-collector", day(3))
	b.detect(s1, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	ref := merge.DetectionRef{Source: s1, ProcessingKey: "pk-then", Kind: merge.ItemAsset, ItemKey: "libssl", EvidenceID: "f-ssl"}
	b.rows.Removals = []merge.Removal{{Seq: 1, Action: merge.ActionRemove, Kind: merge.ItemAsset, ItemKey: "libssl", Scope: []merge.DetectionRef{ref},
		LatestNs: day(3), Operator: "kim"}}
	if m := merge.Compute(&b.rows, merge.SingleKey(pkNow)); !removed(m, "libssl") {
		t.Fatal("a removal made under another processing key should still cover the same evidence")
	}
	nt := b.result("nt", "web", "openssl-collector", 0)
	b.detect(nt, merge.ItemAsset, "libssl", "f-ssl", merge.DetectionSummary{})
	if it := item(t, merge.Compute(&b.rows, merge.SingleKey(pkNow)), "libssl"); len(it.Evidence) != 1 || it.Evidence[0].Removal != merge.MarkIncomparable {
		t.Fatalf("no time: %+v", it.Evidence)
	}

	var c book
	x := c.result("x", "web", "cng-collector", 0)
	c.detect(x, merge.ItemAsset, "ncrypt", "f-n", merge.DetectionSummary{})
	c.rows.Removals = []merge.Removal{{Seq: 1, Action: merge.ActionRemove, Kind: merge.ItemAsset, ItemKey: "ncrypt",
		Scope: []merge.DetectionRef{{Source: x}}, Operator: "kim"}}
	if m := merge.Compute(&c.rows, merge.SingleKey(pkNow)); !removed(m, "ncrypt") {
		t.Fatal("a source-only reference covers every finding of that result")
	}
	y := c.result("y", "web", "cng-collector", day(30))
	c.detect(y, merge.ItemAsset, "ncrypt", "f-n", merge.DetectionSummary{})
	if it := item(t, merge.Compute(&c.rows, merge.SingleKey(pkNow)), "ncrypt"); it.Evidence[0].Removal != merge.MarkIncomparable {
		t.Fatalf("a scope without time cannot hide anything new: %+v", it.Evidence)
	}
}

// IC-MG26 — **최신의 미검출 결과는 결과 기록으로 남아 최근 결과를 지킨다(예시 5).** 상류에 적재 · 흡수한 S1(libssl 검출)과 더 최근
// S2(libssl 없음)에서, S2가 최근 결과이고 libssl은 「확인 못 함」이다. 머지 계산은 흡수 기록만 쓰므로 상류가 S2를 정리해도 같다.
func TestLatestEmptyResultKeepsTheItemUnconfirmed(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg26")
			led := ledgerIn(t, o)
			s1 := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			s2 := opensslResult("web-01", 1700000900, "libcrypto")
			ingestUnder(t, led, "a", merge.Policy{}, s1)
			ingestUnder(t, led, "b", merge.Policy{}, s2)
			s := k.open(t, o)
			if _, err := (&merge.Absorber{Store: s, Ledger: led}).AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			m := merge.Compute(rows(t, s), merge.SingleKey(pkOf(merge.Policy{})))
			if len(m.Units) != 1 || !reflect.DeepEqual(m.Units[0].Latest, []merge.SourceID{idOf(s2)}) {
				t.Fatalf("units %+v", m.Units)
			}
			var ssl, crypto *merge.Item
			for i := range m.Items {
				switch c := m.Items[i].ItemKey; {
				case c == "web-01\x1fopenssl\x1flibssl":
					ssl = &m.Items[i]
				case c == "web-01\x1fopenssl\x1flibcrypto":
					crypto = &m.Items[i]
				}
			}
			if ssl == nil || crypto == nil {
				t.Fatalf("items %+v", m.Items)
			}
			if ssl.State != merge.StateNotConfirmed || ssl.LastNs != time.Unix(1700000100, 0).UnixNano() || crypto.State != merge.StateDetected {
				t.Fatalf("libssl %+v / libcrypto %+v", ssl, crypto)
			}
		})
	}
}

// IC-MG63 — **실행 출처가 있으면 JVM 배포본을 노드의 최근 실행으로 가리고, 없으면 참여 여부만 「확인 불가」다.** 최근 실행에 없는
// 배포본은 옛 결과의 검출을 그대로 두되 「확인 못 함」(최근 실행에 없음)이다. 실행 출처가 없는 외부 결과는 검출과 시각을 그대로 두고
// 최신 실행 참여 여부만 확인 불가로 표시한다. 최신 확인 시각은 마지막 검출 시각과 따로이고, 근거마다 흡수한 관측 번호와 수집기를 든다.
func TestLatestRunCheckedTimeAndEvidenceObservations(t *testing.T) {
	var b book
	jvm := func(h, node, unit string, ns int64) merge.SourceID {
		s := b.result(h, node, unit, ns)
		b.rows.Results[len(b.rows.Results)-1].Collector = "jvm-collector"
		return s
	}
	a1 := jvm("a1", "app", "jvm-collector/systemd-unit/pay.service", day(1))
	b1 := jvm("b1", "app", "jvm-collector/systemd-unit/batch.service", day(1))
	a2 := jvm("a2", "app", "jvm-collector/systemd-unit/pay.service", day(5))
	e := jvm("e", "ext", "jvm-collector/systemd-unit/pay.service", day(3))
	for _, x := range []struct {
		s   merge.SourceID
		key string
	}{{a1, "app/pay"}, {b1, "app/batch"}, {a2, "app/pay"}, {e, "ext/pay"}} {
		b.detect(x.s, merge.ItemAsset, x.key, "f-"+x.key, merge.DetectionSummary{})
	}
	b.rows.RunSources = []merge.RunSource{
		{RunID: "run-1", Source: a1, NodeID: "app", LinkedBy: "rec"},
		{RunID: "run-1", Source: b1, NodeID: "app", LinkedBy: "rec"},
		{RunID: "run-2", Source: a2, NodeID: "app", LinkedBy: "rec"},
	}
	o1 := b.result("o1", "web", "openssl-collector", day(1))
	b.result("o2", "web", "openssl-collector", day(5))
	b.detect(o1, merge.ItemAsset, "web/libssl", "f-ssl", merge.DetectionSummary{})
	b.rows.AbsorbedSources = []merge.AbsorbedSource{{Seq: 9, Source: o1}, {Seq: 7, Source: o1}}

	for _, r := range []merge.Rows{b.rows, reversed(b.rows)} {
		m := merge.Compute(&r, merge.SingleKey(pkNow))
		if it := item(t, m, "app/pay"); it.State != merge.StateDetected || it.RunUnverifiable || it.LastNs != day(5) {
			t.Fatalf("deployment in the latest run: %+v", it)
		}
		if it := item(t, m, "app/batch"); it.State != merge.StateNotConfirmed || !reflect.DeepEqual(it.Why, []string{merge.WhyNotInLatestRun}) ||
			it.LastNs != day(1) {
			t.Fatalf("deployment missing from the latest run: %+v", it)
		}
		if it := item(t, m, "ext/pay"); it.State != merge.StateDetected || !it.RunUnverifiable || it.LastNs != day(3) {
			t.Fatalf("external result without a run: %+v", it)
		}
		it := item(t, m, "web/libssl")
		if it.State != merge.StateNotConfirmed || it.LastNs != day(1) || it.CheckedNs != day(5) {
			t.Fatalf("checked time apart from the detection time: %+v", it)
		}
		if !reflect.DeepEqual(it.Collectors, []string{"openssl-collector"}) || !reflect.DeepEqual(it.Evidence[0].Observations, []int64{7, 9}) {
			t.Fatalf("collectors %v, observations %v", it.Collectors, it.Evidence[0].Observations)
		}
	}
}

// IC-MG66
func TestUnitStatesKeepAnExternalCBOMApart(t *testing.T) {
	var b book
	run1 := b.result("o1", "web", "openssl-collector", day(1))
	b.result("o2", "web", "openssl-collector", day(5))
	cbom := b.result("c1", "web", "cbom-import", day(3))
	b.detect(run1, merge.ItemAsset, "web/libssl", "f-run", merge.DetectionSummary{})
	b.detect(cbom, merge.ItemAsset, "web/libssl", "f-cbom", merge.DetectionSummary{})
	it := item(t, merge.Compute(&b.rows, merge.SingleKey(pkNow)), "web/libssl")
	want := []merge.UnitState{
		{NodeID: "web", UnitKey: "cbom-import", Collector: "cbom-import", State: merge.StateDetected, LastNs: day(3), CheckedNs: day(3)},
		{NodeID: "web", UnitKey: "openssl-collector", Collector: "openssl-collector", State: merge.StateNotConfirmed, Why: merge.WhyNotInLatest,
			LastNs: day(1), CheckedNs: day(5)},
	}
	if it.State != merge.StateDetected || !reflect.DeepEqual(it.Units, want) {
		t.Fatalf("units %+v", it.Units)
	}
}

// IC-MG69
func TestExternalCNGResultsFollowTheSameRules(t *testing.T) {
	var b book
	c1 := b.result("c1", "win", "cng-collector", day(1))
	c2 := b.result("c2", "win", "cng-collector", day(5))
	b.detect(c1, merge.ItemAsset, "win/cng/ncrypt", "f-n", merge.DetectionSummary{})
	b.detect(c1, merge.ItemAsset, "win/cng/bcrypt", "f-b", merge.DetectionSummary{})
	b.detect(c2, merge.ItemAsset, "win/cng/bcrypt", "f-b", merge.DetectionSummary{})
	m := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	if it := item(t, m, "win/cng/bcrypt"); it.State != merge.StateDetected || it.RunUnverifiable {
		t.Fatalf("bcrypt %+v", it)
	}
	if it := item(t, m, "win/cng/ncrypt"); it.State != merge.StateNotConfirmed || !reflect.DeepEqual(it.Why, []string{merge.WhyNotInLatest}) ||
		it.LastNs != day(1) {
		t.Fatalf("ncrypt %+v", it)
	}
}
