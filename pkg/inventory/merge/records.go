// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package merge — 최신 머지가 쓰는 pqcaton 몫의 기록(설계안 5.1 · 5.5 · 5.9, 이슈 #5).
//
// 상류 이력은 보존 정리로 관측을 지운다. 머지를 상류 관측에서만 다시 계산하면 그때 그 관측에서만 검출된
// 항목도 사라진다. 그래서 pqcaton이 결과 · 처리 · 검출 · 흡수 기록을 따로 남기고, 실행 출처와 제거
// 기록, 관측 반영 제외 기록, 반영한 관측의 보존 자료(이슈 #9), 처리 연결(이슈 #15)을 표로 둔다. **모두 추가만 한다.** 고치거나 지우는
// 길이 없다.
//
// 이 패키지는 기록과 저장소, 관측 하나를 흡수하는 절차, 흡수한 기록으로 하는 머지 계산과 제거의 효력(Compute),
// 그리고 상류를 일관되게 읽어 머지 한 벌과 그 버전을 만드는 일(Build)을 맡는다. 선언 노드로 잇는 대조와 판정
// 고정은 다음 단계다.
package merge

import (
	"errors"
	"fmt"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
)

// SourceID — 원천 결과 하나의 식별(상류 원장과 같은 값, resultid.Of).
type SourceID struct {
	HashRule string
	Hash     string
}

func (s SourceID) String() string { return s.HashRule + ":" + s.Hash }

// LegacyHashRule — 출처 없이 적재된 옛 관측의 근거를 가리키는 식별 규칙. 원천 결과가 없으므로 상류 스냅샷의 v1 지문을
// 해시 자리에 둔다. 상류의 원천 결과 식별 규칙과 겹치지 않는다.
//
// 옛 관측을 흡수할 때 그 스냅샷을 원천 결과 하나처럼 기록한다: 결과 기록(시각 없음, 단위 없음) · 처리 기록 · 검출
// 기록을 이 식별과 [LegacyProcessingKey]로 쓴다. 그래야 상류가 그 관측과 스냅샷을 정리해도 항목이 남는다(제거 기록으로만
// 항목을 뺀다). 처리 조건을 재현한 것은 아니므로 흡수 기록은 여전히 「옛 관측」으로 재현 실패이고, 항목의 시각과 상태는
// 「확인 불가」다.
const LegacyHashRule = "pqcaton-legacy-snapshot/v1"

// LegacyProcessingKey — 옛 관측 스냅샷을 기록할 때 쓰는 처리 조건 자리. 상류의 처리 조건 식별과 겹치지 않는다. 현재
// 처리 조건이 무엇이든 머지에 들어간다(옛 관측은 어느 조건으로도 재현할 수 없다). v0.43.0까지의 기록이다. 그 뒤로는 판정 값과 함께
// [UnfilteredLegacyKey]로 쓴다.
const LegacyProcessingKey = "pqcaton-legacy-snapshot"

// LegacyHashRuleV2 — 이력이 v2 지문을 저장한 옛 관측 스냅샷의 근거 식별 규칙(v0.41.0). v1은 JCA 칸만 다른 스냅샷을 가르지
// 못하므로, v2가 있으면 v2를 해시 자리에 둔다. v0.41.0 전에 쓴 기록과 v2가 없는 스냅샷은 그대로 [LegacyHashRule]이다.
const LegacyHashRuleV2 = "pqcaton-legacy-snapshot/v2"

// LegacySource — 옛 관측 스냅샷의 근거 식별(v1).
func LegacySource(snapshotDigest string) SourceID {
	return SourceID{HashRule: LegacyHashRule, Hash: snapshotDigest}
}

// LegacySourceOf — 옛 관측 스냅샷의 근거 식별. 이력이 저장한 v2가 있으면 v2 규칙, 없으면 v1 규칙이다.
func LegacySourceOf(v1, storedV2 string) SourceID {
	if storedV2 != "" {
		return SourceID{HashRule: LegacyHashRuleV2, Hash: storedV2}
	}
	return LegacySource(v1)
}

