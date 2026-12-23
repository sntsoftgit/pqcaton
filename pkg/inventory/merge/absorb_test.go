// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

var ctx = context.Background()

// world — 상류 메모리 원장 하나에 정책 B로 적재한 관측 P(S1)와 Q(S1, S2). 같은 원천 결과 S1을 두 관측이 담고,
// 처리 조건은 같다.
type world struct {
	led        *history.MemStore
	polB       merge.Policy
	s1, s2     *discoveryv1.CollectionResult
	seqP, seqQ int64
}

func newWorld(t *testing.T, o org.ID) world {
	t.Helper()
	w := world{led: ledgerIn(t, o), polB: policyFile(t, ruleSSL),
		s1: opensslResult("web-01", 1700000100, "libcrypto", "libssl"),
		s2: netResult("web-01", 1700000200, "10.0.0.2", 5432)}
	ingestUnder(t, w.led, "p", w.polB, w.s1)
	w.seqP = lastSeq(t, w.led, "web-01")
	ingestUnder(t, w.led, "q", w.polB, w.s1, w.s2)
	w.seqQ = lastSeq(t, w.led, "web-01")
	if w.seqP == w.seqQ {
		t.Fatal("P and Q are the same observation")
	}
	return w
}

func (w world) absorber(s merge.Store, pols ...merge.Policy) *merge.Absorber {
	return &merge.Absorber{Store: s, Ledger: w.led, Policies: pols}
}

func mustAbsorb(t *testing.T, a *merge.Absorber, seq int64) merge.Outcome {
	t.Helper()
	oc, err := a.Absorb(ctx, seq)
	if err != nil {
		t.Fatal(err)
	}
	return oc
}

// IC-MG1 — **같은 관측을 다시 흡수해도 행은 한 벌이다.** 두 번째는 아무것도 쓰지 않고 「이미 흡수됨」으로 끝난다.
func TestAbsorbTwiceWritesOnce(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg1")
			w := newWorld(t, o)
			s := k.open(t, o)
			a := w.absorber(s, w.polB)
			if oc := mustAbsorb(t, a, w.seqQ); !oc.Absorbed || !oc.Reproduced {
				t.Fatalf("first absorb: %+v", oc)
			}
			before := rows(t, s)
			if oc := mustAbsorb(t, a, w.seqQ); oc.Absorbed {
				t.Fatalf("second absorb wrote again: %+v", oc)
			}
			if after := rows(t, s); !reflect.DeepEqual(before, after) {
				t.Fatalf("rows changed on the second absorb:\n%+v\n%+v", before, after)
			}
			if len(before.Absorptions) != 1 || len(before.Results) != 2 || len(before.Processing) != 2 {
				t.Fatalf("rows: %d absorptions, %d results, %d processing", len(before.Absorptions), len(before.Results), len(before.Processing))
			}
		})
	}
}

// IC-MG2 — **같은 관측을 동시에 흡수하면 한쪽만 쓴다.** 다른 쪽은 이미 흡수된 것으로 끝나고 행은 한 벌이다.
func TestConcurrentAbsorbOfOneObservation(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg2")
			w := newWorld(t, o)
			s1 := k.open(t, o)
			s2 := s1
			if k.name == "pg" {
				s2 = k.open(t, o) // 다른 연결 풀: 실제로 두 트랜잭션이 겨룬다
			}
			var wg sync.WaitGroup
			got := make([]merge.Outcome, 2)
			errs := make([]error, 2)
			for i, s := range []merge.Store{s1, s2} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					got[i], errs[i] = w.absorber(s, w.polB).Absorb(ctx, w.seqQ)
				}()
			}
			wg.Wait()
			if errs[0] != nil || errs[1] != nil {
				t.Fatal(errs)
			}
			if got[0].Absorbed == got[1].Absorbed {
				t.Fatalf("exactly one should write: %+v", got)
			}
			r := rows(t, s1)
			if len(r.Absorptions) != 1 || len(r.Results) != 2 || len(r.Processing) != 2 || len(r.AbsorbedSources) != 2 {
				t.Fatalf("rows are not one set: %+v", r)
			}
		})
	}
}

