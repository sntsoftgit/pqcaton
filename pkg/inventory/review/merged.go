// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

// BasisRuleMergeV1 — 머지 기반 세션의 근거 계산식 판(설계안 5.11). 결과 폴더로 연 세션의 계산식([BasisOf])에
// 「확인하지 못한 이유」와 「걸린 제거 기록의 순번」을 더한다. 머지에서는 같은 검출이 최근 결과에서 확인되지 않거나
// 제거 · 취소가 새로 걸려도 관측 지문은 그대로라, 이 둘을 세지 않으면 사람이 본 적 없는 상태 변화가 서명을 살려 둔다.
//
// 결과 폴더로 연 옛 세션은 이 칸이 없고 해시도 전과 같다. 원장 행과 델타 비교가 그 해시를 들고 있다. 원장 행에도 같은 값이
// 남는다(decision.Judgment.BasisRule). 값의 원본은 decision이다(review가 decision을 쓰고 그 반대는 아니다).
const BasisRuleMergeV1 = decision.BasisRuleMergeV1

// MergeRef — 세션이 머지 기반으로 열렸다는 기록. 확정 · 재검토가 머지를 다시 만들어 이 값과 견준다.
type MergeRef struct {
	// Version — 세션을 연 머지 버전(merge.Version). 흡수 · 제거 · 상류 적재가 바뀌면 달라진다.
	Version string `json:"version"`
	// DeclarationDigest — 세션을 연 선언의 지문(decl.DigestV1).
	DeclarationDigest string `json:"declaration_digest"`
	// ProcessingKey — 세션을 연 처리 조건(규칙 묶음 · 정책)의 대표 값(merge.Keys.Representative). 모든 노드가 같으면 그
	// 처리 조건 자체라 v0.38.0까지의 세션과 같은 값이다. 확정 · 재검토는 이 값으로 견준다.
	ProcessingKey string `json:"processing_key"`
	// NodeProcessingKeys — 정책의 node 칸 때문에 처리 조건이 다른 노드의 키(merge.Keys.ByNode). 모든 노드가 같으면 없다. 옛 세션도
	// 없으며 「모든 노드가 ProcessingKey 하나」로 읽는다. 대표 값이 이 목록을 담으므로 견주는 데는 쓰지 않고 기록으로 둔다.
	NodeProcessingKeys map[string]string `json:"node_processing_keys,omitempty"`
	// Nodes — 머지 대상 노드. 정렬해 둔다.
	Nodes []string `json:"nodes"`
	// BasisRule — 근거 계산식 판. 지금은 [BasisRuleMergeV1] 하나다.
	BasisRule string `json:"basis_rule"`

	// unreprocessed — 다시 처리할 수 있는데 하지 않은 흡수 관측의 수(report.Result.Unreprocessed). 지금의 머지로 만든 기록에만 있고
	// 파일에 적지 않는다. [CheckMerge]가 본다.
	unreprocessed int
}

// BasisRule — 이 세션의 근거 계산식 판. 결과 폴더로 연 세션은 빈 값이다.
func (sf Session) BasisRule() string {
	if sf.Merge == nil {
		return ""
	}
	return sf.Merge.BasisRule
}

// Basis — 이 세션이 항목의 근거를 셈하는 값. 판정 서명 · 원장 행 · 델타 비교 · 회차 넘김이 모두 이것을 쓴다.
// 호출 자리마다 계산식을 고르면 한 자리만 옛 식으로 남아 같은 항목이 두 해시를 갖는다.
func (sf Session) Basis(it Item) string {
	parts := basisParts(it, sf.RulesetVersion)
	if sf.BasisRule() == BasisRuleMergeV1 {
		parts = append(parts, "basis_rule="+BasisRuleMergeV1)
		for _, why := range it.Unconfirmed {
			parts = append(parts, "unconfirmed="+why)
		}
		for _, seq := range it.Removals {
			parts = append(parts, fmt.Sprintf("removal=%d", seq))
		}
	}
	return decision.HashBasis(parts...)
}

