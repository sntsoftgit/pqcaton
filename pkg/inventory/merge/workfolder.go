// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

// 작업 폴더 결과의 적재 상태(이슈 #5 요구 5, 설계안 4.2).
//
// 작업 폴더의 결과를 묶음째 「미적재」로 보지 않고, 원천 노드(봉투의 target_node_id)마다 다음을 따로 본다.
//
//   - 원천 결과 하나하나가 상류 원장에 저장됐는가(Stored). 저장됐다는 것만으로 현재 조건으로 처리됐다는 뜻은 아니다.
//   - 그 노드의 결과 집합 전체를 **한 관측에서, 현재 규칙 판 · 자산 스코프 정책으로** 처리했는가(LoadLoaded). 상류 공개 함수
//     NormalizeSources → SourcesKey → ObservationKey로 집합의 관측 키를 내고, 처리 조건은 normalize.ProcessingKey로 낸다.
//     원천 결과 A와 B가 각각 다른 관측에만 있으면 {A, B}는 적재된 것이 아니다.
//   - 옛 이력(출처 없는 관측)만 있으면 정확한 적재 여부는 「확인 불가」이고, 스냅샷 지문으로 「현재 내용과 같음」까지만 말한다.
//   - 작업 폴더 결과가 이력보다 오래됐는가, 시각을 비교할 수 없는가.
//
// 노드가 현재 조건으로 적재되지 않았으면 결과 전부의 항목을 「미적재 관측」 근거로 함께 돌려준다(Pending). 원천 결과가 저장돼
// 있어도 그렇다. 머지와 같은 항목 키를 쓰므로 소비자가 머지 옆에 출처를 갈라 보일 수 있다.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

// WorkLedger — 작업 폴더 대조가 읽는 상류 원장. 상류 메모리 · Postgres 저장소가 다 맞는다.
type WorkLedger interface {
	history.ObservationLedger
	ContentLookup
	Org() org.ID
}

// LoadStatus — 노드 하나의 작업 폴더 결과 집합이 상류에 적재된 상태.
type LoadStatus string

const (
	// LoadLoaded — 그 집합 전체를 현재 처리 조건으로 처리한 관측이 있다.
	LoadLoaded LoadStatus = "loaded"
	// LoadSourcesOnly — 원천 결과 가운데 일부나 전부가 저장돼 있지만, 그 집합 전체를 현재 처리 조건으로 처리한 관측은 없다.
	LoadSourcesOnly LoadStatus = "sources-only"
	// LoadNotLoaded — 어느 원천 결과도 저장돼 있지 않다.
	LoadNotLoaded LoadStatus = "not-loaded"
	// LoadUnverifiable — 출처 없는 옛 관측이 있어 정확한 적재 여부를 확인할 수 없다. SameContent가 내용 비교 결과다.
	LoadUnverifiable LoadStatus = "unverifiable"
)

// Freshness — 작업 폴더 결과와 이력의 시각 비교.
type Freshness string

const (
	FreshNoHistory    Freshness = "no-history"         // 그 노드의 관측이 이력에 없다
	FreshNotOlder     Freshness = "not-older"          // 작업 폴더 결과가 이력의 가장 늦은 결과보다 이르지 않다
	FreshOlder        Freshness = "older-than-history" // 작업 폴더 결과가 이력보다 오래됐다. 기준이 되지 않는다
	FreshIncomparable Freshness = "incomparable"       // 한쪽에 시각이 없어 비교할 수 없다. 덮지 않는다
)

// WorkUnit — 기준 단위 하나(노드 · 수집기 · JVM이면 배포본 키, 머지의 UnitKey와 같다)의 시각 비교. 한 노드 안에서 오래된
// 결과와 새 결과가 섞여도 단위마다 갈린다: 이력의 OpenSSL보다 오래된 OpenSSL 결과는 같은 폴더의 새 JVM 결과에 가려지지 않는다.
type WorkUnit struct {
	UnitKey, Collector string
	// NewestNs — 작업 폴더에서 이 단위 결과의 가장 늦은 collected_at. HistoryNewestNs — 이력에서 읽을 수 있는 이 단위 원천 결과의
	// 가장 늦은 collected_at.
	NewestNs, HistoryNewestNs int64
	Freshness                 Freshness
}

