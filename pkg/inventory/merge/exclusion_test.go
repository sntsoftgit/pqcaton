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

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"google.golang.org/protobuf/proto"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

type result = *discoveryv1.CollectionResult

func layers(r result, covered, missing []commonv1.CollectionLayer) result {
	r = proto.Clone(r).(result)
	r.Completeness = &commonv1.Completeness{LayersCovered: covered, LayersMissing: missing}
	return r
}

func noCompleteness(r result) result {
	r = proto.Clone(r).(result)
	r.Completeness = nil
	return r
}

func noTime(r result) result {
	r = proto.Clone(r).(result)
	r.Envelope.CollectedAt = nil
	return r
}

func with(r result, f func(result)) result {
	r = proto.Clone(r).(result)
	f(r)
	return r
}

// excludable — 다른 규칙 판으로 적재해 처리할 수 없는 관측을 만들고 번호를 돌려준다.
func excludable(t *testing.T, led upLedger, prefix string, rs ...result) int64 {
	t.Helper()
	ingestRuleset(t, led, prefix, oldRuleset, merge.Policy{}, rs...)
	return lastSeq(t, led, "web-01")
}

func absorbResult(t *testing.T, led upLedger, s merge.Store, prefix string, rs ...result) int64 {
	t.Helper()
	ingestUnder(t, led, prefix, merge.Policy{}, rs...)
	seq := lastSeq(t, led, "web-01")
	mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, seq)
	return seq
}

