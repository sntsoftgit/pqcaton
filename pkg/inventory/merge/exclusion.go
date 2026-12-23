// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
)

// 관측 반영 제외(이슈 #7). 「이 관측은 재현할 수 없어 머지 입력으로 쓰지 않는다」를 사람의 기록으로 남긴다. 항목 제거
// (Removal)와 다르다: 대상은 머지의 항목이 아니라 **아직 흡수하지 않은 관측 하나**다. 정책이 뺀 근거(Managed=false)와도 다르므로
// 이름을 홑으로 「Excluded」라 쓰지 않는다.
//
//   - 제외는 흡수가 아니다. 흡수 기록 · 결과 기록을 만들지 않고, 그 관측의 값은 머지에 들지 않는다.
//   - 기록할 때의 판단(원천 결과마다 무엇이 대신하는가)을 고정하고, 지금의 판단은 머지를 만들 때마다 다시 센다. 판단이 바뀌어도
//     제외의 효력은 그대로다. 사람의 기록을 계산이 무효로 만들면 확정이 예고 없이 다시 막힌다.
//   - 대신할 결과가 없는 기준 단위의 항목은 「검출」로 두지 않는다(WhyNewerExcluded).

// ExclusionAction — 반영 제외 기록의 동작.
type ExclusionAction string

const (
	ExclusionExclude ExclusionAction = "exclude"
	ExclusionCancel  ExclusionAction = "cancel"
)

// StandIn — 제외할 관측의 원천 결과 하나를 흡수한 기록이 대신하는가.
type StandIn string

const (
	// StandInSame — 같은 원천 결과를 다른 관측을 거쳐 현재 조건으로 처리했다. 잃는 근거가 없다.
	StandInSame StandIn = "same-result"
	// StandInLimited — 조건을 만족하는 더 늦은 결과가 있다. 다만 그 결과가 접근하지 못한 대상이 있었는지는 알 수 없다: 수집기가
	// 그 수를 결과에 싣지 않는다.
	StandInLimited StandIn = "later-result"
	// StandInNone — 대신할 결과가 없다.
	StandInNone StandIn = "none"
	// StandInNotNeeded — 덮은 계층도 근거도 없는 실패 결과다. 잃는 것이 없다.
	StandInNotNeeded StandIn = "no-evidence"
)

// 판단의 이유.
const (
	StandWhyPartialUnknown   = "partial-access-unknown" // 더 늦은 결과가 일부에 접근하지 못했는지 알 수 없다
	StandWhyNoLater          = "no-later-result"        // 더 늦은 결과가 없다
	StandWhySameTime         = "same-time"              // 같은 시각의 결과뿐이다
	StandWhyTimeConflict     = "time-conflict"          // 더 늦은 결과가 같은 시각 다른 결과와 충돌한다
	StandWhyNoCollectedAt    = "no-collected-at"        // 시각이 없어 견줄 수 없다
	StandWhyNotProcessed     = "not-processed"          // 더 늦은 결과를 현재 조건으로 처리한 기록이 없다
	StandWhyLayerNotCovered  = "layer-not-covered"      // 더 늦은 결과가 지켜야 할 계층을 덮지 않았다
	StandWhyLayerMissing     = "layer-missing"          // 더 늦은 결과가 그 계층을 빠진 계층에도 적었다(부분 수집)
	StandWhyCompletenessNone = "completeness-unknown"   // 제외할 결과가 무엇을 덮었는지 알 수 없다
	StandWhyWeakUnit         = "weak-unit"              // 약한 배포본 키: 같은 키라도 다른 앱일 수 있다
	StandWhyGapResult        = "gap-result"             // 배포본을 알 수 없는 실패 결과에 근거가 있다
	exclusionFingerprintRule = "pqcaton-absorb-exclusion/v1"
)

// StandInRef — 대신하는 흡수한 결과.
type StandInRef struct {
	Source        SourceID `json:"source"`
	CollectedAtNs int64    `json:"collected_at_ns,omitempty"`
	CoveredLayers []string `json:"covered_layers,omitempty"`
	MissingLayers []string `json:"missing_layers,omitempty"`
}

// StandInJudgment — 원천 결과 하나의 판단.
type StandInJudgment struct {
	State StandIn     `json:"state"`
	Why   string      `json:"why,omitempty"`
	By    *StandInRef `json:"by,omitempty"`
}

