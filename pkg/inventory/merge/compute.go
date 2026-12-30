// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"slices"
)

// 머지 계산(설계안 4.4 · 5.2 · 5.3). 입력은 흡수한 기록(Rows)과 읽는 조건(규칙 판과 정책) 하나뿐이다. 관리 · 제외는 여기서 정책으로 정한다(이슈 #15). 상류 관측을 직접 읽는
// 부분(출처 없는 옛 관측의 항목, 정리 표시, 조회 일관성, 머지 버전)은 다음 단계(5.6)에서 이 위에 얹는다.
//
// 지키는 것:
//   - 항목을 빼는 것은 제거 기록뿐이다. 최근 결과에 없어도 항목은 남고 상태만 바뀐다(4.4).
//   - 최근 결과는 기준 단위마다 collected_at으로 고른다. 적재 순서는 쓰지 않는다(5.2).
//   - 어느 수집기도 지금 계약으로는 「미검출」을 정하지 못한다(4.6). 최근 결과에 없으면 「확인 못 함」이다.

// ItemState — 항목 하나의 상태.
type ItemState string

const (
	// StateDetected — 그 단위의 최근 결과에서 검출했다.
	StateDetected ItemState = "detected-in-latest"
	// StateNotConfirmed — 「확인 못 함」. 최근 결과가 있지만 거기서 이 항목을 확인하지 못했다. 미검출이 아니다.
	StateNotConfirmed ItemState = "not-confirmed"
	// StateUnverifiable — 「확인 불가」. 근거의 단위에 고를 수 있는 최근 결과가 없다(시각이 적히지 않은 결과뿐).
	StateUnverifiable ItemState = "unverifiable"
)

// 상태의 이유.
const (
	WhyNotInLatest     = "not-in-latest-result"      // 최근 결과를 현재 조건으로 처리했고 거기에 이 항목이 없다
	WhyLatestConflict  = "same-time-result-conflict" // 최근 결과가 같은 시각 다른 해시로 둘 이상이다
	WhyLatestUnprocess = "latest-not-processed"      // 최근 결과를 현재 조건으로 처리한 기록이 없다
	WhyNoCollectedAt   = "no-collected-at"           // 근거 결과에 시각이 없다
	WhyLegacy          = "legacy-observation"        // 출처 없이 적재된 옛 관측의 근거다(4.1)
	// WhyNotInLatestRun — JVM 배포본의 최근 결과가 그 노드의 최근 JVM 실행에서 나오지 않았다(이어 받은 옛 결과이거나 그 실행에서
	// 빠졌다). 실행 출처가 있는 결과에만 쓴다(이슈 #5 요구 4-h).
	WhyNotInLatestRun = "not-in-latest-run"
	// WhyNewerExcluded — 이 단위의 결과를 담은 관측이 반영에서 제외됐고 그 결과를 대신할 흡수한 결과가 없다(이슈 #7). 지금 최근이라고
	// 고른 결과가 이력의 최신이 아닐 수 있어 「검출」로 두지 않는다.
	WhyNewerExcluded = "newer-result-excluded"
)

// RunRef — 근거 결과를 낸 실행. 이어 받은 결과면 CarriedFromRun이 실제로 관측한 실행이다.
type RunRef struct {
	RunID          string
	CarriedFromRun string
}

// ObservedRun — 이 결과를 실제로 관측한 실행. 이어 받았으면 원래 실행이다(새 실행의 확인으로 세지 않는다).
func (r RunRef) ObservedRun() string {
	if r.CarriedFromRun != "" {
		return r.CarriedFromRun
	}
	return r.RunID
}

// Evidence — 항목 하나의 근거 하나(검출 기록 한 행과 그 결과의 시각 · 단위).
//
// Management는 읽을 때의 판정이고, Detection.Managed는 그것이 managed일 때만 참이다(기록에 적힌 값이 아니다).
type Evidence struct {
	Detection     DetectionRecord
	Management    Management
	CollectedAtNs int64 // 0이면 시각 없음
	UnitKey       string
	Runs          []RunRef
	// Observations — 이 근거의 원천 결과를 담은 흡수한 관측의 번호(오름차순). 옛 관측의 근거면 그 관측 하나다.
	Observations []int64
	// LegacySeq — 출처 없이 적재된 옛 관측의 근거면 그 스냅샷을 흡수한 관측 번호(여럿이면 가장 이른 것)다. 원천 결과가
	// 없으므로 Detection.Source는 스냅샷 지문(LegacySource)이고, 시각과 상태는 「확인 불가」다. 0이면 원천 결과의 근거다.
	LegacySeq int64
	// Removal — 제거 범위 밖에서 보이게 된 근거의 표시. 제거가 걸리지 않은 항목이면 빈 값이다.
	Removal RemovalMark
}

