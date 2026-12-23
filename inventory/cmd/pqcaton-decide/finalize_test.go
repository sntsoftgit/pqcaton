// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

const oneNodeDecl = `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`

// pinned — 세션의 고정 기록 전부.
func pinned(t *testing.T, st merge.Store, path string) []merge.Finalization {
	t.Helper()
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	l, err := st.Finalizations(context.Background(), sf.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// noReceipt — 세션이 확정되지 않았다.
func noReceipt(t *testing.T, path string) {
	t.Helper()
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(store.DefaultDir(path), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if rc, err := s.Finalized(store.Identity{Kind: "review", Org: "local", SessionID: sf.SessionID}); err != nil || rc != nil {
		t.Fatalf("a receipt is there: %+v %v", rc, err)
	}
}

// noPin — 고정 기록을 쓰지 못하는 기록 저장소.
type noPin struct{ memMerge }

func (noPin) PinFinalization(context.Context, merge.FinalizationInput) (merge.Finalization, error) {
	return merge.Finalization{}, errors.New("failed to connect to `host=10.9.9.9 user=secretuser`")
}

// IC-MG177 — **확정을 어디에서 멈추든 정책이 다른 확정이 생기지 않는다(이슈 #15 결정 8).** 정책 A의 세션을 세 자리에서 멈추고 B를 활성화한 뒤
// 다시 확정한다. 고정 기록을 커밋하기 전이면 아무것도 남지 않고, 커밋한 뒤 파일을 준비하기 전이면 영수증 없는 고정 기록만 남는다. 두 경우 모두
// 재검토를 안내하며 거절한다. 파일이 준비된 뒤면 복구가 A의 확정을 끝낸다: 영수증과 고정 기록의 활성화가 A의 것이고, 그 세션은 scope-status에서
// unactivated로 잠긴다. 복구는 기록 저장소를 열지 않는다.
func TestFinalizationStoppedMidwayUnderAnotherPolicy(t *testing.T) {
	boom := errors.New("boom")
	for _, c := range []struct {
		name, fault  string
		pins         int
		finalized    bool
		pinningFails bool
	}{
		{name: "before the record store commits", pinningFails: true},
		{name: "after it commits, before the files are prepared", fault: store.FaultRecordPreparing, pins: 1},
		{name: "just before the files count as prepared", fault: store.FaultRecordPrepared, pins: 1},
		{name: "after the files are prepared", fault: store.FaultApply, pins: 1, finalized: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			led, st := absorbWorld(t)
			ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
			declPath := writeFile(t, "declaration.json", oneNodeDecl)
			if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
				t.Fatal(err)
			}
			path := openMergedFile(t, declPath, planned)
			plan := filepath.Join(filepath.Dir(path), "plan.json")
			closeIt := func() error { return closeSession(path, "", "local", plan, "", "", declPath, "") }

			writable := openAbsorbStore
			if c.pinningFails {
				openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) { return noPin{memMerge{st}}, nil }
			}
			closeOptions = store.Options{Fault: func(p, _ string) error {
				if p == c.fault {
					return boom
				}
				return nil
			}}
			t.Cleanup(func() { closeOptions = store.Options{} })
			err := closeIt()
			if c.pinningFails {
				if err == nil || !strings.Contains(err.Error(), "nothing was finalized") || !strings.Contains(err.Error(), merge.FinalizationTable) ||
					strings.Contains(err.Error(), "secretuser") {
					t.Fatalf("the pin failed: %v", err)
				}
			} else if !errors.Is(err, boom) {
				t.Fatalf("stopped at %s: %v", c.fault, err)
			}
			closeOptions, openAbsorbStore = store.Options{}, writable
			if n := len(pinned(t, st, path)); n != c.pins {
				t.Fatalf("%d finalization(s) kept, want %d", n, c.pins)
			}

			usePolicy(t, st, writeFile(t, "b.csv", cmdPolicyB))
			if !c.finalized {
				if err := closeIt(); !errors.Is(err, review.ErrScopePolicy) || !strings.Contains(err.Error(), "rereview") {
					t.Fatalf("again under B: %v", err)
				}
				noReceipt(t, path)
				if read(t, plan) != "<absent>" || len(pinned(t, st, path)) != c.pins {
					t.Fatal("the refused finalization left a plan or a record")
				}
				return
			}
			readable := openMergedStore
			none := func(context.Context, string, org.ID) (absorbStore, error) {
				return nil, errors.New("must not be opened")
			}
			openMergedStore, openAbsorbStore = none, none
			if err := closeIt(); err != nil {
				t.Fatalf("recovering without the record store: %v", err)
			}
			openMergedStore, openAbsorbStore = readable, writable
			l := pinned(t, st, path)
			rc := receiptIn(t, store.DefaultDir(path), l[0].SessionID)
			if len(l) != 1 || rc.Activation == nil || rc.Activation.Seq != 1 || l[0].Activation != 1 || l[0].PayloadSHA256 != rc.PayloadSHA256 || read(t, plan) == "<absent>" {
				t.Fatalf("receipt %+v, kept %+v", rc.Activation, l)
			}
			var out bytes.Buffer
			if err := scopeStatus(&out, path, "", "local"); err != nil || !strings.Contains(out.String(), "lock unactivated") {
				t.Fatalf("the plan of A should be locked under B: %v\n%s", err, out.String())
			}
		})
	}
}

