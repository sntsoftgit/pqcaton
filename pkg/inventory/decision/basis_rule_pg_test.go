// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package decision_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
)

// IC-MG58 — **Postgres 원장도 근거 계산식 판을 보존한다(설계안 5.11 셋째 단계).** basis_rule 열이 없는 원장을 이 판이 열면 열이
// 더해지고, 옛 행은 옛 계산식(빈 값)으로 해시 그대로 읽힌다. 머지 세션의 행은 merge-v1을 들고 저장되어 그대로 다시 읽힌다. 모르는
// 판은 저장하지 않고, 표에 적혀 있으면 읽지 않는다.
//
// 전용 스키마에서 돌아 공유 표의 모양을 흔들지 않는다. PQCOTA_TEST_DSN이 있을 때만.
func TestPgLedgerKeepsTheBasisRule(t *testing.T) {
	dsn := os.Getenv("PQCOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("PQCOTA_TEST_DSN 미설정 — Postgres 통합 테스트 스킵")
	}
	ctx := context.Background()
	schema := "pqcaton_rule_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE") //nolint:errcheck

	// basis_rule 열이 생기기 전의 표.
	old := `CREATE TABLE ` + schema + `.pqcota_judgments (
	    seq BIGSERIAL PRIMARY KEY, org TEXT NOT NULL, id TEXT NOT NULL, subject TEXT NOT NULL,
	    conclusion TEXT NOT NULL, reviewer TEXT NOT NULL, signature TEXT NOT NULL, basis_hash TEXT NOT NULL,
	    confidence DOUBLE PRECISION NOT NULL, decided_at BIGINT NOT NULL,
	    created_at TIMESTAMPTZ NOT NULL DEFAULT now(), session_id TEXT NOT NULL DEFAULT '',
	    record_kind TEXT NOT NULL DEFAULT '', confidence_evaluated BOOLEAN NOT NULL DEFAULT TRUE);
	INSERT INTO ` + schema + `.pqcota_judgments(org,id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at)
	    VALUES ('acme','old@1','n/openssl/libssl','교체','kty','sig','h-old',0.9,1);`
	if _, err := admin.Exec(ctx, old); err != nil {
		t.Fatal(err)
	}
	st, err := decision.NewPgJudgmentStore(ctx, dsn+"&options=-csearch_path%3D"+schema, "acme")
	if err != nil {
		t.Fatalf("the table without basis_rule did not open: %v", err)
	}
	defer st.Close()

	merged := decision.Judgment{ID: "merged@2", Subject: "n/openssl/libcrypto", BasisHash: "h-merged", ConfidenceEvaluated: true,
		DecidedAt: 2, RecordKind: decision.RecordJudgment, BasisRule: decision.BasisRuleMergeV1}
	if err := st.Save(&merged); err != nil {
		t.Fatal(err)
	}
	all, err := st.All()
	if err != nil || len(all) != 2 {
		t.Fatalf("read back %v %v", all, err)
	}
	if all[0].BasisRule != "" || all[0].BasisHash != "h-old" || all[1].BasisRule != decision.BasisRuleMergeV1 {
		t.Errorf("basis rules read back: %+v %+v", all[0], all[1])
	}
	if got, err := st.Get("merged@2"); err != nil || got == nil || got.BasisRule != decision.BasisRuleMergeV1 {
		t.Errorf("Get lost the basis rule: %+v %v", got, err)
	}

	unknown := decision.Judgment{ID: "x@3", Subject: "n/x", BasisRule: "pqcaton-basis/merge-v9"}
	if err := st.Save(&unknown); !errors.Is(err, decision.ErrBasisRule) {
		t.Errorf("an unknown basis rule was stored: %v", err)
	}
	if _, err := admin.Exec(ctx, `INSERT INTO `+schema+`.pqcota_judgments(org,id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at,basis_rule)
	    VALUES ('acme','future@4','n/y','','','','h',0,4,'pqcaton-basis/merge-v9')`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.All(); !errors.Is(err, decision.ErrBasisRule) {
		t.Errorf("a row with an unknown basis rule was read: %v", err)
	}
}
