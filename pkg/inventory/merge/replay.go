// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// 과거 머지 재현(이슈 #13 결정 2 · 3 · 4 · 7). 순번 N의 머지는 장부 순번이 N 이하인 기록만으로 [Build]가 만든 머지다. 이력은 읽지
// 않는다: 이력을 확인하지 못했을 때의 Build와 같다. 그래서 최신 칸(N = Head)의 재현은 지금 머지와 다를 수 있다. 지금 머지가 이력으로
// 대상 노드를 넓혔거나 옛 통신 키를 이력의 원문으로 옮겼을 때다. 그 차이는 보고서가 표시한다.
//
// 구간 재현(이슈 #14): 순번 S ~ E의 머지는 [Rows.Range](S, E)의 기록으로 만든 머지다. S = 1이면 순번 E의 재현과 같다.

// ReplayRule — 재현 계산식의 판. 같은 기록 · 같은 순번 · 같은 조건이면 같은 판에서는 같은 머지가 나온다.
// v2(이슈 #14): 식별에 시작 순번(From)이 들고, 구간 재현을 더했다. 1 ~ N은 v1의 순번 N 재현과 같은 머지다.
// v3(이슈 #15): 식별에 재처리 순번(Transition)이 들고, 정책의 적용 지문을 머지가 채운다.
const ReplayRule = "pqcaton-merge-replay/v3"

// ErrReplayNoHistory — 재현은 이력을 읽지 않는다. 재현한 머지의 [View.Check]는 이 까닭으로 「확인하지 않음」이다.
var ErrReplayNoHistory = errors.New("a replayed merge does not read the pqcota history")

// ReplayIdentity — 재현한 머지를 가리키는 값(결정 3). 둘이 같으면 같은 머지다. DeclDigest는 대상 노드를 정한 선언 파일의
// 지문이고, 보고서가 채운다. PolicyDigest는 관리 · 제외를 정한 정책의 적용 지문이다. **관측 당시의 정책이 아니라 재현할 때 준 정책이다.**
//
// Transition은 재현이 쓴 마지막 재처리 커밋의 순번이다(0이면 재처리를 쓰지 않음). 재처리는 옛 관측을 읽는 방법을 바꾸므로, 같은 구간이라도
// 재처리 전과 뒤의 재현이 다를 수 있다. 이 값을 주면 뒤에 더 재처리해도 같은 머지가 나온다([BuildRangeAt]).
type ReplayIdentity struct {
	Org          org.ID   `json:"org"`
	From         int64    `json:"from"` // 시작 순번(1이면 처음부터)
	Seq          int64    `json:"seq"`  // 끝 순번
	Transition   int64    `json:"transition"`
	VersionRule  string   `json:"version_rule"`
	ReplayRule   string   `json:"replay_rule"`
	KeysDigest   string   `json:"keys_digest"`
	Nodes        []string `json:"nodes"`
	DeclDigest   string   `json:"decl_digest,omitempty"`
	PolicyDigest string   `json:"policy_digest,omitempty"`
}