// ExclusionTarget — 제외할 관측이 담은 원천 결과 하나. 상류가 정리해도 판단을 다시 셀 수 있게 값을 기록에 고정한다.
type ExclusionTarget struct {
	Source        SourceID `json:"source"`
	NodeID        string   `json:"node_id"`
	UnitKey       string   `json:"unit_key"`
	UnitWeak      bool     `json:"unit_weak,omitempty"`
	IsGap         bool     `json:"is_gap,omitempty"`
	CollectedAtNs int64    `json:"collected_at_ns,omitempty"`
	CoveredLayers []string `json:"covered_layers,omitempty"`
	MissingLayers []string `json:"missing_layers,omitempty"`
	// Assets · Edges · RawCapture — 원천 결과에 담긴 근거. 정책을 적용하기 전의 수다. 구성 요소가 없어도 통신이 있을 수 있고,
	// 원시 포집만 있으면 무엇이 담겼는지 모르므로 근거가 없다고 하지 않는다.
	Assets     int  `json:"assets,omitempty"`
	Edges      int  `json:"edges,omitempty"`
	RawCapture bool `json:"raw_capture,omitempty"`
	// Judgment — 기록할 때의 판단.
	Judgment StandInJudgment `json:"judgment"`
}

// AbsorbExclusion — 반영 제외 · 제외 취소 기록. 순번과 기록 시각은 저장소가 채운다.
type AbsorbExclusion struct {
	Seq    int64
	Action ExclusionAction
	NodeID string
	// ObservationSeq · ObservationKey — 대상 관측. 취소 기록도 대상의 값을 든다.
	ObservationSeq int64
	ObservationKey string
	// ObservedProcessingKey · ObservedRuleset — 그 관측의 처리 조건과 규칙 판.
	ObservedProcessingKey string
	ObservedRuleset       string
	// ProcessingKey · Ruleset — 판단에 쓴 현재 처리 조건과 규칙 판.
	ProcessingKey string
	Ruleset       string
	// NotReproduced — 흡수했다면 남았을 재현 실패의 이유(ReasonRulesetDiffers · ReasonNoPolicy).
	NotReproduced string
	// PolicySHA256 — 시도한 후보 정책 파일의 내용 해시(정렬).
	PolicySHA256 []string
	Targets      []ExclusionTarget
	// Fingerprint — 위 값 전부의 지문. 미리 보기가 돌려준 값과 저장 직전에 다시 센 값이 같아야 쓴다.
	Fingerprint string
	CancelOf    int64
	Operator    string
	Reason      string
	At          time.Time
}

// Uncovered — 대신할 결과가 확인되지 않은 원천 결과(제한적 대체와 대체 없음). 운영자가 감수할 범위다.
func (x *AbsorbExclusion) Uncovered() []ExclusionTarget {
	var out []ExclusionTarget
	for _, t := range x.Targets {
		if t.Judgment.State == StandInLimited || t.Judgment.State == StandInNone {
			out = append(out, t)
		}
	}
	return out
}

var (
	// ErrExclusionTarget — 그 관측은 반영 제외의 대상이 아니다. 아무것도 쓰지 않았다. 아래 셋이 이것을 감싼다.
	ErrExclusionTarget = errors.New("that observation cannot be excluded from absorbing")
	// ErrExclusionReproducible — 지금 흡수할 수 있는 관측이다.
	ErrExclusionReproducible = fmt.Errorf("%w: it can be absorbed as it is; run pqcaton-decide absorb", ErrExclusionTarget)
	// ErrExclusionAbsorbed — 이미 흡수한 관측이다.
	ErrExclusionAbsorbed = fmt.Errorf("%w: it is already absorbed", ErrExclusionTarget)
	// ErrExclusionExists — 유효한 제외가 이미 있다.
	ErrExclusionExists = fmt.Errorf("%w: it is already excluded", ErrExclusionTarget)
	// ErrExclusionChanged — 확인한 뒤 판단의 입력이 바뀌었다. 아무것도 쓰지 않았다.
	ErrExclusionChanged = errors.New("what the exclusion was confirmed against has changed; nothing was written, preview it again")
	// ErrExclusionCancelTarget — 취소의 대상이 반영 제외 기록이 아니다.
	ErrExclusionCancelTarget = errors.New("the exclusion to cancel does not exist")
	// ErrExclusionCancelled — 그 제외는 이미 취소되었다.
	ErrExclusionCancelled = errors.New("that exclusion is already cancelled")
	// ErrObservationExcluded — 반영 제외가 유효한 관측은 흡수하지 않는다. 아무것도 쓰지 않았다.
	ErrObservationExcluded = errors.New("the observation is excluded from absorbing; cancel the exclusion first")
)