// IC-MG3 — **서로 다른 관측이 같은 원천 결과를 동시에 흡수해도 공유 행은 한 벌이고, 흡수 기록은 둘 다 남는다.**
func TestConcurrentAbsorbOfTwoObservationsSharingASource(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg3")
			w := newWorld(t, o)
			s1 := k.open(t, o)
			s2 := s1
			if k.name == "pg" {
				s2 = k.open(t, o)
			}
			var wg sync.WaitGroup
			errs := make([]error, 2)
			for i, job := range []struct {
				s   merge.Store
				seq int64
			}{{s1, w.seqP}, {s2, w.seqQ}} {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_, errs[i] = w.absorber(job.s, w.polB).Absorb(ctx, job.seq)
				}()
			}
			wg.Wait()
			if errs[0] != nil || errs[1] != nil {
				t.Fatal(errs)
			}
			r := rows(t, s1)
			if len(r.Absorptions) != 2 {
				t.Fatalf("both absorptions should stay: %+v", r.Absorptions)
			}
			if len(r.Results) != 2 || len(r.Processing) != 2 {
				t.Fatalf("shared rows should be one set (S1 once, S2 once): %d results, %d processing", len(r.Results), len(r.Processing))
			}
			if len(r.AbsorbedSources) != 3 { // P: S1, Q: S1 · S2
				t.Fatalf("absorbed sources: %+v", r.AbsorbedSources)
			}
		})
	}
}

var errBoom = errors.New("injected failure")

// IC-MG4 — **흡수 도중 실패하면 그 흡수의 행은 하나도 남지 않는다.** 어느 단계에서 실패해도 같고, 다시 흡수하면 끝까지 쓴다.
func TestFailedAbsorbLeavesNothing(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			for _, step := range []string{"results", "sources", "processing", "detections"} {
				o := uniqOrg("mg4")
				w := newWorld(t, o)
				s := k.open(t, o)
				merge.SetFailpoint(s, func(at string) error {
					if at == step {
						return errBoom
					}
					return nil
				})
				if _, err := w.absorber(s, w.polB).Absorb(ctx, w.seqQ); !errors.Is(err, errBoom) {
					t.Fatalf("%s: want the injected failure, got %v", step, err)
				}
				if r := rows(t, s); len(r.Results)+len(r.Processing)+len(r.Detections)+len(r.Absorptions)+len(r.AbsorbedSources) != 0 {
					t.Fatalf("%s: rows left after a failed absorb: %+v", step, r)
				}
				merge.SetFailpoint(s, nil)
				if oc := mustAbsorb(t, w.absorber(s, w.polB), w.seqQ); !oc.Absorbed {
					t.Fatalf("%s: absorbing again did not write", step)
				}
			}
		})
	}
}

// IC-MG5 — **두 관측이 같은 원천 결과를 동시에 흡수하다 한쪽이 실패하면, 실패한 쪽의 흡수 기록과 그쪽만의 행은 남지 않는다.**
// 다른 쪽은 실패한 쪽의 커밋을 기다리던 공유 행을 스스로 쓰고 끝난다.
func TestConcurrentAbsorbWithOneFailure(t *testing.T) {
	dsn := superDSN(t)
	o := uniqOrg("mg5")
	w := newWorld(t, o)
	sa, sb := openPg(t, dsn, o), openPg(t, dsn, o)
	ready := make(chan struct{})
	merge.SetFailpoint(sa, func(at string) error {
		if at != "processing" {
			return nil
		}
		close(ready)
		time.Sleep(300 * time.Millisecond) // 그 사이 B가 S1 행에서 A의 커밋을 기다린다
		return errBoom
	})
	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() { defer wg.Done(); _, errA = w.absorber(sa, w.polB).Absorb(ctx, w.seqP) }()
	go func() { defer wg.Done(); <-ready; _, errB = w.absorber(sb, w.polB).Absorb(ctx, w.seqQ) }()
	wg.Wait()
	if !errors.Is(errA, errBoom) || errB != nil {
		t.Fatalf("A: %v, B: %v", errA, errB)
	}
	r := rows(t, sb)
	if len(r.Absorptions) != 1 || r.Absorptions[0].Seq != w.seqQ {
		t.Fatalf("only Q should be absorbed: %+v", r.Absorptions)
	}
	for _, a := range r.AbsorbedSources {
		if a.Seq == w.seqP {
			t.Fatalf("a source row of the failed absorb stayed: %+v", a)
		}
	}
	if len(r.Results) != 2 || len(r.Processing) != 2 {
		t.Fatalf("Q should have written the shared rows itself: %+v", r)
	}
}

