// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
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
	"strings"
	"sync"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

const (
	cmdPolicyA = "action,runtime,lib,app_key,note\nexclude,*,*,/usr/sbin/sshd*,os patching\n"
	cmdPolicyB = "action,runtime,lib,app_key,note\nexclude,openssl,libcrypto*,*,not managed\n"
)

// scopeWorld: 선언 · 관측 결과(web 노드, libssl과 libcrypto) · 정책 A로 연 세션 · 활성 정책 A · 자산 스코프 화면에서 확정한 정책 B(그
// 출력을 적은 scope 영수증과 함께)가 있는 폴더.
type scopeWorld struct {
	dir, sess, decl, results, active, candidate, scopeSess string
}

func newScopeWorld(t *testing.T) scopeWorld {
	t.Helper()
	dir, _, declPath, results := oldRound(t)
	w := scopeWorld{dir: dir, sess: filepath.Join(dir, "session.json"), decl: declPath, results: results,
		active: filepath.Join(dir, "scope-assets.csv"), candidate: filepath.Join(dir, "asset-scope.csv"),
		scopeSess: filepath.Join(dir, "scope-session.json")}
	cbom := `{"bomFormat":"CycloneDX","specVersion":"1.6","components":[
      {"type":"cryptographic-asset","name":"libssl","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"}]},
      {"type":"cryptographic-asset","name":"libcrypto","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"}]}]}`
	res := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{TargetNodeId: "web", CollectorId: "openssl-collector",
		CollectedAt: timestamppb.New(time.Unix(1700000100, 0).UTC()), DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx: []byte(cbom), CyclonedxSpecVersion: "1.6",
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}}}
	b, _ := protojson.Marshal(res)
	for p, c := range map[string][]byte{filepath.Join(results, "r0.json"): b, w.active: []byte(cmdPolicyA), w.candidate: []byte(cmdPolicyB)} {
		if err := os.WriteFile(p, c, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sf, _, err := sessionFromResults(declPath, "local", results, w.active)
	if err != nil {
		t.Fatal(err)
	}
	if err := review.Save(w.sess, sf); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.DefaultDir(w.sess), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.AcquireRun(); err != nil {
		t.Fatal(err)
	}
	cb := []byte(cmdPolicyB)
	sess, err := invscope.EncodeSession(invscope.Session{SessionID: "scope-1", Org: "local", Reviewer: "lee", Signature: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinalizeChecked(store.Identity{Kind: "scope", Org: "local", SessionID: "scope-1"}, []string{w.scopeSess, w.candidate}, store.Check{},
		store.Sum(cb), time.Second, func() (store.Parts, error) {
			return store.Parts{PayloadSHA256: store.Sum(cb), Replace: []store.Change{{Path: w.scopeSess, Content: sess}, {Path: w.candidate, Content: cb}}}, nil
		}); err != nil {
		t.Fatal(err)
	}
	return w
}

// candidateArgs — 확정한 후보를 활성화하는 입력.
func (w scopeWorld) candidateArgs() activateArgs {
	return activateArgs{candidate: w.candidate, scopeSession: w.scopeSess, orgName: "local"}
}

// legacy — 세션을 정책 지문이 없는 옛 꼴로 되돌린다. 기준선 회차의 대상이다.
func (w scopeWorld) legacy(t *testing.T) string {
	t.Helper()
	sf, err := review.Load(w.sess)
	if err != nil {
		t.Fatal(err)
	}
	sf.ScopePolicyDigestV1 = ""
	if err := review.Save(w.sess, sf); err != nil {
		t.Fatal(err)
	}
	return read(t, w.sess)
}

func (w scopeWorld) baseline(upstreamOrg string) error {
	return baselineRound(w.sess, w.decl, w.results, w.active, "local", "", upstreamOrg, false)
}

func roundReceipt(t *testing.T, w scopeWorld, kind, oldID string) *store.Receipt {
	t.Helper()
	st, err := store.Open(store.DefaultDir(w.sess), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rc, err := st.RoundReceiptOf(kind, store.Identity{Kind: "review", Org: "local", SessionID: oldID})
	if err != nil {
		t.Fatal(err)
	}
	return rc
}

// memStore — 메모리 이력을 upstream.Store로. 시험의 openUpstream이 돌려준다.
type memStore struct{ upstream.Lookup }

func (memStore) Close() {}

// ingested: 결과를 정책 policy로 적재한 메모리 이력.
func ingested(t *testing.T, results, policyPath string) *history.MemStore {
	t.Helper()
	policy, err := review.LoadAssetPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, flaws := resultio.LoadDir(results)
	if len(flaws) != 0 {
		t.Fatal(flaws)
	}
	mem := history.NewMemStore()
	if _, err := ingest.IngestWith(loaded, ingest.IngestOptions{SnapshotPrefix: "t", RulesetVersion: normalize.RulesetVersion,
		Store: mem, AssetPolicy: policy}); err != nil {
		t.Fatal(err)
	}
	return mem
}

// useUpstream: openUpstream이 l을 돌려주게 건다. PQCOTA_DSN도 채운다.
func useUpstream(t *testing.T, l upstream.Lookup) {
	t.Helper()
	t.Setenv("PQCOTA_DSN", "memory://test")
	prev := openUpstream
	openUpstream = func(dsn, org string) (upstream.Store, string, error) {
		if dsn == "" {
			return nil, "", upstream.ErrNoDSN
		}
		return memStore{l}, org, nil
	}
	t.Cleanup(func() { openUpstream = prev })
}

// upstreamWith: 결과를 정책 policy로 적재한 메모리 pqcota 이력을 openUpstream에 건다.
func upstreamWith(t *testing.T, results, policyPath string) {
	t.Helper()
	useUpstream(t, ingested(t, results, policyPath))
}

// IC-D33 — **activate-scope는 자산 스코프 세션이 확정한 정책을 기록 저장소에 활성화한다(이슈 #15 결정 6).** 승인자는 그 세션의 검토자다.
// 확정이 쓴 그대로가 아닌 후보나 세션 파일은 거절하고 아무것도 쓰지 않는다. 결과 폴더 · pqcota 이력 · 판정 세션은 쓰지 않는다: 이력을 열지
// 않고, 판정 세션과 -scope-assets 파일은 그대로다. 원문까지 같은 정책을 다시 활성화하면 아무것도 쓰지 않는다. v0.43.0까지의 인자를 주면
// 바뀐 쓰임을 알리고 멈춘다. PQCATON_DSN이 없으면 멈춘다.
func TestActivateScopeCommand(t *testing.T) {
	w := newScopeWorld(t)
	_, st := absorbWorld(t)
	openAbsorbHistory = func(string, string) (absorbHistory, error) { return nil, errors.New("the history must not be opened") }
	activations := func() []merge.PolicyActivation {
		t.Helper()
		l, err := st.PolicyActivations(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	before := read(t, w.sess)
	for name, a := range map[string]activateArgs{
		"nothing":                  {orgName: "local"},
		"a candidate alone":        {orgName: "local", candidate: w.candidate},
		"a session alone":          {orgName: "local", scopeSession: w.scopeSess},
		"adopting without a name":  {orgName: "local", adoptNone: true},
		"two ways at once":         {orgName: "local", adoptNone: true, adopt: w.active, operator: "kim"},
		"adopting and a candidate": {orgName: "local", adopt: w.active, operator: "kim", candidate: w.candidate, scopeSession: w.scopeSess},
	} {
		if err := activateScope(io.Discard, a); !errors.Is(err, errActivateUsage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	old := w.candidateArgs()
	old.old = true
	if err := activateScope(io.Discard, old); !errors.Is(err, errActivateOld) {
		t.Errorf("the arguments of v0.43.0: %v", err)
	}
	named := w.candidateArgs()
	named.operator = "someone"
	if err := activateScope(io.Discard, named); err == nil || !strings.Contains(err.Error(), "takes no -operator") {
		t.Errorf("an operator with a candidate: %v", err)
	}
	for path, edit := range map[string]string{w.candidate: cmdPolicyB + "exclude,*,*,/opt/*,hand edit\n", w.scopeSess: strings.Replace(read(t, w.scopeSess), "lee", "eve", 1)} {
		was := read(t, path)
		if err := os.WriteFile(path, []byte(edit), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := activateScope(io.Discard, w.candidateArgs()); !errors.Is(err, rulesetround.ErrNoCandidate) {
			t.Errorf("%s edited by hand: %v, want ErrNoCandidate", filepath.Base(path), err)
		}
		if err := os.WriteFile(path, []byte(was), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	other := w.candidateArgs()
	other.orgName = "another"
	if err := activateScope(io.Discard, other); !errors.Is(err, rulesetround.ErrNoCandidate) {
		t.Errorf("a session of another organization: %v", err)
	}
	if n := len(activations()); n != 1 {
		t.Fatalf("a refused activation was recorded: %d", n)
	}

	var out bytes.Buffer
	if err := activateScope(&out, w.candidateArgs()); err != nil {
		t.Fatal(err)
	}
	l := activations()
	a := l[len(l)-1]
	want, _ := invscope.PolicyFileDigest(w.candidate)
	if len(l) != 2 || a.Seq != 2 || a.Digest != want || a.FileSHA256 != store.Sum([]byte(cmdPolicyB)) || a.Approver != "lee" ||
		a.Source != merge.ActivatedCandidate || a.ScopeSession != "scope-1" {
		t.Fatalf("activation %+v", l)
	}
	if !strings.Contains(out.String(), "approved by lee") || !strings.Contains(out.String(), "rereview the sessions") {
		t.Fatalf("output:\n%s", out.String())
	}
	if read(t, w.sess) != before || read(t, w.active) != cmdPolicyA {
		t.Error("activating touched the review session or the -scope-assets file")
	}
	out.Reset()
	if err := activateScope(&out, w.candidateArgs()); err != nil || len(activations()) != 2 || !strings.Contains(out.String(), "already active") {
		t.Errorf("activating the same policy again: %v, %d, %s", err, len(activations()), out.String())
	}
	t.Setenv(decision.DSNEnv, "")
	if err := activateScope(io.Discard, w.candidateArgs()); err == nil || !strings.Contains(err.Error(), decision.DSNEnv) {
		t.Errorf("without the record store: %v", err)
	}
}

// IC-D34 — **pqcota에 닿지 못하면 기준선 회차를 열지 않는다.** ErrUnreachable이고 아무것도 쓰지 않는다.
func TestBaselineNeedsTheHistory(t *testing.T) {
	w := newScopeWorld(t)
	before := w.legacy(t)
	useUpstream(t, downLookup{})
	if err := w.baseline("local"); !errors.Is(err, upstream.ErrUnreachable) {
		t.Errorf("pqcota down: err = %v, want ErrUnreachable", err)
	}
	if read(t, w.active) != cmdPolicyA || read(t, w.sess) != before {
		t.Fatal("a refused baseline touched the policy or the session")
	}
}

// downLookup — 조회가 실패하는 pqcota 이력.
type downLookup struct{}

func (downLookup) ByContentHashV1(string, string, string) (*history.Snapshot, error) {
	return nil, errors.New("connection refused")
}
func (downLookup) Latest(string) (*history.Snapshot, error) {
	return nil, errors.New("connection refused")
}
func (downLookup) ByContentHashV2(string, string, string) (*history.Snapshot, error) {
	return nil, errors.New("connection refused")
}
func (downLookup) SnapshotsByContentHashV1(string, string, string) ([]*history.Snapshot, error) {
	return nil, errors.New("connection refused")
}

// IC-D35 — **baseline도 같은 대조를 거친다.** -confirm-ingest는 지원 종료 오류다. 지문이 이미 있는 세션은 거절한다. pqcota가
// 다른 정책으로 적재돼 있으면 거절하고 아무것도 쓰지 않는다. 지금 정책으로 적재돼 있으면 새 세션이 지금 정책의 지문을 들고
// scope-baseline 처리 기록의 basis가 upstream-verified다.
func TestBaselineCommand(t *testing.T) {
	w := newScopeWorld(t)
	if err := baselineRound(w.sess, w.decl, w.results, w.active, "local", "", "local", true); !errors.Is(err, errConfirmIngest) {
		t.Errorf("-confirm-ingest: err = %v, want errConfirmIngest", err)
	}
	upstreamWith(t, w.results, w.active)
	if err := baselineRound(w.sess, w.decl, w.results, w.active, "local", "", "local", false); !errors.Is(err, rulesetround.ErrNotBaseline) {
		t.Errorf("a session with a digest: err = %v, want ErrNotBaseline", err)
	}
	sf, _ := review.Load(w.sess)
	sf.ScopePolicyDigestV1 = ""
	if err := review.Save(w.sess, sf); err != nil {
		t.Fatal(err)
	}
	legacy := read(t, w.sess)
	upstreamWith(t, w.results, w.candidate)
	if err := baselineRound(w.sess, w.decl, w.results, w.active, "local", "", "local", false); !errors.Is(err, upstream.ErrMissing) {
		t.Errorf("pqcota under another policy: err = %v, want ErrMissing", err)
	}
	if read(t, w.sess) != legacy {
		t.Fatal("a refused baseline rewrote the session")
	}
	upstreamWith(t, w.results, w.active)
	if err := baselineRound(w.sess, w.decl, w.results, w.active, "local", "", "local", false); err != nil {
		t.Fatal(err)
	}
	next, _ := review.Load(w.sess)
	want, _ := invscope.PolicyFileDigest(w.active)
	if next.ScopePolicyDigestV1 != want || next.SessionID == sf.SessionID {
		t.Errorf("new session: id %s digest %s", next.SessionID, next.ScopePolicyDigestV1)
	}
	if rc := roundReceipt(t, w, rulesetround.ScopeBaselineReceipt, sf.SessionID); rc == nil || rc.Round == nil || rc.Round.Basis != rulesetround.BasisUpstream {
		t.Errorf("receipt basis: %+v", rc)
	}
}

// changingLookup — 대조하는 동안 결과 폴더에 파일을 더한다(대조와 잠금 사이에 입력이 바뀌는 경우).
type changingLookup struct {
	upstream.Lookup
	results string
	once    sync.Once
}

func (c *changingLookup) Latest(node string) (*history.Snapshot, error) {
	c.once.Do(func() { _ = os.WriteFile(filepath.Join(c.results, "late.json"), []byte("{}"), 0o644) })
	return c.Lookup.Latest(node)
}

// IC-D37 — **입력 스냅샷은 대조보다 먼저 뜬다.** 대조가 통과해도 그 사이에 결과 폴더가 바뀌었으면 잠금 안에서 ErrStale로
// 거절하고 아무것도 쓰지 않는다. 대조하지 않은 입력으로 upstream-verified를 쓰지 않는다.
func TestBaselineSnapshotsBeforeReconciling(t *testing.T) {
	w := newScopeWorld(t)
	before := w.legacy(t)
	old, _ := review.Load(w.sess)
	useUpstream(t, &changingLookup{Lookup: ingested(t, w.results, w.active), results: w.results})
	if err := w.baseline("local"); !errors.Is(err, store.ErrStale) {
		t.Errorf("results changed during the reconciliation: err = %v, want ErrStale", err)
	}
	if read(t, w.active) != cmdPolicyA || read(t, w.sess) != before {
		t.Fatal("a refused baseline touched the policy or the session")
	}
	if rc := roundReceipt(t, w, rulesetround.ScopeBaselineReceipt, old.SessionID); rc != nil {
		t.Error("a record was written for inputs that were not reconciled")
	}
}

// IC-D36 — **activate-scope -dry-run은 같은 검사를 하고 아무것도 쓰지 않으며, scope-status는 활성화 기록을 적는다.** 첫 활성화 전의
// scope-status는 none이고, 채택하기 전에는 후보를 활성화하지 못한다(-dry-run도 같다). 채택은 처음 한 번이고, 활성화 기록이 있는데 다른 정책을 채택하면 거절한다. 세션을 주면 그 세션의 지문 · 잠금도
// 한 줄씩 적는다. PQCATON_DSN이 없으면 활성 정책은 -scope-assets 파일이고, 세션도 없으면 멈춘다.
func TestActivateScopeDryRunAndStatus(t *testing.T) {
	w := newScopeWorld(t)
	absorbWorld(t)
	st, err := merge.NewMemStore(org.ID("local")) // 활성화 기록이 없는 저장소
	if err != nil {
		t.Fatal(err)
	}
	openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) { return memMerge{st}, nil }
	openMergedStore = openAbsorbStore
	status := func(sess, file string) string {
		t.Helper()
		var out bytes.Buffer
		if err := scopeStatus(&out, sess, file, "local"); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	run := func(a activateArgs) (string, error) {
		a.orgName = "local"
		var out bytes.Buffer
		err := activateScope(&out, a)
		return out.String(), err
	}
	if got := status("", ""); got != "activation none\nactive none\n" {
		t.Fatalf("before the first activation: %q", got)
	}
	dry := w.candidateArgs()
	dry.dry = true
	for _, a := range []activateArgs{dry, w.candidateArgs()} {
		if got, err := run(a); !errors.Is(err, merge.ErrNoActivePolicy) || !strings.Contains(err.Error(), "-adopt") || got != "" {
			t.Fatalf("a candidate before adopting (dry run %v): %v %s", a.dry, err, got)
		}
	}
	for _, a := range []activateArgs{{adoptNone: true, operator: "kim", dry: true}, {adopt: w.active, operator: "kim", dry: true}} {
		if got, err := run(a); err != nil || !strings.Contains(got, "activation 1 would make") {
			t.Fatalf("dry run: %v %s", err, got)
		}
	}
	if l, _ := st.PolicyActivations(context.Background()); len(l) != 0 {
		t.Fatalf("a dry run wrote %+v", l)
	}
	if _, err := run(activateArgs{adopt: w.active, operator: "kim"}); err != nil {
		t.Fatal(err)
	}
	if got, err := run(activateArgs{adopt: w.active, operator: "kim"}); err != nil || !strings.Contains(got, "already active") {
		t.Fatalf("adopting the active policy again: %v %s", err, got)
	}
	for _, d := range []bool{true, false} {
		if _, err := run(activateArgs{adoptNone: true, operator: "kim", dry: d}); !errors.Is(err, merge.ErrPolicyAdopted) {
			t.Fatalf("adopting another policy (dry run %v): %v", d, err)
		}
	}

	active, _ := invscope.PolicyFileDigest(w.active)
	sf, _ := review.Load(w.sess)
	tail := "session " + sf.ScopePolicyDigestV1 + "\nsession_id " + sf.SessionID + "\nlock "
	got := status(w.sess, w.active)
	if !strings.HasPrefix(got, "activation 1\nactive "+active+"\nfile "+store.Sum([]byte(cmdPolicyA))+"\napprover kim\nactivated_at ") ||
		!strings.HasSuffix(got, tail+"none\n") {
		t.Errorf("scope-status = %q", got)
	}
	if _, err := run(w.candidateArgs()); err != nil {
		t.Fatal(err)
	}
	if got := status(w.sess, ""); !strings.HasPrefix(got, "activation 2\n") || strings.HasSuffix(got, "lock none\n") {
		t.Errorf("a session of the earlier policy: %q", got)
	}
	if err := scopeStatus(io.Discard, "", w.active, "local"); !errors.Is(err, merge.ErrPolicyFileDiffers) {
		t.Errorf("a file that is not the active policy: %v", err)
	}

	t.Setenv(decision.DSNEnv, "")
	if got := status(w.sess, w.active); got != "active "+active+"\n"+tail+"none\n" {
		t.Errorf("without the record store: %q", got)
	}
	if err := scopeStatus(io.Discard, "", "", "local"); err == nil {
		t.Error("without the record store and a session")
	}
}

// IC-MG172 — **activate-scope -dry-run은 파일을 하나도 바꾸지 않는다(이슈 #15 2단계 검토).** 끝나지 않은 파일 트랜잭션이 있으면 준비만 된
// 것이든 적용하다 멈춘 것이든 복구하지 않고 ErrInProgress로 멈춘다. 같은 명령을 -dry-run 없이 돌리면 복구하고 활성화한다. 끝나지 않은 것이
// 없으면 화면이 실행 잠금을 쥐고 있어도 통과하고, 잠금 파일도 새로 만들지 않는다. 상태 디렉토리가 없으면 만들지 않고 ErrNoCandidate다.
func TestActivateScopeDryRunWritesNoFile(t *testing.T) {
	files := func(dir string) map[string]string {
		t.Helper()
		m := map[string]string{}
		if err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			m[p] = fi.Mode().String()
			if !d.IsDir() {
				m[p] += " " + fi.ModTime().String() + " " + read(t, p)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	boom := errors.New("boom")
	for _, point := range []string{store.FaultRecordPrepared, store.FaultApply} {
		t.Run(point, func(t *testing.T) {
			w := newScopeWorld(t)
			_, st := absorbWorld(t)
			dry := w.candidateArgs()
			dry.dry = true
			ready := func(what string) {
				t.Helper()
				was := files(w.dir)
				var out bytes.Buffer
				if err := activateScope(&out, dry); err != nil || !strings.Contains(out.String(), "activation 2 would make") {
					t.Fatalf("%s: %v %s", what, err, out.String())
				}
				if !reflect.DeepEqual(files(w.dir), was) {
					t.Fatalf("%s: a dry run changed the files", what)
				}
			}
			ready("nothing unfinished")

			s, err := store.Open(store.DefaultDir(w.sess), store.Options{Fault: func(p, _ string) error {
				if p == point {
					return boom
				}
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AcquireRun(); err != nil {
				t.Fatal(err)
			}
			ready("the screen is running")
			lock := filepath.Join(w.dir, store.TargetLockName)
			if err := os.Remove(lock); err != nil {
				t.Fatal(err)
			}
			ready("no lock file")
			if err := s.Do(store.Tx{Kind: "save", Org: "local", SessionID: "x", Replace: []store.Change{{Path: w.active, Content: []byte("changed")}}},
				time.Second); !errors.Is(err, boom) {
				t.Fatal(err)
			}
			s.Close()

			was := files(w.dir)
			var out bytes.Buffer
			if err := activateScope(&out, dry); !errors.Is(err, store.ErrInProgress) || out.Len() != 0 {
				t.Fatalf("an unfinished transaction: %v %s", err, out.String())
			}
			if !reflect.DeepEqual(files(w.dir), was) {
				t.Fatal("a dry run recovered the transaction")
			}
			if l, _ := st.PolicyActivations(context.Background()); len(l) != 1 {
				t.Fatalf("a dry run was recorded: %+v", l)
			}

			want := cmdPolicyA // 준비만 된 것은 걷고, 적용하다 멈춘 것은 끝까지 간다
			if point == store.FaultApply {
				want = "changed"
			}
			if err := activateScope(io.Discard, w.candidateArgs()); err != nil || read(t, w.active) != want {
				t.Fatalf("without -dry-run: %v, %q", err, read(t, w.active))
			}

			if err := os.RemoveAll(store.DefaultDir(w.sess)); err != nil {
				t.Fatal(err)
			}
			if err := activateScope(io.Discard, dry); !errors.Is(err, rulesetround.ErrNoCandidate) {
				t.Fatalf("no state directory: %v", err)
			}
			if _, err := os.Lstat(store.DefaultDir(w.sess)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("a dry run made the state directory")
			}
		})
	}
}

// IC-D38 — **pqcota 이력의 조직은 판정 조직이다.** -upstream-org에 -org와 다른 조직을 주면 pqcota 이력을 열지 않고 ErrOrg로
// 멈춘다. 같은 값은 받는다. 판정 세션의 조직이 -org와 다르면 조회하지 않고 ErrOrg다. 어느 경우에도 정책 · 세션이 그대로다.
func TestUpstreamOrganizationIsTheJudgmentsOrganization(t *testing.T) {
	w := newScopeWorld(t)
	opened := 0
	mem := ingested(t, w.results, w.active)
	w.legacy(t)
	t.Setenv("PQCOTA_DSN", "memory://test")
	prev := openUpstream
	t.Cleanup(func() { openUpstream = prev })
	openUpstream = func(_, org string) (upstream.Store, string, error) { opened++; return memStore{mem}, org, nil }
	if err := w.baseline("other-corp"); !errors.Is(err, upstream.ErrOrg) || opened != 0 {
		t.Errorf("another -upstream-org: err = %v, opened %d times; want ErrOrg without opening", err, opened)
	}
	sf, _ := review.Load(w.sess)
	sf.Scope = "org://other-corp"
	if err := review.Save(w.sess, sf); err != nil {
		t.Fatal(err)
	}
	moved := read(t, w.sess)
	counted := &countLookup{Lookup: mem}
	openUpstream = func(_, org string) (upstream.Store, string, error) { opened++; return memStore{counted}, org, nil }
	if err := w.baseline("local"); !errors.Is(err, upstream.ErrOrg) || counted.calls != 0 {
		t.Errorf("a session of another organization: err = %v, looked up %d times; want ErrOrg without a lookup", err, counted.calls)
	}
	if read(t, w.active) != cmdPolicyA || read(t, w.sess) != moved {
		t.Fatal("a refused activation touched the policy or the session")
	}
}

// countLookup — 조회 횟수만 센다.
type countLookup struct {
	upstream.Lookup
	calls int
}

func (c *countLookup) ByContentHashV1(node, ruleset, digest string) (*history.Snapshot, error) {
	c.calls++
	return c.Lookup.ByContentHashV1(node, ruleset, digest)
}

func (c *countLookup) Latest(node string) (*history.Snapshot, error) {
	c.calls++
	return c.Lookup.Latest(node)
}