// fingerprint — 판단 내용의 지문. 사유와 운영자는 판단이 아니므로 넣지 않는다.
func (x *AbsorbExclusion) fingerprint(orgName string) (string, error) {
	b, err := json.Marshal(struct {
		Rule, Org, Node, Key, ObservedPK, ObservedRuleset, PK, Ruleset, NotReproduced string
		Seq                                                                           int64
		Policies                                                                      []string
		Targets                                                                       []ExclusionTarget
	}{exclusionFingerprintRule, orgName, x.NodeID, x.ObservationKey, x.ObservedProcessingKey, x.ObservedRuleset, x.ProcessingKey,
		x.Ruleset, x.NotReproduced, x.ObservationSeq, x.PolicySHA256, x.Targets})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%x", exclusionFingerprintRule, sha256.Sum256(b)), nil
}

// validateExclusion — 제외 기록 하나가 스스로 맞는가(대상의 유효성은 저장소가 본다).
func validateExclusion(x *AbsorbExclusion) error {
	if strings.TrimSpace(x.Operator) == "" {
		return invalid("an exclusion record needs an operator")
	}
	if strings.TrimSpace(x.Reason) == "" {
		return invalid("an exclusion record needs a reason")
	}
	switch x.Action {
	case ExclusionExclude:
		if x.ObservationSeq <= 0 || x.ObservationKey == "" || x.NodeID == "" {
			return invalid("an exclusion needs the observation and its node")
		}
		if x.NotReproduced != ReasonRulesetDiffers && x.NotReproduced != ReasonNoPolicy {
			return invalid("an exclusion needs why the observation cannot be reproduced, not %q", x.NotReproduced)
		}
		if len(x.Targets) == 0 || x.Fingerprint == "" {
			return invalid("an exclusion needs the results it covers and the fingerprint they were judged with")
		}
		if x.CancelOf != 0 {
			return invalid("an exclusion cannot cancel another")
		}
	case ExclusionCancel:
		if x.CancelOf <= 0 {
			return invalid("a cancellation needs the exclusion it cancels")
		}
	default:
		return invalid("exclusion action %q", x.Action)
	}
	return nil
}

// effectiveExclusions — 취소되지 않은 제외를 순번 순으로. 흡수 기록이 있는 관측의 제외는 효력이 없다: 저장소는 둘이 함께 남지
// 않게 쓰지만, 제외를 모르는 옛 판이 같은 저장소에 흡수했을 수 있고 그때는 흡수한 사실이 앞선다.
func effectiveExclusions(r *Rows) []AbsorbExclusion {
	cancelled, absorbed := map[int64]bool{}, map[int64]bool{}
	for _, x := range r.AbsorbExclusions {
		if x.Action == ExclusionCancel {
			cancelled[x.CancelOf] = true
		}
	}
	for _, a := range r.Absorptions {
		absorbed[a.Seq] = true
	}
	var out []AbsorbExclusion
	for _, x := range r.AbsorbExclusions {
		if x.Action == ExclusionExclude && !cancelled[x.Seq] && !absorbed[x.ObservationSeq] {
			out = append(out, x)
		}
	}
	slices.SortFunc(out, func(a, b AbsorbExclusion) int { return cmp.Compare(a.Seq, b.Seq) })
	return out
}

func excludedSeq(r *Rows, seq int64) bool {
	return slices.ContainsFunc(effectiveExclusions(r), func(x AbsorbExclusion) bool { return x.ObservationSeq == seq })
}

// checkExcludable — 저장소가 잠금 안에서 보는 조건: 흡수하지 않았고 유효한 제외가 없다.
// 그보다 먼저, 같은 번호의 기록이 이 관측의 것인지 본다.
func checkExcludable(o org.ID, r *Rows, x *AbsorbExclusion) error {
	seq := x.ObservationSeq
	if err := matchSeq(o, r, seq, x.identity()); err != nil {
		return err
	}
	if slices.ContainsFunc(r.Absorptions, func(a Absorption) bool { return a.Seq == seq }) {
		return fmt.Errorf("%w (observation %d)", ErrExclusionAbsorbed, seq)
	}
	if excludedSeq(r, seq) {
		return fmt.Errorf("%w (observation %d)", ErrExclusionExists, seq)
	}
	return nil
}

