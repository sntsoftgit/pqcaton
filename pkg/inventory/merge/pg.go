// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
)

// 표 열하나(설계안 5.9, 관측 반영 제외는 이슈 #7, 보존 셋은 이슈 #9). 모두 추가만 한다 - 쓰기 계정에는 INSERT와 SELECT, 조회 계정에는 SELECT만 준다.
// UPDATE · DELETE는 어느 계정에도 주지 않는다. 표 사이의 참조는 외래 키로 건다: 처리 행은 결과 행이,
// 검출 행은 처리 행이 있어야 선다. 실행 출처는 적재 전에도 연결할 수 있어 결과 행을 참조하지 않는다.
const mergeSchemaSQL = `
CREATE TABLE IF NOT EXISTS pqcaton_merge_results (
    org             TEXT NOT NULL,
    hash_rule       TEXT NOT NULL,
    result_hash     TEXT NOT NULL,
    node_id         TEXT NOT NULL,
    collector       TEXT NOT NULL,
    unit_key        TEXT NOT NULL,
    unit_weak       BOOLEAN NOT NULL,
    is_gap          BOOLEAN NOT NULL,
    collected_at_ns BIGINT,
    covered_layers  TEXT[] NOT NULL,
    missing_layers  TEXT[] NOT NULL,
    node_names      TEXT[] NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, hash_rule, result_hash)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_processing (
    org            TEXT NOT NULL,
    hash_rule      TEXT NOT NULL,
    result_hash    TEXT NOT NULL,
    processing_key TEXT NOT NULL,
    ruleset        TEXT NOT NULL,
    detections     INTEGER NOT NULL CHECK (detections >= 0),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, hash_rule, result_hash, processing_key),
    FOREIGN KEY (org, hash_rule, result_hash) REFERENCES pqcaton_merge_results (org, hash_rule, result_hash)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_detections (
    org            TEXT NOT NULL,
    hash_rule      TEXT NOT NULL,
    result_hash    TEXT NOT NULL,
    processing_key TEXT NOT NULL,
    item_kind      TEXT NOT NULL CHECK (item_kind IN ('asset', 'edge')),
    item_key       TEXT NOT NULL,
    evidence_id    TEXT NOT NULL,
    node_id        TEXT NOT NULL,
    managed        BOOLEAN NOT NULL,
    summary        JSONB NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, hash_rule, result_hash, processing_key, item_kind, item_key, evidence_id),
    FOREIGN KEY (org, hash_rule, result_hash, processing_key)
        REFERENCES pqcaton_merge_processing (org, hash_rule, result_hash, processing_key)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_absorptions (
    org             TEXT NOT NULL,
    seq             BIGINT NOT NULL,
    node_id         TEXT NOT NULL,
    observation_key TEXT NOT NULL,
    processing_key  TEXT NOT NULL,
    ruleset         TEXT NOT NULL,
    reproduced      BOOLEAN NOT NULL,
    reason          TEXT NOT NULL,
    policy_sha256   TEXT NOT NULL,
    snapshot_digest TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, seq),
    CHECK ((reproduced AND reason = '') OR (NOT reproduced AND reason <> ''))
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_absorbed_sources (
    org         TEXT NOT NULL,
    seq         BIGINT NOT NULL,
    hash_rule   TEXT NOT NULL,
    result_hash TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, seq, hash_rule, result_hash),
    FOREIGN KEY (org, seq) REFERENCES pqcaton_merge_absorptions (org, seq)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_run_sources (
    org              TEXT NOT NULL,
    run_id           TEXT NOT NULL,
    hash_rule        TEXT NOT NULL,
    result_hash      TEXT NOT NULL,
    node_id          TEXT NOT NULL,
    file_name        TEXT NOT NULL,
    file_sha256      TEXT NOT NULL,
    carried_from_run TEXT NOT NULL,
    run_started_ns   BIGINT NOT NULL,
    linked_by        TEXT NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, run_id, hash_rule, result_hash)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_removals (
    seq        BIGSERIAL,
    org        TEXT NOT NULL,
    action     TEXT NOT NULL CHECK (action IN ('remove', 'cancel')),
    item_kind  TEXT NOT NULL CHECK (item_kind IN ('asset', 'edge')),
    item_key   TEXT NOT NULL,
    node_id    TEXT NOT NULL,
    scope      JSONB NOT NULL,
    latest_ns  BIGINT NOT NULL,
    cancel_of  BIGINT,
    operator   TEXT NOT NULL,
    reason     TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, seq),
    FOREIGN KEY (org, cancel_of) REFERENCES pqcaton_merge_removals (org, seq),
    CHECK ((action = 'remove' AND cancel_of IS NULL) OR (action = 'cancel' AND cancel_of IS NOT NULL))
);
-- A removal is cancelled at most once; of two cancellations at the same time the later one stops at this index.
CREATE UNIQUE INDEX IF NOT EXISTS idx_pqcaton_merge_cancel_once ON pqcaton_merge_removals (org, cancel_of) WHERE action = 'cancel';
CREATE TABLE IF NOT EXISTS pqcaton_merge_absorb_exclusions (
    seq                     BIGSERIAL,
    org                     TEXT NOT NULL,
    action                  TEXT NOT NULL CHECK (action IN ('exclude', 'cancel')),
    node_id                 TEXT NOT NULL,
    observation_seq         BIGINT NOT NULL,
    observation_key         TEXT NOT NULL,
    observed_processing_key TEXT NOT NULL,
    observed_ruleset        TEXT NOT NULL,
    processing_key          TEXT NOT NULL,
    ruleset                 TEXT NOT NULL,
    not_reproduced          TEXT NOT NULL,
    policy_sha256           TEXT[] NOT NULL,
    targets                 JSONB NOT NULL,
    fingerprint             TEXT NOT NULL,
    cancel_of               BIGINT,
    operator                TEXT NOT NULL CHECK (operator <> ''),
    reason                  TEXT NOT NULL CHECK (reason <> ''),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, seq),
    FOREIGN KEY (org, cancel_of) REFERENCES pqcaton_merge_absorb_exclusions (org, seq),
    CHECK ((action = 'exclude' AND cancel_of IS NULL) OR (action = 'cancel' AND cancel_of IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_pqcaton_merge_exclusion_cancel_once
    ON pqcaton_merge_absorb_exclusions (org, cancel_of) WHERE action = 'cancel';
CREATE TABLE IF NOT EXISTS pqcaton_merge_observations (
    org              TEXT NOT NULL,
    seq              BIGINT NOT NULL,
    node_id          TEXT NOT NULL,
    observation_key  TEXT NOT NULL,
    processing_key   TEXT NOT NULL,
    ruleset          TEXT NOT NULL,
    sources_key      TEXT NOT NULL,
    loaded_at        TIMESTAMPTZ NOT NULL,
    reprocess_of_key TEXT NOT NULL,
    from_seq         BIGINT NOT NULL,
    from_key         TEXT NOT NULL,
    return_unknown   BOOLEAN NOT NULL,
    snapshot_id      TEXT NOT NULL,
    snapshot_digest  TEXT NOT NULL,
    attempts         JSONB NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, seq),
    FOREIGN KEY (org, seq) REFERENCES pqcaton_merge_absorptions (org, seq)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_source_originals (
    org          TEXT NOT NULL,
    hash_rule    TEXT NOT NULL,
    result_hash  TEXT NOT NULL,
    node_id      TEXT NOT NULL,
    collector    TEXT NOT NULL,
    collected_at TIMESTAMPTZ,
    stored_at    TIMESTAMPTZ NOT NULL,
    result       BYTEA NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, hash_rule, result_hash)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_snapshot_originals (
    org        TEXT NOT NULL,
    digest     TEXT NOT NULL,
    snapshot   BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, digest)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_observation_fingerprints (
    org                TEXT NOT NULL,
    seq                BIGINT NOT NULL,
    snapshot_digest_v2 TEXT NOT NULL,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, seq),
    FOREIGN KEY (org, seq) REFERENCES pqcaton_merge_observations (org, seq)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_snapshot_originals_v2 (
    org        TEXT NOT NULL,
    digest     TEXT NOT NULL,
    snapshot   BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, digest)
);
CREATE TABLE IF NOT EXISTS pqcaton_merge_epoch_pairs (
    org         TEXT NOT NULL,
    base        BIGINT NOT NULL CHECK (base > 0),
    history_seq BIGINT NOT NULL CHECK (history_seq > 0),
    record_seq  BIGINT NOT NULL CHECK (record_seq > 0 AND record_seq < base),
    restored_at TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (org, base, history_seq),
    UNIQUE (org, base, record_seq)
);
`

