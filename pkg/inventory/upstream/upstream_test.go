// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

func result(node string) *discoveryv1.CollectionResult {
	return resultLibs(node, "libcrypto", "libssl")
}

// resultLibs — 노드 하나의 openssl 수집 결과. 라이브러리 이름을 노드마다 달리 줄 수 있다.
func resultLibs(node string, libs ...string) *discoveryv1.CollectionResult {
	var comps []string
	for _, l := range libs {
		comps = append(comps, `{"type":"cryptographic-asset","name":"`+l+`","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"}]}`)
	}
	cbom := `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[` + strings.Join(comps, ",") + `]}`
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "openssl-collector",
			CollectedAt:     timestamppb.New(time.Unix(1700000100, 0).UTC()),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx: []byte(cbom), CyclonedxSpecVersion: "1.6",
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
}

// verifyWorld — 두 노드의 결과 폴더와 선언, 빈 이력. ingestAs는 결과를 정책 p로 적재한다.
func verifyWorld(t *testing.T, rs ...*discoveryv1.CollectionResult) (dir string, d decl.Declaration, store *history.MemStore, ingestAs func(prefix string, p *kscope.AssetPolicy, nodes ...string)) {
	t.Helper()
	dir = t.TempDir()
	for i, r := range rs {
		b, _ := protojson.Marshal(r)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("r%d.json", i)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d = decl.Declaration{Org: "acme", Scope: []string{"web", "db"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}, ObservedAs: []string{"web-01"}},
			{Name: "db", IPs: []string{"10.0.0.2"}, ObservedAs: []string{"db-01"}}}}
	store = history.NewMemStore()
	return dir, d, store, func(prefix string, p *kscope.AssetPolicy, nodes ...string) {
		t.Helper()
		results, flaws := resultio.LoadDir(dir)
		if len(flaws) != 0 {
			t.Fatal(flaws)
		}
		if len(nodes) > 0 {
			results = slices.DeleteFunc(results, func(r *discoveryv1.CollectionResult) bool {
				return !slices.Contains(nodes, r.GetEnvelope().GetTargetNodeId())
			})
		}
		if _, err := ingest.IngestWith(results, ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion,
			Store: store, AssetPolicy: p}); err != nil {
			t.Fatal(err)
		}
	}
}

// IC-S21 — **상류 이력 확인은 정책 없이 적재한 스냅샷이 노드의 최신일 때만 통과한다(이슈 #15 결정 9).** 대조가 찾는 지문은 대조한 정책에
// 따라 달라지지 않는다. 정책 B로 걸러 적재한 상류에서는 B로 대조한 근거도 모두 빠진 것으로 나온다. 정책 없이 한 번 적재하면 어느 정책의 근거든
// 찾힌다. 그 뒤 B로 다시 적재하면 정책 없는 스냅샷이 이력에 남아 있어도 최신이 아니므로 빠진 것으로 나온다. 근거가 하나도 없으면 증명된 것이
// 아니다.
func TestVerifyFindsOnlyWhatWasIngestedWithoutAPolicy(t *testing.T) {
	policyB := &kscope.AssetPolicy{Rules: []kscope.AssetRule{{Exclude: true, Runtime: "openssl", Lib: "libssl*"}}}
	dir, d, store, ingestAs := verifyWorld(t, result("web-01"), result("db-01"))
	refsUnder := func(p *kscope.AssetPolicy) []upstream.Ref {
		t.Helper()
		r, err := report.BuildWith(dir, d, p)
		if err != nil {
			t.Fatal(err)
		}
		return upstream.Refs(r)
	}
	refs := refsUnder(policyB)
	if len(refs) != 2 || !slices.Equal(refs, refsUnder(nil)) {
		t.Fatalf("refs under B %v, without a policy %v", refs, refsUnder(nil))
	}
	ingestAs("b", policyB)
	if missing, err := upstream.Verify(store, refs); !errors.Is(err, upstream.ErrMissing) || len(missing) != 2 {
		t.Errorf("ingested under B only: missing %v, err %v; want both missing", missing, err)
	}
	time.Sleep(1100 * time.Millisecond)
	ingestAs("whole", nil)
	if missing, err := upstream.Verify(store, refs); err != nil || len(missing) != 0 {
		t.Errorf("snapshots ingested without a policy were not found: %v %v", missing, err)
	}
	time.Sleep(1100 * time.Millisecond)
	ingestAs("b2", policyB)
	if missing, err := upstream.Verify(store, refs); !errors.Is(err, upstream.ErrMissing) || len(missing) != 2 {
		t.Errorf("after a newer ingest under B: missing %v, err %v; want both (not latest)", missing, err)
	}
	if _, err := upstream.Verify(store, nil); !errors.Is(err, upstream.ErrNothingToVerify) {
		t.Errorf("no evidence: err = %v, want ErrNothingToVerify", err)
	}
}