// RemovalMark — 제거가 걸린 항목에서 근거 하나가 어떻게 판정됐는가(5.3).
type RemovalMark string

const (
	MarkNone         RemovalMark = ""
	MarkReappeared   RemovalMark = "reappeared-after-removal"   // 범위의 가장 늦은 시각보다 뒤
	MarkSameTime     RemovalMark = "same-time-as-removal-scope" // 경계와 같은 시각의 다른 결과: 숨기지 않고 확인 필요
	MarkIncomparable RemovalMark = "time-not-comparable"        // 시각이 없어 견줄 수 없음: 숨기지 않는다
)

// RemovalEffect — 항목에 걸린 유효한 제거.
type RemovalEffect struct {
	Seqs   []int64 // 취소되지 않은 제거의 순번(오름차순)
	Latest int64   // 그 가운데 마지막 순번
	// BoundaryNs — 유효한 제거 범위 가운데 가장 늦은 collected_at. 0이면 범위에 시각이 없다.
	BoundaryNs int64
}

// Item — 머지의 항목 하나. 키는 관측 쪽 값이다(선언 노드로 잇는 것은 대조 단계의 일).
type Item struct {
	Kind    ItemKind
	ItemKey string
	NodeID  string
	// Managed — 관리 근거가 하나라도 있다(Management가 managed). false면 정책이 뺀 근거나 확인할 수 없는 근거만 있다.
	Managed bool
	// Management — 관리 근거가 하나라도 있으면 managed, 없고 확인할 수 없는 근거가 있으면 unknown, 모두 정책이 뺐으면 excluded다.
	Management Management
	// Evidence — 보이는 근거 전부. collected_at이 늦은 순.
	Evidence []Evidence
	// Current — 근거 식별(finding id)마다 가장 늦은 근거 하나. 묶음 정규화의 「같은 finding id는 늦은 것」에 해당한다.
	// 통신은 근거 식별이 없으므로 한 개이고 Summary가 합친 값을 든다.
	Current []Evidence
	// Summary — 통신의 합친 요약: 횟수는 더하고, 처음 · 마지막 시각은 넓히고, 협상 그룹은 가장 늦은 근거의 것.
	// 자산은 비운다(Current를 본다).
	Summary DetectionSummary
	// FirstNs · LastNs — 근거 결과의 collected_at 가운데 가장 이른 것과 늦은 것. 시각 있는 근거가 없으면 0.
	FirstNs, LastNs int64
	// CheckedNs — 최신 확인 시각: 근거가 걸친 단위들 가운데, 최근 결과를 현재 조건으로 처리해 그 범위를 확인한 결과의 가장 늦은
	// collected_at. LastNs(검출 시각)와 다르다: 최근 결과에 항목이 없으면 CheckedNs가 더 늦다. 확인한 결과가 없으면 0.
	CheckedNs int64
	// Collectors — 근거 결과를 낸 수집기(정렬, 중복 없음).
	Collectors []string
	// Units — 근거가 걸친 기준 단위마다의 상태(노드 · 단위 키 순). State는 이것을 합친 것이다.
	Units []UnitState
	// replayAt — 재현한 머지([BuildAt])의 항목이면 그 순번이다(이슈 #13). 이 항목으로 만든 제거는 저장소가 쓰지 않는다.
	replayAt int64
	// RunUnverifiable — JVM 항목인데 최근 결과에 실행 출처가 없어(외부에서 가져온 결과 등) 노드의 최근 실행에 참여했는지 확인할
	// 수 없다. 검출과 시각은 그대로 둔다(이슈 #5 요구 4-h).
	RunUnverifiable bool
	State           ItemState
	Why             []string
	// Removal — 유효한 제거가 걸려 있으면 그 효력. 보이는 항목이면 범위 밖 근거 때문에 다시 보이는 것이다.
	Removal *RemovalEffect
}