// WorkResult — 작업 폴더 결과 하나.
type WorkResult struct {
	Source        SourceID
	Collector     string
	CollectedAtNs int64 // 0이면 적히지 않음
	Stored        bool  // 상류 원장에 원천 결과로 있다
}

// WorkNode — 원천 노드 하나의 작업 폴더 결과 집합과 그 적재 상태.
type WorkNode struct {
	NodeID string
	// Names — 봉투가 적은 노드의 이름들(NodeID 포함). 선언 노드나 관측 대상과 맞대는 데 쓴다.
	Names          []string
	ProcessingKey  string
	ObservationKey string
	Status         LoadStatus
	// ObservationSeq — LoadLoaded일 때 그 관측의 번호.
	ObservationSeq int64
	// SameContent — LoadUnverifiable일 때만 뜻이 있다: 지금 결과를 지금 정책으로 정규화한 스냅샷이 이력에 같은 내용으로 있다.
	// 적재를 증명하지 않는다.
	SameContent bool
	// Freshness — 단위별 비교(Units) 가운데 가장 나쁜 것: older-than-history > incomparable > not-older > no-history. 노드에
	// 하나라도 이력보다 오래된 단위가 있으면 노드도 오래됐다고 본다. 어느 단위인지는 Units에 있다.
	Freshness Freshness
	Units     []WorkUnit
	// NewestNs — 작업 폴더 결과의 가장 늦은 collected_at. HistoryNewestNs — 이력에서 시각이 있는 관측의 가장 늦은 결과 시각. 참고용
	// 이고, 판단은 단위별로 한다.
	NewestNs, HistoryNewestNs int64
	Results                   []WorkResult
	// Pending — 노드가 현재 조건으로 적재되지 않았을 때(Status가 loaded가 아닐 때) 작업 폴더 결과 전부의 항목(「미적재 관측」
	// 근거). 원천 결과의 저장 여부와 따로다: 저장됐어도 집합을 현재 조건으로 처리한 관측이 없으면 싣는다. ProcessingKey는 현재
	// 처리 조건이다.
	Pending []DetectionRecord
}

// loaded — 현재 조건으로 적재됐다.
func (n WorkNode) loaded() bool { return n.Status == LoadLoaded }

