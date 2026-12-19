// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
)

// Store — 머지 기록 저장소. 핸들 하나가 조직 하나다(판정 저장소와 같다). 다른 조직의 기록은 이 핸들로
// 읽을 수도 쓸 수도 없다.
type Store interface {
	Org() org.ID
	// Absorb — 관측 하나의 행을 **한 트랜잭션으로** 쓴다. 흡수 기록이 이미 있으면 아무것도 쓰지 않고
	// false를 돌려준다(이미 흡수됨). 그보다 먼저, 같은 번호의 흡수 기록이나 유효한 제외가 다른 관측의 것이면
	// ErrHistoryMismatch이고 아무것도 쓰지 않는다. 반영 제외가 유효하면 ErrObservationExcluded이고 아무것도 쓰지 않는다. 공유 행(결과 · 처리 · 검출 · 흡수한 원천 결과)은 있으면 그대로 둔다.
	// 실패하면 이 흡수의 행은 하나도 남지 않는다.
	Absorb(ctx context.Context, in *AbsorbInput) (bool, error)
	// LinkRunSources — 실행 출처를 쓴다. 이미 있는 (실행, 원천 결과)는 그대로 두고, 새로 쓴 수를 돌려준다.
	LinkRunSources(ctx context.Context, rs []RunSource) (int, error)
	// AppendRemoval — 제거 · 제거 취소를 더하고 순번과 기록 시각을 채워 돌려준다. 취소는 유효한 제거
	// 하나에만, 한 번만 걸린다.
	AppendRemoval(ctx context.Context, r Removal) (Removal, error)
	// ExcludeObservation — 노드 node의 잠금을 잡고, 그 안에서 읽은 기록으로 judge가 만든 제외를 한 트랜잭션으로 더한다. judge가
	// 오류를 내거나, 대상을 이미 흡수했거나 이미 제외했으면 아무것도 쓰지 않는다. 같은 노드의 흡수와 겹치지 않는다.
	ExcludeObservation(ctx context.Context, node string, judge func(*Rows) (AbsorbExclusion, error)) (AbsorbExclusion, error)
	// CancelExclusion — 제외 기록 seq를 취소하는 기록을 더한다. 제외 하나에 한 번만 걸린다.
	CancelExclusion(ctx context.Context, seq int64, operator, reason string) (AbsorbExclusion, error)
	// Rows — 이 조직의 기록 전부를 한 시점에서 읽는다. 순서는 정해져 있다(sortRows).
	Rows(ctx context.Context) (*Rows, error)
}

// stamped — 메모리 저장소가 매기는 반영 시각(Postgres의 created_at에 해당). 흡수하는 쪽이 넣은 값은 덮는다.
func stamped(a Absorption) Absorption {
	a.AbsorbedAt = time.Now().UTC()
	return a
}

// MemStore — 메모리 구현. 단위 시험에 쓴다. 파일 구현은 두지 않는다(설계안 5.9).
type MemStore struct {
	mu        sync.Mutex
	org       org.ID
	rows      Rows
	removeSeq int64
	exclSeq   int64
	failpoint func(step string) error // 시험이 흡수 도중 실패를 끼운다
}

// NewMemStore — 조직을 지정해 연다. 조직 없이는 열리지 않는다(org.ErrEmpty).
func NewMemStore(o org.ID) (*MemStore, error) {
	if o == "" {
		return nil, org.ErrEmpty
	}
	return &MemStore{org: o}, nil
}

func (m *MemStore) Org() org.ID { return m.org }

func (m *MemStore) Absorb(_ context.Context, in *AbsorbInput) (bool, error) {
	if err := in.Validate(); err != nil {
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := matchSeq(m.org, &m.rows, in.Absorption.Seq, in.Absorption.identity()); err != nil {
		return false, err
	}
	for _, a := range m.rows.Absorptions {
		if a.Seq == in.Absorption.Seq {
			return false, nil
		}
	}
	if excludedSeq(&m.rows, in.Absorption.Seq) {
		return false, fmt.Errorf("%w (observation %d)", ErrObservationExcluded, in.Absorption.Seq)
	}
	// 사본에 쓰고 끝까지 가면 바꿔 끼운다. 중간에 실패하면 사본을 버린다 - 트랜잭션과 같은 결과다.
	next := Rows{
		Results:         slices.Clone(m.rows.Results),
		Processing:      slices.Clone(m.rows.Processing),
		Detections:      slices.Clone(m.rows.Detections),
		Absorptions:     append(slices.Clone(m.rows.Absorptions), stamped(in.Absorption)),
		AbsorbedSources: slices.Clone(m.rows.AbsorbedSources),
		RunSources:      m.rows.RunSources,
		Removals:        m.rows.Removals,

		AbsorbExclusions: m.rows.AbsorbExclusions,
	}
	steps := []func() error{
		func() error {
			for _, s := range in.Sources {
				if !slices.Contains(next.AbsorbedSources, AbsorbedSource{Seq: in.Absorption.Seq, Source: s}) {
					next.AbsorbedSources = append(next.AbsorbedSources, AbsorbedSource{Seq: in.Absorption.Seq, Source: s})
				}
			}
			return m.fail("sources")
		},
		func() error {
			for _, r := range in.Results {
				if !slices.ContainsFunc(next.Results, func(x ResultRecord) bool { return x.Source == r.Source }) {
					next.Results = append(next.Results, cloneResult(r))
				}
			}
			return m.fail("results")
		},
		func() error {
			for _, p := range in.Processing {
				if !slices.ContainsFunc(next.Processing, func(x ProcessingRecord) bool {
					return x.Source == p.Source && x.ProcessingKey == p.ProcessingKey
				}) {
					next.Processing = append(next.Processing, p)
				}
			}
			return m.fail("processing")
		},
		func() error {
			for _, d := range in.Detections {
				if !slices.ContainsFunc(next.Detections, func(x DetectionRecord) bool { return sameDetection(x, d) }) {
					next.Detections = append(next.Detections, d)
				}
			}
			return m.fail("detections")
		},
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return false, err
		}
	}
	m.rows = next
	return true, nil
}

