// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

type memHistory struct{ *history.MemStore }

func (memHistory) Close() {}

type memMerge struct{ *merge.MemStore }

func (memMerge) Close() {}

// absorbWorld — 메모리 상류 이력과 머지 저장소를 흡수 명령에 끼운다. 연결 설정은 값만 채운다(쓰이지 않는다).
func absorbWorld(t *testing.T) (*history.MemStore, *merge.MemStore) {
	t.Helper()
	led, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	oh, os_, mh, ms, ts := openAbsorbHistory, openAbsorbStore, openMergedHistory, openMergedStore, transitionStore
	t.Cleanup(func() {
		openAbsorbHistory, openAbsorbStore, openMergedHistory, openMergedStore, transitionStore = oh, os_, mh, ms, ts
	})
	// 메모리 구현은 전환할 표가 없다.
	transitionStore = func(context.Context, string) (*merge.TransitionReport, error) { return &merge.TransitionReport{}, nil }
	openAbsorbHistory = func(_, orgName string) (absorbHistory, error) {
		if orgName != "local" {
			return nil, fmt.Errorf("unexpected organization %s", orgName)
		}
		return memHistory{led}, nil
	}
	openAbsorbStore = func(_ context.Context, _ string, o org.ID) (absorbStore, error) {
		if o != "local" {
			return nil, fmt.Errorf("unexpected organization %s", o)
		}
		return memMerge{st}, nil
	}
	// 머지 세션(열기 · 재검토 · 확정)은 같은 저장소를 조회 전용으로 연다. 메모리 구현에서는 같은 것을 준다.
	openMergedHistory, openMergedStore = openAbsorbHistory, openAbsorbStore
	useUpstream(t, led) // 결과 폴더 세션의 확정이 계획의 근거를 찾는 이력(이슈 #15)
	t.Setenv(upstream.DSNEnv, "test")
	t.Setenv(decision.DSNEnv, "test")
	usePolicy(t, st, "") // 활성화 기록이 있어야 머지를 읽는다(이슈 #15). 처음에는 정책 없음이다
	return led, st
}

// usePolicy — 정책 파일 path(비면 정책 없음)를 활성 정책으로 만든다. 처음이면 채택이고, 그다음부터는 자산 스코프 세션의 후보다.
func usePolicy(t *testing.T, st merge.Store, path string) merge.PolicyActivation {
	t.Helper()
	ctx := context.Background()
	in := merge.ActivationInput{Approver: "kim", Source: merge.ActivatedAdopt}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		in.Raw = raw
	}
	if list, err := st.PolicyActivations(ctx); err != nil {
		t.Fatal(err)
	} else if len(list) > 0 {
		in.Source, in.ScopeSession = merge.ActivatedCandidate, "scope-1"
	}
	a, _, err := st.ActivatePolicy(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// hostResult — 수집기가 자기 id로 보내고 봉투에 호스트명만 실은 openssl 결과.
func hostResult(node, fqdn string, sec int64) *discoveryv1.CollectionResult {
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "openssl-collector",
			CollectedAt: timestamppb.New(time.Unix(sec, 0).UTC()), Machine: &commonv1.MachineIdentity{Fqdn: fqdn},
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx: []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset",` +
			`"name":"libssl.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}]}`),
		CyclonedxSpecVersion: "1.6",
		Completeness:         &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
}