// Unit — 기준 단위 하나(노드, 단위 키)와 그 최근 결과.
type Unit struct {
	NodeID  string
	UnitKey string
	Weak    bool // 약한 배포본 키
	// Latest — 가장 늦은 collected_at의 결과. 둘 이상이면 같은 시각 결과 충돌이다. 시각 있는 결과가 없으면 비어 있다.
	Latest   []SourceID
	LatestNs int64
	Conflict bool
	// LatestState — 최근 결과(충돌이 아닐 때)가 현재 처리 조건으로 어떤 상태인가.
	LatestState ProcessingState
	// Collector · Covered · Missing — 최근 결과의 수집기와 덮은 · 빠진 계층. 충돌이면 최근 결과들을 합친 것이다(정렬,
	// 중복 없음). 최근 결과가 없으면 빈다. 대조가 노드의 관측 계층을 셀 때 쓴다.
	Collector        string
	Covered, Missing []string
	// NewerExcluded — 반영에서 제외한 관측이 이 단위의 결과를 담았고, 그것을 대신할 결과가 없다(WhyNewerExcluded).
	NewerExcluded bool
}

// Gap — 배포본을 알 수 없는 JVM 관측 실패. 어느 배포본에도 붙이지 않고 노드 경고로 보인다.
type Gap struct {
	NodeID        string
	Source        SourceID
	CollectedAtNs int64
	MissingLayers []string
}

// ResultStatus — 현재 처리 조건으로 처리하지 못한 결과(5.9 표시 셋 가운데 처리 아닌 둘).
type ResultStatus struct {
	Source  SourceID
	NodeID  string
	UnitKey string
	State   ProcessingState
	Reasons []string
	// Upstream — 상류를 읽어 머지를 만들 때(Build)만 채운다. State가 NotAbsorbed일 때 상류에 현재 조건의 관측이
	// 있는지(흡수하지 않음) 없는지(현재 조건으로 적재된 관측 없음)를 가른다. Compute만 부르면 빈 값이다.
	Upstream UpstreamState
}

// Merged — 머지 계산의 결과.
type Merged struct {
	// ProcessingKey — 대표 처리 조건(Keys.Representative). Keys — 읽은 조건(규칙 판 · 정책 · 노드별 처리 조건).
	ProcessingKey string
	Keys          Keys
	// PolicyDigest — 관리 · 제외를 정한 정책의 적용 지문([Keys.PolicyDigest]).
	PolicyDigest string
	// LegacyExclusions — 출처 없이 적재된 옛 관측마다의 「내용을 알 수 없는 제외」 수(관측 번호 순).
	LegacyExclusions []LegacyExclusion
	// Unreprocessed — 다시 처리할 수 있는데 하지 않은 흡수 관측(번호 순, 이슈 #15). 있으면 일부 자산의 관리 여부를 확인할 수 없거나
	// 자산이 빠져 있을 수 있어 확정을 막는다. [Build]는 원문이 이력에만 있는 관측도 넣는다.
	Unreprocessed []int64
	Items         []Item // 보이는 항목
	Removed       []Item // 제거로 빠진 항목(근거 전부와 효력)
	Units         []Unit
	Gaps          []Gap
	Unprocessed   []ResultStatus
	// NodeNames — 노드 id → 그 노드의 결과 기록들이 들고 온 다른 이름(합친 것). 순서는 결과 기록의 순서(원천 결과 식별순)와
	// 기록 안의 순서(fqdn · 짧은 호스트명 · machine-id · 수집기가 붙인 id)다. 다른 이름이 없는 노드는 없다.
	NodeNames map[string][]string
	// ResultNames — NodeNames를 결과마다 나눈 것(이름이 없는 결과는 뺀다). 노드를 선언에 이을 때는 이것을 쓴다: 이름이 어느 결과의 것인지 알아야,
	// 짧은 호스트명이 같은 결과의 fqdn을 줄인 것인지 다른 결과가 들고 온 다른 이름인지 가린다(이슈 #18).
	ResultNames map[string][][]string
	// AbsorbExclusions — 유효한 관측 반영 제외와 지금의 판단(순번 순).
	AbsorbExclusions []ExclusionStatus
	// UnmigratedEdges · UnmigratedRemovals · Held — 옛 통신 키(v0.40.0까지)를 새 키로 옮기지 못한 검출과 유효한 제거, 그리고 옮기지
	// 못한 제거가 붙잡은 항목(Items에서 뺀 것, 키 순). [Build]만 채운다. UnmigratedRemovals가 있으면 그 머지로 연 세션은 확정하지
	// 못한다(edgekey.go).
	UnmigratedEdges    []UnmigratedEdge
	UnmigratedRemovals []UnmigratedRemoval
	Held               []Item
}