// rulesetLedger — 관측의 규칙 판을 바꿔 보이는 원장(옛 규칙 판으로 적재한 관측을 흉내 낸다).
type rulesetLedger struct {
	*history.MemStore
	ruleset string
}

func (l rulesetLedger) Observation(seq int64) (*history.Observation, error) {
	o, err := l.MemStore.Observation(seq)
	if o != nil {
		o.RulesetVersion = l.ruleset
	}
	return o, err
}

// legacyLedger — 출처 없이 적재된 옛 관측을 흉내 낸다(관측 키가 비고 원천 결과가 없다).
type legacyLedger struct{ *history.MemStore }

func (l legacyLedger) Observation(seq int64) (*history.Observation, error) {
	o, err := l.MemStore.Observation(seq)
	if o != nil {
		o.ObservationKey, o.Sources = "", 0
	}
	return o, err
}

func (l legacyLedger) Observations(node string) ([]history.Observation, error) {
	os, err := l.MemStore.Observations(node)
	os = slices.Clone(os)
	for i := range os {
		os[i].ObservationKey, os[i].Sources = "", 0
	}
	return os, err
}

// absorbV043 — 앞 판(v0.43.0)의 꼴로 흡수한다. keep이 거짓이면 원문을 보존하지 않는다.
func absorbV043(t *testing.T, a *merge.Absorber, seq int64, keep bool, pols ...merge.Policy) merge.Absorption {
	t.Helper()
	x, err := merge.AbsorbV043(ctx, a, seq, keep, pols...)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// IC-MG6 — **규칙 판이 같을 때만 처리 · 검출 기록을 쓴다.** 어느 정책으로 적재했든, 그 정책 파일이 있든 없든 정책 없이 처리한 기록을
// 쓴다(이슈 #15). 규칙 판이 다르면 이유를 흡수 기록에 남기고 공유 기록은 쓰지 않는다. 흡수 기록의 정책 해시는 비운다.
// 옛 관측만은 스냅샷을 원천 결과 하나처럼 남긴다: 스냅샷 지문을 식별로, 전용 처리 조건으로 쓰고 관측의 원천 결과 · 처리 조건은 쓰지 않는다.
func TestReproduceOnlyWhenTheConditionsMatch(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			pair := policyFile(t, ruleSSL, ruleGnu)
			rev := policyFile(t, ruleGnu, ruleSSL)
			if pkOf(pair) == pkOf(rev) {
				t.Fatal("the rule order should change the processing key")
			}
			none := merge.Policy{}
			cases := []struct {
				name     string
				ingested merge.Policy
				ledger   func(*history.MemStore) merge.Ledger
				have     []merge.Policy
				reason   string
			}{
				{"same policy", pair, nil, []merge.Policy{pair}, ""},
				{"no policy file", pair, nil, nil, ""},
				{"rules in another order", pair, nil, []merge.Policy{rev}, ""},
				{"ingested without a policy", none, nil, nil, ""},
				{"another ruleset", pair, func(m *history.MemStore) merge.Ledger { return rulesetLedger{m, "pqcota-enrich/v3"} },
					[]merge.Policy{pair}, merge.ReasonRulesetDiffers},
				{"legacy observation", pair, func(m *history.MemStore) merge.Ledger { return legacyLedger{m} },
					[]merge.Policy{pair}, merge.ReasonLegacy},
			}
			for _, c := range cases {
				o := uniqOrg("mg6")
				led := ledgerIn(t, o)
				res := opensslResult("web-01", 1700000100, "libcrypto", "libssl", "libgnutls")
				ingestUnder(t, led, "x", c.ingested, res)
				seq := lastSeq(t, led, "web-01")
				var l merge.Ledger = led
				if c.ledger != nil {
					l = c.ledger(led)
				}
				s := k.open(t, o)
				oc, err := (&merge.Absorber{Store: s, Ledger: l, Policies: c.have}).Absorb(ctx, seq)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				r := rows(t, s)
				a := r.Absorptions[0]
				if a.Reason != c.reason || a.Reproduced != (c.reason == "") || a.PolicySHA256 != "" || oc.Reason != c.reason {
					t.Fatalf("%s: absorption %+v, outcome %+v", c.name, a, oc)
				}
				if c.reason != "" && c.reason != merge.ReasonLegacy && (len(r.Processing) != 0 || len(r.Detections) != 0) {
					t.Fatalf("%s: shared rows written without reproducing: %+v", c.name, r)
				}
				if c.reason == "" && (len(r.Processing) != 1 || r.Processing[0].ProcessingKey != merge.UnfilteredKey(a.Ruleset) || len(r.Detections) != 3) {
					t.Fatalf("%s: processing rows %+v", c.name, r.Processing)
				}
				if c.reason == merge.ReasonLegacy {
					// 이 원장(상류 v0.29.0)은 v2를 저장하므로 근거는 v2 규칙이다(v0.41.0).
					id := merge.LegacySourceOf(a.SnapshotDigest, r.Observations[0].SnapshotDigestV2)
					if id.HashRule != merge.LegacyHashRuleV2 {
						t.Fatalf("%s: legacy source %v, want the v2 rule", c.name, id)
					}
					if a.SnapshotDigest == "" || len(r.Results) != 1 || r.Results[0].Source != id || len(r.Processing) != 1 ||
						r.Processing[0].ProcessingKey != merge.UnfilteredLegacyKey || len(r.Detections) == 0 {
						t.Fatalf("%s: a legacy observation keeps its snapshot as one result: %+v", c.name, r)
					}
					for _, d := range r.Detections {
						if d.Source != id || d.ProcessingKey != merge.UnfilteredLegacyKey {
							t.Fatalf("%s: a legacy detection under another source or key: %+v", c.name, d)
						}
					}
				}
			}
		})
	}
}