// IC-MG178 — **확정한 때의 정책과 관리 여부는 그 뒤 무엇을 바꿔도 그대로 읽힌다(이슈 #15 결정 8).** 메모만 다른 정책 둘 가운데 뒤의 것에서 확정하면
// 고정 기록은 그 원문을 가리키고, 영수증의 활성화와 짝이 맞는다. 항목마다 관리 · 제외를 가르고 근거는 세션의 것이다. 다른 정책을 활성화하고
// 관측을 더 흡수해도 고정 기록은 같다. 확정한 세션을 다시 확정하면 정책 파일이 없어도, DB에 닿지 않아도 「이미 확정함」이고, 내용을 고쳤으면
// ErrSessionFinalized다.
func TestFinalizationKeepsThePolicyOfItsTime(t *testing.T) {
	led, st := absorbWorld(t)
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{twoLibs("3.0.2", 1700000100)}, ingest.IngestOptions{SnapshotPrefix: "a0",
		RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	declPath := writeFile(t, "declaration.json", oneNodeDecl)
	if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	usePolicy(t, st, writeFile(t, "one.csv", cmdPolicyB))
	path := openMergedFile(t, declPath, func(sf *review.Session) {
		planned(sf)
		for i := range sf.Items {
			sf.Items[i].Plan = strings.HasSuffix(sf.Items[i].ID, "libssl")
		}
	})
	noted := strings.Replace(cmdPolicyB, "not managed", "still not managed", 1)
	two := usePolicy(t, st, writeFile(t, "two.csv", noted))
	if err := closeSession(path, "", "local", filepath.Join(filepath.Dir(path), "plan.json"), "", "", declPath, ""); err != nil {
		t.Fatal(err)
	}
	was := pinned(t, st, path)
	rc := receiptIn(t, store.DefaultDir(path), was[0].SessionID)
	if len(was) != 1 || rc.Activation == nil || rc.Activation.Seq != two.Seq || rc.Activation.FileSHA256 != two.FileSHA256 || rc.ScopePolicy != two.Digest {
		t.Fatalf("receipt %+v (%s), kept %+v, want activation %+v", rc.Activation, rc.ScopePolicy, was, two)
	}
	f, err := merge.FinalizationOf(context.Background(), st, was[0].SessionID, rc.PayloadSHA256, rc.Activation.Seq)
	if err != nil || f == nil || f.PolicyDigest != two.Digest || f.MergeVersion != rc.Merge.Version {
		t.Fatalf("by the receipt: %+v %v", f, err)
	}
	if raw, err := st.PolicyOriginal(context.Background(), f.FileSHA256); err != nil || string(raw) != noted {
		t.Fatalf("the original: %q %v", raw, err)
	}
	managed := map[string]string{}
	for _, it := range f.Items {
		if it.Basis == "" || len(it.Evidence) != 1 || it.Evidence[0].Result == "" || len(it.Evidence[0].Observations) == 0 {
			t.Fatalf("an item without its evidence: %+v", it)
		}
		managed[it.ID[strings.LastIndex(it.ID, "/")+1:]] = it.Managed + " " + it.Evidence[0].Management
	}
	// libcrypto는 정책이 빼서 세션의 항목이 아니다. 판정한 항목만 고정한다.
	if want := map[string]string{"libssl": string(reconcile.Managed) + " " + merge.PinManaged}; !reflect.DeepEqual(managed, want) {
		t.Fatalf("managed %v, want %v", managed, want)
	}
	mixed := review.PinnedItems(review.Session{RulesetVersion: review.RulesetVersion, Items: []review.Item{{ID: "a", Managed: string(reconcile.Managed),
		Sources:         []review.EvidenceSource{{FindingID: "m"}, {FindingID: "u", ManagementUnknown: true}},
		ExcludedSources: []review.ExcludedSource{{FindingID: "x"}}}}})
	var kinds []string
	for _, e := range mixed[0].Evidence {
		kinds = append(kinds, e.FindingID+" "+e.Management)
	}
	if !slices.Equal(kinds, []string{"m managed", "u unknown", "x excluded"}) {
		t.Fatalf("the evidence of one item: %v", kinds)
	}

	usePolicy(t, st, writeFile(t, "three.csv", cmdPolicyA))
	ingestHost(t, led, "a1", "node:ab12", "web-01.corp.example", 1700000900)
	if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	if now := pinned(t, st, path); !reflect.DeepEqual(now, was) {
		t.Fatalf("the record changed:\n%+v\n%+v", was, now)
	}

	openMergedStore = func(context.Context, string, org.ID) (absorbStore, error) {
		return nil, errors.New("must not be opened")
	}
	openAbsorbStore = openMergedStore
	again := func() error {
		return closeSession(path, "", "local", filepath.Join(filepath.Dir(path), "plan.json"), "", filepath.Join(t.TempDir(), "gone.csv"), declPath, "")
	}
	if err := again(); err != nil {
		t.Fatalf("already finalized: %v", err)
	}
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for p := range sf.PolicyDecisions {
		sf.PolicyDecisions[p] = "keep"
	}
	if err := review.Save(path, sf); err != nil {
		t.Fatal(err)
	}
	if err := again(); !errors.Is(err, store.ErrSessionFinalized) {
		t.Fatalf("other content: %v", err)
	}
}

// folderWorld — web-01의 결과(libssl · libcrypto)가 든 결과 폴더와 선언.
func folderWorld(t *testing.T) (declPath, results string, res *discoveryv1.CollectionResult) {
	t.Helper()
	results = t.TempDir()
	res = twoLibs("3.0.2", 1700000100)
	res.Envelope.TargetNodeId = "web-01"
	raw, err := protojson.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(results, "web-01.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return writeFile(t, "declaration.json", oneNodeDecl), results, res
}

func loadUnder(t *testing.T, led *history.MemStore, prefix, policyPath string, res *discoveryv1.CollectionResult) {
	t.Helper()
	p, err := review.LoadAssetPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{res}, ingest.IngestOptions{SnapshotPrefix: prefix,
		RulesetVersion: normalize.RulesetVersion, Store: led, AssetPolicy: p}); err != nil {
		t.Fatal(err)
	}
}

// folderSession — 결과 폴더 세션을 파일로 연다.
func folderSession(t *testing.T, declPath, results string) string {
	t.Helper()
	sf, _, err := sessionFromResults(declPath, "local", results, "")
	if err != nil {
		t.Fatal(err)
	}
	planned(&sf)
	path := filepath.Join(t.TempDir(), "session.json")
	if err := review.Save(path, sf); err != nil {
		t.Fatal(err)
	}
	return path
}

// IC-MG179 — **기록 저장소가 있으면 결과 폴더 세션도 활성 정책으로 판정하고 확정을 고정한다(이슈 #15 결정 9).** 활성화 기록이 없으면 멈춘다. 정책을
// 바꾸면 새 확정이 거절되고 rereview -results를 안내한다. 재검토하면 관리 여부가 바뀐 항목만 결론을 잃고, 다시 서명하기 전에는 확정할 수
// 없다. 확정하면 고정 기록이 남는다(머지 버전은 빈다). 머지 세션에 -results를 주거나 결과 폴더 세션에 주지 않으면 거절한다. PQCATON_DSN이
// 없으면 파일의 정책을 쓰고 고정 기록은 남지 않는다.
func TestResultsFolderSessionFollowsTheActivePolicy(t *testing.T) {
	led, st := absorbWorld(t)
	declPath, results, res := folderWorld(t)
	loadUnder(t, led, "a", "", res)
	path := folderSession(t, declPath, results)
	plan := filepath.Join(filepath.Dir(path), "plan.json")
	closeIt := func() error { return closeSession(path, "", "local", plan, "", "", "", "") }
	again := func(dir string) error { return rereview(path, declPath, dir, "", "local", "", "", "") }

	b := usePolicy(t, st, writeFile(t, "b.csv", cmdPolicyB))
	if err := closeIt(); !errors.Is(err, review.ErrScopePolicy) || !strings.Contains(err.Error(), "rereview -results") {
		t.Fatalf("another active policy: %v", err)
	}
	if err := again(""); !errors.Is(err, review.ErrRereview) || !strings.Contains(err.Error(), "-results") {
		t.Fatalf("a results-folder session without -results: %v", err)
	}
	if err := again(results); err != nil {
		t.Fatal(err)
	}
	sf, err := review.Load(path)
	if err != nil || sf.ScopePolicyDigestV1 != b.Digest || sf.Signature != "" {
		t.Fatalf("after the rereview: %s %q %v", sf.ScopePolicyDigestV1, sf.Signature, err)
	}
	for _, it := range review.All(sf) {
		switch {
		case strings.HasSuffix(it.ID, "libssl") && (!it.Plan || sf.PolicyDecisions[it.Policy] == ""):
			t.Errorf("libssl is the same but lost its conclusion: %+v", it)
		case strings.HasSuffix(it.ID, "libcrypto") && (it.Plan || it.Managed != string(reconcile.ExcludedByPolicy)):
			t.Errorf("libcrypto is no longer managed: %+v", it)
		}
	}
	if err := closeIt(); err == nil || read(t, plan) != "<absent>" {
		t.Fatalf("finalized without signing again: %v", err)
	}
	sf.Signature = "sig"
	for p, c := range sf.PolicyDecisions {
		if c == "" {
			sf.PolicyDecisions[p] = "keep"
		}
	}
	if err := review.Save(path, sf); err != nil {
		t.Fatal(err)
	}
	if err := closeIt(); err != nil {
		t.Fatal(err)
	}
	l := pinned(t, st, path)
	if rc := receiptIn(t, store.DefaultDir(path), sf.SessionID); len(l) != 1 || l[0].Activation != b.Seq || l[0].MergeVersion != "" ||
		rc.Activation == nil || rc.Activation.Seq != b.Seq || len(l[0].Items) != len(review.All(sf)) {
		t.Fatalf("kept %+v, receipt %+v", l, rc.Activation)
	}

	if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	merged := openMergedFile(t, declPath, planned)
	if err := rereview(merged, declPath, results, "", "local", "", "", ""); !errors.Is(err, review.ErrRereview) {
		t.Fatalf("a merged session with -results: %v", err)
	}

	empty, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	openMergedStore = func(context.Context, string, org.ID) (absorbStore, error) { return memMerge{empty}, nil }
	if _, _, err := sessionFromResults(declPath, "local", results, ""); !errors.Is(err, merge.ErrNoActivePolicy) {
		t.Fatalf("no policy was ever activated: %v", err)
	}
	t.Setenv(decision.DSNEnv, "")
	path = folderSession(t, declPath, results)
	plan = filepath.Join(filepath.Dir(path), "plan.json")
	if err := closeIt(); err != nil {
		t.Fatal(err)
	}
	if sf, err = review.Load(path); err != nil {
		t.Fatal(err)
	}
	if rc := receiptIn(t, store.DefaultDir(path), sf.SessionID); rc.Activation != nil || rc.ScopePolicy == "" {
		t.Fatalf("without the record store: %+v", rc)
	}
}

// IC-MG180 — **결과 폴더 세션의 계획은 근거가 pqcota 이력에 있어야 확정한다(이슈 #15 결정 9).** 정책으로 걸러 적재한 이력에는 세션이 가리키는
// 스냅샷이 없어 거절하고, -scope-assets 없이 한 번 적재하라고 안내한다. 계획에 고른 항목이 없으면 확정한다. 정책 없이 적재하면 확정하며, 그
// 뒤 다른 결과가 최신이 되어도 확정한다. 이력에 닿지 못하면 연결 정보 없이 거절하고, PQCOTA_DSN이 없으면 확인하지 않는다.
func TestPlanEvidenceMustBeInTheHistory(t *testing.T) {
	led, _ := absorbWorld(t)
	declPath, results, res := folderWorld(t)
	loadUnder(t, led, "filtered", writeFile(t, "b.csv", cmdPolicyB), res)
	run := func(edit func(*review.Session)) error {
		t.Helper()
		path := folderSession(t, declPath, results)
		if edit != nil {
			sf, err := review.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			edit(&sf)
			if err := review.Save(path, sf); err != nil {
				t.Fatal(err)
			}
		}
		plan := filepath.Join(filepath.Dir(path), "plan.json")
		err := closeSession(path, "", "local", plan, "", "", "", "")
		if (err == nil) != (read(t, plan) != "<absent>") {
			t.Fatalf("the plan and the outcome disagree: %v", err)
		}
		return err
	}
	if err := run(nil); !errors.Is(err, upstream.ErrPlanEvidence) || !strings.Contains(err.Error(), "without -scope-assets") || !strings.Contains(err.Error(), "web-01") {
		t.Fatalf("a filtered history: %v", err)
	}
	if err := run(func(sf *review.Session) {
		for i := range sf.Items {
			sf.Items[i].Plan = false
		}
	}); err != nil {
		t.Fatalf("nothing is in the plan: %v", err)
	}
	loadUnder(t, led, "whole", "", res)
	if err := run(nil); err != nil {
		t.Fatalf("loaded without a policy: %v", err)
	}
	later := twoLibs("3.0.13", 1700000900)
	later.Envelope.TargetNodeId = "web-01"
	loadUnder(t, led, "later", "", later)
	if err := run(nil); err != nil {
		t.Fatalf("the evidence is there, only not the latest: %v", err)
	}

	was := openUpstream
	openUpstream = func(string, string) (upstream.Store, string, error) { return nil, "", upstream.ErrUnreachable }
	if err := run(nil); !errors.Is(err, upstream.ErrUnreachable) || !strings.Contains(err.Error(), "nothing was finalized") {
		t.Fatalf("the history cannot be reached: %v", err)
	}
	openUpstream = was
	t.Setenv(upstream.DSNEnv, "")
	if err := run(nil); err != nil {
		t.Fatalf("without %s: %v", upstream.DSNEnv, err)
	}
	if !slices.Contains(merge.TableNames(), merge.FinalizationTable) {
		t.Fatal("the finalization table is not one of the tables prepare-store makes")
	}
}

// IC-MG183 — **확정은 세션의 조직 하나로 정책을 읽고 고정하고 영수증과 원장을 적는다(이슈 #15 3단계 검토).** acme의 결과 폴더 세션을 -org 없이
// 확정하면 고정 기록 · 영수증 · 판정 원장이 모두 acme다. 명시한 조직이 다르면(local도) 거절하고 아무것도 쓰지 않는다. scope-status와 delta도
// -org 없이 같은 조직을 본다. v0.43.0까지 -org 없이 확정해 local로 남은 영수증은 이미 확정한 것이라 재검토도 거절한다. 그 원장은 운영자가
// -legacy-local-ledger로 지정할 때만 delta가 견준다. 그 원장에
// acme의 새 확정을 덧붙이는 것은 고정하기 전에 거절한다. 이 기계를
// 스캔한 세션은 적어 둔 조직을 쓴다.
func TestFinalizationUsesTheOrganizationOfTheSession(t *testing.T) {
	led, _ := absorbWorld(t)
	st, err := merge.NewMemStore(org.ID("acme"))
	if err != nil {
		t.Fatal(err)
	}
	open := func(_ context.Context, _ string, o org.ID) (absorbStore, error) {
		if o != "acme" {
			return nil, errors.New("opened for " + string(o))
		}
		return memMerge{st}, nil
	}
	openAbsorbStore, openMergedStore = open, open
	usePolicy(t, st, "")
	_, results, res := folderWorld(t)
	declPath := writeFile(t, "declaration.json", `{"org":"acme","scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	loadUnder(t, led, "a", "", res)
	path := folderSession(t, declPath, results)
	dir := filepath.Dir(path)
	plan, ledger := filepath.Join(dir, "plan.json"), filepath.Join(dir, "judgments.jsonl")
	closeAs := func(given string) error { return closeSession(path, ledger, given, plan, "", "", "", "") }

	for _, other := range []string{"local", "beta"} {
		if err := closeAs(other); !errors.Is(err, review.ErrSessionOrg) || read(t, plan) != "<absent>" || read(t, ledger) != "<absent>" {
			t.Fatalf("-org %s: %v", other, err)
		}
		if _, err := stdout(t, func() error { return closeSession(path, "", other, "", "", "", "", "") }); !errors.Is(err, review.ErrSessionOrg) {
			t.Fatalf("-org %s to stdout: %v", other, err)
		}
	}
	if n := len(pinned(t, st, path)); n != 0 {
		t.Fatalf("%d finalization(s) kept by a refused close", n)
	}
	if err := closeAs(""); err != nil {
		t.Fatal(err)
	}
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	receipt := func(p, o, session string) *store.Receipt {
		t.Helper()
		s, err := store.Open(store.DefaultDir(p), store.Options{})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		rc, err := s.Finalized(store.Identity{Kind: "review", Org: o, SessionID: session})
		if err != nil {
			t.Fatal(err)
		}
		return rc
	}
	l, rc := pinned(t, st, path), receipt(path, "acme", sf.SessionID)
	if len(l) != 1 || rc == nil || rc.Activation == nil || rc.Activation.Seq != l[0].Activation || receipt(path, "local", sf.SessionID) != nil {
		t.Fatalf("kept %+v, receipt %+v", l, rc)
	}
	if got := read(t, ledger); !strings.Contains(got, `"org":"acme"`) || strings.Contains(got, `"org":"local"`) {
		t.Fatalf("ledger:\n%s", got)
	}
	if err := closeAs("acme"); err != nil || len(pinned(t, st, path)) != 1 {
		t.Fatalf("again with -org acme: %v", err)
	}
	var status bytes.Buffer
	if err := scopeStatus(&status, path, "", ""); err != nil || !strings.Contains(status.String(), "lock none") {
		t.Fatalf("scope-status: %v\n%s", err, status.String())
	}
	now := func(o string) (review.Session, error) {
		s, _, err := sessionFromResults(declPath, o, results, "")
		return s, err
	}
	unchanged := func(ledger string, legacy bool) {
		t.Helper()
		if out, err := stdout(t, func() error { return delta(ledger, "", legacy, now) }); err != nil || strings.TrimSpace(out) != "[]" {
			t.Fatalf("delta: %v\n%s", err, out)
		}
	}
	unchanged(ledger, false)

	// 앞 판이 -org 없이 확정해 local로 남긴 영수증과 원장.
	acmeDir := dir
	path = folderSession(t, declPath, results)
	dir = filepath.Dir(path)
	plan, ledger = filepath.Join(dir, "plan.json"), filepath.Join(dir, "judgments.jsonl")
	if sf, err = review.Load(path); err != nil {
		t.Fatal(err)
	}
	payload, err := review.PayloadSHA256(sf, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	o, err := review.Outputs(sf, "local", true, 1700000500)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenCommand(store.DefaultDir(path), []string{path, plan, ledger}, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Finalize(store.Identity{Kind: "review", Org: "local", SessionID: sf.SessionID}, payload,
		[]store.Change{{Path: path, Content: o.Session}, {Path: plan, Content: o.Plan}}, []store.Addition{{Path: ledger, Data: o.Judgments}}, store.CommandWait)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	was := read(t, ledger)
	if err := closeAs(""); err != nil || len(pinned(t, st, path)) != 0 || receipt(path, "acme", sf.SessionID) != nil || read(t, ledger) != was {
		t.Fatalf("finalized by an earlier version under local: %v", err)
	}
	// local 원장이 앞 판의 acme 것인지 실제 local의 것인지는 파일로 알 수 없다. 운영자가 지정할 때만 견준다.
	for _, given := range []string{"", "acme"} {
		if out, err := stdout(t, func() error { return delta(ledger, given, false, now) }); !errors.Is(err, decision.ErrOrgMismatch) ||
			!strings.Contains(err.Error(), "-legacy-local-ledger") || out != "" {
			t.Fatalf("a local ledger compared with acme (-org %q): %v\n%s", given, err, out)
		}
	}
	unchanged(ledger, true)
	if err := delta(filepath.Join(acmeDir, "judgments.jsonl"), "", true, now); !errors.Is(err, decision.ErrOrgMismatch) {
		t.Fatalf("a ledger of acme given as an old local one: %v", err)
	}
	// 그 확정은 재검토로도 바꾸지 못한다. 제자리에도, 새 파일에도 쓰지 않는다.
	done, again := read(t, path), filepath.Join(dir, "again.json")
	usePolicy(t, st, writeFile(t, "b.csv", cmdPolicyB)) // 재검토하면 세션이 바뀌는 자리다
	for _, out := range []string{"", again} {
		if err := rereview(path, declPath, results, out, "", "", "", ""); !errors.Is(err, store.ErrSessionFinalized) ||
			read(t, path) != done || read(t, again) != "<absent>" {
			t.Fatalf("rereview of a session finalized under local (-o %q): %v", out, err)
		}
	}
	path = folderSession(t, declPath, results) // 그 원장에 acme의 새 확정을 덧붙이지 않는다
	ledger = filepath.Join(filepath.Dir(path), "judgments.jsonl")
	if err := os.WriteFile(ledger, []byte(was), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := closeSession(path, ledger, "", filepath.Join(filepath.Dir(path), "plan.json"), "", "", "", ""); !errors.Is(err, decision.ErrOrgMismatch) ||
		!strings.Contains(err.Error(), "nothing was finalized") || len(pinned(t, st, path)) != 0 || read(t, ledger) != was {
		t.Fatalf("a ledger of another organization: %v", err)
	}

	for _, c := range []struct {
		sf          review.Session
		given, want string
	}{
		{review.Session{Scope: "this-machine", Org: "acme"}, "", "acme"},
		{review.Session{Scope: "this-machine", Org: "acme"}, "local", ""},
		{review.Session{Scope: "this-machine"}, "beta", "beta"},
		{review.Session{Scope: "this-machine"}, "", "local"},
		{review.Session{Scope: "org://local"}, "", "local"},
	} {
		if got, err := c.sf.OrgFor(c.given); got != c.want || errors.Is(err, review.ErrSessionOrg) != (c.want == "") {
			t.Errorf("%+v given %q: %q %v", c.sf, c.given, got, err)
		}
	}
}

// IC-MG184 — **활성 정책으로 하는 확정은 고정 기록을 우회하지 못한다(이슈 #15 3단계 검토).** 결과 폴더 세션도 -o 없이 확정하지 못하고, 파일의
// 정책으로 연 세션을 기록 저장소를 두고 확정할 때도 같다. 활성 정책으로 연 세션은 PQCATON_DSN 없이 확정 · 재검토 · 새 회차를 거절한다. 정책
// 파일이 활성 정책과 같아도 거절하고 아무것도 쓰지 않는다. 이미 확정했으면 PQCATON_DSN 없이도 「이미 확정함」이다. 세션을 다시 그려도 정책의
// 출처가 지워지지 않는다.
func TestActivePolicyFinalizationIsAlwaysKept(t *testing.T) {
	led, st := absorbWorld(t)
	declPath, results, res := folderWorld(t)
	loadUnder(t, led, "a", "", res)
	file := writeFile(t, "b.csv", cmdPolicyB)
	usePolicy(t, st, file)
	path := folderSession(t, declPath, results)
	before := read(t, path)
	plan := filepath.Join(filepath.Dir(path), "plan.json")
	toStdout := func(p string) {
		t.Helper()
		out, err := stdout(t, func() error { return closeSession(p, "", "", "", "", "", "", "") })
		if !errors.Is(err, store.ErrNeedOutput) || !strings.Contains(err.Error(), "-o plan.json") || out != "" || len(pinned(t, st, p)) != 0 {
			t.Fatalf("without -o: %v\n%s", err, out)
		}
		noReceipt(t, p)
	}
	toStdout(path)

	dsn := os.Getenv(decision.DSNEnv)
	t.Setenv(decision.DSNEnv, "")
	for name, run := range map[string]func() error{
		"close":     func() error { return closeSession(path, "", "", "", "", file, "", "") },
		"close -o":  func() error { return closeSession(path, "", "", plan, "", file, "", "") },
		"rereview":  func() error { return rereview(path, declPath, results, "", "", "", file, "") },
		"new-round": func() error { return newRound(path, declPath, results, file, "local", plan, "", "") },
	} {
		out, err := stdout(t, run)
		if !errors.Is(err, review.ErrScopePolicy) || !strings.Contains(err.Error(), decision.DSNEnv) || out != "" ||
			read(t, plan) != "<absent>" || read(t, path) != before {
			t.Errorf("%s without the record store: %v", name, err)
		}
	}
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	redrawn := sf
	redrawn.PolicySource = ""
	if got := review.Carry(sf, redrawn); got.PolicySource != review.PolicySourceActive {
		t.Errorf("drawing the session again dropped the policy source: %q", got.PolicySource)
	}
	byFile, _, err := sessionFromResults(declPath, "local", results, file)
	if err != nil || byFile.PolicySource != "" {
		t.Fatalf("opened under a file: %q %v", byFile.PolicySource, err)
	}
	planned(&byFile)
	other := filepath.Join(t.TempDir(), "session.json")
	if err := review.Save(other, byFile); err != nil {
		t.Fatal(err)
	}

	t.Setenv(decision.DSNEnv, dsn)
	toStdout(other)
	if err := closeSession(path, "", "", plan, "", "", "", ""); err != nil || len(pinned(t, st, path)) != 1 {
		t.Fatalf("with the record store: %v", err)
	}
	t.Setenv(decision.DSNEnv, "")
	if err := closeSession(path, "", "", plan, "", "", "", ""); err != nil {
		t.Fatalf("already finalized, without the record store: %v", err)
	}
}
