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

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// nodePolicy — node 칸까지 있는 정책 파일.
func nodePolicy(t *testing.T, rules ...string) merge.Policy {
	t.Helper()
	b := "action,runtime,lib,app_key,note,node\n"
	for _, r := range rules {
		b += r
	}
	p, err := merge.ParsePolicy("asset-scope.csv", []byte(b))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// buildWith — 정책 pol로 읽은 지금 머지.
func buildWith(t *testing.T, s merge.Store, led merge.History, pol merge.Policy) *merge.View {
	t.Helper()
	v, err := merge.Build(ctx, s, led, []string{"web-01", "db-01"}, merge.CurrentKeys(pol.Policy))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// judged — 머지 항목의 관리 여부 · 상태 · 근거(처리 조건을 뺀 것). 어느 정책으로 적재했는지와 무관해야 한다.
func judged(v *merge.View) []string {
	var out []string
	for _, it := range v.Merged.Items {
		s := fmt.Sprintf("%s %q %s %s", it.Kind, it.ItemKey, it.Management, it.State)
		for _, e := range it.Evidence {
			s += fmt.Sprintf(" [%s %s %s]", e.Detection.Source, e.Detection.EvidenceID, e.Management)
		}
		out = append(out, s)
	}
	return out
}

func management(t *testing.T, v *merge.View, key string) merge.Management {
	t.Helper()
	return item(t, v.Merged, key).Management
}

// variedResults — 규칙의 모든 칸이 가릴 것이 있는 결과: 앱 키가 다른 OpenSSL 자산, provider가 여럿인 JCA 자산, 통신.
func variedResults() []result {
	web := opensslResult("web-01", 1700000100)
	web.CbomCyclonedx = cbom(
		`{"type":"cryptographic-asset","name":"libssl.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},{"name":"pqcota:app_keys","value":"nginx,postgres"}]}`,
		`{"type":"cryptographic-asset","name":"libcrypto.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},{"name":"pqcota:app_keys","value":"nginx"}]}`,
		`{"type":"cryptographic-asset","name":"libgnutls.so.30","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}`)
	return []result{web, jvmResult("web-01", 1700000110, "systemd", "shop"), opensslResult("db-01", 1700000120, "libssl", "libcrypto"),
		netResult("web-01", 1700000130, "10.0.0.2", 5432)}
}

// readPolicies — 규칙 꼴마다 하나씩.
func readPolicies(t *testing.T) map[string]merge.Policy {
	t.Helper()
	return map[string]merge.Policy{
		"없음":            {},
		"규칙 없는 파일":      nodePolicy(t),
		"자산 이름":         nodePolicy(t, "exclude,openssl,libssl*,*,x,\n"),
		"앱 키":           nodePolicy(t, "exclude,openssl,*,postgres,x,\n"),
		"JCA provider":  nodePolicy(t, "exclude,jca,*SunRsaSign*,*,x,\n"),
		"JCA 앱":         nodePolicy(t, "exclude,jca,*,shop,x,\n"),
		"node 칸":        nodePolicy(t, "exclude,openssl,libssl*,*,x,db-01\n"),
		"뒤 include":     nodePolicy(t, "exclude,openssl,*,*,x,\n", "include,openssl,libcrypto*,*,x,\n"),
		"앞 include":     nodePolicy(t, "include,openssl,libcrypto*,*,x,\n", "exclude,openssl,*,*,x,\n"),
		"런타임 전부 · 노드 둘": nodePolicy(t, "exclude,*,*,*,x,web-01\n", "include,*,lib*,nginx,x,web-01\n", "exclude,*,libcrypto*,*,x,db-01\n"),
	}
}

func absorbNodes(t *testing.T, s merge.Store, led upLedger) {
	t.Helper()
	for _, n := range []string{"web-01", "db-01"} {
		if _, err := (&merge.Absorber{Store: s, Ledger: led}).AbsorbNode(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
}

// IC-MG146 — **정책은 머지를 읽을 때 적용한다(이슈 #15 결정 1).** 정책 A로 적재 · 흡수한 뒤 다시 적재하지 않고 다른 정책으로 읽으면,
// 처음부터 그 정책으로 적재한 것과 항목 · 관리 여부 · 근거 · 머지 버전이 같다. 지금 머지, 과거 순번, 구간이 모두 그렇다. 정책을
// A → B → A로 바꾸면 버전이 처음과 같다. 통신과 최신 확인 시각은 정책과 무관하다. 정책을 바꾸어도 기록은 늘지 않는다.
func TestPolicyIsAppliedWhenTheMergeIsRead(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			pols := readPolicies(t)
			load := func(pol merge.Policy) (upLedger, merge.Store) {
				led, s := p.open(t, "mg146")
				ingestUnder(t, led, "l", pol, variedResults()...)
				absorbNodes(t, s, led)
				return led, s
			}
			a := pols["자산 이름"]
			led, s := load(a)
			before := rows(t, s)
			first := buildWith(t, s, led, a)
			seen := map[string]string{}
			for name, pol := range pols {
				got := buildWith(t, s, led, pol)
				ledOwn, own := load(pol)
				want := buildWith(t, own, ledOwn, pol)
				if !slices.Equal(judged(got), judged(want)) {
					t.Fatalf("%s: read under another policy\n%v\nloaded under it\n%v", name, judged(got), judged(want))
				}
				if len(got.Merged.Unprocessed) != 0 || len(got.Merged.Unreprocessed) != 0 {
					t.Fatalf("%s: unprocessed %+v, not reprocessed %v", name, got.Merged.Unprocessed, got.Merged.Unreprocessed)
				}
				for i, it := range got.Merged.Items {
					if it.Kind == merge.ItemEdge && !it.Managed || it.CheckedNs != first.Merged.Items[i].CheckedNs {
						t.Fatalf("%s: a policy changed %+v", name, it)
					}
				}
				at, err := merge.BuildAt(ctx, s, 1, merge.FixedNodes([]string{"web-01", "db-01"}), merge.CurrentKeys(pol.Policy))
				if err != nil {
					t.Fatal(err)
				}
				rg, err := merge.BuildRange(ctx, s, 2, 2, merge.FixedNodes([]string{"web-01", "db-01"}), merge.CurrentKeys(pol.Policy))
				if err != nil {
					t.Fatal(err)
				}
				now := map[string]string{}
				for i, it := range got.Merged.Items {
					now[it.ItemKey] = judged(got)[i]
				}
				n := 0
				for _, v := range []*merge.View{at.View, rg.View} {
					for i, it := range v.Merged.Items {
						n++
						if judged(v)[i] != now[it.ItemKey] {
							t.Fatalf("%s: a replay judged %s, now %s", name, judged(v)[i], now[it.ItemKey])
						}
					}
				}
				if n != len(got.Merged.Items) { // 순번 1은 web-01, 2는 db-01의 흡수다
					t.Fatalf("%s: the replays hold %d items, now %d", name, n, len(got.Merged.Items))
				}
				if at.Identity.PolicyDigest != got.Merged.PolicyDigest {
					t.Fatalf("%s: the replay identity names policy %s, not %s", name, at.Identity.PolicyDigest, got.Merged.PolicyDigest)
				}
				seen[got.Version] = name
			}
			if len(seen) != len(pols)-1 { // 「없음」과 규칙 없는 파일은 같은 정책이다
				t.Fatalf("%d policies gave %d merge versions: %v", len(pols), len(seen), seen)
			}
			if again := buildWith(t, s, led, a); again.Version != first.Version {
				t.Fatalf("back to the first policy the version is %s, was %s", again.Version, first.Version)
			}
			if !reflect.DeepEqual(rows(t, s), before) {
				t.Fatal("reading under other policies changed the records")
			}
		})
	}
}

// IC-MG147 — **판정에 쓸 값은 상류 판정이 읽는 값을 모두 담는다(이슈 #15 결정 1).** 규칙 꼴마다 원문 finding으로 한 상류의 판정과 기록에서
// 되만든 값으로 한 판정이 같다. 상류가 규칙의 칸을 늘리면 이 시험이 실패한다: 그때 PolicyInput이 새 칸의 재료를 담는지 다시 본다.
func TestPolicyInputHoldsWhatTheUpstreamJudges(t *testing.T) {
	var fields []string
	for i := range reflect.TypeFor[scope.AssetRule]().NumField() {
		fields = append(fields, reflect.TypeFor[scope.AssetRule]().Field(i).Name)
	}
	if want := []string{"Exclude", "Runtime", "Lib", "AppKey", "Note", "Node"}; !slices.Equal(fields, want) {
		t.Fatalf("the upstream asset rule has fields %v, PolicyInput was checked against %v", fields, want)
	}
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg147")
			ingestUnder(t, led, "i", merge.Policy{}, variedResults()...)
			absorbNodes(t, s, led)
			inputs := map[string]*merge.PolicyInput{}
			for _, d := range rows(t, s).Detections {
				if d.Kind == merge.ItemAsset {
					inputs[d.EvidenceID] = d.PolicyInput
				}
			}
			n, excluded := 0, 0
			for _, res := range variedResults() {
				node := res.GetEnvelope().GetTargetNodeId()
				snap, err := normalize.Normalize([]result{res}, "x", node, normalize.RulesetVersion, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range snap.Findings {
					in := inputs[f.GetId()]
					if in == nil {
						t.Fatalf("no policy input for finding %s", f.GetId())
					}
					for name, pol := range readPolicies(t) {
						want := pol.Policy.Managed(node, f)
						if in.Managed(pol.Policy) != want {
							t.Fatalf("%s: %+v is judged %v from the record, %v from the finding", name, in, !want, want)
						}
						n++
						if !want {
							excluded++
						}
					}
				}
			}
			if n == 0 || excluded == 0 || excluded == n {
				t.Fatalf("%d judgments, %d excluded: the rules do not tell anything apart", n, excluded)
			}
		})
	}
}

