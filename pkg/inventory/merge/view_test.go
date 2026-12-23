// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// flakyHistory — 상류 조회 사이에 일이 끼는 원장. onSources는 ObservationSources를 부를 때마다 먼저 돈다.
type flakyHistory struct {
	upLedger
	onSources func(call int) (empty bool)
	calls     *int
}

func (f flakyHistory) ObservationSources(seq int64) ([]history.SourceResult, error) {
	*f.calls++
	if f.onSources != nil && f.onSources(*f.calls) {
		return nil, nil
	}
	return f.upLedger.ObservationSources(seq)
}

// failingHistory — 관측 목록 조회가 실패한다.
type failingHistory struct{ upLedger }

var errDown = errors.New("history is down")

func (failingHistory) Observations(string) ([]history.Observation, error) { return nil, errDown }

var pkNone = pkOf(merge.Policy{})

// twoResults — 노드 web-01에 S1(libcrypto, libssl)과 더 최근 S2(libcrypto)를 따로 적재한다.
func twoResults(t *testing.T, led upLedger) (merge.SourceID, merge.SourceID) {
	t.Helper()
	s1 := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
	s2 := opensslResult("web-01", 1700000900, "libcrypto")
	ingestUnder(t, led, "a", merge.Policy{}, s1)
	ingestUnder(t, led, "b", merge.Policy{}, s2)
	return idOf(s1), idOf(s2)
}

func absorbAll(t *testing.T, s merge.Store, led merge.Ledger) {
	t.Helper()
	if _, err := (&merge.Absorber{Store: s, Ledger: led}).AbsorbNode(ctx, "web-01"); err != nil {
		t.Fatal(err)
	}
}

func build(t *testing.T, s merge.Store, h merge.History) *merge.View {
	t.Helper()
	v, err := merge.Build(ctx, s, h, []string{"web-01"}, merge.SingleKey(pkNone))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func prune(t *testing.T, led upLedger) {
	t.Helper()
	if _, err := led.Prune(history.Policy{KeepLast: 1}, true); err != nil {
		t.Fatal(err)
	}
}

const libssl = "web-01\x1fopenssl\x1flibssl"

// open — 한 쌍을 같은 조직으로 연다.
func (p pair) open(t *testing.T, prefix string) (upLedger, merge.Store) {
	o := uniqOrg(prefix)
	return p.ledger(t, o), p.store(t, o)
}

// IC-MG27 — **조회 중 정리되면 그 읽기를 버리고 다시 읽는다(예시 4).** 출처가 있어야 하는 관측의 출처가 비어 오면 처음부터
// 다시 읽고, 맞는 읽기로 미반영을 확인한다. 실제로 정리가 껴도 버전은 그대로이고(쓴 관측은 흡수 기록으로 센다), 흡수한 기록의
// 항목은 남는다. 세 번 모두 맞지 않으면 확인 결과가 「조회하는 동안 이력이 바뀜」이고, 조회 자체의 실패는 「조회 실패」이며 다시
// 시도하지 않는다. 어느 쪽이든 머지는 기록 저장소만으로 만들어 돌려주고 이력은 쓰지 않는다(이슈 #9).
// 상류 원장은 메모리와 실제 Postgres 둘 다로 돈다.
func TestUpstreamReadIsConsistent(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg27")
			twoResults(t, led)
			absorbAll(t, s, led)
			stable := build(t, s, led)
			if stable.Attempts != 1 || len(stable.Upstream[0].Observations) != 2 || len(stable.Upstream[0].Unabsorbed) != 0 {
				t.Fatalf("a normal read: attempts %d, %+v", stable.Attempts, stable.Upstream[0])
			}

			calls := 0
			once := flakyHistory{upLedger: led, calls: &calls, onSources: func(c int) bool { return c == 1 }}
			if v := build(t, s, once); v.Attempts != 2 || v.Version != stable.Version {
				t.Fatalf("one bad read: attempts %d, version %s vs %s", v.Attempts, v.Version, stable.Version)
			}

			calls = 0
			always := flakyHistory{upLedger: led, calls: &calls, onSources: func(int) bool { return true }}
			v := build(t, s, always)
			if err := v.Check.Err; !errors.Is(err, merge.ErrHistoryChanged) || calls != merge.ReadAttempts || v.Version != stable.Version {
				t.Fatalf("always changing: %v after %d reads", err, calls)
			}
			historyUnused(t, v)
			v = build(t, s, failingHistory{led})
			if err := v.Check.Err; !errors.Is(err, merge.ErrQueryFailed) || errors.Is(err, merge.ErrHistoryChanged) || v.Version != stable.Version {
				t.Fatalf("a failed query: %v", err)
			}
			historyUnused(t, v)

			calls = 0
			pruning := flakyHistory{upLedger: led, calls: &calls, onSources: func(c int) bool {
				if c == 1 {
					prune(t, led)
				}
				return false
			}}
			v = build(t, s, pruning)
			if v.Attempts != 2 || v.Version != stable.Version || len(v.Upstream[0].Observations) != 1 {
				t.Fatalf("pruned while reading: attempts %d, %d observations", v.Attempts, len(v.Upstream[0].Observations))
			}
			if it := item(t, v.Merged, libssl); it.State != merge.StateNotConfirmed {
				t.Fatalf("libssl after the prune: %+v", it)
			}
		})
	}
}

