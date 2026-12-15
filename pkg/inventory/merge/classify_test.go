// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// IC-MG92 — 기록 저장소의 분류. 원래 문구의 표 · 사용자 이름을 싣지 않는다.
func TestClassifyStore(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{fmt.Errorf("x: %w", context.DeadlineExceeded), "timed out"},
		{fmt.Errorf("x: %w", &pgconn.PgError{Code: "42501", Message: "permission denied for table secret_table"}), merge.ClassStoreNoPrivilege + " (SQLSTATE 42501)"},
		{&pgconn.PgError{Code: "53300", Message: "secret_user"}, "server error SQLSTATE 53300"},
		{errors.New("host=secret_host user=secret_user"), "connection or query failed"},
	} {
		if got := merge.ClassifyStore(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
	if strings.Contains(merge.ClassStoreNoPrivilege, "pqcota history") {
		t.Errorf("the record store is not the pqcota history: %s", merge.ClassStoreNoPrivilege)
	}
}

// brokenLedger — 고른 조회 하나만 실패하는 이력.
type brokenLedger struct {
	upLedger
	fail string
}

func (b brokenLedger) Observation(seq int64) (*history.Observation, error) {
	if b.fail == "observation" {
		return nil, errDown
	}
	return b.upLedger.Observation(seq)
}

func (b brokenLedger) ObservationSources(seq int64) ([]history.SourceResult, error) {
	if b.fail == "sources" {
		return nil, errDown
	}
	return b.upLedger.ObservationSources(seq)
}

func (b brokenLedger) SourceResult(rule, hash string) (*history.SourceResult, error) {
	if b.fail == "result" {
		return nil, errDown
	}
	return b.upLedger.SourceResult(rule, hash)
}

// IC-MG92 — 흡수와 제외가 이력을 읽다 실패하면 이력 조회 실패로 표시한다. 기록 저장소의 오류와 가릴 수 있어야 한다.
func TestHistoryReadFailuresAreMarked(t *testing.T) {
	led := ledgerIn(t, "mg92")
	ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
	s, err := merge.NewMemStore("mg92")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"observation", "sources", "result"} {
		_, err := (&merge.Absorber{Store: s, Ledger: brokenLedger{led, f}}).AbsorbNode(ctx, "web-01")
		if !errors.Is(err, merge.ErrQueryFailed) || !errors.Is(err, errDown) {
			t.Errorf("absorbing with a failing %s query: %v", f, err)
		}
	}
	if _, err := (&merge.Excluder{Store: s, Ledger: brokenLedger{led, "observation"}}).Preview(ctx, 1); !errors.Is(err, merge.ErrQueryFailed) {
		t.Errorf("excluding: %v", err)
	}
}

// IC-MG92 — **INSERT가 없는 계정으로 흡수하면 기록 저장소의 권한 오류다.** 이력 조회 실패로 표시하지 않고 아무것도 쓰지 않는다.
func TestStoreWriteWithoutPrivilegeOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	o := uniqOrg("mg92")
	led := ledgerIn(t, o)
	ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
	ro := openPg(t, roleDSN(t, super, readerRole), o)
	_, err := (&merge.Absorber{Store: ro, Ledger: led}).AbsorbNode(ctx, "web-01")
	if err == nil || errors.Is(err, merge.ErrQueryFailed) || merge.ClassifyStore(err) != merge.ClassStoreNoPrivilege+" (SQLSTATE 42501)" {
		t.Fatalf("absorbing without INSERT: %v", err)
	}
	if r := rows(t, ro); len(r.Absorptions) != 0 {
		t.Fatalf("something was written: %+v", r.Absorptions)
	}
}
