// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// 커밋 장부(이슈 #13). 머지 기록을 실제로 더한 트랜잭션마다 한 줄이고, 순번은 조직 안에서 1부터 빈틈 없이 커밋 순서를 따른다.
// 순번 N이 보이면 N보다 작은 순번은 모두 이미 보인다. 같은 트랜잭션이 쓴 행은 모두 같은 순번을 갖는다.

// CommitKind — 장부 줄의 종류. 그 트랜잭션이 실제로 더한 행에서 정한다.
type CommitKind string

const (
	CommitAbsorb          CommitKind = "absorb"           // 흡수 기록을 더했다
	CommitPreserve        CommitKind = "preserve"         // 이미 흡수한 관측의 보존 자료만 채웠다
	CommitRemoval         CommitKind = "removal"          // 항목 제거
	CommitRemovalCancel   CommitKind = "removal-cancel"   // 제거 취소
	CommitExclusion       CommitKind = "exclusion"        // 관측 반영 제외
	CommitExclusionCancel CommitKind = "exclusion-cancel" // 반영 제외 취소
	CommitRunSource       CommitKind = "run-source"       // 실행 출처 연결
	CommitEpoch           CommitKind = "epoch"            // 이력 복원의 번호 짝
	CommitTransition      CommitKind = "transition"       // 전환 시점: 그 전의 기록 전부(그 전의 순서는 기록되지 않음)
	CommitReprocess       CommitKind = "reprocess"        // 이미 흡수한 관측을 보존 원문으로 정책 없이 다시 처리했다(이슈 #15)
)

// CommitKinds — 장부 줄의 종류 전부. 표의 검사와, 옛 판의 쓰기를 종류마다 막는지 보는 시험이 이것을 쓴다.
func CommitKinds() []CommitKind {
	return []CommitKind{CommitAbsorb, CommitPreserve, CommitRemoval, CommitRemovalCancel, CommitExclusion, CommitExclusionCancel,
		CommitRunSource, CommitEpoch, CommitTransition, CommitReprocess}
}

// CommitRecord — 장부 한 줄.
type CommitRecord struct {
	Seq       int64
	Kind      CommitKind
	RowsAdded int       // 이 순번으로 더한 행 수(전환 줄은 그 조직의 기존 행 수)
	At        time.Time // 기록 시각. 사람이 읽는 값이고 순서를 정하는 데는 쓰지 않는다
}

// ErrReplayReadOnly — 재현한 머지(또는 그것으로 만든 보고서 · 항목)로 쓰려 했다. 재현한 머지는 열람 전용이다(이슈 #13 요구 5).
var ErrReplayReadOnly = errors.New("a replayed merge is read-only: sessions, rereviews, removals and absorbing take the latest merge only")

// ErrReplaySeq — 재현할 순번이 장부에 없다.
var ErrReplaySeq = errors.New("no such point in the commit ledger")

type procKey struct {
	source SourceID
	pk     string
}

type detKey struct {
	source   SourceID
	pk       string
	kind     ItemKind
	itemKey  string
	evidence string
}

type runKey struct {
	run    string
	source SourceID
}

type linkKey struct {
	seq int64
	pk  string
}

// rowSeqs — 행마다 그 행을 더한 장부 순번. 0은 전환 전의 행이다(전환 칸에 속한다). 없는 키도 0으로 본다.
type rowSeqs struct {
	results         map[SourceID]int64
	processing      map[procKey]int64
	detections      map[detKey]int64
	absorptions     map[int64]int64
	absorbedSources map[AbsorbedSource]int64
	processed       map[linkKey]int64
	runSources      map[runKey]int64
	removals        map[int64]int64
	exclusions      map[int64]int64
	observations    map[int64]int64
	fingerprints    map[int64]int64 // 저장된 v2 지문 행(Postgres). 없으면 관측 행과 같은 순번으로 본다
	sources         map[SourceID]int64
	snapshots       map[string]int64
	snapshotsV2     map[string]int64
}

func (s *rowSeqs) init() {
	if s.results != nil {
		return
	}
	*s = rowSeqs{
		results: map[SourceID]int64{}, processing: map[procKey]int64{}, detections: map[detKey]int64{},
		absorptions: map[int64]int64{}, absorbedSources: map[AbsorbedSource]int64{}, runSources: map[runKey]int64{},
		processed: map[linkKey]int64{},
		removals:  map[int64]int64{}, exclusions: map[int64]int64{}, observations: map[int64]int64{}, fingerprints: map[int64]int64{},
		sources: map[SourceID]int64{}, snapshots: map[string]int64{}, snapshotsV2: map[string]int64{},
	}
}

