// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
)

// 전환(이슈 #13 결정 5). v0.41.0 이하가 만든 머지 표에 merge_seq를 더하고, 기존 행이 있는 조직마다 순번 1의 전환 줄을 넣는다.
// 기존 행끼리의 순서는 기록된 적이 없으므로 추정하지 않는다: 기존 행은 모두 전환 칸(순번 0으로 읽음)에 든다.
//
// v0.44.0의 전환(이슈 #15 결정 3)은 그 위에 판정 값 칸과 재처리 장부 종류를 더하고 칸 이름 둘을 바꾼다. 값은 고치지 않는다. 바꾼
// 이름은 옛 판의 조회와 쓰기를 막는다. v0.42.0 · v0.43.0의 표는 이것만 하고, v0.41.0 이하의 표는 둘을 한 트랜잭션에서 한다.

// ErrTransitionRole — 전환할 권한이 없다. 행 수준 보안이 강제돼 있어, 모든 조직의 행을 보려면 RLS를 건너뛰는 롤이어야 한다.
var ErrTransitionRole = errors.New("the merge tables predate the commit ledger, and this role cannot convert them: " +
	"converting needs a superuser, or a role that owns every merge table and has BYPASSRLS; nothing was changed")

// ErrTransitionOwner — v0.42.0 · v0.43.0의 표를 바꿀 권한이 없다.
var ErrTransitionOwner = errors.New("the merge tables were made by an earlier release, and this role cannot convert them: " +
	"converting needs the role that owns every merge table, or a superuser; nothing was changed")

// ErrTransitionMismatch — 전환한 뒤 전환 칸으로 읽은 행이 전환 전의 행과 다르다. 전부 되돌렸다.
var ErrTransitionMismatch = errors.New("after adding the commit numbers, the records read at the transition point differ from the records " +
	"before; everything was rolled back")

// TransitionReport — 전환 결과. Converted가 false면 바꿀 것이 없었다(이미 전환했거나 새로 만든 표).
type TransitionReport struct {
	Converted bool
	Tables    []string         // 바꾼 표
	Orgs      map[org.ID]int64 // 커밋 장부를 만들었으면 조직별 기존 행 수(전환 줄의 row_count). 장부가 이미 있었으면 비어 있다
}