// IC-MG28 — **출처 없는 옛 관측은 흡수 때 스냅샷 기록을 남기고, 상류가 정리해도 그 항목은 머지에 남는다(예시 6).** 옛 관측은
// 상류의 옛 적재 경로(출처 없이 스냅샷만 적재)로 실제로 만든다. 출처가 비어 오는 것이 정상이므로 첫 읽기로 끝난다. 흡수하기
// 전에는 「흡수하지 않은 관측」일 뿐 항목이 없다. 흡수하면 항목은 「확인 불가」(옛 관측)로 들어가고, 근거는 스냅샷 지문으로
// 식별된다. 상류가 그 관측과 스냅샷을 정리해도 항목과 근거는 그대로이고, 스냅샷 원문은 기록 저장소에 보존되어 「원문 조회
// 불가」도 붙지 않으며(이슈 #9), 제거할 수 있다.
// 상류의 메모리 원장은 출처 없는 적재를 관측 목록에 넣지 않으므로(횟수만 센다), 이 시험은 실제 Postgres 상류로만 돈다.
func TestLegacyObservationsSurvivePruning(t *testing.T) {
	for _, p := range pairs()[1:] {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg28")
			appendLegacy(t, led, opensslResult("web-01", 1700000100, "libssl"))
			seq := lastSeq(t, led, "web-01")
			v := build(t, s, led)
			if v.Attempts != 1 || !reflect.DeepEqual(v.Upstream[0].Legacy, []int64{seq}) || !reflect.DeepEqual(v.Upstream[0].Unabsorbed, []int64{seq}) ||
				len(v.Merged.Items) != 0 {
				t.Fatalf("before absorbing: attempts %d, %+v, items %+v", v.Attempts, v.Upstream[0], v.Merged.Items)
			}

			absorbAll(t, s, led)
			before := item(t, build(t, s, led).Merged, libssl)
			if before.State != merge.StateUnverifiable || !reflect.DeepEqual(before.Why, []string{merge.WhyLegacy}) || before.LastNs != 0 ||
				before.Evidence[0].LegacySeq != seq || before.Evidence[0].Detection.Source.HashRule != merge.LegacyHashRuleV2 { // 상류 v0.29.0이 v2를 저장했다(v0.41.0)
				t.Fatalf("legacy item %+v", before)
			}

			ingestUnder(t, led, "new", merge.Policy{}, opensslResult("web-01", 1700000900, "libcrypto"))
			prune(t, led)
			v = build(t, s, led)
			if len(v.Upstream[0].Legacy) != 0 || v.Upstream[0].PrunedBeforeAbsorb {
				t.Fatalf("the legacy observation should be pruned after it was absorbed: %+v", v.Upstream[0])
			}
			after := item(t, v.Merged, libssl)
			if after.State != merge.StateUnverifiable || !reflect.DeepEqual(after.Evidence, before.Evidence) {
				t.Fatalf("the legacy item changed after the prune:\n%+v\n%+v", before, after)
			}
			if len(v.Unavailable) != 0 {
				t.Fatalf("the preserved snapshot is shown unavailable: %v", v.Unavailable)
			}
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(after, "kim", "retired")); err != nil {
				t.Fatal(err)
			}
			if v := build(t, s, led); !removed(v.Merged, libssl) {
				t.Fatal("a pruned legacy item can still be removed by its snapshot digest")
			}
		})
	}
}

