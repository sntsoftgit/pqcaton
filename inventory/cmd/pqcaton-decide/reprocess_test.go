// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// unmatchedStore — 흡수를 v0.43.0이 맞는 정책 파일 없이 흡수한 꼴(no-matching-policy)로 쓴다. keep이 거짓이면 원문도 두지 않는다
// (v0.40.0 전의 흡수).
type unmatchedStore struct {
	memMerge
	keep bool
}

func (s unmatchedStore) Absorb(ctx context.Context, in *merge.AbsorbInput) (bool, error) {
	in.Absorption.Reproduced, in.Absorption.Reason = false, merge.ReasonNoPolicy
	in.Processing, in.Detections, in.UnknownExcluded = nil, nil, 0
	if !s.keep {
		in.Preserved = nil
	}
	return s.memMerge.Absorb(ctx, in)
}

const webDeclaration = `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`

// IC-MG159 — **재처리 명령과 확정 차단(이슈 #15 결정 3).** 재처리할 수 있는데 하지 않은 관측이 있으면 세션은 열리지만 확정하지 못하고
// 재처리를 안내한다. -dry-run은 기록 저장소를 조회 전용으로 열어 나눈 수만 적고 아무것도 쓰지 않는다. 재처리는 커밋 하나이고, 다시
// 돌리면 할 것이 없다. 재처리한 뒤 재검토하면 확정한다. 원문이 이력에만 있으면 재처리 명령은 absorb를 안내하고, absorb가 원문을 채우고
// 이어서 재처리한다. 이력을 열지 못하면 그렇게 적고 기록 저장소만으로 나눈다. 연결 설정이 없거나 조직이 어긋나면 읽지도 쓰지도 않는다.
func TestReprocessCommand(t *testing.T) {
	for _, keep := range []bool{true, false} {
		t.Run(map[bool]string{true: "originals kept", false: "originals in the history"}[keep], func(t *testing.T) {
			ctx := context.Background()
			led, st := absorbWorld(t)
			declPath := writeFile(t, "declaration.json", webDeclaration)
			ingestHost(t, led, "a", "node:ab12", "web-01.corp.example", 1700000100)
			kept := openAbsorbStore
			openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) {
				return unmatchedStore{memMerge{st}, keep}, nil
			}
			if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
				t.Fatal(err)
			}
			openAbsorbStore = kept
			state := func() *merge.Rows {
				t.Helper()
				r, err := st.Rows(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			before := state()

			path := openMergedFile(t, declPath, planned)
			if _, err := stdout(t, func() error { return closeSession(path, "", "local", "", "", "", declPath, "") }); !errors.Is(err, review.ErrMergeStale) ||
				!strings.Contains(err.Error(), "pqcaton-decide reprocess") {
				t.Fatalf("finalizing before reprocessing: %v", err)
			}

			var out bytes.Buffer
			openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) {
				t.Fatal("a dry run opened the record store for writing")
				return nil, nil
			}
			if err := reprocess(&out, "local", "", true); err != nil {
				t.Fatal(err)
			}
			openAbsorbStore = kept
			want := "1 · reprocessed from the original results kept"
			if !keep {
				want = "1 · the originals are only in the pqcota history: run pqcaton-decide absorb"
			}
			if got := out.String(); !strings.Contains(got, want) || !strings.Contains(got, "dry run: nothing was written") || !reflect.DeepEqual(state(), before) {
				t.Fatalf("dry run:\n%s", got)
			}

			out.Reset()
			if err := reprocess(&out, "local", "", false); err != nil {
				t.Fatal(err)
			}
			if keep {
				if !strings.Contains(out.String(), "reprocessed 1 observation(s) in one commit") {
					t.Fatalf("reprocess:\n%s", out.String())
				}
			} else {
				if !strings.Contains(out.String(), "nothing to reprocess") || !reflect.DeepEqual(state(), before) {
					t.Fatalf("reprocess without originals:\n%s", out.String())
				}
				out.Reset()
				if err := absorb(&out, declPath, nil, "local", ""); err != nil {
					t.Fatal(err)
				}
			}
			r := state()
			if last := r.Commits[len(r.Commits)-1]; last.Kind != merge.CommitReprocess {
				t.Fatalf("ledger %+v\n%s", r.Commits, out.String())
			}
			out.Reset()
			if err := reprocess(&out, "local", "", false); err != nil || !strings.Contains(out.String(), "nothing to reprocess") ||
				!strings.Contains(out.String(), "1 · already processed without a policy") || !reflect.DeepEqual(state(), r) {
				t.Fatalf("a second run: %v\n%s", err, out.String())
			}
			fresh := openMergedFile(t, declPath, planned)
			if _, err := stdout(t, func() error { return closeSession(fresh, "", "local", "", "", "", declPath, "") }); err != nil {
				t.Fatalf("finalizing after reprocessing: %v", err)
			}

			// 거절과 이력을 열지 못한 경우.
			openAbsorbHistory = func(string, string) (absorbHistory, error) {
				return nil, errors.New("dial postgres://u:s3cret@db:5432/x")
			}
			out.Reset()
			if err := reprocess(&out, "local", "", true); err != nil || !strings.Contains(out.String(), "the pqcota history could not be opened") ||
				strings.Contains(out.String(), "s3cret") {
				t.Fatalf("without the history: %v\n%s", err, out.String())
			}
			t.Setenv(upstream.DSNEnv, "")
			if err := reprocess(&out, "local", "", true); err != nil {
				t.Fatalf("the record store alone: %v", err)
			}
			if err := reprocess(&out, "local", "other", true); err == nil || !strings.Contains(err.Error(), "nothing was read or written") {
				t.Fatalf("another organization: %v", err)
			}
			t.Setenv(decision.DSNEnv, "")
			if err := reprocess(&out, "local", "", true); err == nil || !strings.Contains(err.Error(), decision.DSNEnv) {
				t.Fatalf("without the record store: %v", err)
			}
		})
	}
}

