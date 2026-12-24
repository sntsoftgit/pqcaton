// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package decision

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
)

const judgmentSchemaSQL = `
CREATE TABLE IF NOT EXISTS pqcota_judgments (
    seq         BIGSERIAL PRIMARY KEY,
    org         TEXT NOT NULL,
    id          TEXT NOT NULL,
    subject     TEXT NOT NULL,
    conclusion  TEXT NOT NULL,
    reviewer    TEXT NOT NULL,
    signature   TEXT NOT NULL,
    basis_hash  TEXT NOT NULL,
    confidence  DOUBLE PRECISION NOT NULL,
    decided_at  BIGINT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE pqcota_judgments ADD COLUMN IF NOT EXISTS org TEXT NOT NULL DEFAULT '';
-- session_id ties a judgment to the review session it was made in. The plan id carries the same
-- value, so this is how a plan is traced back to its judgments. Rows from before the column
-- existed keep '' — the tool cannot know which session they came from, and does not guess.
ALTER TABLE pqcota_judgments ADD COLUMN IF NOT EXISTS session_id TEXT NOT NULL DEFAULT '';
-- record_kind separates a judgment from a plan selection. Rows from before the column existed
-- keep '' and are read as judgments. confidence_evaluated defaults to TRUE so every existing row
-- migrates as an evaluated value — the notion of "not evaluated" did not exist when they were
-- written; only new unevaluated rows carry an explicit FALSE.
ALTER TABLE pqcota_judgments ADD COLUMN IF NOT EXISTS record_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE pqcota_judgments ADD COLUMN IF NOT EXISTS confidence_evaluated BOOLEAN NOT NULL DEFAULT TRUE;
-- basis_rule names the rule basis_hash was computed with. Rows from before the column existed keep ''
-- (the results-folder rule) and their hashes are unchanged; a merged session writes its rule, so delta
-- can refuse to compare hashes computed under different rules.
ALTER TABLE pqcota_judgments ADD COLUMN IF NOT EXISTS basis_rule TEXT NOT NULL DEFAULT '';
-- org leads the index — every query is filtered by organization first.
CREATE INDEX IF NOT EXISTS idx_pqcota_judg_org_subject ON pqcota_judgments(org, subject, seq);
CREATE INDEX IF NOT EXISTS idx_pqcota_judg_org_session ON pqcota_judgments(org, session_id, seq);
`

// rlsSQL — 행 수준 보안. **핸들 격리가 뚫려도 DB가 막는 한 겹**이다.
//
// 질의에 org를 다는 것은 우리가 안 틀린다는 전제 위에 서 있다. 여러 조직이 한 데이터베이스를
// 쓰는 배포에서는 그 전제 하나에 전부를 걸 수 없다 — 조건 하나를 빠뜨린 질의가 언젠가 들어온다.
//
// **FORCE가 없으면 테이블 소유자는 예외가 된다.** 대개 앱이 소유자로 붙으므로, 그 한 줄이
// 없으면 정책을 걸어 놓고도 아무 일도 일어나지 않는다.
const rlsSQL = `
ALTER TABLE pqcota_judgments ENABLE ROW LEVEL SECURITY;
ALTER TABLE pqcota_judgments FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS pqcaton_org_isolation ON pqcota_judgments;
CREATE POLICY pqcaton_org_isolation ON pqcota_judgments
    USING       (org = current_setting('pqcaton.org', true))
    WITH CHECK  (org = current_setting('pqcaton.org', true));
`

// OrgSetting — 정책이 읽는 세션 변수 이름. 연결마다 이 값이 조직으로 채워진다.
const OrgSetting = "pqcaton.org"

// RequireEnv — "1"이면 RLS가 실제로 물지 않는 연결로는 **저장소를 열지 않는다.**
//
// pqcota의 `PQCOTA_REQUIRE_SIGNATURE`와 같은 모양이다 — 알리지 않고 통과하는 경로를 닫아야 하는
// 배포용이고, 두 리포를 오가는 사람이 같은 것을 같은 자리에서 찾게 한다.
const RequireEnv = "PQCATON_REQUIRE_RLS"

// DSNEnv — pqcaton 기록 저장소(머지, 이어서 판정)의 연결 정보를 읽는 환경 변수. 상류 이력은 PQCOTA_DSN이다. 같은 DB를
// 가리켜도 계정과 권한은 작업에 맞게 따로 둔다(보고서는 조회 계정, 흡수는 쓰기 계정). 값은 출력하지 않는다.
const DSNEnv = "PQCATON_DSN"

// RequireRLS — 필수 모드인가.
func RequireRLS() bool { return os.Getenv(RequireEnv) == "1" }

