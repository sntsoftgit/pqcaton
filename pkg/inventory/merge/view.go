// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// 상류 조회 일관성과 머지 버전(설계안 5.6). 흡수한 기록에 상류의 지금 상태(남은 관측, 정리 기록, 옛 관측의 스냅샷)를
// 더해 머지 한 벌과 그 버전을 만든다.
//
// 상류 조회는 호출마다 따로 읽히므로 한 시점의 묶음이 보장되지 않는다. 그래서 노드마다 관측 목록과 정리 기록을
// 처음과 끝에 두 번 읽고, 그 사이에 원천 결과 · 스냅샷을 다 읽는다. 둘이 다르거나, 출처가 있어야 하는 관측의
// 출처 · 원문이 비면 사이에 정리된 것이므로 그 읽기를 버리고 처음부터 다시 한다. 세 번 다 맞지 않으면 머지를
// 돌려주지 않는다. **빠진 입력으로 정상 머지를 돌려주지 않는다.**

// History — 머지가 읽는 상류 원장. 흡수가 읽는 것에 노드별 정리 기록을 더한다. 상류 메모리 · Postgres 저장소가 다 맞는다.
type History interface {
	Ledger
	RetentionEvents(nodeID string) ([]history.RetentionEvent, error)
}

var (
	// ErrHistoryChanged — 조회하는 동안 상류 이력이 바뀌어 세 번 읽어도 맞지 않았다. 머지는 없다. 다시 시도한다.
	ErrHistoryChanged = errors.New("the upstream history changed while it was being read; try again")
	// ErrQueryFailed — 상류 조회 자체가 실패했다. 적재 여부도 머지도 정하지 않는다.
	ErrQueryFailed = errors.New("querying the upstream history failed")
)

// VersionRule — 머지 버전 계산식의 판. 버전 문자열의 앞머리다.
// v2(이슈 #15): 처리 조건은 규칙 판만의 키이고, 정책은 적용 지문으로 따로 든다. 확인할 수 없는 항목과 내용을 알 수 없는 제외 수도 든다.
const VersionRule = "pqcaton-merge/v2"

// ReadAttempts — 상류를 처음부터 다시 읽는 최대 횟수(첫 읽기 포함).
const ReadAttempts = 3

// UpstreamState — 현재 조건으로 흡수한 관측이 없는 결과를 상류에서 확인한 결과.
type UpstreamState string

const (
	// UpstreamUnabsorbed — 상류에 현재 처리 조건으로 그 결과를 담은 관측이 있는데 아직 흡수하지 않았다.
	UpstreamUnabsorbed UpstreamState = "observation-not-absorbed"
	// UpstreamNotLoaded — 상류를 정상 조회해 현재 처리 조건으로 그 결과를 담은 관측이 없음을 확인했다(현재 조건으로
	// 적재된 관측 없음).
	UpstreamNotLoaded UpstreamState = "not-loaded-under-current-key"
	// UpstreamExcluded — 상류에 현재 처리 조건으로 그 결과를 담은 관측이 있지만 반영에서 제외했다.
	UpstreamExcluded UpstreamState = "observation-excluded"
	// UpstreamUnchecked — 이력을 확인하지 못해 모른다(이슈 #9, [View.Check]).
	UpstreamUnchecked UpstreamState = "upstream-not-checked"
)

// NodeView — 노드 하나의 상류 상태.
type NodeView struct {
	NodeID       string
	Observations []history.Observation
	Unabsorbed   []int64 // 상류에 있으나 흡수하지 않은 관측. 반영 제외가 유효한 관측은 들지 않는다
	// AbsorbExclusions — 상류에 남아 있는 관측의 유효한 반영 제외. PrunedExclusions — 제외한 뒤 상류에서 정리된 관측의 것.
	// 둘 다 확정을 막지 않고, 흡수한 관측으로 세지 않는다.
	AbsorbExclusions, PrunedExclusions []ExclusionStatus
	Legacy                             []int64 // 출처 없이 적재된 옛 관측
	Retention                          []history.RetentionEvent
	// PrunedBeforeAbsorb — 흡수하기 전에 정리된 관측이 있다. 정리 기록이 지운 관측 수의 합이, 흡수했는데 지금 상류에
	// 없는 관측 수보다 크면 흡수하지 못한 채 지워진 관측이 있다는 뜻이다. 시각을 견주지 않는다(정리한 뒤에 흡수해도,
	// 두 저장소의 시계가 달라도 맞다). 반영에서 제외한 뒤 정리된 관측은 사람이 이미 아는 손실이므로 세지 않는다.
	PrunedBeforeAbsorb bool
}

// View — 머지 한 벌. 같은 입력이면 Version이 같다.
type View struct {
	Org           org.ID
	Nodes         []string // 대상 노드(관측 쪽 이름), 정렬
	ProcessingKey string   // 대표 처리 조건(Keys.Representative)
	Keys          Keys     // 노드별 처리 조건
	Merged        *Merged
	Upstream      []NodeView
	// Unavailable — 머지가 쓴 결과 가운데 원문을 읽을 수 없는 것: 기록 저장소에 원문을 보존하지 않았고(이 판 전의 흡수) 이력에서도
	// 읽을 수 없다(보존 정리, 또는 이력을 확인하지 못함). 요약과 식별자는 기록으로 남아 있고, 원문 재검증은 보장하지 않는다.
	Unavailable []SourceID
	// NeedsHistory — 대상 노드의 흡수 기록 가운데 보존 자료가 없는 것(이 판 전에 흡수한 것, 「이력 필요」)의 관측 번호. 그 관측의
	// 근거 위치는 이력에서 읽는다. 같은 관측을 다시 흡수하면 채워진다.
	NeedsHistory []int64
	Version      string
	Attempts     int // 상류를 읽은 횟수
	// Check — 미반영 관측 확인의 결과(이슈 #9). 확인하지 못했으면 Upstream의 미반영 · 정리 표시는 비어 있고, 그것은 「0건」이 아니다.
	Check UpstreamCheck
	// Locations — 근거마다 그것을 **같은 내용으로** 담은 상류 스냅샷의 위치(설계안 5.11 셋째 단계). 계획의 근거가 상류의
	// 어느 스냅샷 상태에서 나왔는지를 이것으로 댄다. 그런 스냅샷이 없는 근거는 들지 않는다.
	Locations map[EvidenceRef]Location
	// jvms — JCA 근거마다의 JVM과 provider 목록([View.JVMsOf]). 기록 저장소의 검출 요약에는 없어 위치를 찾은 스냅샷에서 읽는다.
	jvms map[EvidenceRef][]jcareg.JVM
	// rows — 이 머지를 계산한 기록(대상 노드로 좁힌 것). Lookup이 제거 기록과 흡수한 관측을 찾는 데 쓴다.
	rows *Rows
	// Head — 이 머지를 계산한 기록을 읽은 시점의 커밋 장부 마지막 순번(이슈 #13). 재현이면 재현한 순번이다. 두 머지를 견줄 때 같은
	// 기록을 보았는지 이것으로 확인한다.
	Head int64
	// replay — 재현한 머지이면 그 재현(이슈 #13). [View.Replay]로 읽는다. 지금 머지는 nil이다.
	replay *ReplayView
}