// KeysDigest — 노드별 처리 조건의 지문. 노드 순으로 적어 해시한다.
func KeysDigest(k Keys) string {
	var b strings.Builder
	fmt.Fprintf(&b, "default\x1f%s\n", k.Default)
	for _, n := range slices.Sorted(maps.Keys(k.ByNode)) {
		fmt.Fprintf(&b, "node\x1f%s\x1f%s\n", n, k.ByNode[n])
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// ReplayView — 순번 At의 머지. **열람 전용이다**(결정 6): 항목에는 재현 표지가 붙어, 그것으로 만든 제거는 저장소가 쓰지 않는다.
// 세션 · 재검토 · 확정은 보고서 층에서 거절한다.
type ReplayView struct {
	*View
	From   int64        // 시작 순번(1이면 처음부터)
	At     int64        // 재현한 순번(끝 순번)
	Head   int64        // 읽은 시점의 마지막 순번
	Commit CommitRecord // 순번 At의 장부 줄(At이 0이면 빈 값)
	// FromCommit — 순번 From의 장부 줄. From이 1이고 그 줄이 전환(transition)이면 전환 전 기록 전부가 구간에 든다(결정 6).
	FromCommit CommitRecord
	// NoAbsorbInRange — 대상 노드 가운데 구간 안에 흡수가 하나도 없는 노드(정렬, 이슈 #14 결정 3). 「한 번도 관측되지 않음」과 가르려고
	// 따로 둔다. From이 1이면 「순번 At까지 흡수가 없음」이다.
	NoAbsorbInRange []string
	Identity        ReplayIdentity
}

// NodesAt — 재현할 순번까지로 좁힌 기록에서 대상 노드를 고른다(이슈 #13 검토). 대상을 전체 기록에서 고르면, 나중에 흡수한 결과가
// 새 별칭을 들고 와 같은 순번의 재현이 달라진다. 보고서는 선언과 그 기록으로 고른다(report.MergeTargets).
type NodesAt func(*Rows) []string

// FixedNodes — 기록과 상관없이 늘 같은 대상 노드.
func FixedNodes(nodes []string) NodesAt {
	return func(*Rows) []string { return slices.Clone(nodes) }
}

// BuildAt — 순번 at의 머지를 재현한다. 대상 노드는 nodes가 순번 at까지의 기록에서 고르고, 처리 조건은 호출하는 쪽이 정한다(이력으로
// 넓히지 않는다). at이 장부에 없으면 ErrReplaySeq다.
func BuildAt(ctx context.Context, store Store, at int64, nodes NodesAt, keys Keys) (*ReplayView, error) {
	return BuildRange(ctx, store, 1, at, nodes, keys)
}

// BuildRange — 장부 순번 from ~ to 구간의 기록으로 머지를 재현한다(이슈 #14). 기록은 [Rows.Range]로 고르고, 대상 노드는 nodes가
// **순번 to까지의 기록**에서 고른다(구간 사본이 아니다: from = 1이면 BuildAt(to)와 같다). 열람 전용이다. from · to가 장부에 없거나
// from > to면 ErrReplaySeq다.
func BuildRange(ctx context.Context, store Store, from, to int64, nodes NodesAt, keys Keys) (*ReplayView, error) {
	all, err := store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	return buildRange(ctx, store, all, from, to, all.LastReprocess(), nodes, keys)
}

// BuildRangeAt — [BuildRange]를 재처리 순번 transition으로 고정한 것. 장부의 재처리 커밋이거나 0이어야 하고, 아니면 ErrReplaySeq다. to보다
// 커도 된다. [BuildRange]는 읽는 시점의 마지막 재처리를 쓴다.
func BuildRangeAt(ctx context.Context, store Store, from, to, transition int64, nodes NodesAt, keys Keys) (*ReplayView, error) {
	all, err := store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	return buildRange(ctx, store, all, from, to, transition, nodes, keys)
}

func buildAt(ctx context.Context, store Store, all *Rows, at int64, nodes NodesAt, keys Keys) (*ReplayView, error) {
	return buildRange(ctx, store, all, 1, at, all.LastReprocess(), nodes, keys)
}

func buildRange(ctx context.Context, store Store, all *Rows, from, at, transition int64, nodes NodesAt, keys Keys) (*ReplayView, error) {
	// 재현할 수 있는 것은 장부의 줄이다. 전환 전의 기록(순번 0으로 읽음)만 따로 재현하지 않는다: 그 기록은 전환 줄(순번 1)의 칸이다.
	if !slices.ContainsFunc(all.Commits, func(c CommitRecord) bool { return c.Seq == at }) {
		return nil, fmt.Errorf("%w: %d (the ledger ends at %d)", ErrReplaySeq, at, all.Head)
	}
	if !slices.ContainsFunc(all.Commits, func(c CommitRecord) bool { return c.Seq == from }) || from > at {
		return nil, fmt.Errorf("%w: from %d to %d (the ledger ends at %d)", ErrReplaySeq, from, at, all.Head)
	}
	cut, err := all.At(at)
	if err != nil {
		return nil, fmt.Errorf("%w: %d (the ledger ends at %d)", ErrReplaySeq, at, all.Head)
	}
	rows, err := all.RangeAt(from, at, transition)
	if err != nil {
		return nil, err // 구간은 위에서 보았다. 남은 것은 재처리 순번이고, 오류가 그것을 적는다
	}
	v, err := Build(ctx, &atStore{Store: store, rows: rows}, Unreachable(store.Org(), ErrReplayNoHistory), nodes(cut), keys)
	if err != nil {
		return nil, err
	}
	v.Check = UpstreamCheck{Err: ErrReplayNoHistory}
	mark := func(items []Item) {
		for i := range items {
			items[i].replayAt = at
		}
	}
	mark(v.Merged.Items)
	mark(v.Merged.Removed)
	mark(v.Merged.Held)
	r := &ReplayView{View: v, From: from, At: at, Head: all.Head, Identity: ReplayIdentity{Org: store.Org(), From: from, Seq: at,
		VersionRule: VersionRule, ReplayRule: ReplayRule, KeysDigest: KeysDigest(keys), Nodes: slices.Clone(v.Nodes),
		Transition: transition, PolicyDigest: v.Merged.PolicyDigest}}
	absorbed := map[string]bool{}
	for _, a := range rows.Absorptions {
		absorbed[a.NodeID] = true
	}
	for _, n := range v.Nodes {
		if !absorbed[n] {
			r.NoAbsorbInRange = append(r.NoAbsorbInRange, n)
		}
	}
	for _, c := range all.Commits {
		if c.Seq == at {
			r.Commit = c
		}
		if c.Seq == from {
			r.FromCommit = c
		}
	}
	// 표지는 View에도 둔다: View만 떼어 보고서를 만들어도(report.FromMerge) 재현이라는 것이 따라간다.
	v.replay = r
	return r, nil
}

// Replay — 재현한 머지이면 그 재현, 지금 머지이면 nil이다.
func (v *View) Replay() *ReplayView {
	if v == nil {
		return nil
	}
	return v.replay
}

// IsReplay — 재현한 머지의 항목이면 참이다.
func (it Item) IsReplay() bool { return it.replayAt != 0 }

// atStore — 순번까지로 좁힌 기록만 보이는 저장소. 보존 원문도 좁힌 기록에 든 것만 돌려준다. 쓰기는 모두 거절한다.
type atStore struct {
	Store
	rows *Rows
}

func (a *atStore) Rows(context.Context) (*Rows, error) { return a.rows.clone(), nil }

func (a *atStore) PreservedSources(ctx context.Context, ids []SourceID) (map[SourceID]PreservedSource, error) {
	return a.Store.PreservedSources(ctx, slices.DeleteFunc(slices.Clone(ids), func(id SourceID) bool {
		return !slices.Contains(a.rows.PreservedSourceIDs, id)
	}))
}

func (a *atStore) PreservedSnapshots(ctx context.Context, digests []string) (map[string]*history.Snapshot, error) {
	return a.Store.PreservedSnapshots(ctx, slices.DeleteFunc(slices.Clone(digests), func(d string) bool {
		return !slices.Contains(a.rows.PreservedSnapshotDigests, d)
	}))
}

func (a *atStore) PreservedSnapshotsV2(ctx context.Context, digests []string) (map[string]*history.Snapshot, error) {
	return a.Store.PreservedSnapshotsV2(ctx, slices.DeleteFunc(slices.Clone(digests), func(d string) bool {
		return !slices.Contains(a.rows.PreservedSnapshotDigestsV2, d)
	}))
}

func (a *atStore) Absorb(context.Context, *AbsorbInput) (bool, error) {
	return false, ErrReplayReadOnly
}
func (a *atStore) Reprocess(context.Context, []ReprocessItem) (int, error) {
	return 0, ErrReplayReadOnly
}
func (a *atStore) LinkRunSources(context.Context, []RunSource) (int, error) {
	return 0, ErrReplayReadOnly
}
func (a *atStore) AppendRemoval(context.Context, Removal) (Removal, error) {
	return Removal{}, ErrReplayReadOnly
}
func (a *atStore) ExcludeObservation(context.Context, string, func(*Rows) (AbsorbExclusion, error)) (AbsorbExclusion, error) {
	return AbsorbExclusion{}, ErrReplayReadOnly
}
func (a *atStore) CancelExclusion(context.Context, int64, string, string) (AbsorbExclusion, error) {
	return AbsorbExclusion{}, ErrReplayReadOnly
}
func (a *atStore) RecordEpoch(context.Context, Epoch) error { return ErrReplayReadOnly }
func (a *atStore) ActivatePolicy(context.Context, ActivationInput) (PolicyActivation, bool, error) {
	return PolicyActivation{}, false, ErrReplayReadOnly
}
func (a *atStore) PinFinalization(context.Context, FinalizationInput) (Finalization, error) {
	return Finalization{}, ErrReplayReadOnly
}

// TimelineCommit — 타임라인에 싣는 장부 줄: 번호 · 종류 · 더한 행 수 · 기록 시각과 그 줄이 더한 기록의 대상([Rows.TargetsOf]).
type TimelineCommit struct {
	CommitRecord
	Targets CommitTargets
}

// Slot — 타임라인의 칸(결정 7): 머지 버전이 같은 장부 순번의 구간. Start 줄에서 버전이 이 값으로 바뀌었고, Start 뒤 End까지의 줄은
// 버전을 바꾸지 않았다(Folded). 칸을 고르면 End로 재현한다. Identity는 그 재현(End)의 식별이다. 마지막 칸의 End는 Head다.
type Slot struct {
	Start    int64
	End      int64
	Version  string
	Kind     CommitKind     // Start 줄의 종류
	Commit   TimelineCommit // Start 줄(번호 · 종류 · 행 수 · 시각 · 대상)
	Folded   []TimelineCommit
	Identity ReplayIdentity
}

// Timeline — 칸 목록(새 칸부터). Next가 0이 아니면 더 오래된 칸이 있고, 다음 쪽은 before = Next로 읽는다. 칸의 경계는 대상 노드 ·
// 처리 조건에 따라 다르므로 Next는 같은 조건으로만 쓴다.
type Timeline struct {
	Head  int64
	Slots []Slot
	Next  int64
}

// BuildTimeline — 머지 타임라인. 장부 줄마다 재현해 버전이 바뀐 곳에서 칸을 나눈다(결정 4: 한 번 읽은 기록으로 계산하고 캐시는 두지
// 않는다). 대상 노드는 줄마다 그 순번까지의 기록에서 고른다([BuildAt]과 같다). before가 0이면 가장 새 칸부터, 아니면 Start가 before보다
// 작은 칸부터 limit개를 돌려준다.
func BuildTimeline(ctx context.Context, store Store, nodes NodesAt, keys Keys, before int64, limit int) (*Timeline, error) {
	if limit <= 0 {
		return nil, fmt.Errorf("%w: the page size must be positive", ErrInvalid)
	}
	all, err := store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	end := all.Head
	if before > 0 {
		if before > all.Head+1 {
			return nil, fmt.Errorf("%w: %d (the ledger ends at %d)", ErrReplaySeq, before, all.Head)
		}
		end = before - 1
	}
	t := &Timeline{Head: all.Head}
	// 1부터 end까지 차례로 재현해 칸을 만든다. before로 자른 쪽에서도 칸의 경계는 첫 줄부터 센 것과 같다.
	var slots []Slot
	for _, c := range all.Commits {
		if c.Seq > end {
			break
		}
		r, err := buildAt(ctx, store, all, c.Seq, nodes, keys)
		if err != nil {
			return nil, fmt.Errorf("replaying commit %d: %w", c.Seq, err)
		}
		tc := TimelineCommit{CommitRecord: c, Targets: all.TargetsOf(c.Seq)}
		if n := len(slots); n > 0 && slots[n-1].Version == r.Version {
			slots[n-1].End, slots[n-1].Identity = c.Seq, r.Identity
			slots[n-1].Folded = append(slots[n-1].Folded, tc)
			continue
		}
		slots = append(slots, Slot{Start: c.Seq, End: c.Seq, Version: r.Version, Kind: c.Kind, Commit: tc, Identity: r.Identity})
	}
	slices.Reverse(slots)
	if len(slots) > limit {
		slots = slots[:limit]
		t.Next = slots[limit-1].Start
	}
	t.Slots = slots
	return t, nil
}