// IC-S21 — **관리 자산이 0개가 된 노드도 확인한다.** 정책 C는 db-01의 자산을 모두 뺀다. web-01만 적재한 상류에서는 db-01을 거절한다(관리
// 자산의 근거만 보면 web-01만 남아 통과해 버린다). db-01도 정책 없이 적재하면 통과한다.
func TestVerifyChecksNodesLeftWithNoManagedAssets(t *testing.T) {
	policyC := &kscope.AssetPolicy{Rules: []kscope.AssetRule{{Exclude: true, Runtime: "openssl", Lib: "libssl*"}, {Exclude: true, Runtime: "openssl", Lib: "libgcrypt*"}}}
	dir, d, store, ingestAs := verifyWorld(t, resultLibs("web-01", "libcrypto", "libssl"), resultLibs("db-01", "libssl", "libgcrypt"))
	underC, err := report.BuildWith(dir, d, policyC)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range underC.Assets {
		for _, src := range a.Sources {
			if src.Snapshot.SourceNodeID == "db-01" && a.Managed == reconcile.Managed {
				t.Fatalf("db-01 still has a managed asset under C: %+v", a.Key)
			}
		}
	}
	refs := upstream.Refs(underC)
	if len(refs) != 2 {
		t.Fatalf("refs under C = %v, want both nodes (db-01 has no managed asset but is still checked)", refs)
	}
	ingestAs("web", nil, "web-01")
	if missing, err := upstream.Verify(store, refs); !errors.Is(err, upstream.ErrMissing) || len(missing) != 1 || missing[0].Node != "db-01" {
		t.Fatalf("db-01 left with no managed assets, not ingested: missing %v, err %v; want db-01 refused", missing, err)
	}
	ingestAs("db", nil, "db-01")
	if missing, err := upstream.Verify(store, refs); err != nil || len(missing) != 0 {
		t.Errorf("after ingesting db-01: missing %v, err %v; want all found", missing, err)
	}
}

// IC-S25 — **규칙 판은 스냅샷 지문의 입력이다. 옛 판으로 적재한 이력은 지금 판(v5)의 대조를 통과하지 못하고, v5로 다시 적재하면
// 통과한다.** 같은 수집 결과를 같은 규칙 판으로 정규화하면 지문이 같고(지문 알고리즘은 호환된다), 다른 판으로 정규화하면 지문이
// 다르다(`ContentHashV1`이 규칙 판을 읽는다). 상류가 v3(pqcota v0.11.0) · v4(v0.12.0 ~ v0.28.0)로 적재해 둔 이력에서 이 판의
// 대조 근거는 모두 빠진 것으로 나온다. 같은 결과를 v5로 다시 적재하면 옛 스냅샷이 이력에 남아 있어도 통과한다. v3은 v0.28.0 때
// 그대로, v4는 v0.41.0에서 더했다.
func TestVerifyRefusesV3HistoryUnderV4(t *testing.T) {
	if normalize.RulesetVersion != "pqcota-enrich/v5" {
		t.Fatalf("this version pins pqcota-enrich/v5, got %q", normalize.RulesetVersion)
	}
	for _, old := range []string{"pqcota-enrich/v3", "pqcota-enrich/v4"} {
		t.Run(old, func(t *testing.T) { verifyRefusesOldHistory(t, old) })
	}
}

func verifyRefusesOldHistory(t *testing.T, v3 string) {
	dir := t.TempDir()
	for i, n := range []string{"web-01", "db-01"} {
		b, _ := protojson.Marshal(result(n))
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("r%d.json", i)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	results, flaws := resultio.LoadDir(dir)
	if len(flaws) != 0 {
		t.Fatal(flaws)
	}
	hash := func(ruleset string) string {
		s, err := normalize.Normalize(results[:1], "snap:x", "web-01", ruleset, history.NewMemStore(), nil)
		if err != nil {
			t.Fatal(err)
		}
		return history.ContentHashV1(s)
	}
	if hash(v3) != hash(v3) || hash(normalize.RulesetVersion) != hash(normalize.RulesetVersion) {
		t.Fatal("the same snapshot under the same ruleset hashed differently")
	}
	if hash(v3) == hash(normalize.RulesetVersion) {
		t.Fatal("old and current snapshots of the same results hashed the same: the ruleset is no longer part of the fingerprint")
	}

	store := history.NewMemStore()
	if _, err := ingest.IngestWith(results, ingest.IngestOptions{SnapshotPrefix: "v3", RulesetVersion: v3, Store: store}); err != nil {
		t.Fatal(err)
	}
	d := decl.Declaration{Org: "acme", Scope: []string{"web", "db"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}, ObservedAs: []string{"web-01"}},
			{Name: "db", IPs: []string{"10.0.0.2"}, ObservedAs: []string{"db-01"}}}}
	r, err := report.BuildWith(dir, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	refs := upstream.Refs(r)
	if len(refs) != 2 {
		t.Fatalf("refs: %v", refs)
	}
	for _, ref := range refs {
		if ref.Ruleset != normalize.RulesetVersion {
			t.Fatalf("a reference carries ruleset %q, want %q", ref.Ruleset, normalize.RulesetVersion)
		}
	}
	if missing, err := upstream.Verify(store, refs); !errors.Is(err, upstream.ErrMissing) || len(missing) != 2 {
		t.Errorf("current evidence against a %s history: missing %v, err %v; want both missing", v3, missing, err)
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := ingest.IngestWith(results, ingest.IngestOptions{SnapshotPrefix: "now", RulesetVersion: normalize.RulesetVersion,
		Store: store}); err != nil {
		t.Fatal(err)
	}
	if missing, err := upstream.Verify(store, refs); err != nil || len(missing) != 0 {
		t.Errorf("after re-ingesting with the current ruleset: missing %v, err %v; want none", missing, err)
	}
}
