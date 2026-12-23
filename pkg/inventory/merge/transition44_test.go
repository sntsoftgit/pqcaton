// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// asV043SQL — schema의 머지 표를 v0.43.0의 꼴로 되돌리는 문장. 앞 판의 꼴로 쓴 기록([merge.AbsorbV043])만 있어야 한다.
func asV043SQL(schema string) []string {
	det, com := schema+".pqcaton_merge_detections", schema+".pqcaton_merge_commits"
	return []string{
		`DROP TABLE ` + schema + `.pqcaton_merge_finalizations, ` + schema + `.pqcaton_merge_processed_observations, ` + schema + `.pqcaton_merge_policy_activations, ` + schema +
			`.pqcaton_merge_policy_originals`,
		`ALTER TABLE ` + det + ` DROP COLUMN policy_input`,
		`ALTER TABLE ` + det + ` RENAME COLUMN managed_at_absorb TO managed`,
		`ALTER TABLE ` + det + ` ALTER COLUMN managed SET NOT NULL`,
		`ALTER TABLE ` + com + ` RENAME COLUMN row_count TO rows_added`,
		`ALTER TABLE ` + com + ` DROP CONSTRAINT pqcaton_merge_commits_kind_check`,
		`ALTER TABLE ` + com + ` ADD CONSTRAINT pqcaton_merge_commits_kind_check CHECK (kind IN ('absorb', 'preserve', 'removal',
			'removal-cancel', 'exclusion', 'exclusion-cancel', 'run-source', 'epoch', 'transition'))`,
	}
}

// madeByV044 — v0.43.0에는 없던 표.
func madeByV044(table string) bool {
	return table == "pqcaton_merge_processed_observations" || table == merge.FinalizationTable || strings.HasPrefix(table, "pqcaton_merge_policy_")
}

