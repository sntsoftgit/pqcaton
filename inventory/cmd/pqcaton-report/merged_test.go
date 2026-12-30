// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

type memHistory struct{ *history.MemStore }

func (memHistory) Close() {}

type memMerge struct{ *merge.MemStore }

func (memMerge) Close() {}

// IC-MG43 — **머지 보고서는 명시해 고르고, 흡수하지 않으며, 흡수를 안내한다(설계안 5.11 결정 3 · 둘째 단계).** -merged의 위치
// 인자는 선언 하나다: 결과 폴더를 함께 주거나 폴더를 주면 거절한다. 연결 설정이 비면 빠진 이름을 모두 알린다. 흡수하지 않은
// 관측이 있으면 보고서는 그것을 흡수하지 않고, 조직 · 대상 노드 · 정책과 흡수 명령을 안내한다. 안내와 보고서 어디에도 연결
// 문자열(비밀번호 포함)은 나오지 않는다.
func TestMergedReport(t *testing.T) {
	dir := t.TempDir()
	if err := mergedArgs([]string{dir, "declaration.json"}); !errors.Is(err, errMergedArgs) {
		t.Fatalf("a results folder with -merged: %v", err)
	}
	if err := mergedArgs([]string{dir}); !errors.Is(err, errMergedArgs) {
		t.Fatalf("a folder as the declaration: %v", err)
	}
	if err := mergedArgs([]string{"declaration.json"}); err != nil {
		t.Fatal(err)
	}

	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	t.Setenv(upstream.DSNEnv, "")
	t.Setenv(decision.DSNEnv, "")
	if _, _, err := buildMerged(d, policyArgs{}, "local", ""); err == nil ||
		!strings.Contains(err.Error(), upstream.DSNEnv) || !strings.Contains(err.Error(), decision.DSNEnv) {
		t.Fatalf("both missing settings should be named: %v", err)
	}

	const secret = "postgres://reader:s3cret-pass@db.internal:5432/pqcaton"
	t.Setenv(upstream.DSNEnv, secret)
	t.Setenv(decision.DSNEnv, secret)
	led, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	activate(t, st, nil)
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	openMergedHistory = func(string, string) (mergedHistory, error) { return memHistory{led}, nil }
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }

	res := &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: "node:ab12", CollectorId: "openssl-collector",
			CollectedAt: timestamppb.New(time.Unix(1700000100, 0).UTC()), Machine: &commonv1.MachineIdentity{Fqdn: "web-01"},
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{res}, ingest.IngestOptions{
		SnapshotPrefix: "r", RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations("node:ab12")
	if err != nil || len(obs) != 1 {
		t.Fatalf("observations %v %v", obs, err)
	}
	r, _, err := buildMerged(d, policyArgs{}, "local", "")
	if err != nil {
		t.Fatal(err)
	}
	if rows, _ := st.Rows(context.Background()); len(rows.Absorptions) != 0 {
		t.Fatalf("the report must not absorb: %+v", rows.Absorptions)
	}
	var out bytes.Buffer
	printMerged(&out, r, activeIn(t, st), "local", "declaration.json")
	got := out.String()
	for _, want := range []string{
		"not absorbed yet",
		fmt.Sprintf("node node:ab12: observation %d", obs[0].Seq),
		"organization local, nodes above)",
		"pqcaton-decide absorb declaration.json -org local",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "s3cret") || strings.Contains(got, "db.internal") {
		t.Fatalf("the connection string leaked:\n%s", got)
	}
	if _, _, err := buildMerged(decl.Declaration{Org: "another"}, policyArgs{}, "local", ""); !errors.Is(err, report.ErrMergeOrg) {
		t.Fatalf("a declaration of another organization: %v", err)
	}
}