// mergeTables — 표마다 이 판이 읽고 쓰는 열. 스키마 확인은 이것으로 열이 다 있는지 센다.
var mergeTables = map[string][]string{
	"pqcaton_merge_results": {"org", "hash_rule", "result_hash", "node_id", "collector", "unit_key", "unit_weak",
		"is_gap", "collected_at_ns", "covered_layers", "missing_layers", "node_names", "created_at"},
	"pqcaton_merge_processing": {"org", "hash_rule", "result_hash", "processing_key", "ruleset", "detections", "created_at"},
	"pqcaton_merge_detections": {"org", "hash_rule", "result_hash", "processing_key", "item_kind", "item_key", "evidence_id",
		"node_id", "managed", "summary", "created_at"},
	"pqcaton_merge_absorptions": {"org", "seq", "node_id", "observation_key", "processing_key", "ruleset", "reproduced",
		"reason", "policy_sha256", "snapshot_digest", "created_at"},
	"pqcaton_merge_absorbed_sources": {"org", "seq", "hash_rule", "result_hash", "created_at"},
	"pqcaton_merge_run_sources": {"org", "run_id", "hash_rule", "result_hash", "node_id", "file_name", "file_sha256",
		"carried_from_run", "run_started_ns", "linked_by", "created_at"},
	"pqcaton_merge_removals": {"seq", "org", "action", "item_kind", "item_key", "node_id", "scope", "latest_ns",
		"cancel_of", "operator", "reason", "created_at"},
	"pqcaton_merge_absorb_exclusions": {"seq", "org", "action", "node_id", "observation_seq", "observation_key",
		"observed_processing_key", "observed_ruleset", "processing_key", "ruleset", "not_reproduced", "policy_sha256", "targets",
		"fingerprint", "cancel_of", "operator", "reason", "created_at"},
	"pqcaton_merge_observations": {"org", "seq", "node_id", "observation_key", "processing_key", "ruleset", "sources_key",
		"loaded_at", "reprocess_of_key", "from_seq", "from_key", "return_unknown", "snapshot_id", "snapshot_digest", "attempts",
		"created_at"},
	"pqcaton_merge_source_originals":   {"org", "hash_rule", "result_hash", "node_id", "collector", "collected_at", "stored_at", "result", "created_at"},
	"pqcaton_merge_snapshot_originals": {"org", "digest", "snapshot", "created_at"},
	"pqcaton_merge_epoch_pairs":        {"org", "base", "history_seq", "record_seq", "restored_at", "created_at"},
	// v0.41.0: 관측이 본 스냅샷의 저장된 v2 지문(빈 값 = 없었다)과, 그 지문으로 보존한 스냅샷 원문.
	"pqcaton_merge_observation_fingerprints": {"org", "seq", "snapshot_digest_v2", "created_at"},
	"pqcaton_merge_snapshot_originals_v2":    {"org", "digest", "snapshot", "created_at"},
}