// IC-MG148 — **앞 판의 기록은 짐작하지 않고 읽는다(이슈 #15 결정 4).** 원문이 없는 옛 기록의 관리 여부는 다음과 같다. 지금 정책의 그 노드
// 처리 조건으로 처리한 기록이면 기록된 값이고, 그 노드에 적용되는 규칙이 없으면 관리이고, 그 밖에는 「확인할 수 없음」이다. 확인할 수
// 없어도 검출한 항목으로 남는다. 정책을 되돌리면 다시 기록된 값을 읽는다.
func TestReadingOldRecordsWithoutOriginals(t *testing.T) {
	const libcrypto = "web-01\x1fopenssl\x1flibcrypto"
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg148")
			a := policyFile(t, ruleSSL)
			ingestUnder(t, led, "o", a, opensslResult("web-01", 1700000100, "libcrypto", "libssl"), netResult("web-01", 1700000100, "10.0.0.2", 5432))
			absorbV043(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "web-01"), false, a)
			off := merge.Unreachable(led.Org(), merge.ErrHistoryUnreachable)
			for _, c := range []struct {
				name        string
				pol         merge.Policy
				crypto, ssl merge.Management
			}{
				{"적재할 때의 정책", a, merge.ManagementManaged, merge.ManagementExcluded},
				{"다른 정책", policyFile(t, ruleGnu), merge.ManagementUnknown, merge.ManagementUnknown},
				{"정책 없음", merge.Policy{}, merge.ManagementManaged, merge.ManagementManaged},
				{"다른 노드만 겨냥한 정책", nodePolicy(t, "exclude,openssl,libssl*,*,x,db-01\n"), merge.ManagementManaged, merge.ManagementManaged},
				{"이 노드를 겨냥한 정책", nodePolicy(t, "exclude,openssl,libssl*,*,x,web-01\n"), merge.ManagementUnknown, merge.ManagementUnknown},
				{"되돌린 정책", a, merge.ManagementManaged, merge.ManagementExcluded},
			} {
				v := buildWith(t, s, off, c.pol)
				if management(t, v, libcrypto) != c.crypto || management(t, v, libssl) != c.ssl {
					t.Fatalf("%s: libcrypto %s, libssl %s", c.name, management(t, v, libcrypto), management(t, v, libssl))
				}
				for _, it := range v.Merged.Items {
					if it.State != merge.StateDetected || (it.Kind == merge.ItemEdge && !it.Managed) || it.Managed != (it.Management == merge.ManagementManaged) {
						t.Fatalf("%s: %+v", c.name, it)
					}
				}
				if len(v.Merged.Unreprocessed) != 0 {
					t.Fatalf("%s: there is no original to reprocess: %v", c.name, v.Merged.Unreprocessed)
				}
			}
		})
	}
}