// ErrMergeRef — 세션 파일의 머지 기록이 읽을 수 없는 꼴이다.
var ErrMergeRef = errors.New("session merge record")

// checkMergeRef — 모르는 계산식 판의 세션을 읽지 않는다. 읽으면 옛 계산식으로 해시해 서명이 모두 어긋나거나, 더 나쁘게는
// 새 판이 세던 변화를 놓친다.
func checkMergeRef(sf Session) error {
	m := sf.Merge
	if m == nil {
		return nil
	}
	if m.BasisRule != BasisRuleMergeV1 {
		return fmt.Errorf("%w: basis rule %q is not known to this build (knows %s)", ErrMergeRef, m.BasisRule, BasisRuleMergeV1)
	}
	if m.Version == "" || m.DeclarationDigest == "" || m.ProcessingKey == "" || len(m.Nodes) == 0 {
		return fmt.Errorf("%w: version, declaration digest, processing key and nodes are all required", ErrMergeRef)
	}
	if !slices.IsSorted(m.Nodes) || slices.ContainsFunc(m.Nodes, func(n string) bool { return strings.TrimSpace(n) == "" }) {
		return fmt.Errorf("%w: nodes must be sorted and non-empty", ErrMergeRef)
	}
	return nil
}

// ErrNotMerged — 머지 기반 세션을 결과 폴더 보고서로 세우려 했다.
var ErrNotMerged = errors.New("the report was not built from the merge")

// MergeRefOf — 머지 기반 보고서 r과 그것을 대조한 선언 d의 기록. 세션을 열 때와 확정 · 재검토 때 같은 함수로 만들어 견준다.
func MergeRefOf(r *report.Result, d decl.Declaration) (*MergeRef, error) {
	if r == nil || r.Merge == nil {
		return nil, ErrNotMerged
	}
	// 재현한 머지는 지금의 머지가 아니다. 그 기록으로 세션을 열거나 확정 · 재검토의 기준으로 견주지 않는다(이슈 #13 요구 5).
	if r.IsReplay() {
		return nil, merge.ErrReplayReadOnly
	}
	nodes := slices.Clone(r.Merge.Nodes)
	slices.Sort(nodes)
	return &MergeRef{Version: r.Merge.Version, DeclarationDigest: decl.DigestV1(d), ProcessingKey: r.Merge.ProcessingKey,
		NodeProcessingKeys: r.Merge.Keys.NodeMap(), Nodes: slices.Compact(nodes), BasisRule: BasisRuleMergeV1,
		unreprocessed: len(r.Unreprocessed())}, nil
}

// FromMerged — 머지 기반 보고서(report.BuildMerged)로 세션을 세운다(설계안 5.11 셋째 단계). 항목 · 정책 결론 칸은
// [FromReport]와 같고, 세션에 머지 기록과 근거 계산식 판([BasisRuleMergeV1])을 단다. policy는 r을 만든 그 정책이다.
func FromMerged(r *report.Result, d decl.Declaration, orgName string, policy *scope.AssetPolicy) (*Built, error) {
	ref, err := MergeRefOf(r, d)
	if err != nil {
		return nil, err
	}
	if len(ref.Nodes) == 0 {
		return nil, fmt.Errorf("%w: the merge has no node linked to the declaration", ErrMergeRef)
	}
	b, err := FromReport(r, d, orgName)
	if err != nil {
		return nil, err
	}
	b.Session.ScopePolicyDigestV1 = invscope.PolicyDigest(policy)
	b.Session.Merge = ref
	b.Unabsorbed, b.Unreprocessed = r.UnabsorbedCount(), len(r.Unreprocessed())
	return b, nil
}

// ErrMergeStale — 머지 기반 세션이 지금의 머지와 맞지 않아 확정할 수 없다. 재검토(rereview)나 흡수(absorb)가 먼저다.
var ErrMergeStale = errors.New("the session no longer matches the merge")

