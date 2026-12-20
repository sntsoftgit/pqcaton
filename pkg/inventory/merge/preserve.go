// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

// 반영한 관측의 보존(이슈 #9 요구 1 · 2 · 3).
//
// 흡수할 때 이력에서 읽은 것을 기록 저장소에 그대로 남긴다: 원천 수집 결과 원문, 관측이 가리킨 스냅샷, 관측의 메타데이터(원래
// 번호 · 적재 시각 · 처리 조건 · 원천 묶음 키 · 재처리 관계 · 되돌림 근거 · 적재 시도). 흡수 기록과 같은 노드 트랜잭션에 쓴다.
//
//   - 관측의 동일성은 관측 키다. 번호(Seq)는 기록 번호이고, 원래 이력의 관측 순서를 나타낸다(상류 번호는 늘기만 한다).
//   - 내용의 동일성은 digest다. 원천 결과는 (해시 규칙, 해시), 스냅샷은 history.ContentHashV1. 같은 내용은 한 번만 저장한다.
//     읽을 때 digest를 다시 계산해, 기록한 값과 다르면 쓰지 않는다([ErrPreservedCorrupt]).
//   - 보존 자료가 없는 흡수 기록(이 판 전에 흡수한 것)은 「이력 필요」다. 다시 흡수하면 그때 이력에서 읽어 채운다.

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

// ErrPreservedCorrupt — 보존한 원문의 digest를 다시 계산하니 기록한 값과 다르다. 그 원문을 쓰지 않는다.
var ErrPreservedCorrupt = errors.New("a preserved original does not match its recorded digest")

// PreservedReceipt — 적재 시도가 원천 결과 하나를 받은 꼴(상류 history.Receipt). 서명 값과 검증 사실을 받은 그대로 둔다.
type PreservedReceipt struct {
	Signature      string `json:"signature,omitempty"`
	Verification   string `json:"verification"`
	VerifyMode     string `json:"verify_mode"`
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
	Copies         int    `json:"copies"`
}

// PreservedReceived — 적재 시도 하나가 받은 원천 결과와 그 꼴들.
type PreservedReceived struct {
	HashRule string             `json:"hash_rule"`
	Hash     string             `json:"hash"`
	Receipts []PreservedReceipt `json:"receipts"`
}

// PreservedAttempt — 적재 시도 하나(상류 history.LoadAttempt). 흡수할 때까지의 시도만 든다. 흡수한 뒤 같은 결과를 다시 적재한
// 시도는 들지 않는다.
type PreservedAttempt struct {
	At      time.Time           `json:"at"`
	Outcome string              `json:"outcome"`
	Sources []PreservedReceived `json:"sources"`
}

// PreservedObservation — 흡수한 관측 하나의 원래 메타데이터. 원천 결과는 흡수 기록의 [AbsorbedSource]가, 스냅샷 내용은
// SnapshotDigest로 [Store.PreservedSnapshots]가 맡는다.
type PreservedObservation struct {
	Seq            int64 // 기록 번호(흡수 기록과 같다). 노드 안에서 원래 이력의 관측 순서다
	NodeID         string
	ObservationKey string // 출처 없이 적재된 옛 관측이면 빈 값
	ProcessingKey  string
	Ruleset        string
	SourcesKey     string    // history.SourcesKey. 옛 관측이면 빈 값
	LoadedAt       time.Time // 원래 적재 시각
	ReprocessOfKey string    // 재처리 관계(가리킨 관측의 관측 키). 없거나 흡수 전에 정리됐으면 빈 값
	// FromSeq · FromKey — 되돌림 관측의 근거. 관측 키가 history.ReturnObservationKey면 FromSeq, ReturnObservationKeyV2면 FromKey.
	// 기본 키면 둘 다 비어 있다. ReturnUnknown이면 근거를 찾지 못했다(복원할 수 없다).
	FromSeq       int64
	FromKey       string
	ReturnUnknown bool
	// SnapshotID · SnapshotDigest — 관측이 가리킨 스냅샷과 그 내용 지문. 흡수하기 전에 스냅샷이 정리됐으면 빈 값이다.
	SnapshotID     string
	SnapshotDigest string
	// SnapshotDigestV2 — 원래 이력이 그 스냅샷에 **저장한** v2 지문(history.StoredFingerprints, v0.41.0). 내용으로 다시 계산한 값이
	// 아니다: 상류 v0.29.0 전에 쓴 스냅샷이면 빈 값이고, 그 「없음」도 복원에 그대로 넘긴다. v0.41.0 전에 흡수한 기록도 빈 값이다.
	SnapshotDigestV2 string
	Attempts         []PreservedAttempt
}

