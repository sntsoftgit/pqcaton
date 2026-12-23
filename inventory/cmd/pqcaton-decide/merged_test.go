// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

// ingestHost — 상류 원장에 node 수집기의 결과 하나를 정책 없이 적재한다.
func ingestHost(t *testing.T, led *history.MemStore, prefix, node, fqdn string, sec int64) {
	t.Helper()
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{hostResult(node, fqdn, sec)},
		ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
}

// IC-MG48 — **머지 기반 세션 열기(설계안 5.11 셋째 단계).** 흡수한 관측으로 연 세션은 머지 버전 · 선언 지문 · 처리 조건 ·
// 대상 노드(선언 이름과 그에 이어진 상류 id) · 근거 계산식 판(merge-v1)을 들고, 정책 지문은 결과 폴더 세션과 같은 규칙으로 실린다. 항목은 머지 보고서가 대조한
// 것 그대로다(미선언 libssl). 세션 파일은 읽고 쓴 뒤에도 같은 기록을 든다. 결과 폴더나 이 기계의 이름표를 함께 주면 거절하고,
// 다른 조직의 선언도 거절한다.
func TestOpenMergedSession(t *testing.T) {
	led, _ := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}

	b, in, err := sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sf := b.Session
	d, _ := decl.Load(declPath)
	want := review.MergeRef{Version: in.report.Merge.Version, DeclarationDigest: decl.DigestV1(d),
		ProcessingKey: in.report.Merge.ProcessingKey, Nodes: []string{"node:ab12", "web-01"}, BasisRule: review.BasisRuleMergeV1}
	if sf.Merge == nil || sf.Merge.Version == "" || sf.Merge.Version != want.Version || sf.Merge.DeclarationDigest != want.DeclarationDigest ||
		sf.Merge.ProcessingKey != want.ProcessingKey || !slices.Equal(sf.Merge.Nodes, want.Nodes) || sf.Merge.BasisRule != want.BasisRule {
		t.Fatalf("merge record %+v, want %+v", sf.Merge, want)
	}
	if sf.ScopePolicyDigestV1 != invscope.PolicyDigest(nil) {
		t.Errorf("policy digest %q", sf.ScopePolicyDigestV1)
	}
	if !slices.ContainsFunc(sf.Items, func(it review.Item) bool { return it.ID == "web-01/openssl/libssl" && it.State == "UNDECLARED" }) {
		t.Fatalf("the merge's undeclared libssl is not in the queue: %+v", sf.Items)
	}
	raw, err := review.Encode(sf)
	if err != nil {
		t.Fatal(err)
	}
	back, err := review.Decode(raw)
	if err != nil || back.Merge == nil || back.Merge.Version != sf.Merge.Version || back.BasisRule() != review.BasisRuleMergeV1 {
		t.Fatalf("the merge record did not survive the file: %+v %v", back.Merge, err)
	}

	for _, tc := range []struct {
		what    string
		pos     []string
		results string
	}{
		{"결과 폴더", []string{declPath}, t.TempDir()},
		{"이 기계의 이름표", []string{declPath, "web-01"}, ""},
	} {
		if err := openMerged(tc.pos, tc.results, "local", "", "", false); !errors.Is(err, errMergedWith) {
			t.Errorf("%s와 함께 준 -merged를 받았다: %v", tc.what, err)
		}
	}
	other := writeFile(t, "other.json", `{"org":"acme","scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if _, _, err := sessionFromMerge(other, "local", "", ""); !errors.Is(err, report.ErrMergeOrg) {
		t.Errorf("다른 조직의 선언으로 열었다: %v", err)
	}
}

// openMergedFile — 흡수한 상류로 머지 세션을 열어 파일로 쓴다. 판정 칸은 edit가 채운다.
func openMergedFile(t *testing.T, declPath string, edit func(*review.Session)) string {
	t.Helper()
	b, _, err := sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sf := b.Session
	if edit != nil {
		edit(&sf)
	}
	raw, err := review.Encode(sf)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "session.json")
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// closeMerged — 머지 세션의 사본을 새 폴더에서 확정하고 계획을 돌려준다. 확정한 세션은 다시 견주지 않으므로, 같은 세션을 여러 번 닫아 보는
// 시험은 원본을 확정하지 않는다. 머지 세션의 확정은 -o가 있어야 한다.
func closeMerged(t *testing.T, path, declPath string) (string, error) {
	t.Helper()
	path = writeFile(t, "session.json", read(t, path))
	plan := filepath.Join(filepath.Dir(path), "plan.json")
	out, err := stdout(t, func() error { return closeSession(path, "", "local", plan, "", "", declPath, "") })
	if got := read(t, plan); (err == nil) != (got != "<absent>") {
		t.Fatalf("the plan and the outcome disagree: %v\n%s", err, got)
	} else if err == nil {
		out = got
	}
	return out, err
}

// IC-MG50 — **재검토 명령.** 같은 내용의 결과를 더 흡수해 머지 버전만 바뀌면, 근거가 같은 libssl의 결론과 정책 결론은 남고
// 서명은 지워진다. 세션 id는 그대로이고, 덮어쓴 옛 바이트는 .prev로 남는다. 선언을 바꾸면(libssl을 선언) 결론이 참고값으로
// 간다. 결과 폴더로 연 세션과 -decl 없는 호출은 거절한다.
func TestRereviewCommand(t *testing.T) {
	led, _ := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	path := openMergedFile(t, declPath, func(sf *review.Session) {
		for i := range sf.Items {
			sf.Items[i].Conclusion = "keep"
		}
		for pol := range sf.PolicyDecisions {
			sf.PolicyDecisions[pol] = "keep"
		}
		sf.Reviewer, sf.Signature = "보안팀", "sig"
	})
	before, _ := os.ReadFile(path)
	was, _ := review.Decode(before)

	ingestHost(t, led, "a1", "node:ab12", "web-01.corp.example", 1700000200)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	if err := rereview(path, declPath, "", "", "local", "", "", ""); err != nil {
		t.Fatal(err)
	}
	got, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.SessionID != was.SessionID || got.Merge.Version == was.Merge.Version || got.Signature != "" || got.Reviewer != "보안팀" {
		t.Fatalf("id %s→%s version %s→%s signature %q", was.SessionID, got.SessionID, was.Merge.Version, got.Merge.Version, got.Signature)
	}
	if len(got.Items) == 0 || got.Items[0].Conclusion != "keep" || got.PolicyDecisions[got.Items[0].Policy] != "keep" {
		t.Fatalf("an unchanged basis should keep its conclusions: %+v %v", got.Items, got.PolicyDecisions)
	}
	if prevBytes, err := os.ReadFile(path + ".prev"); err != nil || !bytes.Equal(prevBytes, before) {
		t.Fatalf("the replaced bytes were not kept as .prev: %v", err)
	}

	declared := writeFile(t, "declared.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}],`+
		`"assets":[{"node":"web-01","runtime":"openssl","component":"libssl"}]}`)
	out := filepath.Join(t.TempDir(), "next.json")
	if err := rereview(path, declared, "", out, "local", "", "", ""); err != nil {
		t.Fatal(err)
	}
	moved, err := review.Load(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range review.All(moved) {
		if it.Conclusion != "" || it.Plan {
			t.Errorf("a changed declaration left a current conclusion on %s: %+v", it.ID, it)
		}
	}
	if len(moved.PreviousPolicyDecisions) == 0 {
		t.Errorf("policy conclusions were not moved to previous: %v", moved.PolicyDecisions)
	}

	plain := writeFile(t, "plain.json", `{"note":"","scope":"org://local","policy_decisions":{},"ruleset_version":"`+review.RulesetVersion+
		`","session_id":"s-plain","items":[],"autopass_candidates":[]}`)
	if err := rereview(plain, declPath, "", "", "local", "", "", ""); !errors.Is(err, review.ErrRereview) {
		t.Errorf("a results-folder session was rereviewed: %v", err)
	}
	if err := rereview(path, "", "", "", "local", "", "", ""); err == nil {
		t.Error("rereview without -decl ran")
	}
}