// IsLegacySource — 옛 관측 스냅샷의 근거 식별인가(v1 · v2 규칙 모두).
func IsLegacySource(s SourceID) bool {
	return s.HashRule == LegacyHashRule || s.HashRule == LegacyHashRuleV2
}

// ItemKind — 검출 항목의 종류.
type ItemKind string

const (
	ItemAsset ItemKind = "asset"
	ItemEdge  ItemKind = "edge"
)

// ResultRecord — 원천 결과 하나를 흡수했다. 정책과 무관한 사실만 든다. **어느 관측이 처음 담았는지는
// 두지 않는다**: 흡수 순서에 따라 값이 달라지면 공유 기록이 순서에 기대게 된다. 그 연결은
// [AbsorbedSource]에서 읽는다.
type ResultRecord struct {
	Source    SourceID
	NodeID    string // 봉투의 대상 노드(원천 노드)
	Collector string // 봉투의 수집기 ID
	// NodeNames — 봉투가 들고 온 노드의 다른 이름(fqdn · 짧은 호스트명 · machine-id · 수집기가 붙인 id). 대상 노드 id와
	// 같은 값과 빈 값은 빼고, 처음 순서를 지킨다. 대조가 선언 노드로 잇는 규칙(이름 · 관측 이름과 대소문자 무시로 맞대기)이
	// 스냅샷 보고서와 같으려면 이 이름들이 있어야 한다. 옛 관측의 스냅샷 기록에는 없다.
	NodeNames []string
	// UnitKey — 기준 단위(5.2). 수집기 하나가 노드마다 단위 하나인 경우는 수집기 ID다. JVM은 배포본마다
	// 결과가 하나이므로 「수집기 ID / 키 종류 / 배포본 키」다.
	UnitKey string
	// UnitWeak — 배포본 키가 약한 키(jar-name · java-home · exe-path)다. 서로 다른 앱이 한 단위로 묶일 수 있다.
	UnitWeak bool
	// IsGap — 배포본을 알 수 없는 JVM 관측 실패(구성 요소가 없는 JVM 결과). 어느 배포본에도 붙이지 않는다.
	IsGap bool
	// CollectedAtNs — 원래 관측 시각(나노초). 0이면 결과에 적히지 않았다(시각 비교 불가).
	CollectedAtNs int64
	CoveredLayers []string
	MissingLayers []string
}

// ProcessingRecord — 그 원천 결과를 그 처리 조건으로 처리했다. 처리 조건은 정책과 무관하게 규칙 판만의 키([UnfilteredKey])이고,
// v0.43.0까지의 기록은 상류 관측의 처리 조건이다. **규칙 판을 재현한 흡수만 만든다.**
// 재현하지 못한 것은 이 표에 쓰지 않고 그 흡수의 [Absorption]에 이유로 남긴다. 그래야 먼저 흡수한
// 운영자에게 정책 파일이 없었다는 사정이 원천 결과의 영구 속성이 되지 않는다.
type ProcessingRecord struct {
	Source        SourceID
	ProcessingKey string
	Ruleset       string
	Detections    int // 검출 기록(근거 행) 수, 0 포함. 재현했으므로 언제나 센 값이다
}

// DetectionRecord — 그 처리에서 항목 하나가 검출되었다. 항목 키는 **관측 쪽 값**이다(선언 노드로 잇지 않는다).
type DetectionRecord struct {
	Source        SourceID
	ProcessingKey string
	Kind          ItemKind
	ItemKey       string
	// EvidenceID — 근거 식별(자산은 finding id, 통신은 빈 값: 통신 키가 이미 근거 하나를 가리킨다). 같은 항목의 근거가
	// 여럿일 수 있다: 같은 libssl을 두 경로에서 보거나, 그 가운데 일부만 정책이 뺀 경우다. 하나로 줄이면 경로 · finding ·
	// 제외 근거가 사라지고 머지에서 되살릴 수 없다.
	EvidenceID string
	NodeID     string
	// Managed — v0.43.0까지의 기록에서는 흡수할 때의 판정이다(false = 그때의 정책이 뺀 근거). PolicyInput이 있는 자산 기록에서는 쓰지
	// 않는다(false로 둔다). 통신은 언제나 true다. **머지의 근거([Evidence])에서는 읽을 때의 판정이다**: Management가 managed일
	// 때만 true다.
	Managed bool
	// PolicyInput — 정책 판정에 쓰는 값. 정책 없이 처리한 자산 기록에만 있다(이슈 #15).
	PolicyInput *PolicyInput
	Summary     DetectionSummary
}