// IC-MG29 — **상류가 정리해도 흡수한 기록으로 머지가 남고, 흡수 전에 정리된 관측은 알린다(예시 1 · 5).** 흡수 뒤 S1을 정리하면
// libssl은 「확인 못 함」으로 남고 S1의 원문은 기록 저장소에 보존되어 있다(이슈 #9). 최근 결과는 여전히 S2다. 흡수하기 전에 정리하면 libssl은 없고,
// 그 노드에 「흡수하기 전에 정리된 관측이 있을 수 있음」이 붙는다(정리 뒤에 흡수해도 마찬가지다).
func TestPrunedHistory(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg29")
			_, s2 := twoResults(t, led)
			absorbAll(t, s, led)
			prune(t, led)
			v := build(t, s, led)
			if it := item(t, v.Merged, libssl); it.State != merge.StateNotConfirmed {
				t.Fatalf("libssl %+v", it)
			}
			if len(v.Unavailable) != 0 || v.Upstream[0].PrunedBeforeAbsorb ||
				!reflect.DeepEqual(v.Merged.Units[0].Latest, []merge.SourceID{s2}) {
				t.Fatalf("after absorbing: unavailable %v, node %+v, units %+v", v.Unavailable, v.Upstream[0], v.Merged.Units)
			}

			led2, late := p.open(t, "mg29-late")
			twoResults(t, led2)
			prune(t, led2)
			absorbAll(t, late, led2)
			v = build(t, late, led2)
			if !v.Upstream[0].PrunedBeforeAbsorb || len(v.Unavailable) != 0 {
				t.Fatalf("pruned before absorbing: %+v, unavailable %v", v.Upstream[0], v.Unavailable)
			}
			for _, it := range v.Merged.Items {
				if it.ItemKey == libssl {
					t.Fatal("libssl was never absorbed and should not be in the merge")
				}
			}
		})
	}
}