// oldRecords — 앞 판의 꼴로 흡수한 관측: 원문이 있는 것 둘(정책 없이 적재, 정책 A로 적재), 맞는 정책 없이 흡수해 처리하지 못한 것(원문
// 있음), 원문도 검출도 없는 것, 앞 규칙 판의 것. 번호를 돌려준다.
func oldRecords(t *testing.T, led upLedger, s merge.Store, a merge.Policy) (none, underA, unmatched, bare, ruleset int64) {
	t.Helper()
	ab := &merge.Absorber{Store: s, Ledger: led}
	put := func(prefix string, pol merge.Policy, sec int64, keep bool, have ...merge.Policy) int64 {
		ingestUnder(t, led, prefix, pol, opensslResult("web-01", sec, "libcrypto", "libssl"))
		seq := lastSeq(t, led, "web-01")
		absorbV043(t, ab, seq, keep, have...)
		return seq
	}
	none = put("n", merge.Policy{}, 1700000100, true)
	underA = put("a", a, 1700000200, true, a)
	unmatched = put("u", policyFile(t, ruleGnu), 1700000300, true)
	bare = put("b", policyFile(t, ruleGnu), 1700000400, false)
	ruleset = excludable(t, led, "r", opensslResult("web-01", 1700000500, "libcrypto"))
	absorbV043(t, ab, ruleset, true)
	return
}