// ErrRLSInert — 정책은 걸렸지만 이 연결에서는 물지 않는다.
//
// 슈퍼유저와 BYPASSRLS 롤은 정책을 통째로 건너뛴다. **그런 롤로 붙으면 RLS는 걸어 두어도
// 아무 일도 하지 않는다** — 가장 위험한 종류의 거짓 안심이라, 알리지 않고 넘기지 않는다.
var ErrRLSInert = errors.New("RLS does not bite for this role (superuser or BYPASSRLS)")

// PgJudgmentStore — Postgres append-only 판정 저장소(§3.6, 설계 §1.5, §1.2).
// INSERT만 한다 — 판정은 갱신/삭제하지 않고 새 레코드를 쌓는다. 파생 플래그(Stale/NeedsReReview)는
// 저장하지 않고 델타/만료 계산으로 재산출한다.
//
// ★ 핸들이 조직에 묶인다. 아래 질의 전부가 org를 조건에 달고 있고, 그것을 빼는 방법이 없다 —
// 다른 조직의 판정은 이 핸들로 읽을 수도 쓸 수도 없다. 격리를 질의마다 기억하지 않게 하려는 것이다.
type PgJudgmentStore struct {
	pool *pgxpool.Pool
	org  org.ID
	// rls — 이 연결에서 정책이 실제로 무는가. 열 때 한 번 재고 들고 다닌다.
	rls bool
}

// NewPgJudgmentStore — 조직을 지정해 연다. 조직 없이는 열리지 않는다(org.ErrEmpty).
func NewPgJudgmentStore(ctx context.Context, dsn string, o org.ID) (*PgJudgmentStore, error) {
	if o == "" {
		return nil, org.ErrEmpty
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	// **연결마다 조직을 심는다.** 핸들 하나가 조직 하나이므로 세션 단위로 두면 되고,
	// 질의마다 기억할 것이 없다. 값은 파라미터로 넘긴다 - 문자열을 이어 붙이면 조직
	// 이름이 SQL이 되는 길이 열린다.
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SELECT set_config($1, $2, false)", OrgSetting, string(o))
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	// **롤을 먼저 본다.** 스키마를 만든 뒤에 거절하면 명령은 실패했는데 표는 생겨 있다.
	active, err := rlsBites(ctx, pool)
	if err != nil {
		pool.Close()
		return nil, err
	}
	if !active && RequireRLS() {
		pool.Close()
		return nil, fmt.Errorf("%w — refusing to open because %s=1", ErrRLSInert, RequireEnv)
	}
	if err := ensureSchema(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &PgJudgmentStore{pool: pool, org: o, rls: active}, nil
}

// ensureSchema — 테이블과 정책을 갖춘다. **DDL 권한이 없어도 열린다.**
//
// RLS가 실제로 물게 하려면 앱이 테이블 소유자로 붙지 않아야 한다 - 그러면 이 연결에는
// DDL 권한이 없는 것이 정상이다. 그때는 이미 갖춰져 있는지 확인하고 넘어간다. 갖춰지지도
// 않았다면 **무엇을 소유자로 돌려야 하는지 알리고 멈춘다** - 알리지 않고 빈 테이블을 만들거나
// 정책 없이 여는 쪽이 훨씬 위험하다.
func ensureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	_, ddlErr := pool.Exec(ctx, judgmentSchemaSQL)
	if ddlErr == nil {
		if _, err := pool.Exec(ctx, rlsSQL); err != nil {
			return fmt.Errorf("row level security: %w", err)
		}
		return nil
	}
	ready, err := schemaReady(ctx, pool)
	if err != nil {
		return err
	}
	if !ready {
		return fmt.Errorf("cannot create the schema and it is not in place either: %w\n"+
			"   run this first as the owner:\n%s%s", ddlErr, judgmentSchemaSQL, rlsSQL)
	}
	return nil
}

// schemaReady — 테이블이 있고 그 위에 행 수준 보안이 켜져 있으며, **이 판이 읽는 열이 다 있는가.**
//
// 테이블만 보고 넘어가면 **정책 없는 테이블에 알리지 않고 붙는다** - 이 버전이 더하려던 한 겹이
// 없는 채로 있다는 사실을 아무도 모르게 된다. 열도 본다: 소유자가 옛 스키마만 돌려 두었으면
// 첫 SELECT가 「열이 없다」로 터지는데, 그것보다 여기서 무엇을 돌려야 하는지 말하는 편이 낫다.
func schemaReady(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var enabled bool
	err := pool.QueryRow(ctx,
		`SELECT relrowsecurity FROM pg_class WHERE oid = to_regclass('pqcota_judgments')`).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking the schema: %w", err)
	}
	if !enabled {
		return false, nil
	}
	// **이 연결이 실제로 보는 표의 열만 센다.** information_schema.columns를 표 이름으로만 고르면 같은
	// 데이터베이스의 다른 스키마에 같은 이름의 표가 있을 때 그 열까지 세어, 지금 표에 열이 없어도
	// 준비됐다고 하거나(다른 스키마의 열을 봄) 열이 다 있어도 준비되지 않았다고(4 이상) 오판한다.
	// to_regclass가 search_path로 고른 바로 그 관계의 OID를 pg_attribute에 맞댄다.
	var cols int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM pg_attribute
		 WHERE attrelid = to_regclass('pqcota_judgments') AND NOT attisdropped
		   AND attname IN ('record_kind', 'confidence_evaluated', 'basis_rule')`).Scan(&cols); err != nil {
		return false, fmt.Errorf("checking the columns: %w", err)
	}
	return cols == 3, nil
}

// RLSActive — 이 연결에서 행 수준 보안이 실제로 무는가.
//
// **false면 격리는 질의의 org 조건 하나에만 기대고 있다.** 그것도 격리이긴 하지만, 이
// 버전이 더하려던 한 겹은 없는 것이다 - 부르는 쪽이 그 사실을 말할 수 있어야 한다.
func (p *PgJudgmentStore) RLSActive() bool { return p.rls }

// rlsBites — 지금 롤이 정책을 건너뛰는가. 슈퍼유저와 BYPASSRLS가 그렇다.
func rlsBites(ctx context.Context, pool *pgxpool.Pool) (bool, error) {
	var bypass bool
	err := pool.QueryRow(ctx,
		`SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass)
	if err != nil {
		return false, fmt.Errorf("checking the role: %w", err)
	}
	return !bypass, nil
}