// IC-MG30 — **머지 버전은 입력 일곱 각각에 따라 바뀌고, 같은 입력이면 같다.** 대상 노드, 처리 조건, 새 결과의 흡수(최근 결과 ·
// 쓴 관측 · 기록), 제거와 그 취소가 버전을 바꾼다. 상류 정리는 바꾸지 않는다(쓴 관측은 흡수 기록으로 센다, 이슈 #9). 같은 상태를 두 번 읽으면 같은 버전이고, 조직이 다르면
// 같은 내용이어도 다르다. 적재만 하고 흡수하지 않은 관측은 머지에 쓰이지 않으므로 버전을 바꾸지 않는다.
func TestMergeVersion(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg30")
			ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libcrypto", "libssl"))
			absorbAll(t, s, led)
			seen := map[string]string{}
			note := func(name string, v *merge.View) {
				t.Helper()
				for prev, ver := range seen {
					if ver == v.Version {
						t.Fatalf("%s has the same version as %s", name, prev)
					}
				}
				seen[name] = v.Version
			}
			base := build(t, s, led)
			if again := build(t, s, led); again.Version != base.Version {
				t.Fatal("the same state gave two versions")
			}
			note("base", base)
			wide, err := merge.Build(ctx, s, led, []string{"web-01", "db-01"}, merge.SingleKey(pkNone))
			if err != nil {
				t.Fatal(err)
			}
			note("another node range", wide)
			other, err := merge.Build(ctx, s, led, []string{"web-01"}, merge.SingleKey("pk-other"))
			if err != nil {
				t.Fatal(err)
			}
			note("another processing key", other)

			led2, s2 := p.open(t, "mg30-twin")
			ingestUnder(t, led2, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libcrypto", "libssl"))
			absorbAll(t, s2, led2)
			note("another organization", build(t, s2, led2))

			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-01", 1700000900, "libcrypto"))
			// 흡수하지 않은 관측은 머지에 쓰이지 않으므로 버전을 바꾸지 않는다(노드의 「흡수하지 않은 관측」으로 보인다).
			if v := build(t, s, led); v.Version != base.Version || len(v.Upstream[0].Unabsorbed) != 1 {
				t.Fatalf("an unabsorbed observation: %+v", v.Upstream[0])
			}
			absorbAll(t, s, led)
			note("the new result absorbed", build(t, s, led))
			absorbed := build(t, s, led)
			prune(t, led)
			pruned := build(t, s, led)
			// 쓴 관측은 흡수 기록으로 센다(이슈 #9): 상류가 정리해도 머지가 쓴 것은 같으므로 버전은 그대로다.
			if pruned.Version != absorbed.Version {
				t.Fatal("pruning the history changed the version")
			}
			rm, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, pruned.Merged, libssl), "kim", "retired"))
			if err != nil {
				t.Fatal(err)
			}
			note("a removal", build(t, s, led))
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); err != nil {
				t.Fatal(err)
			}
			note("its cancellation", build(t, s, led))
		})
	}
}

// IC-MG31 — **현재 조건으로 흡수한 관측이 없는 결과는 상류를 정상 조회한 뒤에만 「적재된 관측 없음」이다.** 상류에 현재 조건의
// 관측이 있으면 「흡수하지 않은 관측 있음」이고, 정상 조회로 그 조건의 관측이 없음을 확인하면 「현재 조건으로 적재된 관측 없음」이다.
// 조건은 규칙 판이다(이슈 #15): 앞 규칙 판으로 적재한 관측만 흡수했고, 지금 판으로 적재한 관측은 흡수하지 않은 채로 둔다. 정책을 바꾸어도
// 이 상태는 같다.
func TestNotAbsorbedVersusNotLoaded(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg31")
			res := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			ingestRuleset(t, led, "a", oldRuleset, merge.Policy{}, res)
			absorbAll(t, s, led)
			polB := policyFile(t, ruleSSL)
			check := func(want merge.UpstreamState) {
				t.Helper()
				for _, pol := range []merge.Policy{{}, polB} {
					v, err := merge.Build(ctx, s, led, []string{"web-01"}, merge.CurrentKeys(pol.Policy))
					if err != nil {
						t.Fatal(err)
					}
					if u := v.Merged.Unprocessed; len(u) != 1 || u[0].Source != idOf(res) || u[0].State != merge.NotAbsorbed || u[0].Upstream != want {
						t.Fatalf("want %s: %+v", want, u)
					}
				}
			}
			check(merge.UpstreamNotLoaded)
			ingestUnder(t, led, "b", polB, res) // 지금 규칙 판의 관측: 흡수하지 않는다
			check(merge.UpstreamUnabsorbed)
			if u := merge.Compute(rows(t, s), merge.CurrentKeys(polB.Policy)).Unprocessed; u[0].Upstream != "" {
				t.Fatalf("Compute alone does not claim anything about upstream: %+v", u)
			}
		})
	}
}