// CheckMerge — 확정 전에 머지 기반 세션이 지금의 머지와 같은 것을 보고 있는지 견준다(설계안 5.11 셋째 단계). now는 확정 때
// 다시 만든 머지의 기록([MergeRefOf]), unabsorbed는 상류에 있으나 흡수하지 않은 관측의 수, unmigrated는 옛 통신 키를 옮기지 못한
// 유효한 제거의 수(report.Result.UnmigratedRemovals, v0.41.0)다. 결과 폴더 세션은 견주지 않는다.
//
// 선언이 바뀌었거나 머지 버전 · 처리 조건 · 대상 노드가 바뀌었으면 사람이 본 것과 지금의 근거가 다르다. 흡수하지 않은 관측이
// 있으면 머지가 상류의 최신을 덮지 못한다. 재처리하지 않은 관측(now가 센다, 이슈 #15)이 있으면 관리 여부나 자산이 빠져 있을 수 있다. 옮기지 못한 옛 제거가 있으면 그 제거가 빼던 항목이 안전하게 빠졌는지 모른다. 어느
// 쪽이든 확정하면 서명이 본 적 없는 상태에 붙는다.
func CheckMerge(sf Session, now *MergeRef, unabsorbed, unmigrated int) error {
	if sf.Merge == nil {
		return nil
	}
	if now == nil {
		return fmt.Errorf("%w: the merge could not be rebuilt", ErrMergeStale)
	}
	m := sf.Merge
	switch {
	case m.DeclarationDigest != now.DeclarationDigest:
		return fmt.Errorf("%w: the declaration changed since the session was opened; run pqcaton-decide rereview and judge again", ErrMergeStale)
	case m.ProcessingKey != now.ProcessingKey:
		return fmt.Errorf("%w: the processing conditions (ruleset, policy) differ from the session's; run pqcaton-decide rereview", ErrMergeStale)
	case !slices.Equal(m.Nodes, now.Nodes):
		return fmt.Errorf("%w: the merged nodes changed (%s → %s); run pqcaton-decide rereview", ErrMergeStale,
			strings.Join(m.Nodes, ","), strings.Join(now.Nodes, ","))
	case unabsorbed > 0:
		return fmt.Errorf("%w: %d observation(s) in the pqcota history are not absorbed; run pqcaton-decide absorb, then rereview",
			ErrMergeStale, unabsorbed)
	case now.unreprocessed > 0:
		return fmt.Errorf("%w: %d absorbed observation(s) are not reprocessed yet, so the current asset-scope policy cannot be applied to them; "+
			"run pqcaton-decide reprocess (or absorb, if their originals are only in the pqcota history), then rereview", ErrMergeStale, now.unreprocessed)
	case unmigrated > 0:
		return fmt.Errorf("%w: %d old edge removal(s) could not be moved to the current edge key and hold their items; "+
			"see pqcaton-report -merged, cancel them (pqcaton-decide cancel-removal), remove again what still has to go (remove-item), "+
			"then rereview", ErrMergeStale, unmigrated)
	case m.Version != now.Version:
		return fmt.Errorf("%w: the merge changed since the session was opened (absorbed, removed or reloaded); run pqcaton-decide rereview",
			ErrMergeStale)
	}
	return nil
}

