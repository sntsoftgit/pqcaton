// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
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
	// Reprocess — 이미 흡수한 관측들을 정책 없이 처리한 기록을 **한 트랜잭션으로** 더한다(이슈 #15). 이미 있는 행은 그대로 두고, 새로
	// 이은 관측 수를 돌려준다. 더할 것이 없으면 장부에 줄이 남지 않는다. 흡수하지 않은 관측이 섞여 있으면 ErrInvalid이고 아무것도
	// 쓰지 않는다.
	Reprocess(ctx context.Context, items []ReprocessItem) (int, error)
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
	// PreservedSources — 보존한 원천 결과 원문(이슈 #9). 보존하지 않은 것은 결과에 들지 않는다. 원문을 다시 계산한 식별이 기록과
	// 다르면 ErrPreservedCorrupt다.
	PreservedSources(ctx context.Context, ids []SourceID) (map[SourceID]PreservedSource, error)
	// PreservedSnapshots — 보존한 스냅샷(내용 지문 → 스냅샷). 보존하지 않은 것은 결과에 들지 않는다. 내용 지문이 다르면
	// ErrPreservedCorrupt다.
	PreservedSnapshots(ctx context.Context, digests []string) (map[string]*history.Snapshot, error)
	// PreservedSnapshotsV2 — 보존한 스냅샷 가운데 저장된 v2 지문이 있던 것(v2 → 스냅샷, v0.41.0). v1이 같고 v2가 다른 스냅샷은
	// [Store.PreservedSnapshots]에서 한 칸으로 접히므로, 관측에 저장된 v2가 있으면 이것으로 읽는다. 다시 계산한 v2가 다르면 오류다.
	PreservedSnapshotsV2(ctx context.Context, digests []string) (map[string]*history.Snapshot, error)
	// RecordEpoch — 이력 복원의 번호 짝을 남긴다(이슈 #9 요구 6). 같은 Base의 기록이 있으면 짝을 더한다. 같은 번호에 다른 짝이면
	// ErrInvalid다.
	RecordEpoch(ctx context.Context, e Epoch) error
	// ActivatePolicy — 정책을 활성화한 기록을 더한다(이슈 #15). 원문까지 활성 정책과 같으면 아무것도 쓰지 않고 그 기록과 false를 돌려준다.
	// 이미 활성화 기록이 있는데 다른 정책을 채택하면(ActivatedAdopt) ErrPolicyAdopted다. 머지 기록과 커밋 장부는 바뀌지 않는다.
	ActivatePolicy(ctx context.Context, in ActivationInput) (PolicyActivation, bool, error)
	// PolicyActivations — 활성화 기록 전부, 차례대로. 마지막 것이 활성 정책이다. 보통은 [Active]를 쓴다.
	PolicyActivations(ctx context.Context) ([]PolicyActivation, error)
	// PolicyOriginal — 원문의 SHA-256으로 정책 파일의 바이트를 읽는다. 없으면 ErrPreservedCorrupt다.
	PolicyOriginal(ctx context.Context, sha string) ([]byte, error)
	// PinFinalization — 확정한 판정의 정책 · 관리 여부 · 근거를 고정한다(이슈 #15 결정 8). 활성 정책이 in의 것과 다르면 ErrActivePolicyChanged이고
	// 아무것도 쓰지 않는다. 같은 고정 기록이 이미 있으면 그것을 돌려준다. **고정만으로 확정된 것이 아니다**: 확정은 파일의 영수증이 정한다.
	PinFinalization(ctx context.Context, in FinalizationInput) (Finalization, error)
	// Finalizations — 세션 하나의 고정 기록 전부, 쓴 차례대로. 영수증이 없는 것도 든다. 확정의 것만 읽으려면 [FinalizationOf]를 쓴다.
	Finalizations(ctx context.Context, sessionID string) ([]Finalization, error)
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
	// 보존한 원문(이슈 #9). Postgres와 같은 저장 꼴(바이트)로 두어 읽을 때 같은 검사를 거친다.
	sources   map[SourceID]memSource
	snapshots map[string][]byte
	// snapshotsV2 — 저장된 v2 지문이 있는 스냅샷의 원문(v0.41.0). v1이 같고 v2가 다른 스냅샷이 한 칸으로 접히지 않는다.
	snapshotsV2 map[string][]byte
	// policies · activations — 활성 정책의 원문과 기록(이슈 #15).
	policies    map[string][]byte
	activations []PolicyActivation
	// finalizations — 확정 고정(이슈 #15).
	finalizations []memFinalization
}

// snapKey — 보존할 스냅샷 원문의 자리: v1 지문 칸이거나 v2 지문 칸.
type snapKey struct {
	digest string
	v2     bool
}

