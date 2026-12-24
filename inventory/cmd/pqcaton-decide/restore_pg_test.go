// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// schemaState — 스키마의 표 · 열 · 색인 · 권한 · RLS 정책 · 시퀀스 값과 모든 행. 정책과 표는 oid까지 적어, 지우고 같은 꼴로 다시 만든 것도
// 드러난다.
func schemaState(t *testing.T, db *pgxpool.Pool, schema string) string {
	t.Helper()
	ctx := context.Background()
	lines := func(sql string) (out []string) {
		rows, err := db.Query(ctx, sql, schema)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const in = ` WHERE c.relnamespace = $1::regnamespace`
	var b strings.Builder
	for _, sql := range []string{
		`SELECT concat_ws(' ', 'class', c.oid, c.relname, c.relkind, c.relrowsecurity, c.relforcerowsecurity, c.relacl, c.relowner) FROM pg_class c` + in + ` ORDER BY c.oid`,
		`SELECT concat_ws(' ', 'column', c.relname, a.attnum, a.attname, a.atttypid, a.attnotnull, a.attisdropped) FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid` + in + ` AND a.attnum > 0 ORDER BY c.oid, a.attnum`,
		`SELECT concat_ws(' ', 'constraint', x.oid, c.relname, x.conname, pg_get_constraintdef(x.oid)) FROM pg_constraint x JOIN pg_class c ON c.oid = x.conrelid` + in + ` ORDER BY x.oid`,
		`SELECT concat_ws(' ', 'policy', p.oid, c.relname, p.polname, pg_get_expr(p.polqual, p.polrelid), pg_get_expr(p.polwithcheck, p.polrelid)) FROM pg_policy p JOIN pg_class c ON c.oid = p.polrelid` + in + ` ORDER BY p.oid`,
		`SELECT concat_ws(' ', 'sequence', sequencename, last_value) FROM pg_sequences WHERE schemaname = $1 ORDER BY sequencename`,
	} {
		fmt.Fprintln(&b, strings.Join(lines(sql), "\n"))
	}
	for _, tb := range lines(`SELECT quote_ident(c.relname) FROM pg_class c` + in + ` AND c.relkind = 'r' ORDER BY c.relname`) {
		var rows string
		if err := db.QueryRow(ctx, `SELECT coalesce(string_agg(r::text, E'\n' ORDER BY r::text), '') FROM `+schema+`.`+tb+` r`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&b, "rows of %s\n%s\n", tb, rows)
	}
	return b.String()
}

// pgSchema — 새 스키마와, 그것을 소유하는 일반 롤(NOSUPERUSER · NOBYPASSRLS). 슈퍼유저의 연결 · 스키마 이름 · 두 롤로 그 스키마에 붙는
// 연결 정보를 돌려준다. 끝나면 스키마와 롤을 지운다.
func pgSchema(t *testing.T, prefix string) (db *pgxpool.Pool, schema, superDSN, ownerDSN string) {
	t.Helper()
	super := os.Getenv("PQCOTA_TEST_DSN")
	if super == "" {
		t.Skip("PQCOTA_TEST_DSN not set")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	schema = fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	const pass = "owner-test-only" // 테스트 컨테이너 전용
	pgExec(t, db, `CREATE ROLE `+schema+` LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '`+pass+`'`)
	t.Cleanup(func() {
		if _, err := db.Exec(ctx, `DROP ROLE `+schema); err != nil {
			t.Errorf("dropping the test role: %v", err)
		}
	})
	pgExec(t, db, `CREATE SCHEMA `+schema+` AUTHORIZATION `+schema)
	t.Cleanup(func() {
		if _, err := db.Exec(ctx, `DROP SCHEMA `+schema+` CASCADE`); err != nil {
			t.Errorf("dropping the test schema: %v", err)
		}
	})
	u, err := url.Parse(super)
	if err != nil || u.Host == "" {
		t.Fatal("the test DSN is not a URL")
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	superDSN = u.String()
	u.User = url.UserPassword(schema, pass)
	return db, schema, superDSN, u.String()
}

func pgExec(t *testing.T, db *pgxpool.Pool, sql ...string) {
	t.Helper()
	for _, q := range sql {
		if _, err := db.Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

// toV0430 — 이 판의 머지 표를 v0.43.0의 꼴로 되돌린다(pkg/inventory/merge의 asV043SQL과 같다).
func toV0430(t *testing.T, db *pgxpool.Pool, schema string) {
	t.Helper()
	det, com := schema+".pqcaton_merge_detections", schema+".pqcaton_merge_commits"
	pgExec(t, db,
		`DROP TABLE `+schema+`.pqcaton_merge_finalizations, `+schema+`.pqcaton_merge_processed_observations, `+schema+
			`.pqcaton_merge_policy_activations, `+schema+`.pqcaton_merge_policy_originals`,
		`ALTER TABLE `+det+` DROP COLUMN policy_input`,
		`ALTER TABLE `+det+` RENAME COLUMN managed_at_absorb TO managed`,
		`UPDATE `+det+` SET managed = true WHERE managed IS NULL`, // v0.43.0은 흡수할 때의 판정을 늘 적었다
		`ALTER TABLE `+det+` ALTER COLUMN managed SET NOT NULL`,
		`ALTER TABLE `+com+` RENAME COLUMN row_count TO rows_added`,
		`ALTER TABLE `+com+` DROP CONSTRAINT pqcaton_merge_commits_kind_check`,
		`ALTER TABLE `+com+` ADD CONSTRAINT pqcaton_merge_commits_kind_check CHECK (kind IN ('absorb', 'preserve', 'removal',
			'removal-cancel', 'exclusion', 'exclusion-cancel', 'run-source', 'epoch', 'transition'))`)
}

// toV0410 — [toV0430]의 표에서 커밋 장부를 걷어 v0.41.0의 꼴로 되돌린다.
func toV0410(t *testing.T, db *pgxpool.Pool, schema string) {
	t.Helper()
	pgExec(t, db, `DROP TABLE `+schema+`.pqcaton_merge_commits`)
	for _, tb := range merge.TableNames() {
		pgExec(t, db, `ALTER TABLE IF EXISTS `+schema+`.`+tb+` DROP COLUMN IF EXISTS merge_seq`)
	}
}

// IC-MG186 — **restore-history -dry-run은 표 소유자의 연결로도 아무것도 바꾸지 않는다(Postgres).** 두 저장소를 실제 표에 두고 흡수한 뒤 이력을
// 비우고 미리 보기를 돌린다. 표 · 열 · 제약 · 권한 · RLS 정책 · 시퀀스 · 모든 행이 돌리기 전과 같다. 표 하나가 없는 저장소와, v0.43.0 ·
// v0.41.0의 꼴인 저장소에서는 만들거나 바꾸지 않고 prepare-store를 안내하며 멈춘다. 같은 자리에서 -dry-run 없이 돌리면 복원한다.
func TestRestoreDryRunChangesNothingOnPostgres(t *testing.T) {
	ctx := context.Background()
	db, schema, _, dsn := pgSchema(t, "pqcaton_mg186")
	t.Setenv(upstream.DSNEnv, dsn)
	t.Setenv(decision.DSNEnv, dsn)
	led, err := history.NewPgStoreIn(ctx, dsn, "local")
	if err != nil {
		t.Fatal(err)
	}
	defer led.Close()
	if err := prepareStore(&bytes.Buffer{}, "local"); err != nil {
		t.Fatal(err)
	}
	ingestHost(t, led, "a0", "web-01", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	// 이력을 잃은 자리: 상류의 행만 비운다.
	rows, err := db.Query(ctx, `SELECT quote_ident(relname) FROM pg_class WHERE relnamespace = $1::regnamespace AND relkind = 'r' AND relname NOT LIKE 'pqcaton%'`, schema)
	if err != nil {
		t.Fatal(err)
	}
	var lost []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		lost = append(lost, schema+"."+n)
	}
	rows.Close()
	if len(lost) == 0 {
		t.Fatal("no pqcota tables were made")
	}
	if _, err := db.Exec(ctx, `TRUNCATE `+strings.Join(lost, ", ")); err != nil {
		t.Fatal(err)
	}

	before := schemaState(t, db, schema)
	if !strings.Contains(before, "policy ") || !strings.Contains(before, "web-01") {
		t.Fatal("the state misses the policies or the rows, so it proves nothing")
	}
	var out bytes.Buffer
	if err := restoreHistory(&out, "local", "", "", false, true); err != nil || !strings.Contains(out.String(), "would restore web-01 observation") {
		t.Fatalf("dry run: %v\n%s", err, out.String())
	}
	if after := schemaState(t, db, schema); after != before {
		t.Fatalf("the dry run changed the database\nbefore\n%s\nafter\n%s", before, after)
	}

	if err := restoreHistory(&out, "local", "", "", false, false); err != nil {
		t.Fatalf("restoring: %v\n%s", err, out.String())
	}

	refused := func(shape string) {
		t.Helper()
		before := schemaState(t, db, schema)
		if err := restoreHistory(&out, "local", "", "", false, true); err == nil || !strings.Contains(err.Error(), "prepare-store") {
			t.Fatalf("dry run on %s: %v", shape, err)
		}
		if schemaState(t, db, schema) != before {
			t.Fatalf("the dry run changed %s", shape)
		}
	}
	pgExec(t, db, `DROP TABLE `+schema+`.pqcaton_merge_absorb_exclusions`)
	refused("a store that misses a table")
	if err := prepareStore(&bytes.Buffer{}, "local"); err != nil {
		t.Fatal(err)
	}
	toV0430(t, db, schema)
	refused("a store in the shape of v0.43.0")
	toV0410(t, db, schema)
	refused("a store in the shape of v0.41.0")
}

// IC-MG188 — **행 수준 보안을 건너뛰는 연결을 거절할 때는 저장소를 바꾸기 전에 거절한다(Postgres).** PQCATON_REQUIRE_RLS=1과 슈퍼유저로
// prepare-store를 돌린다. 빈 스키마에는 표를 만들지 않고, v0.41.0 · v0.43.0의 꼴인 표는 전환하지 않으며, 이미 갖춘 표의 정책도 다시 걸지 않는다.
// v0.43.0의 표는 일반 소유자가 이 값을 둔 채로 전환하고, v0.41.0의 표는 이 값을 뺀 한 번의 실행으로 전환한다.
func TestRequireRLSRefusesBeforeChangingTheStore(t *testing.T) {
	db, schema, super, owner := pgSchema(t, "pqcaton_mg188")
	refused := func(shape string) {
		t.Helper()
		t.Setenv(decision.DSNEnv, super)
		t.Setenv(decision.RequireEnv, "1")
		before := schemaState(t, db, schema)
		if err := prepareStore(&bytes.Buffer{}, "local"); err == nil || !strings.Contains(err.Error(), decision.RequireEnv) {
			t.Fatalf("prepare-store on %s: %v", shape, err)
		}
		if schemaState(t, db, schema) != before {
			t.Fatalf("the refused prepare-store changed %s", shape)
		}
	}
	prepared := func(dsn, require string, converted bool) {
		t.Helper()
		t.Setenv(decision.DSNEnv, dsn)
		t.Setenv(decision.RequireEnv, require)
		var out bytes.Buffer
		if err := prepareStore(&out, "local"); err != nil || strings.Contains(out.String(), "converted ") != converted {
			t.Fatalf("prepare-store: %v\n%s", err, out.String())
		}
	}
	refused("an empty schema")
	prepared(owner, "1", false)
	refused("a store that is in place")
	toV0430(t, db, schema)
	refused("a store in the shape of v0.43.0")
	prepared(owner, "1", true)
	toV0430(t, db, schema)
	toV0410(t, db, schema)
	refused("a store in the shape of v0.41.0")
	prepared(super, "", true)
}