func (p *PgJudgmentStore) Close() { p.pool.Close() }

// Org — 이 핸들이 묶인 조직.
func (p *PgJudgmentStore) Org() org.ID { return p.org }

func (p *PgJudgmentStore) Save(j *Judgment) error {
	if err := CheckBasisRule(j.BasisRule); err != nil {
		return err
	}
	_, err := p.pool.Exec(context.Background(),
		`INSERT INTO pqcota_judgments(org,id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at,session_id,record_kind,confidence_evaluated,basis_rule)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
		p.org, j.ID, j.Subject, j.Conclusion, j.Reviewer, j.Signature, j.BasisHash, j.Confidence, j.DecidedAt, j.SessionID,
		string(j.RecordKind), j.ConfidenceEvaluated, j.BasisRule)
	return err
}

func (p *PgJudgmentStore) Get(id string) (*Judgment, error) {
	row := p.pool.QueryRow(context.Background(),
		`SELECT id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at,session_id,record_kind,confidence_evaluated,basis_rule
		 FROM pqcota_judgments WHERE org=$1 AND id=$2 ORDER BY seq DESC LIMIT 1`, p.org, id)
	return scanJudgment(row)
}

func (p *PgJudgmentStore) BySubject(subject string) ([]*Judgment, error) {
	return p.query(`SELECT id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at,session_id,record_kind,confidence_evaluated,basis_rule
		FROM pqcota_judgments WHERE org=$1 AND subject=$2 ORDER BY seq ASC`, p.org, subject)
}

func (p *PgJudgmentStore) BySessionID(sessionID string) ([]*Judgment, error) {
	if sessionID == "" {
		return nil, ErrNoSessionID
	}
	return p.query(`SELECT id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at,session_id,record_kind,confidence_evaluated,basis_rule
		FROM pqcota_judgments WHERE org=$1 AND session_id=$2 ORDER BY seq ASC`, p.org, sessionID)
}

func (p *PgJudgmentStore) All() ([]*Judgment, error) {
	return p.query(`SELECT id,subject,conclusion,reviewer,signature,basis_hash,confidence,decided_at,session_id,record_kind,confidence_evaluated,basis_rule
		FROM pqcota_judgments WHERE org=$1 ORDER BY seq ASC`, p.org)
}

func (p *PgJudgmentStore) query(sql string, args ...any) ([]*Judgment, error) {
	rows, err := p.pool.Query(context.Background(), sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Judgment
	for rows.Next() {
		j, err := scanJudgment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

type scannable interface{ Scan(dest ...any) error }

func scanJudgment(r scannable) (*Judgment, error) {
	var j Judgment
	var kind string
	if err := r.Scan(&j.ID, &j.Subject, &j.Conclusion, &j.Reviewer,
		&j.Signature, &j.BasisHash, &j.Confidence, &j.DecidedAt, &j.SessionID, &kind, &j.ConfidenceEvaluated, &j.BasisRule); err != nil {
		return nil, err
	}
	if err := CheckBasisRule(j.BasisRule); err != nil {
		return nil, fmt.Errorf("judgment %s: %w", j.ID, err)
	}
	j.RecordKind = RecordKind(kind)
	return &j, nil
}
