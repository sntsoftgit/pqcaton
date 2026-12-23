// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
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
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// IC-MG135 — **보고서는 장부의 순번으로 과거 머지를 재현하고, 그 보고서로는 세션을 열지 못한다**(이슈 #13 요구 1 · 3 · 5).
// -merged -at N과 -timeline은 기록 저장소만 연다: PQCOTA_DSN이 없어도 되고 이력을 열지 않는다. -at은 어느 줄의 머지인지 · 식별 ·
// 이력을 읽지 않았다는 것 · 열람 전용이라는 것을 적고, 최신 순번이면 PQCOTA_DSN이 있을 때만 지금 머지와 견준다(없으면 그렇다고 적는다).
// 그 보고서는 review.FromReport · FromMerged · MergeRefOf가 ErrReplayReadOnly로 거절하고, 재현한 View로 report.FromMerge를 다시 불러
// 만든 보고서도 거절한다. 타임라인은 칸마다 식별과 장부 줄의 번호 · 종류 · 행 수 · 시각 · 대상을 적는다. 장부에 없는 순번은 거절한다.
// 출력에 연결 문자열은 나오지 않는다.
func TestReplayReport(t *testing.T) {
	const secret = "postgres://reader:s3cret-pass@db.internal:5432/pqcaton"
	t.Setenv(upstream.DSNEnv, "")
	t.Setenv(decision.DSNEnv, secret)
	led, st := replayStores(t)
	opened := 0
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	openMergedHistory = func(string, string) (mergedHistory, error) { opened++; return memHistory{led}, nil }
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }

	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	absorbAs(t, led, st, "web-01", "a", 1700000100)
	absorbAs(t, led, st, "web-01", "b", 1700000900)

	r, diff, notCompared, err := buildReplay(d, nil, "local", "", 1, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Replay == nil || r.Replay.At != 1 || r.Replay.Head != 2 || diff.Compared || notCompared != "" || opened != 0 {
		t.Fatalf("replay %+v diff %+v %q, history opened %d time(s)", r.Replay, diff, notCompared, opened)
	}
	var out bytes.Buffer
	printMerged(&out, r, "local", "", "declaration.json")
	printReplay(&out, r, diff, notCompared)
	got := out.String()
	for _, want := range []string{"Replay — the merge as of commit 1 of 2", "commit 1: absorb", "identity: organization local · commits 1-1 · ",
		"read-only", "the pqcota history is not read"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "not absorbed yet") || strings.Contains(got, "s3cret") || strings.Contains(got, "db.internal") {
		t.Fatalf("a replay should not report the history check, nor the connection string:\n%s", got)
	}

	// 열람 전용: 재현 보고서도, 재현한 View로 다시 만든 보고서도 세션의 근거가 되지 못한다.
	again, err := report.FromMerge(r.Merge, d)
	if err != nil {
		t.Fatal(err)
	}
	stripped := *again
	stripped.Replay = nil
	for name, res := range map[string]*report.Result{"replay": r, "rebuilt from its view": again, "without the field": &stripped} {
		if _, err := review.FromReport(res, d, "local"); !errors.Is(err, merge.ErrReplayReadOnly) {
			t.Fatalf("%s: a session: %v", name, err)
		}
		if _, err := review.FromMerged(res, d, "local", nil); !errors.Is(err, merge.ErrReplayReadOnly) {
			t.Fatalf("%s: a merged session: %v", name, err)
		}
		if _, err := review.MergeRefOf(res, d); !errors.Is(err, merge.ErrReplayReadOnly) {
			t.Fatalf("%s: a merge record: %v", name, err)
		}
	}

	// 최신 칸: PQCOTA_DSN이 없으면 견주지 않고 그렇다고 적는다. 있으면 지금 머지와 견준다.
	latest, diff, notCompared, err := buildReplay(d, nil, "local", "", 1, 2, nil)
	if err != nil || latest.Replay.At != 2 || diff.Compared || !strings.Contains(notCompared, upstream.DSNEnv) || opened != 0 {
		t.Fatalf("the latest commit without the history: %+v %q %v", diff, notCompared, err)
	}
	t.Setenv(upstream.DSNEnv, secret)
	if _, diff, notCompared, err := buildReplay(d, nil, "local", "", 1, 2, nil); err != nil || !diff.Compared || diff.Differs || notCompared != "" ||
		diff.CurrentVersion != latest.Replay.Version || opened != 1 {
		t.Fatalf("the latest commit: %+v %q %v", diff, notCompared, err)
	}
	t.Setenv(upstream.DSNEnv, "")
	if _, _, _, err := buildReplay(d, nil, "local", "", 1, 3, nil); !errors.Is(err, merge.ErrReplaySeq) {
		t.Fatalf("a commit past the ledger: %v", err)
	}

	tl, err := buildTimeline(d, nil, "local", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if s := tl.Slots[0]; s.Identity.DeclDigest == "" || s.Identity.PolicyDigest == "" || s.Identity.Seq != 2 {
		t.Fatalf("the slot identity %+v", s.Identity)
	}
	out.Reset()
	printTimeline(&out, tl, "declaration.json", "local")
	got = out.String()
	for _, want := range []string{"the ledger ends at commit 2", "slot 2-2", "identity: organization local · commits 1-2 · ",
		"commit 2 absorb, ", " · nodes web-01 · observations 2", "-timeline -before 2 declaration.json"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if opened != 1 {
		t.Fatalf("the timeline opened the history")
	}
}

// IC-MG136 — **재현의 대상 노드는 그 순번까지의 기록으로 고른다.** 나중에 흡수한 결과가 선언 노드의 새 별칭(수집기 id)을 들고 와도,
// 앞 순번의 재현 · 식별 · 타임라인 칸은 그대로이고, 새 별칭은 그 뒤 순번부터 대상에 든다.
func TestReplayTargetsComeFromTheRecordsThen(t *testing.T) {
	t.Setenv(upstream.DSNEnv, "")
	t.Setenv(decision.DSNEnv, "test")
	led, st := replayStores(t)
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }

	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	absorbAs(t, led, st, "web-01", "a", 1700000100)
	before, _, _, err := buildReplay(d, nil, "local", "", 1, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	tl0, err := buildTimeline(d, nil, "local", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	absorbAs(t, led, st, "node:ab12", "b", 1700000900) // fqdn web-01: 선언 노드의 새 별칭

	after, _, _, err := buildReplay(d, nil, "local", "", 1, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if after.Replay.Version != before.Replay.Version || !reflect.DeepEqual(after.Replay.Identity, before.Replay.Identity) {
		t.Fatalf("commit 1 changed after a later absorb: %+v → %+v", before.Replay.Identity, after.Replay.Identity)
	}
	second, _, _, err := buildReplay(d, nil, "local", "", 1, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second.Replay.Identity.Nodes, []string{"node:ab12", "web-01"}) {
		t.Fatalf("commit 2 targets %v", second.Replay.Identity.Nodes)
	}
	tl, err := buildTimeline(d, nil, "local", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(tl.Slots); n != 2 || !reflect.DeepEqual(tl.Slots[1].Identity, tl0.Slots[0].Identity) || tl.Slots[1].Version != tl0.Slots[0].Version {
		t.Fatalf("the earlier slot changed: %+v → %+v", tl0.Slots, tl.Slots)
	}
}

// IC-MG137 — **최신 칸은 같은 장부 순번의 지금 머지와만 견준다.** 재현한 뒤 지금 머지를 만들기 전에 다른 흡수가 커밋되면(여기서는
// 이력을 여는 사이), 버전 차이를 이력의 영향으로 적지 않고 견주지 않았다고 두 순번과 함께 알린다.
func TestReplayIsNotComparedAcrossCommits(t *testing.T) {
	t.Setenv(upstream.DSNEnv, "test")
	t.Setenv(decision.DSNEnv, "test")
	led, st := replayStores(t)
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }
	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	absorbAs(t, led, st, "web-01", "a", 1700000100)

	openMergedHistory = func(string, string) (mergedHistory, error) {
		absorbAs(t, led, st, "web-01", "b", 1700000900) // 두 조회 사이의 흡수
		return memHistory{led}, nil
	}
	r, diff, notCompared, err := buildReplay(d, nil, "local", "", 1, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Compared || diff.Differs || !strings.Contains(notCompared, "from commit 1 to 2") {
		t.Fatalf("compared across commits: %+v %q", diff, notCompared)
	}
	var out bytes.Buffer
	printReplay(&out, r, diff, notCompared)
	if got := out.String(); !strings.Contains(got, "not compared with the latest merge: the ledger moved from commit 1 to 2") ||
		strings.Contains(got, "the latest merge differs") {
		t.Fatalf("the notice:\n%s", got)
	}

	// 다시 최신 순번을 재현하면 같은 순번끼리 견준다.
	openMergedHistory = func(string, string) (mergedHistory, error) { return memHistory{led}, nil }
	if _, diff, notCompared, err := buildReplay(d, nil, "local", "", 1, 2, nil); err != nil || !diff.Compared || diff.Differs || notCompared != "" {
		t.Fatalf("the same commit: %+v %q %v", diff, notCompared, err)
	}
}

// IC-MG145 — **-from S -at E는 구간의 기록만으로 재현하고, 지금 머지와 견주지 않는다**(이슈 #14 요구 2 · 4, 결정 5). PQCOTA_DSN이
// 있어도 이력을 열지 않는다. 보고서는 구간과 그 첫 줄 · 식별(commits S-E)을 적고, 제거 · 반영 제외는 끝 순번 기준이라고 밝힌다. 그
// 보고서로는 세션을 열지 못한다. -from 1은 지금처럼 최신 칸을 지금 머지와 견준다.
func TestReplayRangeReport(t *testing.T) {
	t.Setenv(upstream.DSNEnv, "test")
	t.Setenv(decision.DSNEnv, "test")
	led, st := replayStores(t)
	opened := 0
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	openMergedHistory = func(string, string) (mergedHistory, error) { opened++; return memHistory{led}, nil }
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }
	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
	absorbAs(t, led, st, "web-01", "a", 1700000100)
	absorbAs(t, led, st, "web-01", "b", 1700000900)

	r, diff, notCompared, err := buildReplay(d, nil, "local", "", 2, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Replay.From != 2 || r.Replay.At != 2 || diff.Compared || notCompared != "" || opened != 0 {
		t.Fatalf("range %+v diff %+v %q, history opened %d time(s)", r.Replay.Identity, diff, notCompared, opened)
	}
	var out bytes.Buffer
	printReplay(&out, r, diff, notCompared)
	got := out.String()
	for _, want := range []string{"the merge of commits 2 to 2 (the ledger ends at 2)", "from commit 2: absorb",
		"identity: organization local · commits 2-2 · ", "apply as they stood at the last commit", "read-only"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in\n%s", want, got)
		}
	}
	if _, err := review.FromReport(r, d, "local"); !errors.Is(err, merge.ErrReplayReadOnly) {
		t.Fatalf("a session from a range replay: %v", err)
	}
	if _, diff, _, err := buildReplay(d, nil, "local", "", 1, 2, nil); err != nil || !diff.Compared || opened != 1 {
		t.Fatalf("from 1: %+v %v (opened %d)", diff, err, opened)
	}
	if _, _, _, err := buildReplay(d, nil, "local", "", 3, 2, nil); !errors.Is(err, merge.ErrReplaySeq) {
		t.Fatalf("from past the end: %v", err)
	}
}

func replayStores(t *testing.T) (*history.MemStore, *merge.MemStore) {
	t.Helper()
	led, err := history.NewMemStoreIn("local")
	if err != nil {
		t.Fatal(err)
	}
	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	return led, st
}

// absorbAs — 수집기 id가 node이고 fqdn이 web-01인 빈 결과를 적재해 흡수한다.
func absorbAs(t *testing.T, led *history.MemStore, st *merge.MemStore, node, prefix string, at int64) {
	t.Helper()
	res := &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "openssl-collector",
			CollectedAt: timestamppb.New(time.Unix(at, 0).UTC()), Machine: &commonv1.MachineIdentity{Fqdn: "web-01"},
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{res}, ingest.IngestOptions{
		SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations(node)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&merge.Absorber{Store: st, Ledger: led}).Absorb(context.Background(), obs[len(obs)-1].Seq); err != nil {
		t.Fatal(err)
	}
}

// IC-MG161 — **-transition은 재현의 재처리 순번을 고정한다(이슈 #15 결정 2).** 앞 판이 처리하지 못한 관측을 재처리하면, 고정하지 않은
// 재현은 마지막 재처리로 읽고 그 순번을 적는다. 0을 주면 재처리하기 전의 꼴로 읽는다. 재처리 커밋이 아닌 순번은 거절한다. 고정한 재현은
// 지금 머지와 견주지 않고 그 까닭을 적는다.
func TestReplayTransitionOption(t *testing.T) {
	ctx := context.Background()
	t.Setenv(upstream.DSNEnv, "")
	t.Setenv(decision.DSNEnv, "test")
	led, first := replayStores(t)
	absorbAs(t, led, first, "web-01", "a", 1700000100)
	// 앞 판이 맞는 정책 없이 흡수한 꼴로 옮긴다: 원문은 있고 처리 기록은 없다.
	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&merge.Absorber{Store: unmatched{st}, Ledger: led}).AbsorbNode(ctx, "web-01"); err != nil {
		t.Fatal(err)
	}
	if n, err := merge.Reprocess(ctx, st); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	oh, os_ := openMergedHistory, openMergedStore
	t.Cleanup(func() { openMergedHistory, openMergedStore = oh, os_ })
	openMergedStore = func(context.Context, string, org.ID) (mergedStore, error) { return memMerge{st}, nil }
	d := decl.Declaration{Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}

	r, _, _, err := buildReplay(d, nil, "local", "", 1, 1, nil)
	if err != nil || r.Replay.Identity.Transition != 2 || len(r.Merge.Merged.Unprocessed) != 0 {
		t.Fatalf("the default: %v %+v", err, r)
	}
	var out bytes.Buffer
	printReplay(&out, r, report.ReplayDiff{}, "")
	if !strings.Contains(out.String(), "-transition 2 gives this replay again") {
		t.Fatalf("the reprocessing is not named:\n%s", out.String())
	}
	zero, one, two := int64(0), int64(1), int64(2)
	r0, _, _, err := buildReplay(d, nil, "local", "", 1, 1, &zero)
	if err != nil || r0.Replay.Identity.Transition != 0 || len(r0.Merge.Merged.Unprocessed) != 1 {
		t.Fatalf("without the reprocessing: %v", err)
	}
	r2, _, why, err := buildReplay(d, nil, "local", "", 1, 2, &two)
	if err != nil || !strings.Contains(why, "fixed to reprocessing commit 2") || r2.Replay.Identity.Transition != 2 {
		t.Fatalf("fixed: %v %q", err, why)
	}
	if _, _, _, err := buildReplay(d, nil, "local", "", 1, 1, &one); !errors.Is(err, merge.ErrReplaySeq) {
		t.Fatalf("a commit that is not a reprocess: %v", err)
	}
}

// unmatched — 흡수를 앞 판이 맞는 정책 없이 흡수한 꼴로 쓴다.
type unmatched struct{ *merge.MemStore }

func (s unmatched) Absorb(ctx context.Context, in *merge.AbsorbInput) (bool, error) {
	in.Absorption.Reproduced, in.Absorption.Reason = false, merge.ReasonNoPolicy
	in.Processing, in.Detections = nil, nil
	return s.MemStore.Absorb(ctx, in)
}
