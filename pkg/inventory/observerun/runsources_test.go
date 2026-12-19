// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

func writeResult(t *testing.T, dir, name, node string, sec int64) (resultid.ID, string) {
	t.Helper()
	r := &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "jvm-collector",
		CollectedAt: timestamppb.New(time.Unix(sec, 0).UTC())}}
	raw, err := protojson.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return resultid.Of(r), hex.EncodeToString(sum[:])
}

// IC-MG64 — 실행 출처는 기록이 보증하는 결과만 잇는다: 끝난 실행, 자리에 적힌 지문과 같은 내용, 자리와 같은 노드. 지문이 없는 옛
// 기록과 끝나지 않은 실행은 잇지 않고 까닭을 알린다.
func TestRunSourcesFromTheRunRecord(t *testing.T) {
	dir := t.TempDir()
	if rs, skipped, err := RunSources(dir, nil); rs != nil || skipped != nil || err != nil {
		t.Fatalf("no run record means external results: %v %v %v", rs, skipped, err)
	}

	fresh, freshSHA := writeResult(t, dir, "app.json", "app", 1700000500)
	_, swappedSHA := writeResult(t, dir, "pay.json", "pay", 1700000500)
	writeResult(t, dir, "pay.json", "pay", 1700000600) // 실행 뒤 바뀐 새 파일
	_, strayedSHA := writeResult(t, dir, "mis.json", "other", 1700000500)
	carried, sha := writeResult(t, dir, "db.json", "db", 1700000100)
	writeResult(t, dir, "web.json", "web", 1700000100)
	started := time.Unix(1700000400, 0).UTC()
	m := runManifest{ID: "run-2", State: StateDone, Started: started, Files: []string{"app.json", "pay.json", "mis.json"}, Base: "run-1",
		Nodes: []runSlot{
			{Alias: "app", Node: "app", Files: []carryFile{{Name: "app.json", SHA256: freshSHA}}},
			{Alias: "pay", Node: "pay", Files: []carryFile{{Name: "pay.json", SHA256: swappedSHA}}},
			{Alias: "mis", Node: "mis", Files: []carryFile{{Name: "mis.json", SHA256: strayedSHA}}},
		},
		Carried: []runSlot{
			{Alias: "db", Node: "db", Run: "run-0", Files: []carryFile{{Name: "db.json", SHA256: sha}}},
			{Alias: "web", Node: "web", Files: []carryFile{{Name: "web.json", SHA256: "not-the-content"}}},
		}}
	write := func(m runManifest) {
		t.Helper()
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, currentMark), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(m)
	rs, skipped, err := RunSources(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 || len(skipped) != 3 {
		t.Fatalf("want two linked results and three skipped (changed new file, wrong node, changed carried file): %+v, skipped %v", rs, skipped)
	}
	got := map[string]string{}
	for _, r := range rs {
		if r.RunID != "run-2" || r.LinkedBy != LinkedByRecord || r.RunStartedNs != started.UnixNano() || r.FileSHA256 == "" {
			t.Fatalf("run source %+v", r)
		}
		got[r.Source.Hash] = r.CarriedFromRun
	}
	if got[fresh.Hash] != "" || got[carried.Hash] != "run-0" {
		t.Fatalf("fresh and carried runs: %v", got)
	}

	old := m
	old.Nodes = []runSlot{{Alias: "app", Node: "app"}}
	old.Carried = nil
	write(old)
	if rs, skipped, err := RunSources(dir, nil); err != nil || len(rs) != 0 || len(skipped) != 1 {
		t.Fatalf("an old record without digests must link nothing and say so: %+v %v %v", rs, skipped, err)
	}

	for _, st := range []State{StateIncomplete, StateFailed, StateRunning, ""} {
		unfinished := m
		unfinished.State = st
		write(unfinished)
		if rs, skipped, err := RunSources(dir, nil); err != nil || len(rs) != 0 || len(skipped) != 1 {
			t.Fatalf("a run in state %q must link nothing: %+v %v %v", st, rs, skipped, err)
		}
	}
}

// IC-MG97 — **실행 출처는 원장의 식별(v1 · v2)로 잇고, 원장 조회 실패와 내용 충돌은 일부만 잇지 않고 오류로 멈춘다.** 한 결과는 옛
// v1 행으로, 다른 결과는 v2 행으로 저장된 원장이면 각자 그 식별로 잇는다. 조회가 실패하면 ErrSourceLookup, 저장된 행의 내용이 다르면
// resultid.ErrConflict이고 어느 경우든 아무것도 돌려주지 않는다(앞 결과를 이미 골랐어도).
func TestRunSourcesFollowTheLedgerAndStopOnErrors(t *testing.T) {
	dir := t.TempDir()
	read := func(name string) *discoveryv1.CollectionResult {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		var r discoveryv1.CollectionResult
		if err := protojson.Unmarshal(raw, &r); err != nil {
			t.Fatal(err)
		}
		return &r
	}
	_, appSHA := writeResult(t, dir, "app.json", "app", 1700000500)
	_, dbSHA := writeResult(t, dir, "db.json", "db", 1700000500)
	app, db := read("app.json"), read("db.json")
	m := runManifest{ID: "run-3", State: StateDone, Files: []string{"app.json", "db.json"}, Nodes: []runSlot{
		{Alias: "app", Node: "app", Files: []carryFile{{Name: "app.json", SHA256: appSHA}}},
		{Alias: "db", Node: "db", Files: []carryFile{{Name: "db.json", SHA256: dbSHA}}},
	}}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, currentMark), b, 0o644); err != nil {
		t.Fatal(err)
	}

	rows := map[resultid.ID]*discoveryv1.CollectionResult{resultid.OfV1(app): app, resultid.Of(db): db}
	ledger := func(rule, hash string) (*history.SourceResult, error) {
		r, ok := rows[resultid.ID{HashRule: rule, Hash: hash}]
		if !ok {
			return nil, nil
		}
		return &history.SourceResult{HashRule: rule, Hash: hash, NodeID: r.GetEnvelope().GetTargetNodeId(), Result: r}, nil
	}
	rs, skipped, err := RunSources(dir, ledger)
	if err != nil || len(skipped) != 0 || len(rs) != 2 {
		t.Fatalf("mixed ledger: %+v %v %v", rs, skipped, err)
	}
	got := map[string]resultid.ID{}
	for _, r := range rs {
		got[r.NodeID] = resultid.ID{HashRule: r.Source.HashRule, Hash: r.Source.Hash}
	}
	if got["app"] != resultid.OfV1(app) || got["db"] != resultid.Of(db) {
		t.Errorf("linked %v, want app by its v1 row and db by its v2 row", got)
	}

	calls := 0
	failing := func(rule, hash string) (*history.SourceResult, error) {
		if calls++; calls > 2 { // 앞 결과(app)는 고른 뒤 db에서 실패한다
			return nil, errors.New("connection reset (postgres://secret@db)")
		}
		return ledger(rule, hash)
	}
	if rs, skipped, err := RunSources(dir, failing); !errors.Is(err, ErrSourceLookup) || rs != nil || skipped != nil {
		t.Errorf("a failing lookup: %v %v %v, want ErrSourceLookup and nothing linked", rs, skipped, err)
	}

	rows[resultid.Of(db)] = app // 같은 해시 자리에 다른 내용
	if rs, skipped, err := RunSources(dir, ledger); !errors.Is(err, resultid.ErrConflict) || rs != nil || skipped != nil {
		t.Errorf("a stored row with other content: %v %v %v, want ErrConflict and nothing linked", rs, skipped, err)
	}
}
