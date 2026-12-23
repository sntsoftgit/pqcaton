// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"slices"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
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

// PreservedCounts — 보존한 원천 결과 · 스냅샷 원문의 수(시험 전용). 스냅샷은 v1 칸과 v2 칸을 더한 수다.
func PreservedCounts(ctx context.Context, s Store) (sources, snapshots int, err error) {
	sources, v1, v2, err := PreservedSnapshotCounts(ctx, s)
	return sources, v1 + v2, err
}

// PreservedSnapshotCounts — 보존한 원천 결과의 수와, 스냅샷 원문을 v1 칸 · v2 칸으로 나눈 수(시험 전용).
func PreservedSnapshotCounts(ctx context.Context, s Store) (sources, v1, v2 int, err error) {
	switch x := s.(type) {
	case *MemStore:
		x.mu.Lock()
		defer x.mu.Unlock()
		return len(x.sources), len(x.snapshots), len(x.snapshotsV2), nil
	case *PgStore:
		err = x.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM pqcaton_merge_source_originals WHERE org=$1),
			(SELECT count(*) FROM pqcaton_merge_snapshot_originals WHERE org=$1),
			(SELECT count(*) FROM pqcaton_merge_snapshot_originals_v2 WHERE org=$1)`, x.org).Scan(&sources, &v1, &v2)
		return sources, v1, v2, err
	}
	return 0, 0, 0, nil
}

// SnapshotOf — 보존한 관측의 스냅샷 원문. 저장된 v2가 있으면 v2 칸, 없으면 v1 칸에서 읽는다(시험 전용).
func SnapshotOf(ctx context.Context, s Store, po PreservedObservation) (*history.Snapshot, error) {
	if po.SnapshotDigestV2 != "" {
		m, err := s.PreservedSnapshotsV2(ctx, []string{po.SnapshotDigestV2})
		return m[po.SnapshotDigestV2], err
	}
	m, err := s.PreservedSnapshots(ctx, []string{po.SnapshotDigest})
	return m[po.SnapshotDigest], err
}

// CorruptPreserved — 보존한 원천 결과 하나와 스냅샷 하나의 원문을 다른 바이트로 바꾼다(시험 전용). 스냅샷은 v1 칸의 digest와
// v2 칸의 digest 양쪽에서 바꾼다(없는 칸은 그대로다). 표는 추가만 하므로 Postgres는 표 소유자 연결로 바꾼다.
func CorruptPreserved(ctx context.Context, s Store, src SourceID, digest string) error {
	bad := []byte(`{"id":"x","node_id":"x","ruleset_version":"x","findings":[],"edges":[]}`)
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
		if _, ok := x.snapshots[digest]; ok {
			x.snapshots[digest] = bad
		}
		if _, ok := x.snapshotsV2[digest]; ok {
			x.snapshotsV2[digest] = bad
		}
	case *PgStore:
		if _, err := x.pool.Exec(ctx, `UPDATE pqcaton_merge_source_originals SET result=$4 WHERE org=$1 AND hash_rule=$2 AND result_hash=$3`,
			x.org, src.HashRule, src.Hash, other); err != nil {
			return err
		}
		for _, table := range []string{"pqcaton_merge_snapshot_originals", "pqcaton_merge_snapshot_originals_v2"} {
			if _, err := x.pool.Exec(ctx, `UPDATE `+table+` SET snapshot=$3 WHERE org=$1 AND digest=$2`, x.org, digest, bad); err != nil {
				return err
			}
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

// RestoreInputOf — 보존한 관측 하나로 만든 상류 복원 입력과 빠진 까닭(시험 전용).
func RestoreInputOf(ctx context.Context, s Store, po PreservedObservation) (history.RestoreInput, string, error) {
	r, err := s.Rows(ctx)
	if err != nil {
		return history.RestoreInput{}, "", err
	}
	return (&Restorer{Store: s}).input(ctx, r, po)
}

// WithoutLedger — 장부 칸(Head · Commits · 행 순번)을 뺀 사본. 쓰기가 다른 표를 건드리지 않았는지 견줄 때 쓴다(시험 전용).
func WithoutLedger(r *Rows) *Rows {
	c := *r
	c.Head, c.Commits, c.seq = 0, nil, rowSeqs{}
	return &c
}

// AbsorbV043 — v0.43.0이 하던 대로 흡수한다(시험 전용). 정책 없음과 pols 가운데 관측의 처리 조건을 되풀이하는 것으로 판정한 값을 검출에
// 적고, 하나도 맞지 않으면 no-matching-policy로 처리하지 않는다. 처리 연결은 남기지 않는다. keep이 거짓이면 원문도 보존하지
// 않는다(v0.39.0까지의 기록).
func AbsorbV043(ctx context.Context, a *Absorber, seq int64, keep bool, pols ...Policy) (Absorption, error) {
	obs, err := a.Ledger.Observation(seq)
	if err != nil {
		return Absorption{}, err
	}
	in, err := a.input(obs)
	if err != nil {
		return Absorption{}, err
	}
	in.v043, in.UnknownExcluded = true, 0
	if !keep {
		in.Preserved = nil
	}
	judge := func(pk string, pol Policy) {
		for i := range in.Processing {
			in.Processing[i].ProcessingKey = pk
		}
		in.Detections = judgedAt(in.Detections, pk, pol.Policy)
	}
	switch {
	case in.Absorption.Reason == ReasonLegacy:
		judge(LegacyProcessingKey, Policy{})
	case in.Absorption.Reproduced:
		pols = append([]Policy{{}}, pols...)
		i := slices.IndexFunc(pols, func(p Policy) bool {
			return normalize.ProcessingKey(obs.RulesetVersion, obs.NodeID, p.Policy) == obs.ProcessingKey
		})
		if i < 0 {
			in.Absorption.Reproduced, in.Absorption.Reason = false, ReasonNoPolicy
			in.Processing, in.Detections = nil, nil
			break
		}
		in.Absorption.PolicySHA256 = pols[i].SHA256
		judge(obs.ProcessingKey, pols[i])
	}
	_, err = a.Store.Absorb(ctx, in)
	return in.Absorption, err
}

// CommitKindList — 장부 표의 검사가 받는 종류(시험 전용).
const CommitKindList = commitKindList