// PreservedSource — 원천 결과 하나의 원문과 메타(상류 history.SourceResult).
type PreservedSource struct {
	Source      SourceID
	NodeID      string
	Collector   string
	CollectedAt time.Time // 적히지 않았으면 영 시각
	StoredAt    time.Time // 상류가 처음 저장한 시각
	Result      *discoveryv1.CollectionResult
}

// Preservation — 흡수 하나가 함께 쓰는 보존 자료.
type Preservation struct {
	Observation PreservedObservation
	Sources     []PreservedSource
	Snapshot    *history.Snapshot // 없으면 nil(흡수 전에 정리됨)
}

// validate — 보존 자료가 흡수 기록과 맞고, 원문이 기록한 digest와 맞는가. 저장소가 쓰기 전에 부른다.
func (p *Preservation) validate(in *AbsorbInput) error {
	o := p.Observation
	a := in.Absorption
	if o.Seq != a.Seq || o.NodeID != a.NodeID || o.ObservationKey != a.ObservationKey || o.ProcessingKey != a.ProcessingKey ||
		o.Ruleset != a.Ruleset {
		return invalid("the preserved observation %d does not match its absorption", o.Seq)
	}
	if o.LoadedAt.IsZero() {
		return invalid("the preserved observation %d has no load time", o.Seq)
	}
	if (o.SnapshotDigest == "") != (p.Snapshot == nil) {
		return invalid("the preserved observation %d and its snapshot disagree", o.Seq)
	}
	if p.Snapshot != nil {
		if got := history.ContentHashV1(p.Snapshot); got != o.SnapshotDigest {
			return invalid("the preserved snapshot of observation %d hashes to %s, not %s", o.Seq, got, o.SnapshotDigest)
		}
		if a.SnapshotDigest != "" && a.SnapshotDigest != o.SnapshotDigest {
			return invalid("the preserved snapshot of observation %d is not the absorbed one", o.Seq)
		}
		if o.SnapshotDigestV2 != "" {
			if got := history.ContentHashV2(p.Snapshot); got != o.SnapshotDigestV2 {
				return invalid("the preserved snapshot of observation %d hashes to %s under v2, not %s", o.Seq, got, o.SnapshotDigestV2)
			}
		}
	} else if o.SnapshotDigestV2 != "" {
		return invalid("the preserved observation %d has a v2 fingerprint without a snapshot", o.Seq)
	}
	if o.ObservationKey == "" {
		if len(p.Sources) != 0 {
			return invalid("the legacy observation %d carries preserved sources", o.Seq)
		}
		return nil
	}
	want := slices.Clone(in.Sources)
	slices.SortFunc(want, cmpSource)
	want = slices.Compact(want)
	var got []SourceID
	for _, s := range p.Sources {
		if err := checkSource(s); err != nil {
			return invalid("%v", err)
		}
		got = append(got, s.Source)
	}
	slices.SortFunc(got, cmpSource)
	if !slices.Equal(got, want) {
		return invalid("the preserved sources of observation %d are not its absorbed sources", o.Seq)
	}
	return nil
}

// checkSource — 원문을 그 규칙으로 다시 계산한 식별이 기록한 식별과 같은가.
func checkSource(s PreservedSource) error {
	if s.Result == nil {
		return fmt.Errorf("preserved source %s has no result", s.Source)
	}
	got, err := resultid.OfRule(s.Source.HashRule, s.Result)
	if err != nil || got.HashRule != s.Source.HashRule || got.Hash != s.Source.Hash {
		return fmt.Errorf("%w: source %s", ErrPreservedCorrupt, s.Source)
	}
	return nil
}

// encodeResult · decodeResult — 원천 결과 원문의 저장 꼴(protobuf 바이트). 식별은 정준형으로 계산하므로 바이트 순서와 무관하다.
func encodeResult(r *discoveryv1.CollectionResult) ([]byte, error) { return proto.Marshal(r) }

func decodeResult(s SourceID, b []byte) (*discoveryv1.CollectionResult, error) {
	r := &discoveryv1.CollectionResult{}
	if err := proto.Unmarshal(b, r); err != nil {
		return nil, fmt.Errorf("%w: source %s: %w", ErrPreservedCorrupt, s, err)
	}
	if err := checkSource(PreservedSource{Source: s, Result: r}); err != nil {
		return nil, err
	}
	return r, nil
}