func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// IC-MG42 — **흡수 명령(설계안 5.11 둘째 단계).** 머지 저장소가 비어 있어도 봉투의 호스트명으로 선언 노드 web-01에 이어지는
// `node:ab12`를 찾아 흡수한다. 노드마다 새로 흡수한 수 · 이미 흡수된 수 · 재현하지 못한 수와 그 이유를 나눠 적는다. 정책을
// 주지 않아도 정책으로 적재한 관측을 처리하고(이슈 #15), 앞 규칙 판의 관측은 재현 실패로 보존되고 그렇게 적힌다. 정책 파일을 주면 쓰지
// 않는다고 알린다. 다시 돌리면 이미 흡수된 것으로 세고, 재현 실패를 재현으로 바꿔 적지 않는다. 연결 설정이 비면 그 이름을 알리고 아무것도 열지 않는다.
// 선언에 이어지는 노드가 상류에 없으면 멈춘다.
func TestAbsorbCommand(t *testing.T) {
	led, _ := absorbWorld(t)
	pol := writeFile(t, "asset-scope.csv", "action,runtime,lib,app_key,note\nexclude,openssl,libgnutls*,*,not managed\n")
	p, err := merge.LoadPolicy(pol)
	if err != nil {
		t.Fatal(err)
	}
	for i, in := range []struct {
		pol     *merge.Policy
		sec     int64
		ruleset string
	}{{nil, 1700000100, normalize.RulesetVersion}, {&p, 1700000200, normalize.RulesetVersion}, {nil, 1700000300, "pqcota-enrich/v3"}} {
		opt := ingest.IngestOptions{SnapshotPrefix: fmt.Sprint("a", i), RulesetVersion: in.ruleset, Store: led}
		if in.pol != nil {
			opt.AssetPolicy = in.pol.Policy
		}
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{hostResult("node:ab12", "web-01.corp.example", in.sec)}, opt); err != nil {
			t.Fatal(err)
		}
	}
	obs, err := led.Observations("node:ab12")
	if err != nil || len(obs) != 3 {
		t.Fatalf("observations %v %v", obs, err)
	}
	decl := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)

	var out bytes.Buffer
	if err := absorb(&out, decl, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"1 node(s) in the pqcota history link to the declaration",
		"node node:ab12: 3 newly absorbed · 0 already absorbed · 1 not reproduced",
		fmt.Sprintf("not reproduced (%s): observation %d - kept as a record; its detections are not in the merge", merge.ReasonRulesetDiffers, obs[2].Seq),
		"total: 3 newly absorbed · 0 already absorbed · 1 not reproduced",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}

	out.Reset()
	if err := absorb(&out, decl, []string{pol}, "local", ""); err != nil {
		t.Fatal(err)
	}
	got = out.String()
	for _, want := range []string{
		"the 1 policy file(s) given are not needed",
		"node node:ab12: 0 newly absorbed · 3 already absorbed · 1 not reproduced",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}

	t.Setenv(decision.DSNEnv, "")
	err = absorb(&out, decl, nil, "local", "")
	if err == nil || !strings.Contains(err.Error(), decision.DSNEnv) || strings.Contains(err.Error(), upstream.DSNEnv+" (") {
		t.Fatalf("a missing record store setting should be named alone: %v", err)
	}
	t.Setenv(decision.DSNEnv, "test")

	other := writeFile(t, "other.json", `{"scope":["mail-01"],"nodes":[{"name":"mail-01","ips":[]}]}`)
	if err := absorb(&out, other, nil, "local", ""); !errors.Is(err, ErrNoTargets) {
		t.Fatalf("no linked node: %v", err)
	}
	if err := absorb(&out, decl, nil, "local", "elsewhere"); err == nil || !errors.Is(err, upstream.ErrOrg) {
		t.Fatalf("another upstream organization: %v", err)
	}
}

// IC-MG65
func TestAbsorbLinksRunSourcesFromTheResultsFolder(t *testing.T) {
	led, st := absorbWorld(t)
	r := hostResult("node:ab12", "web-01.corp.example", 1700000100)
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r}, ingest.IngestOptions{SnapshotPrefix: "a",
		RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	decl := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)

	external := t.TempDir()
	var out bytes.Buffer
	if err := absorbWith(&out, decl, nil, "local", "", external); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "has no run record") {
		t.Fatalf("a folder without a run record:\n%s", out.String())
	}

	dir := t.TempDir()
	raw, err := protojson.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	record := func(state, files string) {
		t.Helper()
		m := `{"id":"run-9","state":"` + state + `","files":["web.json"],"nodes":[{"alias":"web","node":"node:ab12"` + files + `}]}`
		if err := os.WriteFile(filepath.Join(dir, ".pqcaton-run"), []byte(m), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ state, files, want string }{
		{"done", "", "the run record has no file digests"},
		{"incomplete", `,"files":[{"name":"web.json","sha256":"` + hex.EncodeToString(sum[:]) + `"}]`, "not done: nothing is linked"},
	} {
		record(c.state, c.files)
		out.Reset()
		if err := absorbWith(&out, decl, nil, "local", "", dir); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), c.want) || !strings.Contains(out.String(), "run sources: nothing linked") {
			t.Fatalf("%s record: missing %q in\n%s", c.state, c.want, out.String())
		}
	}
	record("done", `,"files":[{"name":"web.json","sha256":"`+hex.EncodeToString(sum[:])+`"}]`)
	for i, want := range []string{"run sources: 1 newly linked · 0 already linked (run run-9)", "run sources: 0 newly linked · 1 already linked"} {
		out.Reset()
		if err := absorbWith(&out, decl, nil, "local", "", dir); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) {
			t.Fatalf("run %d: missing %q in\n%s", i, want, out.String())
		}
	}
	rows, err := st.Rows(context.Background())
	if err != nil || len(rows.RunSources) != 1 || rows.RunSources[0].RunID != "run-9" || rows.RunSources[0].NodeID != "node:ab12" {
		t.Fatalf("run sources %+v %v", rows.RunSources, err)
	}
}