// requireSnapshots — 머지 기반 세션에서 계획에 고른 항목은 근거마다 상류 스냅샷 지문이 있어야 한다. 결과 폴더 세션은 전처럼
// 지문 없는 근거를 허용한다(이 기계 스캔은 상류 스냅샷이 없다). 머지의 근거는 원천 결과로 식별되므로, 그 결과를 현재 처리
// 조건으로 재현해 흡수한 관측의 스냅샷이 없으면 계획이 상류에서 되짚을 위치가 없다.
//
// 근거가 하나도 없는 항목(최근 결과에서 관측하지 못한 선언 자산 등)도 막는다. 근거마다 보는 검사만 두면 빈 목록이 그대로
// 통과해, 스냅샷 참조가 없는 계획이 나간다.
func requireSnapshots(sf Session, it Item) error {
	if sf.Merge == nil {
		return nil
	}
	if len(it.Sources) == 0 {
		return planErr(decision.PlanNoSnapshot, fmt.Errorf("item %s has no observed evidence, so there is no pqcota snapshot to point to; "+
			"collect and absorb an observation of it, then rereview, or leave it out of the plan", it.ID))
	}
	for _, s := range it.Sources {
		if s.SnapshotDigest == "" {
			return planErr(decision.PlanNoSnapshot, fmt.Errorf("item %s: evidence %s has no pqcota snapshot to point to "+
				"(no observation reproduced under the current conditions was absorbed, or its snapshot can no longer be read); "+
				"absorb, then rereview, or leave it out of the plan", it.ID, s.FindingID))
		}
	}
	return nil
}

// sameMergeRef — 두 머지 기록이 같은 머지를 가리키나. 둘 다 없으면 같다(결과 폴더 세션).
func sameMergeRef(a, b *MergeRef) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Version == b.Version && a.DeclarationDigest == b.DeclarationDigest && a.ProcessingKey == b.ProcessingKey &&
		slices.Equal(a.Nodes, b.Nodes) && a.BasisRule == b.BasisRule
}

// JudgedRefs — 세션 항목의 근거를 확정 때 고정한 보존 기록으로(merge.View.Judged). 정책이 뺀 근거도 넣는다: 근거 해시에 들어간
// 근거다.
func JudgedRefs(it Item) []merge.JudgedRef {
	var out []merge.JudgedRef
	for _, s := range it.Sources {
		out = append(out, merge.JudgedRef{SourceNodeID: s.SourceNodeID, FindingID: s.FindingID, Fingerprint: s.Fingerprint,
			Result: s.Result, ProcessingKey: s.ProcessingKey, Observations: slices.Clone(s.Observations)})
	}
	for _, s := range it.ExcludedSources {
		out = append(out, merge.JudgedRef{SourceNodeID: s.SourceNodeID, FindingID: s.FindingID, Fingerprint: s.Fingerprint,
			Result: s.Result, ProcessingKey: s.ProcessingKey, Observations: slices.Clone(s.Observations)})
	}
	return out
}

// PinnedItems — 세션의 항목 전부를 확정 고정의 꼴로(이슈 #15 결정 8). 정책이 뺀 근거와 관리 여부를 확인하지 못한 근거를 갈라 적는다.
// 자동통과도 넣는다: 계획에 들 수 있고, 무엇을 관리 대상으로 보고 확정했는지에 든다.
func PinnedItems(sf Session) []merge.PinnedItem {
	out := []merge.PinnedItem{}
	for _, it := range All(sf) {
		p := merge.PinnedItem{ID: it.ID, State: it.State, Managed: string(ManagedOf(it)), Basis: sf.Basis(it)}
		for _, s := range it.Sources {
			m := merge.PinManaged
			if s.ManagementUnknown {
				m = merge.PinUnknown
			}
			p.Evidence = append(p.Evidence, merge.PinnedEvidence{Management: m, SourceNodeID: s.SourceNodeID, FindingID: s.FindingID,
				Fingerprint: s.Fingerprint, SnapshotDigest: s.SnapshotDigest, SnapshotV2: s.SnapshotDigestV2, Result: s.Result, ProcessingKey: s.ProcessingKey,
				Observations: slices.Clone(s.Observations)})
		}
		for _, s := range it.ExcludedSources {
			p.Evidence = append(p.Evidence, merge.PinnedEvidence{Management: merge.PinExcluded, SourceNodeID: s.SourceNodeID, FindingID: s.FindingID,
				Fingerprint: s.Fingerprint, Result: s.Result, ProcessingKey: s.ProcessingKey, Observations: slices.Clone(s.Observations)})
		}
		out = append(out, p)
	}
	return out
}
