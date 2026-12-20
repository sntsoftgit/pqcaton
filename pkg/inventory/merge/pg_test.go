// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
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
		`GRANT USAGE ON SEQUENCE pqcaton_merge_removals_seq_seq, pqcaton_merge_absorb_exclusions_seq_seq TO ` + writerRole,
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
		`CREATE TABLE ` + schema + `.pqcaton_merge_results (org TEXT NOT NULL, merge_seq BIGINT NOT NULL)`,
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
		!strings.Contains(msg, "pqcaton_merge_removals") || !strings.Contains(msg, "pqcaton_merge_absorb_exclusions") ||
		!errors.Is(err, merge.ErrSchemaNeedsOwner) {
		t.Fatalf("the refusal should say what to run: %s", msg)
	}
}

// IC-MG40 — **보고서는 머지 저장소를 조회 전용으로 연다(설계안 5.11 둘째 단계).** 조회 롤로 열어 머지 기반 보고서를 만들어도
// 행이 늘지 않고 표도 생기지 않는다. 조회 전용 핸들로 흡수하면 거절된다: 조회 롤은 권한으로, DDL · 쓰기 권한이 있는 슈퍼유저도
// 읽기 전용 트랜잭션으로 막힌다. 표가 갖춰지지 않은 곳에서는 만들지 않고 ErrSchemaNotReady로 멈춘다(DDL 권한이 있어도).
func TestReadOnlyOpenOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	mine := uniqOrg("mg40")
	w := newWorld(t, mine)
	mustAbsorb(t, w.absorber(openPg(t, super, mine), w.polB), w.seqP)

	admin, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	state := func() (rowsN, rels int) {
		t.Helper()
		for _, tb := range merge.TableNames() {
			var n int
			if err := admin.QueryRow(ctx, `SELECT count(*) FROM `+tb+` WHERE org = $1`, string(mine)).Scan(&n); err != nil {
				t.Fatal(err)
			}
			rowsN += n
		}
		if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_class WHERE relname LIKE 'pqcaton\_merge\_%'`).Scan(&rels); err != nil {
			t.Fatal(err)
		}
		return rowsN, rels
	}
	rows0, rels0 := state()

	for _, who := range []struct{ name, dsn string }{
		{"reader", roleDSN(t, super, readerRole)},
		{"superuser", super},
	} {
		ro, err := merge.OpenPgStoreReadOnly(ctx, who.dsn, mine)
		if err != nil {
			t.Fatalf("%s: %v", who.name, err)
		}
		d := decl.Declaration{Org: string(mine), Scope: []string{"web-01"}, Nodes: []decl.Node{{Name: "web-01"}}}
		r, err := report.BuildMerged(ctx, ro, w.led, d, w.polB.Policy)
		if err != nil {
			ro.Close()
			t.Fatalf("%s: building the merged report: %v", who.name, err)
		}
		if un := r.Unabsorbed()["web-01"]; len(un) != 1 || un[0] != w.seqQ {
			t.Fatalf("%s: the report shows the unabsorbed observation and does not absorb it: %v", who.name, un)
		}
		if _, err := w.absorber(ro, w.polB).Absorb(ctx, w.seqQ); err == nil {
			t.Fatalf("%s: a read-only handle should not absorb", who.name)
		}
		ro.Close()
		if n, rels := state(); n != rows0 || rels != rels0 {
			t.Fatalf("%s: rows %d → %d, merge relations %d → %d; reading must not write", who.name, rows0, n, rels0, rels)
		}
	}

	// 표가 갖춰지지 않은 스키마: 슈퍼유저로 열어도 만들지 않는다.
	schema := strings.ReplaceAll(string(uniqOrg("pqcaton_mg40")), "-", "_")
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`); err != nil {
			t.Errorf("dropping the test schema %s: %v", schema, err)
		}
	})
	for _, q := range []string{`CREATE SCHEMA ` + schema, `CREATE TABLE ` + schema + `.pqcaton_merge_results (org TEXT NOT NULL, merge_seq BIGINT NOT NULL)`} {
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	dsn := super
	if strings.Contains(dsn, "?") {
		dsn += "&search_path=" + schema
	} else {
		dsn += "?search_path=" + schema
	}
	if _, err := merge.OpenPgStoreReadOnly(ctx, dsn, mine); !errors.Is(err, merge.ErrSchemaNotReady) {
		t.Fatalf("an incomplete schema should be refused without creating anything: %v", err)
	}
	var tables, cols int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE schemaname = $1`, schema).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema = $1`, schema).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if tables != 1 || cols != 2 {
		t.Fatalf("opening for reading changed the schema: %d tables, %d columns", tables, cols)
	}
}
