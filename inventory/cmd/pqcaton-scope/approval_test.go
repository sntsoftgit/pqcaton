// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

func readOr(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "<absent>"
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// decidedSession — 계층 결론을 채운 자산 스코프 세션.
func decidedSession(t *testing.T, dir string) scope.Session {
	t.Helper()
	sf := openSession(t, []string{writeCSV(t, dir, "corp.csv", corpCSV)}, "", "acme")
	for l := range sf.LayerDecisions {
		sf.LayerDecisions[l] = "계층 일괄 승인"
	}
	return sf
}

// IC-F8 (자산 스코프) — **`pqcaton-scope close`도 승인자와 서명을 함께 요구하고, 빈 칸만 알린다.** 서명만 빈 경우에 승인자까지 비었다고
// 알리지 않는다. 거절하면 세션 · 정책 · 원장 · 영수증이 그대로다.
func TestScopeCloseNeedsReviewerAndSignature(t *testing.T) {
	for _, c := range []struct {
		name, reviewer, signature string
		want                      []string
	}{
		{"no reviewer", "", "sig", []string{decision.MissingReviewer}},
		{"spaces reviewer", "   ", "sig", []string{decision.MissingReviewer}},
		{"spaces signature", "보안팀", "  ", []string{decision.MissingSignature}},
		{"neither", "", "", []string{decision.MissingReviewer, decision.MissingSignature}},
		{"no signature", "보안팀", "", []string{decision.MissingSignature}},
		{"both", "보안팀", "sig", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			sf := decidedSession(t, dir)
			sf.Reviewer, sf.Signature = c.reviewer, c.signature
			sess := saveSession(t, dir, sf)
			policy, ledger := filepath.Join(dir, "asset-scope.csv"), filepath.Join(dir, "judgments.jsonl")
			before := readOr(t, sess)
			_, err := capture(t, func() error { return closeSession(sess, ledger, "acme", policy, "") })
			if c.want == nil {
				if err != nil || readOr(t, policy) == "<absent>" || !strings.Contains(readOr(t, ledger), `"Reviewer":"보안팀"`) {
					t.Fatalf("a filled approval did not finalize: %v", err)
				}
				return
			}
			var codes []string
			for _, m := range decision.MissingOf(err) {
				codes = append(codes, m.Code)
			}
			if err == nil || !slices.Equal(codes, c.want) {
				t.Fatalf("close = %v with %v, want a refusal naming %v", err, codes, c.want)
			}
			if c.name == "no signature" && strings.Contains(err.Error(), "approver") {
				t.Errorf("a missing signature is reported as a missing approver too: %v", err)
			}
			if readOr(t, sess) != before || readOr(t, policy) != "<absent>" || readOr(t, ledger) != "<absent>" {
				t.Error("a refused close changed the session or wrote the policy or the ledger")
			}
			if _, err := os.Stat(store.DefaultDir(sess)); err == nil {
				st, err := store.Open(store.DefaultDir(sess), store.Options{})
				if err != nil {
					t.Fatal(err)
				}
				rc, err := st.Finalized(store.Identity{Kind: "scope", Org: "acme", SessionID: sf.SessionID})
				st.Close()
				if err != nil || rc != nil {
					t.Errorf("a refused close left a receipt (%v)", err)
				}
			}
		})
	}
}

// IC-F8 (자산 스코프, 앞 판의 확정) — **앞 판이 빈 승인자로 확정한 자산 스코프 세션을 같은 내용으로 다시 확정하면 「이미 확정함」이다.**
func TestScopeCloseKeepsAnEarlierBlankReviewerFinalize(t *testing.T) {
	dir := t.TempDir()
	sf := decidedSession(t, dir)
	sf.Reviewer, sf.Signature = "", "sig"
	sess := saveSession(t, dir, sf)
	policy, ledger := filepath.Join(dir, "asset-scope.csv"), filepath.Join(dir, "judgments.jsonl")
	payload, err := scope.PayloadSHA256(sf, "acme", true)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenCommand(store.DefaultDir(sess), []string{sess, policy, ledger}, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Finalize(store.Identity{Kind: "scope", Org: "acme", SessionID: sf.SessionID}, payload,
		[]store.Change{{Path: policy, Content: []byte(corpCSV)}, {Path: sess, Content: []byte(readOr(t, sess))}},
		[]store.Addition{{Path: ledger, Data: []byte(`{"Reviewer":""}` + "\n")}}, store.CommandWait); err != nil {
		t.Fatal(err)
	}
	st.Close()
	snap := readOr(t, sess) + readOr(t, policy) + readOr(t, ledger)
	if _, err := capture(t, func() error { return closeSession(sess, ledger, "acme", policy, "") }); err != nil {
		t.Fatalf("closing an earlier finalize again: %v, want already finalized", err)
	}
	if readOr(t, sess)+readOr(t, policy)+readOr(t, ledger) != snap {
		t.Error("closing an earlier finalize again changed the files")
	}
}