// Absorbed — 이 머지가 계산에 쓴 흡수 기록(대상 노드로 좁힌 것)의 수, 그 가운데 재현한 수, 가장 늦은 반영 시각(이슈 #10).
// **재현하지 못한 기록도 센다.** 출처 없이 적재된 옛 관측은 재현 실패로 기록되지만, 그 스냅샷의 관리 자산과 통신은 머지 근거로
// 남는다. 시각이 없는 기록은 last에 들지 않는다. 흡수 기록이 없으면 0, 0, 영 시각이다.
func (v *View) Absorbed() (n, reproduced int, last time.Time) {
	if v == nil || v.rows == nil {
		return 0, 0, time.Time{}
	}
	for _, a := range v.rows.Absorptions {
		n++
		if a.Reproduced {
			reproduced++
		}
		if a.AbsorbedAt.After(last) {
			last = a.AbsorbedAt
		}
	}
	return n, reproduced, last
}

// RemovalView — 제거 기록 하나와 그 대상 관측 번호 · 상류에서 원문을 더 읽을 수 없는 원천 결과(이슈 #5 요구 6-b).
type RemovalView struct {
	Removal
	// Observations — 제거할 때 범위에 고정한 대상 관측 번호. 그 뒤의 재처리 · 흡수로 늘지 않는다.
	Observations []int64
	// Unpinned — 범위에 대상 관측을 고정하지 않은 제거 기록(v0.36.0 전)이다. Observations는 비고, 대상 관측은 알 수 없다.
	Unpinned bool
	// Related — 범위의 원천 결과를 지금 담고 있는 흡수 관측 전부(제거 뒤의 재처리 포함). 대상 관측이 아니라 관련 관측이다.
	Related []int64
	// Unavailable — 범위의 원천 결과 가운데 보존 정리로 원문을 조회할 수 없는 것. 비어 있지 않으면 「보존 정리로 근거 조회
	// 불가」다. 제거 기록 자체는 지우지 않는다(요구 6-d).
	Unavailable []SourceID
}

// ItemLookup — 지금 머지의 항목 하나와 그 근거의 조회 가능 여부(요구 6-d). 근거의 요약과 식별은 pqcaton 기록에 보존돼 있어
// 상류가 정리해도 남고, 원문을 다시 읽을 수 없는 것은 Unavailable로 갈린다. 확정한 판정의 근거는 [View.Judged]로 본다.
type ItemLookup struct {
	Item    Item
	Removed bool // 제거로 머지에서 빠진 항목이다
	Held    bool // 옮기지 못한 옛 제거가 붙잡아 머지에서 뺀 항목이다([Merged.Held])
	// Unavailable — 근거의 원천 결과 가운데 보존 정리로 원문을 조회할 수 없는 것(「보존 정리로 근거 조회 불가」).
	Unavailable []SourceID
	Removals    []RemovalView // 이 항목의 제거 · 제거 취소 기록(순번 순)
}

// Lookup — 머지에서 항목 하나를 찾는다. 보이는 항목과 제거로 빠진 항목을 모두 찾는다. 없으면 ok가 거짓이다.
func (v *View) Lookup(kind ItemKind, key string) (out ItemLookup, ok bool) {
	find := func(items []Item) (Item, bool) {
		for _, it := range items {
			if it.Kind == kind && it.ItemKey == key {
				return it, true
			}
		}
		return Item{}, false
	}
	if out.Item, ok = find(v.Merged.Items); !ok {
		if out.Item, ok = find(v.Merged.Removed); ok {
			out.Removed = true
		} else if out.Item, ok = find(v.Merged.Held); ok {
			out.Held = true
		} else {
			return ItemLookup{}, false
		}
	}
	gone := func(s SourceID) bool {
		_, found := slices.BinarySearchFunc(v.Unavailable, s, compareSource)
		return found
	}
	for _, e := range out.Item.Evidence {
		if gone(e.Detection.Source) && !slices.Contains(out.Unavailable, e.Detection.Source) {
			out.Unavailable = append(out.Unavailable, e.Detection.Source)
		}
	}
	slices.SortFunc(out.Unavailable, compareSource)
	if v.rows == nil {
		return out, true
	}
	for _, r := range v.rows.Removals {
		if r.Kind != kind || r.ItemKey != key {
			continue
		}
		rv := RemovalView{Removal: r}
		for _, d := range r.Scope {
			if d.Observations == nil {
				rv.Unpinned = true
			}
			for _, o := range d.Observations {
				if !slices.Contains(rv.Observations, o) {
					rv.Observations = append(rv.Observations, o)
				}
			}
			for _, a := range v.rows.AbsorbedSources {
				if a.Source == d.Source && !slices.Contains(rv.Related, a.Seq) {
					rv.Related = append(rv.Related, a.Seq)
				}
			}
			if gone(d.Source) && !slices.Contains(rv.Unavailable, d.Source) {
				rv.Unavailable = append(rv.Unavailable, d.Source)
			}
		}
		if rv.Unpinned {
			rv.Observations = nil
		}
		slices.Sort(rv.Observations)
		slices.Sort(rv.Related)
		slices.SortFunc(rv.Unavailable, compareSource)
		out.Removals = append(out.Removals, rv)
	}
	// 취소 기록은 항목 키를 들지 않을 수 있다: 대상 제거의 순번으로 찾는다.
	for _, r := range v.rows.Removals {
		if r.Action != ActionCancel || (r.Kind == kind && r.ItemKey == key) {
			continue
		}
		if slices.ContainsFunc(out.Removals, func(x RemovalView) bool { return x.Seq == r.CancelOf }) {
			out.Removals = append(out.Removals, RemovalView{Removal: r})
		}
	}
	slices.SortFunc(out.Removals, func(a, b RemovalView) int { return cmp.Compare(a.Seq, b.Seq) })
	return out, true
}