func mustPreview(t *testing.T, e *merge.Excluder, seq int64) merge.AbsorbExclusion {
	t.Helper()
	x, err := e.Preview(ctx, seq)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func mustExclude(t *testing.T, e *merge.Excluder, seq int64) merge.AbsorbExclusion {
	t.Helper()
	x, err := e.Exclude(ctx, seq, mustPreview(t, e, seq).Fingerprint, "보안팀", "정책 파일이 없다")
	if err != nil {
		t.Fatal(err)
	}
	return x
}

var (
	lProc = commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS
	lArt  = commonv1.CollectionLayer_COLLECTION_LAYER_ARTIFACT
	lNet  = commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK
	lJVM  = commonv1.CollectionLayer_COLLECTION_LAYER_JVM_INTROSPECTION
)

type ls = []commonv1.CollectionLayer

// IC-MG78 — **제외할 결과를 대신하는 결과의 조건(이슈 #7).** 흡수한 결과 하나가 노드 · 단위가 같고, 현재 조건으로 처리됐고, 시각이
// 엄격히 더 늦고, 그 시각에 충돌이 없고, 지켜야 할 계층을 모두 덮으면서 빠진 계층에 적지 않아야 한다. 그래도 일부에 접근하지
// 못했는지는 알 수 없으므로 감수할 범위에 둔다. 적재한 차례나 관측 번호로는 정하지 않는다. 잃는 근거가 없다는 판단은 자산 · 통신 ·
// 원시 포집이 모두 없을 때만 한다.
func TestStandInJudgment(t *testing.T) {
	ssl := func(sec int64, libs ...string) result { return opensslResult("web-01", sec, libs...) }
	net := func(sec int64) result { return netResult("web-01", sec, "10.0.0.2", 5432) }
	jvm := func(sec int64, kind string) result { return jvmResult("web-01", sec, kind, "shop") }
	failedSSL := func(sec int64) result { return layers(ssl(sec), nil, ls{lProc}) }
	failedNet := func(sec int64) result {
		return layers(with(net(sec), func(r result) { r.ObservedEdges = nil }), nil, ls{lNet})
	}
	raw := func(r result) result { return with(r, func(r result) { r.RawCapture = []byte("pcap") }) }
	bareNet := func(sec int64) result { return with(failedNet(sec), func(r result) {}) }

	for _, c := range []struct {
		name  string
		old   result
		later []result // 따로 적재해 흡수한다
		state merge.StandIn
		why   string
		by    int // 대신하는 later의 자리(-1이면 없음)
	}{
		{"더 늦은 결과", ssl(100, "libcrypto"), []result{ssl(200, "libssl")}, merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"같은 원천 결과", ssl(100, "libcrypto"), []result{ssl(100, "libcrypto")}, merge.StandInSame, "", 0},
		{"흡수한 것이 없음", ssl(100, "libcrypto"), nil, merge.StandInNone, merge.StandWhyNoLater, -1},
		{"나중에 적재한 옛 결과", ssl(200, "libcrypto"), []result{ssl(100, "libcrypto", "libssl")}, merge.StandInNone, merge.StandWhyNoLater, -1},
		{"같은 시각", ssl(200, "libcrypto"), []result{ssl(200, "libssl")}, merge.StandInNone, merge.StandWhySameTime, -1},
		{"제외할 결과에 시각 없음", noTime(ssl(100, "libcrypto")), []result{ssl(200, "libssl")}, merge.StandInNone, merge.StandWhyNoCollectedAt, -1},
		{"흡수한 결과에 시각 없음", ssl(100, "libcrypto"), []result{noTime(ssl(200, "libssl"))}, merge.StandInNone, merge.StandWhyNoCollectedAt, -1},
		{"같은 시각 충돌", ssl(100, "libcrypto"), []result{ssl(200, "libcrypto"), ssl(200, "libssl")}, merge.StandInNone, merge.StandWhyTimeConflict, -1},
		{"충돌 앞에 충돌 없는 결과", ssl(100, "libcrypto"), []result{ssl(150, "libcrypto"), ssl(200, "libcrypto"), ssl(200, "libssl")},
			merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"수집기가 준 관측", net(100), []result{ssl(200, "libcrypto")}, merge.StandInNone, merge.StandWhyNoLater, -1},
		{"더 늦은 OpenSSL 실패", ssl(100, "libcrypto"), []result{failedSSL(200)}, merge.StandInNone, merge.StandWhyLayerNotCovered, -1},
		{"더 늦은 네트워크 실패", net(100), []result{failedNet(200)}, merge.StandInNone, merge.StandWhyLayerNotCovered, -1},
		{"계층이 준 결과", layers(ssl(100, "libcrypto"), ls{lProc, lArt}, nil), []result{ssl(200, "libcrypto")},
			merge.StandInNone, merge.StandWhyLayerNotCovered, -1},
		{"ARTIFACT가 늘 빠지는 정상 OpenSSL", layers(ssl(100, "libcrypto"), ls{lProc}, ls{lArt}),
			[]result{layers(ssl(200, "libcrypto"), ls{lProc}, ls{lArt})}, merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"덮은 계층과 빠진 계층에 함께 적힌 부분 수집", jvm(100, "systemd"), []result{layers(jvm(200, "systemd"), ls{lJVM}, ls{lJVM})},
			merge.StandInNone, merge.StandWhyLayerMissing, -1},
		{"정적으로만 읽은 JVM", layers(jvm(100, "systemd"), nil, ls{lJVM}), []result{jvm(200, "systemd")},
			merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"정적으로만 읽은 JVM뿐", layers(jvm(100, "systemd"), nil, ls{lJVM}), []result{layers(jvm(200, "systemd"), nil, ls{lJVM})},
			merge.StandInNone, merge.StandWhyLayerNotCovered, -1},
		{"없어진 배포본", jvm(100, "systemd"), []result{jvmResult("web-01", 200, "systemd", "other")}, merge.StandInNone, merge.StandWhyNoLater, -1},
		{"약한 배포본 키", jvm(100, "jar-name"), []result{jvm(200, "jar-name")}, merge.StandInNone, merge.StandWhyWeakUnit, -1},
		{"봤는데 없었다는 관측", ssl(100), []result{ssl(200, "libcrypto")}, merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"실패한 결과", failedSSL(100), nil, merge.StandInNotNeeded, "", -1},
		{"실패한 JVM 결과", gapResult("web-01", 100), nil, merge.StandInNotNeeded, "", -1},
		{"완전성 기록이 없는 CBOM", noCompleteness(ssl(100, "libcrypto")), []result{ssl(200, "libcrypto")},
			merge.StandInNone, merge.StandWhyCompletenessNone, -1},
		{"통신만 있고 완전성 기록이 없음", noCompleteness(net(100)), []result{net(200)}, merge.StandInNone, merge.StandWhyCompletenessNone, -1},
		{"통신만 있고 완전성 기록이 있음", net(100), []result{net(200)}, merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"통신만 있고 계층이 빠짐", layers(net(100), nil, ls{lNet}), []result{net(200)}, merge.StandInLimited, merge.StandWhyPartialUnknown, 0},
		{"원시 포집만 있고 계층이 빠짐", raw(bareNet(100)), []result{net(200)}, merge.StandInNone, merge.StandWhyCompletenessNone, -1},
		{"통신이 있는 JVM 실패 결과", with(gapResult("web-01", 100), func(r result) { r.ObservedEdges = net(100).ObservedEdges }),
			[]result{jvm(200, "systemd")}, merge.StandInNone, merge.StandWhyGapResult, -1},
		{"원시 포집이 있는 JVM 실패 결과", raw(gapResult("web-01", 100)), nil, merge.StandInNone, merge.StandWhyCompletenessNone, -1},
	} {
		for _, p := range pairs() {
			t.Run(c.name+"/"+p.name, func(t *testing.T) {
				led, s := p.open(t, "mg78")
				for i, r := range c.later {
					absorbResult(t, led, s, fmt.Sprintf("l%d", i), r)
				}
				seq := excludable(t, led, "old", c.old)
				x := mustPreview(t, &merge.Excluder{Store: s, Ledger: led}, seq)
				if len(x.Targets) != 1 || x.Targets[0].Source != idOf(c.old) {
					t.Fatalf("targets %+v", x.Targets)
				}
				j := x.Targets[0].Judgment
				if j.State != c.state || j.Why != c.why || (j.By != nil) != (c.by >= 0) {
					t.Fatalf("judged %+v (by %+v), want %s %s", j, j.By, c.state, c.why)
				}
				if c.by >= 0 && j.By.Source != idOf(c.later[c.by]) {
					t.Fatalf("stood in by %v, want result %d", j.By.Source, c.by)
				}
				wantUncovered := c.state == merge.StandInLimited || c.state == merge.StandInNone
				if (len(x.Uncovered()) == 1) != wantUncovered {
					t.Fatalf("uncovered %+v", x.Uncovered())
				}
			})
		}
	}
}

// IC-MG79 — **제외는 확인한 판단 그대로일 때만 남고, 흡수 기록을 만들지 않으며, 취소하면 다시 막는다(이슈 #7).** 미리 보기는 아무것도
// 쓰지 않는다. 제외하면 미반영에서 빠지고 머지 버전이 바뀌며, 결과 · 처리 · 흡수 기록은 그대로다. 취소하면 다시 미반영이 되고
// 기록은 둘 다 남는다. 제외를 쓰지 않으면 버전은 그대로다.
func TestExcludeAndCancel(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg79")
			later := opensslResult("web-01", 1700000900, "libcrypto")
			absorbResult(t, led, s, "now", later)
			pol := policyFile(t, ruleSSL)
			old := opensslResult("web-01", 1700000100, "libcrypto", "libssl")
			gone := jvmResult("web-01", 1700000100, "systemd", "old-shop")
			seq := excludable(t, led, "old", old, gone)
			e := &merge.Excluder{Store: s, Ledger: led, Policies: []merge.Policy{pol}}

			v0 := build(t, s, led)
			if !slices.Equal(v0.Upstream[0].Unabsorbed, []int64{seq}) {
				t.Fatalf("unabsorbed %v", v0.Upstream[0].Unabsorbed)
			}
			before := rows(t, s)
			x := mustPreview(t, e, seq)
			if !reflect.DeepEqual(rows(t, s), before) || build(t, s, led).Version != v0.Version {
				t.Fatal("a preview wrote something")
			}
			obs, err := led.Observation(seq)
			if err != nil {
				t.Fatal(err)
			}
			if x.NodeID != "web-01" || x.ObservationKey != obs.ObservationKey || x.ObservedProcessingKey != obs.ProcessingKey ||
				x.ObservedRuleset != obs.RulesetVersion || x.ProcessingKey != pkNone || x.NotReproduced != merge.ReasonRulesetDiffers ||
				!slices.Equal(x.PolicySHA256, []string{pol.SHA256}) || len(x.Targets) != 2 || len(x.Uncovered()) != 2 {
				t.Fatalf("preview %+v", x)
			}

			for _, c := range []struct{ operator, reason string }{{"", "r"}, {"o", ""}, {" ", "r"}, {"o", "\t"}} {
				if _, err := e.Exclude(ctx, seq, x.Fingerprint, c.operator, c.reason); !errors.Is(err, merge.ErrInvalid) {
					t.Fatalf("operator %q reason %q: %v", c.operator, c.reason, err)
				}
			}
			for _, fp := range []string{"", "pqcaton-absorb-exclusion/v1:00"} {
				if _, err := e.Exclude(ctx, seq, fp, "보안팀", "정책 없음"); !errors.Is(err, merge.ErrExclusionChanged) {
					t.Fatalf("fingerprint %q: %v", fp, err)
				}
			}
			if !reflect.DeepEqual(rows(t, s), before) {
				t.Fatal("a refused exclusion wrote something")
			}

			got, err := e.Exclude(ctx, seq, x.Fingerprint, "보안팀", "정책 파일이 없다")
			if err != nil {
				t.Fatal(err)
			}
			after := rows(t, s)
			if len(after.AbsorbExclusions) != 1 || !reflect.DeepEqual(after.AbsorbExclusions[0], got) ||
				got.Operator != "보안팀" || got.Reason != "정책 파일이 없다" || got.Seq == 0 || got.At.IsZero() || got.Fingerprint != x.Fingerprint {
				t.Fatalf("recorded %+v, read %+v", got, after.AbsorbExclusions)
			}
			after.AbsorbExclusions = nil
			if !reflect.DeepEqual(merge.WithoutLedger(after), merge.WithoutLedger(before)) {
				t.Fatal("an exclusion must not write results, processing or absorptions")
			}
			v1 := build(t, s, led)
			if u := v1.Upstream[0]; len(u.Unabsorbed) != 0 || len(u.AbsorbExclusions) != 1 || len(u.PrunedExclusions) != 0 {
				t.Fatalf("after the exclusion %+v", u)
			}
			if v1.Version == v0.Version || build(t, s, led).Version != v1.Version {
				t.Fatal("the exclusion should change the merge version, once")
			}
			if _, err := e.Exclude(ctx, seq, x.Fingerprint, "보안팀", "또"); !errors.Is(err, merge.ErrExclusionExists) {
				t.Fatalf("a second exclusion: %v", err)
			}

			c, err := e.Cancel(ctx, got.Seq, "보안팀", "파일을 찾았다")
			if err != nil || c.CancelOf != got.Seq || c.ObservationSeq != seq {
				t.Fatalf("cancel %+v %v", c, err)
			}
			v2 := build(t, s, led)
			if u := v2.Upstream[0]; !slices.Equal(u.Unabsorbed, []int64{seq}) || len(u.AbsorbExclusions) != 0 {
				t.Fatalf("after the cancellation %+v", u)
			}
			if v2.Version == v1.Version || v2.Version == v0.Version || len(rows(t, s).AbsorbExclusions) != 2 {
				t.Fatal("the cancellation should stay on record and change the version")
			}
			if _, err := e.Cancel(ctx, got.Seq, "보안팀", "또"); !errors.Is(err, merge.ErrExclusionCancelled) {
				t.Fatalf("a second cancellation: %v", err)
			}
			for _, n := range []int64{c.Seq, 1 << 40} {
				if _, err := e.Cancel(ctx, n, "보안팀", "r"); !errors.Is(err, merge.ErrExclusionCancelTarget) {
					t.Fatalf("cancelling %d: %v", n, err)
				}
			}
			if _, err := e.Cancel(ctx, got.Seq, "보안팀", " "); !errors.Is(err, merge.ErrInvalid) {
				t.Fatalf("a cancellation without a reason: %v", err)
			}
			if again := mustExclude(t, e, seq); again.Seq <= c.Seq {
				t.Fatalf("excluding again %+v", again)
			}
		})
	}
}