// IC-MG45 — **현재 처리 조건으로 처리하지 못한 결과를 결과마다 상태와 이유로 보인다.** 같은 결과를 쓴다.
// 조건은 규칙 판이다(이슈 #15). (가) 앞 판이 맞는 정책 없이 흡수한 기록이면 그 결과는 「복원 불가」(no-matching-policy)이고, 흡수하지
// 않은 관측이 없어도 「모두 처리했다」고 끝내지 않는다. (나) 앞 규칙 판으로 한 번, 지금 판으로 한 번 적재하고 앞의 것만 흡수하면
// 「현재 조건으로 흡수한 관측 없음, 상류에 있음」이다. (다) 앞 규칙 판으로만 적재했으면 「현재 조건으로 적재된 관측 없음」이다. 흡수 안내는 상류는 조회 권한, 기록 저장소는 쓰기 권한으로 나눠 적는다.
func TestMergedReportShowsUnprocessedResults(t *testing.T) {
	dir := t.TempDir()
	polFile := func(name, rule string) merge.Policy {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("action,runtime,lib,app_key,note\n"+rule), 0o644); err != nil {
			t.Fatal(err)
		}
		pol, err := merge.LoadPolicy(p)
		if err != nil {
			t.Fatal(err)
		}
		return pol
	}
	pP := polFile("p.csv", "exclude,openssl,libgnutls*,*,not managed\n")
	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	res := &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: "web-01", CollectorId: "openssl-collector",
			CollectedAt:     timestamppb.New(time.Unix(1700000100, 0).UTC()),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx: []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset",` +
			`"name":"libssl.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}]}`),
		CyclonedxSpecVersion: "1.6",
		Completeness:         &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
	t.Setenv(upstream.DSNEnv, "test")
	t.Setenv(decision.DSNEnv, "test")
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })

	// world — 상류에 같은 결과를 rulesets 차례로 적재하고, 첫 관측만 흡수한다. v043이면 앞 판이 맞는 정책 없이 흡수한 꼴로 쓴다.
	world := func(v043 bool, rulesets ...string) {
		t.Helper()
		led, err := history.NewMemStoreIn("local")
		if err != nil {
			t.Fatal(err)
		}
		for i, rs := range rulesets {
			opt := ingest.IngestOptions{SnapshotPrefix: fmt.Sprint("u", i), RulesetVersion: rs, Store: led, AssetPolicy: pP.Policy}
			if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{res}, opt); err != nil {
				t.Fatal(err)
			}
		}
		obs, err := led.Observations("web-01")
		if err != nil || len(obs) != len(rulesets) {
			t.Fatalf("observations %v %v", obs, err)
		}
		st, err := merge.NewMemStore(org.ID("local"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := (&merge.Absorber{Store: st, Ledger: led}).Absorb(context.Background(), obs[0].Seq); err != nil {
			t.Fatal(err)
		}
		if v043 {
			r, err := st.Rows(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			a := r.Absorptions[0]
			a.Reproduced, a.Reason = false, merge.ReasonNoPolicy
			if st, err = merge.NewMemStore(org.ID("local")); err != nil {
				t.Fatal(err)
			}
			in := &merge.AbsorbInput{Absorption: a, Sources: []merge.SourceID{r.Results[0].Source}, Results: r.Results}
			if _, err := st.Absorb(context.Background(), in); err != nil {
				t.Fatal(err)
			}
		}
		raw, err := os.ReadFile(pP.Path)
		if err != nil {
			t.Fatal(err)
		}
		activate(t, st, raw)
		openMergedHistory = func(string, string) (mergedHistory, error) { return memHistory{led}, nil }
		openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }
	}
	report := func(pol merge.Policy) string {
		t.Helper()
		r, active, err := buildMerged(d, policyArgs{file: pol.Path}, "local", "")
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		printMerged(&out, r, active, "local", "declaration.json")
		return out.String()
	}

	world(true, normalize.RulesetVersion)
	got := report(pP)
	for _, want := range []string{
		"results not processed under the current conditions: 1",
		"node web-01 · openssl-collector · result",
		"cannot be restored: absorbed, but its processing conditions were not reproduced (" + merge.ReasonNoPolicy + ")",
		"is absorbed, but the results listed above are not processed",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("(a) missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "absorbed and processed under the current conditions") {
		t.Fatalf("(a) must not say everything was processed:\n%s", got)
	}

	world(false, "pqcota-enrich/v3", normalize.RulesetVersion)
	got = report(pP)
	for _, want := range []string{
		"no observation absorbed under the current conditions; the pqcota history has one (absorb it)",
		upstream.DSNEnv + " needs an account that can read the pqcota history, " + decision.DSNEnv + " one that can write the pqcaton record store",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("(b) missing %q in\n%s", want, got)
		}
	}
	world(false, "pqcota-enrich/v3")
	if got = report(pP); !strings.Contains(got, "no observation loaded under the current conditions in the pqcota history") {
		t.Fatalf("(c) not loaded under the current conditions:\n%s", got)
	}
}

