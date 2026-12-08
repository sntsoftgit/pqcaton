// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package upstream_test

import (
	"context"
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// ledgerStore — 적재할 수 있고 원장을 읽을 수 있는 상류 저장소(메모리 · Postgres).
type ledgerStore interface {
	history.Store
	history.ObservationLedger
}

// provenanceResults — 식별을 견줄 결과 묶음. web-01은 같은 내용을 서명 필드만 다르게 두 번 보낸다(서명 필드에는 실제 서명이
// 아니라 시험 문자열을 넣는다. 서명 필드가 식별 계산에서 빠지는지만 본다).
// db-01은 수집 시각과 라이브러리가 다른 결과 둘이다.
func provenanceResults() []*discoveryv1.CollectionResult {
	web := result("web-01")
	signed := proto.Clone(web).(*discoveryv1.CollectionResult)
	signed.GetEnvelope().Signature = "ed25519:pqcaton-test"
	db1 := result("db-01")
	db2 := resultLibs("db-01", "libcrypto", "libgnutls")
	db2.GetEnvelope().CollectedAt = timestamppb.New(time.Unix(1700000300, 0).UTC())
	return []*discoveryv1.CollectionResult{web, signed, db1, db2}
}

// checkLedgerIDs — 결과를 st에 적재한 뒤, 노드마다 마지막 관측의 원천 결과 식별(원장에서 읽은 것)이 SourceOf로 계산한 것과
// 같은 집합인지 본다.
func checkLedgerIDs(t *testing.T, st ledgerStore) {
	t.Helper()
	results := provenanceResults()
	opts := ingest.IngestOptions{SnapshotPrefix: "s30", RulesetVersion: normalize.RulesetVersion, Store: st}
	if _, err := ingest.IngestWith(results, opts); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[upstream.SourceID]bool{}
	for _, r := range results {
		n := r.GetEnvelope().GetTargetNodeId()
		if want[n] == nil {
			want[n] = map[upstream.SourceID]bool{}
		}
		want[n][upstream.SourceOf(r)] = true
	}
	if len(want["web-01"]) != 1 {
		t.Fatalf("SourceOf gave two copies differing only in the signature field %d identities, want 1", len(want["web-01"]))
	}
	for n, ids := range want {
		obs, err := st.Observations(n)
		if err != nil || len(obs) == 0 {
			t.Fatalf("observations of %s: %v %v", n, obs, err)
		}
		srcs, err := st.ObservationSources(obs[len(obs)-1].Seq)
		if err != nil {
			t.Fatal(err)
		}
		var got, exp []string
		for _, s := range srcs {
			got = append(got, s.HashRule+" "+s.Hash)
			if sr, err := st.SourceResult(s.HashRule, s.Hash); err != nil || sr == nil {
				t.Errorf("%s: source result %s %s not found by its identity: %v", n, s.HashRule, s.Hash, err)
			}
		}
		for id := range ids {
			exp = append(exp, id.HashRule+" "+id.Hash)
		}
		sort.Strings(got)
		sort.Strings(exp)
		if len(got) != len(exp) {
			t.Fatalf("%s: the ledger links %v, SourceOf gives %v", n, got, exp)
		}
		for i := range got {
			if got[i] != exp[i] {
				t.Errorf("%s: the ledger links %v, SourceOf gives %v", n, got, exp)
				break
			}
		}
	}
}

// IC-S30 — **pqcaton이 계산한 원천 결과 식별은 상류가 적재해 원장에 둔 식별과 같다.** 규칙 이름이 상류 상수와 같고, 상류
// 적재(ingest.IngestWith) 뒤 노드마다 관측에 이어진 원천 결과의 (규칙, 해시)가 SourceOf로 계산한 집합과 같다. 서명 필드만
// 다른 두 사본(시험 문자열)은 하나다: 서명 필드가 식별 계산에서 빠짐을 확인한다. 메모리 저장소로 늘 재고, Postgres는 아래 시험이 잰다.
func TestSourceOfMatchesTheLedger(t *testing.T) {
	if history.ResultHashRule != upstream.SourceHashRule {
		t.Fatalf("upstream names its rule %q, SourceOf follows %q", history.ResultHashRule, upstream.SourceHashRule)
	}
	checkLedgerIDs(t, history.NewMemStore())
}

// IC-S30 (Postgres) — 같은 비교를 실제 pqcota Postgres 이력에서. PQCOTA_TEST_DSN이 있을 때만 돈다.
func TestSourceOfMatchesTheLedgerOnPostgres(t *testing.T) {
	dsn := os.Getenv("PQCOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("PQCOTA_TEST_DSN is not set: the Postgres ledger test is skipped")
	}
	org := "pqcaton-s30-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	st, err := history.NewPgStoreIn(context.Background(), dsn, org)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	checkLedgerIDs(t, st)
}