func (s rowSeqs) clone() rowSeqs {
	if s.results == nil {
		return rowSeqs{}
	}
	return rowSeqs{
		results: maps.Clone(s.results), processing: maps.Clone(s.processing), detections: maps.Clone(s.detections),
		absorptions: maps.Clone(s.absorptions), absorbedSources: maps.Clone(s.absorbedSources), runSources: maps.Clone(s.runSources),
		removals: maps.Clone(s.removals), exclusions: maps.Clone(s.exclusions), observations: maps.Clone(s.observations),
		fingerprints: maps.Clone(s.fingerprints), sources: maps.Clone(s.sources), snapshots: maps.Clone(s.snapshots),
		snapshotsV2: maps.Clone(s.snapshotsV2), processed: maps.Clone(s.processed),
	}
}

func detKeyOf(d DetectionRecord) detKey {
	return detKey{d.Source, d.ProcessingKey, d.Kind, d.ItemKey, d.EvidenceID}
}

// stampNew — 아직 순번이 없는 행에 seq를 매기고 그 수를 돌려준다. 메모리 구현이 쓰기 뒤에 부른다: 이미 있는 행은 모두 순번이
// 있으므로, 순번이 없는 행이 이 쓰기가 더한 행이다. preserved는 보존 원문의 식별 · 지문이다.
func (r *Rows) stampNew(seq int64, sources []SourceID, snapshots, snapshotsV2 []string) int {
	r.seq.init()
	n := 0
	stamp := func(has bool, set func()) {
		if !has {
			set()
			n++
		}
	}
	for _, x := range r.Results {
		_, ok := r.seq.results[x.Source]
		stamp(ok, func() { r.seq.results[x.Source] = seq })
	}
	for _, x := range r.Processing {
		k := procKey{x.Source, x.ProcessingKey}
		_, ok := r.seq.processing[k]
		stamp(ok, func() { r.seq.processing[k] = seq })
	}
	for _, x := range r.Detections {
		k := detKeyOf(x)
		_, ok := r.seq.detections[k]
		stamp(ok, func() { r.seq.detections[k] = seq })
	}
	for _, x := range r.Absorptions {
		_, ok := r.seq.absorptions[x.Seq]
		stamp(ok, func() { r.seq.absorptions[x.Seq] = seq })
	}
	for _, x := range r.AbsorbedSources {
		_, ok := r.seq.absorbedSources[x]
		stamp(ok, func() { r.seq.absorbedSources[x] = seq })
	}
	for _, x := range r.Processed {
		k := linkKey{x.Seq, x.ProcessingKey}
		_, ok := r.seq.processed[k]
		stamp(ok, func() { r.seq.processed[k] = seq })
	}
	for _, x := range r.RunSources {
		k := runKey{x.RunID, x.Source}
		_, ok := r.seq.runSources[k]
		stamp(ok, func() { r.seq.runSources[k] = seq })
	}
	for _, x := range r.Removals {
		_, ok := r.seq.removals[x.Seq]
		stamp(ok, func() { r.seq.removals[x.Seq] = seq })
	}
	for _, x := range r.AbsorbExclusions {
		_, ok := r.seq.exclusions[x.Seq]
		stamp(ok, func() { r.seq.exclusions[x.Seq] = seq })
	}
	for _, x := range r.Observations {
		_, ok := r.seq.observations[x.Seq]
		stamp(ok, func() { r.seq.observations[x.Seq] = seq })
	}
	for _, x := range sources {
		_, ok := r.seq.sources[x]
		stamp(ok, func() { r.seq.sources[x] = seq })
	}
	for _, x := range snapshots {
		_, ok := r.seq.snapshots[x]
		stamp(ok, func() { r.seq.snapshots[x] = seq })
	}
	for _, x := range snapshotsV2 {
		_, ok := r.seq.snapshotsV2[x]
		stamp(ok, func() { r.seq.snapshotsV2[x] = seq })
	}
	return n
}

