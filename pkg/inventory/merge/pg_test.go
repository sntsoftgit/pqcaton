// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// 시험 컨테이너 전용 롤. 배포 값이 아니다.
const (
	writerRole = "pqcaton_merge_writer_test"
	readerRole = "pqcaton_merge_reader_test"
	rolePass   = "merge-test-only"
)

// roleDSN — 슈퍼유저 DSN의 사용자만 바꾼다. 나머지(호스트 · 포트 · 데이터베이스 · 옵션)는 그대로 둔다.
func roleDSN(t *testing.T, super, role string) string {
	t.Helper()
	i := strings.Index(super, "://")
	if i < 0 {
		t.Fatal("the test DSN is not a URL")
	}
	rest := super[i+3:]
	if at := strings.Index(rest, "@"); at >= 0 {
		rest = rest[at+1:]
	}
	return super[:i+3] + role + ":" + rolePass + "@" + rest
}

// prepareRoles — 쓰기 롤(INSERT · SELECT)과 조회 롤(SELECT)을 만든다. 표는 슈퍼유저가 먼저 만든다. 어느 롤에도
// UPDATE · DELETE와 DDL을 주지 않는다.
func prepareRoles(t *testing.T, super string) {
	t.Helper()
	openPg(t, super, "bootstrap")
	admin, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	tables := strings.Join(merge.TableNames(), ", ")
	for _, role := range []string{writerRole, readerRole} {
		for _, s := range []string{
			`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '` + role + `') THEN
			   CREATE ROLE ` + role + ` LOGIN PASSWORD '` + rolePass + `'; END IF; END $$`,
			`ALTER ROLE ` + role + ` NOSUPERUSER NOBYPASSRLS`,
			`GRANT USAGE ON SCHEMA public TO ` + role,
			`REVOKE ALL ON ` + tables + ` FROM ` + role,
		} {
			if _, err := admin.Exec(ctx, s); err != nil {
				t.Fatalf("preparing %s: %v", role, err)
			}
		}
	}
	for _, s := range []string{
		`GRANT SELECT, INSERT ON ` + tables + ` TO ` + writerRole,
		`GRANT USAGE ON SEQUENCE pqcaton_merge_removals_seq_seq TO ` + writerRole,
		`GRANT SELECT ON ` + tables + ` TO ` + readerRole,
	} {
		if _, err := admin.Exec(ctx, s); err != nil {
			t.Fatalf("granting: %v", err)
		}
	}
}

func rawConn(t *testing.T, dsn, o string) *pgx.Conn {
	t.Helper()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	if _, err := c.Exec(ctx, "SELECT set_config($1, $2, false)", decision.OrgSetting, o); err != nil {
		t.Fatal(err)
	}
	return c
}

// IC-MG14 — **권한과 격리.** 쓰기 롤은 DDL 없이 열고 흡수할 수 있지만 UPDATE · DELETE는 거절된다. 조회 롤은 읽기만 된다.
// 쓰기 롤의 연결에서 조건 없는 질의를 던져도 다른 조직의 행은 보이지 않고, 다른 조직으로 쓰려 하면 거절된다.
func TestRolesAndIsolationOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	mine, other := uniqOrg("mg14"), uniqOrg("mg14-other")
	w, wo := newWorld(t, mine), newWorld(t, other) // 조직마다 제 원장

	// 다른 조직의 행을 슈퍼유저로 먼저 쓴다.
	mustAbsorb(t, wo.absorber(openPg(t, super, other), wo.polB), wo.seqQ)

	ws := openPg(t, roleDSN(t, super, writerRole), mine)
	if !ws.RLSActive() {
		t.Fatal("RLS should bite for the writer role")
	}
	mustAbsorb(t, w.absorber(ws, w.polB), w.seqP)
	if r := rows(t, ws); len(r.Absorptions) != 1 || r.Absorptions[0].Seq != w.seqP {
		t.Fatalf("the writer sees only its organization: %+v", r.Absorptions)
	}

	raw := rawConn(t, roleDSN(t, super, writerRole), string(mine))
	var n int
	if err := raw.QueryRow(ctx, `SELECT count(*) FROM pqcaton_merge_absorptions`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("an unfiltered query should see one row: %d %v", n, err)
	}
	for _, s := range []string{
		`UPDATE pqcaton_merge_absorptions SET reason = 'x'`,
		`DELETE FROM pqcaton_merge_results`,
		`UPDATE pqcaton_merge_removals SET reason = 'x'`,
	} {
		if _, err := raw.Exec(ctx, s); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("%s: want permission denied, got %v", s, err)
		}
	}
	if _, err := raw.Exec(ctx, `INSERT INTO pqcaton_merge_absorptions
		(org, seq, node_id, observation_key, processing_key, ruleset, reproduced, reason, policy_sha256, snapshot_digest)
		VALUES ($1, 1, 'n', '', '', '', false, 'x', '', '')`, string(other)); err == nil {
		t.Fatal("writing a row of another organization should be refused")
	}

	rs := openPg(t, roleDSN(t, super, readerRole), mine)
	if _, err := w.absorber(rs, w.polB).Absorb(ctx, w.seqQ); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("the reader should not write: %v", err)
	}
	if r := rows(t, rs); len(r.Absorptions) != 1 {
		t.Fatalf("the reader reads its organization: %+v", r.Absorptions)
	}
}

// IC-MG15 — **표가 갖춰지지 않았는데 만들 수도 없으면 열지 않고, 무엇을 소유자로 돌려야 하는지 알린다.** 열이 빠진 옛 표도
// 갖춰지지 않은 것으로 센다. 이 연결이 실제로 보는 표(search_path)만 본다.
func TestIncompleteSchemaIsRefusedOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	schema := strings.ReplaceAll(string(uniqOrg("pqcaton_mg15")), "-", "_")
	admin, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	// 정리는 거꾸로 돈다: 스키마를 지운 다음에 풀을 닫는다(defer로 닫으면 정리 때 이미 닫혀 스키마가 남는다).
	t.Cleanup(admin.Close)
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); err != nil {
			t.Errorf("dropping the test schema %s: %v", schema, err)
		}
	})
	for _, s := range []string{
		`CREATE SCHEMA ` + schema,
		`CREATE TABLE ` + schema + `.pqcaton_merge_results (org TEXT NOT NULL)`,
		`GRANT USAGE ON SCHEMA ` + schema + ` TO ` + readerRole,
	} {
		if _, err := admin.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	dsn := roleDSN(t, super, readerRole)
	if strings.Contains(dsn, "?") {
		dsn += "&search_path=" + schema
	} else {
		dsn += "?search_path=" + schema
	}
	_, err = merge.NewPgStore(ctx, dsn, "acme")
	if err == nil {
		t.Fatal("an incomplete schema should not open")
	}
	msg := err.Error()
	if !strings.Contains(msg, "run this first as the owner") || !strings.Contains(msg, "pqcaton_merge_results") ||
		!strings.Contains(msg, "pqcaton_merge_removals") {
		t.Fatalf("the refusal should say what to run: %s", msg)
	}
}