type memSource struct {
	meta PreservedSource // Result 없이
	raw  []byte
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
	if err := matchSeq(m.org, &m.rows, in.Absorption.Seq, in.identity()); err != nil {
		return false, err
	}
	for _, a := range m.rows.Absorptions {
		if a.Seq == in.Absorption.Seq {
			// 이미 흡수됨. 보존 자료가 없던 기록이면(「이력 필요」) 이것만 채운다.
			if in.Preserved != nil && !slices.ContainsFunc(m.rows.Observations, func(o PreservedObservation) bool { return o.Seq == a.Seq }) {
				obs, srcs, snaps, err := m.stage(in.Preserved)
				if err != nil {
					return false, err
				}
				m.commitPreserved(obs, srcs, snaps)
				m.commit(CommitPreserve)
			}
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
		Processed:       slices.Clone(m.rows.Processed),

		AbsorbExclusions: m.rows.AbsorbExclusions,
		Observations:     m.rows.Observations,
		Epochs:           m.rows.Epochs,
		Head:             m.rows.Head,
		Commits:          m.rows.Commits,
		seq:              m.rows.seq.clone(),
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
			next.addProcessing(in.Processing)
			return m.fail("processing")
		},
		func() error {
			next.addDetections(in.Detections)
			if l := in.link(); l != nil {
				next.Processed = append(next.Processed, *l)
			}
			return m.fail("detections")
		},
	}
	var (
		pobs   []PreservedObservation
		psrcs  map[SourceID]memSource
		psnaps map[snapKey][]byte
	)
	steps = append(steps, func() error {
		if in.Preserved == nil {
			return nil
		}
		var err error
		if pobs, psrcs, psnaps, err = m.stage(in.Preserved); err != nil {
			return err
		}
		return m.fail("preserved")
	})
	for _, step := range steps {
		if err := step(); err != nil {
			return false, err
		}
	}
	m.rows = next
	m.commitPreserved(pobs, psrcs, psnaps)
	m.commit(CommitAbsorb)
	return true, nil
}

func (r *Rows) addProcessing(ps []ProcessingRecord) {
	for _, p := range ps {
		if !slices.ContainsFunc(r.Processing, func(x ProcessingRecord) bool {
			return x.Source == p.Source && x.ProcessingKey == p.ProcessingKey
		}) {
			r.Processing = append(r.Processing, p)
		}
	}
}

func (r *Rows) addDetections(ds []DetectionRecord) {
	for _, d := range ds {
		if !slices.ContainsFunc(r.Detections, func(x DetectionRecord) bool { return sameDetection(x, d) }) {
			r.Detections = append(r.Detections, cloneDetection(d))
		}
	}
}

// Reprocess — Store.
func (m *MemStore) Reprocess(_ context.Context, items []ReprocessItem) (int, error) {
	if err := validateReprocess(items); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := Rows{Processing: slices.Clone(m.rows.Processing), Detections: slices.Clone(m.rows.Detections), Processed: slices.Clone(m.rows.Processed)}
	n := 0
	for _, it := range items {
		i := slices.IndexFunc(m.rows.Absorptions, func(a Absorption) bool { return a.Seq == it.Link.Seq })
		if i < 0 {
			return 0, notAbsorbed(it.Link.Seq)
		}
		var sources []SourceID
		for _, s := range m.rows.AbsorbedSources {
			if s.Seq == it.Link.Seq {
				sources = append(sources, s.Source)
			}
		}
		if err := checkReprocess(it, m.rows.Absorptions[i], sources); err != nil {
			return 0, err
		}
		if slices.ContainsFunc(next.Processed, func(x ProcessedObservation) bool {
			return x.Seq == it.Link.Seq && x.ProcessingKey == it.Link.ProcessingKey
		}) {
			continue
		}
		next.addProcessing(it.Processing)
		if err := m.fail("processing"); err != nil {
			return 0, err
		}
		next.addDetections(it.Detections)
		if err := m.fail("detections"); err != nil {
			return 0, err
		}
		next.Processed = append(next.Processed, it.Link)
		n++
	}
	m.rows.Processing, m.rows.Detections, m.rows.Processed = next.Processing, next.Detections, next.Processed
	m.commit(CommitReprocess)
	return n, nil
}

func notAbsorbed(seq int64) error {
	return invalid("observation %d is not absorbed, so there is nothing to reprocess", seq)
}

