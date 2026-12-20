// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"slices"
)

// 제거의 효력(설계안 5.3). 제거는 「제거 당시 확인한 근거 범위」에만 걸린다.
//
//   - 범위 안의 근거는 숨긴다.
//   - 범위 밖의 근거는 collected_at을 범위의 가장 늦은 시각(경계)과 견준다. 뒤면 다시 보이고(제거 뒤 다시 나타남),
//     같으면 숨기지 않고 「확인 필요」로 보이며, 앞이면 늦게 적재한 옛 결과이므로 숨긴다.
//   - 시각이 없어 견줄 수 없으면 숨기지 않는다.
//   - 항목에 유효한 제거가 여럿이면(다시 나타난 뒤 새로 뺀 경우) 범위는 모두 합치고 경계는 가장 늦은 것이다.
//     취소된 제거는 효력이 없다.

// itemID — 항목 하나(종류, 관측 쪽 키).
type itemID struct {
	kind ItemKind
	key  string
}

type removalEffect struct {
	RemovalEffect
	scope []DetectionRef
}

// effectiveRemovals — 항목마다 취소되지 않은 제거를 모은다.
func effectiveRemovals(rs []Removal) map[itemID]*removalEffect {
	cancelled := map[int64]bool{}
	for _, r := range rs {
		if r.Action == ActionCancel {
			cancelled[r.CancelOf] = true
		}
	}
	out := map[itemID]*removalEffect{}
	for _, r := range rs {
		if r.Action != ActionRemove || cancelled[r.Seq] {
			continue
		}
		k := itemID{r.Kind, r.ItemKey}
		e := out[k]
		if e == nil {
			e = &removalEffect{}
			out[k] = e
		}
		e.Seqs = append(e.Seqs, r.Seq)
		e.Latest = max(e.Latest, r.Seq)
		e.BoundaryNs = max(e.BoundaryNs, r.LatestNs)
		e.scope = append(e.scope, r.Scope...)
	}
	for _, e := range out {
		slices.Sort(e.Seqs)
	}
	return out
}

// inScope — 근거가 제거 범위에 드는가. 근거의 동일성은 (원천 결과, 근거 식별)이다. 처리 조건은 보지 않는다: 같은 원천
// 결과의 같은 finding은 정책이 바뀌어도 같은 근거다. 근거 식별이 빈 참조(미적재 관측의 항목, 통신)는 그 원천 결과 전부다.
func inScope(e Evidence, scope []DetectionRef) bool {
	for _, ref := range scope {
		if ref.Source == e.Detection.Source && (ref.EvidenceID == "" || ref.EvidenceID == e.Detection.EvidenceID) {
			return true
		}
	}
	return false
}

// applyRemoval — 보이는 근거만 돌려준다. 보이게 된 근거에는 왜 보이는지 표시한다.
func applyRemoval(ev []Evidence, eff *removalEffect) []Evidence {
	var out []Evidence
	for _, e := range ev {
		if inScope(e, eff.scope) {
			continue
		}
		switch {
		case e.CollectedAtNs == 0 || eff.BoundaryNs == 0:
			e.Removal = MarkIncomparable
		case e.CollectedAtNs > eff.BoundaryNs:
			e.Removal = MarkReappeared
		case e.CollectedAtNs == eff.BoundaryNs:
			e.Removal = MarkSameTime
		default:
			continue // 경계보다 이른 결과: 늦게 적재한 옛 결과
		}
		out = append(out, e)
	}
	return out
}

// RemovalFor — 지금 보이는 항목 하나를 빼는 제거 기록을 만든다. 범위는 보이는 근거 전부이고, 경계는 그 가운데 가장
// 늦은 collected_at이다. 쓰는 것은 저장소의 AppendRemoval이다(순번과 기록 시각은 저장소가 매긴다).
//
// 출처 없는 옛 관측의 근거는 원천 결과 대신 스냅샷 지문(LegacySource)으로 범위에 든다. 시각이 없으므로 그 근거만 있는
// 항목의 경계는 0이고, 뒤에 들어오는 근거는 모두 「시각 비교 불가」로 보인다.
func RemovalFor(it Item, operator, reason string) Removal {
	r := Removal{Action: ActionRemove, Kind: it.Kind, ItemKey: it.ItemKey, NodeID: it.NodeID, Operator: operator, Reason: reason,
		replayAt: it.replayAt}
	for _, e := range it.Evidence {
		d := e.Detection
		r.Scope = append(r.Scope, DetectionRef{Source: d.Source, ProcessingKey: d.ProcessingKey, Kind: d.Kind, ItemKey: d.ItemKey,
			EvidenceID: d.EvidenceID, Observations: slices.Clone(e.Observations)})
		r.LatestNs = max(r.LatestNs, e.CollectedAtNs)
	}
	return r
}