// ProcessVia — 관측을 정책 없이 처리한 방식.
type ProcessVia string

const (
	ViaAbsorb    ProcessVia = "absorb"    // 흡수하면서 처리했다
	ViaReprocess ProcessVia = "reprocess" // 이미 흡수한 관측을 보존 원문으로 다시 처리했다
)

// ProcessedObservation — 관측 하나를 정책 없이 처리했다는 연결(이슈 #15). 처리 · 검출 기록은 원천 결과마다 한 벌이라 어느 관측 때문에
// 쓰였는지 말하지 않는다. 재현은 이 연결로 새 기록을 쓸지 정한다([Rows.ReplayRange]).
type ProcessedObservation struct {
	Seq           int64 // 관측 번호
	ProcessingKey string
	Via           ProcessVia
	// UnknownExcluded — 내용을 알 수 없는 제외 수: 옛 관측의 스냅샷이 적은, 적재할 때 정책이 뺀 자산 수. 0은 「제외 없음」이 아니라
	// 「기록 없음」이다(그 칸이 생기기 전의 스냅샷도 0이다). 출처 있는 관측은 원문에 모든 자산이 있으므로 언제나 0이다.
	UnknownExcluded int
}

// DetectionSummary — 원문 없이 보일 요약. 자산과 통신이 쓰는 칸이 다르다.
type DetectionSummary struct {
	// 자산
	FindingID   string `json:"finding_id,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Path        string `json:"path,omitempty"`
	Evidence    string `json:"evidence,omitempty"`
	// 통신
	Count       uint64 `json:"count,omitempty"`
	FirstSeenNs int64  `json:"first_seen_ns,omitempty"`
	LastSeenNs  int64  `json:"last_seen_ns,omitempty"`
	Group       string `json:"group,omitempty"`
}

// 재현하지 못한 이유.
const (
	ReasonRulesetDiffers = "ruleset-differs"    // 관측의 규칙 판이 pqcaton이 링크한 판과 다르다
	ReasonNoPolicy       = "no-matching-policy" // 가진 정책 어느 것도 관측의 처리 조건과 맞지 않는다(v0.43.0까지의 기록. 새로 생기지 않는다)
	ReasonLegacy         = "legacy-observation" // 출처 없이 적재된 옛 관측이다
)

// Absorption — 관측 하나를 흡수했다. 이 흡수에서 처리 조건을 재현했는지와 그 이유가 여기 있다.
type Absorption struct {
	Seq            int64
	NodeID         string
	ObservationKey string // 옛 관측이면 빈 값
	ProcessingKey  string
	Ruleset        string
	Reproduced     bool
	Reason         string // 재현했으면 빈 값
	PolicySHA256   string // 재현에 쓴 정책 파일의 내용 해시(v0.43.0까지). 정책 없이 처리하면 빈 값
	SnapshotDigest string // 옛 관측일 때 스냅샷의 v1 지문
	// AbsorbedAt — 저장소가 이 기록을 처음 쓴 시각(Postgres는 created_at). 같은 관측을 다시 흡수해도 바뀌지 않는다. 흡수하는 쪽이
	// 넣은 값은 쓰지 않는다. 머지 버전에는 들어가지 않는다.
	AbsorbedAt time.Time
}

// AbsorbedSource — 관측 하나가 담은 원천 결과.
type AbsorbedSource struct {
	Seq    int64
	Source SourceID
}

// RunSource — 원천 결과가 실행 X에서 나왔다(observerun manifest를 공개 코어의 연결 함수가 읽어 쓴다).
type RunSource struct {
	RunID          string
	Source         SourceID
	NodeID         string
	FileName       string
	FileSHA256     string
	CarriedFromRun string // 이어 받은 파일이면 그 결과를 실제로 관측한 실행
	RunStartedNs   int64
	LinkedBy       string
}

// RemovalAction — 제거 기록의 동작.
type RemovalAction string

const (
	ActionRemove RemovalAction = "remove"
	ActionCancel RemovalAction = "cancel"
)

// DetectionRef — 제거 범위에 든 근거 하나. 미적재 관측의 항목은 원천 결과만 적는다(처리 조건 · 항목은 빈 값).
type DetectionRef struct {
	Source        SourceID `json:"source"`
	ProcessingKey string   `json:"processing_key,omitempty"`
	Kind          ItemKind `json:"kind,omitempty"`
	ItemKey       string   `json:"item_key,omitempty"`
	EvidenceID    string   `json:"evidence_id,omitempty"`
	// Observations — 제거할 때 이 근거의 원천 결과를 담았던 흡수 관측 번호(요구 6-b의 대상 관측). 제거 기록에 고정해, 그 뒤 같은
	// 결과를 다시 처리 · 흡수해도 늘지 않는다. v0.36.0 전의 제거 기록에는 없다.
	Observations []int64 `json:"observations,omitempty"`
}

// Removal — 제거 · 제거 취소 기록. 순번은 저장소가 매긴다.
type Removal struct {
	Seq      int64
	Action   RemovalAction
	Kind     ItemKind
	ItemKey  string
	NodeID   string
	Scope    []DetectionRef // 제거일 때: 그때 머지에 있던 그 항목의 근거
	LatestNs int64          // 제거일 때: 범위 가운데 가장 늦은 collected_at(나노초). 0이면 비교할 시각 없음
	CancelOf int64          // 취소일 때: 대상 제거의 순번
	Operator string
	Reason   string
	At       time.Time // 기록 시각(저장소가 채운다)
	// replayAt — 재현한 머지의 항목으로 만든 제거이면 그 순번(이슈 #13). 저장소는 이런 제거를 쓰지 않는다([ErrReplayReadOnly]).
	replayAt int64
}

// AbsorbInput — 흡수 하나에 쓸 행 전부. 저장소는 이것을 한 트랜잭션으로 쓴다.
type AbsorbInput struct {
	Absorption Absorption
	Sources    []SourceID
	Results    []ResultRecord
	Processing []ProcessingRecord // 재현했을 때만
	Detections []DetectionRecord  // 재현했을 때만
	// UnknownExcluded — 처리 연결에 남길 내용을 알 수 없는 제외 수([ProcessedObservation.UnknownExcluded]).
	UnknownExcluded int
	// Preserved — 관측의 원문 · 메타데이터(이슈 #9). 흡수 기록과 같은 트랜잭션으로 쓴다. 이미 흡수한 관측에 보존 자료가 없으면
	// 이것만 채운다(「이력 필요」였던 기록).
	Preserved *Preservation
	// v043 — v0.43.0까지의 꼴로 쓴다. 시험이 옛 기록을 만들 때만 쓴다.
	v043 bool
}

// processingKey — 이 흡수의 처리 · 검출 기록이 쓰는 처리 키.
func (in *AbsorbInput) processingKey() string {
	legacy := in.Absorption.Reason == ReasonLegacy
	switch {
	case in.v043 && legacy:
		return LegacyProcessingKey
	case in.v043:
		return in.Absorption.ProcessingKey
	case legacy:
		return UnfilteredLegacyKey
	}
	return UnfilteredKey(in.Absorption.Ruleset)
}

// link — 이 흡수가 남길 처리 연결. 처리하지 않았으면 nil이다.
func (in *AbsorbInput) link() *ProcessedObservation {
	if in.v043 || (!in.Absorption.Reproduced && len(in.Processing) == 0) {
		return nil
	}
	return &ProcessedObservation{Seq: in.Absorption.Seq, ProcessingKey: in.processingKey(), Via: ViaAbsorb, UnknownExcluded: in.UnknownExcluded}
}

// ReprocessItem — 이미 흡수한 관측 하나를 보존 원문으로 정책 없이 처리한 결과.
type ReprocessItem struct {
	Link       ProcessedObservation
	Processing []ProcessingRecord
	Detections []DetectionRecord
}

// Rows — 한 조직의 기록 전부(한 시점에 읽은 것).
type Rows struct {
	Results         []ResultRecord
	Processing      []ProcessingRecord
	Detections      []DetectionRecord
	Absorptions     []Absorption
	AbsorbedSources []AbsorbedSource
	// Processed — 관측을 정책 없이 처리한 연결(이슈 #15), 관측 번호 · 처리 키 순.
	Processed  []ProcessedObservation
	RunSources []RunSource
	Removals   []Removal
	// AbsorbExclusions — 관측 반영 제외와 그 취소(이슈 #7). 항목 제거가 아니다.
	AbsorbExclusions []AbsorbExclusion
	// Observations — 흡수한 관측의 보존 메타데이터(이슈 #9), 번호 순. 원문은 들지 않는다([Store.PreservedSources] ·
	// [Store.PreservedSnapshots]로 읽는다). 흡수 기록에 짝이 없으면 그 관측은 「이력 필요」다.
	Observations []PreservedObservation
	// PreservedSourceIDs · PreservedSnapshotDigests — 원문을 보존한 원천 결과 식별과 스냅샷 내용 지문(정렬). 원문은 들지 않는다.
	// PreservedSnapshotDigests는 v1 칸(저장된 v2가 없던 스냅샷), PreservedSnapshotDigestsV2는 v2 칸이다(v0.41.0).
	PreservedSourceIDs         []SourceID
	PreservedSnapshotDigests   []string
	PreservedSnapshotDigestsV2 []string
	// Epochs — 이력 복원의 번호 짝([Epoch]). Base 순.
	Epochs []Epoch
	// Head — 이 읽기 시점의 커밋 장부 마지막 순번(이슈 #13). 장부에 줄이 없으면 0이다.
	Head int64
	// Commits — 커밋 장부의 줄, 순번 순. [Rows.At]로 좁힌 사본에는 그 순번까지만 든다.
	Commits []CommitRecord
	// seq — 행마다 그 행을 더한 장부 순번([rowSeqs]).
	seq rowSeqs
}

var (
	// ErrInvalid — 쓰려는 기록이 스스로 맞지 않는다. 아무것도 쓰지 않았다.
	ErrInvalid = errors.New("merge record is invalid")
	// ErrCancelTarget — 취소의 대상이 유효한 제거가 아니다(없거나, 취소 기록이거나).
	ErrCancelTarget = errors.New("the removal to cancel does not exist")
	// ErrAlreadyCancelled — 그 제거는 이미 취소되었다. 다시 빼려면 새 제거를 더한다.
	ErrAlreadyCancelled = errors.New("that removal is already cancelled")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, a...)...)
}

// Validate — 흡수 하나의 행이 서로 맞는가. 저장소는 쓰기 전에 이것을 부른다.
func (in *AbsorbInput) Validate() error {
	a := in.Absorption
	if a.Seq <= 0 {
		return invalid("observation seq %d", a.Seq)
	}
	if a.NodeID == "" {
		return invalid("observation %d has no node", a.Seq)
	}
	if a.Reproduced && a.Reason != "" {
		return invalid("observation %d is reproduced but carries a reason", a.Seq)
	}
	legacy := a.Reason == ReasonLegacy
	wantPK := in.processingKey()
	if in.UnknownExcluded < 0 || (in.UnknownExcluded > 0 && !legacy) {
		return invalid("observation %d counts %d exclusions of unknown content", a.Seq, in.UnknownExcluded)
	}
	if legacy {
		for _, s := range in.Sources {
			if !IsLegacySource(s) {
				return invalid("legacy observation %d carries a source %s that is not its snapshot", a.Seq, s)
			}
		}
	}
	if !a.Reproduced {
		if a.Reason == "" {
			return invalid("observation %d is not reproduced and gives no reason", a.Seq)
		}
		// 재현하지 못한 흡수는 공유 처리 · 검출 기록을 쓰지 않는다. 옛 관측의 스냅샷 기록만 예외다(전용 식별과 처리 조건).
		if !legacy && (len(in.Processing) > 0 || len(in.Detections) > 0) {
			return invalid("observation %d is not reproduced but carries processing or detection rows", a.Seq)
		}
	}
	src := map[SourceID]bool{}
	for _, s := range in.Sources {
		if s.HashRule == "" || s.Hash == "" {
			return invalid("observation %d has a source without an identity", a.Seq)
		}
		src[s] = true
	}
	for _, r := range in.Results {
		if !src[r.Source] {
			return invalid("result %s is not among the sources of observation %d", r.Source, a.Seq)
		}
	}
	for _, p := range in.Processing {
		if !src[p.Source] {
			return invalid("processing of %s is not among the sources of observation %d", p.Source, a.Seq)
		}
	}
	if err := validateProcessing(a.Seq, wantPK, in.Processing, in.Detections); err != nil {
		return err
	}
	if in.link() != nil {
		if err := processesAll(a.Seq, in.Sources, in.Processing); err != nil {
			return err
		}
	}
	if in.Preserved != nil {
		return in.Preserved.validate(in)
	}
	return nil
}

// validateProcessing — 관측 하나의 처리 · 검출 기록이 처리 키 pk 아래 서로 맞는가.
func validateProcessing(seq int64, pk string, processing []ProcessingRecord, detections []DetectionRecord) error {
	proc := map[SourceID]bool{}
	for _, p := range processing {
		if p.ProcessingKey != pk {
			return invalid("processing of %s is under another processing key than observation %d", p.Source, seq)
		}
		if p.Detections < 0 {
			return invalid("processing of %s counts %d detections", p.Source, p.Detections)
		}
		proc[p.Source] = true
	}
	count := map[SourceID]int{}
	for _, d := range detections {
		if !proc[d.Source] || d.ProcessingKey != pk {
			return invalid("detection %s of %s has no processing row in observation %d", d.ItemKey, d.Source, seq)
		}
		if d.Kind != ItemAsset && d.Kind != ItemEdge {
			return invalid("detection %s has kind %q", d.ItemKey, d.Kind)
		}
		if d.ItemKey == "" {
			return invalid("detection of %s has no item key", d.Source)
		}
		// 정책 없이 처리한 자산 기록에는 판정 값이 있고 판정은 없다. 그 밖의 기록에는 판정 값이 없다.
		if want := IsUnfilteredKey(pk) && d.Kind == ItemAsset; want != (d.PolicyInput != nil) || (want && d.Managed) {
			return invalid("detection %s of %s does not carry what the policy is judged with as its processing key requires", d.ItemKey, d.Source)
		}
		count[d.Source]++
	}
	for _, p := range processing {
		if count[p.Source] != p.Detections {
			return invalid("processing of %s says %d detections but carries %d", p.Source, p.Detections, count[p.Source])
		}
	}
	return nil
}

// processesAll — 처리 기록이 관측 seq의 원천 결과 전부를 한 번씩 덮는가. 처리 연결은 관측을 통째로 처리했다는 뜻이라, 일부만 처리하고
// 연결을 남기면 나머지는 처리하지 않은 채 재처리 대상에서 빠진다.
func processesAll(seq int64, sources []SourceID, processing []ProcessingRecord) error {
	want := map[SourceID]bool{}
	for _, s := range sources {
		want[s] = true
	}
	got := map[SourceID]bool{}
	for _, p := range processing {
		if !want[p.Source] {
			return invalid("processing of %s is not among the sources of observation %d", p.Source, seq)
		}
		if got[p.Source] {
			return invalid("observation %d carries the processing of %s twice", seq, p.Source)
		}
		got[p.Source] = true
	}
	if len(got) != len(want) {
		return invalid("observation %d has %d source result(s) but %d are processed", seq, len(want), len(got))
	}
	return nil
}

// checkReprocess — 다시 처리한 기록 it이 저장소의 흡수 기록 a와 그 관측이 가져온 원천 결과 sources에 맞는가. 저장소가 쓰는 트랜잭션
// 안에서 읽은 값으로 부른다.
func checkReprocess(it ReprocessItem, a Absorption, sources []SourceID) error {
	pk := UnfilteredKey(a.Ruleset)
	if a.Reason == ReasonLegacy {
		pk = UnfilteredLegacyKey
	} else {
		if a.Ruleset != normalize.RulesetVersion {
			return invalid("observation %d is of ruleset %s, which this build (%s) cannot process", a.Seq, a.Ruleset, normalize.RulesetVersion)
		}
		if it.Link.UnknownExcluded != 0 {
			return invalid("observation %d counts %d exclusions of unknown content", a.Seq, it.Link.UnknownExcluded)
		}
	}
	if it.Link.ProcessingKey != pk {
		return invalid("the reprocessing of observation %d is under processing key %s, not %s", a.Seq, it.Link.ProcessingKey, pk)
	}
	for _, p := range it.Processing {
		if p.Ruleset != a.Ruleset {
			return invalid("the reprocessing of %s is of ruleset %s, observation %d of %s", p.Source, p.Ruleset, a.Seq, a.Ruleset)
		}
	}
	return processesAll(a.Seq, sources, it.Processing)
}

// validateReprocess — 다시 처리한 기록이 스스로 맞는가. 흡수 기록과 맞는지는 저장소가 본다([checkReprocess]).
func validateReprocess(items []ReprocessItem) error {
	for _, it := range items {
		l := it.Link
		if l.Seq <= 0 || l.Via != ViaReprocess || !IsUnfilteredKey(l.ProcessingKey) || l.UnknownExcluded < 0 {
			return invalid("the reprocessing of observation %d is not a reprocessing record", l.Seq)
		}
		if len(it.Processing) == 0 {
			return invalid("the reprocessing of observation %d carries no processing row", l.Seq)
		}
		if err := validateProcessing(l.Seq, l.ProcessingKey, it.Processing, it.Detections); err != nil {
			return err
		}
	}
	return nil
}

// validateRemoval — 제거 기록 하나가 스스로 맞는가(대상의 유효성은 저장소가 본다).
func validateRemoval(r *Removal) error {
	switch r.Action {
	case ActionRemove:
		if r.Kind != ItemAsset && r.Kind != ItemEdge || r.ItemKey == "" {
			return invalid("a removal needs an item")
		}
		if len(r.Scope) == 0 {
			return invalid("a removal needs the evidence it covers")
		}
		if r.CancelOf != 0 {
			return invalid("a removal cannot cancel another")
		}
	case ActionCancel:
		if r.CancelOf <= 0 {
			return invalid("a cancellation needs the removal it cancels")
		}
	default:
		return invalid("removal action %q", r.Action)
	}
	if r.Operator == "" {
		return invalid("a removal record needs an operator")
	}
	return nil
}

func validateRunSource(r *RunSource) error {
	if r.RunID == "" || r.Source.HashRule == "" || r.Source.Hash == "" || r.NodeID == "" {
		return invalid("a run source needs the run, the result and its node")
	}
	if r.LinkedBy == "" {
		return invalid("a run source needs who linked it")
	}
	return nil
}

// ProcessingState — 원천 결과 하나가 처리 조건 하나로 어떤 상태인가(설계안 5.9 「표시」).
type ProcessingState int

const (
	// NotAbsorbed — 그 처리 조건으로 흡수한 관측이 없다. 상류에는 이미 처리된 관측이 있는데 아직 흡수하지 않았을
	// 수 있으므로 「처리한 적 없음」이 아니다. 「적재된 관측 없음」은 상류 원장을 정상 조회해 확인했을 때만 말한다.
	NotAbsorbed ProcessingState = iota
	// Unreproduced — 그 처리 조건으로 흡수했지만 어느 흡수도 처리 조건을 재현하지 못했다(현재 보존 기록으로 복원 불가).
	Unreproduced
	// Processed — 재현해 처리했다. 검출 수는 0일 수 있다.
	Processed
)

// ProcessingOf — 원천 결과 src가 조건 keys로 어떤 상태인지와, 처리했으면 검출 수. 재현하지 못했으면 그 흡수들의 이유도 준다.
func (r *Rows) ProcessingOf(src SourceID, keys Keys) (state ProcessingState, detections int, reasons []string) {
	rd := r.reading(keys)
	state, reasons = rd.stateOf(r, src)
	for _, p := range r.Processing {
		if p.Source == src && p.ProcessingKey == rd.use[src] {
			detections = p.Detections
		}
	}
	return state, detections, reasons
}