// JudgedRef — 확정한 판정이 남긴 근거 하나. 세션 파일의 근거(review.EvidenceSource)가 든 그대로다: 원천 노드 · finding id · 내용
// 지문과, 그 근거를 낸 보존 기록(원천 결과 · 처리 조건 · 그때까지 흡수한 관측 번호). 머지의 항목 키가 아니어서, 확정 뒤 새 결과 ·
// 제거 · 정책 변경으로 지금의 머지가 달라져도 같은 기록을 가리킨다.
type JudgedRef struct {
	SourceNodeID, FindingID, Fingerprint string
	Result, ProcessingKey                string // 비면 고정되지 않은 근거(v0.36.0 전의 세션)
	Observations                         []int64
}

// JudgedRecord — 판정 근거가 가리키는 보존 기록.
type JudgedRecord struct {
	Detection     DetectionRecord
	CollectedAtNs int64
	Collector     string
	Observations  []int64 // 확정 때 세션이 든 관측 번호(그 뒤 같은 결과를 다시 흡수해도 늘지 않는다)
	Unavailable   bool    // 상류 보존 정리로 원문을 조회할 수 없다
}

// JudgedEvidence — 판정 근거 하나의 조회 결과.
type JudgedEvidence struct {
	Ref     JudgedRef
	Records []JudgedRecord
	// Unpinned — 세션이 보존 기록을 고정하지 않았다(v0.36.0 전의 머지 세션, 결과 폴더 세션). 같은 내용의 다른 기록과 가를 수
	// 없어 찾지 않는다.
	Unpinned bool
	// Mismatch — 고정한 기록은 있으나 내용 지문이 세션과 다르다. 기록을 돌려주지 않는다.
	Mismatch bool
}

// Judged — 확정한 판정의 근거를 확정 때 세션이 고정한 보존 기록으로만 찾는다(요구 7-d). 원천 결과 · 처리 조건 · finding id ·
// 원천 노드가 같은 기록 하나를 고르고, 내용 지문으로 같은 근거인지 확인한다. 같은 finding id와 내용 지문을 낸 새 결과나 다른 처리
// 조건의 기록은 섞이지 않는다. 그래서 근거 집합 · 관측 번호 · 수집 시각은 확정 때와 같고, 원문을 다시 읽을 수 있는지만
// 달라진다. 이 머지의 노드 범위에 든 기록만 본다.
func (v *View) Judged(refs []JudgedRef) []JudgedEvidence {
	out := make([]JudgedEvidence, 0, len(refs))
	results := map[SourceID]ResultRecord{}
	if v.rows != nil {
		for _, r := range v.rows.Results {
			results[r.Source] = r
		}
	}
	for _, ref := range refs {
		je := JudgedEvidence{Ref: ref, Unpinned: ref.Result == "" || ref.ProcessingKey == ""}
		if je.Unpinned || v.rows == nil {
			out = append(out, je)
			continue
		}
		for _, d := range v.rows.Detections {
			if d.Source.String() != ref.Result || d.ProcessingKey != ref.ProcessingKey || d.Summary.FindingID != ref.FindingID ||
				(ref.SourceNodeID != "" && d.NodeID != ref.SourceNodeID) {
				continue
			}
			if d.Summary.Fingerprint != ref.Fingerprint {
				je.Mismatch = true
				continue
			}
			jr := JudgedRecord{Detection: d, CollectedAtNs: results[d.Source].CollectedAtNs, Collector: results[d.Source].Collector,
				Observations: slices.Clone(ref.Observations)}
			_, jr.Unavailable = slices.BinarySearchFunc(v.Unavailable, d.Source, compareSource)
			je.Records = append(je.Records, jr)
		}
		if len(je.Records) > 0 {
			je.Mismatch = false
		}
		out = append(out, je)
	}
	return out
}

// EvidenceRef — 자산 근거 하나의 식별: 원천 결과 · finding id · 내용 지문(reconcile.Fingerprint).
//
// 원천 결과만으로 스냅샷을 고르지 않는다. 상류는 한 관측에 묶인 결과들을 한 번에 정규화하고, 같은 finding id가 두 결과에
// 있으면 최근 것 하나만 남긴다. 그러면 원천 결과가 그 관측에 이어져 있어도 스냅샷에 든 finding은 다른 결과의 내용이라,
// 계획이 근거와 다른 상태를 가리킨다.
type EvidenceRef struct {
	Source      SourceID
	FindingID   string
	Fingerprint string
}

// Location — 근거를 같은 내용으로 담은 상류 스냅샷의 위치.
type Location struct {
	Seq          int64  // 그 관측의 순번
	SourceNodeID string // 관측의 노드(이력이 스냅샷을 저장한 이름)
	Digest       string // history.ContentHashV1
	// DigestV2 — 그 스냅샷에 이력이 **저장한** v2 지문(v0.41.0). 상류 v0.29.0 전에 쓴 스냅샷이거나 모르면 빈 값이다. 계획은 이것이
	// 있으면 v2 참조로 적는다: v1 참조는 v1이 같은 스냅샷이 여럿이면 상류가 풀지 않는다.
	DigestV2       string
	RulesetVersion string // 그 스냅샷의 규칙 판
}