// LegacyExclusion — 출처 없이 적재된 옛 관측 하나에서, 적재할 때의 정책이 뺀 자산 수. 무엇이 빠졌는지는 알 수 없다. **0은 「제외 없음」이
// 아니라 「기록 없음」이다.**
type LegacyExclusion struct {
	NodeID   string
	Seq      int64
	Excluded int
}

type unitID struct{ node, key string }

// Compute — 흡수한 기록을 조건 keys로 읽어 머지를 계산한다. 같은 입력이면 같은 결과다(정렬까지). 원천 결과마다 어느 처리 기록을 쓰고
// 관리 여부를 어떻게 정하는지는 [reading]이 정한다. 옛 관측의 스냅샷 기록은 단위를 만들지 않는다.
func Compute(rows *Rows, keys Keys) *Merged {
	m := &Merged{ProcessingKey: keys.Representative(), Keys: keys, PolicyDigest: keys.PolicyDigest()}
	rd := rows.reading(keys)
	results := map[SourceID]ResultRecord{}
	for _, r := range rows.Results {
		results[r.Source] = r
		if len(r.NodeNames) > 0 {
			if m.ResultNames == nil {
				m.ResultNames = map[string][][]string{}
			}
			m.ResultNames[r.NodeID] = append(m.ResultNames[r.NodeID], slices.Clone(r.NodeNames))
		}
		for _, n := range r.NodeNames {
			if m.NodeNames == nil {
				m.NodeNames = map[string][]string{}
			}
			if !slices.Contains(m.NodeNames[r.NodeID], n) {
				m.NodeNames[r.NodeID] = append(m.NodeNames[r.NodeID], n)
			}
		}
	}
	runs := map[SourceID][]RunRef{}
	for _, r := range rows.RunSources {
		runs[r.Source] = append(runs[r.Source], RunRef{RunID: r.RunID, CarriedFromRun: r.CarriedFromRun})
	}
	obsOf := map[SourceID][]int64{}
	for _, a := range rows.AbsorbedSources {
		if !slices.Contains(obsOf[a.Source], a.Seq) {
			obsOf[a.Source] = append(obsOf[a.Source], a.Seq)
		}
	}
	for k := range obsOf {
		slices.Sort(obsOf[k])
	}
	for k := range runs {
		slices.SortFunc(runs[k], func(a, b RunRef) int { return cmp.Compare(a.RunID, b.RunID) })
	}

	// 기준 단위와 최근 결과(5.2). 배포본 불명 실패는 단위를 만들지 않고 경고로 간다.
	units := map[unitID]*Unit{}
	legacySeq := map[SourceID]int64{}
	for _, a := range rows.AbsorbedSources {
		if IsLegacySource(a.Source) && (legacySeq[a.Source] == 0 || a.Seq < legacySeq[a.Source]) {
			legacySeq[a.Source] = a.Seq
		}
	}
	for _, r := range rows.Results {
		if IsLegacySource(r.Source) {
			continue
		}
		if r.IsGap {
			m.Gaps = append(m.Gaps, Gap{NodeID: r.NodeID, Source: r.Source, CollectedAtNs: r.CollectedAtNs, MissingLayers: r.MissingLayers})
			continue
		}
		id := unitID{r.NodeID, r.UnitKey}
		u := units[id]
		if u == nil {
			u = &Unit{NodeID: r.NodeID, UnitKey: r.UnitKey}
			units[id] = u
		}
		u.Weak = u.Weak || r.UnitWeak
		switch {
		case r.CollectedAtNs == 0: // 시각 없는 결과는 고르지 않는다
		case r.CollectedAtNs > u.LatestNs:
			u.LatestNs, u.Latest = r.CollectedAtNs, []SourceID{r.Source}
		case r.CollectedAtNs == u.LatestNs:
			u.Latest = append(u.Latest, r.Source)
		}
	}
	m.AbsorbExclusions = statusOf(rows, keys)
	for _, x := range m.AbsorbExclusions {
		for i, t := range x.Targets {
			if u := units[unitID{t.NodeID, t.UnitKey}]; u != nil && x.Now[i].State == StandInNone {
				u.NewerExcluded = true
			}
		}
	}
	for _, u := range units {
		slices.SortFunc(u.Latest, compareSource)
		u.Conflict = len(u.Latest) > 1
		if len(u.Latest) == 1 {
			u.LatestState = rd.latestState(rows, u.Latest[0])
		}
		for _, id := range u.Latest {
			r := results[id]
			u.Collector = cmp.Or(u.Collector, r.Collector)
			u.Covered = append(u.Covered, r.CoveredLayers...)
			u.Missing = append(u.Missing, r.MissingLayers...)
		}
		slices.Sort(u.Covered)
		slices.Sort(u.Missing)
		u.Covered, u.Missing = slices.Compact(u.Covered), slices.Compact(u.Missing)
		m.Units = append(m.Units, *u)
	}
	slices.SortFunc(m.Units, func(a, b Unit) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.UnitKey, b.UnitKey))
	})
	slices.SortFunc(m.Gaps, func(a, b Gap) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.CollectedAtNs, b.CollectedAtNs), compareSource(a.Source, b.Source))
	})

	// 현재 조건으로 처리하지 못한 결과.
	for _, r := range rows.Results {
		if r.IsGap || rd.processed(r.Source) || IsLegacySource(r.Source) {
			continue
		}
		st, why := rd.stateOf(rows, r.Source)
		m.Unprocessed = append(m.Unprocessed, ResultStatus{Source: r.Source, NodeID: r.NodeID, UnitKey: r.UnitKey, State: st, Reasons: why})
	}
	slices.SortFunc(m.Unprocessed, func(a, b ResultStatus) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.UnitKey, b.UnitKey), compareSource(a.Source, b.Source))
	})

	// 항목별 근거. 원천 결과마다 고른 처리 기록의 검출만 쓰고, 관리 여부를 지금 정책으로 정한다.
	byItem := map[itemID][]Evidence{}
	for _, d := range rows.Detections {
		if !rd.uses(d) {
			continue
		}
		mg := rd.management(d)
		d.Managed = mg == ManagementManaged
		r := results[d.Source]
		byItem[itemID{d.Kind, d.ItemKey}] = append(byItem[itemID{d.Kind, d.ItemKey}],
			Evidence{Detection: d, Management: mg, CollectedAtNs: r.CollectedAtNs, UnitKey: r.UnitKey, Runs: runs[d.Source], LegacySeq: legacySeq[d.Source],
				Observations: obsOf[d.Source]})
	}
	rv := latestRuns(rows.Results, runs)
	removals := effectiveRemovals(rows.Removals)
	for id, ev := range byItem {
		sortEvidence(ev)
		it := Item{Kind: id.kind, ItemKey: id.key, NodeID: ev[0].Detection.NodeID}
		visible := ev
		if eff := removals[itemID{id.kind, id.key}]; eff != nil {
			it.Removal = &eff.RemovalEffect
			visible = applyRemoval(ev, eff)
			if len(visible) == 0 {
				finish(&it, ev, units, results, rv)
				m.Removed = append(m.Removed, it)
				continue
			}
		}
		finish(&it, visible, units, results, rv)
		m.Items = append(m.Items, it)
	}
	byKey := func(a, b Item) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ItemKey, b.ItemKey)) }
	slices.SortFunc(m.Items, byKey)
	slices.SortFunc(m.Removed, byKey)
	m.LegacyExclusions = rows.legacyExclusions()
	if p, err := rows.planReprocess(nil); err == nil { // 이력을 보지 않으면 오류가 없다
		m.Unreprocessed = p.pending()
	}
	return m
}