// IC-MG7 — **세 상태가 갈린다.** 처리했으나 0건, 흡수했지만 재현하지 못함(복원 불가), 그 조건으로 흡수한 관측 없음.
// 마지막은 「처리한 적 없음」이 아니다(상류에는 있는데 아직 흡수하지 않았을 수 있다).
func TestThreeProcessingStates(t *testing.T) {
	w := newWorld(t, "acme")
	s, _ := merge.NewMemStore("acme")
	zero := policyFile(t, ruleSSL, "exclude,openssl,libcrypto*,*,not managed\n")
	// 관측 번호는 상류 원장 하나 안에서만 뜻이 있다. 조직 하나는 원장 하나와 짝이므로 같은 원장에 적재한다.
	r0 := opensslResult("db-01", 1700000300) // 구성 요소 없음: 검출 0건
	ingestUnder(t, w.led, "z", zero, r0)
	if _, err := w.absorber(s, zero).Absorb(ctx, lastSeq(t, w.led, "db-01")); err != nil {
		t.Fatal(err)
	}
	absorbV043(t, w.absorber(s), w.seqP, false) // 앞 판이 맞는 정책 없이 흡수했다: 복원 불가
	r := rows(t, s)
	if st, n, _ := r.ProcessingOf(idOf(r0), merge.CurrentKeys(zero.Policy)); st != merge.Processed || n != 0 {
		t.Fatalf("zero detections: %v %d", st, n)
	}
	if st, _, why := r.ProcessingOf(idOf(w.s1), merge.CurrentKeys(w.polB.Policy)); st != merge.Unreproduced || len(why) != 1 || why[0] != merge.ReasonNoPolicy {
		t.Fatalf("unreproduced: %v %v", st, why)
	}
	if st, _, _ := r.ProcessingOf(idOf(w.s2), merge.CurrentKeys(w.polB.Policy)); st != merge.NotAbsorbed {
		t.Fatalf("not absorbed: %v", st)
	}
}