// stage — 보존 자료를 저장 꼴로 만든다. 아직 쓰지 않는다. 잠금을 잡은 채 부른다.
func (m *MemStore) stage(p *Preservation) ([]PreservedObservation, map[SourceID]memSource, map[snapKey][]byte, error) {
	srcs := map[SourceID]memSource{}
	for _, s := range p.Sources {
		if _, ok := m.sources[s.Source]; ok {
			continue // 같은 내용은 한 번만
		}
		raw, err := encodeResult(s.Result)
		if err != nil {
			return nil, nil, nil, err
		}
		meta := s
		meta.Result = nil
		srcs[s.Source] = memSource{meta: meta, raw: raw}
	}
	snaps := map[snapKey][]byte{}
	if p.Snapshot != nil {
		raw, err := encodeSnapshot(p.Snapshot)
		if err != nil {
			return nil, nil, nil, err
		}
		// 저장된 v2가 있는 스냅샷은 v2 칸에만 둔다. v1 칸은 v1이 같고 v2가 다른 스냅샷을 하나로 접으므로, v2가 없는
		// 스냅샷(상류 v0.29.0 전)만 쓴다. 섞으면 v2 없는 관측이 v1 칸에서 다른 스냅샷을 읽는다.
		if v2 := p.Observation.SnapshotDigestV2; v2 != "" {
			if _, ok := m.snapshotsV2[v2]; !ok {
				snaps[snapKey{digest: v2, v2: true}] = raw
			}
		} else if _, ok := m.snapshots[p.Observation.SnapshotDigest]; !ok {
			snaps[snapKey{digest: p.Observation.SnapshotDigest}] = raw
		}
	}
	return []PreservedObservation{clonePreserved(p.Observation)}, srcs, snaps, nil
}

// commitPreserved — stage한 것을 쓴다. 잠금을 잡은 채 부른다.
func (m *MemStore) commitPreserved(obs []PreservedObservation, srcs map[SourceID]memSource, snaps map[snapKey][]byte) {
	if m.sources == nil {
		m.sources, m.snapshots, m.snapshotsV2 = map[SourceID]memSource{}, map[string][]byte{}, map[string][]byte{}
	}
	m.rows.Observations = append(m.rows.Observations, obs...)
	for k, v := range srcs {
		m.sources[k] = v
	}
	for k, v := range snaps {
		if k.v2 {
			m.snapshotsV2[k.digest] = v
		} else {
			m.snapshots[k.digest] = v
		}
	}
}

func (m *MemStore) PreservedSources(_ context.Context, ids []SourceID) (map[SourceID]PreservedSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[SourceID]PreservedSource{}
	for _, id := range ids {
		s, ok := m.sources[id]
		if !ok {
			continue
		}
		r, err := decodeResult(id, s.raw)
		if err != nil {
			return nil, err
		}
		ps := s.meta
		ps.Result = r
		out[id] = ps
	}
	return out, nil
}

func (m *MemStore) PreservedSnapshots(_ context.Context, digests []string) (map[string]*history.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]*history.Snapshot{}
	for _, d := range digests {
		raw, ok := m.snapshots[d]
		if !ok {
			continue
		}
		s, err := decodeSnapshot(d, raw)
		if err != nil {
			return nil, err
		}
		out[d] = s
	}
	return out, nil
}

func (m *MemStore) PreservedSnapshotsV2(_ context.Context, digests []string) (map[string]*history.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]*history.Snapshot{}
	for _, d := range digests {
		raw, ok := m.snapshotsV2[d]
		if !ok {
			continue
		}
		s, err := decodeSnapshotV2(d, raw)
		if err != nil {
			return nil, err
		}
		out[d] = s
	}
	return out, nil
}

// clonePreserved — 보존 메타의 깊은 사본.
func clonePreserved(o PreservedObservation) PreservedObservation {
	o.Attempts = slices.Clone(o.Attempts)
	for i := range o.Attempts {
		o.Attempts[i].Sources = slices.Clone(o.Attempts[i].Sources)
		for j := range o.Attempts[i].Sources {
			o.Attempts[i].Sources[j].Receipts = slices.Clone(o.Attempts[i].Sources[j].Receipts)
		}
	}
	return o
}

func (m *MemStore) fail(step string) error {
	if m.failpoint == nil {
		return nil
	}
	return m.failpoint(step)
}

// commit — 쓰기 뒤에 부른다(잠금을 잡은 채). 순번이 없는 행이 이 쓰기가 더한 행이다. 하나라도 있으면 다음 순번을 매기고 장부에 한 줄을
// 더한다. 없으면 아무것도 하지 않는다(이슈 #13: 아무것도 더하지 않은 쓰기는 장부에 남지 않는다).
func (m *MemStore) commit(kind CommitKind) int64 {
	seq := m.rows.Head + 1
	n := m.rows.stampNew(seq, slices.Collect(maps.Keys(m.sources)), slices.Collect(maps.Keys(m.snapshots)),
		slices.Collect(maps.Keys(m.snapshotsV2)))
	return m.appendCommit(kind, n)
}