// TableNames — 표의 이름(정해진 순서). 권한 안내와 시험이 쓴다.
func TableNames() []string {
	out := make([]string, 0, len(mergeTables))
	for t := range mergeTables {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

// rlsSQL — 판정 표와 같은 행 수준 보안을 모든 표에 건다. FORCE가 없으면 표 소유자가 예외가 된다.
func rlsSQL() string {
	s := ""
	for _, t := range TableNames() {
		s += fmt.Sprintf(`
ALTER TABLE %[1]s ENABLE ROW LEVEL SECURITY;
ALTER TABLE %[1]s FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS pqcaton_org_isolation ON %[1]s;
CREATE POLICY pqcaton_org_isolation ON %[1]s
    USING       (org = current_setting('pqcaton.org', true))
    WITH CHECK  (org = current_setting('pqcaton.org', true));
`, t)
	}
	return s
}

// PgStore — Postgres 구현. 핸들이 조직에 묶이고, 아래 질의 전부가 org를 조건에 단다.
type PgStore struct {
	pool      *pgxpool.Pool
	org       org.ID
	rls       bool
	failpoint func(step string) error
}

// NewPgStore — 조직을 지정해 연다. 표가 없으면 만들고(DDL 권한이 있을 때), 없는데 만들 수도 없으면 무엇을
// 소유자로 돌려야 하는지 알리고 멈춘다. RLS가 물지 않는 롤이면 PQCATON_REQUIRE_RLS=1일 때 열지 않는다.
func NewPgStore(ctx context.Context, dsn string, o org.ID) (*PgStore, error) {
	return openPg(ctx, dsn, o, false)
}

// ErrSchemaNotReady — 조회 전용으로 열었는데 머지 표가 갖춰져 있지 않다. 조회 전용 열기는 표를 만들지 않는다.
var ErrSchemaNotReady = errors.New("the merge tables are not in place; opening for reading does not create them")

// ErrSchemaNeedsOwner — 쓰기로 열었는데 머지 표가 갖춰져 있지 않고 이 롤로는 만들 수도 없다. 표 소유자가 돌릴 문장을 함께 싣는다
// (연결 정보는 싣지 않는다). 새 판이 표를 더했을 때도 여기서 멈춘다.
var ErrSchemaNeedsOwner = errors.New("cannot create the merge tables and they are not in place either")

// OpenPgStoreReadOnly — 조회 전용으로 연다(보고서). 표를 만들거나 보완하지 않고(DDL 없음) 갖춰졌는지만 본다. 연결은
// 읽기 전용 트랜잭션으로 두어, 이 핸들로 흡수 · 제거를 부르면 DB가 거절한다. RLS 확인은 NewPgStore와 같다.
func OpenPgStoreReadOnly(ctx context.Context, dsn string, o org.ID) (*PgStore, error) {
	return openPg(ctx, dsn, o, true)
}

func openPg(ctx context.Context, dsn string, o org.ID, readOnly bool) (*PgStore, error) {
	if o == "" {
		return nil, org.ErrEmpty
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		if _, err := c.Exec(ctx, "SELECT set_config($1, $2, false)", decision.OrgSetting, string(o)); err != nil {
			return err
		}
		if readOnly {
			_, err := c.Exec(ctx, "SET default_transaction_read_only = on")
			return err
		}
		return nil
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if readOnly {
		missing, err := schemaMissing(ctx, pool)
		if err == nil && len(missing) > 0 {
			err = fmt.Errorf("%w (%v): create them as the owner with pqcaton-decide prepare-store, which absorbs nothing", ErrSchemaNotReady, missing)
		}
		if err != nil {
			pool.Close()
			return nil, err
		}
	} else if err := ensureSchema(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	var bypass bool
	if err := pool.QueryRow(ctx,
		`SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&bypass); err != nil {
		pool.Close()
		return nil, fmt.Errorf("checking the role: %w", err)
	}
	if bypass && decision.RequireRLS() {
		pool.Close()
		return nil, fmt.Errorf("%w — refusing to open because %s=1", decision.ErrRLSInert, decision.RequireEnv)
	}
	return &PgStore{pool: pool, org: o, rls: !bypass}, nil
}

func (p *PgStore) Close()          { p.pool.Close() }
func (p *PgStore) Org() org.ID     { return p.org }
func (p *PgStore) RLSActive() bool { return p.rls }
func (p *PgStore) fail(s string) error {
	if p.failpoint == nil {
		return nil
	}
	return p.failpoint(s)
}

// ensureSchema — 판정 저장소와 같다: DDL이 되면 만들고, 안 되면 갖춰져 있는지만 본다.
func ensureSchema(ctx context.Context, pool *pgxpool.Pool) error {
	_, ddlErr := pool.Exec(ctx, mergeSchemaSQL)
	if ddlErr == nil {
		// 표를 만들 수 있어도 정책은 소유자만 건다. 소유자가 아닌 롤이 이미 갖춰진 표에 붙으면 여기서 막히므로,
		// 그때도 갖춰졌는지만 보고 넘어간다.
		if _, ddlErr = pool.Exec(ctx, rlsSQL()); ddlErr == nil {
			return nil
		}
	}
	missing, err := schemaMissing(ctx, pool)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w (%v): %w\n   run this first as the owner:\n%s%s", ErrSchemaNeedsOwner, missing, ddlErr, mergeSchemaSQL, rlsSQL())
	}
	return nil
}

// schemaMissing — 갖춰지지 않은 표. 표가 없거나, 행 수준 보안이 켜져 있지 않거나(FORCE까지), 이 판이 읽는
// 열이 다 있지 않으면 든다. 이 연결이 실제로 보는 관계(to_regclass)만 센다.
func schemaMissing(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	var missing []string
	for _, t := range TableNames() {
		var enabled, forced bool
		err := pool.QueryRow(ctx,
			`SELECT relrowsecurity, relforcerowsecurity FROM pg_class WHERE oid = to_regclass($1)`, t).Scan(&enabled, &forced)
		if errors.Is(err, pgx.ErrNoRows) {
			missing = append(missing, t)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("checking %s: %w", t, err)
		}
		var cols int
		if err := pool.QueryRow(ctx,
			`SELECT count(*) FROM pg_attribute WHERE attrelid = to_regclass($1) AND NOT attisdropped AND attname = ANY($2)`,
			t, mergeTables[t]).Scan(&cols); err != nil {
			return nil, fmt.Errorf("checking the columns of %s: %w", t, err)
		}
		if !enabled || !forced || cols != len(mergeTables[t]) {
			missing = append(missing, t)
		}
	}
	return missing, nil
}

func (p *PgStore) Absorb(ctx context.Context, in *AbsorbInput) (bool, error) {
	if err := in.Validate(); err != nil {
		return false, err
	}
	// **행을 정해진 순서로 쓴다.** 두 흡수가 같은 원천 결과 둘을 반대 순서로 쓰면 서로의 커밋을 기다리다
	// 교착에 빠진다. 키 순서로 쓰면 뒤쪽은 한 줄로 기다린다.
	srcs := slices.Clone(in.Sources)
	slices.SortFunc(srcs, cmpSource)
	srcs = slices.Compact(srcs)
	rs := &Rows{Results: slices.Clone(in.Results), Processing: slices.Clone(in.Processing), Detections: slices.Clone(in.Detections)}
	sortRows(rs)

	a := in.Absorption
	tx, err := p.beginNode(ctx, a.NodeID)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // 커밋한 뒤에는 아무 일도 하지 않는다

	// 흡수 기록을 먼저 넣는다. 행이 돌아오지 않으면 이미 흡수된 것이다. 같은 관측을 동시에 흡수하면 뒤쪽은
	// 이 유일 키에서 앞쪽의 커밋을 기다렸다가 충돌로 끝난다. 앞쪽이 되돌려지면 뒤쪽이 이어서 쓴다.
	var got int64
	err = tx.QueryRow(ctx, `INSERT INTO pqcaton_merge_absorptions
		(org, seq, node_id, observation_key, processing_key, ruleset, reproduced, reason, policy_sha256, snapshot_digest)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (org, seq) DO NOTHING RETURNING seq`,
		p.org, a.Seq, a.NodeID, a.ObservationKey, a.ProcessingKey, a.Ruleset, a.Reproduced, a.Reason, a.PolicySHA256,
		a.SnapshotDigest).Scan(&got)
	if errors.Is(err, pgx.ErrNoRows) {
		// 이미 있는 기록이 이 관측의 것일 때만 「이미 흡수됨」이다. 흡수 기록은 고치지 않으므로 커밋된 값을 그대로 견준다.
		var was identity
		// 보존한 v2가 있으면 함께 견준다(v0.41.0). 없으면 빈 값이고 v1만 견준다.
		if err := tx.QueryRow(ctx, `SELECT a.node_id, a.observation_key, a.processing_key, a.ruleset, a.snapshot_digest,
			COALESCE(f.snapshot_digest_v2, '')
			FROM pqcaton_merge_absorptions a LEFT JOIN pqcaton_merge_observation_fingerprints f ON f.org=a.org AND f.seq=a.seq
			WHERE a.org=$1 AND a.seq=$2`, p.org, a.Seq).Scan(&was.node, &was.key, &was.processing,
			&was.ruleset, &was.digest, &was.digestV2); err != nil {
			return false, fmt.Errorf("absorbing observation %d: %w", a.Seq, err)
		}
		if err := mismatch(p.org, a.Seq, MismatchAbsorption, was, in.identity()); err != nil {
			return false, err
		}
		// 이미 흡수됨. 보존 자료가 없던 기록이면(「이력 필요」) 이것만 채운다.
		if in.Preserved == nil {
			return false, nil
		}
		var have bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pqcaton_merge_observations WHERE org=$1 AND seq=$2)`,
			p.org, a.Seq).Scan(&have); err != nil {
			return false, fmt.Errorf("absorbing observation %d: %w", a.Seq, err)
		}
		if have {
			return false, nil
		}
		if err := p.insertPreserved(ctx, tx, in.Preserved); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("preserving observation %d: %w", a.Seq, err)
		}
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("absorbing observation %d: %w", a.Seq, err)
	}
	// 반영 제외와 흡수는 함께 남지 않는다. 노드 잠금 안이므로 제외는 이 앞이나 뒤에 통째로 있다.
	var was identity
	err = tx.QueryRow(ctx, `SELECT x.node_id, x.observation_key, x.observed_processing_key, x.observed_ruleset
		FROM pqcaton_merge_absorb_exclusions x
		WHERE x.org=$1 AND x.observation_seq=$2 AND x.action='exclude' AND NOT EXISTS (
			SELECT 1 FROM pqcaton_merge_absorb_exclusions c WHERE c.org=x.org AND c.cancel_of=x.seq)
		ORDER BY x.seq LIMIT 1`, p.org, a.Seq).Scan(&was.node, &was.key, &was.processing, &was.ruleset)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("absorbing observation %d: %w", a.Seq, err)
	}
	if err == nil {
		if err := mismatch(p.org, a.Seq, MismatchExclusion, was, a.identity()); err != nil {
			return false, err
		}
		return false, fmt.Errorf("%w (observation %d)", ErrObservationExcluded, a.Seq)
	}
	for _, r := range rs.Results {
		var at any
		if r.CollectedAtNs != 0 {
			at = r.CollectedAtNs
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_results
			(org, hash_rule, result_hash, node_id, collector, unit_key, unit_weak, is_gap, collected_at_ns, covered_layers, missing_layers,
			 node_names)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT DO NOTHING`,
			p.org, r.Source.HashRule, r.Source.Hash, r.NodeID, r.Collector, r.UnitKey, r.UnitWeak, r.IsGap, at,
			nonNil(r.CoveredLayers), nonNil(r.MissingLayers), nonNil(r.NodeNames)); err != nil {
			return false, fmt.Errorf("absorbing result %s: %w", r.Source, err)
		}
	}
	if err := p.fail("results"); err != nil {
		return false, err
	}
	for _, s := range srcs {
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_absorbed_sources (org, seq, hash_rule, result_hash)
			VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, p.org, a.Seq, s.HashRule, s.Hash); err != nil {
			return false, fmt.Errorf("absorbing the sources of observation %d: %w", a.Seq, err)
		}
	}
	if err := p.fail("sources"); err != nil {
		return false, err
	}
	for _, pr := range rs.Processing {
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_processing (org, hash_rule, result_hash, processing_key, ruleset, detections)
			VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			p.org, pr.Source.HashRule, pr.Source.Hash, pr.ProcessingKey, pr.Ruleset, pr.Detections); err != nil {
			return false, fmt.Errorf("absorbing the processing of %s: %w", pr.Source, err)
		}
	}
	if err := p.fail("processing"); err != nil {
		return false, err
	}
	for _, d := range rs.Detections {
		sum, err := json.Marshal(d.Summary)
		if err != nil {
			return false, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_detections
			(org, hash_rule, result_hash, processing_key, item_kind, item_key, evidence_id, node_id, managed, summary)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`,
			p.org, d.Source.HashRule, d.Source.Hash, d.ProcessingKey, string(d.Kind), d.ItemKey, d.EvidenceID, d.NodeID, d.Managed,
			sum); err != nil {
			return false, fmt.Errorf("absorbing detection %s of %s: %w", d.ItemKey, d.Source, err)
		}
	}
	if err := p.fail("detections"); err != nil {
		return false, err
	}
	if in.Preserved != nil {
		if err := p.insertPreserved(ctx, tx, in.Preserved); err != nil {
			return false, err
		}
		if err := p.fail("preserved"); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("absorbing observation %d: %w", a.Seq, err)
	}
	return true, nil
}

// insertPreserved — 보존 자료를 흡수 트랜잭션 안에서 쓴다. 원문은 같은 식별 · 같은 지문이면 한 번만 쓴다. 원천 결과는 키 순서로
// 쓴다(흡수 행과 같은 까닭).
func (p *PgStore) insertPreserved(ctx context.Context, tx pgx.Tx, pr *Preservation) error {
	o := pr.Observation
	srcs := slices.Clone(pr.Sources)
	slices.SortFunc(srcs, func(a, b PreservedSource) int { return cmpSource(a.Source, b.Source) })
	for _, s := range srcs {
		raw, err := encodeResult(s.Result)
		if err != nil {
			return err
		}
		var at any
		if !s.CollectedAt.IsZero() {
			at = s.CollectedAt
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_source_originals
			(org, hash_rule, result_hash, node_id, collector, collected_at, stored_at, result)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
			p.org, s.Source.HashRule, s.Source.Hash, s.NodeID, s.Collector, at, s.StoredAt, raw); err != nil {
			return fmt.Errorf("preserving result %s: %w", s.Source, err)
		}
	}
	// 저장된 v2가 있는 스냅샷은 v2 표에만 둔다(아래). v1 표는 v1이 같고 v2가 다른 스냅샷을 하나로 접으므로 v2가 없는 것만 쓴다.
	if pr.Snapshot != nil && o.SnapshotDigestV2 == "" {
		raw, err := encodeSnapshot(pr.Snapshot)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_snapshot_originals (org, digest, snapshot)
			VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, p.org, o.SnapshotDigest, raw); err != nil {
			return fmt.Errorf("preserving the snapshot of observation %d: %w", o.Seq, err)
		}
	}
	atts, err := json.Marshal(nonNilAttempts(o.Attempts))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_observations
		(org, seq, node_id, observation_key, processing_key, ruleset, sources_key, loaded_at, reprocess_of_key, from_seq, from_key,
		 return_unknown, snapshot_id, snapshot_digest, attempts)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		p.org, o.Seq, o.NodeID, o.ObservationKey, o.ProcessingKey, o.Ruleset, o.SourcesKey, o.LoadedAt, o.ReprocessOfKey, o.FromSeq,
		o.FromKey, o.ReturnUnknown, o.SnapshotID, o.SnapshotDigest, atts); err != nil {
		return fmt.Errorf("preserving observation %d: %w", o.Seq, err)
	}
	if pr.Snapshot == nil {
		return nil
	}
	// 저장된 v2(v0.41.0). 빈 값도 쓴다: 그 스냅샷에 v2가 없었다는 사실이다. 행이 없으면 v0.41.0 전에 흡수했다.
	if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_observation_fingerprints (org, seq, snapshot_digest_v2) VALUES ($1,$2,$3)`,
		p.org, o.Seq, o.SnapshotDigestV2); err != nil {
		return fmt.Errorf("preserving the fingerprints of observation %d: %w", o.Seq, err)
	}
	if o.SnapshotDigestV2 != "" {
		raw, err := encodeSnapshot(pr.Snapshot)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_snapshot_originals_v2 (org, digest, snapshot)
			VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, p.org, o.SnapshotDigestV2, raw); err != nil {
			return fmt.Errorf("preserving the snapshot of observation %d: %w", o.Seq, err)
		}
	}
	return nil
}

func nonNilAttempts(a []PreservedAttempt) []PreservedAttempt {
	if a == nil {
		return []PreservedAttempt{}
	}
	return a
}

// PreservedSources — Store.
func (p *PgStore) PreservedSources(ctx context.Context, ids []SourceID) (map[SourceID]PreservedSource, error) {
	out := map[SourceID]PreservedSource{}
	if len(ids) == 0 {
		return out, nil
	}
	rules := make([]string, len(ids))
	hashes := make([]string, len(ids))
	for i, id := range ids {
		rules[i], hashes[i] = id.HashRule, id.Hash
	}
	rows, err := p.pool.Query(ctx, `SELECT s.hash_rule, s.result_hash, s.node_id, s.collector, s.collected_at, s.stored_at, s.result
		FROM pqcaton_merge_source_originals s JOIN unnest($2::text[], $3::text[]) AS w(hash_rule, result_hash)
		  ON s.hash_rule = w.hash_rule AND s.result_hash = w.result_hash
		WHERE s.org=$1`, p.org, rules, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s PreservedSource
		var at *time.Time
		var raw []byte
		if err := rows.Scan(&s.Source.HashRule, &s.Source.Hash, &s.NodeID, &s.Collector, &at, &s.StoredAt, &raw); err != nil {
			return nil, err
		}
		if at != nil {
			s.CollectedAt = at.UTC()
		}
		s.StoredAt = s.StoredAt.UTC()
		if s.Result, err = decodeResult(s.Source, raw); err != nil {
			return nil, err
		}
		out[s.Source] = s
	}
	return out, rows.Err()
}

// PreservedSnapshots — Store.
func (p *PgStore) PreservedSnapshots(ctx context.Context, digests []string) (map[string]*history.Snapshot, error) {
	out := map[string]*history.Snapshot{}
	if len(digests) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT digest, snapshot FROM pqcaton_merge_snapshot_originals WHERE org=$1 AND digest = ANY($2)`,
		p.org, digests)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var raw []byte
		if err := rows.Scan(&d, &raw); err != nil {
			return nil, err
		}
		if out[d], err = decodeSnapshot(d, raw); err != nil {
			return nil, err
		}
	}
	return out, rows.Err()
}