// LocationOf — 검출 d를 같은 내용으로 담은 스냅샷 위치. 관리 자산 근거만 위치가 있다(정책이 뺀 근거는 스냅샷에 들지 않고,
// 통신은 계획의 근거가 아니다).
func (v *View) LocationOf(d DetectionRecord) (Location, bool) {
	if d.Kind != ItemAsset || !d.Managed || d.Summary.FindingID == "" || d.Summary.Fingerprint == "" {
		return Location{}, false
	}
	l, ok := v.Locations[EvidenceRef{Source: d.Source, FindingID: d.Summary.FindingID, Fingerprint: d.Summary.Fingerprint}]
	return l, ok
}

// JVMsOf — JCA 근거면 그 배포본의 JVM과 provider 목록. 위치([View.LocationOf])가 없는 근거에는 없다.
func (v *View) JVMsOf(d DetectionRecord) []jcareg.JVM {
	if _, ok := v.LocationOf(d); !ok {
		return nil
	}
	return v.jvms[EvidenceRef{Source: d.Source, FindingID: d.Summary.FindingID, Fingerprint: d.Summary.Fingerprint}]
}

// UpstreamCheck — 미반영 관측 확인의 결과(이슈 #9 요구 5). 반영한 관측의 머지 · 대조 · 근거는 기록 저장소만으로 만들고, 이력은
// 이 확인(그리고 보존 자료가 없는 옛 흡수 기록의 근거 위치)에만 읽는다. 확인하지 못하면 미반영 관측은 「0건」이 아니라 「확인하지
// 못함」이다. 확정은 막지 않고, 확정 기록에 이 상태를 남긴다.
type UpstreamCheck struct {
	// Checked — 이력을 일관되게 읽었고 기록과 짝이 맞아, 미반영 관측을 확인했다.
	Checked bool
	// Err — 확인하지 못한 까닭. errors.Is로 ErrHistoryMismatch · ErrHistoryChanged · ErrQueryFailed를 가른다. 연결 정보는 싣지
	// 않는다(드라이버 오류는 ErrQueryFailed로 감싼 채 둔다: 보일 때는 분류만 보인다).
	Err error
}

// Build — 대상 노드(관측 쪽 이름)의 머지를 만든다. 선언 노드와 그 observed_as를 관측 쪽 이름으로 펴는 것은 호출하는
// 쪽의 일이다.
//
// **머지는 기록 저장소만으로 만든다(이슈 #9).** 머지 계산 · 버전 · 근거 위치는 흡수 기록과 보존 자료에서 온다. 이력은 미반영 관측
// 확인에 읽고, 그 확인이 실패해도(이력에 닿지 못함, 읽는 동안 계속 바뀜, 기록과 짝이 아님) 머지를 돌려주고 [View.Check]에 까닭을
// 남긴다. 짝이 맞지 않는 이력은 어디에도 쓰지 않는다. 이력을 열지 못했으면 [Unreachable]을 넘긴다. 기록 저장소를 읽지 못하면 오류다.
func Build(ctx context.Context, store Store, hist History, nodes []string, keys Keys) (*View, error) {
	if l, s := hist.Org(), store.Org(); l != s {
		return nil, fmt.Errorf("%w (history: %s, merge store: %s)", ErrOrgMismatch, l, s)
	}
	nodes = slices.Clone(nodes)
	slices.Sort(nodes)
	nodes = slices.Compact(nodes)
	// 기록을 상류보다 먼저 읽는다: 기록이 가리키는 관측은 그때 이미 이력에 있었으므로, 그 번호가 이력에 없으면 정리된 것이다. 기록의
	// 번호로 하는 조회도 상류를 처음과 끝에 두 번 읽는 사이에 든다.
	var up *upstreamRead
	var all *Rows
	var ep *Epoch
	var failed error
	attempts := 0
	for attempts < ReadAttempts {
		attempts++
		var err error
		if all, err = store.Rows(ctx); err != nil {
			return nil, err
		}
		// 복원한 이력이면 이력 번호를 기록 번호로 옮겨 읽는다(이슈 #9 요구 6).
		var h History
		if h, ep, err = bindHistory(hist, all); err != nil {
			failed = err // ErrQueryFailed이거나 앞선 복원 이력(ErrHistoryMismatch)
			break
		}
		r, err := readUpstream(h, nodes, all)
		if errors.Is(err, errChanged) {
			failed = fmt.Errorf("%w (%d attempts)", ErrHistoryChanged, attempts)
			continue
		}
		if err != nil {
			failed = fmt.Errorf("%w: %w", ErrQueryFailed, err)
			break
		}
		up, failed = r, nil
		break
	}
	if up != nil {
		if err := up.match(store.Org(), all, nodes, ep); err != nil {
			up, failed = nil, err
		}
	}
	rows := restrict(all, nodes)
	// 옛 통신 키를 새 키로 옮긴다(v0.41.0). 저장된 행은 그대로이고, 이 머지가 읽은 사본만 바꾼다.
	rows, mig, err := migrateEdgeKeys(ctx, store, hist, up, rows, keys, nodes)
	if err != nil {
		return nil, err
	}
	// 머지는 흡수한 기록만으로 계산한다. 옛 관측의 항목도 흡수 때 보존한 스냅샷 기록에서 온다 - 상류의 스냅샷에서 매번
	// 만들면 상류가 정리할 때 항목이 사라진다. 상류에서 읽은 것은 표시(흡수 안 됨, 정리)에만 쓴다.
	v := &View{Org: store.Org(), Nodes: nodes, ProcessingKey: keys.Representative(), Keys: keys, Attempts: attempts, Head: all.Head,
		Merged: Compute(rows, keys), Check: UpstreamCheck{Checked: up != nil, Err: failed}}
	v.Merged.hold(mig)
	v.annotate(up, rows)
	if err := v.refillable(up, rows); err != nil {
		return nil, err
	}
	v.Version = version(v, rows)
	if v.Locations, v.jvms, err = locate(ctx, store, hist, up, rows, keys); err != nil {
		return nil, err
	}
	return v, nil
}

