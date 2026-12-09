// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package decision_test

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
)

// IC-MG57 — **판정 원장은 근거 계산식 판을 보존한다(설계안 5.11 셋째 단계).** 칸이 생기기 전의 줄은 옛 계산식(빈 값)으로
// 읽히고 해시는 그대로다. 결과 폴더 세션의 행은 이 칸 없이 전과 같은 바이트로 쓰인다. 머지 세션의 행은 merge-v1을 들고 쓰여
// 그대로 다시 읽힌다. 이 빌드가 모르는 판은 파일 · 메모리 저장소가 쓰지 않고, 파일에 적혀 있으면 읽지 않는다.
func TestLedgerKeepsTheBasisRule(t *testing.T) {
	s, path := fileStore(t, "acme")
	old := `{"org":"acme","judgment":{"ID":"old@1","Subject":"n/openssl/libssl","Conclusion":"교체","Reviewer":"kty",` +
		`"Signature":"sig","BasisHash":"h-old","Confidence":0.9,"DecidedAt":1,"SessionID":"s0"}}` + "\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	plain := decision.Judgment{ID: "plain@2", Subject: "n/openssl/libssl", BasisHash: "h-plain", ConfidenceEvaluated: true, DecidedAt: 2}
	merged := decision.Judgment{ID: "merged@3", Subject: "n/openssl/libcrypto", BasisHash: "h-merged", ConfidenceEvaluated: true,
		DecidedAt: 3, BasisRule: decision.BasisRuleMergeV1}
	for _, j := range []decision.Judgment{plain, merged} {
		if err := s.Save(&j); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 || strings.Contains(lines[1], "BasisRule") || !strings.Contains(lines[2], `"BasisRule":"`+decision.BasisRuleMergeV1+`"`) {
		t.Fatalf("lines on disk:\n%s", raw)
	}
	all, err := s.All()
	if err != nil || len(all) != 3 {
		t.Fatalf("read back %v %v", all, err)
	}
	if all[0].BasisRule != "" || all[0].BasisHash != "h-old" || all[1].BasisRule != "" || all[2].BasisRule != decision.BasisRuleMergeV1 {
		t.Errorf("basis rules read back: %q %q %q", all[0].BasisRule, all[1].BasisRule, all[2].BasisRule)
	}

	unknown := decision.Judgment{ID: "x@4", Subject: "n/x", BasisRule: "pqcaton-basis/merge-v9"}
	if err := s.Save(&unknown); !errors.Is(err, decision.ErrBasisRule) {
		t.Errorf("the file store wrote an unknown basis rule: %v", err)
	}
	mem, err := decision.NewMemJudgmentStore("acme")
	if err != nil {
		t.Fatal(err)
	}
	if err := mem.Save(&unknown); !errors.Is(err, decision.ErrBasisRule) {
		t.Errorf("the memory store kept an unknown basis rule: %v", err)
	}
	if _, err := decision.EncodeJudgment("acme", unknown); !errors.Is(err, decision.ErrBasisRule) {
		t.Errorf("the ledger line encoder took an unknown basis rule: %v", err)
	}
	future := strings.Replace(lines[2], decision.BasisRuleMergeV1, "pqcaton-basis/merge-v9", 1) + "\n"
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(future) //nolint:errcheck
	f.Close()
	if _, err := s.All(); !errors.Is(err, decision.ErrBasisRule) || !strings.Contains(err.Error(), ":4") {
		t.Errorf("a ledger line with an unknown basis rule was read: %v", err)
	}
}

// IC-MG57 — **델타는 실제로 견줄 판정 행만 계산식을 본다.** 대상별 최신 판정 가운데 지금 근거에 대상이 있는 행의 계산식이 세션과
// 다르면 멈춘다(양방향). 그 대상의 옛 행이 다른 계산식이어도, 지금 근거에 없는 대상의 행이 다른 계산식이어도 막지 않는다.
// 계산식이 같으면 전처럼 바뀐 근거만 잡는다.
func TestDeltaRuleLooksAtComparedJudgmentsOnly(t *testing.T) {
	mv := decision.BasisRuleMergeV1
	j := func(subject, hash, rule string, at int64) decision.Judgment {
		return decision.Judgment{ID: subject + "@" + hash, Subject: subject, BasisHash: hash, BasisRule: rule, DecidedAt: at}
	}
	merged := []decision.Judgment{j("a", "ha", mv, 1), j("b", "hb", mv, 1)}
	now := map[string]string{"a": "ha", "b": "hb2"}
	if err := decision.CheckDeltaRule(merged, now, mv); err != nil {
		t.Fatalf("the same rule was refused: %v", err)
	}
	out := decision.DeltaReview(merged, now)
	if out[0].NeedsReReview || !out[1].NeedsReReview {
		t.Errorf("only b changed its basis: %+v", out)
	}
	if err := decision.CheckDeltaRule(merged, now, ""); !errors.Is(err, decision.ErrBasisRuleMismatch) {
		t.Errorf("merged judgments were compared under the results-folder rule: %v", err)
	}
	plain := []decision.Judgment{j("a", "ha", "", 1)}
	if err := decision.CheckDeltaRule(plain, now, mv); !errors.Is(err, decision.ErrBasisRuleMismatch) {
		t.Errorf("results-folder judgments were compared under the merge rule: %v", err)
	}
	mixed := []decision.Judgment{j("a", "ha-old", "", 1), j("a", "ha", mv, 2), j("gone", "hg", "", 1)}
	if err := decision.CheckDeltaRule(mixed, now, mv); err != nil {
		t.Errorf("an older row or a row not compared blocked the delta: %v", err)
	}
}
