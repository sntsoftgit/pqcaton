// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

func workNode(t *testing.T, l merge.WorkLedger, pol merge.Policy, rs ...*discoveryv1.CollectionResult) merge.WorkNode {
	t.Helper()
	nodes, skipped, err := merge.WorkFolder(l, rs, pol.Policy)
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || len(skipped) != 0 {
		t.Fatalf("want one node and nothing skipped, got %d nodes, skipped %v", len(nodes), skipped)
	}
	return nodes[0]
}

// IC-MG59
func TestWorkFolderSetIsLoadedOnlyWhenOneObservationProcessedItAll(t *testing.T) {
	o := org.ID("wf-a")
	led := ledgerIn(t, o)
	pol := policyFile(t, ruleSSL, ruleGnu)
	a := opensslResult("web-01", 1700000100, "libcrypto")
	b := netResult("web-01", 1700000200, "10.0.0.2", 5432)
	c := opensslResult("web-01", 1700000300, "libcrypto", "libssl")

	// 아무것도 적재하지 않았다: 미적재, 결과마다 미저장, 항목은 미적재 근거로.
	n := workNode(t, led, pol, a, b)
	if n.Status != merge.LoadNotLoaded || n.Freshness != merge.FreshNoHistory || len(n.Pending) == 0 {
		t.Fatalf("nothing loaded: %+v", n)
	}
	for _, w := range n.Results {
		if w.Stored {
			t.Fatalf("result %s reported stored", w.Source)
		}
	}
	if n.Pending[0].ProcessingKey != merge.UnfilteredKey(normalize.RulesetVersion) {
		t.Fatal("pending evidence does not carry the current processing condition")
	}

	sources := func(n merge.WorkNode) map[merge.SourceID]bool {
		got := map[merge.SourceID]bool{}
		for _, d := range n.Pending {
			if d.ProcessingKey != merge.UnfilteredKey(normalize.RulesetVersion) {
				t.Fatalf("pending evidence under %s", d.ProcessingKey)
			}
			got[d.Source] = true
		}
		return got
	}
	// A와 B를 각각 다른 관측으로 적재했다: 둘 다 저장됐지만 {A, B}를 처리한 관측은 없다. 저장 여부와 따로, 두 결과의 항목이
	// 모두 미적재 근거다.
	ingestUnder(t, led, "a", pol, a)
	ingestUnder(t, led, "b", pol, b)
	n = workNode(t, led, pol, a, b)
	if n.Status != merge.LoadSourcesOnly || n.ObservationSeq != 0 || !reflect.DeepEqual(sources(n), map[merge.SourceID]bool{idOf(a): true, idOf(b): true}) {
		t.Fatalf("A and B in different observations: %+v", n)
	}
	for _, w := range n.Results {
		if !w.Stored {
			t.Fatalf("result %s reported unstored", w.Source)
		}
	}

	// {A, B}를 한 관측으로 적재했다: 적재됨. 파일 순서가 달라도, 같은 결과가 두 번 있어도 같은 관측 키다.
	ingestUnder(t, led, "ab", pol, a, b)
	want := lastSeq(t, led, "web-01")
	for _, rs := range [][]*discoveryv1.CollectionResult{{a, b}, {b, a}, {a, b, a}} {
		n = workNode(t, led, pol, rs...)
		if n.Status != merge.LoadLoaded || n.ObservationSeq != want || len(n.Pending) != 0 {
			t.Fatalf("set loaded in observation %d: %+v", want, n)
		}
	}

	// 적재한 정책과 지금 정책이 달라도, 정책이 없어도 적재된 것이다(이슈 #15): 머지는 적재 때의 정책을 쓰지 않는다.
	for _, other := range []merge.Policy{policyFile(t, ruleGnu, ruleSSL), policyFile(t, ruleGnu), {}} {
		if n = workNode(t, led, other, a, b); n.Status != merge.LoadLoaded || n.ObservationSeq != want {
			t.Fatalf("another policy: %+v", n)
		}
	}

	// 저장 안 된 결과 하나가 섞이면 그 결과만 미저장이다. {A, B, C}를 처리한 관측이 없으므로 세 결과의 항목이 모두 미적재 근거다.
	n = workNode(t, led, pol, a, b, c)
	if n.Status != merge.LoadSourcesOnly || !reflect.DeepEqual(sources(n), map[merge.SourceID]bool{idOf(a): true, idOf(b): true, idOf(c): true}) {
		t.Fatalf("a new result joined: %+v", n)
	}
	for _, w := range n.Results {
		if w.Stored != (w.Source != idOf(c)) {
			t.Fatalf("stored flags: %+v", n.Results)
		}
	}
}

