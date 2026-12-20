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

	"github.com/jackc/pgx/v5"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
)

// 전환(이슈 #13 결정 5). v0.41.0 이하가 만든 머지 표에 merge_seq를 더하고, 기존 행이 있는 조직마다 순번 1의 전환 줄을 넣는다.
// 기존 행끼리의 순서는 기록된 적이 없으므로 추정하지 않는다: 기존 행은 모두 전환 칸(순번 0으로 읽음)에 든다.

// ErrTransitionRole — 전환할 권한이 없다. 행 수준 보안이 강제돼 있어, 모든 조직의 행을 보려면 RLS를 건너뛰는 롤이어야 한다.
var ErrTransitionRole = errors.New("the merge tables predate the commit ledger, and this role cannot convert them: " +
	"converting needs a superuser, or a role that owns every merge table and has BYPASSRLS; nothing was changed")

// ErrTransitionMismatch — 전환한 뒤 전환 칸으로 읽은 행이 전환 전의 행과 다르다. 전부 되돌렸다.
var ErrTransitionMismatch = errors.New("after adding the commit numbers, the records read at the transition point differ from the records " +
	"before; everything was rolled back")

// TransitionReport — 전환 결과. Converted가 false면 바꿀 것이 없었다(이미 전환했거나 새로 만든 표).
type TransitionReport struct {
	Converted bool
	Tables    []string         // merge_seq를 더한 표
	Orgs      map[org.ID]int64 // 조직별 기존 행 수(전환 줄의 rows_added)
}

// Transition — dsn의 DB에 있는 머지 표를 커밋 장부로 바꾼다. 한 트랜잭션이고, 어느 단계에서 실패하든 아무것도 바뀌지 않는다.
//
//  1. 옛 표를 SHARE ROW EXCLUSIVE로 잠근다(전환하는 동안 옛 판의 쓰기를 막는다).
//  2. 조직마다 기존 행을 읽어 지문을 구한다.
//  3. 옛 표에 merge_seq를 더한다(장부 표와 옛 판에 없던 표는 1 직후에 만든다).
//  4. 기존 행이 있는 조직마다 순번 1, 종류 transition의 장부 줄을 넣는다.
//  5. 옛 표에 CHECK (merge_seq IS NOT NULL) NOT VALID를 건다. 전환 뒤에는 옛 판의 쓰기가 DB 전체에서 막힌다.
//  6. 조직마다 전환 칸(순번 1)으로 고른 행의 지문이 2의 지문과 같은지 본다. 다르면 전부 되돌린다.
func Transition(ctx context.Context, dsn string) (*TransitionReport, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer conn.Close(ctx)
	legacy, err := legacyTables(ctx, conn)
	if err != nil {
		return nil, err
	}
	rep := &TransitionReport{Orgs: map[org.ID]int64{}}
	if len(legacy) == 0 {
		return rep, nil
	}
	if err := checkTransitionRole(ctx, conn, legacy); err != nil {
		return nil, err
	}
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // 커밋한 뒤에는 아무 일도 하지 않는다

	// 1. 잠근다.
	for _, t := range legacy {
		if _, err := tx.Exec(ctx, `LOCK TABLE `+t+` IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return nil, fmt.Errorf("locking %s: %w", t, err)
		}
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
		r, err := readRowsAs(ctx, tx, o, false)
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
	if _, err := tx.Exec(ctx, rlsSQL()); err != nil {
		return nil, fmt.Errorf("applying row level security: %w", err)
	}
	// 4. 전환 줄.
	for o, n := range orgs {
		if _, err := tx.Exec(ctx, `INSERT INTO pqcaton_merge_commits (org, seq, kind, rows_added) VALUES ($1, 1, $2, $3)`,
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
	rep.Converted, rep.Tables, rep.Orgs = true, legacy, orgs
	return rep, nil
}

// checkTransitionRole — 슈퍼유저이거나, BYPASSRLS이면서 옛 표를 모두 소유한 롤인지 본다. 일반 소유자는 강제된 RLS 때문에 다른
// 조직의 행을 보지 못해 조직별 전환 줄 · 이전 검사를 할 수 없다.
func checkTransitionRole(ctx context.Context, conn *pgx.Conn, legacy []string) error {
	var super, bypass bool
	if err := conn.QueryRow(ctx, `SELECT rolsuper, rolbypassrls FROM pg_roles WHERE rolname = current_user`).Scan(&super, &bypass); err != nil {
		return fmt.Errorf("checking the role: %w", err)
	}
	if super {
		return nil
	}
	if !bypass {
		return ErrTransitionRole
	}
	for _, t := range legacy {
		var owns bool
		if err := conn.QueryRow(ctx, `SELECT pg_has_role(current_user, relowner, 'USAGE') FROM pg_class WHERE oid = to_regclass($1)`,
			t).Scan(&owns); err != nil {
			return fmt.Errorf("checking the owner of %s: %w", t, err)
		}
		if !owns {
			return fmt.Errorf("%w (%s)", ErrTransitionRole, t)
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