// At — 순번 n까지 확정된 기록만 남긴 사본(이슈 #13 요구 3). 전환 전의 행(순번 0)은 늘 남는다. 이력 복원의 번호 짝은 남기지
// 않는다: 재현은 이력을 읽지 않으므로 쓰지 않는다. n이 Head보다 크거나 음수면 ErrReplaySeq다.
func (r *Rows) At(n int64) (*Rows, error) {
	if n < 0 || n > r.Head {
		return nil, ErrReplaySeq
	}
	in := func(m map[SourceID]int64, k SourceID) bool { return m[k] <= n }
	out := &Rows{Head: n, seq: r.seq.clone()}
	for _, x := range r.Results {
		if in(r.seq.results, x.Source) {
			out.Results = append(out.Results, cloneResult(x))
		}
	}
	for _, x := range r.Processing {
		if r.seq.processing[procKey{x.Source, x.ProcessingKey}] <= n {
			out.Processing = append(out.Processing, x)
		}
	}
	for _, x := range r.Detections {
		if r.seq.detections[detKeyOf(x)] <= n {
			out.Detections = append(out.Detections, cloneDetection(x))
		}
	}
	for _, x := range r.Processed {
		if r.seq.processed[linkKey{x.Seq, x.ProcessingKey}] <= n {
			out.Processed = append(out.Processed, x)
		}
	}
	for _, x := range r.Absorptions {
		if r.seq.absorptions[x.Seq] <= n {
			out.Absorptions = append(out.Absorptions, x)
		}
	}
	for _, x := range r.AbsorbedSources {
		if r.seq.absorbedSources[x] <= n {
			out.AbsorbedSources = append(out.AbsorbedSources, x)
		}
	}
	for _, x := range r.RunSources {
		if r.seq.runSources[runKey{x.RunID, x.Source}] <= n {
			out.RunSources = append(out.RunSources, x)
		}
	}
	for _, x := range r.Removals {
		if r.seq.removals[x.Seq] <= n {
			x.Scope = cloneScope(x.Scope)
			if len(x.Scope) == 0 {
				x.Scope = nil
			}
			out.Removals = append(out.Removals, x)
		}
	}
	for _, x := range r.AbsorbExclusions {
		if r.seq.exclusions[x.Seq] <= n {
			out.AbsorbExclusions = append(out.AbsorbExclusions, cloneExclusion(x))
		}
	}
	for _, x := range r.Observations {
		if r.seq.observations[x.Seq] > n {
			continue
		}
		x = clonePreserved(x)
		if f, ok := r.seq.fingerprints[x.Seq]; ok && f > n {
			x.SnapshotDigestV2 = "" // 저장된 v2를 그 뒤에 보존했다
		}
		out.Observations = append(out.Observations, x)
	}
	for _, x := range r.PreservedSourceIDs {
		if in(r.seq.sources, x) {
			out.PreservedSourceIDs = append(out.PreservedSourceIDs, x)
		}
	}
	for _, x := range r.PreservedSnapshotDigests {
		if r.seq.snapshots[x] <= n {
			out.PreservedSnapshotDigests = append(out.PreservedSnapshotDigests, x)
		}
	}
	for _, x := range r.PreservedSnapshotDigestsV2 {
		if r.seq.snapshotsV2[x] <= n {
			out.PreservedSnapshotDigestsV2 = append(out.PreservedSnapshotDigestsV2, x)
		}
	}
	for _, c := range r.Commits {
		if c.Seq <= n {
			out.Commits = append(out.Commits, c)
		}
	}
	return out, nil
}