// planned — 머지 세션의 모든 판정 항목을 계획에 넣고 정책 결론 · 서명을 채운다. 확정 관문의 나머지는 지나간다.
func planned(sf *review.Session) {
	for pol := range sf.PolicyDecisions {
		sf.PolicyDecisions[pol] = "PQC 라이브러리로 교체한다"
	}
	for i := range sf.Items {
		it := &sf.Items[i]
		it.Plan, it.Level, it.Kind, it.TargetAlgorithm = true, "L2", "REMEDIATION_KIND_CONFIG_ONLY", "ML-KEM (FIPS 203)"
	}
	sf.Reviewer, sf.Signature = "보안팀", "sig"
}

// resign — 재검토가 지운 서명을 다시 단다(사람이 다시 본 뒤의 일).
func resign(t *testing.T, path string) {
	t.Helper()
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	sf.Signature = "sig"
	if err := review.Save(path, sf); err != nil {
		t.Fatal(err)
	}
}

// IC-MG51 — **머지 기반 세션의 확정 검사(설계안 5.11 셋째 단계).** -decl 없이는 확정하지 않는다. 머지가 세션과 같으면 확정한다.
// 상류에 흡수하지 않은 관측이 생기면 흡수를 안내하며 막고, 흡수해 머지 버전이 바뀌면 재검토를 안내하며 막는다. 재검토하고
// 다시 서명하면 통과한다. 선언이 바뀌었거나 기록 저장소를 읽지 못하면 막는다. 막힌 확정은 계획 파일을 쓰지 않는다. pqcota 이력에
// 닿지 못하면 막지 않고 확정하며, 영수증에 머지 버전과 「확인하지 못함」(history-unreachable)을 연결 정보 없이 남긴다(이슈 #9).
func TestCloseMergedSessionChecksTheMerge(t *testing.T) {
	led, _ := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	path := openMergedFile(t, declPath, planned)
	closeOut := func(decl string) (string, error) {
		return closeMerged(t, path, decl)
	}
	stale := func(what, decl, want string) {
		t.Helper()
		out, err := closeOut(decl)
		if !errors.Is(err, review.ErrMergeStale) || !strings.Contains(err.Error(), want) || out != "" {
			t.Fatalf("%s: err %v (want %q), stdout %q", what, err, want, out)
		}
	}

	stale("-decl 없음", "", "-decl")
	if out, err := closeMerged(t, path, declPath); err != nil || !strings.Contains(out, "IN_REVIEW") {
		t.Fatalf("a matching merge should finalize: %v\n%s", err, out)
	}
	if out, err := stdout(t, func() error { return closeSession(path, "", "local", "", "", "", declPath, "") }); !errors.Is(err, store.ErrNeedOutput) || out != "" {
		t.Fatalf("a merged session finalized to stdout: %v %q", err, out)
	}

	ingestHost(t, led, "a1", "node:ab12", "web-01.corp.example", 1700000200)
	stale("흡수하지 않은 관측", declPath, "pqcaton-decide absorb")
	plan := filepath.Join(t.TempDir(), "plan.json")
	if _, err := stdout(t, func() error { return closeSession(path, "", "local", plan, "", "", declPath, "") }); !errors.Is(err, review.ErrMergeStale) {
		t.Fatalf("close -o went through a stale merge: %v", err)
	}
	if read(t, plan) != "<absent>" {
		t.Fatal("a refused close -o wrote the plan")
	}

	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	stale("머지 버전", declPath, "rereview")
	if err := rereview(path, declPath, "", "", "local", "", "", ""); err != nil {
		t.Fatal(err)
	}
	resign(t, path)
	if out, err := closeOut(declPath); err != nil || !strings.Contains(out, "IN_REVIEW") {
		t.Fatalf("after rereview the session should finalize: %v\n%s", err, out)
	}

	other := writeFile(t, "other.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":["10.0.0.1"]}]}`)
	stale("선언 변경", other, "declaration changed")

	// pqcota 이력에 닿지 못해도 확정한다(이슈 #9): 머지는 기록 저장소만으로 만들고, 영수증에 확인하지 못한 것을 남긴다.
	openMergedHistory = func(string, string) (absorbHistory, error) {
		return nil, errors.New("dial tcp 10.0.0.9:5432: connection refused (user=reader password=s3cret)")
	}
	if out, err := closeOut(declPath); err != nil || !strings.Contains(out, "IN_REVIEW") {
		t.Fatalf("an unreachable history should not block the close: %v\n%s", err, out)
	}
	if err := closeSession(path, "", "local", filepath.Join(t.TempDir(), "plan.json"), "", "", declPath, ""); err != nil {
		t.Fatal(err)
	}
	sf := sfOpen(t, path)
	rc := receiptIn(t, store.DefaultDir(path), sf.SessionID)
	raw, err := json.Marshal(rc)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Merge == nil || rc.Merge.Version != sf.Merge.Version || rc.Merge.UpstreamChecked || rc.Merge.UpstreamNotChecked != "history-unreachable" ||
		strings.Contains(string(raw), "s3cret") {
		t.Fatalf("receipt %s", raw)
	}

	// 기록 저장소를 읽지 못하면 막는다: 머지를 다시 만들 수 없다.
	openMergedStore = func(context.Context, string, org.ID) (absorbStore, error) {
		return nil, errors.New("dial tcp: connection refused")
	}
	stale("기록 저장소 조회 실패", declPath, "rebuilding the merge failed")
}

// unpreserved — 보존 자료가 없는 기록 저장소(v0.39.0까지 흡수한 기록과 같은 꼴).
type unpreserved struct{ memMerge }

func (u unpreserved) Rows(ctx context.Context) (*merge.Rows, error) {
	r, err := u.memMerge.Rows(ctx)
	if r != nil {
		r.Observations, r.PreservedSourceIDs, r.PreservedSnapshotDigests, r.PreservedSnapshotDigestsV2 = nil, nil, nil, nil
	}
	return r, err
}

func (unpreserved) PreservedSnapshots(context.Context, []string) (map[string]*history.Snapshot, error) {
	return map[string]*history.Snapshot{}, nil
}

func (unpreserved) PreservedSnapshotsV2(context.Context, []string) (map[string]*history.Snapshot, error) {
	return map[string]*history.Snapshot{}, nil
}

// hidden — 상류 스냅샷 일부를 읽을 수 없는(보존 정리된) 이력.
type hidden struct {
	memHistory
	gone map[string]bool
}

func (h hidden) ByID(id string) (*history.Snapshot, error) {
	if h.gone[id] {
		return nil, nil
	}
	return h.memHistory.ByID(id)
}

// IC-MG52 — **계획의 근거는 상류 스냅샷을 가리킨다(설계안 5.11 셋째 단계).** 머지 세션의 근거에는 그 원천 결과를 현재 처리
// 조건으로 재현해 흡수한 가장 늦은 관측의 스냅샷 지문 · 규칙 판 · 원천 노드가 실리고, 그 값이 계획의 근거 참조로 나간다. 이력이 그
// 스냅샷에 v2 지문을 저장했으면(상류 v0.29.0) 근거에 그 값이 함께 실리고 계획은 v2 참조로 적는다(v0.41.0). 스냅샷은
// 기록 저장소에 보존한 것이라 이력이 그 스냅샷을 잃어도 지문이 그대로다(이슈 #9). 보존 자료가 없는 기록(이 판 전의 흡수)에서
// 이력의 스냅샷을 읽을 수 없으면 지문이 비고, 그 항목을 계획에 넣은 확정은 PlanNoSnapshot으로 막힌다. 계획에 넣지 않으면 확정한다.
func TestMergedEvidencePointsToUpstreamSnapshots(t *testing.T) {
	led, _ := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations("node:ab12")
	if err != nil || len(obs) != 1 {
		t.Fatalf("observations %v %v", obs, err)
	}
	snap, err := led.ByID(obs[0].SnapshotID)
	if err != nil || snap == nil {
		t.Fatalf("snapshot %v %v", snap, err)
	}
	b, _, err := sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Session.Items) != 1 || len(b.Session.Items[0].Sources) != 1 {
		t.Fatalf("items %+v", b.Session.Items)
	}
	_, v2, ok, err := led.StoredFingerprints(obs[0].SnapshotID)
	if err != nil || !ok || v2 == "" {
		t.Fatalf("stored v2 %q %v %v", v2, ok, err)
	}
	s := b.Session.Items[0].Sources[0]
	if s.SnapshotDigest != history.ContentHashV1(snap) || s.SnapshotDigestV2 != v2 || s.SnapshotRuleset != obs[0].RulesetVersion ||
		s.SourceNodeID != "node:ab12" {
		t.Fatalf("evidence location %+v, want digest %s / %s ruleset %s", s, history.ContentHashV1(snap), v2, obs[0].RulesetVersion)
	}
	path := openMergedFile(t, declPath, planned)
	out, err := closeMerged(t, path, declPath)
	if err != nil || !strings.Contains(out, v2) || !strings.Contains(out, history.SnapshotContentFormatV2) {
		t.Fatalf("the plan does not point to the upstream snapshot by its v2 fingerprint: %v\n%s", err, out)
	}

	openMergedHistory = func(string, string) (absorbHistory, error) {
		return hidden{memHistory{led}, map[string]bool{obs[0].SnapshotID: true}}, nil
	}
	b, _, err = sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if s := b.Session.Items[0].Sources[0]; s.SnapshotDigest != history.ContentHashV1(snap) || s.SnapshotDigestV2 != v2 {
		t.Fatalf("the preserved snapshot was not used: %+v", s)
	}
	kept := openMergedStore
	openMergedStore = func(ctx context.Context, dsn string, o org.ID) (absorbStore, error) {
		st, err := kept(ctx, dsn, o)
		if err != nil {
			return nil, err
		}
		return unpreserved{st.(memMerge)}, nil
	}
	b, _, err = sessionFromMerge(declPath, "local", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if s := b.Session.Items[0].Sources[0]; s.SnapshotDigest != "" || s.SourceNodeID != "node:ab12" {
		t.Fatalf("an unreadable snapshot left a digest: %+v", s)
	}
	gone := openMergedFile(t, declPath, planned)
	_, err = stdout(t, func() error { return closeSession(gone, "", "local", "", "", "", declPath, "") })
	if err == nil || !strings.Contains(err.Error(), "no pqcota snapshot") {
		t.Fatalf("a plan item without a snapshot was finalized: %v", err)
	}
	gsf, _ := review.Load(gone)
	if !slices.ContainsFunc(review.Pending(gsf), func(m decision.Missing) bool { return m.Reason == decision.PlanNoSnapshot }) {
		t.Errorf("Pending does not list the missing snapshot: %+v", review.Pending(gsf))
	}
	unplanned := openMergedFile(t, declPath, func(sf *review.Session) {
		planned(sf)
		for i := range sf.Items {
			sf.Items[i].Plan = false
		}
	})
	if _, err := closeMerged(t, unplanned, declPath); err != nil {
		t.Fatalf("an item left out of the plan should not need a snapshot: %v", err)
	}
}

// versionedResult — 같은 libssl.so.3을 판만 달리 본 결과. 판은 finding id에 들지 않으므로(상류 findingID) 두 결과의 finding id가
// 같고 내용 지문은 다르다.
func versionedResult(collector, version string, sec int64) *discoveryv1.CollectionResult {
	r := hostResult("node:ab12", "web-01.corp.example", sec)
	r.Envelope.CollectorId = collector
	r.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset",` +
		`"name":"libssl.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},` +
		`{"name":"pqcota:openssl.version","value":"` + version + `"}]}]}`)
	return r
}

