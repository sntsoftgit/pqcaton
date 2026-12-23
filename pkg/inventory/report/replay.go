// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report

import (
	"context"
	"fmt"
	"slices"

	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// ReplayTargets — 재현의 대상 노드: 선언과, 재현할 순번까지의 기록만으로 고른다(MergeTargets). 이력으로 넓히지 않고, 그 뒤에 흡수한
// 기록의 이름도 쓰지 않는다. 그래야 같은 순번의 재현이 나중의 흡수로 달라지지 않는다.
func ReplayTargets(d decl.Declaration) merge.NodesAt {
	return func(r *merge.Rows) []string { return MergeTargets(r, d.Nodes) }
}

// BuildReplay — 순번 at의 머지를 재현해 선언과 대조한다(이슈 #13). 대상 노드는 [ReplayTargets]로, 처리 조건은 지금 정책으로 정한다.
// 이력은 읽지 않으므로 미반영 확인은 하지 않는다. 결과는 열람 전용이다.
func BuildReplay(ctx context.Context, store merge.Store, d decl.Declaration, policy *scope.AssetPolicy, at int64) (*Result, error) {
	return BuildReplayRange(ctx, store, d, policy, 1, at)
}

// BuildReplayRange — 장부 순번 from ~ to 구간의 기록으로 재현한 머지를 선언과 대조한다(이슈 #14, merge.BuildRange). 대조는 지금 선언 ·
// 정책으로 한다. 구간에 흡수가 없는 대상 노드는 Result.Replay.NoAbsorbInRange에 있다. 결과는 열람 전용이다.
func BuildReplayRange(ctx context.Context, store merge.Store, d decl.Declaration, policy *scope.AssetPolicy, from, to int64) (*Result, error) {
	return fromRange(merge.BuildRange(ctx, store, from, to, ReplayTargets(d), merge.CurrentKeys(policy)))(d)
}

// BuildReplayRangeAt — [BuildReplayRange]를 재처리 순번 transition으로 고정한 것(이슈 #15, merge.BuildRangeAt).
func BuildReplayRangeAt(ctx context.Context, store merge.Store, d decl.Declaration, policy *scope.AssetPolicy, from, to, transition int64) (*Result, error) {
	return fromRange(merge.BuildRangeAt(ctx, store, from, to, transition, ReplayTargets(d), merge.CurrentKeys(policy)))(d)
}

func fromRange(rv *merge.ReplayView, err error) func(decl.Declaration) (*Result, error) {
	return func(d decl.Declaration) (*Result, error) {
		if err != nil {
			return nil, err
		}
		rv.Identity.DeclDigest = decl.DigestV1(d)
		return FromReplay(rv, d)
	}
}

// FromReplay — 재현한 머지를 선언과 대조한다. 대조 규칙은 [FromMerge]와 같고, 결과에 재현 표지(Result.Replay)가 붙는다. 표지는
// 머지(merge.View.Replay)에서 오므로, rv.View를 FromMerge에 바로 넘겨도 붙는다.
func FromReplay(rv *merge.ReplayView, d decl.Declaration) (*Result, error) {
	return FromMerge(rv.View, d)
}

// IsReplay — 재현한 머지로 만든 보고서면 참이다. 세션 · 재검토 · 확정은 이것을 거절한다.
func (r *Result) IsReplay() bool {
	return r != nil && (r.Replay != nil || (r.Merge != nil && r.Merge.Replay() != nil))
}

// TimelineOf — 선언 d로 본 머지 타임라인(merge.BuildTimeline). 대상 노드는 [BuildReplay]와 같이 줄마다 정하고, 칸마다 식별에 선언
// 지문을 채운다.
func TimelineOf(ctx context.Context, store merge.Store, d decl.Declaration, policy *scope.AssetPolicy, before int64, limit int) (*merge.Timeline, error) {
	t, err := merge.BuildTimeline(ctx, store, ReplayTargets(d), merge.CurrentKeys(policy), before, limit)
	if err != nil {
		return nil, err
	}
	dd := decl.DigestV1(d)
	for i := range t.Slots {
		t.Slots[i].Identity.DeclDigest = dd
	}
	return t, nil
}

// ReplayDiff — 최신 칸의 재현과 지금 머지의 차이(결정 2). 재현은 이력을 읽지 않으므로, 지금 머지가 이력으로 대상 노드를 넓혔거나
// 옛 통신 키를 이력의 원문으로 옮겼으면 버전이 다르다. 견주었으면 Compared가 참이고, 차이가 없으면 Differs가 거짓이다. 견주지 않았으면
// NotCompared에 까닭이 있다(최신 칸이 아니면 비어 있다).
type ReplayDiff struct {
	Compared    bool
	NotCompared string
	Differs     bool
	// WidenedNodes — 지금 머지에만 있는 대상 노드(이력으로 넓힌 것).
	WidenedNodes []string
	// ReplayVersion · CurrentVersion — 두 머지의 버전.
	ReplayVersion, CurrentVersion string
}

// CompareReplay — 재현 보고서 replay와 지금의 머지 보고서 current를 견준다. 재현이 처음부터의 최신 칸(From = 1, At = Head)이 아니면
// 견주지 않는다(빈 값).
// 두 머지가 읽은 장부 순번이 다르면(재현한 뒤 지금 머지를 만들기 전에 다른 쓰기가 커밋됐으면) 견주지 않고 그 까닭을 남긴다: 그 차이를
// 이력의 영향으로 설명하면 틀린다.
func CompareReplay(replay, current *Result) ReplayDiff {
	if replay == nil || replay.Replay == nil || current == nil || current.Merge == nil || replay.Replay.At != replay.Replay.Head ||
		replay.Replay.From != 1 {
		return ReplayDiff{}
	}
	if h := current.Merge.Head; h != replay.Replay.At {
		return ReplayDiff{NotCompared: fmt.Sprintf("the ledger moved from commit %d to %d while the latest merge was built; replay commit %d again "+
			"to compare", replay.Replay.At, h, h)}
	}
	d := ReplayDiff{Compared: true, ReplayVersion: replay.Replay.Version, CurrentVersion: current.Merge.Version}
	for _, n := range current.Merge.Nodes {
		if !slices.Contains(replay.Replay.Nodes, n) {
			d.WidenedNodes = append(d.WidenedNodes, n)
		}
	}
	d.Differs = d.ReplayVersion != d.CurrentVersion || len(d.WidenedNodes) > 0
	return d
}