// IC-MG80 — **흡수할 수 있거나 대상이 아닌 관측은 제외하지 않는다(이슈 #7).** 이미 흡수한 관측, 어느 정책으로든 규칙 판이 같게
// 적재한 관측, 출처 기록이 없는 옛 관측, 이력에 없는 번호, 원천 결과를 읽을 수 없는 관측을 거절하고 아무것도 쓰지
// 않는다. 규칙 판이 다른 관측은 제외할 수 있다.
func TestExclusionRefusals(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg80")
			pol := policyFile(t, ruleSSL)
			done := absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto"))
			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-01", 1700000200, "libcrypto"))
			plain := lastSeq(t, led, "web-01")
			ingestUnder(t, led, "c", pol, opensslResult("web-01", 1700000300, "libcrypto"))
			under := lastSeq(t, led, "web-01")
			foreign := excludable(t, led, "d", opensslResult("web-01", 1700000400, "libcrypto"))
			failed := excludable(t, led, "e", opensslResult("web-01", 1700000500, "libcrypto"))
			mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, failed) // 재현하지 못한 채 흡수했다
			legacy := int64(1 << 41)                                      // 메모리 원장은 출처 없는 적재를 관측으로 남기지 않는다. 아래에서 흉내 원장으로 잰다
			if p.name == "pg" {
				appendLegacy(t, led, opensslResult("web-01", 1700000600, "libcrypto"))
				legacy = lastSeq(t, led, "web-01")
			}
			before := rows(t, s)

			bare := &merge.Excluder{Store: s, Ledger: led}
			for _, c := range []struct {
				what string
				e    *merge.Excluder
				seq  int64
				want error
			}{
				{"재현해 흡수한 관측", bare, done, merge.ErrExclusionReproducible},
				{"처리하지 못한 채 흡수한 관측", bare, failed, merge.ErrExclusionAbsorbed},
				{"정책 없이 적재한 관측", bare, plain, merge.ErrExclusionReproducible},
				{"현재 정책으로 적재한 관측", &merge.Excluder{Store: s, Ledger: led, Current: pol}, under, merge.ErrExclusionReproducible},
				{"가지지 않은 정책으로 적재한 관측", bare, under, merge.ErrExclusionReproducible},
				{"옛 관측", bare, legacy, map[string]error{"pg": merge.ErrExclusionReproducible, "mem": merge.ErrExclusionTarget}[p.name]},
				{"없는 번호", bare, 1 << 40, merge.ErrExclusionTarget},
			} {
				if _, err := c.e.Preview(ctx, c.seq); !errors.Is(err, c.want) || !errors.Is(err, merge.ErrExclusionTarget) {
					t.Fatalf("%s: %v", c.what, err)
				}
				if _, err := c.e.Exclude(ctx, c.seq, "x", "o", "r"); !errors.Is(err, c.want) {
					t.Fatalf("%s: exclude %v", c.what, err)
				}
			}
			calls := 0
			broken := &merge.Excluder{Store: s, Ledger: flakyHistory{upLedger: led, calls: &calls, onSources: func(int) bool { return true }}}
			if _, err := broken.Preview(ctx, foreign); !errors.Is(err, merge.ErrLedgerChanged) {
				t.Fatalf("unreadable sources: %v", err)
			}
			if _, err := (&merge.Excluder{Store: s, Ledger: ledgerIn(t, "another")}).Preview(ctx, foreign); err == nil {
				t.Fatal("a history of another organization was accepted")
			}
			if !reflect.DeepEqual(rows(t, s), before) {
				t.Fatal("a refusal wrote something")
			}
		})
	}

	o := uniqOrg("mg80r")
	led := ledgerIn(t, o)
	s, err := merge.NewMemStore(o)
	if err != nil {
		t.Fatal(err)
	}
	ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libcrypto"))
	old := &merge.Excluder{Store: s, Ledger: legacyLedger{led}}
	if _, err := old.Preview(ctx, lastSeq(t, led, "web-01")); !errors.Is(err, merge.ErrExclusionReproducible) {
		t.Fatalf("an observation without a source: %v", err)
	}
	e := &merge.Excluder{Store: s, Ledger: rulesetLedger{led, "rules-v0"}}
	if x := mustPreview(t, e, lastSeq(t, led, "web-01")); x.NotReproduced != merge.ReasonRulesetDiffers || x.ObservedRuleset != "rules-v0" {
		t.Fatalf("an old ruleset %+v", x)
	}
}