// IC-MG68 — 지금 머지의 항목 조회와 제거 기록의 대상 관측. 대상 관측은 제거할 때 범위에 고정한 번호이고, 제거 뒤 같은 결과를
// 다른 정책으로 다시 처리 · 흡수해도 늘지 않는다(그 관측은 관련 관측으로만 보인다). 고정이 없는 옛 제거 기록은 대상 관측을 모른다고
// 알린다.
func TestLookupShowsPreservedEvidenceAndRemovalObservations(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg68")
			old := opensslResult("web-01", 1700000100, "libssl")
			ingestUnder(t, led, "a", merge.Policy{}, old)
			seq := lastSeq(t, led, "web-01")
			absorbAll(t, s, led)
			it := item(t, build(t, s, led).Merged, libssl)
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(it, "kim", "retired")); err != nil {
				t.Fatal(err)
			}
			// 제거 뒤 같은 결과를 다른 정책으로 다시 처리하고 흡수한다: 그 관측도 같은 원천 결과를 담는다.
			pol := policyFile(t, ruleGnu)
			ingestUnder(t, led, "p", pol, old)
			reseq := lastSeq(t, led, "web-01")
			if _, err := (&merge.Absorber{Store: s, Ledger: led, Policies: []merge.Policy{pol}}).AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}

			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-01", 1700000900, "libcrypto"))
			prune(t, led)
			v := build(t, s, led)
			got, ok := v.Lookup(merge.ItemAsset, libssl)
			if !ok || !got.Removed || len(got.Unavailable) != 0 {
				t.Fatalf("removed item after the prune: %+v", got)
			}
			if len(got.Removals) != 1 || !reflect.DeepEqual(got.Removals[0].Observations, []int64{seq}) || got.Removals[0].Unpinned ||
				!reflect.DeepEqual(got.Removals[0].Related, []int64{seq, reseq}) ||
				len(got.Removals[0].Unavailable) != 0 || got.Removals[0].Operator != "kim" {
				t.Fatalf("removal %+v", got.Removals)
			}
			if len(got.Item.Evidence) != 1 || got.Item.Evidence[0].Detection.Source != idOf(old) {
				t.Fatalf("the evidence is kept after the prune: %+v", got.Item.Evidence)
			}
			if _, ok := v.Lookup(merge.ItemAsset, "web-01\x1fopenssl\x1fnone"); ok {
				t.Fatal("an unknown item was found")
			}

			// 대상 관측을 고정하지 않은 옛 제거 기록(v0.36.0 전의 범위).
			legacy := merge.RemovalFor(got.Item, "lee", "old record")
			for i := range legacy.Scope {
				legacy.Scope[i].Observations = nil
			}
			if _, err := s.AppendRemoval(ctx, legacy); err != nil {
				t.Fatal(err)
			}
			got, _ = build(t, s, led).Lookup(merge.ItemAsset, libssl)
			if len(got.Removals) != 2 || !got.Removals[1].Unpinned || got.Removals[1].Observations != nil || len(got.Removals[1].Related) == 0 {
				t.Fatalf("an unpinned removal: %+v", got.Removals)
			}
		})
	}
}