// IC-MG55 — **근거의 스냅샷은 그 근거를 같은 내용으로 담은 것이어야 한다(설계안 5.11 셋째 단계).** 상류는 한 관측에 묶인
// 결과들을 한 번에 정규화하고, 같은 finding id가 두 결과에 있으면 최근 것 하나만 남긴다. 두 수집기가 같은 libssl을 다른 판으로
// 본 결과를 한 관측으로 적재하면, 원천 결과는 둘 다 그 관측에 이어지지만 스냅샷에는 최근 판만 든다. 그 스냅샷을 옛 판 근거의
// 위치로 대면 계획이 근거와 다른 상태를 가리킨다. 옛 판 근거는 지문이 비고 그 항목의 확정은 PlanNoSnapshot으로 막힌다. 그 결과를
// 따로 적재해 같은 내용의 스냅샷이 생기면 그 스냅샷을 가리킨다.
func TestMergedEvidenceSnapshotMustHoldTheSameFinding(t *testing.T) {
	led, _ := absorbWorld(t)
	old, cur := versionedResult("openssl-collector", "3.0.2", 1700000100), versionedResult("node-collector", "3.0.13", 1700000200)
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{old, cur},
		ingest.IngestOptions{SnapshotPrefix: "b0", RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations("node:ab12")
	if err != nil || len(obs) != 1 {
		t.Fatalf("observations %v %v", obs, err)
	}
	bundle, err := led.ByID(obs[0].SnapshotID)
	if err != nil || bundle == nil || len(bundle.Findings) != 1 || bundle.Findings[0].GetOpenssl().GetVersion() != "3.0.13" {
		t.Fatalf("the bundle should keep only the newer version: %+v %v", bundle, err)
	}
	versions := func() map[string]string { // 판 → 스냅샷 지문
		t.Helper()
		b, _, err := sessionFromMerge(declPath, "local", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Session.Items) != 1 || len(b.Session.Items[0].Sources) != 2 {
			t.Fatalf("want one item with both results as evidence: %+v", b.Session.Items)
		}
		fp := map[string]string{reconcile.Fingerprint(bundle.Findings[0]): "3.0.13"}
		out := map[string]string{}
		for _, s := range b.Session.Items[0].Sources {
			v, ok := fp[s.Fingerprint]
			if !ok {
				v = "3.0.2"
			}
			out[v] = s.SnapshotDigest
		}
		return out
	}
	got := versions()
	if got["3.0.13"] != history.ContentHashV1(bundle) || got["3.0.2"] != "" {
		t.Fatalf("evidence locations %v: only the newer version is in the bundle snapshot %s", got, history.ContentHashV1(bundle))
	}
	path := openMergedFile(t, declPath, planned)
	if _, err := stdout(t, func() error { return closeSession(path, "", "local", "", "", "", declPath, "") }); err == nil ||
		!strings.Contains(err.Error(), "no pqcota snapshot") {
		t.Fatalf("a plan pointing to a snapshot without its evidence was finalized: %v", err)
	}

	// 옛 판 결과를 따로 적재하면 그 내용을 담은 스냅샷이 생긴다. 늦은 관측(묶음)부터 보되 내용이 맞는 것을 고른다.
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{old},
		ingest.IngestOptions{SnapshotPrefix: "b1", RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	obs, _ = led.Observations("node:ab12")
	alone, err := led.ByID(obs[len(obs)-1].SnapshotID)
	if err != nil || alone == nil {
		t.Fatalf("snapshot %v %v", alone, err)
	}
	got = versions()
	if got["3.0.2"] != history.ContentHashV1(alone) || got["3.0.13"] != history.ContentHashV1(bundle) {
		t.Fatalf("evidence locations %v, want 3.0.2 → %s and 3.0.13 → %s", got, history.ContentHashV1(alone), history.ContentHashV1(bundle))
	}
	ok := openMergedFile(t, declPath, planned)
	if _, err := closeMerged(t, ok, declPath); err != nil {
		t.Fatalf("evidence that points to matching snapshots was refused: %v", err)
	}
}

// twoLibs — libssl과 libcrypto를 함께 본 결과. libcrypto의 판만 바꿔 근거 하나만 달라지게 한다.
func twoLibs(cryptoVersion string, sec int64) *discoveryv1.CollectionResult {
	r := hostResult("node:ab12", "web-01.corp.example", sec)
	r.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[` +
		`{"type":"cryptographic-asset","name":"libssl.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]},` +
		`{"type":"cryptographic-asset","name":"libcrypto.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},` +
		`{"name":"pqcota:openssl.version","value":"` + cryptoVersion + `"}]}]}`)
	return r
}

// IC-MG56 — **델타도 머지 입력을 고를 수 있고, 다른 계산식의 판정과는 견주지 않는다(설계안 5.11 셋째 단계).** 머지 세션에서
// 확정한 판정 원장의 행은 계산식 판(merge-v1)을 든다. `delta -merged`로 지금의 머지와 견주면 입력이 같을 때 다시 볼 것이 0건이고,
// libcrypto의 판만 바뀌면 그 항목만 잡힌다. 그 원장을 결과 폴더 세션의 계산식으로 견주려 하면 -merged를 안내하며 멈추고, 결과
// 폴더 세션에서 낸 원장(계산식 판 없음)에 -merged를 주면 -merged 없이 돌리라고 안내하며 멈춘다. 결과 폴더나 이 기계의 이름표와
// 함께 준 -merged는 거절한다.
func TestDeltaAgainstTheMerge(t *testing.T) {
	led, _ := absorbWorld(t)
	ingestResult := func(prefix string, r *discoveryv1.CollectionResult) {
		t.Helper()
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r},
			ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
			t.Fatal(err)
		}
	}
	ingestResult("c0", twoLibs("3.0.2", 1700000100))
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	path := openMergedFile(t, declPath, planned)
	ledger := filepath.Join(t.TempDir(), "judgments.jsonl")
	plan := filepath.Join(t.TempDir(), "plan.json")
	if _, err := stdout(t, func() error { return closeSession(path, ledger, "local", plan, "", "", declPath, "") }); err != nil {
		t.Fatal(err)
	}
	changed := func(fn func() error) []string {
		t.Helper()
		out, err := stdout(t, fn)
		if err != nil {
			t.Fatal(err)
		}
		var js []decision.Judgment
		if err := json.Unmarshal([]byte(out), &js); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var subjects []string
		for _, j := range js {
			subjects = append(subjects, j.Subject)
		}
		slices.Sort(subjects)
		return subjects
	}
	merged := func() error { return deltaMerged([]string{ledger, declPath}, "", "local", "", "") }

	if got := changed(merged); len(got) != 0 {
		t.Fatalf("the same merge should leave nothing to look at again: %v", got)
	}
	asResultsFolder := func() error {
		return delta(ledger, "local", false, func(string) (review.Session, error) {
			b, _, err := sessionFromMerge(declPath, "local", "", "")
			if err != nil {
				return review.Session{}, err
			}
			b.Session.Merge = nil
			return b.Session, nil
		})
	}
	if _, err := stdout(t, asResultsFolder); !errors.Is(err, decision.ErrBasisRuleMismatch) || !strings.Contains(err.Error(), "with -merged") {
		t.Errorf("merged judgments were compared under the results-folder rule: %v", err)
	}
	ledgerRows, err := decision.NewFileJudgmentStore("local", ledger)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ledgerRows.All()
	if err != nil || len(rows) == 0 {
		t.Fatalf("ledger rows %v %v", rows, err)
	}
	for _, j := range rows {
		if j.BasisRule != review.BasisRuleMergeV1 {
			t.Errorf("a merged session's ledger row has basis rule %q: %+v", j.BasisRule, j)
		}
	}
	plain := filepath.Join(t.TempDir(), "plain.jsonl")
	plainRows, err := decision.NewFileJudgmentStore("local", plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range rows {
		cp := *j
		cp.BasisRule = ""
		if err := plainRows.Save(&cp); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := stdout(t, func() error { return deltaMerged([]string{plain, declPath}, "", "local", "", "") }); !errors.Is(err, decision.ErrBasisRuleMismatch) ||
		!strings.Contains(err.Error(), "without -merged") {
		t.Errorf("results-folder judgments were compared under the merge rule: %v", err)
	}

	ingestResult("c1", twoLibs("3.0.13", 1700000200))
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	if got := changed(merged); len(got) != 1 || !strings.Contains(got[0], "libcrypto") {
		t.Fatalf("only libcrypto changed its basis: %v", got)
	}

	for _, pos := range [][]string{{ledger, declPath, "web-01"}} {
		if err := deltaMerged(pos, "", "local", "", ""); !errors.Is(err, errMergedWith) {
			t.Errorf("-merged with a label for this machine was accepted: %v", err)
		}
	}
	if err := deltaMerged([]string{ledger, declPath}, t.TempDir(), "local", "", ""); !errors.Is(err, errMergedWith) {
		t.Errorf("-merged with -results was accepted: %v", err)
	}
}

// IC-MG72 — **확정한 머지 세션의 근거는 세션이 고정한 보존 기록으로 되짚는다(요구 7-d).** 실제로 머지 세션을 열어 확정하고, 그
// 세션 파일의 근거로 조회한다. 그 뒤 같은 finding id · 내용 지문의 새 결과(수집 시각만 다름)를 적재 · 흡수하고, 같은 결과를 다른
// 정책으로 다시 처리하고, 상류를 보존 정리한다. 확정한 판정의 근거 집합 · 관측 번호 · 수집 시각은 그대로이고, 원문은 기록 저장소에
// 보존되어 정리 뒤에도 조회할 수 있다(이슈 #9).
func TestFinalizedMergedEvidenceStaysPinned(t *testing.T) {
	led, st := absorbWorld(t)
	first := hostResult("node:ab12", "web-01.corp.example", 1700000100)
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{first}, ingest.IngestOptions{SnapshotPrefix: "a0",
		RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	path := openMergedFile(t, declPath, planned)
	if out, err := closeMerged(t, path, declPath); err != nil ||
		!strings.Contains(out, "IN_REVIEW") {
		t.Fatalf("the merged session did not finalize: %v\n%s", err, out)
	}
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var refs []merge.JudgedRef
	for _, it := range sf.Items {
		refs = append(refs, review.JudgedRefs(it)...)
	}
	if len(refs) == 0 {
		t.Fatal("the finalized session has no evidence")
	}
	for _, r := range refs {
		if r.Result == "" || r.ProcessingKey == "" || len(r.Observations) == 0 {
			t.Fatalf("the session did not pin its evidence: %+v", r)
		}
	}
	view := func() *merge.View {
		t.Helper()
		v, err := merge.Build(context.Background(), st, led, sf.Merge.Nodes, merge.SingleKey(sf.Merge.ProcessingKey))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	then := view().Judged(refs)
	for _, j := range then {
		if len(j.Records) != 1 || j.Records[0].Unavailable {
			t.Fatalf("at finalization: %+v", j)
		}
	}

	// 같은 결과를 다른 정책으로 다시 처리한다.
	polPath := writeFile(t, "asset-scope.csv", "action,runtime,lib,app_key,note\nexclude,openssl,libgnutls*,*,not managed\n")
	pol, err := merge.LoadPolicy(polPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{first}, ingest.IngestOptions{SnapshotPrefix: "p0",
		RulesetVersion: normalize.RulesetVersion, Store: led, AssetPolicy: pol.Policy}); err != nil {
		t.Fatal(err)
	}
	// 같은 내용의 새 결과(수집 시각만 다르다). 마지막에 내용이 다른 결과를 두어 그 앞의 관측이 실제로 정리되게 한다(같은 내용은
	// 상류에서 스냅샷을 함께 쓴다).
	ingestHost(t, led, "a1", "node:ab12", "web-01.corp.example", 1700000200)
	empty := hostResult("node:ab12", "web-01.corp.example", 1700000300)
	empty.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[]}`)
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{empty}, ingest.IngestOptions{SnapshotPrefix: "a2",
		RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	if err := absorb(&bytes.Buffer{}, declPath, []string{polPath}, "local", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Prune(history.Policy{KeepLast: 1}, true); err != nil {
		t.Fatal(err)
	}

	rows, err := st.Rows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range refs {
		same := 0
		for _, d := range rows.Detections {
			if d.Summary.FindingID == r.FindingID && d.Summary.Fingerprint == r.Fingerprint {
				same++
			}
		}
		if same < 2 {
			t.Fatalf("the test needs other records with the same finding and fingerprint, found %d", same)
		}
	}
	now := view().Judged(refs)
	for i, j := range now {
		if len(j.Records) != 1 || j.Unpinned || j.Mismatch {
			t.Fatalf("after the merge moved: %+v", j)
		}
		a, b := then[i].Records[0], j.Records[0]
		if !reflect.DeepEqual(a.Detection, b.Detection) || !slices.Equal(a.Observations, b.Observations) || a.CollectedAtNs != b.CollectedAtNs {
			t.Fatalf("the finalized evidence changed: then %+v, now %+v", a, b)
		}
		if b.Unavailable {
			t.Fatalf("the preserved source result is shown as unavailable: %+v", b)
		}
	}
}