// IC-MG81 — **확인한 뒤 판단의 입력이 하나라도 바뀌면 쓰지 않는다(이슈 #7).** 감수할 단위의 목록이 같아도 대신하는 결과 · 그 시각 ·
// 계층 · 이유 · 현재 처리 조건 · 시도한 정책이 바뀌면 지문이 달라 거절한다.
func TestExclusionIsBoundToWhatWasConfirmed(t *testing.T) {
	both := ls{lProc, lArt}
	ssl := func(sec int64, libs ...string) result { return opensslResult("web-01", sec, libs...) }
	for _, p := range pairs() {
		for _, c := range []struct {
			name   string
			first  result // 확인하기 전에 흡수한 결과
			second result // 확인한 뒤 흡수한 결과
			change func(t *testing.T, e *merge.Excluder)
		}{
			{"대신하는 결과와 시각", ssl(200, "libcrypto"), ssl(300, "libcrypto"), nil},
			{"대신하는 결과의 계층", ssl(200, "libcrypto"), layers(ssl(300, "libcrypto"), both, nil), nil},
			{"이유", nil, ssl(50, "libssl"), func(t *testing.T, e *merge.Excluder) {
				// 옛 결과는 판단을 바꾸지 않는다. 같은 시각의 결과는 이유를 바꾼다.
				absorbResult(t, e.Ledger.(upLedger), e.Store, "same", ssl(100, "libssl"))
			}},
			{"현재 처리 조건", ssl(200, "libcrypto"), nil, func(t *testing.T, e *merge.Excluder) { e.Current = policyFile(t, ruleGnu) }},
			{"시도한 정책", ssl(200, "libcrypto"), nil, func(t *testing.T, e *merge.Excluder) {
				e.Policies = []merge.Policy{policyFile(t, ruleGnu)}
			}},
		} {
			t.Run(c.name+"/"+p.name, func(t *testing.T) {
				led, s := p.open(t, "mg81")
				if c.first != nil {
					absorbResult(t, led, s, "first", c.first)
				}
				seq := excludable(t, led, "old", ssl(100, "libcrypto"))
				e := &merge.Excluder{Store: s, Ledger: led}
				x := mustPreview(t, e, seq)
				if c.second != nil {
					absorbResult(t, led, s, "second", c.second)
				}
				if c.change != nil {
					c.change(t, e)
				}
				now := mustPreview(t, e, seq)
				if len(now.Uncovered()) != len(x.Uncovered()) || now.Uncovered()[0].UnitKey != x.Uncovered()[0].UnitKey {
					t.Fatalf("the list of units should not have changed: %+v", now.Uncovered())
				}
				if _, err := e.Exclude(ctx, seq, x.Fingerprint, "o", "r"); !errors.Is(err, merge.ErrExclusionChanged) {
					t.Fatalf("a changed judgment was accepted: %v", err)
				}
				if n := len(rows(t, s).AbsorbExclusions); n != 0 {
					t.Fatalf("%d rows written", n)
				}
				if _, err := e.Exclude(ctx, seq, now.Fingerprint, "o", "r"); err != nil {
					t.Fatalf("after previewing again: %v", err)
				}
			})
		}
	}
}