// PreservedSnapshotsV2 — Store.
func (p *PgStore) PreservedSnapshotsV2(ctx context.Context, digests []string) (map[string]*history.Snapshot, error) {
	out := map[string]*history.Snapshot{}
	if len(digests) == 0 {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, `SELECT digest, snapshot FROM pqcaton_merge_snapshot_originals_v2 WHERE org=$1 AND digest = ANY($2)`,
		p.org, digests)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var raw []byte
		if err := rows.Scan(&d, &raw); err != nil {
			return nil, err
		}
		if out[d], err = decodeSnapshotV2(d, raw); err != nil {
			return nil, err
		}
	}
	return out, rows.Err()
}

// RecordEpoch — Store. 짝을 한 행씩 INSERT만 한다(이 저장소는 어느 계정에도 UPDATE를 주지 않는다). 잠근 뒤 같은 Base의 짝을
// 읽어 [mergeEpoch]로 견주므로, 이미 있는 짝과 어긋나는 짝은 쓰지 않는다.
func (p *PgStore) RecordEpoch(ctx context.Context, e Epoch) error {
	if err := e.validate(); err != nil {
		return err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"pqcaton-merge-epoch\x1f"+string(p.org)); err != nil {
		return err
	}
	have := Epoch{Base: e.Base, Pairs: map[int64]int64{}, RestoredAt: map[int64]time.Time{}}
	if err := scanAll(ctx, tx, `SELECT base, history_seq, record_seq, restored_at FROM pqcaton_merge_epoch_pairs WHERE org=$1`, p.org,
		func(row pgx.Rows) error {
			var b, h, r int64
			var at *time.Time
			if err := row.Scan(&b, &h, &r, &at); err != nil {
				return err
			}
			if b == e.Base {
				have.Pairs[h] = r
				if at != nil {
					have.RestoredAt[h] = at.UTC()
				}
			}
			return nil
		}); err != nil {
		return err
	}
	if _, err := mergeEpoch(have, e); err != nil {
		return err
	}
	for _, h := range slices.Sorted(maps.Keys(e.Pairs)) {
		var at *time.Time
		if t, ok := e.RestoredAt[h]; ok {
			t = us(t)
			at = &t
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_epoch_pairs (org, base, history_seq, record_seq, restored_at)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, p.org, e.Base, h, e.Pairs[h], at); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (p *PgStore) LinkRunSources(ctx context.Context, rs []RunSource) (int, error) {
	for i := range rs {
		if err := validateRunSource(&rs[i]); err != nil {
			return 0, err
		}
	}
	rs = slices.Clone(rs)
	slices.SortFunc(rs, func(a, b RunSource) int { return cmp.Or(cmp.Compare(a.RunID, b.RunID), cmpSource(a.Source, b.Source)) })
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	n := 0
	for _, r := range rs {
		tag, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_run_sources
			(org, run_id, hash_rule, result_hash, node_id, file_name, file_sha256, carried_from_run, run_started_ns, linked_by)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`,
			p.org, r.RunID, r.Source.HashRule, r.Source.Hash, r.NodeID, r.FileName, r.FileSHA256, r.CarriedFromRun,
			r.RunStartedNs, r.LinkedBy)
		if err != nil {
			return 0, fmt.Errorf("linking %s to run %s: %w", r.Source, r.RunID, err)
		}
		n += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return n, nil
}

func (p *PgStore) AppendRemoval(ctx context.Context, r Removal) (Removal, error) {
	if err := validateRemoval(&r); err != nil {
		return Removal{}, err
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return Removal{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	var cancelOf any
	if r.Action == ActionCancel {
		var action, kind string
		err := tx.QueryRow(ctx, `SELECT action, item_kind, item_key, node_id FROM pqcaton_merge_removals WHERE org=$1 AND seq=$2`,
			p.org, r.CancelOf).Scan(&action, &kind, &r.ItemKey, &r.NodeID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && action != string(ActionRemove) {
			return Removal{}, ErrCancelTarget
		}
		if err != nil {
			return Removal{}, err
		}
		r.Kind, r.Scope, r.LatestNs, cancelOf = ItemKind(kind), nil, 0, r.CancelOf
	}
	scope, err := json.Marshal(nonNilRefs(r.Scope))
	if err != nil {
		return Removal{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO pqcaton_merge_removals
		(org, action, item_kind, item_key, node_id, scope, latest_ns, cancel_of, operator, reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING seq, created_at`,
		p.org, string(r.Action), string(r.Kind), r.ItemKey, r.NodeID, scope, r.LatestNs, cancelOf, r.Operator, r.Reason).
		Scan(&r.Seq, &r.At)
	if pe := (*pgconn.PgError)(nil); errors.As(err, &pe) && pe.Code == "23505" {
		return Removal{}, ErrAlreadyCancelled
	}
	if err != nil {
		return Removal{}, fmt.Errorf("recording the removal: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		if pe := (*pgconn.PgError)(nil); errors.As(err, &pe) && pe.Code == "23505" {
			return Removal{}, ErrAlreadyCancelled
		}
		return Removal{}, err
	}
	r.At = r.At.UTC()
	return r, nil
}

// beginNode — 노드 하나의 쓰기 트랜잭션. 같은 노드의 흡수와 반영 제외가 한 줄로 서도록 트랜잭션이 끝날 때까지 잠근다. 격리 수준은
// READ COMMITTED로 고정한다: 잠금을 기다리는 동안 앞선 쓰기가 커밋한 것을 잠근 뒤의 질의가 보아야 한다.
func (p *PgStore) beginNode(ctx context.Context, node string) (pgx.Tx, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		"pqcaton-merge-node\x1f"+string(p.org)+"\x1f"+node); err != nil {
		tx.Rollback(ctx) //nolint:errcheck
		return nil, fmt.Errorf("locking node %s: %w", node, err)
	}
	return tx, nil
}

func (p *PgStore) ExcludeObservation(ctx context.Context, node string, judge func(*Rows) (AbsorbExclusion, error)) (AbsorbExclusion, error) {
	tx, err := p.beginNode(ctx, node)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	rows, err := readRows(ctx, tx, p.org)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	x, err := judge(rows)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	if err := checkExclusion(p.org, &x, node, rows); err != nil {
		return AbsorbExclusion{}, err
	}
	return p.insertExclusion(ctx, tx, x)
}

func (p *PgStore) CancelExclusion(ctx context.Context, seq int64, operator, reason string) (AbsorbExclusion, error) {
	c := AbsorbExclusion{Action: ExclusionCancel, CancelOf: seq, Operator: operator, Reason: reason}
	if err := validateExclusion(&c); err != nil {
		return AbsorbExclusion{}, err
	}
	// 대상 행은 바뀌지 않으므로 노드를 알아내려 잠금 밖에서 먼저 읽는다.
	var node string
	err := p.pool.QueryRow(ctx, `SELECT node_id FROM pqcaton_merge_absorb_exclusions WHERE org=$1 AND seq=$2 AND action='exclude'`,
		p.org, seq).Scan(&node)
	if errors.Is(err, pgx.ErrNoRows) {
		return AbsorbExclusion{}, ErrExclusionCancelTarget
	}
	if err != nil {
		return AbsorbExclusion{}, err
	}
	tx, err := p.beginNode(ctx, node)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	all, err := readExclusions(ctx, tx, p.org)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	i := slices.IndexFunc(all, func(x AbsorbExclusion) bool { return x.Seq == seq })
	if i < 0 {
		return AbsorbExclusion{}, ErrExclusionCancelTarget
	}
	if slices.ContainsFunc(all, func(x AbsorbExclusion) bool { return x.Action == ExclusionCancel && x.CancelOf == seq }) {
		return AbsorbExclusion{}, ErrExclusionCancelled
	}
	return p.insertExclusion(ctx, tx, cancelRecord(all[i], operator, reason))
}

// insertExclusion — 행 하나를 넣고 커밋한다.
func (p *PgStore) insertExclusion(ctx context.Context, tx pgx.Tx, x AbsorbExclusion) (AbsorbExclusion, error) {
	x = cloneExclusion(x)
	targets := x.Targets
	if targets == nil {
		targets = []ExclusionTarget{}
	}
	raw, err := json.Marshal(targets)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	var cancelOf any
	if x.Action == ExclusionCancel {
		cancelOf = x.CancelOf
	}
	if err := tx.QueryRow(ctx, `INSERT INTO pqcaton_merge_absorb_exclusions
		(org, action, node_id, observation_seq, observation_key, observed_processing_key, observed_ruleset, processing_key, ruleset,
		 not_reproduced, policy_sha256, targets, fingerprint, cancel_of, operator, reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) RETURNING seq, created_at`,
		p.org, string(x.Action), x.NodeID, x.ObservationSeq, x.ObservationKey, x.ObservedProcessingKey, x.ObservedRuleset, x.ProcessingKey,
		x.Ruleset, x.NotReproduced, nonNil(x.PolicySHA256), raw, x.Fingerprint, cancelOf, x.Operator, x.Reason).Scan(&x.Seq, &x.At); err != nil {
		return AbsorbExclusion{}, fmt.Errorf("recording the exclusion: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AbsorbExclusion{}, fmt.Errorf("recording the exclusion: %w", err)
	}
	x.At = x.At.UTC()
	return x, nil
}

func readExclusions(ctx context.Context, tx pgx.Tx, o org.ID) ([]AbsorbExclusion, error) {
	var out []AbsorbExclusion
	err := scanAll(ctx, tx, `SELECT seq, action, node_id, observation_seq, observation_key, observed_processing_key, observed_ruleset,
		processing_key, ruleset, not_reproduced, policy_sha256, targets, fingerprint, coalesce(cancel_of, 0), operator, reason, created_at
		FROM pqcaton_merge_absorb_exclusions WHERE org=$1 ORDER BY seq`, o, func(row pgx.Rows) error {
		var x AbsorbExclusion
		var action string
		var raw []byte
		if err := row.Scan(&x.Seq, &action, &x.NodeID, &x.ObservationSeq, &x.ObservationKey, &x.ObservedProcessingKey, &x.ObservedRuleset,
			&x.ProcessingKey, &x.Ruleset, &x.NotReproduced, &x.PolicySHA256, &raw, &x.Fingerprint, &x.CancelOf, &x.Operator, &x.Reason,
			&x.At); err != nil {
			return err
		}
		x.Action, x.At = ExclusionAction(action), x.At.UTC()
		if err := json.Unmarshal(raw, &x.Targets); err != nil {
			return err
		}
		out = append(out, cloneExclusion(x))
		return nil
	})
	return out, err
}

func nonNilRefs(s []DetectionRef) []DetectionRef {
	if s == nil {
		return []DetectionRef{}
	}
	return s
}

// Rows — 반복 읽기 트랜잭션 하나에서 표를 읽는다(원문 둘은 빼고). 사이에 다른 흡수가 커밋돼도 한 시점의 묶음이다.
func (p *PgStore) Rows(ctx context.Context) (*Rows, error) {
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	return readRows(ctx, tx, p.org)
}

func readRows(ctx context.Context, tx pgx.Tx, o org.ID) (*Rows, error) {
	out := &Rows{}
	if err := scanAll(ctx, tx, `SELECT hash_rule, result_hash, node_id, collector, unit_key, unit_weak, is_gap,
		coalesce(collected_at_ns, 0), covered_layers, missing_layers, node_names FROM pqcaton_merge_results WHERE org=$1`, o,
		func(row pgx.Rows) error {
			var r ResultRecord
			if err := row.Scan(&r.Source.HashRule, &r.Source.Hash, &r.NodeID, &r.Collector, &r.UnitKey, &r.UnitWeak, &r.IsGap,
				&r.CollectedAtNs, &r.CoveredLayers, &r.MissingLayers, &r.NodeNames); err != nil {
				return err
			}
			out.Results = append(out.Results, cloneResult(r))
			return nil
		}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT hash_rule, result_hash, processing_key, ruleset, detections
		FROM pqcaton_merge_processing WHERE org=$1`, o, func(row pgx.Rows) error {
		var r ProcessingRecord
		if err := row.Scan(&r.Source.HashRule, &r.Source.Hash, &r.ProcessingKey, &r.Ruleset, &r.Detections); err != nil {
			return err
		}
		out.Processing = append(out.Processing, r)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT hash_rule, result_hash, processing_key, item_kind, item_key, evidence_id, node_id, managed,
		summary FROM pqcaton_merge_detections WHERE org=$1`, o, func(row pgx.Rows) error {
		var r DetectionRecord
		var kind string
		var sum []byte
		if err := row.Scan(&r.Source.HashRule, &r.Source.Hash, &r.ProcessingKey, &kind, &r.ItemKey, &r.EvidenceID, &r.NodeID,
			&r.Managed, &sum); err != nil {
			return err
		}
		r.Kind = ItemKind(kind)
		if err := json.Unmarshal(sum, &r.Summary); err != nil {
			return err
		}
		out.Detections = append(out.Detections, r)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT seq, node_id, observation_key, processing_key, ruleset, reproduced, reason, policy_sha256,
		snapshot_digest, created_at FROM pqcaton_merge_absorptions WHERE org=$1`, o, func(row pgx.Rows) error {
		var a Absorption
		if err := row.Scan(&a.Seq, &a.NodeID, &a.ObservationKey, &a.ProcessingKey, &a.Ruleset, &a.Reproduced, &a.Reason,
			&a.PolicySHA256, &a.SnapshotDigest, &a.AbsorbedAt); err != nil {
			return err
		}
		a.AbsorbedAt = a.AbsorbedAt.UTC()
		out.Absorptions = append(out.Absorptions, a)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT seq, hash_rule, result_hash FROM pqcaton_merge_absorbed_sources WHERE org=$1`, o,
		func(row pgx.Rows) error {
			var a AbsorbedSource
			if err := row.Scan(&a.Seq, &a.Source.HashRule, &a.Source.Hash); err != nil {
				return err
			}
			out.AbsorbedSources = append(out.AbsorbedSources, a)
			return nil
		}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT run_id, hash_rule, result_hash, node_id, file_name, file_sha256, carried_from_run,
		run_started_ns, linked_by FROM pqcaton_merge_run_sources WHERE org=$1`, o, func(row pgx.Rows) error {
		var r RunSource
		if err := row.Scan(&r.RunID, &r.Source.HashRule, &r.Source.Hash, &r.NodeID, &r.FileName, &r.FileSHA256,
			&r.CarriedFromRun, &r.RunStartedNs, &r.LinkedBy); err != nil {
			return err
		}
		out.RunSources = append(out.RunSources, r)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT seq, action, item_kind, item_key, node_id, scope, latest_ns, coalesce(cancel_of, 0),
		operator, reason, created_at FROM pqcaton_merge_removals WHERE org=$1`, o, func(row pgx.Rows) error {
		var r Removal
		var action, kind string
		var scope []byte
		if err := row.Scan(&r.Seq, &action, &kind, &r.ItemKey, &r.NodeID, &scope, &r.LatestNs, &r.CancelOf, &r.Operator,
			&r.Reason, &r.At); err != nil {
			return err
		}
		r.Action, r.Kind, r.At = RemovalAction(action), ItemKind(kind), r.At.UTC()
		if err := json.Unmarshal(scope, &r.Scope); err != nil {
			return err
		}
		if len(r.Scope) == 0 {
			r.Scope = nil
		}
		out.Removals = append(out.Removals, r)
		return nil
	}); err != nil {
		return nil, err
	}
	var err error
	if out.AbsorbExclusions, err = readExclusions(ctx, tx, o); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT seq, node_id, observation_key, processing_key, ruleset, sources_key, loaded_at,
		reprocess_of_key, from_seq, from_key, return_unknown, snapshot_id, snapshot_digest, attempts
		FROM pqcaton_merge_observations WHERE org=$1`, o, func(row pgx.Rows) error {
		var x PreservedObservation
		var atts []byte
		if err := row.Scan(&x.Seq, &x.NodeID, &x.ObservationKey, &x.ProcessingKey, &x.Ruleset, &x.SourcesKey, &x.LoadedAt,
			&x.ReprocessOfKey, &x.FromSeq, &x.FromKey, &x.ReturnUnknown, &x.SnapshotID, &x.SnapshotDigest, &atts); err != nil {
			return err
		}
		x.LoadedAt = x.LoadedAt.UTC()
		if err := json.Unmarshal(atts, &x.Attempts); err != nil {
			return err
		}
		if len(x.Attempts) == 0 {
			x.Attempts = nil
		}
		out.Observations = append(out.Observations, x)
		return nil
	}); err != nil {
		return nil, err
	}
	v2 := map[int64]string{}
	if err := scanAll(ctx, tx, `SELECT seq, snapshot_digest_v2 FROM pqcaton_merge_observation_fingerprints WHERE org=$1`, o,
		func(row pgx.Rows) error {
			var seq int64
			var d string
			if err := row.Scan(&seq, &d); err != nil {
				return err
			}
			v2[seq] = d
			return nil
		}); err != nil {
		return nil, err
	}
	for i := range out.Observations {
		out.Observations[i].SnapshotDigestV2 = v2[out.Observations[i].Seq]
	}
	if err := scanAll(ctx, tx, `SELECT hash_rule, result_hash FROM pqcaton_merge_source_originals WHERE org=$1`, o,
		func(row pgx.Rows) error {
			var id SourceID
			if err := row.Scan(&id.HashRule, &id.Hash); err != nil {
				return err
			}
			out.PreservedSourceIDs = append(out.PreservedSourceIDs, id)
			return nil
		}); err != nil {
		return nil, err
	}
	epochs := map[int64]*Epoch{}
	if err := scanAll(ctx, tx, `SELECT base, history_seq, record_seq, restored_at, created_at FROM pqcaton_merge_epoch_pairs WHERE org=$1`, o,
		func(row pgx.Rows) error {
			var b, h, r int64
			var restored *time.Time
			var at time.Time
			if err := row.Scan(&b, &h, &r, &restored, &at); err != nil {
				return err
			}
			e := epochs[b]
			if e == nil {
				e = &Epoch{Base: b, Pairs: map[int64]int64{}, RestoredAt: map[int64]time.Time{}, CreatedAt: at.UTC()}
				epochs[b] = e
			}
			e.Pairs[h] = r
			if restored != nil {
				e.RestoredAt[h] = restored.UTC()
			}
			if at.UTC().Before(e.CreatedAt) {
				e.CreatedAt = at.UTC()
			}
			return nil
		}); err != nil {
		return nil, err
	}
	for _, b := range slices.Sorted(maps.Keys(epochs)) {
		out.Epochs = append(out.Epochs, *epochs[b])
	}
	if err := scanAll(ctx, tx, `SELECT digest FROM pqcaton_merge_snapshot_originals WHERE org=$1`, o, func(row pgx.Rows) error {
		var d string
		if err := row.Scan(&d); err != nil {
			return err
		}
		out.PreservedSnapshotDigests = append(out.PreservedSnapshotDigests, d)
		return nil
	}); err != nil {
		return nil, err
	}
	if err := scanAll(ctx, tx, `SELECT digest FROM pqcaton_merge_snapshot_originals_v2 WHERE org=$1`, o, func(row pgx.Rows) error {
		var d string
		if err := row.Scan(&d); err != nil {
			return err
		}
		out.PreservedSnapshotDigestsV2 = append(out.PreservedSnapshotDigestsV2, d)
		return nil
	}); err != nil {
		return nil, err
	}
	sortRows(out)
	return out, nil
}

func scanAll(ctx context.Context, tx pgx.Tx, sql string, o org.ID, each func(pgx.Rows) error) error {
	rows, err := tx.Query(ctx, sql, o)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