// IC-MG154 — **v0.42.0 · v0.43.0의 표는 표 소유자가 이름만 바꾸어 전환하고, 그 뒤 옛 판의 조회와 쓰기는 모두 막힌다(이슈 #15 결정 3).**
// 전환하기 전에는 이 판이 열지 않고 prepare-store를 안내한다. 소유자가 아니면 거절하고 아무것도 바뀌지 않는다. 전환해도 기록과 머지는
// 같고, 두 번째 전환은 바꿀 것이 없다. v0.43.0이 검출을 읽는 문장과, 장부 종류마다 줄을 넣는 문장이 모두 실패한다. 그 뒤 재처리한다.
// 실제 앞 판의 코드로 한 확인은 이 시험에 들지 않는다.
func TestTransitionFromV043OnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	admin, err := pgxpool.New(ctx, super)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	exec := func(q string) {
		t.Helper()
		if _, err := admin.Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '` + ownerRole + `') THEN
		CREATE ROLE ` + ownerRole + ` LOGIN PASSWORD '` + rolePass + `'; END IF; END $$`)
	exec(`ALTER ROLE ` + ownerRole + ` NOSUPERUSER NOBYPASSRLS`)
	schema := strings.ReplaceAll(string(uniqOrg("pqcaton_mg154")), "-", "_")
	t.Cleanup(func() { admin.Exec(ctx, `DROP SCHEMA IF EXISTS `+schema+` CASCADE`) }) //nolint:errcheck
	exec(`CREATE SCHEMA ` + schema)
	in := func(dsn string) string {
		return dsn + map[bool]string{true: "&", false: "?"}[strings.Contains(dsn, "?")] + "search_path=" + schema
	}

	o := uniqOrg("mg154")
	led, a := ledgerIn(t, o), policyFile(t, ruleSSL)
	s := openPg(t, in(super), o)
	ingestUnder(t, led, "a", a, opensslResult("web-01", 1700000100, "libcrypto", "libssl"), netResult("web-01", 1700000100, "10.0.0.2", 5432))
	absorbV043(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "web-01"), true, a)
	before, was := rows(t, s), buildWith(t, s, led, a)
	for _, q := range asV043SQL(schema) {
		exec(q)
	}
	exec(`GRANT USAGE, CREATE ON SCHEMA ` + schema + ` TO ` + ownerRole)
	exec(`GRANT USAGE ON SCHEMA ` + schema + ` TO ` + writerRole)
	for _, tb := range merge.TableNames() {
		if !madeByV044(tb) {
			exec(`ALTER TABLE ` + schema + `.` + tb + ` OWNER TO ` + ownerRole)
			exec(`GRANT SELECT, INSERT ON ` + schema + `.` + tb + ` TO ` + writerRole)
		}
	}

	refused := func() {
		t.Helper()
		if _, err := merge.NewPgStore(ctx, in(super), o); !errors.Is(err, merge.ErrSchemaNeedsTransition) || !strings.Contains(err.Error(), "prepare-store") {
			t.Fatalf("opening the earlier tables: %v", err)
		}
		if _, err := merge.OpenPgStoreReadOnly(ctx, in(super), o); !errors.Is(err, merge.ErrSchemaNeedsTransition) {
			t.Fatalf("opening the earlier tables for reading: %v", err)
		}
	}
	refused()
	if _, err := merge.Transition(ctx, in(roleDSN(t, super, writerRole))); !errors.Is(err, merge.ErrTransitionOwner) {
		t.Fatalf("a role that does not own the tables: %v", err)
	}
	refused()
	rep, err := merge.Transition(ctx, in(roleDSN(t, super, ownerRole)))
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Converted || !slices.Equal(rep.Tables, []string{"pqcaton_merge_commits", "pqcaton_merge_detections"}) || len(rep.Orgs) != 0 {
		t.Fatalf("transition %+v", rep)
	}
	if again, err := merge.Transition(ctx, in(roleDSN(t, super, ownerRole))); err != nil || again.Converted {
		t.Fatalf("a second transition: %+v %v", again, err)
	}
	s = openPg(t, in(super), o)
	if !reflect.DeepEqual(rows(t, s), before) {
		t.Fatal("the transition changed the records")
	}
	if v := buildWith(t, s, led, a); v.Version != was.Version || !slices.Equal(judged(v), judged(was)) {
		t.Fatal("the transition changed the merge")
	}

	// 옛 판의 문장. 쓰기는 어느 종류든 같은 트랜잭션의 끝에서 장부에 줄을 넣는다.
	raw := rawConn(t, in(super), string(o))
	if _, err := raw.Exec(ctx, `SELECT hash_rule, managed FROM pqcaton_merge_detections WHERE org=$1`, string(o)); err == nil ||
		!strings.Contains(err.Error(), `"managed" does not exist`) {
		t.Fatalf("reading the detections as v0.43.0 did: %v", err)
	}
	for _, k := range merge.CommitKinds() {
		if _, err := raw.Exec(ctx, `INSERT INTO pqcaton_merge_commits (org, seq, kind, rows_added) VALUES ($1,99,$2,1)`, string(o), string(k)); err == nil ||
			!strings.Contains(err.Error(), `"rows_added" of relation`) {
			t.Fatalf("%s: writing the ledger as v0.43.0 did: %v", k, err)
		}
		if _, err := raw.Exec(ctx, `BEGIN; INSERT INTO pqcaton_merge_commits (org, seq, kind, row_count) VALUES ('`+string(o)+`',99,'`+string(k)+`',1); ROLLBACK`); err != nil {
			t.Fatalf("%s: this release cannot write it: %v", k, err)
		}
	}
	if n, err := merge.Reprocess(ctx, s); err != nil || n != 1 {
		t.Fatalf("reprocessed %d: %v", n, err)
	}
	if v := buildWith(t, s, led, merge.Policy{}); management(t, v, libssl) != merge.ManagementManaged {
		t.Fatalf("libssl without a policy: %s", management(t, v, libssl))
	}
}

// IC-MG155 — 장부 표의 검사가 받는 종류는 CommitKinds와 같다. 종류를 더하면서 한쪽만 고치면 실패한다.
func TestCommitKindsMatchTheTable(t *testing.T) {
	var want []string
	for _, k := range merge.CommitKinds() {
		want = append(want, fmt.Sprintf("'%s'", k))
	}
	if merge.CommitKindList != strings.Join(want, ", ") {
		t.Fatalf("the table takes %s, CommitKinds is %v", merge.CommitKindList, want)
	}
}

// IC-MG156 — **앞 판에서 확정한 세션의 근거는 재처리한 뒤에도 그대로 되짚는다(이슈 #15).** 세션이 고정한 처리 조건은 그때의 상류 처리
// 조건이고, 그 기록은 남아 있다. 정책을 바꾸어 읽어도 그 근거의 식별 · 관측 번호 · 수집 시각이 같다.
func TestJudgedEvidenceOfAnEarlierReleaseSurvivesReprocessing(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			led, s := p.open(t, "mg156")
			ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
			absorbV043(t, &merge.Absorber{Store: s, Ledger: led}, lastSeq(t, led, "web-01"), true)
			v := build(t, s, led)
			e := item(t, v.Merged, libssl).Evidence[0]
			if merge.IsUnfilteredKey(e.Detection.ProcessingKey) {
				t.Fatal("the record is not of an earlier release")
			}
			refs := review.JudgedRefs(review.Item{Sources: []review.EvidenceSource{{FindingID: e.Detection.Summary.FindingID,
				Fingerprint: e.Detection.Summary.Fingerprint, SourceNodeID: e.Detection.NodeID, Result: e.Detection.Source.String(),
				ProcessingKey: e.Detection.ProcessingKey, Observations: e.Observations}}})
			then := v.Judged(refs)
			if len(then) != 1 || len(then[0].Records) != 1 {
				t.Fatalf("then %+v", then)
			}
			if n, err := merge.Reprocess(ctx, s); err != nil || n != 1 {
				t.Fatalf("%d %v", n, err)
			}
			for _, pol := range []merge.Policy{{}, policyFile(t, ruleSSL)} {
				now := buildWith(t, s, led, pol).Judged(refs)
				if len(now) != 1 || len(now[0].Records) != 1 || now[0].Unpinned || now[0].Mismatch {
					t.Fatalf("now %+v", now)
				}
				a, b := then[0].Records[0], now[0].Records[0]
				if a.Detection.Source != b.Detection.Source || a.Detection.ProcessingKey != b.Detection.ProcessingKey ||
					a.Detection.Summary != b.Detection.Summary || !slices.Equal(a.Observations, b.Observations) || a.CollectedAtNs != b.CollectedAtNs {
					t.Fatalf("the evidence changed: then %+v, now %+v", a, b)
				}
			}
		})
	}
}