// WorkFolder — 작업 폴더 결과들의 노드별 적재 상태. pol은 지금 적재에 쓰는 자산 스코프 정책이다(없으면 nil).
// 봉투에 대상 노드가 없는 결과는 묶을 수 없어 skipped로 돌려준다.
func WorkFolder(l WorkLedger, results []*discoveryv1.CollectionResult, pol *scope.AssetPolicy) (nodes []WorkNode, skipped []string, err error) {
	eng, err := reconcile.For(l.Org())
	if err != nil {
		return nil, nil, err
	}
	by := map[string][]*discoveryv1.CollectionResult{}
	var order []string
	for _, r := range results {
		node := r.GetEnvelope().GetTargetNodeId()
		if node == "" {
			skipped = append(skipped, r.GetEnvelope().GetCollectorId()+": no target node in the envelope")
			continue
		}
		if _, ok := by[node]; !ok {
			order = append(order, node)
		}
		by[node] = append(by[node], r)
	}
	slices.Sort(order)
	for _, node := range order {
		// 처리 조건은 노드마다 다르다(정책의 node 칸, pqcota v0.27.0). 상류 적재와 같은 원천 노드 ID로 계산한다.
		n, err := workNode(l, eng, node, by[node], normalize.ProcessingKey(normalize.RulesetVersion, node, pol), pol)
		if err != nil {
			return nil, nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, skipped, nil
}

// WorkFolderDir — 작업 폴더(결과 폴더)를 읽어 [WorkFolder]. 읽지 못한 파일은 skipped에 이유와 함께 싣는다.
func WorkFolderDir(l WorkLedger, dir string, pol *scope.AssetPolicy) (nodes []WorkNode, skipped []string, err error) {
	results, flaws := resultio.LoadDir(dir)
	for _, f := range flaws {
		skipped = append(skipped, f.Error())
	}
	nodes, more, err := WorkFolder(l, results, pol)
	return nodes, append(skipped, more...), err
}

func workNode(l WorkLedger, eng *reconcile.Engine, node string, group []*discoveryv1.CollectionResult, pk string,
	pol *scope.AssetPolicy) (WorkNode, error) {
	n := WorkNode{NodeID: node, ProcessingKey: pk}
	// 결과마다 원장 식별을 상류 적재와 같은 순서로 고른다(v2 행 → v1 행 → 새 v2). 집합 관측 키 · 저장 여부 · 미적재 근거가 모두
	// 이 식별을 쓴다. 원장 행과 내용이 다르면 상류도 그 노드를 쓰지 않으므로 여기서 멈춘다.
	var recv []history.ReceivedSource
	names := []string{node}
	seen := map[SourceID]bool{}
	anyStored := false
	var uniq []*discoveryv1.CollectionResult
	for _, r := range group {
		rid, stored, err := resultid.Resolve(r, l.SourceResult)
		if err != nil {
			return WorkNode{}, err
		}
		id := SourceID{HashRule: rid.HashRule, Hash: rid.Hash}
		recv = append(recv, history.ReceivedSource{SourceResult: history.SourceResult{HashRule: id.HashRule, Hash: id.Hash}})
		names = append(names, NodeNames(r)...)
		// 같은 원천 결과는 한 번만 센다.
		if seen[id] {
			continue
		}
		seen[id] = true
		w := WorkResult{Source: id, Collector: r.GetEnvelope().GetCollectorId(), Stored: stored}
		if t := r.GetEnvelope().GetCollectedAt(); t != nil {
			w.CollectedAtNs = t.AsTime().UnixNano()
		}
		anyStored = anyStored || stored
		n.Results = append(n.Results, w)
		uniq = append(uniq, r)
	}
	slices.Sort(names)
	n.Names = slices.Compact(names)
	norm, _ := history.NormalizeSources(recv)
	n.ObservationKey = history.ObservationKey(history.SourcesKey(norm), pk)

	obs, err := l.Observations(node)
	if err != nil {
		return WorkNode{}, err
	}
	legacy := false
	// 같은 집합을 같은 조건으로 처리한 관측: 기본 키의 관측, 그리고 그 조건으로 되돌린 재처리 관측. 되돌림 키는 직전 관측의
	// 키로 만든다(pqcota v0.28.0, history.ReturnObservationKeyV2). v0.27.0이 저장한 키는 직전 관측의 번호로 만들었다
	// (history.ReturnObservationKey). 둘 다 견준다. 가장 늦은 것을 고른다. v1 키의 번호는 키를 만든 이력의 번호이므로, 복원한
	// 관측(이슈 #9)은 지금 이력 번호가 아니라 원래 번호(OriginalSeq)로 계산한다.
	returns := map[string]bool{}
	for _, o := range obs {
		seq := o.Seq
		if o.OriginalSeq > 0 {
			seq = o.OriginalSeq
		}
		returns[history.ReturnObservationKey(n.ObservationKey, seq)] = true
		if o.ObservationKey != "" {
			returns[history.ReturnObservationKeyV2(n.ObservationKey, o.ObservationKey)] = true
		}
	}
	for _, o := range obs {
		if o.ObservationKey != "" && (o.ObservationKey == n.ObservationKey || returns[o.ObservationKey]) && o.Seq > n.ObservationSeq {
			n.Status, n.ObservationSeq = LoadLoaded, o.Seq
		}
		if o.ObservationKey == "" && o.Sources == 0 {
			legacy = true
		}
		if ns := timeNs(o.CollectedMax); ns > n.HistoryNewestNs {
			n.HistoryNewestNs = ns
		}
	}
	if n.Status == "" {
		switch {
		case legacy:
			n.Status = LoadUnverifiable
			same, err := sameContent(l, node, group, pol)
			if err != nil {
				return WorkNode{}, err
			}
			n.SameContent = same
		case anyStored:
			n.Status = LoadSourcesOnly
		default:
			n.Status = LoadNotLoaded
		}
	}

	// 현재 조건으로 집합 전체를 처리한 관측이 없으면, 원천 결과가 저장돼 있어도 머지에 이 폴더의 상태가 없다: 결과 전부의 항목을
	// 미적재 근거로 낸다. 결과마다 따로 저장됐거나 다른 정책으로만 저장된 경우도 그렇다.
	if n.Status != LoadLoaded {
		for i, r := range uniq {
			ds, err := detectionsOf(eng, n.Results[i].Source, UnfilteredKey(normalize.RulesetVersion), r)
			if err != nil {
				return WorkNode{}, err
			}
			n.Pending = append(n.Pending, judgedAt(ds, pk, pol)...)
		}
	}

	for _, w := range n.Results {
		n.NewestNs = max(n.NewestNs, w.CollectedAtNs)
	}
	units, err := workUnits(l, uniq, n.Results, obs, legacy)
	if err != nil {
		return WorkNode{}, err
	}
	n.Units = units
	n.Freshness = FreshNoHistory
	rank := map[Freshness]int{FreshNoHistory: 0, FreshNotOlder: 1, FreshIncomparable: 2, FreshOlder: 3}
	for _, u := range units {
		if rank[u.Freshness] > rank[n.Freshness] {
			n.Freshness = u.Freshness
		}
	}
	return n, nil
}

// sameContent — 옛 이력용: 지금 결과를 지금 정책으로 정규화한 스냅샷이 같은 지문으로 이력에 있는가.
func sameContent(l WorkLedger, node string, group []*discoveryv1.CollectionResult, pol *scope.AssetPolicy) (bool, error) {
	snap, err := normalize.Normalize(group, "work:"+node, node, normalize.RulesetVersion, nil, pol)
	if err != nil {
		return false, fmt.Errorf("normalizing the results of %s: %w", node, err)
	}
	got, err := FindByContent(l, node, normalize.RulesetVersion, history.ContentHashV1(snap), history.ContentHashV2(snap))
	if err != nil {
		return false, err
	}
	return got != nil, nil
}

func timeNs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// Unloaded — 관측 시작 전 경고(소비자 결과 5): 이번에 관측할 노드 가운데 작업 폴더 결과가 아직 현재 조건으로 적재되지 않은
// 노드. 관측 실행은 그 노드의 작업 폴더 결과를 새 결과로 바꾸므로, 적재하지 않은 결과는 이력에 남지 않는다. observing은
// 관측 쪽 이름(봉투가 적은 이름)이어야 맞는다. 선언 노드라면 그 이름과 observed_as를 함께 준다. 비교할 때 대소문자는 가리지 않는다. 작업 폴더에 결과가 없는 노드는 잃을 것이 없어 넣지 않는다.
func Unloaded(nodes []WorkNode, observing []string) []WorkNode {
	var out []WorkNode
	for _, n := range nodes {
		if n.loaded() {
			continue
		}
		if slices.ContainsFunc(observing, func(o string) bool {
			return slices.ContainsFunc(n.Names, func(x string) bool { return strings.EqualFold(x, o) })
		}) {
			out = append(out, n)
		}
	}
	return out
}

// 머지 기능이 쓰는 연결 설정의 이름. upstream.DSNEnv · decision.DSNEnv와 같아야 한다(시험이 견준다).
const (
	historyDSNEnv = "PQCOTA_DSN"
	recordDSNEnv  = "PQCATON_DSN"
)

// Mode — 이 설치에서 머지 · 제거 기록 · 작업 폴더 적재 상태를 쓸 수 있는가(소비자 결과 6). 둘 다 있어야 켜진다. 꺼져 있으면
// 소비자는 지금처럼 작업 폴더의 결과만 대조한다. Missing은 비어 있는 설정의 이름이고 값은 싣지 않는다.
type Mode struct {
	Enabled bool
	Missing []string
}

// ModeFrom — getenv(보통 os.Getenv)로 연결 설정이 있는지만 본다. 연결은 열지 않는다.
func ModeFrom(getenv func(string) string) Mode {
	var m Mode
	for _, k := range []string{historyDSNEnv, recordDSNEnv} {
		if getenv(k) == "" {
			m.Missing = append(m.Missing, k)
		}
	}
	m.Enabled = len(m.Missing) == 0
	return m
}

// workUnits — 작업 폴더 결과를 기준 단위로 묶어 이력의 같은 단위와 견준다. 이력 쪽은 노드의 관측이 담은 원천 결과를 읽어 같은
// 단위 키(resultRecord)로 센다. 보존 정리로 원문을 읽을 수 없는 원천 결과는 세지 않는다. 출처 없는 옛 관측이 있으면 그 관측의
// 단위별 시각을 알 수 없으므로, 출처 있는 이력에 없는 단위는 「비교할 수 없음」이다.
func workUnits(l WorkLedger, results []*discoveryv1.CollectionResult, work []WorkResult, obs []history.Observation, legacy bool) ([]WorkUnit, error) {
	by := map[string]*WorkUnit{}
	zero := map[string]bool{}
	var keys []string
	for i, r := range results {
		rec, err := resultRecord(work[i].Source, r)
		if err != nil {
			return nil, err
		}
		u := by[rec.UnitKey]
		if u == nil {
			u = &WorkUnit{UnitKey: rec.UnitKey, Collector: rec.Collector}
			by[rec.UnitKey] = u
			keys = append(keys, rec.UnitKey)
		}
		if rec.CollectedAtNs == 0 {
			zero[rec.UnitKey] = true
		}
		u.NewestNs = max(u.NewestNs, rec.CollectedAtNs)
	}
	hist := map[string]int64{}
	histZero := map[string]bool{}
	seen := map[SourceID]bool{}
	for _, o := range obs {
		if o.Sources == 0 {
			continue
		}
		refs, err := l.ObservationSources(o.Seq)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			id := SourceID{HashRule: ref.HashRule, Hash: ref.Hash}
			if seen[id] {
				continue
			}
			seen[id] = true
			sr, err := l.SourceResult(ref.HashRule, ref.Hash)
			if err != nil {
				return nil, err
			}
			if sr == nil || sr.Result == nil {
				continue
			}
			rec, err := resultRecord(id, sr.Result)
			if err != nil {
				return nil, err
			}
			if rec.CollectedAtNs == 0 {
				histZero[rec.UnitKey] = true
			}
			hist[rec.UnitKey] = max(hist[rec.UnitKey], rec.CollectedAtNs)
		}
	}
	slices.Sort(keys)
	out := make([]WorkUnit, 0, len(keys))
	for _, k := range keys {
		u := *by[k]
		h, inHist := hist[k]
		u.HistoryNewestNs = h
		switch {
		case !inHist && legacy:
			u.Freshness = FreshIncomparable
		case !inHist:
			u.Freshness = FreshNoHistory
		case zero[k] || histZero[k] || u.NewestNs == 0 || h == 0:
			u.Freshness = FreshIncomparable
		case u.NewestNs < h:
			u.Freshness = FreshOlder
		default:
			u.Freshness = FreshNotOlder
		}
		out = append(out, u)
	}
	return out, nil
}