// Transition — dsn의 DB에 있는 머지 표를 커밋 장부로 바꾼다. 한 트랜잭션이고, 어느 단계에서 실패하든 아무것도 바뀌지 않는다.
//
//  1. 옛 표를 SHARE ROW EXCLUSIVE로 잠근다(전환하는 동안 옛 판의 쓰기를 막는다).
//  2. 조직마다 기존 행을 읽어 지문을 구한다.
//  3. 옛 표에 merge_seq를 더한다(장부 표와 옛 판에 없던 표는 1 직후에 만든다). 이어서 칸 이름 둘을 바꾸고 판정 값 칸을 더한다.
//  4. 기존 행이 있는 조직마다 순번 1, 종류 transition의 장부 줄을 넣는다.
//  5. 옛 표에 CHECK (merge_seq IS NOT NULL) NOT VALID를 건다. 전환 뒤에는 옛 판의 쓰기가 DB 전체에서 막힌다.
//  6. 조직마다 전환 칸(순번 1)으로 고른 행의 지문이 2의 지문과 같은지 본다. 다르면 전부 되돌린다.
//
// 장부가 이미 있는 표(v0.42.0 · v0.43.0)는 1과 3의 뒤쪽만 한다. 행을 건드리지 않고 이름만 바꾸므로 조직별로 읽을 것이 없고, 표
// 소유자면 된다.
func Transition(ctx context.Context, dsn string) (*TransitionReport, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	old, err := oldSchemaOf(ctx, conn)
	if err != nil {
		return nil, err
	}
	rep := &TransitionReport{Orgs: map[org.ID]int64{}}
	if !old.any() {
		return rep, nil
	}
	legacy := old.noSeq
	// 전환한 뒤 저장소를 열 때 거절될 연결이면 전환도 하지 않는다. 그때 거절하면 명령은 실패했는데 표는 이미 바뀌어 있다.
	if bypass, err := bypassesRLS(ctx, conn); err != nil {
		return nil, err
	} else if bypass && decision.RequireRLS() {
		return nil, fmt.Errorf("%w — refusing to convert because %s=1; nothing was changed. %s", decision.ErrRLSInert, decision.RequireEnv, inertHint(old))
	}
	if err := checkTransitionRole(ctx, conn, old); err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // 커밋한 뒤에는 아무 일도 하지 않는다

	// 1. 잠근다.
	for _, t := range old.tables() {
		if _, err := tx.Exec(ctx, `LOCK TABLE `+t+` IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return nil, fmt.Errorf("locking %s: %w", t, err)
		}
	}
	// 잠그는 사이에 다른 전환이 끝났으면 바꿀 것이 달라졌다. 다시 부르게 한다.
	if now, err := oldSchemaOf(ctx, tx); err != nil {
		return nil, err
	} else if !slices.Equal(now.tables(), old.tables()) {
		return nil, errors.New("the merge tables were converted by another run meanwhile; run this again")
	}
	// 장부 표와, 옛 판에 없던 표를 먼저 만든다. 옛 표는 CREATE TABLE IF NOT EXISTS가 건드리지 않는다. 새로 만든 표는 비어 있으므로
	// 2의 읽기에서 같은 질의로 읽힌다.
	if _, err := tx.Exec(ctx, mergeSchemaSQL); err != nil {
		return nil, fmt.Errorf("creating the commit ledger: %w", err)
	}
	// 2. 조직과 그 행 수, 지문.
	orgs, err := legacyOrgs(ctx, tx, legacy)
	if err != nil {
		return nil, err
	}
	before := map[org.ID]string{}
	for o := range orgs {
		r, err := readRowsAs(ctx, tx, o, old)
		if err != nil {
			return nil, fmt.Errorf("reading the records of %s before converting: %w", o, err)
		}
		if before[o], err = transitionDigest(r, 0); err != nil {
			return nil, err
		}
	}
	// 3. merge_seq.
	for _, t := range legacy {
		if _, err := tx.Exec(ctx, `ALTER TABLE `+t+` ADD COLUMN merge_seq BIGINT`); err != nil {
			return nil, fmt.Errorf("adding the commit numbers to %s: %w", t, err)
		}
	}
	if err := renameColumns(ctx, tx, old); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, rlsSQL()); err != nil {
		return nil, fmt.Errorf("applying row level security: %w", err)
	}
	// 4. 전환 줄.
	for o, n := range orgs {
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_commits (org, seq, kind, row_count) VALUES ($1, 1, $2, $3)`,
			o, string(CommitTransition), n); err != nil {
			return nil, fmt.Errorf("recording the transition of %s: %w", o, err)
		}
	}
	// 5. 옛 판의 쓰기를 막는다.
	for _, t := range legacy {
		if _, err := tx.Exec(ctx, `ALTER TABLE `+t+` ADD CONSTRAINT `+seqConstraint+` CHECK (merge_seq IS NOT NULL) NOT VALID`); err != nil {
			return nil, fmt.Errorf("requiring the commit numbers on %s: %w", t, err)
		}
	}
	// 6. 전환 칸으로 다시 읽어 견준다.
	for o := range orgs {
		r, err := readRows(ctx, tx, o)
		if err != nil {
			return nil, fmt.Errorf("reading the records of %s after converting: %w", o, err)
		}
		got, err := transitionDigest(r, 1)
		if err != nil {
			return nil, err
		}
		if got != before[o] {
			return nil, fmt.Errorf("%w (organization %s)", ErrTransitionMismatch, o)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	rep.Converted, rep.Tables, rep.Orgs = true, old.tables(), orgs
	return rep, nil
}

// renameColumns — 칸 이름 둘을 바꾸고, 판정 값 칸과 재처리 장부 종류를 더한다. 옛 행의 값은 그대로다.
func renameColumns(ctx context.Context, tx pgx.Tx, old oldSchema) error {
	var sql []string
	if old.managed {
		sql = append(sql,
			`ALTER TABLE pqcaton_merge_detections RENAME COLUMN managed TO managed_at_absorb`,
			`ALTER TABLE pqcaton_merge_detections ALTER COLUMN managed_at_absorb DROP NOT NULL`,
			`ALTER TABLE pqcaton_merge_detections ADD COLUMN policy_input JSONB`,
			`ALTER TABLE pqcaton_merge_detections ADD CONSTRAINT pqcaton_merge_detections_judged
				CHECK ((managed_at_absorb IS NULL) <> (policy_input IS NULL))`)
	}
	if old.rowsAdded {
		sql = append(sql,
			`ALTER TABLE pqcaton_merge_commits RENAME COLUMN rows_added TO row_count`,
			`ALTER TABLE pqcaton_merge_commits DROP CONSTRAINT IF EXISTS pqcaton_merge_commits_kind_check`,
			`ALTER TABLE pqcaton_merge_commits ADD CONSTRAINT pqcaton_merge_commits_kind_check CHECK (kind IN (`+commitKindList+`))`)
	}
	for _, s := range sql {
		if _, err := tx.Exec(ctx, s); err != nil {
			return fmt.Errorf("converting the merge tables: %w", err)
		}
	}
	return nil
}

// inertHint — [decision.RequireEnv] 때문에 전환을 거절했을 때 할 일. 장부까지 만드는 전환은 RLS를 건너뛰는 롤이 꼭 필요하다.
func inertHint(old oldSchema) string {
	if len(old.noSeq) > 0 {
		return "Converting tables from before the commit ledger needs such a role, so run this one conversion without " + decision.RequireEnv + " and set it again afterwards"
	}
	return "Use the role that owns the merge tables without BYPASSRLS, or run this one conversion without " + decision.RequireEnv
}

// checkTransitionRole — 슈퍼유저이거나 바꿀 표를 모두 소유한 롤인지 본다. 장부를 만들어야 하면 BYPASSRLS도 있어야 한다: 일반 소유자는 강제된 RLS 때문에 다른
// 조직의 행을 보지 못해 조직별 전환 줄 · 이전 검사를 할 수 없다.
func checkTransitionRole(ctx context.Context, conn *pgx.Conn, old oldSchema) error {
	refused := ErrTransitionOwner
	if len(old.noSeq) > 0 {
		refused = ErrTransitionRole
	}
	var super, bypass bool
	if err := conn.QueryRow(ctx, `SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&super, &bypass); err != nil {
		return fmt.Errorf("checking the role: %w", err)
	}
	if super {
		return nil
	}
	if !bypass && len(old.noSeq) > 0 {
		return refused
	}
	for _, t := range old.tables() {
		var owns bool
		if err := conn.QueryRow(ctx, `SELECT pg_has_role(current_user, relowner, 'USAGE') FROM pg_class WHERE oid = to_regclass($1)`,
			t).Scan(&owns); err != nil {
			return fmt.Errorf("checking the owner of %s: %w", t, err)
		}
		if !owns {
			return fmt.Errorf("%w (%s)", refused, t)
		}
	}
	return nil
}

// legacyOrgs — 옛 표에 행이 있는 조직과 그 조직의 행 수(모든 옛 표의 합).
func legacyOrgs(ctx context.Context, tx pgx.Tx, legacy []string) (map[org.ID]int64, error) {
	out := map[org.ID]int64{}
	for _, t := range legacy {
		rows, err := tx.Query(ctx, `SELECT org, count(*) FROM `+t+` GROUP BY org`)
		if err != nil {
			return nil, fmt.Errorf("counting the rows of %s: %w", t, err)
		}
		for rows.Next() {
			var o string
			var n int64
			if err := rows.Scan(&o, &n); err != nil {
				rows.Close()
				return nil, err
			}
			out[org.ID(o)] += n
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// transitionDigest — 순번 n까지의 행으로 구한 지문. 장부 · 순번 칸은 빼고, 이력 복원의 번호 짝은 넣는다(재현은 쓰지 않지만
// 전환에서 잃지 않았는지 본다).
func transitionDigest(r *Rows, n int64) (string, error) {
	if r.Head < n {
		r.Head = n
	}
	at, err := r.At(n)
	if err != nil {
		return "", err
	}
	at.Epochs, at.Head, at.Commits = r.Epochs, 0, nil
	b, err := json.Marshal(at)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