// IC-MG70 — **실행 출처만 이어도 JVM 배포본의 상태가 바뀌면 머지 버전이 바뀌고, 그 전에 연 세션은 확정하지 못한다.** 같은 실행의 두
// 배포본(pay · batch) 뒤 다음 실행에 pay만 있다. 출처를 잇기 전 batch 단위는 검출(참여 확인 불가)이고, 이은 뒤에는 「최근 실행에서
// 확인 못 함」이다. 흡수 · 제거 · 상류는 그대로다.
func TestRunSourcesChangeTheMergeVersion(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg70")
			pay1 := jvmResult("web-01", 1700000100, "systemd-unit", "pay.service")
			batch1 := jvmResult("web-01", 1700000110, "systemd-unit", "batch.service")
			pay2 := jvmResult("web-01", 1700000900, "systemd-unit", "pay.service")
			ingestUnder(t, led, "a", merge.Policy{}, pay1, batch1)
			ingestUnder(t, led, "b", merge.Policy{}, pay2)
			absorbAll(t, s, led)
			batchOf := func(v *merge.View) merge.UnitState {
				t.Helper()
				for _, it := range v.Merged.Items {
					for _, u := range it.Units {
						if u.UnitKey == "jvm-collector/systemd-unit/batch.service" {
							return u
						}
					}
				}
				t.Fatal("no batch unit")
				return merge.UnitState{}
			}
			before := build(t, s, led)
			if it := batchOf(before); it.State != merge.StateDetected || !it.RunUnverifiable {
				t.Fatalf("before linking: %+v", it)
			}
			if _, err := s.LinkRunSources(ctx, []merge.RunSource{
				{RunID: "run-1", Source: idOf(pay1), NodeID: "web-01", LinkedBy: "test"},
				{RunID: "run-1", Source: idOf(batch1), NodeID: "web-01", LinkedBy: "test"},
				{RunID: "run-2", Source: idOf(pay2), NodeID: "web-01", LinkedBy: "test"},
			}); err != nil {
				t.Fatal(err)
			}
			after := build(t, s, led)
			if it := batchOf(after); it.State != merge.StateNotConfirmed || it.Why != merge.WhyNotInLatestRun {
				t.Fatalf("after linking: %+v", it)
			}
			if after.Version == before.Version {
				t.Fatal("linking run sources did not change the merge version")
			}
			ref := func(v *merge.View) *review.MergeRef {
				return &review.MergeRef{Version: v.Version, DeclarationDigest: "d", ProcessingKey: v.ProcessingKey, Nodes: v.Nodes,
					BasisRule: review.BasisRuleMergeV1}
			}
			if err := review.CheckMerge(review.Session{Merge: ref(before)}, ref(after), 0, 0); !errors.Is(err, review.ErrMergeStale) {
				t.Fatalf("a session opened before the link was not sent to rereview: %v", err)
			}
			if again := build(t, s, led); again.Version != after.Version {
				t.Fatal("the same state gave two versions")
			}
		})
	}
}