// IC-MG60
func TestWorkFolderOnLegacyHistoryIsUnverifiable(t *testing.T) {
	// 상류 메모리 원장은 출처 없는 적재를 행으로 남기지 않는다. 옛 관측 행은 Postgres 원장에서만 생긴다.
	up := pairs()[1].ledger(t, uniqOrg("wf-b"))
	led, ok := up.(merge.WorkLedger)
	if !ok {
		t.Fatal("the Postgres ledger is not a WorkLedger")
	}
	pol := policyFile(t)
	a := opensslResult("web-01", 1700000100, "libcrypto")
	appendLegacy(t, up, a)
	n := workNode(t, led, pol, a)
	if n.Status != merge.LoadUnverifiable || !n.SameContent {
		t.Fatalf("same content on legacy history: %+v", n)
	}
	if n.Freshness != merge.FreshIncomparable {
		t.Fatalf("legacy history has no collection time: %s", n.Freshness)
	}
	n = workNode(t, led, pol, opensslResult("web-01", 1700000100, "libgnutls"))
	if n.Status != merge.LoadUnverifiable || n.SameContent {
		t.Fatalf("different content on legacy history: %+v", n)
	}
}

// IC-MG61
func TestWorkFolderFreshness(t *testing.T) {
	led := ledgerIn(t, "wf-c")
	pol := policyFile(t)
	ingestUnder(t, led, "new", pol, opensslResult("web-01", 1700000500, "libcrypto"))

	if n := workNode(t, led, pol, opensslResult("web-01", 1700000100, "libcrypto")); n.Freshness != merge.FreshOlder {
		t.Fatalf("older work folder: %+v", n)
	}
	if n := workNode(t, led, pol, opensslResult("web-01", 1700000900, "libcrypto")); n.Freshness != merge.FreshNotOlder {
		t.Fatalf("newer work folder: %+v", n)
	}
	noTime := opensslResult("web-01", 1700000900, "libcrypto")
	noTime.Envelope.CollectedAt = nil
	if n := workNode(t, led, pol, noTime); n.Freshness != merge.FreshIncomparable {
		t.Fatalf("work folder without a collection time: %+v", n)
	}

	// 한 노드 안에 오래된 결과와 새 결과가 섞였다: 이력에 OpenSSL(500)과 배포본 pay의 JVM(300)이 있고, 폴더에는 OpenSSL(100) ·
	// pay JVM(900) · 이력에 없는 배포본 batch JVM(900)이 있다. 노드의 가장 늦은 시각(900)만 보면 「오래되지 않음」이지만, OpenSSL
	// 단위는 이력보다 오래됐다.
	ingestUnder(t, led, "jvm", pol, jvmResult("web-01", 1700000300, "systemd-unit", "pay.service"))
	n := workNode(t, led, pol, opensslResult("web-01", 1700000100, "libcrypto"),
		jvmResult("web-01", 1700000900, "systemd-unit", "pay.service"), jvmResult("web-01", 1700000900, "systemd-unit", "batch.service"))
	if n.Freshness != merge.FreshOlder || n.NewestNs <= n.HistoryNewestNs {
		t.Fatalf("mixed node: %+v", n)
	}
	got := map[string]merge.Freshness{}
	for _, u := range n.Units {
		got[u.UnitKey] = u.Freshness
	}
	want := map[string]merge.Freshness{
		"openssl-collector":                        merge.FreshOlder,
		"jvm-collector/systemd-unit/pay.service":   merge.FreshNotOlder,
		"jvm-collector/systemd-unit/batch.service": merge.FreshNoHistory,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("units %v, want %v", got, want)
	}
}