// judgeStandIn — 흡수한 기록 rows를 조건 rd로 읽을 때 t를 대신하는 결과가 있는가. 기록할 때와 머지를 만들 때 같은 이 함수를
// 쓴다. 여러 결과의 계층을 합쳐서 채우지 않는다.
func judgeStandIn(t ExclusionTarget, rows *Rows, rd *reading) StandInJudgment {
	none := func(why string) StandInJudgment { return StandInJudgment{State: StandInNone, Why: why} }
	refOf := func(r ResultRecord) *StandInRef {
		return &StandInRef{Source: r.Source, CollectedAtNs: r.CollectedAtNs, CoveredLayers: sortedSet(r.CoveredLayers),
			MissingLayers: sortedSet(r.MissingLayers)}
	}
	if rd.processed(t.Source) {
		if i := slices.IndexFunc(rows.Results, func(r ResultRecord) bool { return r.Source == t.Source }); i >= 0 {
			return StandInJudgment{State: StandInSame, By: refOf(rows.Results[i])}
		}
	}
	// 지켜야 할 계층.
	found := t.Assets > 0 || t.Edges > 0
	need := t.CoveredLayers
	if len(need) == 0 {
		switch {
		case !found && !t.RawCapture:
			return StandInJudgment{State: StandInNotNeeded}
		case found && len(t.MissingLayers) > 0: // JVM을 정적으로만 읽은 결과 등
			need = t.MissingLayers
		default:
			return none(StandWhyCompletenessNone)
		}
	}
	switch {
	case t.IsGap:
		return none(StandWhyGapResult)
	case t.UnitWeak:
		return none(StandWhyWeakUnit)
	case t.CollectedAtNs == 0:
		return none(StandWhyNoCollectedAt)
	}

	at := map[int64]int{}
	var later []ResultRecord
	weak, same, untimed := false, false, false
	for _, r := range rows.Results {
		if r.NodeID != t.NodeID || r.UnitKey != t.UnitKey || r.IsGap || IsLegacySource(r.Source) || r.Source == t.Source {
			continue
		}
		weak = weak || r.UnitWeak
		switch {
		case r.CollectedAtNs == 0:
			untimed = true
		case r.CollectedAtNs == t.CollectedAtNs:
			same = true
		case r.CollectedAtNs > t.CollectedAtNs:
			at[r.CollectedAtNs]++
			later = append(later, r)
		}
	}
	switch {
	case weak:
		return none(StandWhyWeakUnit)
	case len(later) == 0 && same:
		return none(StandWhySameTime)
	case len(later) == 0 && untimed:
		return none(StandWhyNoCollectedAt)
	case len(later) == 0:
		return none(StandWhyNoLater)
	}
	slices.SortFunc(later, func(a, b ResultRecord) int {
		return cmp.Or(cmp.Compare(b.CollectedAtNs, a.CollectedAtNs), cmpSource(a.Source, b.Source))
	})
	fails := func(r ResultRecord) string {
		switch {
		case at[r.CollectedAtNs] > 1:
			return StandWhyTimeConflict
		case !rd.processed(r.Source):
			return StandWhyNotProcessed
		}
		for _, l := range need {
			if !slices.Contains(r.CoveredLayers, l) {
				return StandWhyLayerNotCovered
			}
		}
		for _, l := range need {
			if slices.Contains(r.MissingLayers, l) {
				return StandWhyLayerMissing
			}
		}
		return ""
	}
	for _, r := range later {
		if fails(r) == "" {
			return StandInJudgment{State: StandInLimited, Why: StandWhyPartialUnknown, By: refOf(r)}
		}
	}
	return none(fails(later[0])) // 가장 늦은 결과가 맞지 않은 이유를 든다
}

func sortedSet(s []string) []string {
	s = slices.Clone(s)
	slices.Sort(s)
	return emptyNil(slices.Compact(s))
}

// ExclusionStatus — 유효한 제외 하나와 지금의 판단.
type ExclusionStatus struct {
	AbsorbExclusion
	// Absorbable — 지금은 흡수할 수 있는 관측이다: v0.43.0까지 맞는 정책이 없어 제외했다(이슈 #15). 제외의 효력은 그대로이고, 취소하면
	// 흡수할 수 있다.
	Absorbable bool
	// Now — Targets와 같은 순서의 지금 판단. 기록할 때의 판단은 Targets[i].Judgment에 그대로 있다.
	Now []StandInJudgment
}