// IC-MG82 — **대신할 결과가 없는 단위의 항목은 「검출」이 아니다(이슈 #7).** 더 늦은 관측을 제외하면 그 단위의 「검출」은 「확인 못 함」
// (newer-result-excluded)이 된다. 더 늦은 결과가 대신하는 단위는 머지 계산이 낸 그대로이고, 「확인 못 함」이던 항목이 「검출」로 오르지
// 않는다. 판단은 머지를 만들 때마다 다시 센다: 알맞은 결과를 흡수하면 풀리고, 규칙 판이 바뀌면 다시 걸린다(정책만 바뀌면 그대로다). 기록의 판단은
// 그대로다. 다른 수집기의 항목은 바뀌지 않는다. 단위마다 다른 관측이 대신해도 된다.
func TestItemsOfAnUncoveredExclusionAreNotConfirmed(t *testing.T) {
	const libcrypto = "web-01\x1fopenssl\x1flibcrypto"
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg82")
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000050, "libssl"))
			absorbResult(t, led, s, "b", opensslResult("web-01", 1700000100, "libcrypto"), netResult("web-01", 1700000400, "10.0.0.2", 5432))
			seq := excludable(t, led, "x", opensslResult("web-01", 1700000300), netResult("web-01", 1700000300, "10.0.0.3", 443))
			if it := item(t, build(t, s, led).Merged, libcrypto); it.State != merge.StateDetected {
				t.Fatalf("before the exclusion %+v", it)
			}
			e := &merge.Excluder{Store: s, Ledger: led}
			mustExclude(t, e, seq)

			check := func(v *merge.View, state merge.StandIn, crypto merge.ItemState, why string) {
				t.Helper()
				it := item(t, v.Merged, libcrypto)
				if it.State != crypto || (why != "" && !slices.ContainsFunc(it.Units, func(u merge.UnitState) bool { return u.Why == why })) {
					t.Fatalf("libcrypto %+v, want %s %s", it, crypto, why)
				}
				if it := item(t, v.Merged, libssl); it.State != merge.StateNotConfirmed {
					t.Fatalf("libssl should never rise to detected: %+v", it)
				}
				for _, it := range v.Merged.Items {
					if it.Kind == merge.ItemEdge && it.State != merge.StateDetected {
						t.Fatalf("the edge of the covered network unit %+v", it)
					}
				}
				x := v.Upstream[0].AbsorbExclusions[0]
				for i, tg := range x.Targets {
					want, then := merge.StandInLimited, merge.StandInLimited
					if strings.HasPrefix(tg.UnitKey, "openssl") {
						want, then = state, merge.StandInNone
					}
					if x.Now[i].State != want || tg.Judgment.State != then {
						t.Fatalf("%s: now %+v (want %s), recorded %+v", tg.UnitKey, x.Now[i], want, tg.Judgment)
					}
				}
			}
			v := build(t, s, led)
			check(v, merge.StandInNone, merge.StateNotConfirmed, merge.WhyNewerExcluded)

			absorbResult(t, led, s, "later", opensslResult("web-01", 1700000500, "libcrypto"))
			check(build(t, s, led), merge.StandInLimited, merge.StateDetected, "")

			other, err := merge.Build(ctx, s, led, []string{"web-01"}, merge.KeysOf(oldRuleset, nil))
			if err != nil {
				t.Fatal(err)
			}
			for _, j := range other.Upstream[0].AbsorbExclusions[0].Now {
				if j.State != merge.StandInNone || j.Why != merge.StandWhyNotProcessed {
					t.Fatalf("under another ruleset %+v", j)
				}
			}
		})
	}
}