// IC-MG62
func TestUnloadedBeforeObservingAndMode(t *testing.T) {
	led := ledgerIn(t, "wf-d")
	pol := policyFile(t)
	a := opensslResult("web-01", 1700000100, "libcrypto")
	b := opensslResult("db-01", 1700000100, "libcrypto")
	ingestUnder(t, led, "a", pol, a)

	// 디렉터리에서 읽어도 같다.
	dir := t.TempDir()
	for i, r := range []*discoveryv1.CollectionResult{a, b} {
		raw, err := protojson.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, []string{"a.json", "b.json"}[i]), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	nodes, skipped, err := merge.WorkFolderDir(led, dir, pol.Policy)
	if err != nil || len(skipped) != 0 || len(nodes) != 2 {
		t.Fatalf("reading the folder: %d nodes, skipped %v, %v", len(nodes), skipped, err)
	}
	got := merge.Unloaded(nodes, []string{"WEB-01", "DB-01", "app-01"})
	if len(got) != 1 || got[0].NodeID != "db-01" {
		t.Fatalf("want only db-01 to warn, got %+v", got)
	}
	if got := merge.Unloaded(nodes, []string{"web-01"}); len(got) != 0 {
		t.Fatalf("a loaded node warned: %+v", got)
	}

	env := map[string]string{upstream.DSNEnv: "x"}
	m := merge.ModeFrom(func(k string) string { return env[k] })
	if m.Enabled || !reflect.DeepEqual(m.Missing, []string{decision.DSNEnv}) {
		t.Fatalf("record store missing: %+v", m)
	}
	env[decision.DSNEnv] = "y"
	if m := merge.ModeFrom(func(k string) string { return env[k] }); !m.Enabled || len(m.Missing) != 0 {
		t.Fatalf("both set: %+v", m)
	}
	if m := merge.ModeFrom(func(string) string { return "" }); !reflect.DeepEqual(m.Missing, []string{upstream.DSNEnv, decision.DSNEnv}) {
		t.Fatalf("nothing set: %+v", m)
	}
}

// IC-MG105 — 같은 결과를 조건 X → Y → X로 적재하면 마지막 X는 되돌림 관측이다(pqcota v0.28.0부터 키는 직전 관측의 키로 만든다).
// 작업 폴더는 그 되돌림 관측을 X의 적재로 보고, 첫 X가 아니라 가장 늦은 관측의 번호를 낸다.
func TestWorkFolderFindsReturnObservation(t *testing.T) {
	o := org.ID("wf-return")
	led := ledgerIn(t, o)
	x := policyFile(t, ruleSSL, ruleGnu)
	y := policyFile(t, ruleGnu, ruleSSL)
	a := opensslResult("web-01", 1700000100, "libcrypto")

	ingestUnder(t, led, "x1", x, a)
	first := lastSeq(t, led, "web-01")
	ingestUnder(t, led, "y", y, a)
	ingestUnder(t, led, "x2", x, a)
	back := lastSeq(t, led, "web-01")
	if back == first {
		t.Fatal("going back to X did not make a new observation")
	}
	if n := workNode(t, led, x, a); n.Status != merge.LoadLoaded || n.ObservationSeq != back {
		t.Fatalf("want loaded in the return observation %d (first X was %d): %+v", back, first, n)
	}
}

// prunedSources — 관측 목록을 읽은 뒤 상류가 원천을 정리해, 원천 조회가 앞의 keep개만 내는 원장.
type prunedSources struct {
	merge.WorkLedger
	keep int
}

func (p prunedSources) ObservationSources(seq int64) ([]history.SourceResult, error) {
	l, err := p.WorkLedger.ObservationSources(seq)
	return l[:min(p.keep, len(l))], err
}

// IC-MG185 — **작업 폴더의 묶음은 조회한 원천 집합과 정확히 같을 때만 적재됨이다(이슈 #15 3단계 검토).** 관측에는 원천이 둘이라고 적혀 있어도 조회가
// 비었거나 하나만 내면 적재됨이 아니고, 항목이 미적재 근거로 나온다. 둘 다 내면 적재됨이다.
func TestWorkFolderComparesTheWholeSourceSet(t *testing.T) {
	led := ledgerIn(t, "wf-pruned")
	pol := policyFile(t)
	a := opensslResult("web-01", 1700000100, "libcrypto")
	b := netResult("web-01", 1700000200, "10.0.0.2", 5432)
	ingestUnder(t, led, "ab", pol, a, b)
	seq := lastSeq(t, led, "web-01")
	for keep := range 3 {
		n := workNode(t, prunedSources{led, keep}, pol, a, b)
		if loaded := n.Status == merge.LoadLoaded && n.ObservationSeq == seq && len(n.Pending) == 0; loaded != (keep == 2) {
			t.Errorf("%d of 2 sources read: %+v", keep, n)
		}
		if keep < 2 && (n.Status != merge.LoadSourcesOnly || n.ObservationSeq != 0 || len(n.Pending) == 0) {
			t.Errorf("%d of 2 sources read: %+v", keep, n)
		}
	}
}