// IC-MG87 — 보고서는 제외한 관측을 미반영과 따로, 사유 · 판단 · 정리 여부와 함께 보이고, 모두 처리했다고 말할 때 제외를 뺀다고 밝힌다.
func TestMergedReportPrintsExclusions(t *testing.T) {
	status := func(seq, obs int64, j merge.StandInJudgment) merge.ExclusionStatus {
		return merge.ExclusionStatus{AbsorbExclusion: merge.AbsorbExclusion{Seq: seq, NodeID: "web-01", ObservationSeq: obs,
			NotReproduced: merge.ReasonNoPolicy, Operator: "ops", Reason: "the policy file is lost",
			Targets: []merge.ExclusionTarget{{UnitKey: "openssl-collector", Assets: 2, Judgment: merge.StandInJudgment{State: merge.StandInNone, Why: merge.StandWhyNoLater}}}},
			Now: []merge.StandInJudgment{j}}
	}
	r := &report.Result{Merge: &merge.View{Merged: &merge.Merged{}, Check: merge.UpstreamCheck{Checked: true}, Upstream: []merge.NodeView{{NodeID: "web-01",
		AbsorbExclusions: []merge.ExclusionStatus{status(1, 4, merge.StandInJudgment{State: merge.StandInLimited, Why: merge.StandWhyPartialUnknown})},
		PrunedExclusions: []merge.ExclusionStatus{status(2, 3, merge.StandInJudgment{State: merge.StandInNone, Why: merge.StandWhyNoLater})}}}}}
	var out bytes.Buffer
	printMerged(&out, r, &merge.ActivePolicy{}, "local", "declaration.json")
	got := out.String()
	for _, want := range []string{"1 in the pqcota history, 1 pruned since", "observation 4: no-matching-policy", "observation 3 (pruned)",
		"the policy file is lost", "[when excluded: none, no-later-result]", "except the excluded ones above"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "not absorbed yet") {
		t.Fatalf("an excluded observation is shown as unabsorbed:\n%s", got)
	}
}