// IC-MG8 — **공유 기록은 흡수 순서와 무관하다.** 같은 원천 결과를 담은 관측 P(정책 파일 없이 흡수)와 Q(정책을 주고 흡수)를 P 다음 Q,
// Q 다음 P, 동시에 흡수해도 최종 공유 처리 · 검출 기록이 같고, 둘 다 처리된다.
func TestSharedRowsDoNotDependOnTheOrder(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			var w world // 실행마다 조직이 다르고, 원장도 그 조직의 것이다
			runs := map[string]func(t *testing.T, s1, s2 merge.Store){
				"P then Q": func(t *testing.T, s1, s2 merge.Store) {
					mustAbsorb(t, w.absorber(s1), w.seqP)
					mustAbsorb(t, w.absorber(s2, w.polB), w.seqQ)
				},
				"Q then P": func(t *testing.T, s1, s2 merge.Store) {
					mustAbsorb(t, w.absorber(s2, w.polB), w.seqQ)
					mustAbsorb(t, w.absorber(s1), w.seqP)
				},
				"together": func(t *testing.T, s1, s2 merge.Store) {
					var wg sync.WaitGroup
					errs := make([]error, 2)
					wg.Add(2)
					go func() { defer wg.Done(); _, errs[0] = w.absorber(s1).Absorb(ctx, w.seqP) }()
					go func() { defer wg.Done(); _, errs[1] = w.absorber(s2, w.polB).Absorb(ctx, w.seqQ) }()
					wg.Wait()
					if errs[0] != nil || errs[1] != nil {
						t.Fatal(errs)
					}
				},
			}
			var want *merge.Rows
			for _, name := range []string{"P then Q", "Q then P", "together"} {
				o := uniqOrg("mg8")
				w = newWorld(t, o)
				s1 := k.open(t, o)
				s2 := s1
				if k.name == "pg" {
					s2 = k.open(t, o)
				}
				runs[name](t, s1, s2)
				r := rows(t, s1)
				got := &merge.Rows{Results: r.Results, Processing: r.Processing, Detections: r.Detections}
				if want == nil {
					want = got
				} else if !reflect.DeepEqual(want, got) {
					t.Fatalf("%s: shared rows differ\nwant %+v\ngot  %+v", name, want, got)
				}
				for _, a := range r.Absorptions {
					if !a.Reproduced || a.Reason != "" {
						t.Fatalf("%s: absorption %+v", name, a)
					}
				}
				if st, _, _ := r.ProcessingOf(idOf(w.s1), merge.CurrentKeys(w.polB.Policy)); st != merge.Processed {
					t.Fatalf("%s: S1 should be processed through Q", name)
				}
			}
		})
	}
}

// IC-MG9 — **앞 판이 처리하지 못한 채 흡수한 관측은 다시 흡수해도 처리하지 않고, 재처리하라고 알린다.** 기록은 그대로다. 재처리한 뒤에는
// 처리한 관측으로 알리고 안내하지 않는다(이슈 #15).
func TestNoRetryOfTheSameObservation(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg9")
			w := newWorld(t, o)
			s := k.open(t, o)
			absorbV043(t, w.absorber(s), w.seqP, true)
			before := rows(t, s)
			oc := mustAbsorb(t, w.absorber(s, w.polB), w.seqP)
			if oc.Absorbed || oc.Reproduced || !oc.Unretried {
				t.Fatalf("outcome %+v", oc)
			}
			n := oc.Notice()
			if !strings.Contains(n, "run pqcaton-decide reprocess") {
				t.Fatalf("notice: %s", n)
			}
			if after := rows(t, s); !reflect.DeepEqual(before, after) || len(after.Processing) != 0 {
				t.Fatalf("rows changed: %+v", after)
			}
			if n, err := merge.Reprocess(ctx, s); err != nil || n != 1 {
				t.Fatalf("reprocessed %d: %v", n, err)
			}
			if oc := mustAbsorb(t, w.absorber(s), w.seqP); oc.Absorbed || !oc.Reproduced || oc.Unretried || oc.Notice() != "" {
				t.Fatalf("no notice expected: %+v", oc)
			}
		})
	}
}

