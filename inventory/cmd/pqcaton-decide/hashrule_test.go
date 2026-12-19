// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

// v1Ledger — pqcota v0.26.0까지의 원장처럼 원천 결과를 v1 규칙으로 저장하는 메모리 원장. 상류 적재가 넘기는 v1 해시(HashV1)를
// 식별로 쓴다. 지금 상류로는 v1 행을 만들 수 없어 옛 판이 남긴 원장을 이렇게 흉내 낸다.
type v1Ledger struct{ *history.MemStore }

func (l v1Ledger) AppendObservation(s *history.Snapshot, in history.ObservationInput) (history.ObservationRef, error) {
	for i := range in.Sources {
		src := &in.Sources[i]
		src.HashRule, src.Hash, src.HashV1 = history.ResultHashRuleV1, src.HashV1, ""
	}
	in.Sources, _ = history.NormalizeSources(in.Sources) // 식별이 바뀌었으니 상류가 요구하는 순서로 다시 정렬한다
	return l.MemStore.AppendObservation(s, in)
}

func ingestInto(t *testing.T, st history.Store, prefix string, rs ...*discoveryv1.CollectionResult) {
	t.Helper()
	if _, err := ingest.IngestWith(rs, ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: st}); err != nil {
		t.Fatal(err)
	}
}