// refillable — 원문이 기록 저장소에 없고 이력에 남아 있는 옛 관측을 「다시 처리하지 않은 관측」에 더한다. 다시 흡수하면 채워진다. 이력을
// 확인했을 때만 본다.
func (v *View) refillable(up *upstreamRead, rows *Rows) error {
	if up == nil {
		return nil
	}
	here := map[int64]bool{}
	for _, list := range up.obs {
		for _, o := range list {
			here[o.Seq] = true
		}
	}
	// 짝을 맞추고 원문까지 읽은 관측이다(readUpstream). 여기서 다시 읽지 않는다.
	p, err := rows.planReprocess(func(a Absorption) (bool, error) { return here[a.Seq], nil })
	if err != nil {
		return err
	}
	v.Merged.Unreprocessed = slices.Concat(v.Merged.Unreprocessed, p.Refillable)
	slices.Sort(v.Merged.Unreprocessed)
	return nil
}

// locate — 관리 자산 근거마다 그것을 같은 finding id · 같은 내용 지문으로 담은 스냅샷을 찾는다. 후보는 그 근거의 원천 결과를
// 지금 규칙 판으로 적재한 관측이다. 어느 정책으로 적재했는지는 가리지 않는다: 스냅샷에 그 finding이 있는지를 직접 본다. 정책이 걸러 적재한
// 관측만 있으면 위치가 없고, 정책 없이 한 번 다시 적재하면 생긴다. 늦은 관측부터 보고 처음 맞는 것을 고른다. 스냅샷은 보존 자료에서
// 읽는다. 보존 자료가 없는 흡수 기록(이 판 전의 흡수)만 이력에서 읽는데, 이력을 확인하지 못했으면(up이 nil) 그 후보는 없다.
// 스냅샷을 읽을 수 없거나 어느 후보에도 같은 내용이 없으면 그 근거는 위치가 없다. 지문을 짐작하지 않는다.
func locate(ctx context.Context, store Store, hist History, up *upstreamRead, rows *Rows, keys Keys) (map[EvidenceRef]Location, map[EvidenceRef][]jcareg.JVM, error) {
	rd := rows.reading(keys)
	preserved := map[int64]PreservedObservation{}
	for _, o := range rows.Observations {
		preserved[o.Seq] = o
	}
	upObs := map[int64]history.Observation{}
	if up != nil {
		for _, list := range up.obs {
			for _, o := range list {
				upObs[o.Seq] = o
			}
		}
	}
	type cand struct {
		node, ruleset string
		snapshotID    string // 이력에서 읽을 때
		digest        string // 보존 자료에서 읽을 때
		digestV2      string // 보존 자료에 저장된 v2가 있으면 그 칸에서 읽는다(v1이 같은 다른 스냅샷과 접히지 않는다)
	}
	cands := map[int64]cand{}
	for _, a := range rows.Absorptions {
		if a.Reason == ReasonLegacy || a.Ruleset != keys.Ruleset() {
			continue
		}
		if po, ok := preserved[a.Seq]; ok {
			if po.SnapshotDigest != "" {
				cands[a.Seq] = cand{node: po.NodeID, ruleset: po.Ruleset, digest: po.SnapshotDigest, digestV2: po.SnapshotDigestV2}
			}
			continue
		}
		if o, ok := upObs[a.Seq]; ok {
			cands[a.Seq] = cand{node: o.NodeID, ruleset: o.RulesetVersion, snapshotID: o.SnapshotID}
		}
	}
	candidates := map[SourceID][]int64{}
	for _, s := range rows.AbsorbedSources {
		if _, ok := cands[s.Seq]; ok && !slices.Contains(candidates[s.Source], s.Seq) {
			candidates[s.Source] = append(candidates[s.Source], s.Seq)
		}
	}
	wanted := map[SourceID][]EvidenceRef{}
	for _, d := range rows.Detections {
		if !rd.uses(d) || d.Kind != ItemAsset || rd.management(d) != ManagementManaged || d.Summary.FindingID == "" || d.Summary.Fingerprint == "" {
			continue
		}
		ref := EvidenceRef{Source: d.Source, FindingID: d.Summary.FindingID, Fingerprint: d.Summary.Fingerprint}
		if !slices.Contains(wanted[d.Source], ref) {
			wanted[d.Source] = append(wanted[d.Source], ref)
		}
	}
	type content struct {
		readable bool
		digest   string
		digestV2 string            // 저장된 v2(없으면 빈 값)
		findings map[string]string // finding id → 내용 지문
		jvms     map[string][]jcareg.JVM
	}
	snaps := map[string]content{}
	read := func(c cand) (content, error) {
		key := "id\x1f" + c.snapshotID
		switch {
		case c.digestV2 != "":
			key = "v2\x1f" + c.digestV2
		case c.digest != "":
			key = "digest\x1f" + c.digest
		}
		if got, ok := snaps[key]; ok {
			return got, nil
		}
		var snap *history.Snapshot
		v2 := c.digestV2
		switch {
		case c.digestV2 != "":
			m, err := store.PreservedSnapshotsV2(ctx, []string{c.digestV2})
			if err != nil {
				return content{}, err
			}
			snap = m[c.digestV2]
		case c.digest != "":
			m, err := store.PreservedSnapshots(ctx, []string{c.digest})
			if err != nil {
				return content{}, err
			}
			snap = m[c.digest]
		default:
			var err error
			if snap, err = hist.ByID(c.snapshotID); err != nil {
				return content{}, fmt.Errorf("%w: %w", ErrQueryFailed, err)
			}
			if snap != nil {
				if _, v2, _, err = hist.StoredFingerprints(c.snapshotID); err != nil {
					return content{}, fmt.Errorf("%w: %w", ErrQueryFailed, err)
				}
			}
		}
		out := content{}
		if snap != nil {
			out = content{readable: true, digest: history.ContentHashV1(snap), digestV2: v2, findings: map[string]string{}, jvms: map[string][]jcareg.JVM{}}
			for _, f := range snap.Findings {
				out.findings[f.GetId()] = reconcile.Fingerprint(f)
				out.jvms[f.GetId()] = jcareg.JVMsOf(f)
			}
		}
		snaps[key] = out
		return out, nil
	}
	out, jvms := map[EvidenceRef]Location{}, map[EvidenceRef][]jcareg.JVM{}
	for src, refs := range wanted {
		seqs := candidates[src]
		slices.SortFunc(seqs, func(a, b int64) int { return cmp.Compare(b, a) })
		left := slices.Clone(refs)
		for _, seq := range seqs {
			if len(left) == 0 {
				break
			}
			c := cands[seq]
			got, err := read(c)
			if err != nil {
				return nil, nil, err
			}
			if !got.readable {
				continue
			}
			left = slices.DeleteFunc(left, func(r EvidenceRef) bool {
				if fp, ok := got.findings[r.FindingID]; ok && fp == r.Fingerprint {
					out[r] = Location{Seq: seq, SourceNodeID: c.node, Digest: got.digest, DigestV2: got.digestV2, RulesetVersion: c.ruleset}
					if vs := got.jvms[r.FindingID]; len(vs) > 0 {
						jvms[r] = vs
					}
					return true
				}
				return false
			})
		}
	}
	return out, jvms, nil
}