// snapshotJSON — 스냅샷의 저장 꼴. 메시지는 protojson으로, 나머지는 그대로 적는다. 번호(Seq)와 Created는 저장소가 정하는 값이라
// 두지 않는다.
type snapshotJSON struct {
	ID              string            `json:"id"`
	NodeID          string            `json:"node_id"`
	RulesetVersion  string            `json:"ruleset_version"`
	CreatedAt       time.Time         `json:"created_at"`
	ExcludedByScope int               `json:"excluded_by_scope"`
	Findings        []json.RawMessage `json:"findings"`
	Edges           []json.RawMessage `json:"edges"`
	Completeness    json.RawMessage   `json:"completeness,omitempty"`
}

func encodeSnapshot(s *history.Snapshot) ([]byte, error) {
	out := snapshotJSON{ID: s.ID, NodeID: s.NodeID, RulesetVersion: s.RulesetVersion, CreatedAt: s.CreatedAt.UTC(),
		ExcludedByScope: s.ExcludedByScope, Findings: []json.RawMessage{}, Edges: []json.RawMessage{}}
	for _, f := range s.Findings {
		b, err := protojson.Marshal(f)
		if err != nil {
			return nil, err
		}
		out.Findings = append(out.Findings, b)
	}
	for _, e := range s.Edges {
		b, err := protojson.Marshal(e)
		if err != nil {
			return nil, err
		}
		out.Edges = append(out.Edges, b)
	}
	if s.Completeness != nil {
		b, err := protojson.Marshal(s.Completeness)
		if err != nil {
			return nil, err
		}
		out.Completeness = b
	}
	return json.Marshal(out)
}

func decodeSnapshot(digest string, b []byte) (*history.Snapshot, error) {
	var in snapshotJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("%w: snapshot %s: %w", ErrPreservedCorrupt, digest, err)
	}
	s, err := decodeSnapshotBody(digest, in)
	if err != nil {
		return nil, err
	}
	if got := history.ContentHashV1(s); got != digest {
		return nil, fmt.Errorf("%w: snapshot %s hashes to %s", ErrPreservedCorrupt, digest, got)
	}
	return s, nil
}

func decodeSnapshotBody(digest string, in snapshotJSON) (*history.Snapshot, error) {
	s := &history.Snapshot{ID: in.ID, NodeID: in.NodeID, RulesetVersion: in.RulesetVersion, CreatedAt: in.CreatedAt,
		ExcludedByScope: in.ExcludedByScope}
	for _, raw := range in.Findings {
		f := &discoveryv1.Finding{}
		if err := protojson.Unmarshal(raw, f); err != nil {
			return nil, fmt.Errorf("%w: snapshot %s: %w", ErrPreservedCorrupt, digest, err)
		}
		s.Findings = append(s.Findings, f)
	}
	for _, raw := range in.Edges {
		e := &discoveryv1.ObservedEdge{}
		if err := protojson.Unmarshal(raw, e); err != nil {
			return nil, fmt.Errorf("%w: snapshot %s: %w", ErrPreservedCorrupt, digest, err)
		}
		s.Edges = append(s.Edges, e)
	}
	if len(in.Completeness) > 0 {
		c := &commonv1.Completeness{}
		if err := protojson.Unmarshal(in.Completeness, c); err != nil {
			return nil, fmt.Errorf("%w: snapshot %s: %w", ErrPreservedCorrupt, digest, err)
		}
		s.Completeness = c
	}
	return s, nil
}

// decodeSnapshotV2 — v2 칸에 보존한 스냅샷. 다시 계산한 v2가 칸의 지문과 같아야 한다.
func decodeSnapshotV2(digest string, b []byte) (*history.Snapshot, error) {
	var in snapshotJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("%w: snapshot %s: %w", ErrPreservedCorrupt, digest, err)
	}
	s, err := decodeSnapshotBody(digest, in)
	if err != nil {
		return nil, err
	}
	if got := history.ContentHashV2(s); got != digest {
		return nil, fmt.Errorf("%w: snapshot %s hashes to %s under v2", ErrPreservedCorrupt, digest, got)
	}
	return s, nil
}