// IC-MG160 — **정책으로 걸러 적재한 이력의 자산은 관리로 바뀌어도 계획의 근거를 낼 수 없고, 정책 없이 한 번 다시 적재하면 낼 수 있다(이슈
// #15).** 상류 스냅샷에는 적재할 때 뺀 자산이 없으므로, 그 자산의 근거에는 스냅샷 지문이 없고 계획에 넣은 확정은 no-snapshot으로 막힌다.
// 걸러지지 않은 자산은 그대로 계획에 넣는다. 같은 결과를 정책 없이 다시 적재하고 흡수하면 그 스냅샷을 근거로 확정한다.
func TestEvidenceLeftOutOfTheLoadedSnapshotCannotBePlanned(t *testing.T) {
	led, _ := absorbWorld(t)
	declPath := writeFile(t, "declaration.json", webDeclaration)
	pol, err := merge.LoadPolicy(writeFile(t, "asset-scope.csv", "action,runtime,lib,app_key,note\nexclude,openssl,libssl*,*,vendored\n"))
	if err != nil {
		t.Fatal(err)
	}
	res := hostResult("node:ab12", "web-01.corp.example", 1700000100)
	res.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[` +
		`{"type":"cryptographic-asset","name":"libssl.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]},` +
		`{"type":"cryptographic-asset","name":"libcrypto.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}]}`)
	load := func(prefix string, p merge.Policy) {
		t.Helper()
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{res}, ingest.IngestOptions{SnapshotPrefix: prefix,
			RulesetVersion: normalize.RulesetVersion, Store: led, AssetPolicy: p.Policy}); err != nil {
			t.Fatal(err)
		}
		if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
			t.Fatal(err)
		}
	}
	missing := func(path string) []string {
		t.Helper()
		sf, err := review.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(sf.Items) != 2 {
			t.Fatalf("items %+v", sf.Items)
		}
		var out []string
		for _, m := range review.Pending(sf) {
			if m.Reason != decision.PlanNoSnapshot {
				t.Fatalf("pending %+v", m)
			}
			out = append(out, m.Subject)
		}
		return out
	}
	load("filtered", pol)
	path := openMergedFile(t, declPath, planned) // 정책 없이 읽는다: libssl도 관리다
	if got := missing(path); len(got) != 1 || !strings.Contains(got[0], "libssl") {
		t.Fatalf("missing snapshots %v", got)
	}
	if _, err := stdout(t, func() error { return closeSession(path, "", "local", "", "", "", declPath, "") }); err == nil ||
		!strings.Contains(err.Error(), "no pqcota snapshot") {
		t.Fatalf("a plan with libssl: %v", err)
	}
	load("whole", merge.Policy{})
	path = openMergedFile(t, declPath, planned)
	if got := missing(path); len(got) != 0 {
		t.Fatalf("after loading without a policy, missing %v", got)
	}
	if _, err := stdout(t, func() error { return closeSession(path, "", "local", "", "", "", declPath, "") }); err != nil {
		t.Fatalf("after loading without a policy: %v", err)
	}
	sf, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(sf.Items, func(it review.Item) bool { return it.Sources[0].SnapshotDigestV2 == "" }) {
		t.Fatalf("evidence without a stored v2 fingerprint: %+v", sf.Items)
	}
}