var errChanged = errors.New("changed while reading")

type upstreamRead struct {
	obs     map[string][]history.Observation
	events  map[string][]history.RetentionEvent
	sources map[int64][]SourceID          // 출처 있는 관측의 원천 결과
	legacy  map[int64]*history.Snapshot   // 옛 관측의 스냅샷
	moved   map[int64]history.Observation // 대상 노드의 기록이 가리키는 번호인데 지금은 다른 노드의 관측인 것
}

// match — 기록이 가리키는 관측이 방금 읽은 이력의 그 관측인가, 이력이 기록보다 뒤처지지 않았나([ErrHistoryMismatch]).
func (u *upstreamRead) match(o org.ID, all *Rows, nodes []string, ep *Epoch) error {
	obs := maps.Clone(u.moved)
	latest := map[string]int64{}
	for n, list := range u.obs {
		for _, x := range list {
			obs[x.Seq] = x
		}
		latest[n] = latestOf(list)
	}
	if err := matchRecords(o, all, obs, func(x history.Observation) (string, string, error) {
		if snap := u.legacy[x.Seq]; snap != nil {
			return history.ContentHashV1(snap), history.ContentHashV2(snap), nil
		}
		return "", "", nil
	}); err != nil {
		return err
	}
	return checkBehind(o, all, nodes, latest, ep)
}

func isLegacy(o history.Observation) bool { return o.ObservationKey == "" && o.Sources == 0 }

// readUpstream — 한 번 읽는다. 사이에 바뀐 것이 보이면 errChanged.
func readUpstream(hist History, nodes []string, all *Rows) (*upstreamRead, error) {
	r := &upstreamRead{obs: map[string][]history.Observation{}, events: map[string][]history.RetentionEvent{},
		sources: map[int64][]SourceID{}, legacy: map[int64]*history.Snapshot{}}
	for _, n := range nodes {
		obs, err := hist.Observations(n)
		if err != nil {
			return nil, err
		}
		ev, err := hist.RetentionEvents(n)
		if err != nil {
			return nil, err
		}
		r.obs[n], r.events[n] = obs, ev
	}
	for _, n := range nodes {
		for _, o := range r.obs[n] {
			if isLegacy(o) {
				// 출처가 원래 없다. 비어 오는 것이 정상이므로 다시 시도하지 않는다. 스냅샷이 사라졌으면 정리된 것이다.
				snap, err := hist.ByID(o.SnapshotID)
				if err != nil {
					return nil, err
				}
				if snap == nil {
					return nil, errChanged
				}
				r.legacy[o.Seq] = snap
				continue
			}
			refs, err := hist.ObservationSources(o.Seq)
			if err != nil {
				return nil, err
			}
			if len(refs) == 0 || len(refs) != o.Sources {
				return nil, errChanged
			}
			for _, ref := range refs {
				full, err := hist.SourceResult(ref.HashRule, ref.Hash)
				if err != nil {
					return nil, err
				}
				if full == nil {
					return nil, errChanged
				}
				r.sources[o.Seq] = append(r.sources[o.Seq], SourceID{HashRule: ref.HashRule, Hash: ref.Hash})
			}
		}
	}
	listed := map[int64]history.Observation{}
	for _, list := range r.obs {
		for _, o := range list {
			listed[o.Seq] = o
		}
	}
	var err error
	if r.moved, err = movedObservations(hist, all, nodes, listed); err != nil {
		return nil, err
	}
	if err := sameObservations(hist, r.moved); err != nil {
		return nil, err
	}
	for _, n := range nodes {
		obs, err := hist.Observations(n)
		if err != nil {
			return nil, err
		}
		ev, err := hist.RetentionEvents(n)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(obs, r.obs[n]) || !reflect.DeepEqual(ev, r.events[n]) {
			return nil, errChanged
		}
	}
	return r, nil
}

// restrict — 대상 노드의 기록만 남긴다. 제거 기록은 항목으로 거르므로 그대로 둔다.
func restrict(all *Rows, nodes []string) *Rows {
	in := map[string]bool{}
	for _, n := range nodes {
		in[n] = true
	}
	r := &Rows{Removals: all.Removals}
	src := map[SourceID]bool{}
	for _, x := range all.Results {
		if in[x.NodeID] {
			r.Results = append(r.Results, x)
			src[x.Source] = true
		}
	}
	for _, x := range all.Processing {
		if src[x.Source] {
			r.Processing = append(r.Processing, x)
		}
	}
	for _, x := range all.Detections {
		if src[x.Source] {
			r.Detections = append(r.Detections, x)
		}
	}
	seqs := map[int64]bool{}
	for _, x := range all.Absorptions {
		if in[x.NodeID] {
			r.Absorptions = append(r.Absorptions, x)
			seqs[x.Seq] = true
		}
	}
	for _, x := range all.Processed {
		if seqs[x.Seq] {
			r.Processed = append(r.Processed, x)
		}
	}
	for _, x := range all.RunSources {
		if src[x.Source] {
			r.RunSources = append(r.RunSources, x)
		}
	}
	for _, x := range all.AbsorbExclusions {
		if in[x.NodeID] {
			r.AbsorbExclusions = append(r.AbsorbExclusions, x)
		}
	}
	for _, x := range all.AbsorbedSources {
		if seqs[x.Seq] {
			r.AbsorbedSources = append(r.AbsorbedSources, x)
		}
	}
	snaps, snapsV2 := map[string]bool{}, map[string]bool{}
	for _, x := range all.Observations {
		if seqs[x.Seq] {
			r.Observations = append(r.Observations, x)
			snaps[x.SnapshotDigest] = true
			snapsV2[x.SnapshotDigestV2] = true
		}
	}
	for _, x := range all.PreservedSourceIDs {
		if src[x] {
			r.PreservedSourceIDs = append(r.PreservedSourceIDs, x)
		}
	}
	for _, x := range all.PreservedSnapshotDigests {
		if snaps[x] {
			r.PreservedSnapshotDigests = append(r.PreservedSnapshotDigests, x)
		}
	}
	for _, x := range all.PreservedSnapshotDigestsV2 {
		if snapsV2[x] {
			r.PreservedSnapshotDigestsV2 = append(r.PreservedSnapshotDigestsV2, x)
		}
	}
	return r
}