// IC-MG10 — **결과 기록은 기준 단위와 시각을 그대로 담는다.** JVM은 배포본 키까지가 단위이고 약한 키를 표시한다. 배포본을 알 수
// 없는 실패는 어느 배포본에도 붙이지 않는다. 시각은 나노초까지 남는다(Postgres 시각 형식은 마이크로초에서 자른다). 봉투의 다른
// 노드 이름(fqdn · 짧은 호스트명 · machine-id · 수집기가 붙인 id)은 대상 노드 id와 같은 것과 빈 것을 빼고 그 순서로 남는다.
func TestResultRecordUnitsAndTime(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg10")
			led := ledgerIn(t, o)
			fine := opensslResult("app-01", 0, "libssl")
			fine.Envelope.CollectedAt = timestamppb.New(time.Unix(1700000400, 123456789))
			fine.Envelope.Machine = &commonv1.MachineIdentity{Fqdn: "app-01.corp.example", MachineId: "mid-9", SelfAssignedId: "app-01"}
			strong := jvmResult("app-01", 1700000401, "systemd-unit", "pay.service")
			weak := jvmResult("app-01", 1700000402, "jar-name", "pay.jar")
			gap := gapResult("app-01", 1700000403)
			ingestUnder(t, led, "j", merge.Policy{}, fine, strong, weak, gap)
			s := k.open(t, o)
			mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "app-01"))
			by := map[merge.SourceID]merge.ResultRecord{}
			for _, r := range rows(t, s).Results {
				by[r.Source] = r
			}
			if r := by[idOf(fine)]; r.CollectedAtNs != 1700000400123456789 || r.UnitKey != "openssl-collector" ||
				!reflect.DeepEqual(r.NodeNames, []string{"app-01.corp.example", "mid-9"}) {
				t.Fatalf("openssl: %+v", r)
			}
			if r := by[idOf(strong)]; r.UnitKey != "jvm-collector/systemd-unit/pay.service" || r.UnitWeak || r.IsGap || r.NodeNames != nil {
				t.Fatalf("jvm: %+v", r)
			}
			if r := by[idOf(weak)]; r.UnitKey != "jvm-collector/jar-name/pay.jar" || !r.UnitWeak {
				t.Fatalf("weak jvm: %+v", r)
			}
			if r := by[idOf(gap)]; !r.IsGap || r.UnitKey != "jvm-collector" || len(r.MissingLayers) != 1 {
				t.Fatalf("gap: %+v", r)
			}
		})
	}
}

// IC-MG11 — **검출 기록은 관측 쪽 키로, 모든 자산을 정책 판정에 쓸 값과 함께 남긴다.** 정책으로 판정하면 뺀 자산도 근거로 남는다. 통신은 상류 EdgeIdentity를 키로 횟수 · 시각 · 그룹을 요약한다.
func TestDetectionRows(t *testing.T) {
	w := newWorld(t, "acme")
	s, _ := merge.NewMemStore("acme")
	mustAbsorb(t, w.absorber(s, w.polB), w.seqQ)
	r := rows(t, s)
	var managed, excluded, edges int
	for _, d := range r.Detections {
		switch {
		case d.Kind == merge.ItemEdge:
			edges++
			if d.Summary.Count != 3 || d.Summary.Group != "X25519MLKEM768" || d.Summary.LastSeenNs-d.Summary.FirstSeenNs != 60e9 {
				t.Fatalf("edge summary %+v", d.Summary)
			}
		case d.PolicyInput == nil || d.Managed:
			t.Fatalf("a new detection has no policy input or a stored judgment: %+v", d)
		case d.PolicyInput.Managed(w.polB.Policy):
			managed++
		default:
			excluded++
			if !strings.Contains(d.ItemKey, "libssl") {
				t.Fatalf("the excluded asset should be libssl: %q", d.ItemKey)
			}
		}
		if d.NodeID != "web-01" || !strings.HasPrefix(d.ItemKey, "web-01") && d.Kind == merge.ItemAsset {
			t.Fatalf("detection keys are observation-side: %+v", d)
		}
	}
	if managed != 1 || excluded != 1 || edges != 1 {
		t.Fatalf("managed %d, excluded %d, edges %d", managed, excluded, edges)
	}
}