// IC-MG149 — **재처리는 보존한 원문으로 관측을 정책 없이 다시 처리하고, 커밋 하나이며, 다시 돌리면 아무것도 쓰지 않는다(이슈 #15 결정 3).**
// 나눈 목록은 서로 겹치지 않고 모든 흡수 관측을 덮는다. 정책 없이 적재한 옛 기록도 대상이다. 옛 기록은 고치지 않는다. 재처리한 뒤의
// 머지는 처음부터 이 판으로 흡수한 것과 항목 · 관리 여부 · 근거가 같다. 도중에 멈추면 남는 것이 없다.
func TestReprocess(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg149")
			a := policyFile(t, ruleSSL)
			none, underA, unmatched, bare, ruleset := oldRecords(t, led, s, a)
			plan, err := merge.PlanReprocess(ctx, s, led)
			if err != nil {
				t.Fatal(err)
			}
			want := &merge.ReprocessPlan{Ready: []int64{none, underA, unmatched}, Refillable: []int64{bare}, RulesetDiffers: []int64{ruleset}}
			if !reflect.DeepEqual(plan, want) {
				t.Fatalf("plan %+v, want %+v", plan, want)
			}
			alone, err := merge.PlanReprocess(ctx, s, nil)
			if err != nil || !alone.HistoryUnchecked || !slices.Equal(alone.Nothing, []int64{bare}) || len(alone.Refillable) != 0 {
				t.Fatalf("without the history: %+v %v", alone, err)
			}
			b := policyFile(t, ruleGnu)
			if v := buildWith(t, s, led, b); !slices.Equal(v.Merged.Unreprocessed, []int64{none, underA, unmatched, bare}) {
				t.Fatalf("the merge names %v as not reprocessed", v.Merged.Unreprocessed)
			}

			before := rows(t, s)
			boom := errors.New("stop")
			for _, step := range []string{"processing", "detections"} {
				merge.SetFailpoint(s, func(at string) error {
					if at == step {
						return boom
					}
					return nil
				})
				if _, err := merge.Reprocess(ctx, s); !errors.Is(err, boom) {
					t.Fatalf("stopping at %s: %v", step, err)
				}
				merge.SetFailpoint(s, nil)
				if !reflect.DeepEqual(rows(t, s), before) {
					t.Fatalf("a run stopped at %s left records", step)
				}
			}

			if n, err := merge.Reprocess(ctx, s); err != nil || n != 3 {
				t.Fatalf("reprocessed %d: %v", n, err)
			}
			after := rows(t, s)
			if after.Head != before.Head+1 || after.Commits[len(after.Commits)-1].Kind != merge.CommitReprocess {
				t.Fatalf("ledger %+v", after.Commits)
			}
			if !reflect.DeepEqual(after.Absorptions, before.Absorptions) || !reflect.DeepEqual(after.Results, before.Results) {
				t.Fatal("reprocessing changed the absorptions or the results")
			}
			for _, d := range before.Detections {
				if !slices.ContainsFunc(after.Detections, func(x merge.DetectionRecord) bool { return reflect.DeepEqual(x, d) }) {
					t.Fatalf("an old detection is gone or changed: %+v", d)
				}
			}
			if n, err := merge.Reprocess(ctx, s); err != nil || n != 0 || !reflect.DeepEqual(rows(t, s), after) {
				t.Fatalf("a second run: %d %v", n, err)
			}

			// 다시 흡수하면 이력에서 원문을 채우고 이어서 처리한다.
			outs, err := (&merge.Absorber{Store: s, Ledger: led}).AbsorbNode(ctx, "web-01")
			if err != nil {
				t.Fatal(err)
			}
			for _, o := range outs {
				if refilled := o.Seq == bare; o.Refilled != refilled || o.Reprocessed != refilled || o.Unretried || o.Absorbed {
					t.Fatalf("absorbing again: %+v", o)
				}
				if o.Reproduced == (o.Seq == ruleset) {
					t.Fatalf("absorbing again: %+v", o)
				}
			}
			r := rows(t, s)
			if k := kinds(r); !slices.Equal(k[len(k)-3:], []merge.CommitKind{"reprocess", "preserve", "reprocess"}) {
				t.Fatalf("ledger %v", k)
			}

			fresh, err := merge.NewMemStore(led.Org())
			if err != nil {
				t.Fatal(err)
			}
			absorbAll(t, fresh, led)
			for _, pol := range []merge.Policy{{}, a, b} {
				if got, want := buildWith(t, s, led, pol), buildWith(t, fresh, led, pol); !slices.Equal(judged(got), judged(want)) {
					t.Fatalf("after reprocessing\n%v\nabsorbed by this release\n%v", judged(got), judged(want))
				}
			}
			if v := buildWith(t, s, led, a); management(t, v, libssl) != merge.ManagementExcluded || len(v.Merged.Unreprocessed) != 0 {
				t.Fatalf("libssl %s, not reprocessed %v", management(t, v, libssl), v.Merged.Unreprocessed)
			}
			if v := buildWith(t, s, led, b); management(t, v, libssl) != merge.ManagementManaged {
				t.Fatalf("libssl under another policy %s", management(t, v, libssl))
			}
		})
	}
}