// IC-MG83 — **흡수와 제외는 한 관측에 함께 남지 않는다(이슈 #7).** 노드를 흡수하면 제외한 관측은 건너뛴 것으로 알리고 흡수한 수에 세지
// 않는다. 하나만 흡수하려 하면 오류다. 취소하면 흡수할 수 있다. 같은 관측의 흡수와 제외를 동시에 하면 하나만 남는다. 확인한 뒤
// 같은 노드의 흡수가 끼면 잠금 안에서 다시 세어 거절한다. 같은 원천 결과를 담은 다른 관측은 그대로 흡수하고 그 항목은 머지에 있다.
func TestExclusionAndAbsorptionDoNotCoexist(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg83")
			shared := opensslResult("web-01", 1700000100, "libcrypto")
			seq := excludable(t, led, "x", shared)
			e := &merge.Excluder{Store: s, Ledger: led}
			x := mustExclude(t, e, seq)
			ingestUnder(t, led, "y", merge.Policy{}, shared)
			twin := lastSeq(t, led, "web-01")
			ab := &merge.Absorber{Store: s, Ledger: led}
			outs, err := ab.AbsorbNode(ctx, "web-01")
			if err != nil || len(outs) != 2 || !outs[0].Excluded || outs[0].Absorbed || outs[0].Seq != seq || !outs[1].Absorbed || outs[1].Seq != twin {
				t.Fatalf("outcomes %+v %v", outs, err)
			}
			v := build(t, s, led)
			if it := item(t, v.Merged, "web-01\x1fopenssl\x1flibcrypto"); it.State != merge.StateDetected {
				t.Fatalf("the twin's item %+v", it)
			}
			if j := v.Upstream[0].AbsorbExclusions[0].Now[0]; j.State != merge.StandInSame {
				t.Fatalf("the twin stands in: %+v", j)
			}
			if _, err := ab.Absorb(ctx, seq); !errors.Is(err, merge.ErrObservationExcluded) {
				t.Fatalf("absorbing the excluded one: %v", err)
			}
			if _, err := e.Cancel(ctx, x.Seq, "o", "r"); err != nil {
				t.Fatal(err)
			}
			if oc := mustAbsorb(t, ab, seq); !oc.Absorbed {
				t.Fatalf("after the cancellation %+v", oc)
			}

			for i := range 8 {
				sec := int64(1700001000 + i)
				seq := excludable(t, led, fmt.Sprintf("r%d", i), opensslResult("web-01", sec, "libcrypto"))
				fp := mustPreview(t, e, seq).Fingerprint
				var wg sync.WaitGroup
				var absErr, exErr error
				wg.Add(2)
				go func() { defer wg.Done(); _, absErr = ab.Absorb(ctx, seq) }()
				go func() { defer wg.Done(); _, exErr = e.Exclude(ctx, seq, fp, "o", "r") }()
				wg.Wait()
				r := rows(t, s)
				absorbed := slices.ContainsFunc(r.Absorptions, func(a merge.Absorption) bool { return a.Seq == seq })
				excluded := slices.ContainsFunc(r.AbsorbExclusions, func(x merge.AbsorbExclusion) bool { return x.ObservationSeq == seq })
				if absorbed == excluded || (absErr == nil) != absorbed || (exErr == nil) != excluded {
					t.Fatalf("round %d: absorbed %v (%v), excluded %v (%v)", i, absorbed, absErr, excluded, exErr)
				}
			}
		})
	}
}