// IC-MG12 — **제거 취소는 유효한 제거 하나에만, 한 번만 걸린다.** 취소의 취소, 없는 제거의 취소, 범위 없는 제거는 거절한다.
func TestRemovalRecords(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			s := k.open(t, uniqOrg("mg12"))
			ref := merge.DetectionRef{Source: merge.SourceID{HashRule: "r", Hash: "h"}, ProcessingKey: "pk", Kind: merge.ItemEdge, ItemKey: "e"}
			rm, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionRemove, Kind: merge.ItemEdge, ItemKey: "e", NodeID: "web",
				Scope: []merge.DetectionRef{ref}, LatestNs: 5, Operator: "kim", Reason: "retired"})
			if err != nil || rm.Seq == 0 || rm.At.IsZero() {
				t.Fatalf("remove: %+v %v", rm, err)
			}
			c, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"})
			if err != nil || c.ItemKey != "e" || c.Kind != merge.ItemEdge || c.Seq <= rm.Seq {
				t.Fatalf("cancel: %+v %v", c, err)
			}
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: rm.Seq, Operator: "lee"}); !errors.Is(err, merge.ErrAlreadyCancelled) {
				t.Fatalf("second cancel: %v", err)
			}
			for _, target := range []int64{c.Seq, rm.Seq + 1_000_000} {
				if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: target, Operator: "lee"}); !errors.Is(err, merge.ErrCancelTarget) {
					t.Fatalf("cancel of %d: %v", target, err)
				}
			}
			if _, err := s.AppendRemoval(ctx, merge.Removal{Action: merge.ActionRemove, Kind: merge.ItemEdge, ItemKey: "e", Operator: "kim"}); !errors.Is(err, merge.ErrInvalid) {
				t.Fatalf("a removal without scope: %v", err)
			}
			r := rows(t, s)
			if len(r.Removals) != 2 || !reflect.DeepEqual(r.Removals[0].Scope, []merge.DetectionRef{ref}) || r.Removals[1].CancelOf != rm.Seq {
				t.Fatalf("removals %+v", r.Removals)
			}
		})
	}
}

// IC-MG13 — **실행 출처는 (실행, 원천 결과)마다 한 번 쓴다.** 다시 연결하면 새로 쓴 것이 없고, 누가 연결했는지 없으면 거절한다.
func TestRunSourceRows(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			s := k.open(t, uniqOrg("mg13"))
			rs := []merge.RunSource{
				{RunID: "run-2", Source: merge.SourceID{HashRule: "r", Hash: "a"}, NodeID: "app", FileName: "app-jca.jsonl", FileSHA256: "f",
					CarriedFromRun: "run-1", RunStartedNs: 7, LinkedBy: "kim"},
				{RunID: "run-2", Source: merge.SourceID{HashRule: "r", Hash: "b"}, NodeID: "app", FileName: "app-openssl.json", FileSHA256: "g",
					RunStartedNs: 7, LinkedBy: "kim"},
			}
			if n, err := s.LinkRunSources(ctx, rs); n != 2 || err != nil {
				t.Fatalf("first link: %d %v", n, err)
			}
			if n, err := s.LinkRunSources(ctx, rs); n != 0 || err != nil {
				t.Fatalf("second link: %d %v", n, err)
			}
			if _, err := s.LinkRunSources(ctx, []merge.RunSource{{RunID: "x", Source: rs[0].Source, NodeID: "app"}}); !errors.Is(err, merge.ErrInvalid) {
				t.Fatalf("no linker: %v", err)
			}
			if got := rows(t, s).RunSources; !reflect.DeepEqual(got, rs) {
				t.Fatalf("run sources %+v", got)
			}
		})
	}
}

// IC-MG16 — **상류 원장과 머지 저장소의 조직이 다르면 아무것도 쓰지 않고 거절한다.** 행 수준 보안은 저장하는 행의 조직만 보므로,
// 다른 조직의 관측이 이 조직의 기록으로 들어가는 일은 흡수가 막아야 한다. 관측 하나 흡수와 노드 단위 흡수가 모두 그렇다.
func TestAbsorbRefusesAnotherOrganizationsLedger(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			w := newWorld(t, uniqOrg("mg16-other"))
			s := k.open(t, uniqOrg("mg16"))
			a := w.absorber(s, w.polB)
			if _, err := a.Absorb(ctx, w.seqQ); !errors.Is(err, merge.ErrOrgMismatch) {
				t.Fatalf("absorb: %v", err)
			}
			if _, err := a.AbsorbNode(ctx, "web-01"); !errors.Is(err, merge.ErrOrgMismatch) {
				t.Fatalf("absorb node: %v", err)
			}
			r := rows(t, s)
			if n := len(r.Results) + len(r.Processing) + len(r.Detections) + len(r.Absorptions) + len(r.AbsorbedSources); n != 0 {
				t.Fatalf("rows written for another organization: %+v", r)
			}
		})
	}
}