func (m *MemStore) fail(step string) error {
	if m.failpoint == nil {
		return nil
	}
	return m.failpoint(step)
}

func (m *MemStore) LinkRunSources(_ context.Context, rs []RunSource) (int, error) {
	for i := range rs {
		if err := validateRunSource(&rs[i]); err != nil {
			return 0, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range rs {
		if slices.ContainsFunc(m.rows.RunSources, func(x RunSource) bool { return x.RunID == r.RunID && x.Source == r.Source }) {
			continue
		}
		m.rows.RunSources = append(m.rows.RunSources, r)
		n++
	}
	return n, nil
}

func (m *MemStore) AppendRemoval(_ context.Context, r Removal) (Removal, error) {
	if err := validateRemoval(&r); err != nil {
		return Removal{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.Action == ActionCancel {
		i := slices.IndexFunc(m.rows.Removals, func(x Removal) bool { return x.Seq == r.CancelOf })
		if i < 0 || m.rows.Removals[i].Action != ActionRemove {
			return Removal{}, ErrCancelTarget
		}
		if slices.ContainsFunc(m.rows.Removals, func(x Removal) bool { return x.Action == ActionCancel && x.CancelOf == r.CancelOf }) {
			return Removal{}, ErrAlreadyCancelled
		}
		// 취소는 대상의 항목을 그대로 든다 - 읽는 쪽이 대상을 다시 찾지 않아도 무엇의 취소인지 안다.
		t := m.rows.Removals[i]
		r.Kind, r.ItemKey, r.NodeID = t.Kind, t.ItemKey, t.NodeID
		r.Scope, r.LatestNs = nil, 0
	}
	m.removeSeq++
	r.Seq = m.removeSeq
	r.At = time.Now().UTC()
	r.Scope = cloneScope(r.Scope)
	m.rows.Removals = append(m.rows.Removals, r)
	r.Scope = cloneScope(r.Scope) // 돌려주는 값도 저장한 것과 따로다
	return r, nil
}

// cloneScope — 제거 범위의 깊은 사본. 근거마다 고정한 대상 관측(Observations)까지 복사해, 넘긴 입력 · 돌려준 값 · 읽은 행을
// 바꿔도 저장한 기록은 그대로다.
func cloneScope(s []DetectionRef) []DetectionRef {
	out := slices.Clone(s)
	for i := range out {
		out[i].Observations = slices.Clone(out[i].Observations)
	}
	return out
}

func (m *MemStore) ExcludeObservation(_ context.Context, node string, judge func(*Rows) (AbsorbExclusion, error)) (AbsorbExclusion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rows := m.copyRows()
	x, err := judge(rows)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	if err := checkExclusion(m.org, &x, node, &m.rows); err != nil {
		return AbsorbExclusion{}, err
	}
	return m.appendExclusion(x), nil
}

func (m *MemStore) CancelExclusion(_ context.Context, seq int64, operator, reason string) (AbsorbExclusion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := AbsorbExclusion{Action: ExclusionCancel, CancelOf: seq, Operator: operator, Reason: reason}
	if err := validateExclusion(&c); err != nil {
		return AbsorbExclusion{}, err
	}
	i := slices.IndexFunc(m.rows.AbsorbExclusions, func(x AbsorbExclusion) bool { return x.Seq == seq })
	if i < 0 || m.rows.AbsorbExclusions[i].Action != ExclusionExclude {
		return AbsorbExclusion{}, ErrExclusionCancelTarget
	}
	if slices.ContainsFunc(m.rows.AbsorbExclusions, func(x AbsorbExclusion) bool {
		return x.Action == ExclusionCancel && x.CancelOf == seq
	}) {
		return AbsorbExclusion{}, ErrExclusionCancelled
	}
	return m.appendExclusion(cancelRecord(m.rows.AbsorbExclusions[i], operator, reason)), nil
}

func (m *MemStore) appendExclusion(x AbsorbExclusion) AbsorbExclusion {
	m.exclSeq++
	x.Seq, x.At = m.exclSeq, time.Now().UTC()
	m.rows.AbsorbExclusions = append(m.rows.AbsorbExclusions, cloneExclusion(x))
	return cloneExclusion(x)
}

// checkExclusion — judge가 만든 제외를 쓰기 직전에 본다. judge가 무엇을 보았든 저장소가 한 번 더 본다.
func checkExclusion(o org.ID, x *AbsorbExclusion, node string, rows *Rows) error {
	if x.Action != ExclusionExclude || x.NodeID != node {
		return invalid("an exclusion of node %s was written under the lock of node %s", x.NodeID, node)
	}
	if err := validateExclusion(x); err != nil {
		return err
	}
	return checkExcludable(o, rows, x)
}

func (m *MemStore) Rows(_ context.Context) (*Rows, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.copyRows(), nil
}

// copyRows — 잠금을 잡은 채 부른다.
func (m *MemStore) copyRows() *Rows {
	out := &Rows{
		Results:         make([]ResultRecord, 0, len(m.rows.Results)),
		Processing:      slices.Clone(m.rows.Processing),
		Detections:      slices.Clone(m.rows.Detections),
		Absorptions:     slices.Clone(m.rows.Absorptions),
		AbsorbedSources: slices.Clone(m.rows.AbsorbedSources),
		RunSources:      slices.Clone(m.rows.RunSources),
	}
	for _, r := range m.rows.Results {
		out.Results = append(out.Results, cloneResult(r))
	}
	for _, r := range m.rows.Removals {
		r.Scope = cloneScope(r.Scope)
		if len(r.Scope) == 0 {
			r.Scope = nil
		}
		out.Removals = append(out.Removals, r)
	}
	for _, x := range m.rows.AbsorbExclusions {
		out.AbsorbExclusions = append(out.AbsorbExclusions, cloneExclusion(x))
	}
	sortRows(out)
	return out
}

// cloneResult — 사본. 빈 목록은 nil로 맞춘다(Postgres는 빈 배열로 돌려준다) - 두 구현의 행을 그대로 견주게 한다.
func cloneResult(r ResultRecord) ResultRecord {
	r.CoveredLayers = emptyNil(slices.Clone(r.CoveredLayers))
	r.MissingLayers = emptyNil(slices.Clone(r.MissingLayers))
	r.NodeNames = emptyNil(slices.Clone(r.NodeNames))
	return r
}

func emptyNil(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func sameDetection(a, b DetectionRecord) bool {
	return a.Source == b.Source && a.ProcessingKey == b.ProcessingKey && a.Kind == b.Kind && a.ItemKey == b.ItemKey &&
		a.EvidenceID == b.EvidenceID
}

func cmpSource(a, b SourceID) int {
	return cmp.Or(cmp.Compare(a.HashRule, b.HashRule), cmp.Compare(a.Hash, b.Hash))
}

// sortRows — 저장소마다 같은 순서로 돌려준다. 두 구현의 결과를 그대로 견줄 수 있게 한다.
func sortRows(r *Rows) {
	slices.SortFunc(r.Results, func(a, b ResultRecord) int { return cmpSource(a.Source, b.Source) })
	slices.SortFunc(r.Processing, func(a, b ProcessingRecord) int {
		return cmp.Or(cmpSource(a.Source, b.Source), cmp.Compare(a.ProcessingKey, b.ProcessingKey))
	})
	slices.SortFunc(r.Detections, func(a, b DetectionRecord) int {
		return cmp.Or(cmpSource(a.Source, b.Source), cmp.Compare(a.ProcessingKey, b.ProcessingKey),
			cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ItemKey, b.ItemKey), cmp.Compare(a.EvidenceID, b.EvidenceID))
	})
	slices.SortFunc(r.Absorptions, func(a, b Absorption) int { return cmp.Compare(a.Seq, b.Seq) })
	slices.SortFunc(r.AbsorbedSources, func(a, b AbsorbedSource) int {
		return cmp.Or(cmp.Compare(a.Seq, b.Seq), cmpSource(a.Source, b.Source))
	})
	slices.SortFunc(r.RunSources, func(a, b RunSource) int {
		return cmp.Or(cmp.Compare(a.RunID, b.RunID), cmpSource(a.Source, b.Source))
	})
	slices.SortFunc(r.Removals, func(a, b Removal) int { return cmp.Compare(a.Seq, b.Seq) })
	slices.SortFunc(r.AbsorbExclusions, func(a, b AbsorbExclusion) int { return cmp.Compare(a.Seq, b.Seq) })
}