// IC-MG84 — **제외한 관측이 이력에서 정리되면 따로 센다(이슈 #7).** 유효한 제외 수에서 빠져 「정리된 제외」가 되고, 흡수하기 전에 잃은
// 관측으로 알리지 않는다. 판단과 항목 상태는 남는다. 정리된 뒤에도 취소할 수 있고, 미반영은 늘지 않으며 손실 알림이 다시 나온다.
// 제외를 모르는 쪽이 그 관측을 흡수한 기록을 남겼으면 제외는 효력이 없다.
func TestPrunedExclusion(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg84")
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000100, "libcrypto"))
			seq := excludable(t, led, "x", opensslResult("web-01", 1700000300, "libcrypto", "libssl"))
			e := &merge.Excluder{Store: s, Ledger: led}
			x := mustExclude(t, e, seq)
			ingestUnder(t, led, "b", merge.Policy{}, opensslResult("web-01", 1700000050, "libssl"))
			absorbAll(t, s, led)
			prune(t, led)
			v := build(t, s, led)
			u := v.Upstream[0]
			if len(u.AbsorbExclusions) != 0 || len(u.PrunedExclusions) != 1 || len(u.Unabsorbed) != 0 || u.PrunedBeforeAbsorb {
				t.Fatalf("after the prune %+v", u)
			}
			if it := item(t, v.Merged, "web-01\x1fopenssl\x1flibcrypto"); it.State != merge.StateNotConfirmed {
				t.Fatalf("libcrypto %+v", it)
			}
			if _, err := e.Cancel(ctx, x.Seq, "o", "r"); err != nil {
				t.Fatal(err)
			}
			u = build(t, s, led).Upstream[0]
			if len(u.PrunedExclusions) != 0 || len(u.Unabsorbed) != 0 || !u.PrunedBeforeAbsorb {
				t.Fatalf("after the cancellation %+v", u)
			}
		})
	}

	r := &merge.Rows{Absorptions: []merge.Absorption{{Seq: 7, NodeID: "web-01"}},
		AbsorbExclusions: []merge.AbsorbExclusion{{Seq: 1, Action: merge.ExclusionExclude, NodeID: "web-01", ObservationSeq: 7}}}
	if m := merge.Compute(r, merge.SingleKey(pkNone)); len(m.AbsorbExclusions) != 0 {
		t.Fatalf("an absorbed observation is not excluded: %+v", m.AbsorbExclusions)
	}
}

// IC-MG85 — **저장한 제외 기록은 바깥에서 바꿀 수 없고, Postgres에서는 권한과 조직으로 막힌다(이슈 #7).** 돌려준 값과 읽은 행을 바꿔도
// 기록은 그대로다.
func TestExclusionRecordsAreImmutable(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg85")
			absorbResult(t, led, s, "a", opensslResult("web-01", 1700000900, "libcrypto"))
			seq := excludable(t, led, "x", opensslResult("web-01", 1700000100, "libcrypto"))
			got := mustExclude(t, &merge.Excluder{Store: s, Ledger: led, Policies: []merge.Policy{policyFile(t, ruleSSL)}}, seq)
			want := rows(t, s).AbsorbExclusions
			for _, x := range []merge.AbsorbExclusion{got, rows(t, s).AbsorbExclusions[0]} {
				x.PolicySHA256[0] = "x"
				x.Targets[0].CoveredLayers[0] = "x"
				x.Targets[0].Judgment.By.CoveredLayers[0] = "x"
				x.Targets[0].Judgment.By.CollectedAtNs = 1
				x.Targets[0].UnitKey = "x"
			}
			if now := rows(t, s).AbsorbExclusions; !reflect.DeepEqual(now, want) {
				t.Fatalf("the record changed: %+v", now)
			}
		})
	}
}

// IC-MG85 — 쓰기 롤은 제외 · 취소를 더할 수만 있고 고치거나 지우지 못한다. 조회 롤은 쓰지 못한다. 다른 조직의 제외는 보이지 않고
// 취소되지도 않는다.
func TestExclusionRolesOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	mine, other := uniqOrg("mg85"), uniqOrg("mg85-other")
	led := ledgerIn(t, mine)
	seq := excludable(t, led, "x", opensslResult("web-01", 1700000100, "libcrypto"))
	writer, reader := openPg(t, roleDSN(t, super, writerRole), mine), openPg(t, roleDSN(t, super, readerRole), mine)
	e := &merge.Excluder{Store: reader, Ledger: led}
	fp := mustPreview(t, e, seq).Fingerprint
	if _, err := e.Exclude(ctx, seq, fp, "o", "r"); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the reader should not write: %v", err)
	}
	e.Store = writer
	x := mustExclude(t, e, seq)
	raw := rawConn(t, roleDSN(t, super, writerRole), string(mine))
	for _, q := range []string{`UPDATE pqcaton_merge_absorb_exclusions SET reason = 'x'`, `DELETE FROM pqcaton_merge_absorb_exclusions`} {
		if _, err := raw.Exec(ctx, q); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("%s: %v", q, err)
		}
	}
	os := openPg(t, roleDSN(t, super, writerRole), other)
	if n := len(rows(t, os).AbsorbExclusions); n != 0 {
		t.Fatalf("another organization sees %d exclusions", n)
	}
	if _, err := os.CancelExclusion(ctx, x.Seq, "o", "r"); !errors.Is(err, merge.ErrExclusionCancelTarget) {
		t.Fatalf("another organization cancelled it: %v", err)
	}
	if _, err := (&merge.Excluder{Store: writer}).Cancel(ctx, x.Seq, "o", "r"); err != nil {
		t.Fatal(err)
	}
}