// statusOf — 유효한 제외들의 지금 판단. 대상마다 그 노드의 현재 처리 조건으로 본다.
func statusOf(rows *Rows, keys Keys) []ExclusionStatus {
	rd := rows.reading(keys)
	var out []ExclusionStatus
	for _, x := range effectiveExclusions(rows) {
		s := ExclusionStatus{AbsorbExclusion: x, Absorbable: x.NotReproduced == ReasonNoPolicy && x.ObservedRuleset == keys.Ruleset()}
		for _, t := range x.Targets {
			s.Now = append(s.Now, judgeStandIn(t, rows, rd))
		}
		out = append(out, s)
	}
	return out
}

// Excluder — 반영 제외를 미리 보고, 확인한 판단 그대로일 때만 기록하고, 취소한다. 명령과 화면이 같은 것을 쓴다.
type Excluder struct {
	Store  Store
	Ledger Ledger
	// Current — 지금 쓰는 자산 스코프 정책(없으면 빈 값). 현재 처리 조건을 정한다.
	Current Policy
	// Policies — 쓰지 않는다(이슈 #15). 흡수할 수 있는지는 규칙 판만으로 정한다. 기록에는 해시를 남긴다.
	Policies []Policy
}

// prepare — 상류에서 대상 관측을 읽어 판단을 뺀 기록을 만든다. 관측과 원천 결과는 내용으로 식별되어 바뀌지 않으므로 잠금 밖에서
// 읽어도 된다.
func (e *Excluder) prepare(ctx context.Context, seq int64) (AbsorbExclusion, error) {
	var none AbsorbExclusion
	a := &Absorber{Store: e.Store, Ledger: e.Ledger, Policies: append([]Policy{e.Current}, e.Policies...)}
	if err := a.sameOrg(); err != nil {
		return none, err
	}
	a, err := a.bound(ctx)
	if err != nil {
		return none, err
	}
	obs, err := a.Ledger.Observation(seq)
	if err != nil {
		return none, queryFailed(err)
	}
	if obs == nil {
		return none, fmt.Errorf("%w: observation %d is not in the history of organization %s", ErrExclusionTarget, seq, e.Store.Org())
	}
	// 기록이 이 이력의 것인지부터 본다. 아니면 흡수 · 재현 여부를 말할 수 없다.
	if err := CheckHistory(ctx, e.Store, a.Ledger, []string{obs.NodeID}); err != nil {
		return none, err
	}
	if isLegacy(*obs) {
		return none, fmt.Errorf("%w (observation %d was ingested without a source and needs no policy)", ErrExclusionReproducible, seq)
	}
	reason := unprocessable(obs)
	if reason == "" {
		return none, fmt.Errorf("%w (observation %d)", ErrExclusionReproducible, seq)
	}
	x := AbsorbExclusion{Action: ExclusionExclude, NodeID: obs.NodeID, ObservationSeq: seq, ObservationKey: obs.ObservationKey,
		ObservedProcessingKey: obs.ProcessingKey, ObservedRuleset: obs.RulesetVersion, NotReproduced: reason,
		ProcessingKey: normalize.ProcessingKey(normalize.RulesetVersion, obs.NodeID, e.Current.Policy), Ruleset: normalize.RulesetVersion}
	for _, p := range a.Policies {
		if p.SHA256 != "" {
			x.PolicySHA256 = append(x.PolicySHA256, p.SHA256)
		}
	}
	x.PolicySHA256 = sortedSet(x.PolicySHA256)
	ids, recs, results, err := a.sources(obs)
	if err != nil {
		return none, err
	}
	if len(ids) == 0 {
		return none, fmt.Errorf("%w: observation %d lists no source", ErrLedgerChanged, seq)
	}
	for i, full := range results {
		res := full.Result
		// 구성 요소 수는 정책을 적용하기 전의 것이다. 정책이 뺄 자산도 근거다.
		fs, err := normalize.DeriveFindings(res, "", "")
		if err != nil {
			return none, fmt.Errorf("reading result %s: %w", ids[i], err)
		}
		r := recs[i]
		x.Targets = append(x.Targets, ExclusionTarget{Source: ids[i], NodeID: r.NodeID, UnitKey: r.UnitKey, UnitWeak: r.UnitWeak,
			IsGap: r.IsGap, CollectedAtNs: r.CollectedAtNs, CoveredLayers: sortedSet(r.CoveredLayers), MissingLayers: sortedSet(r.MissingLayers),
			Assets: len(fs), Edges: len(res.GetObservedEdges()), RawCapture: len(res.GetRawCapture()) > 0})
	}
	slices.SortFunc(x.Targets, func(a, b ExclusionTarget) int { return cmpSource(a.Source, b.Source) })
	return x, nil
}