// IC-MG17 — **같은 자산의 근거가 여럿이면 모두 남는다.** 경로가 다른 같은 라이브러리 둘, 그리고 이름이 같은 자산으로 모이지만
// 정책이 한쪽만 빼는 근거(관리 하나 · 제외 하나)가 첫 행 하나로 줄지 않는다. 근거는 상류 finding id로 가르고, 제외 근거도
// 설치 경로를 가진다.
func TestDetectionsKeepEveryEvidenceOfOneAsset(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg17")
			led := ledgerIn(t, o)
			pol := policyFile(t, "exclude,openssl,libssl.so*,*,vendored copy\n")
			res := opensslResult("web-01", 1700000500)
			res.CbomCyclonedx = cbom(opensslAt("libcrypto", "/usr/lib/libcrypto.so.3"), opensslAt("libcrypto", "/opt/app/libcrypto.so.3"),
				opensslAt("libssl", "/usr/lib/libssl.so.3"), opensslAt("libssl.so.3", "/opt/app/libssl.so.3"))
			ingestUnder(t, led, "e", pol, res)
			s := k.open(t, o)
			if oc := mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led, Policies: []merge.Policy{pol}}, lastSeq(t, led, "web-01")); !oc.Reproduced {
				t.Fatalf("not reproduced: %+v", oc)
			}
			type tally struct{ managed, excluded int }
			by := map[string]*tally{}
			paths := map[string]bool{}
			excludedPath := map[string]string{} // 이름 -> 경로. 저장소에서 다시 읽은 값이다
			evidence := map[string]bool{}
			for _, d := range rows(t, s).Detections {
				comp := d.ItemKey[strings.LastIndex(d.ItemKey, "\x1f")+1:]
				if by[comp] == nil {
					by[comp] = &tally{}
				}
				if d.PolicyInput.Managed(pol.Policy) {
					by[comp].managed++
					paths[d.Summary.Path] = true
				} else {
					by[comp].excluded++
					excludedPath[comp] = d.Summary.Path
				}
				if d.EvidenceID == "" || evidence[d.EvidenceID] {
					t.Fatalf("evidence id empty or repeated: %+v", d)
				}
				evidence[d.EvidenceID] = true
			}
			if c := by["libcrypto"]; c == nil || c.managed != 2 || c.excluded != 0 {
				t.Fatalf("libcrypto on two paths: %+v", c)
			}
			if c := by["libssl"]; c == nil || c.managed != 1 || c.excluded != 1 {
				t.Fatalf("libssl managed and excluded: %+v", c)
			}
			if !paths["/usr/lib/libcrypto.so.3"] || !paths["/opt/app/libcrypto.so.3"] {
				t.Fatalf("paths kept: %v", paths)
			}
			if got := excludedPath["libssl"]; got != "/opt/app/libssl.so.3" {
				t.Fatalf("the excluded evidence should keep its install path: %q", got)
			}
		})
	}
}

// IC-MG18 — **정책의 해시와 내용은 같은 바이트에서 나온다.** 파일을 한 번만 읽는다. 읽을 때마다 내용이 바뀌는 파일이어도(읽는 사이에
// 고쳐진 파일) 해시는 처음 읽은 바이트의 것이고, 처리 조건 식별도 그 바이트로 읽은 정책의 것이다.
func TestPolicyHashAndRulesComeFromOneRead(t *testing.T) {
	first := []byte(policyHeader + ruleSSL)
	later := []byte(policyHeader + ruleGnu)
	calls := 0
	restore := merge.SetReadFile(func(string) ([]byte, error) {
		calls++
		if calls == 1 {
			return first, nil
		}
		return later, nil
	})
	defer restore()
	p, err := merge.LoadPolicy("asset-scope.csv")
	if err != nil {
		t.Fatal(err)
	}
	want, err := merge.ParsePolicy("first", first)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("the policy file was read %d times", calls)
	}
	if p.SHA256 != want.SHA256 || pkOf(p) != pkOf(want) {
		t.Fatalf("hash %s / key %s, want %s / %s", p.SHA256, pkOf(p), want.SHA256, pkOf(want))
	}
	if other, _ := merge.ParsePolicy("later", later); pkOf(p) == pkOf(other) || p.SHA256 == other.SHA256 {
		t.Fatal("the two contents should differ")
	}
}
