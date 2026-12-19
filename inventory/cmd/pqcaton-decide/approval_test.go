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
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

// IC-F8 (판정) — **`pqcaton-decide close`는 승인자와 서명을 함께 요구하고, 빈 칸만 알린다.** 확정 전 세션의 사본마다 승인자 ·
// 서명만 바꿔 `close -o -judgments`로 확정한다. 승인자가 없거나 공백뿐이거나, 서명이 공백뿐이면 거절하고 세션 · 계획 · 원장 ·
// 영수증이 그대로다. 거절은 빈 칸의 코드만 싣는다. 정상 승인자는 지금처럼 확정한다.
func TestDecideCloseNeedsReviewerAndSignature(t *testing.T) {
	for _, c := range []struct {
		name, reviewer, signature string
		want                      []string // 비면 확정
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
			sess := ready(t, dir)
			sf, err := review.Load(sess)
			if err != nil {
				t.Fatal(err)
			}
			sf.Reviewer, sf.Signature = c.reviewer, c.signature
			if err := review.Save(sess, sf); err != nil {
				t.Fatal(err)
			}
			plan, ledger := filepath.Join(dir, "plan.json"), filepath.Join(dir, "judgments.jsonl")
			before := read(t, sess)
			_, err = stdout(t, func() error { return closeSession(sess, ledger, "local", plan, "", "", "", "") })
			if c.want == nil {
				if err != nil || read(t, plan) == "<absent>" || !strings.Contains(read(t, ledger), `"Reviewer":"보안팀"`) {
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
			if read(t, sess) != before || read(t, plan) != "<absent>" || read(t, ledger) != "<absent>" {
				t.Error("a refused close changed the session or wrote the plan or the ledger")
			}
			if rc := receipt(t, sess, "review", "local", sf.SessionID); rc {
				t.Error("a refused close left a receipt")
			}
		})
	}
}

// IC-F8 (판정, 앞 판의 확정) — **앞 판이 빈 승인자로 확정한 세션을 같은 내용으로 다시 확정하면 「이미 확정함」이다.** 영수증을 관문보다
// 먼저 보므로, 새 관문이 그 세션을 거절로 바꾸지 않는다. 앞 판의 확정은 관문 없이 영수증을 남기는 저장소 길로 만든다.
func TestDecideCloseKeepsAnEarlierBlankReviewerFinalize(t *testing.T) {
	dir := t.TempDir()
	sess := ready(t, dir)
	sf, err := review.Load(sess)
	if err != nil {
		t.Fatal(err)
	}
	sf.Reviewer = ""
	if err := review.Save(sess, sf); err != nil {
		t.Fatal(err)
	}
	plan, ledger := filepath.Join(dir, "plan.json"), filepath.Join(dir, "judgments.jsonl")
	payload, err := review.PayloadSHA256(sf, "local", true)
	if err != nil {
		t.Fatal(err)
	}
	earlierFinalize(t, sess, []string{sess, plan, ledger}, store.Identity{Kind: "review", Org: "local", SessionID: sf.SessionID}, payload,
		[]store.Change{{Path: plan, Content: []byte("{}\n")}, {Path: sess, Content: []byte(read(t, sess))}},
		[]store.Addition{{Path: ledger, Data: []byte(`{"Reviewer":""}` + "\n")}})
	snap := read(t, sess) + read(t, plan) + read(t, ledger)
	if _, err := stdout(t, func() error { return closeSession(sess, ledger, "local", plan, "", "", "", "") }); err != nil {
		t.Fatalf("closing an earlier finalize again: %v, want already finalized", err)
	}
	if read(t, sess)+read(t, plan)+read(t, ledger) != snap {
		t.Error("closing an earlier finalize again changed the files")
	}
}

// earlierFinalize — 앞 판의 확정을 흉내 낸다: 관문 없이 저장소가 파일과 영수증을 쓴다.
func earlierFinalize(t *testing.T, sess string, targets []string, id store.Identity, payload string, replace []store.Change, add []store.Addition) {
	t.Helper()
	st, err := store.OpenCommand(store.DefaultDir(sess), targets, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.Finalize(id, payload, replace, add, store.CommandWait); err != nil {
		t.Fatal(err)
	}
}

// receipt — 그 세션의 확정 영수증이 있나.
func receipt(t *testing.T, sess, kind, orgName, id string) bool {
	t.Helper()
	if _, err := os.Stat(store.DefaultDir(sess)); errors.Is(err, os.ErrNotExist) {
		return false
	}
	st, err := store.Open(store.DefaultDir(sess), store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rc, err := st.Finalized(store.Identity{Kind: kind, Org: orgName, SessionID: id})
	if err != nil {
		t.Fatal(err)
	}
	return rc != nil
}