// preserve — 원장에서 관측 하나의 보존 자료를 만든다. 원천 결과는 흡수가 이미 읽어 검증한 것(full)을 쓴다. 스냅샷이 흡수 전에
// 정리됐으면 Snapshot이 nil이다.
func preserve(l Ledger, obs *history.Observation, full []*history.SourceResult, snap *history.Snapshot) (*Preservation, error) {
	p := &Preservation{Observation: PreservedObservation{Seq: obs.Seq, NodeID: obs.NodeID, ObservationKey: obs.ObservationKey,
		ProcessingKey: obs.ProcessingKey, Ruleset: obs.RulesetVersion, LoadedAt: us(obs.LoadedAt), SnapshotID: obs.SnapshotID}}
	if snap != nil {
		cp := *snap
		cp.CreatedAt = us(cp.CreatedAt)
		p.Snapshot = &cp
		p.Observation.SnapshotDigest = history.ContentHashV1(snap)
		// 이력이 저장한 v2를 그대로 남긴다(다시 계산하지 않는다). 상류 v0.29.0 전에 쓴 스냅샷이면 빈 값이다.
		_, v2, ok, err := l.StoredFingerprints(obs.SnapshotID)
		if err != nil {
			return nil, queryFailed(err)
		}
		if ok {
			p.Observation.SnapshotDigestV2 = v2
		}
	}
	if obs.ObservationKey == "" {
		return p, nil
	}
	var recv []history.ReceivedSource
	for _, f := range full {
		p.Sources = append(p.Sources, PreservedSource{Source: SourceID{HashRule: f.HashRule, Hash: f.Hash}, NodeID: f.NodeID,
			Collector: f.CollectorID, CollectedAt: us(f.CollectedAt), StoredAt: us(f.StoredAt), Result: f.Result})
		recv = append(recv, history.ReceivedSource{SourceResult: history.SourceResult{HashRule: f.HashRule, Hash: f.Hash}})
	}
	slices.SortFunc(p.Sources, func(a, b PreservedSource) int { return cmpSource(a.Source, b.Source) })
	slices.SortFunc(recv, func(a, b history.ReceivedSource) int {
		return cmpSource(SourceID{a.HashRule, a.Hash}, SourceID{b.HashRule, b.Hash})
	})
	p.Observation.SourcesKey = history.SourcesKey(recv)
	if obs.ReprocessOf != 0 {
		prev, err := l.Observation(obs.ReprocessOf)
		if err != nil {
			return nil, queryFailed(err)
		}
		if prev != nil {
			p.Observation.ReprocessOfKey = prev.ObservationKey
		}
	}
	var err error
	if p.Observation.FromSeq, p.Observation.FromKey, p.Observation.ReturnUnknown, err = returnBasis(l, obs, p.Observation.SourcesKey); err != nil {
		return nil, err
	}
	atts, err := l.ObservationAttempts(obs.Seq)
	if err != nil {
		return nil, queryFailed(err)
	}
	for _, a := range atts {
		pa := PreservedAttempt{At: us(a.At), Outcome: a.Outcome}
		for _, s := range a.Sources {
			pr := PreservedReceived{HashRule: s.HashRule, Hash: s.Hash}
			for _, rc := range s.Receipts {
				pr.Receipts = append(pr.Receipts, PreservedReceipt{Signature: rc.Signature, Verification: rc.Verification,
					VerifyMode: rc.VerifyMode, KeyFingerprint: rc.KeyFingerprint, Copies: rc.Copies})
			}
			pa.Sources = append(pa.Sources, pr)
		}
		p.Observation.Attempts = append(p.Observation.Attempts, pa)
	}
	return p, nil
}

// us — 보존하는 시각은 UTC · 마이크로초다(Postgres의 정밀도, 상류 복원도 이렇게 맞춘다). 영 시각은 그대로 둔다.
func us(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC().Truncate(time.Microsecond)
}

// returnBasis — 관측 키가 기본 키가 아니면 되돌림 관측이다. 그 키를 만든 직전 관측을 찾는다: 키가 v2면 직전 관측의 키, v1이면
// 직전 관측의 번호. 직전 관측이 흡수 전에 정리돼 v2 근거를 찾지 못하면 unknown이다. v1은 번호만 쓰므로 정리돼도 찾는다.
func returnBasis(l Ledger, obs *history.Observation, sourcesKey string) (fromSeq int64, fromKey string, unknown bool, err error) {
	base := history.ObservationKey(sourcesKey, obs.ProcessingKey)
	if obs.ObservationKey == base {
		return 0, "", false, nil
	}
	list, err := l.Observations(obs.NodeID)
	if err != nil {
		return 0, "", false, queryFailed(err)
	}
	for i := len(list) - 1; i >= 0; i-- {
		p := list[i]
		if p.Seq < obs.Seq && p.ObservationKey != "" && history.ReturnObservationKeyV2(base, p.ObservationKey) == obs.ObservationKey {
			return 0, p.ObservationKey, false, nil
		}
	}
	for s := obs.Seq - 1; s >= 1; s-- {
		if history.ReturnObservationKey(base, s) == obs.ObservationKey {
			return s, "", false, nil
		}
	}
	return 0, "", true, nil
}