// IC-MG71 — **확정한 판정의 근거는 확정 때 세션이 고정한 보존 기록(원천 결과 · 처리 조건 · 관측 번호)으로만 찾는다.** 그 뒤 같은
// finding id와 내용 지문을 낸 새 결과를 흡수하고, 같은 결과를 다른 정책으로 다시 처리하고, 상류를 보존 정리해도 근거 집합 · 관측 번호
// · 수집 시각은 확정 때와 같고, 원문은 기록 저장소에 보존되어 있어 조회할 수 있다(이슈 #9). 고정하지 않은 근거(옛 세션)는 찾지 않고 그렇다고 알린다. 내용 지문이
// 다르면 기록을 돌려주지 않는다.
func TestJudgedEvidenceKeepsItsIdentityAfterTheMergeMoves(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg71")
			old := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			ingestUnder(t, led, "a", merge.Policy{}, old)
			absorbAll(t, s, led)
			v1 := build(t, s, led)
			ev := item(t, v1.Merged, libssl).Evidence
			if len(ev) != 1 {
				t.Fatalf("evidence at finalization: %+v", ev)
			}
			e := ev[0]
			d := e.Detection
			// 확정한 세션 파일이 든 근거 그대로(report가 머지 근거를 세션 항목으로 옮기는 칸).
			src := review.EvidenceSource{FindingID: d.Summary.FindingID, Fingerprint: d.Summary.Fingerprint, SourceNodeID: d.NodeID,
				Result: d.Source.String(), ProcessingKey: d.ProcessingKey, Observations: e.Observations}
			refs := review.JudgedRefs(review.Item{Sources: []review.EvidenceSource{src}})
			at := v1.Judged(refs)
			if len(at) != 1 || len(at[0].Records) != 1 || at[0].Records[0].Unavailable || at[0].Records[0].Detection.Summary != d.Summary {
				t.Fatalf("at finalization: %+v", at)
			}
			then := at[0].Records[0]

			// 같은 결과의 다른 정책 재처리, 같은 내용의 새 결과(수집 시각만 다르다), 보존 정리. 같은 내용의 결과는 상류에서 스냅샷을
			// 함께 쓰므로, 내용이 다른 결과를 마지막에 두어 그 앞의 관측이 실제로 정리되게 한다.
			pol := policyFile(t, ruleGnu)
			ingestUnder(t, led, "p", pol, old)
			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-01", 1700000900, "libcrypto", "libssl"))
			ingestUnder(t, led, "c", merge.Policy{}, opensslResult("web-01", 1700001000, "libcrypto"))
			if _, err := (&merge.Absorber{Store: s, Ledger: led, Policies: []merge.Policy{pol}}).AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			prune(t, led)
			later := build(t, s, led)
			same := 0
			for _, x := range rows(t, s).Detections {
				if x.Summary.FindingID == d.Summary.FindingID && x.Summary.Fingerprint == d.Summary.Fingerprint {
					same++
				}
			}
			if same < 2 {
				t.Fatalf("the test needs other records with the same finding and fingerprint, found %d", same)
			}
			now := later.Judged(refs)
			if len(now) != 1 || len(now[0].Records) != 1 || now[0].Unpinned || now[0].Mismatch {
				t.Fatalf("after the merge moved: %+v", now)
			}
			r := now[0].Records[0]
			if !reflect.DeepEqual(r.Detection, then.Detection) || !reflect.DeepEqual(r.Observations, then.Observations) || r.CollectedAtNs != then.CollectedAtNs ||
				r.Detection.Source != idOf(old) || r.Detection.ProcessingKey != d.ProcessingKey {
				t.Fatalf("the evidence set changed: then %+v, now %+v", then, r)
			}
			if r.Unavailable {
				t.Fatal("the preserved source result is shown as unavailable")
			}

			unpinned := review.JudgedRefs(review.Item{Sources: []review.EvidenceSource{{FindingID: src.FindingID, Fingerprint: src.Fingerprint,
				SourceNodeID: src.SourceNodeID}}})
			if u := later.Judged(unpinned); !u[0].Unpinned || len(u[0].Records) != 0 {
				t.Fatalf("an unpinned reference: %+v", u)
			}
			tampered := refs
			tampered[0].Fingerprint = "other"
			if m := later.Judged(tampered); !m[0].Mismatch || len(m[0].Records) != 0 {
				t.Fatalf("a different fingerprint: %+v", m)
			}
		})
	}
}

// IC-MG73 — **저장한 제거 기록의 대상 관측은 바깥에서 바꿀 수 없다.** 저장할 때 넘긴 입력, AppendRemoval이 돌려준 값, Rows가
// 돌려준 행의 대상 관측 번호를 바꿔도 다시 읽은 기록은 그대로다. 메모리와 Postgres가 같다.
func TestPinnedRemovalObservationsCannotBeChangedFromOutside(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg73")
			ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
			absorbAll(t, s, led)
			in := merge.RemovalFor(item(t, build(t, s, led).Merged, libssl), "kim", "retired")
			want := slices.Clone(in.Scope[0].Observations)
			if len(want) == 0 {
				t.Fatal("the removal pinned no observations")
			}
			out, err := s.AppendRemoval(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			stored := func(what string) {
				t.Helper()
				rs := rows(t, s)
				if len(rs.Removals) != 1 || !reflect.DeepEqual(rs.Removals[0].Scope[0].Observations, want) {
					t.Fatalf("after changing %s the stored targets are %v, want %v", what, rs.Removals[0].Scope[0].Observations, want)
				}
			}
			in.Scope[0].Observations[0] = -1
			stored("the input")
			out.Scope[0].Observations[0] = -2
			stored("the returned removal")
			rs := rows(t, s)
			rs.Removals[0].Scope[0].Observations[0] = -3
			stored("the rows read")
		})
	}
}