// annotate — 상류 상태를 머지에 붙인다.
func (v *View) annotate(up *upstreamRead, rows *Rows) {
	v.rows = rows
	absorbed := map[int64]bool{}
	for _, a := range rows.Absorptions {
		absorbed[a.Seq] = true
	}
	excluded := map[int64]bool{}
	for _, x := range v.Merged.AbsorbExclusions {
		excluded[x.ObservationSeq] = true
	}
	present := map[SourceID]bool{}
	setAside := map[SourceID]bool{} // 그 관측이 반영에서 제외됐다
	current := map[SourceID]bool{}  // 상류에 지금 규칙 판으로 그 결과를 담은 관측이 있다
	preservedObs := map[int64]bool{}
	for _, o := range rows.Observations {
		preservedObs[o.Seq] = true
	}
	for _, a := range rows.Absorptions {
		if !preservedObs[a.Seq] {
			v.NeedsHistory = append(v.NeedsHistory, a.Seq)
		}
	}
	for _, n := range v.Nodes {
		if up == nil {
			// 이력을 확인하지 못했다: 미반영 · 정리는 모른다. 유효한 반영 제외는 이력에 남아 있는지 모르므로 한 목록에 둔다.
			nv := NodeView{NodeID: n}
			for _, x := range v.Merged.AbsorbExclusions {
				if x.NodeID == n {
					nv.AbsorbExclusions = append(nv.AbsorbExclusions, x)
				}
			}
			v.Upstream = append(v.Upstream, nv)
			continue
		}
		nv := NodeView{NodeID: n, Observations: up.obs[n], Retention: up.events[n]}
		for _, o := range up.obs[n] {
			if isLegacy(o) {
				nv.Legacy = append(nv.Legacy, o.Seq)
				// 기록이 v1 규칙(v0.41.0 전이거나 v2가 없던 스냅샷)인지 v2 규칙인지 여기서는 모르므로 둘 다 있는 것으로 본다.
				present[LegacySource(history.ContentHashV1(up.legacy[o.Seq]))] = true
				present[LegacySourceOf("", history.ContentHashV2(up.legacy[o.Seq]))] = true
			}
			if !absorbed[o.Seq] && !excluded[o.Seq] {
				nv.Unabsorbed = append(nv.Unabsorbed, o.Seq)
			}
			for _, s := range up.sources[o.Seq] {
				present[s] = true
				switch {
				case o.RulesetVersion != v.Keys.Ruleset():
				case excluded[o.Seq]:
					setAside[s] = true
				default:
					current[s] = true
				}
			}
		}
		here := map[int64]bool{}
		for _, o := range up.obs[n] {
			here[o.Seq] = true
		}
		gone := 0 // 흡수했는데 지금 상류에 없는 관측
		for _, a := range rows.Absorptions {
			if a.NodeID == n && !here[a.Seq] {
				gone++
			}
		}
		pruned := 0
		for _, e := range up.events[n] {
			pruned += e.Observations
		}
		for _, x := range v.Merged.AbsorbExclusions {
			switch {
			case x.NodeID != n:
			case here[x.ObservationSeq]:
				nv.AbsorbExclusions = append(nv.AbsorbExclusions, x)
			default:
				nv.PrunedExclusions = append(nv.PrunedExclusions, x)
			}
		}
		nv.PrunedBeforeAbsorb = pruned > gone+len(nv.PrunedExclusions)
		v.Upstream = append(v.Upstream, nv)
	}
	for i, s := range v.Merged.Unprocessed {
		if s.State != NotAbsorbed {
			continue
		}
		switch {
		case up == nil:
			v.Merged.Unprocessed[i].Upstream = UpstreamUnchecked
		case current[s.Source]:
			v.Merged.Unprocessed[i].Upstream = UpstreamUnabsorbed
		case setAside[s.Source]:
			v.Merged.Unprocessed[i].Upstream = UpstreamExcluded
		default:
			v.Merged.Unprocessed[i].Upstream = UpstreamNotLoaded
		}
	}
	// 원문은 기록 저장소에 보존한 것을 먼저 본다. 옛 관측의 스냅샷 기록은 그 스냅샷을 보존했는지로 본다.
	for _, r := range rows.Results {
		_, kept := slices.BinarySearchFunc(rows.PreservedSourceIDs, r.Source, compareSource)
		switch r.Source.HashRule {
		case LegacyHashRule:
			_, kept = slices.BinarySearch(rows.PreservedSnapshotDigests, r.Source.Hash)
		case LegacyHashRuleV2:
			_, kept = slices.BinarySearch(rows.PreservedSnapshotDigestsV2, r.Source.Hash)
		}
		if !kept && !present[r.Source] {
			v.Unavailable = append(v.Unavailable, r.Source)
		}
	}
	slices.SortFunc(v.Unavailable, compareSource)
}