// IC-MG150 — **재현은 재처리 순번을 고정한다(이슈 #15 결정 2).** T1을 준 재현은 뒤에 T2를 더해도 식별 · 항목 · 버전이 같다. 0은 재처리를
// 쓰지 않는다. T는 끝 순번보다 커도 된다. 재처리 커밋이 아닌 순번은 거절한다. T2가 처리한 원천을 뒤의 새 관측이 다시 가져왔으면, T1의
// 재현은 새 관측의 처리만 쓴다. 기본값은 마지막 재처리다.
func TestReplayPinsTheReprocessing(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg150")
			a, b := policyFile(t, ruleSSL), policyFile(t, ruleGnu)
			ab := &merge.Absorber{Store: s, Ledger: led}
			r1, r2 := opensslResult("web-01", 1700000100, "libssl"), opensslResult("web-01", 1700000200, "libcrypto")
			ingestUnder(t, led, "1", a, r1)
			o1 := lastSeq(t, led, "web-01")
			absorbV043(t, ab, o1, true, a) // 장부 1
			ingestUnder(t, led, "2", a, r2)
			absorbV043(t, ab, lastSeq(t, led, "web-01"), true, a)            // 장부 2
			if n, err := merge.Reprocess(ctx, s, o1); err != nil || n != 1 { // 장부 3 = T1
				t.Fatalf("%d %v", n, err)
			}
			const libcrypto = "web-01\x1fopenssl\x1flibcrypto"
			replay := func(from, to, at int64) *merge.ReplayView {
				t.Helper()
				v, err := merge.BuildRangeAt(ctx, s, from, to, at, merge.FixedNodes(web01), merge.CurrentKeys(b.Policy))
				if err != nil {
					t.Fatal(err)
				}
				if v.Identity.Transition != at || len(v.Merged.Items) != 2 && from == 1 {
					t.Fatalf("identity %+v, items %v", v.Identity, itemKeys(v.View))
				}
				return v
			}
			state := func(v *merge.ReplayView, ssl, crypto merge.Management) {
				t.Helper()
				if management(t, v.View, libssl) != ssl || management(t, v.View, libcrypto) != crypto {
					t.Fatalf("T=%d: libssl %s, libcrypto %s", v.Identity.Transition, management(t, v.View, libssl), management(t, v.View, libcrypto))
				}
			}
			const known, unknown = merge.ManagementManaged, merge.ManagementUnknown
			zero, t1 := replay(1, 2, 0), replay(1, 2, 3)
			state(zero, unknown, unknown)
			state(t1, known, unknown)

			if n, err := merge.Reprocess(ctx, s); err != nil || n != 1 { // 장부 4 = T2
				t.Fatalf("%d %v", n, err)
			}
			ingestUnder(t, led, "3", b, r2, opensslResult("web-01", 1700000300, "libcrypto"))
			mustAbsorb(t, ab, lastSeq(t, led, "web-01")) // 장부 5: 같은 r2를 새 관측이 다시 가져온다
			for _, was := range []*merge.ReplayView{zero, t1} {
				now := replay(1, 2, was.Identity.Transition)
				if !reflect.DeepEqual(now.Identity, was.Identity) || now.Version != was.Version || !slices.Equal(judged(now.View), judged(was.View)) {
					t.Fatalf("T=%d changed after later commits:\n%v\n%v", was.Identity.Transition, judged(was.View), judged(now.View))
				}
			}
			state(replay(1, 2, 4), known, known)
			state(replay(1, 5, 3), known, known)   // 새 관측의 처리로 r2를 읽는다
			state(replay(1, 5, 0), unknown, known) // 재처리를 쓰지 않아도 새 관측의 처리는 쓴다
			def, err := merge.BuildRange(ctx, s, 1, 2, merge.FixedNodes(web01), merge.CurrentKeys(b.Policy))
			if err != nil || def.Identity.Transition != 4 {
				t.Fatalf("default: %+v %v", def, err)
			}
			for _, bad := range []int64{1, 5, 9, -1} {
				if _, err := merge.BuildRangeAt(ctx, s, 1, 2, bad, merge.FixedNodes(web01), merge.CurrentKeys(b.Policy)); !errors.Is(err, merge.ErrReplaySeq) {
					t.Fatalf("transition %d: %v", bad, err)
				}
			}
		})
	}
}

// IC-MG151 — **재처리 앞에 한 항목 제거는 그 뒤에도 유효하다(이슈 #15).** 앞 판이 원문 없이 흡수하고 제거한 통신과 자산은, 다시 흡수해
// 원문을 채우고 재처리한 뒤에도 제거된 채다. 정책을 바꾸어도, 그 재처리를 고정한 재현에서도 같다. 옛 통신 키로 쓴 제거도 그 재현에서
// 나중에 채운 원문으로 옮겨진다. 재처리를 쓰지 않는 재현(0)은 그때 원문이 없었으므로 옮기지 못한 것으로 둔다.
func TestRemovalsSurviveReprocessing(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg151")
			a := policyFile(t, ruleSSL)
			edge := appEdge("web-01", "nginx|worker", "exe-path")
			key := normalize.EdgeIdentity(edge)
			ingestUnder(t, led, "a", a, edgeResult("web-01", 1700000100, edge), opensslResult("web-01", 1700000100, "libssl"))
			ab := &merge.Absorber{Store: s, Ledger: led}
			absorbV043(t, ab, lastSeq(t, led, "web-01"), false, a) // 장부 1
			v := buildWith(t, s, led, a)
			rm := removeItem(t, s, v, key)                                                                                 // 장부 2
			if _, err := s.AppendRemoval(ctx, merge.RemovalFor(item(t, v.Merged, libssl), "kim", "retired")); err != nil { // 장부 3
				t.Fatal(err)
			}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil { // 장부 4 preserve · 5 reprocess
				t.Fatal(err)
			}
			if k := kinds(rows(t, s)); !slices.Equal(k, []merge.CommitKind{"absorb", "removal", "removal", "preserve", "reprocess"}) {
				t.Fatalf("ledger %v", k)
			}
			gone := func(what string, v *merge.View) {
				t.Helper()
				if len(v.Merged.Items) != 0 || len(v.Merged.Removed) != 2 || len(v.Merged.UnmigratedRemovals) != 0 {
					t.Fatalf("%s: items %v, removed %d, not moved %+v", what, itemKeys(v), len(v.Merged.Removed), v.Merged.UnmigratedRemovals)
				}
			}
			for _, pol := range []merge.Policy{a, {}, policyFile(t, ruleGnu)} {
				gone("now", buildWith(t, s, led, pol))
				old := oldKeyStore{Store: s, t: t, upTo: rm.Seq}
				gone("now, old edge keys", buildWith(t, old, merge.Unreachable(led.Org(), merge.ErrHistoryUnreachable), pol))
				for _, st := range []merge.Store{s, old} {
					at, err := merge.BuildRangeAt(ctx, st, 1, 3, 5, merge.FixedNodes(web01), merge.CurrentKeys(pol.Policy))
					if err != nil {
						t.Fatal(err)
					}
					gone("replayed at the reprocessing", at.View)
				}
				at, err := merge.BuildRangeAt(ctx, old, 1, 3, 0, merge.FixedNodes(web01), merge.CurrentKeys(pol.Policy))
				if err != nil {
					t.Fatal(err)
				}
				if len(at.Merged.UnmigratedRemovals) != 1 {
					t.Fatalf("without the reprocessing the original was not kept yet: %+v", at.Merged.UnmigratedRemovals)
				}
			}
		})
	}
}