// runFolder — 결과 둘과 끝난 실행 기록을 든 결과 폴더.
func runFolder(t *testing.T, node string, rs ...*discoveryv1.CollectionResult) string {
	t.Helper()
	dir := t.TempDir()
	var files []string
	for i, r := range rs {
		raw, err := protojson.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		name := "r" + string(rune('0'+i)) + ".json"
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		files = append(files, `{"name":"`+name+`","sha256":"`+hex.EncodeToString(sum[:])+`"}`)
	}
	m := `{"id":"run-h","state":"done","nodes":[{"alias":"web","node":"` + node + `","files":[` + strings.Join(files, ",") + `]}]}`
	if err := os.WriteFile(filepath.Join(dir, ".pqcaton-run"), []byte(m), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// IC-MG98 — **옛 v1 원장 · 새 v2 원장 · 둘이 섞인 원장에서 흡수 · 작업 폴더 판정 · 실행 출처가 같은 식별을 쓴다.** 결과 둘을 v1로만,
// v2로만, 하나는 v1로 저장된 뒤 둘을 함께 적재해(상류가 v1 행에 잇는다) 섞인 관측으로 적재한다. 흡수한 결과 기록, 작업 폴더의
// 결과(모두 저장됨, 노드는 적재됨), 결과 폴더의 실행 출처가 모두 원장의 식별(v1 · v2 · 섞임)과 같다.
func TestHashRulesThroughAbsorbWorkFolderAndRunSources(t *testing.T) {
	const node = "node:ab12"
	r1 := hostResult(node, "web-01.corp.example", 1700000100)
	r2 := hostResult(node, "web-01.corp.example", 1700000200)
	r2.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset",` +
		`"name":"libcrypto.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}]}`)
	for _, c := range []struct {
		name   string
		load   func(led *history.MemStore)
		r1, r2 resultid.ID
	}{
		{"v1 only", func(led *history.MemStore) { ingestInto(t, v1Ledger{led}, "a", r1, r2) }, resultid.OfV1(r1), resultid.OfV1(r2)},
		{"v2 only", func(led *history.MemStore) { ingestInto(t, led, "a", r1, r2) }, resultid.Of(r1), resultid.Of(r2)},
		{"mixed", func(led *history.MemStore) {
			ingestInto(t, v1Ledger{led}, "a", r1)
			ingestInto(t, led, "b", r1, r2)
		}, resultid.OfV1(r1), resultid.Of(r2)},
	} {
		t.Run(c.name, func(t *testing.T) {
			led, st := absorbWorld(t)
			c.load(led)
			decl := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
			dir := runFolder(t, node, r1, r2)
			var out bytes.Buffer
			if err := absorbWith(&out, decl, nil, "local", "", dir); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			want := []merge.SourceID{{HashRule: c.r1.HashRule, Hash: c.r1.Hash}, {HashRule: c.r2.HashRule, Hash: c.r2.Hash}}
			slices.SortFunc(want, func(a, b merge.SourceID) int { return strings.Compare(a.HashRule+a.Hash, b.HashRule+b.Hash) })
			sorted := func(ids []merge.SourceID) []merge.SourceID {
				slices.SortFunc(ids, func(a, b merge.SourceID) int { return strings.Compare(a.HashRule+a.Hash, b.HashRule+b.Hash) })
				return slices.Compact(ids)
			}

			rows, err := st.Rows(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			var absorbed, linked []merge.SourceID
			for _, r := range rows.Results {
				absorbed = append(absorbed, r.Source)
			}
			for _, r := range rows.RunSources {
				linked = append(linked, r.Source)
			}
			if got := sorted(absorbed); !slices.Equal(got, want) {
				t.Errorf("absorbed results %v, want %v", got, want)
			}
			if got := sorted(linked); !slices.Equal(got, want) {
				t.Errorf("run sources %v, want %v\n%s", got, want, out.String())
			}

			nodes, skipped, err := merge.WorkFolderDir(led, dir, nil)
			if err != nil || len(skipped) != 0 || len(nodes) != 1 {
				t.Fatalf("work folder: %+v %v %v", nodes, skipped, err)
			}
			n := nodes[0]
			var work []merge.SourceID
			for _, w := range n.Results {
				if !w.Stored {
					t.Errorf("work folder result %v is not reported stored", w.Source)
				}
				work = append(work, w.Source)
			}
			if got := sorted(work); !slices.Equal(got, want) {
				t.Errorf("work folder results %v, want %v", got, want)
			}
			if n.Status != merge.LoadLoaded {
				t.Errorf("work folder status %q, want loaded", n.Status)
			}
		})
	}
}

// failingV2Sources — v2 규칙의 원천 결과 조회만 실패하는 이력. 원장이 v1 행만 가지면 흡수는 저장된 규칙(v1)으로 읽어 지나가고,
// 실행 출처를 잇는 식별 선택([resultid.Resolve])은 v2 행부터 찾으므로 거기서 처음 실패한다.
type failingV2Sources struct{ memHistory }

func (f failingV2Sources) SourceResult(rule, hash string) (*history.SourceResult, error) {
	if rule == history.ResultHashRule {
		return nil, errors.New("connection reset by postgres://pqcaton:secret@db.internal")
	}
	return f.memHistory.SourceResult(rule, hash)
}

// IC-MG99 — **흡수 명령은 실행 출처를 잇다가 원장 조회가 실패하면 일부만 잇지 않고 멈추며, 이미 끝난 흡수 범위를 밝힌다.** v1 행만
// 가진 원장에서 흡수 조회는 성공하고 실행 출처의 조회(v2 행부터 찾는다)만 실패한다. 흡수는 끝나 출력에 센 수가 적히고 기록이
// 남는다. 명령은 오류이고 문구가 「위에 센 관측은 썼다 · 실행 출처는 하나도 잇지 않았다」를 말한다. 연결 정보는 문구에 없다. 실행
// 출처 기록은 생기지 않는다.
func TestAbsorbStopsWhenRunSourceLookupFails(t *testing.T) {
	const node = "node:ab12"
	led, st := absorbWorld(t)
	r1 := hostResult(node, "web-01.corp.example", 1700000100)
	ingestInto(t, v1Ledger{led}, "a", r1)
	decl := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	dir := runFolder(t, node, r1)
	openAbsorbHistory = func(_, _ string) (absorbHistory, error) { return failingV2Sources{memHistory{led}}, nil }
	var out bytes.Buffer
	err := absorbWith(&out, decl, nil, "local", "", dir)
	if err == nil {
		t.Fatalf("a failing source lookup ended in success:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "total: 1 newly absorbed") {
		t.Errorf("the absorption did not finish before linking run sources:\n%s", out.String())
	}
	msg := err.Error()
	for _, want := range []string{"linking run sources stopped", "the observations counted above were written", "no run source was linked"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not say %q", msg, want)
		}
	}
	if strings.Contains(msg, "secret") || strings.Contains(msg, "postgres://") || strings.Contains(out.String(), "secret") {
		t.Errorf("error %q or output carries connection details", msg)
	}
	rows, rerr := st.Rows(context.Background())
	if rerr != nil || len(rows.Results) == 0 || len(rows.RunSources) != 0 {
		t.Errorf("records: %d result(s), run sources %+v, %v; want the absorbed results and no run source", len(rows.Results), rows.RunSources, rerr)
	}
}