// Range — 장부 순번 from ~ to 구간의 기록만으로 만든 사본(이슈 #14 결정 1). 먼저 [Rows.At](to)로 자른 뒤 다음처럼 거른다.
//
//   - 흡수: 흡수 행의 순번이 from ~ to인 것. 전환 전 행(순번 0)은 장부 1번 칸의 기록이므로 1로 본다.
//   - 흡수한 원천 · 보존 관측 메타: 위 흡수의 관측 번호에 딸린 것.
//   - 원천 결과: 위 흡수가 가져온 원천의 것을 to까지 모두(처음 쓴 순번으로 거르지 않는다).
//   - 실행 출처 연결: 위 흡수가 가져온 원천의 것을 to까지 모두(결정 2), 그리고 from ~ to에 커밋된 것(아직 흡수하지 않은 원천의 연결도
//     사건으로 구간에 든다. 그래야 from = 1이면 At(to)와 같다). 이것은 기록 사본의 뜻이다. 머지를 계산할 때는 [Build]가 대상 노드의
//     결과가 없는 연결을 빼므로(restrict), 결과 없는 원천의 연결은 머지 항목 · 버전에 들지 않는다.
//   - 처리 · 검출: v0.43.0까지의 기록은 위 흡수가 가져온 (원천, 그 흡수의 처리 조건) 짝의 것을 to까지 모두. 정책 없이 처리한 기록은
//     행의 순번이 아니라 처리 연결로 정한다([Rows.RangeAt]).
//   - 제거와 그 취소, 반영 제외와 그 취소: to까지 전부(그 시점에 유효한 것을 건다).
//   - 보존 원문(원천 결과 · 스냅샷의 목록): to까지 전부. 근거가 되는 것은 검출 행이고 원문 목록은 원문을 읽을 수 있는지만 알리므로,
//     구간 밖 원천의 원문이 구간의 근거가 되지는 않는다. 구간 전에 옛 통신 키로 쓴 제거를 옮기려면 그 범위의 원천 결과 원문이
//     필요하다(이슈 #14 검토).
//   - 장부 줄: from ~ to.
//
// 다시 처리한 적이 없으면 from = 1일 때 At(to)와 같다. from · to는 장부에 있는 순번이어야 하고 from ≤ to다. 아니면 ErrReplaySeq다.
// 재처리는 지금까지의 마지막 것까지 쓴다.
func (r *Rows) Range(from, to int64) (*Rows, error) { return r.RangeAt(from, to, r.LastReprocess()) }

// LastReprocess — 마지막 재처리 커밋의 순번. 없으면 0이다.
func (r *Rows) LastReprocess() int64 {
	var n int64
	for _, c := range r.Commits {
		if c.Kind == CommitReprocess {
			n = max(n, c.Seq)
		}
	}
	return n
}