// IC-MG152 — **출처 없이 적재된 옛 관측은 보존한 스냅샷으로 재처리하고, 적재할 때 정책이 뺀 자산은 「내용을 알 수 없는 제외」의 수로만
// 안다(이슈 #15 결정 4).** 앞 판의 옛 관측은 재처리 앞에는 정책이 적용되지 않아 「확인할 수 없음」이고, 재처리한 뒤에는 정책으로 정해진다.
// 원천 식별은 그대로다.
func TestLegacyObservationsFollowThePolicyAfterReprocessing(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg152")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			a := policyFile(t, ruleSSL)
			ingestUnder(t, led, "a", policyFile(t, ruleGnu), opensslResult("web-01", 1700000100, "libssl", "libcrypto", "libgnutls"))
			old := legacyLedger{led}
			seq := lastSeq(t, led, "web-01")
			absorbV043(t, &merge.Absorber{Store: s, Ledger: old}, seq, true)
			before := rows(t, s)
			if v := buildWith(t, s, old, a); management(t, v, libssl) != merge.ManagementUnknown || !slices.Equal(v.Merged.Unreprocessed, []int64{seq}) {
				t.Fatalf("before: libssl %s, not reprocessed %v", management(t, v, libssl), v.Merged.Unreprocessed)
			}
			if plan, err := merge.PlanReprocess(ctx, s, nil); err != nil || !slices.Equal(plan.Snapshots, []int64{seq}) {
				t.Fatalf("plan %+v %v", plan, err)
			}
			if n, err := merge.Reprocess(ctx, s); err != nil || n != 1 {
				t.Fatalf("%d %v", n, err)
			}
			v := buildWith(t, s, old, a)
			if management(t, v, libssl) != merge.ManagementExcluded || management(t, v, "web-01\x1fopenssl\x1flibcrypto") != merge.ManagementManaged {
				t.Fatalf("after: libssl %s", management(t, v, libssl))
			}
			if x := v.Merged.LegacyExclusions; len(x) != 1 || x[0].Seq != seq || x[0].NodeID != "web-01" || x[0].Excluded != 1 {
				t.Fatalf("what the policy left out when it was loaded: %+v", x)
			}
			if r := rows(t, s); !reflect.DeepEqual(r.Results, before.Results) {
				t.Fatalf("the source identity changed: %+v", r.Results)
			}
		})
	}
}

// IC-MG153 — **앞 판의 제외가 이제 흡수할 수 있는 관측이면 그렇게 알리고, 효력은 그대로 둔다(이슈 #15 결정 4).** 규칙 판이 달라 제외한
// 것은 그렇지 않다. 취소하면 흡수된다.
func TestOldExclusionsAreKeptAndMarkedAbsorbable(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg153")
			led := ledgerIn(t, o)
			s := k.open(t, o)
			ingestUnder(t, led, "a", policyFile(t, ruleGnu), opensslResult("web-01", 1700000100, "libssl"))
			seq := lastSeq(t, led, "web-01")
			other := excludable(t, led, "b", opensslResult("web-01", 1700000050, "libssl"))
			e := &merge.Excluder{Store: s, Ledger: led}
			mustExclude(t, e, other)
			obs, err := led.Observation(seq)
			if err != nil {
				t.Fatal(err)
			}
			old := rows(t, s).AbsorbExclusions[0]
			old.Seq, old.ObservationSeq, old.ObservationKey = 0, seq, obs.ObservationKey
			old.ObservedProcessingKey, old.ObservedRuleset, old.NotReproduced = obs.ProcessingKey, obs.RulesetVersion, merge.ReasonNoPolicy
			was, err := s.ExcludeObservation(ctx, "web-01", func(*merge.Rows) (merge.AbsorbExclusion, error) { return old, nil })
			if err != nil {
				t.Fatal(err)
			}
			u := build(t, s, led).Upstream[0]
			if len(u.Unabsorbed) != 0 || len(u.AbsorbExclusions) != 2 {
				t.Fatalf("both stay in effect: %+v", u)
			}
			for _, x := range u.AbsorbExclusions {
				if x.Absorbable != (x.ObservationSeq == seq) {
					t.Fatalf("observation %d absorbable %v", x.ObservationSeq, x.Absorbable)
				}
			}
			if _, err := e.Cancel(ctx, was.Seq, "kim", "it can be absorbed now"); err != nil {
				t.Fatal(err)
			}
			if oc := mustAbsorb(t, &merge.Absorber{Store: s, Ledger: led}, seq); !oc.Absorbed || !oc.Reproduced {
				t.Fatalf("after the cancellation: %+v", oc)
			}
		})
	}
}