// judged — 지금 기록으로 판단과 지문을 채운다.
func (e *Excluder) judged(x AbsorbExclusion, rows *Rows) (AbsorbExclusion, error) {
	if err := checkExcludable(e.Store.Org(), rows, &x); err != nil {
		return AbsorbExclusion{}, err
	}
	x = cloneExclusion(x)
	rd := rows.reading(CurrentKeys(e.Current.Policy))
	for i := range x.Targets {
		x.Targets[i].Judgment = judgeStandIn(x.Targets[i], rows, rd)
	}
	fp, err := x.fingerprint(string(e.Store.Org()))
	if err != nil {
		return AbsorbExclusion{}, err
	}
	x.Fingerprint = fp
	return x, nil
}

// Preview — 제외하면 남을 기록을 판단 · 지문과 함께 돌려준다. 아무것도 쓰지 않는다. 확인한 Fingerprint를 [Excluder.Exclude]에 준다.
func (e *Excluder) Preview(ctx context.Context, seq int64) (AbsorbExclusion, error) {
	x, err := e.prepare(ctx, seq)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	rows, err := e.Store.Rows(ctx)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	return e.judged(x, rows)
}

// Exclude — 관측 seq를 반영에서 제외한다. 노드의 잠금 안에서 판단을 다시 세어 confirmed와 다르면 아무것도 쓰지 않는다.
func (e *Excluder) Exclude(ctx context.Context, seq int64, confirmed, operator, reason string) (AbsorbExclusion, error) {
	x, err := e.prepare(ctx, seq)
	if err != nil {
		return AbsorbExclusion{}, err
	}
	return e.Store.ExcludeObservation(ctx, x.NodeID, func(rows *Rows) (AbsorbExclusion, error) {
		now, err := e.judged(x, rows)
		if err != nil {
			return AbsorbExclusion{}, err
		}
		if confirmed == "" || now.Fingerprint != confirmed {
			return AbsorbExclusion{}, fmt.Errorf("%w (observation %d)", ErrExclusionChanged, seq)
		}
		now.Operator, now.Reason = strings.TrimSpace(operator), strings.TrimSpace(reason)
		return now, nil
	})
}

// Cancel — 제외 기록 seq(관측 번호가 아니라 기록의 순번)를 취소한다. 대상 관측이 이력에 있으면 미반영으로 돌아간다.
func (e *Excluder) Cancel(ctx context.Context, seq int64, operator, reason string) (AbsorbExclusion, error) {
	return e.Store.CancelExclusion(ctx, seq, strings.TrimSpace(operator), strings.TrimSpace(reason))
}

// cloneExclusion — 깊은 사본. 넘긴 입력 · 돌려준 값 · 읽은 행을 바꿔도 저장한 기록은 그대로다.
func cloneExclusion(x AbsorbExclusion) AbsorbExclusion {
	x.PolicySHA256 = emptyNil(slices.Clone(x.PolicySHA256))
	x.Targets = slices.Clone(x.Targets)
	for i := range x.Targets {
		t := &x.Targets[i]
		t.CoveredLayers, t.MissingLayers = emptyNil(slices.Clone(t.CoveredLayers)), emptyNil(slices.Clone(t.MissingLayers))
		if t.Judgment.By != nil {
			by := *t.Judgment.By
			by.CoveredLayers, by.MissingLayers = emptyNil(slices.Clone(by.CoveredLayers)), emptyNil(slices.Clone(by.MissingLayers))
			t.Judgment.By = &by
		}
	}
	if len(x.Targets) == 0 {
		x.Targets = nil
	}
	return x
}

// cancelRecord — 대상 제외 t를 취소하는 기록. 대상의 관측을 그대로 들어, 읽는 쪽이 무엇의 취소인지 바로 안다.
func cancelRecord(t AbsorbExclusion, operator, reason string) AbsorbExclusion {
	return AbsorbExclusion{Action: ExclusionCancel, NodeID: t.NodeID, ObservationSeq: t.ObservationSeq, ObservationKey: t.ObservationKey,
		ObservedProcessingKey: t.ObservedProcessingKey, ObservedRuleset: t.ObservedRuleset, ProcessingKey: t.ProcessingKey,
		Ruleset: t.Ruleset, NotReproduced: t.NotReproduced, CancelOf: t.Seq, Operator: operator, Reason: reason}
}