// RangeAt — [Rows.Range]를 재처리 순번 t로 고정한 것(이슈 #15 결정 2). t는 장부의 재처리 커밋이거나 0(재처리를 쓰지 않음)이고 to보다
// 커도 된다. 구간의 관측이 가져온 원천 결과의 새 기록은 다음 연결이 하나라도 있을 때 쓴다.
//
//   - 흡수하면서 처리한 연결: 그 관측의 흡수가 구간에 있다.
//   - 다시 처리한 연결: 그 관측의 흡수가 구간에 있고 연결의 순번이 t 이하다.
//
// 같은 원문과 규칙 판이면 내용이 같으므로 어느 커밋이 행을 썼는지는 보지 않는다. 연결이 없으면 옛 기록만 남는다. 이렇게 쓰는 원천의
// 보존 원문은 t까지의 것을 쓴다. 관측 메타(스냅샷 위치 · 저장된 v2 지문)도 같은 기준이다: 원천 결과를 모두 이렇게 쓰는 관측의 것은 t까지의
// 것을 쓴다. 원문만 가져오고 메타를 빼면 검출은 있는데 스냅샷 위치가 없는 관측이 된다.
func (r *Rows) RangeAt(from, to, t int64) (*Rows, error) {
	if from > to || !r.hasCommit(from) || !r.hasCommit(to) {
		return nil, ErrReplaySeq
	}
	if t != 0 && !slices.ContainsFunc(r.Commits, func(c CommitRecord) bool { return c.Seq == t && c.Kind == CommitReprocess }) {
		return nil, fmt.Errorf("%w: commit %d is not a reprocessing commit", ErrReplaySeq, t)
	}
	cut, err := r.At(to)
	if err != nil {
		return nil, err
	}
	slot := func(seq int64) int64 { return max(seq, 1) }
	obs := map[int64]bool{}
	pairs := map[procKey]bool{}
	sources := map[SourceID]bool{}
	var absorptions []Absorption
	for _, a := range cut.Absorptions {
		if slot(cut.seq.absorptions[a.Seq]) < from {
			continue
		}
		absorptions = append(absorptions, a)
		obs[a.Seq] = true
	}
	pkOf := map[int64]string{}
	for _, a := range absorptions {
		pkOf[a.Seq] = a.ProcessingKey
		if a.Reason == ReasonLegacy {
			pkOf[a.Seq] = LegacyProcessingKey
		}
	}
	links := map[int64][]string{}
	var processed []ProcessedObservation
	for _, x := range r.Processed {
		if obs[x.Seq] && (x.Via == ViaAbsorb || r.seq.processed[linkKey{x.Seq, x.ProcessingKey}] <= t) {
			links[x.Seq] = append(links[x.Seq], x.ProcessingKey)
			processed = append(processed, x)
		}
	}
	reprocessed := map[SourceID]bool{} // 새 기록을 쓰는 원천
	var absorbed []AbsorbedSource
	for _, x := range cut.AbsorbedSources {
		if obs[x.Seq] {
			absorbed = append(absorbed, x)
			sources[x.Source] = true
			pairs[procKey{x.Source, pkOf[x.Seq]}] = true
			for _, pk := range links[x.Seq] {
				pairs[procKey{x.Source, pk}] = true
				reprocessed[x.Source] = true
			}
		}
	}
	// use — 이 구간이 쓰는 처리 · 검출 기록인가. 정책 없이 처리한 기록은 연결로만, 옛 기록은 to까지의 것만.
	use := func(k procKey, seq int64) bool { return pairs[k] && (IsUnfilteredKey(k.pk) || seq <= to) }
	out := &Rows{Head: to, seq: cut.seq, Absorptions: absorptions, AbsorbedSources: absorbed, Removals: cut.Removals,
		AbsorbExclusions: cut.AbsorbExclusions,
		Processed:        processed}
	for _, x := range r.PreservedSourceIDs {
		if n := r.seq.sources[x]; n <= to || (reprocessed[x] && n <= t) {
			out.PreservedSourceIDs = append(out.PreservedSourceIDs, x)
		}
	}
	full := map[int64]bool{} // 원천 결과를 모두 새 기록으로 읽는 관측
	for _, x := range absorbed {
		if was, seen := full[x.Seq]; !seen || was {
			full[x.Seq] = reprocessed[x.Source]
		}
	}
	// 관측 메타. 새 기록을 쓰는 관측의 스냅샷은 이 메타로 찾는다: 원천 식별의 규칙과 스냅샷을 보존한 칸의 규칙이 다를 수 있다.
	snaps, snapsV2 := map[string]bool{}, map[string]bool{}
	for _, x := range r.Observations {
		last := to
		if full[x.Seq] {
			last = max(to, t)
		}
		if !obs[x.Seq] || r.seq.observations[x.Seq] > last {
			continue
		}
		x = clonePreserved(x)
		if f, ok := r.seq.fingerprints[x.Seq]; ok && f > last {
			x.SnapshotDigestV2 = "" // 저장된 v2를 그 뒤에 보존했다
		}
		if full[x.Seq] {
			snaps[x.SnapshotDigest], snapsV2[x.SnapshotDigestV2] = true, true
		}
		out.Observations = append(out.Observations, x)
	}
	for _, x := range r.PreservedSnapshotDigests {
		if n := r.seq.snapshots[x]; n <= to || (snaps[x] && n <= t) {
			out.PreservedSnapshotDigests = append(out.PreservedSnapshotDigests, x)
		}
	}
	for _, x := range r.PreservedSnapshotDigestsV2 {
		if n := r.seq.snapshotsV2[x]; n <= to || (snapsV2[x] && n <= t) {
			out.PreservedSnapshotDigestsV2 = append(out.PreservedSnapshotDigestsV2, x)
		}
	}
	for _, x := range cut.Results {
		if sources[x.Source] {
			out.Results = append(out.Results, x)
		}
	}
	for _, x := range r.Processing {
		if k := (procKey{x.Source, x.ProcessingKey}); use(k, r.seq.processing[k]) {
			out.Processing = append(out.Processing, x)
		}
	}
	for _, x := range r.Detections {
		if use(procKey{x.Source, x.ProcessingKey}, r.seq.detections[detKeyOf(x)]) {
			out.Detections = append(out.Detections, cloneDetection(x))
		}
	}
	for _, x := range cut.RunSources {
		if sources[x.Source] || slot(cut.seq.runSources[runKey{x.RunID, x.Source}]) >= from {
			out.RunSources = append(out.RunSources, x)
		}
	}
	for _, c := range cut.Commits {
		if c.Seq >= from {
			out.Commits = append(out.Commits, c)
		}
	}
	return out, nil
}