// captureStore — 저장소에 쓰려던 흡수와 재처리를 잡아 두고 쓰지 않는다.
type captureStore struct {
	merge.Store
	items  []merge.ReprocessItem
	absorb *merge.AbsorbInput
}

func (c *captureStore) Reprocess(_ context.Context, items []merge.ReprocessItem) (int, error) {
	c.items = items
	return len(items), nil
}

func (c *captureStore) Absorb(_ context.Context, in *merge.AbsorbInput) (bool, error) {
	c.absorb = in
	return true, nil
}

// IC-MG162 — **처리 연결은 그 관측을 통째로 처리했을 때만 남는다(이슈 #15 검토).** 저장소가 쓰는 트랜잭션 안에서 흡수 기록 · 관측의 원천
// 결과와 견준다. 원천 결과 둘 가운데 하나만 처리한 것, 다른 관측의 원천 결과, 같은 원천을 두 번 적은 것, 다른 규칙 판의 처리 키나 처리
// 기록, 출처 있는 관측의 알 수 없는 제외 수, 처리할 수 없는 규칙 판의 관측을 거절하고 아무것도 쓰지 않는다. 앞의 맞는 관측까지 함께
// 되돌리며, 그 관측은 재처리 대상으로 남는다. 흡수도 원천 결과 일부만 처리한 채 연결을 남기지 못한다.
func TestReprocessingCoversTheWholeObservation(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg162")
			ab := &merge.Absorber{Store: s, Ledger: led}
			put := func(prefix string, rs ...result) int64 {
				ingestUnder(t, led, prefix, merge.Policy{}, rs...)
				seq := lastSeq(t, led, "web-01")
				absorbV043(t, ab, seq, true)
				return seq
			}
			one := put("a", opensslResult("web-01", 1700000100, "libssl"))
			two := put("b", opensslResult("web-01", 1700000200, "libssl", "libcrypto"), jvmResult("web-01", 1700000200, "systemd", "shop"))
			other := excludable(t, led, "x", opensslResult("web-01", 1700000300, "libssl"))
			absorbV043(t, ab, other, true)
			before := rows(t, s)

			capture := func() (merge.ReprocessItem, merge.ReprocessItem) {
				t.Helper()
				c := &captureStore{Store: s}
				if n, err := merge.Reprocess(ctx, c); err != nil || n != 2 || c.items[0].Link.Seq != one || c.items[1].Link.Seq != two {
					t.Fatalf("%d %v", n, err)
				}
				return c.items[0], c.items[1]
			}
			only := func(it merge.ReprocessItem, src merge.SourceID) merge.ReprocessItem {
				it.Processing = slices.DeleteFunc(slices.Clone(it.Processing), func(x merge.ProcessingRecord) bool { return x.Source != src })
				it.Detections = slices.DeleteFunc(slices.Clone(it.Detections), func(x merge.DetectionRecord) bool { return x.Source != src })
				return it
			}
			for name, broken := range map[string]func(good, it merge.ReprocessItem) merge.ReprocessItem{
				"원천 둘 가운데 하나만": func(_, it merge.ReprocessItem) merge.ReprocessItem { return only(it, it.Processing[0].Source) },
				"다른 관측의 원천": func(good, it merge.ReprocessItem) merge.ReprocessItem {
					it.Processing = append(slices.Clone(it.Processing), good.Processing...)
					it.Detections = append(slices.Clone(it.Detections), good.Detections...)
					return it
				},
				"하나를 다른 관측의 원천으로 바꿈": func(good, it merge.ReprocessItem) merge.ReprocessItem {
					it = only(it, it.Processing[0].Source)
					it.Processing = append(it.Processing, good.Processing...)
					it.Detections = append(it.Detections, good.Detections...)
					return it
				},
				"같은 원천을 두 번": func(_, it merge.ReprocessItem) merge.ReprocessItem {
					it.Processing = []merge.ProcessingRecord{it.Processing[0], it.Processing[0]}
					it.Detections = only(it, it.Processing[0].Source).Detections
					return it
				},
				"다른 규칙 판의 처리 키": func(_, it merge.ReprocessItem) merge.ReprocessItem {
					pk := merge.UnfilteredKey(oldRuleset)
					it.Link.ProcessingKey = pk
					it.Processing, it.Detections = slices.Clone(it.Processing), slices.Clone(it.Detections)
					for i := range it.Processing {
						it.Processing[i].ProcessingKey = pk
					}
					for i := range it.Detections {
						it.Detections[i].ProcessingKey = pk
					}
					return it
				},
				"처리 기록의 규칙 판": func(_, it merge.ReprocessItem) merge.ReprocessItem {
					it.Processing = slices.Clone(it.Processing)
					it.Processing[1].Ruleset = oldRuleset
					return it
				},
				"알 수 없는 제외 수": func(_, it merge.ReprocessItem) merge.ReprocessItem {
					it.Link.UnknownExcluded = 1
					return it
				},
				"처리할 수 없는 규칙 판의 관측": func(good, _ merge.ReprocessItem) merge.ReprocessItem {
					good.Link.Seq = other
					return good
				},
			} {
				good, it := capture()
				if n, err := s.Reprocess(ctx, []merge.ReprocessItem{good, broken(good, it)}); !errors.Is(err, merge.ErrInvalid) || n != 0 {
					t.Fatalf("%s: %d %v", name, n, err)
				}
				if !reflect.DeepEqual(rows(t, s), before) {
					t.Fatalf("%s: a refused reprocessing left records", name)
				}
			}
			if n, err := merge.Reprocess(ctx, s); err != nil || n != 2 {
				t.Fatalf("both should still be there to reprocess: %d %v", n, err)
			}

			ingestUnder(t, led, "c", merge.Policy{}, opensslResult("web-01", 1700000400, "libssl"), jvmResult("web-01", 1700000400, "systemd", "shop"))
			seq := lastSeq(t, led, "web-01")
			c := &captureStore{Store: s}
			if _, err := (&merge.Absorber{Store: c, Ledger: led}).Absorb(ctx, seq); err != nil {
				t.Fatal(err)
			}
			whole := rows(t, s)
			in := *c.absorb
			it := only(merge.ReprocessItem{Processing: in.Processing, Detections: in.Detections}, in.Processing[0].Source)
			in.Processing, in.Detections = it.Processing, it.Detections
			if _, err := s.Absorb(ctx, &in); !errors.Is(err, merge.ErrInvalid) || !reflect.DeepEqual(rows(t, s), whole) {
				t.Fatalf("an absorption that processes a part of its sources: %v", err)
			}
		})
	}
}

