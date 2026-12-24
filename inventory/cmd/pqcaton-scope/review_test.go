// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

// observedLibcrypto — node에서 libcrypto를 관측한 결과 폴더.
func observedLibcrypto(t *testing.T, node string) string {
	t.Helper()
	dir := t.TempDir()
	raw, err := protojson.Marshal(&discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "openssl-collector",
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CyclonedxSpecVersion: "1.6",
		CbomCyclonedx: []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset","name":"libcrypto",
			"properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},{"name":"pqcota:openssl.version","value":"3.0.2"},
			{"name":"pqcota:openssl.fork","value":"OpenSSL"}]}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "r.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// finalized — 계층 하나를 열어 확정한다. conclude가 거짓이면 결론을 비워 둔다(철회에는 필수가 아니다).
func finalized(t *testing.T, layer, base, policy, ledger string, conclude bool) {
	t.Helper()
	sf := openSession(t, []string{layer}, base, "acme")
	sf.Reviewer, sf.Signature = "kim", "ok"
	for l := range sf.LayerDecisions {
		if conclude {
			sf.LayerDecisions[l] = "approved"
		}
	}
	if err := closeSession(saveSession(t, t.TempDir(), sf), ledger, "acme", policy, filepath.Join(filepath.Dir(policy), ".pqcaton")); err != nil {
		t.Fatal(err)
	}
}

func reasons(t *testing.T, policy, results, ledger string, ttl int64) []string {
	t.Helper()
	out, err := capture(t, func() error { return review(policy, results, ledger, "acme", ttl) })
	if err != nil {
		t.Fatal(err)
	}
	var items []scope.ReviewItem
	if err := json.Unmarshal([]byte(out), &items); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got []string
	for _, i := range items {
		got = append(got, i.Reason)
	}
	return got
}