func (r *Rows) legacyExclusions() []LegacyExclusion {
	count := map[int64]int{}
	for _, l := range r.Processed {
		count[l.Seq] = max(count[l.Seq], l.UnknownExcluded)
	}
	var out []LegacyExclusion
	for _, a := range r.Absorptions {
		if a.Reason == ReasonLegacy {
			out = append(out, LegacyExclusion{NodeID: a.NodeID, Seq: a.Seq, Excluded: count[a.Seq]})
		}
	}
	slices.SortFunc(out, func(a, b LegacyExclusion) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

func (rd *reading) latestState(rows *Rows, src SourceID) ProcessingState {
	st, _ := rd.stateOf(rows, src)
	return st
}

// finish — 근거로 항목의 요약 · 시각 · 상태를 채운다.
func finish(it *Item, ev []Evidence, units map[unitID]*Unit, results map[SourceID]ResultRecord, rv runView) {
	it.Evidence = ev
	seen := map[string]bool{}
	it.Management = ManagementExcluded
	for i, e := range ev { // ev는 늦은 순이다
		if e.Management == ManagementManaged || (e.Management == ManagementUnknown && it.Management == ManagementExcluded) {
			it.Management = e.Management
		}
		if t := e.CollectedAtNs; t != 0 {
			if it.LastNs == 0 || t > it.LastNs {
				it.LastNs = t
			}
			if it.FirstNs == 0 || t < it.FirstNs {
				it.FirstNs = t
			}
		}
		if !seen[e.Detection.EvidenceID] {
			seen[e.Detection.EvidenceID] = true
			it.Current = append(it.Current, e)
		}
		if it.Kind == ItemEdge {
			s := e.Detection.Summary
			it.Summary.Count += s.Count
			if s.FirstSeenNs != 0 && (it.Summary.FirstSeenNs == 0 || s.FirstSeenNs < it.Summary.FirstSeenNs) {
				it.Summary.FirstSeenNs = s.FirstSeenNs
			}
			if s.LastSeenNs > it.Summary.LastSeenNs {
				it.Summary.LastSeenNs = s.LastSeenNs
			}
			// 협상 그룹은 가장 늦은 근거의 값을 빈 값까지 그대로 쓴다. 비었다고 옛 근거의 값을 가져오면 최신 결과에서
			// 확인한 값처럼 보인다.
			if i == 0 {
				it.Summary.Group = s.Group
			}
		}
	}
	for _, e := range ev {
		if c := results[e.Detection.Source].Collector; c != "" && !slices.Contains(it.Collectors, c) {
			it.Collectors = append(it.Collectors, c)
		}
	}
	slices.Sort(it.Collectors)
	it.Managed = it.Management == ManagementManaged
	st := itemState(ev, units, results, rv)
	it.State, it.Why, it.CheckedNs, it.RunUnverifiable, it.Units = st.state, st.why, st.checkedNs, st.runUnverifiable, st.units
}

// runView — 노드마다 최근 JVM 실행. 실행 출처가 있는 JVM 결과(배포본 결과와 배포본 불명 실패 모두) 가운데 가장 늦은 결과를 실제로
// 관측한 실행이다.
type runView struct {
	runs   map[SourceID][]RunRef
	latest map[string]string
}

func latestRuns(results []ResultRecord, runs map[SourceID][]RunRef) runView {
	rv := runView{runs: runs, latest: map[string]string{}}
	at := map[string]int64{}
	for _, r := range results {
		if r.Collector != jvmCollector || r.CollectedAtNs == 0 || len(runs[r.Source]) == 0 {
			continue
		}
		run := runs[r.Source][0].ObservedRun()
		if r.CollectedAtNs > at[r.NodeID] || (r.CollectedAtNs == at[r.NodeID] && run > rv.latest[r.NodeID]) {
			at[r.NodeID], rv.latest[r.NodeID] = r.CollectedAtNs, run
		}
	}
	return rv
}

// inLatest — src가 노드의 최근 JVM 실행에서 나왔는가. known이 거짓이면 src에 실행 출처가 없거나 노드에 실행 출처 있는 JVM
// 결과가 없어 가릴 수 없다.
func (rv runView) inLatest(node string, src SourceID) (known, in bool) {
	latest, ok := rv.latest[node]
	if !ok || len(rv.runs[src]) == 0 {
		return false, false
	}
	for _, r := range rv.runs[src] {
		if r.ObservedRun() == latest {
			return true, true
		}
	}
	return true, false
}

type stateOut struct {
	state           ItemState
	why             []string
	checkedNs       int64
	runUnverifiable bool
	units           []UnitState
}

// UnitState — 항목의 근거가 걸친 기준 단위 하나에서의 상태. 외부 CBOM과 실행 관측처럼 수집기가 다르면 단위도 다르다.
type UnitState struct {
	NodeID, UnitKey, Collector string
	State                      ItemState
	Why                        string // 검출이면 빈 값
	// LastNs — 이 단위에서 항목을 담은 결과의 가장 늦은 collected_at. CheckedNs — 이 단위의 최근 결과를 현재 조건으로 처리했으면
	// 그 결과의 collected_at.
	LastNs, CheckedNs int64
	RunUnverifiable   bool
}

// itemState — 근거가 걸친 단위들의 최근 결과로 상태를 정한다. 한 단위에서라도 최근 결과에서 검출했으면 검출이다. 단위마다의
// 상태도 따로 남긴다(UnitStates): 외부 CBOM처럼 다른 수집기의 결과는 실행 관측과 다른 단위라, 한쪽의 누락이 다른 쪽의 상태를
// 지우지 않는다(이슈 #5 요구 4-i).
func itemState(ev []Evidence, units map[unitID]*Unit, results map[SourceID]ResultRecord, rv runView) stateOut {
	in := map[SourceID]bool{}
	lastIn := map[unitID]int64{}
	var ids []unitID
	legacy, timed := false, false
	for _, e := range ev {
		legacy = legacy || e.LegacySeq != 0
		timed = timed || e.LegacySeq == 0
		in[e.Detection.Source] = true
		if e.LegacySeq != 0 {
			continue
		}
		r, ok := results[e.Detection.Source]
		if !ok {
			continue
		}
		id := unitID{r.NodeID, r.UnitKey}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		if r.CollectedAtNs > lastIn[id] {
			lastIn[id] = r.CollectedAtNs
		}
	}
	slices.SortFunc(ids, func(a, b unitID) int { return cmp.Or(cmp.Compare(a.node, b.node), cmp.Compare(a.key, b.key)) })

	var out stateOut
	why := map[string]bool{}
	anyLatest, detected := false, false
	for _, id := range ids {
		us := UnitState{NodeID: id.node, UnitKey: id.key, LastNs: lastIn[id]}
		u := units[id]
		if u != nil {
			us.Collector = u.Collector
		}
		switch {
		case u == nil || len(u.Latest) == 0:
			us.State, us.Why = StateUnverifiable, WhyNoCollectedAt
		case u.Conflict:
			us.State, us.Why = StateNotConfirmed, WhyLatestConflict
		default:
			if u.LatestState == Processed {
				us.CheckedNs = u.LatestNs
			}
			switch {
			case in[u.Latest[0]] && u.Collector == jvmCollector:
				known, inRun := rv.inLatest(u.NodeID, u.Latest[0])
				if known && !inRun {
					us.State, us.Why = StateNotConfirmed, WhyNotInLatestRun
				} else {
					us.State, us.RunUnverifiable = StateDetected, !known
				}
			case in[u.Latest[0]]:
				us.State = StateDetected
			case u.LatestState != Processed:
				us.State, us.Why = StateNotConfirmed, WhyLatestUnprocess
			default:
				us.State, us.Why = StateNotConfirmed, WhyNotInLatest
			}
			if us.State == StateDetected && u.NewerExcluded {
				us.State, us.Why, us.RunUnverifiable = StateNotConfirmed, WhyNewerExcluded, false
			}
		}
		if us.CheckedNs > out.checkedNs {
			out.checkedNs = us.CheckedNs
		}
		if us.State != StateUnverifiable {
			anyLatest = true
		}
		if us.State == StateDetected {
			detected = true
			out.runUnverifiable = out.runUnverifiable || us.RunUnverifiable
		} else if us.State == StateNotConfirmed {
			why[us.Why] = true
		}
		out.units = append(out.units, us)
	}
	switch {
	case detected:
		out.state = StateDetected
	case !anyLatest:
		if legacy {
			out.why = append(out.why, WhyLegacy)
		}
		if timed {
			out.why = append(out.why, WhyNoCollectedAt)
		}
		out.state = StateUnverifiable
	default:
		for w := range why {
			out.why = append(out.why, w)
		}
		slices.Sort(out.why)
		out.state = StateNotConfirmed
	}
	return out
}

func sortEvidence(ev []Evidence) {
	slices.SortFunc(ev, func(a, b Evidence) int {
		return cmp.Or(cmp.Compare(b.CollectedAtNs, a.CollectedAtNs), compareSource(a.Detection.Source, b.Detection.Source),
			cmp.Compare(a.LegacySeq, b.LegacySeq), cmp.Compare(a.Detection.EvidenceID, b.Detection.EvidenceID))
	})
}

func compareSource(a, b SourceID) int {
	return cmp.Or(cmp.Compare(a.HashRule, b.HashRule), cmp.Compare(a.Hash, b.Hash))
}