// IC-MG163 — **재현은 재처리에 쓴 원문과 그 관측의 메타데이터를 같은 기준으로 가져온다(이슈 #15 검토).** 앞 판이 원문 없이 흡수한 관측(1)에
// 뒤에 원문을 채우고(2) 재처리하면(3), 1까지의 재현을 3으로 고정했을 때 검출과 함께 스냅샷 위치(저장된 v2 포함)도 지금 머지와 같고 「이력
// 필요」가 아니다. 재처리를 쓰지 않는 재현은 전과 같이 「이력 필요」이고 위치가 없다. 출처 없는 옛 관측은 지금 머지에서도 위치를 두지 않으며,
// 「이력 필요」는 같게 정해진다.
func TestReplayTakesObservationMetadataWithTheOriginals(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		for _, k := range storeKinds() {
			t.Run(fmt.Sprintf("%s legacy=%v", k.name, legacy), func(t *testing.T) {
				o := uniqOrg("mg163")
				led := ledgerIn(t, o)
				s := k.open(t, o)
				var l upLedger = led
				if legacy {
					l = legacyLedger{led}
				}
				ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
				seq := lastSeq(t, led, "web-01")
				ab := &merge.Absorber{Store: s, Ledger: l}
				absorbV043(t, ab, seq, false)
				if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
					t.Fatal(err)
				}
				if c := kinds(rows(t, s)); !slices.Equal(c, []merge.CommitKind{"absorb", "preserve", "reprocess"}) {
					t.Fatalf("ledger %v", c)
				}
				where := func(v *merge.View) (merge.Location, bool) {
					t.Helper()
					return v.LocationOf(item(t, v.Merged, libssl).Evidence[0].Detection)
				}
				now, ok := where(build(t, s, merge.Unreachable(l.Org(), merge.ErrHistoryUnreachable)))
				if ok == legacy || ok && (now.Digest == "" || now.DigestV2 == "") { // 출처 없는 옛 관측은 지금 머지에서도 위치를 두지 않는다
					t.Fatalf("the location in the latest merge: %+v %v", now, ok)
				}
				at := func(from, to, transition int64) *merge.View {
					t.Helper()
					v, err := merge.BuildRangeAt(ctx, s, from, to, transition, merge.FixedNodes(web01), merge.CurrentKeys(nil))
					if err != nil {
						t.Fatal(err)
					}
					return v.View
				}
				for _, to := range []int64{1, 2, 3} {
					v := at(1, to, 3)
					if got, located := where(v); located != ok || got != now || len(v.NeedsHistory) != 0 {
						t.Fatalf("to %d at the reprocessing: %+v %v, needs history %v", to, got, located, v.NeedsHistory)
					}
				}
				v := at(1, 1, 0)
				if _, ok := where(v); ok || !slices.Equal(v.NeedsHistory, []int64{seq}) {
					t.Fatalf("without the reprocessing: located %v, needs history %v", ok, v.NeedsHistory)
				}
			})
		}
	}
}
