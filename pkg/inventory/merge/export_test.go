// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// SetFailpoint — 흡수 도중 실패를 끼운다(시험 전용).
func SetFailpoint(s Store, f func(step string) error) {
	switch x := s.(type) {
	case *MemStore:
		x.failpoint = f
	case *PgStore:
		x.failpoint = f
	}
}

// SetReadFile — 정책 파일을 읽는 함수를 바꿔 끼운다(시험 전용). 되돌리는 함수를 돌려준다.
func SetReadFile(f func(string) ([]byte, error)) (restore func()) {
	old := readFile
	readFile = f
	return func() { readFile = old }
}

// PreservedCounts — 보존한 원천 결과 · 스냅샷 원문의 수(시험 전용).
func PreservedCounts(ctx context.Context, s Store) (sources, snapshots int, err error) {
	switch x := s.(type) {
	case *MemStore:
		x.mu.Lock()
		defer x.mu.Unlock()
		return len(x.sources), len(x.snapshots), nil
	case *PgStore:
		err = x.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM pqcaton_merge_source_originals WHERE org=$1),
			(SELECT count(*) FROM pqcaton_merge_snapshot_originals WHERE org=$1)`, x.org).Scan(&sources, &snapshots)
		return sources, snapshots, err
	}
	return 0, 0, nil
}

// CorruptPreserved — 보존한 원천 결과 하나와 스냅샷 하나의 원문을 다른 바이트로 바꾼다(시험 전용). 표는 추가만 하므로 Postgres는
// 표 소유자 연결로 바꾼다.
func CorruptPreserved(ctx context.Context, s Store, src SourceID, digest string) error {
	other, err := encodeResult(&discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{CollectorId: "tampered"}})
	if err != nil {
		return err
	}
	switch x := s.(type) {
	case *MemStore:
		x.mu.Lock()
		defer x.mu.Unlock()
		m := x.sources[src]
		m.raw = other
		x.sources[src] = m
		x.snapshots[digest] = []byte(`{"id":"x","node_id":"x","ruleset_version":"x","findings":[],"edges":[]}`)
	case *PgStore:
		if _, err := x.pool.Exec(ctx, `UPDATE pqcaton_merge_source_originals SET result=$4 WHERE org=$1 AND hash_rule=$2 AND result_hash=$3`,
			x.org, src.HashRule, src.Hash, other); err != nil {
			return err
		}
		if _, err := x.pool.Exec(ctx, `UPDATE pqcaton_merge_snapshot_originals SET snapshot=$3 WHERE org=$1 AND digest=$2`,
			x.org, digest, []byte(`{"id":"x","node_id":"x","ruleset_version":"x","findings":[],"edges":[]}`)); err != nil {
			return err
		}
	}
	return nil
}

// AbsorbWithoutPreservation — 보존 자료 없이 흡수한다. 이 판 전에 흡수한 기록(「이력 필요」)을 흉내 낸다(시험 전용).
func AbsorbWithoutPreservation(ctx context.Context, a *Absorber, seq int64) error {
	obs, err := a.Ledger.Observation(seq)
	if err != nil {
		return err
	}
	in, err := a.input(obs)
	if err != nil {
		return err
	}
	in.Preserved = nil
	_, err = a.Store.Absorb(ctx, in)
	return err
}

// AsV027 — 메모리 기록 저장소의 v2 되돌림 관측을 pqcota v0.27.0이 만든 꼴로 바꾼다: 키는 직전 관측의 번호로 만든 v1이고 근거는
// FromSeq다. v0.28.0 상류는 v1 키를 더 만들지 않으므로, v0.27.0 이력에서 흡수한 기록을 시험에서 이렇게 만든다.
func AsV027(s Store) {
	x := s.(*MemStore)
	x.mu.Lock()
	defer x.mu.Unlock()
	seqOf := map[string]int64{}
	for _, o := range x.rows.Observations {
		seqOf[o.ObservationKey] = o.Seq
	}
	for i := range x.rows.Observations {
		o := &x.rows.Observations[i]
		if o.FromKey == "" {
			continue
		}
		o.FromSeq, o.FromKey = seqOf[o.FromKey], ""
		o.ObservationKey = history.ReturnObservationKey(history.ObservationKey(o.SourcesKey, o.ProcessingKey), o.FromSeq)
		for j := range x.rows.Absorptions {
			if x.rows.Absorptions[j].Seq == o.Seq {
				x.rows.Absorptions[j].ObservationKey = o.ObservationKey
			}
		}
	}
}