// version — 정해진 순서의 입력 일곱(설계안 5.6)을 줄로 적어 해시한다.
//
//  1. 조직  2. 대상 노드  3. 규칙 판의 처리 키와 정책의 적용 지문  4. 기준 단위마다 고른 최근 결과  5. 쓴 관측(흡수한 관측: 출처 있는 관측은 관측 키,
//     옛 관측은 스냅샷 지문. v0.39.0까지는 상류에 남아 있는 것만 셌다)  6. 반영한 결과 · 처리 · 검출 기록의 식별(옛 관측의 스냅샷 기록 포함)
//  7. 항목에 걸린 유효한 제거와 반영한 취소  8. 반영한 실행 출처(v0.36.0). JVM 배포본의 상태가 이것으로 갈리므로, 출처만 이어도
//     버전이 바뀌어 연 세션은 재검토로 간다. 실행 출처가 하나도 없으면 줄을 쓰지 않아, 그 전에 연 세션의 버전은 그대로다.
//  9. 관측 반영 제외와 그 취소의 순번(이슈 #7). 역시 하나도 없으면 줄을 쓰지 않는다.
func version(v *View, rows *Rows) string {
	var b strings.Builder
	line := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	line("%s", VersionRule)
	line("org\x1f%s", v.Org)
	for _, n := range v.Nodes {
		line("node\x1f%s", n)
	}
	line("pk\x1f%s", UnfilteredKey(v.Keys.Ruleset()))
	line("policy\x1f%s", v.Merged.PolicyDigest)
	for _, u := range v.Merged.Units {
		for _, s := range u.Latest {
			line("unit\x1f%s\x1f%s\x1f%s\x1f%d", u.NodeID, u.UnitKey, s, u.LatestNs)
		}
		if len(u.Latest) == 0 {
			line("unit\x1f%s\x1f%s\x1f-", u.NodeID, u.UnitKey)
		}
	}
	// 쓴 관측은 흡수 기록에서 센다(이슈 #9). 이력에서 정리되거나 이력을 확인하지 못해도 버전은 그대로다.
	var used []string
	for _, a := range rows.Absorptions {
		if a.ObservationKey == "" {
			used = append(used, fmt.Sprintf("obs\x1f%020d\x1flegacy\x1f%s", a.Seq, a.SnapshotDigest))
		} else {
			used = append(used, fmt.Sprintf("obs\x1f%020d\x1f%s", a.Seq, a.ObservationKey))
		}
	}
	slices.Sort(used)
	for _, u := range used {
		line("%s", u)
	}
	var recs []string
	for _, r := range rows.Results {
		recs = append(recs, "result\x1f"+r.Source.String())
	}
	rd := rows.reading(v.Keys)
	for _, p := range rows.Processing {
		if rd.use[p.Source] == p.ProcessingKey {
			recs = append(recs, "processing\x1f"+p.Source.String()+"\x1f"+p.ProcessingKey)
		}
	}
	for _, d := range rows.Detections {
		if rd.uses(d) {
			recs = append(recs, fmt.Sprintf("detection\x1f%s\x1f%s\x1f%s\x1f%s", d.Source, d.Kind, d.ItemKey, d.EvidenceID))
		}
	}
	slices.Sort(recs)
	for _, r := range recs {
		line("%s", r)
	}
	var runs []string
	for _, r := range rows.RunSources {
		runs = append(runs, fmt.Sprintf("run\x1f%s\x1f%s\x1f%s", r.Source, r.RunID, r.CarriedFromRun))
	}
	slices.Sort(runs)
	for _, r := range runs {
		line("%s", r)
	}
	items := map[itemID]bool{}
	for _, it := range slices.Concat(v.Merged.Items, v.Merged.Removed, v.Merged.Held) {
		items[itemID{it.Kind, it.ItemKey}] = true
	}
	removals := map[int64]Removal{}
	for _, r := range rows.Removals {
		removals[r.Seq] = r
	}
	cancelled := map[int64]bool{}
	var marks []string
	for _, r := range rows.Removals {
		if r.Action == ActionCancel && items[itemID{removals[r.CancelOf].Kind, removals[r.CancelOf].ItemKey}] {
			cancelled[r.CancelOf] = true
			marks = append(marks, fmt.Sprintf("cancel\x1f%020d\x1f%020d", r.Seq, r.CancelOf))
		}
	}
	for _, r := range rows.Removals {
		if r.Action == ActionRemove && !cancelled[r.Seq] && items[itemID{r.Kind, r.ItemKey}] {
			marks = append(marks, fmt.Sprintf("removal\x1f%020d", r.Seq))
		}
	}
	slices.SortFunc(marks, cmp.Compare)
	for _, m := range marks {
		line("%s", m)
	}
	// 관리 여부를 확인할 수 없는 항목과, 옛 관측의 내용을 알 수 없는 제외 수(이슈 #15). 없으면 줄이 없다.
	for _, it := range v.Merged.Items {
		if it.Management == ManagementUnknown {
			line("management-unknown\x1f%s\x1f%s", it.Kind, it.ItemKey)
		}
	}
	for _, x := range v.Merged.LegacyExclusions {
		line("excluded-unknown-content\x1f%020d\x1f%d", x.Seq, x.Excluded)
	}
	// 옛 통신 키를 옮기지 못한 것(v0.41.0). 그런 것이 없으면 줄이 없다. 원문을 새로 보존하거나 이력에서
	// 정리되면 옮길 수 있는지가 바뀌므로 버전도 바뀐다. 옮기지 못한 제거를 취소하면 그 줄이 빠진다.
	for _, e := range v.Merged.UnmigratedEdges {
		line("unmigrated-edge\x1f%s\x1f%s\x1f%s", e.Source, e.ItemKey, e.Reason)
	}
	for _, r := range v.Merged.UnmigratedRemovals {
		line("unmigrated-removal\x1f%020d\x1f%s", r.Removal.Seq, r.Reason)
	}
	for _, x := range rows.AbsorbExclusions { // 순번 순이다(sortRows)
		if x.Action == ExclusionCancel {
			line("absorb-exclusion-cancel\x1f%020d\x1f%020d", x.Seq, x.CancelOf)
		} else {
			line("absorb-exclusion\x1f%020d\x1f%020d\x1f%s", x.Seq, x.ObservationSeq, x.ObservationKey)
		}
	}
	return fmt.Sprintf("%s:%x", VersionRule, sha256.Sum256([]byte(b.String())))
}