// clone — 깊은 사본. 순번으로 자르지 않는다.
func (r *Rows) clone() *Rows {
	out := &Rows{Processing: slices.Clone(r.Processing), Processed: slices.Clone(r.Processed), Absorptions: slices.Clone(r.Absorptions),
		AbsorbedSources: slices.Clone(r.AbsorbedSources), RunSources: slices.Clone(r.RunSources),
		PreservedSourceIDs:         slices.Clone(r.PreservedSourceIDs),
		PreservedSnapshotDigests:   slices.Clone(r.PreservedSnapshotDigests),
		PreservedSnapshotDigestsV2: slices.Clone(r.PreservedSnapshotDigestsV2),
		Head:                       r.Head, Commits: slices.Clone(r.Commits), seq: r.seq.clone()}
	for _, x := range r.Results {
		out.Results = append(out.Results, cloneResult(x))
	}
	for _, x := range r.Detections {
		out.Detections = append(out.Detections, cloneDetection(x))
	}
	for _, x := range r.Removals {
		x.Scope = cloneScope(x.Scope)
		if len(x.Scope) == 0 {
			x.Scope = nil
		}
		out.Removals = append(out.Removals, x)
	}
	for _, x := range r.AbsorbExclusions {
		out.AbsorbExclusions = append(out.AbsorbExclusions, cloneExclusion(x))
	}
	for _, x := range r.Observations {
		out.Observations = append(out.Observations, clonePreserved(x))
	}
	for _, x := range r.Epochs {
		out.Epochs = append(out.Epochs, cloneEpoch(x))
	}
	return out
}

func (r *Rows) hasCommit(seq int64) bool {
	return slices.ContainsFunc(r.Commits, func(c CommitRecord) bool { return c.Seq == seq })
}

// CommitTargets — 장부 줄 하나가 더한 기록이 가리키는 노드 · 관측 번호 · 항목(이슈 #13 요구 2). 전환 줄은 비어 있다(그 전의 기록 전부라
// 하나하나 들지 않는다).
type CommitTargets struct {
	Nodes        []string
	Observations []int64
	Items        []string // 「asset:키」 · 「edge:키」
}

// TargetsOf — 순번 seq에서 더한 기록의 대상. 정렬하고 중복은 뺀다.
func (r *Rows) TargetsOf(seq int64) CommitTargets {
	var t CommitTargets
	if seq <= 0 {
		return t
	}
	for _, a := range r.Absorptions {
		if r.seq.absorptions[a.Seq] == seq {
			t.Nodes, t.Observations = append(t.Nodes, a.NodeID), append(t.Observations, a.Seq)
		}
	}
	for _, o := range r.Observations {
		if r.seq.observations[o.Seq] == seq || r.seq.fingerprints[o.Seq] == seq {
			t.Nodes, t.Observations = append(t.Nodes, o.NodeID), append(t.Observations, o.Seq)
		}
	}
	for _, x := range r.Removals {
		if r.seq.removals[x.Seq] == seq {
			t.Nodes, t.Items = append(t.Nodes, x.NodeID), append(t.Items, string(x.Kind)+":"+x.ItemKey)
		}
	}
	for _, x := range r.AbsorbExclusions {
		if r.seq.exclusions[x.Seq] == seq {
			t.Nodes, t.Observations = append(t.Nodes, x.NodeID), append(t.Observations, x.ObservationSeq)
		}
	}
	node := map[int64]string{}
	for _, a := range r.Absorptions {
		node[a.Seq] = a.NodeID
	}
	for _, x := range r.Processed {
		if r.seq.processed[linkKey{x.Seq, x.ProcessingKey}] == seq {
			t.Nodes, t.Observations = append(t.Nodes, node[x.Seq]), append(t.Observations, x.Seq)
		}
	}
	for _, x := range r.RunSources {
		if r.seq.runSources[runKey{x.RunID, x.Source}] == seq {
			t.Nodes = append(t.Nodes, x.NodeID)
		}
	}
	t.Nodes = compactSorted(t.Nodes)
	slices.Sort(t.Observations)
	t.Observations = slices.Compact(t.Observations)
	t.Items = compactSorted(t.Items)
	return t
}

func compactSorted(s []string) []string {
	slices.Sort(s)
	return slices.Compact(s)
}