// IC-S37 — **확정이 쓴 원장을 그대로 재검토에 준다.** 승인한 제외는 올라오지 않고 유효기간을 넘기면 올라온다. 결론 없이 거둔 뒤 승인 없이 다시
// 쓰는 규칙은 철회로 올라오고, 다시 승인하면 올라오지 않는다. 자산의 판정만 있는 원장은 승인이 아니다. 앞 판의 원장은 확인할 수 없다고
// 올라오고, 같은 계층을 -base 없이 다시 열어 확정하면 풀린다. -base를 주면 올라올 규칙이 없어 풀리지 않는다.
func TestScopeReviewReadsTheLedgerCloseWrote(t *testing.T) {
	const ttl = 1000
	dir := t.TempDir()
	corp, none := writeCSV(t, dir, "corp.csv", corpCSVAny), writeCSV(t, dir, "none.csv", "action,runtime,lib,app_key,note\n")
	policy, ledger := filepath.Join(dir, "asset-scope.csv"), filepath.Join(dir, "judgments.jsonl")
	results := observedLibcrypto(t, "web-gw")
	want := func(step, policy, ledger string, ttl int64, want string) {
		t.Helper()
		if got := strings.Join(reasons(t, policy, results, ledger, ttl), ","); got != want {
			t.Fatalf("%s: %q, want %q", step, got, want)
		}
	}

	finalized(t, corp, "", policy, ledger, true)
	want("approved", policy, ledger, ttl, "")
	want("past the ttl", policy, ledger, -1, scope.ReasonStale)

	finalized(t, none, corp, filepath.Join(dir, "after.csv"), ledger, false) // 결론 없는 철회
	want("withdrawn without a conclusion", policy, ledger, ttl, scope.ReasonWithdrawn)
	finalized(t, corp, none, policy, ledger, true)
	want("approved again", policy, ledger, ttl, "")

	assets := filepath.Join(dir, "assets.jsonl")
	st, err := decision.NewFileJudgmentStore(org.ID("acme"), assets)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Save(&decision.Judgment{ID: "a@1", Subject: "web-gw/openssl/libcrypto", Conclusion: "keep", DecidedAt: time.Now().Unix(),
		RecordKind: decision.RecordJudgment}); err != nil {
		t.Fatal(err)
	}
	want("only a judgment of the asset", policy, assets, ttl, scope.ReasonNeverJudged)

	old := filepath.Join(dir, "old.jsonl")
	raw, err := os.ReadFile("testdata/v0.44.0/ledger/judgments.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	want("a ledger of v0.44.0", policy, old, ttl, scope.ReasonUnverifiable)
	finalized(t, corp, policy, policy, old, true)
	want("opened with -base", policy, old, ttl, scope.ReasonUnverifiable)
	finalized(t, corp, "", policy, old, true)
	want("opened without -base", policy, old, ttl, "")
}

const corpCSVAny = "action,runtime,lib,app_key,note\nexclude,openssl,libcrypto*,*,distro\n"

// IC-S38 — **v0.44.0이 확정한 스코프 세션을 다시 확정하면 「이미 확정함」이다.** 원장의 행이 바뀌어도 지문은 앞 판과 같다. 원장을 쓴 확정 ·
// 쓰지 않은 확정 · 결론 없는 철회 · 식별값의 꼴이 이 판에서 바뀐 규칙(칸에 `/`)의 확정을 v0.44.0의 실행 파일로 만든 자료다. 아무 파일도 바뀌지 않고, 내용을 고친 세션은 여전히 거절한다.
func TestScopeCloseRecognizesFinalizesOfV0440(t *testing.T) {
	for name, withLedger := range map[string]bool{"ledger": true, "plain": false, "withdrawn": true, "slash": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			copyTree(t, filepath.Join("testdata/v0.44.0", name), dir)
			sess, ledger := filepath.Join(dir, "session.json"), ""
			if withLedger {
				ledger = filepath.Join(dir, "judgments.jsonl")
			}
			again := func() error {
				return closeSession(sess, ledger, "acme", filepath.Join(dir, "asset-scope.csv"), filepath.Join(dir, "state"))
			}
			snap := func() string {
				return readOr(t, sess) + "|" + readOr(t, filepath.Join(dir, "asset-scope.csv")) + "|" + readOr(t, filepath.Join(dir, "judgments.jsonl"))
			}
			before := snap()
			if err := again(); err != nil {
				t.Fatalf("closing a session v0.44.0 finalized: %v", err)
			}
			if snap() != before {
				t.Fatal("closing it again changed the files")
			}
			if err := os.WriteFile(sess, []byte(strings.Replace(readOr(t, sess), `"kim"`, `"lee"`, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := again(); err == nil {
				t.Fatal("a changed session was taken for the finalized one")
			}
		})
	}
}

// IC-S41 — **v0.44.0이 열어 두기만 한 세션을 처음 확정하면 거절하고 아무것도 쓰지 않는다.** v0.44.0의 실행 파일이 연 세션에서 영수증 · 원장 ·
// 정책을 걷은 것이다. 그대로 확정하면 다른 규칙의 식별값으로 승인이 남는다. 정책도 원장도 생기지 않고 세션도 그대로다. 겹칠 수 없는
// 규칙만 든 v0.44.0의 세션은 확정된다.
func TestScopeCloseRefusesUnclearSessionsOfV0440(t *testing.T) {
	for name, want := range map[string]error{"slash": scope.ErrRuleIdentity, "ledger": nil} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			sess, policy, ledger := filepath.Join(dir, "session.json"), filepath.Join(dir, "asset-scope.csv"), filepath.Join(dir, "judgments.jsonl")
			raw := readOr(t, filepath.Join("testdata/v0.44.0", name, "session.json"))
			if err := os.WriteFile(sess, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := closeSession(sess, ledger, "acme", policy, filepath.Join(dir, "state")); !errors.Is(err, want) {
				t.Fatalf("closing: %v, want %v", err, want)
			}
			_, perr := os.Stat(policy)
			_, lerr := os.Stat(ledger)
			if refused := want != nil; os.IsNotExist(perr) != refused || os.IsNotExist(lerr) != refused {
				t.Fatalf("policy: %v, ledger: %v", perr, lerr)
			}
			if want != nil && readOr(t, sess) != raw {
				t.Fatal("the refused session was rewritten")
			}
		})
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if err := filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o700)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), raw, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
}