// IC-MG85 — 제외 표만 없는 저장소(앞 판이 만든 것)를 「제외 0건」으로 읽지 않는다. 조회 전용 열기는 ErrSchemaNotReady이고, 만들 권한이 없는
// 쓰기 롤은 소유자가 돌릴 문장을 받는다. 소유자가 열기만 하면(prepare-store) 표가 생기고 앞의 기록은 그대로이며, 흡수하지 않은 채 있던 재현할 수
// 없는 관측을 그 뒤에 제외할 수 있다.
func TestUpgradingWithoutTheExclusionTableOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	schema := strings.ReplaceAll(string(uniqOrg("pqcaton_mg85")), "-", "_")
	admin, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); err != nil {
			t.Errorf("dropping the test schema: %v", err)
		}
	})
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+schema+`; GRANT USAGE ON SCHEMA `+schema+` TO `+writerRole); err != nil {
		t.Fatal(err)
	}
	in := func(dsn string) string {
		return dsn + map[bool]string{true: "&", false: "?"}[strings.Contains(dsn, "?")] + "search_path=" + schema
	}
	o := uniqOrg("mg85up")
	led := ledgerIn(t, o)
	absorbResult(t, led, openPg(t, in(super), o), "a", opensslResult("web-01", 1700000100, "libcrypto"))
	seq := excludable(t, led, "lost", opensslResult("web-01", 1700000200, "libcrypto"))
	before := rows(t, openPg(t, in(super), o))
	if _, err := admin.Exec(ctx, `DROP TABLE `+schema+`.pqcaton_merge_absorb_exclusions`); err != nil {
		t.Fatal(err)
	}
	if _, err := merge.OpenPgStoreReadOnly(ctx, in(super), o); !errors.Is(err, merge.ErrSchemaNotReady) ||
		!strings.Contains(err.Error(), "prepare-store") {
		t.Fatalf("read-only: %v", err)
	}
	if _, err := merge.NewPgStore(ctx, in(roleDSN(t, super, writerRole)), o); !errors.Is(err, merge.ErrSchemaNeedsOwner) ||
		!strings.Contains(err.Error(), "CREATE TABLE IF NOT EXISTS pqcaton_merge_absorb_exclusions") || strings.Contains(err.Error(), rolePass) {
		t.Fatalf("writer: %v", err)
	}
	s := openPg(t, in(super), o)
	if r := rows(t, s); !reflect.DeepEqual(r, before) || len(r.Absorptions) != 1 || len(r.AbsorbExclusions) != 0 {
		t.Fatalf("after the owner opened it: %+v", r)
	}
	if x := mustExclude(t, &merge.Excluder{Store: s, Ledger: led}, seq); x.ObservationSeq != seq {
		t.Fatalf("excluding after the upgrade: %+v", x)
	}
}

// IC-MG79 — 미반영 관측 둘 가운데 하나를 제외하면 미반영 1 · 제외 1이다. 나머지를 흡수하면 미반영이 0이 된다. 제외한 관측에만 있던
// 항목은 머지에 나오지 않는다.
func TestExcludingOneOfTwoUnabsorbed(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg79b")
			seq := excludable(t, led, "x", opensslResult("web-01", 1700000100, "libonly"))
			ingestUnder(t, led, "y", merge.Policy{}, opensslResult("web-01", 1700000200, "libcrypto"))
			other := lastSeq(t, led, "web-01")
			mustExclude(t, &merge.Excluder{Store: s, Ledger: led}, seq)
			if u := build(t, s, led).Upstream[0]; !slices.Equal(u.Unabsorbed, []int64{other}) || len(u.AbsorbExclusions) != 1 {
				t.Fatalf("one of two excluded: %+v", u)
			}
			absorbAll(t, s, led)
			v := build(t, s, led)
			if u := v.Upstream[0]; len(u.Unabsorbed) != 0 || len(u.AbsorbExclusions) != 1 {
				t.Fatalf("after absorbing the other: %+v", u)
			}
			if len(v.Merged.Items) != 1 || v.Merged.Items[0].ItemKey != "web-01\x1fopenssl\x1flibcrypto" {
				t.Fatalf("items %+v", v.Merged.Items)
			}
		})
	}
}

// IC-MG79 — 제외 기록이 없는 조직의 머지 버전은 같은 규칙 묶음 안에서 이 기능을 넣기 전과 같다. 규칙 묶음 v4의 값은 v0.36.0의
// 코드로 구했고 그대로 둔다. v5(v0.41.0 ~)의 값은 v0.41.0의 코드로 구했다. 그때의 원장은 원천 결과를 v1 규칙으로 저장했으므로
// 같은 원장(v1Ledger)으로 적재한다.
const (
	goldenVersionV4 = "pqcaton-merge/v1:b0beeaee0be6fbb72d9f1ecb2340890d2a312cecb25d97ce06d7de39a0fb18a1"
	goldenVersionV5 = "pqcaton-merge/v1:f88140dc7a792154d6e285da684e602d7418b3495182b8b877a308dc4d307591"
	// 계산식 v2(v0.44.0 ~, 이슈 #15)의 값. 정책 지문과 관리 · 제외가 버전에 들어 계산식 판이 바뀌었다.
	goldenVersionRule2 = "pqcaton-merge/v2:40cbe927679e8be860046e2d540d75d5cce95e754fd8ac3e7ae11297a924d2c8"
)

func TestVersionWithoutExclusionsIsUnchanged(t *testing.T) {
	led := ledgerIn(t, "golden")
	s, err := merge.NewMemStore("golden")
	if err != nil {
		t.Fatal(err)
	}
	twoResults(t, v1Ledger{led})
	absorbAll(t, s, led)
	if v := build(t, s, led).Version; v != goldenVersionRule2 {
		t.Fatalf("the merge version changed: %s", v)
	}
	if goldenVersionV4 == goldenVersionV5 || goldenVersionV5 == goldenVersionRule2 {
		t.Fatal("the v4 and v5 merge versions are the same: the ruleset no longer reaches the version")
	}
}