// IC-MG91 — 이력이 교체되면 보고서는 그 이력을 쓰지 않고 기록 저장소만으로 머지를 보이며(버전 그대로, 이슈 #9), 미반영 확인을
// 「확인하지 못함」(history-mismatch)으로 두고 번호와 노드를 알린다. 「모두 흡수했다」고 하지 않고, 연결 문자열은 내지 않는다(이슈 #8).
func TestMergedReportOnAReplacedHistory(t *testing.T) {
	const secret = "postgres://reader:s3cret-pass@db.internal:5432/pqcaton"
	t.Setenv(upstream.DSNEnv, secret)
	t.Setenv(decision.DSNEnv, secret)
	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	history1 := func(sec int64) *history.MemStore {
		h, err := history.NewMemStoreIn("local")
		if err != nil {
			t.Fatal(err)
		}
		res := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{TargetNodeId: "web-01", CollectorId: "openssl-collector",
			CollectedAt: timestamppb.New(time.Unix(sec, 0).UTC())},
			CbomCyclonedx: []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`), CyclonedxSpecVersion: "1.6"}
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{res}, ingest.IngestOptions{SnapshotPrefix: "a",
			RulesetVersion: normalize.RulesetVersion, Store: h}); err != nil {
			t.Fatal(err)
		}
		return h
	}
	activate(t, st, nil)
	first := history1(1700000100)
	if _, err := (&merge.Absorber{Store: st, Ledger: first}).AbsorbNode(context.Background(), "web-01"); err != nil {
		t.Fatal(err)
	}
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	use := first
	openMergedHistory = func(_, _ string) (mergedHistory, error) { return memHistory{use}, nil }
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }
	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	if _, _, err := buildMerged(d, policyArgs{}, "local", ""); err != nil {
		t.Fatalf("the history it was absorbed from: %v", err)
	}
	want, _, err := buildMerged(d, policyArgs{}, "local", "")
	if err != nil {
		t.Fatal(err)
	}
	use = history1(1700000900)
	r, _, err := buildMerged(d, policyArgs{}, "local", "")
	if err != nil || r.UpstreamCheck().Class() != "history-mismatch" || r.Merge.Version != want.Merge.Version {
		t.Fatalf("a replaced history: %v", err)
	}
	var out bytes.Buffer
	printMerged(&out, r, activeIn(t, st), "local", "declaration.json")
	if got := out.String(); !strings.Contains(got, "could not be checked in the pqcota history (history-mismatch") ||
		!strings.Contains(got, "observation 1 is recorded for node web-01") || strings.Contains(got, "s3cret") ||
		strings.Contains(got, "every observation of the target nodes") {
		t.Fatalf("a replaced history:\n%s", got)
	}
}

// IC-R35(보고서) — 이름이 충돌해 잇지 못한 노드를 이름 · 선언 노드 · 할 일과 함께 적고, 없으면 아무것도 적지 않는다.
func TestReportPrintsNameConflicts(t *testing.T) {
	var out bytes.Buffer
	printNameConflicts(&out, &report.Result{})
	if out.Len() != 0 {
		t.Fatalf("no conflict: %q", out.String())
	}
	printNameConflicts(&out, &report.Result{NameConflicts: []report.NameConflict{{NodeID: "node:ab12",
		Claims: []report.NameClaim{{Name: "web-01.example", Node: "web-01"}, {Name: "web-02.example", Node: "web-02"}}}}})
	for _, want := range []string{"node name conflict — node:ab12: web-01.example → web-01, web-02.example → web-02", "observed_as of the right node"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %s", want, out.String())
		}
	}
}

// IC-MG182 — **결과 폴더 보고서는 정책이 어디에서 왔는지 적는다(이슈 #15 결정 9).** PQCATON_DSN이 없으면 파일의 정책이고 활성화한 정책이 아니라고
// 밝힌다. 있으면 활성 정책과 그 활성화 번호이고, 다른 파일을 주면 멈춘다. 활성화 기록이 없으면 파일로 물러서지 않고 멈춘다. 저장소의 연결
// 오류는 연결 정보를 싣지 않는다.
func TestResultsReportNamesThePolicySource(t *testing.T) {
	file := filepath.Join(t.TempDir(), "scope-assets.csv")
	if err := os.WriteFile(file, []byte("action,runtime,lib,app_key,note\nexclude,openssl,libssl*,*,\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(decision.DSNEnv, "")
	p, from, err := resultsPolicy(file, "local")
	if err != nil || len(p.Rules) != 1 || !strings.Contains(from, "file "+file) || !strings.Contains(from, "not an activated policy") {
		t.Fatalf("from the file: %+v %q %v", p, from, err)
	}
	if p, from, err = resultsPolicy("", "local"); err != nil || p != nil || !strings.Contains(from, "no file given") {
		t.Fatalf("no file: %+v %q %v", p, from, err)
	}

	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	was := openMergedStore
	t.Cleanup(func() { openMergedStore = was })
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }
	t.Setenv(decision.DSNEnv, "test")
	if _, _, err := resultsPolicy(file, "local"); !errors.Is(err, merge.ErrNoActivePolicy) {
		t.Fatalf("nothing activated: %v", err)
	}
	if _, _, err := st.ActivatePolicy(context.Background(), merge.ActivationInput{Approver: "kim", Source: merge.ActivatedAdopt}); err != nil {
		t.Fatal(err)
	}
	if p, from, err = resultsPolicy("", "local"); err != nil || p != nil || !strings.Contains(from, "activation 1 (approved by kim)") {
		t.Fatalf("active: %+v %q %v", p, from, err)
	}
	if _, _, err := resultsPolicy(file, "local"); !errors.Is(err, merge.ErrPolicyFileDiffers) {
		t.Fatalf("another file: %v", err)
	}
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) {
		return nil, errors.New("failed to connect to `host=10.9.9.9 user=secretuser`")
	}
	if _, _, err := resultsPolicy("", "local"); err == nil || strings.Contains(err.Error(), "secretuser") {
		t.Fatalf("unreachable: %v", err)
	}
}