func (m *MemStore) appendCommit(kind CommitKind, n int) int64 {
	if n == 0 {
		return 0
	}
	m.rows.Head++
	m.rows.Commits = append(slices.Clone(m.rows.Commits), CommitRecord{Seq: m.rows.Head, Kind: kind, RowsAdded: n, At: time.Now().UTC()})
	return m.rows.Head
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
	m.commit(CommitRunSource)
	return n, nil
}

func (m *MemStore) AppendRemoval(_ context.Context, r Removal) (Removal, error) {
	if r.replayAt != 0 {
		return Removal{}, ErrReplayReadOnly
	}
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
	if r.Action == ActionCancel {
		m.commit(CommitRemovalCancel)
	} else {
		m.commit(CommitRemoval)
	}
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
	if x.Action == ExclusionCancel {
		m.commit(CommitExclusionCancel)
	} else {
		m.commit(CommitExclusion)
	}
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

// RecordEpoch — Store.
func (m *MemStore) RecordEpoch(_ context.Context, e Epoch) error {
	if err := e.validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, was := range m.rows.Epochs {
		if was.Base == e.Base {
			got, err := mergeEpoch(was, e)
			if err != nil {
				return err
			}
			m.rows.Epochs[i] = got
			m.appendCommit(CommitEpoch, len(got.Pairs)-len(was.Pairs))
			return nil
		}
	}
	e = cloneEpoch(e)
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	m.rows.Epochs = append(m.rows.Epochs, e)
	m.appendCommit(CommitEpoch, len(e.Pairs))
	return nil
}

// copyRows — 잠금을 잡은 채 부른다.
func (m *MemStore) copyRows() *Rows {
	out := &Rows{
		Results:         make([]ResultRecord, 0, len(m.rows.Results)),
		Processing:      slices.Clone(m.rows.Processing),
		Processed:       slices.Clone(m.rows.Processed),
		Absorptions:     slices.Clone(m.rows.Absorptions),
		AbsorbedSources: slices.Clone(m.rows.AbsorbedSources),
		RunSources:      slices.Clone(m.rows.RunSources),
	}
	for _, r := range m.rows.Results {
		out.Results = append(out.Results, cloneResult(r))
	}
	for _, d := range m.rows.Detections {
		out.Detections = append(out.Detections, cloneDetection(d))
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
	for _, e := range m.rows.Epochs {
		out.Epochs = append(out.Epochs, cloneEpoch(e))
	}
	for _, o := range m.rows.Observations {
		out.Observations = append(out.Observations, clonePreserved(o))
	}
	for id := range m.sources {
		out.PreservedSourceIDs = append(out.PreservedSourceIDs, id)
	}
	for d := range m.snapshots {
		out.PreservedSnapshotDigests = append(out.PreservedSnapshotDigests, d)
	}
	for d := range m.snapshotsV2 {
		out.PreservedSnapshotDigestsV2 = append(out.PreservedSnapshotDigestsV2, d)
	}
	out.Head, out.Commits, out.seq = m.rows.Head, slices.Clone(m.rows.Commits), m.rows.seq.clone()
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

// cloneDetection — 깊은 사본.
func cloneDetection(d DetectionRecord) DetectionRecord {
	d.PolicyInput = d.PolicyInput.clone()
	return d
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
	slices.SortFunc(r.Processed, func(a, b ProcessedObservation) int {
		return cmp.Or(cmp.Compare(a.Seq, b.Seq), cmp.Compare(a.ProcessingKey, b.ProcessingKey))
	})
	slices.SortFunc(r.RunSources, func(a, b RunSource) int {
		return cmp.Or(cmp.Compare(a.RunID, b.RunID), cmpSource(a.Source, b.Source))
	})
	slices.SortFunc(r.Removals, func(a, b Removal) int { return cmp.Compare(a.Seq, b.Seq) })
	slices.SortFunc(r.AbsorbExclusions, func(a, b AbsorbExclusion) int { return cmp.Compare(a.Seq, b.Seq) })
	slices.SortFunc(r.Observations, func(a, b PreservedObservation) int { return cmp.Compare(a.Seq, b.Seq) })
	slices.SortFunc(r.PreservedSourceIDs, cmpSource)
	slices.Sort(r.PreservedSnapshotDigests)
	slices.Sort(r.PreservedSnapshotDigestsV2)
	slices.SortFunc(r.Epochs, func(a, b Epoch) int { return cmp.Compare(a.Base, b.Base) })
}
