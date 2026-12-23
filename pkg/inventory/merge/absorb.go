// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

// Ledger — 흡수가 읽는 상류 원장. 옛 관측의 스냅샷 지문을 내려고 ByID도 쓴다. 상류 메모리 · Postgres 저장소가 다 맞는다.
// Org는 원장이 묶인 조직이다. 머지 저장소의 조직과 다르면 흡수하지 않는다.
type Ledger interface {
	history.ObservationLedger
	ByID(id string) (*history.Snapshot, error)
	// StoredFingerprints — 스냅샷 id에 저장된 v1 · v2 지문(상류 v0.29.0). v2는 그 전에 쓴 행이면 빈 값이다. 흡수가 저장된 v2를
	// 보존해 복원 · 계획에 넘긴다(v0.41.0).
	StoredFingerprints(id string) (v1, v2 string, ok bool, err error)
	Org() org.ID
}

// Policy — 운영자가 가진 자산 스코프 정책 하나.
type Policy struct {
	Path   string
	SHA256 string // 파일 내용의 해시
	Policy *scope.AssetPolicy
}

// readFile — 정책 파일을 읽는 자리(시험이 바꿔 끼운다).
var readFile = os.ReadFile

// LoadPolicy — 정책 파일을 **한 번** 읽어, 그 바이트에서 해시와 정책을 함께 만든다. 두 번 읽으면 사이에 파일이 바뀌었을 때
// 재현에 쓴 정책과 흡수 기록의 해시가 어긋난다.
func LoadPolicy(path string) (Policy, error) {
	b, err := readFile(path)
	if err != nil {
		return Policy{}, err
	}
	return ParsePolicy(path, b)
}

// ParsePolicy — 정책 바이트를 상류 적재와 **같은 파서**(scope.LoadAssetPolicy)로 읽는다. 다르게 읽으면 처리 조건이 상류와
// 어긋나 재현이 맞지 않는다. 해시는 같은 바이트의 것이다.
func ParsePolicy(name string, b []byte) (Policy, error) {
	p, err := scope.LoadAssetPolicy(bytes.NewReader(b))
	if err != nil {
		return Policy{}, fmt.Errorf("reading the asset scope %s: %w", name, err)
	}
	return Policy{Path: name, SHA256: fmt.Sprintf("%x", sha256.Sum256(b)), Policy: p}, nil
}

// ErrOrgMismatch — 상류 원장과 머지 저장소가 다른 조직에 묶여 있다. 아무것도 읽거나 쓰지 않았다. 머지 저장소의 행 수준
// 보안은 저장하는 행의 조직만 보므로, 다른 조직의 관측을 이 조직의 기록으로 쓰는 일은 여기서 막아야 한다.
var ErrOrgMismatch = errors.New("the upstream history and the merge store belong to different organizations")

// ErrLedgerChanged — 관측을 읽는 동안 원장이 달라졌다(원천 결과가 사라지거나 수가 맞지 않음). 아무것도 쓰지 않았다.
// 다시 읽는 규칙(설계안 5.6)은 머지 계산 단계에서 붙인다.
var ErrLedgerChanged = errors.New("the upstream history changed while the observation was being read")

// UnretriedNotice — 처리하지 못한 채 흡수한 관측을 지금은 처리할 수 있다. 흡수는 같은 관측을 다시 처리하지 않는다. 재처리가 한다.
const UnretriedNotice = "observation %d was absorbed earlier without being processed, and this version can process it: " +
	"run pqcaton-decide reprocess"

// Outcome — 관측 하나를 흡수한 결과.
type Outcome struct {
	Seq        int64
	Absorbed   bool // 이번에 썼다
	Reproduced bool
	Reason     string
	// Unretried — 이미 처리하지 못한 채 흡수돼 있는데 지금은 처리할 수 있다. 재처리하지 않았다.
	Unretried bool
	// Refilled — 이미 흡수한 관측의 원문을 이력에서 채웠다. Reprocessed — 채운 원문으로 이어서 다시 처리했다.
	Refilled, Reprocessed bool
	// Excluded — 반영 제외가 유효해 건너뛰었다. 흡수한 것도 이미 흡수된 것도 아니다.
	Excluded bool
}

// Notice — 운영자에게 알릴 문장(없으면 빈 값).
func (o Outcome) Notice() string {
	if o.Unretried {
		return fmt.Sprintf(UnretriedNotice, o.Seq)
	}
	return ""
}

// Absorber — 상류 원장의 관측을 머지 저장소로 흡수한다.
type Absorber struct {
	Store  Store
	Ledger Ledger
	// Policies — 쓰지 않는다(이슈 #15). 흡수는 정책과 무관하게 모든 자산을 기록하고, 정책은 머지를 읽을 때 적용한다. 받던 쪽이 그대로
	// 컴파일되도록 남겨 둔다.
	Policies []Policy
	// DeferReprocess — 원문을 채운 관측을 이어서 재처리하지 않고 Outcome.Refilled로만 알린다. 여러 노드를 흡수하는 쪽이 끝에서
	// [Reprocess]를 한 번 불러 커밋을 하나로 만든다.
	DeferReprocess bool
}

// sameOrg — 원장과 저장소의 조직이 같은가. 흡수의 첫 일이다.
func (a *Absorber) sameOrg() error {
	if l, s := a.Ledger.Org(), a.Store.Org(); l != s {
		return fmt.Errorf("%w (history: %s, merge store: %s)", ErrOrgMismatch, l, s)
	}
	return nil
}

// bound — 이력 번호를 기록 번호로 옮긴 원장을 단 사본([bindLedger], 이슈 #9). 복원하지 않은 이력이면 그대로다.
func (a *Absorber) bound(ctx context.Context) (*Absorber, error) {
	rows, err := a.Store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	l, _, err := bindLedger(a.Ledger, rows)
	if err != nil {
		return nil, err
	}
	b := *a
	b.Ledger = l
	return &b, nil
}

// AbsorbNode — 노드의 관측을 seq 차례로 흡수한다. 노드의 기록이 이 이력의 것이 아니면 쓰기 전에 ErrHistoryMismatch로 멈춘다. 반영 제외가 유효한 관측은 건너뛰고 Outcome.Excluded로 알린다.
func (a *Absorber) AbsorbNode(ctx context.Context, node string) ([]Outcome, error) {
	if err := a.sameOrg(); err != nil {
		return nil, err
	}
	a, err := a.bound(ctx)
	if err != nil {
		return nil, err
	}
	if err := CheckHistory(ctx, a.Store, a.Ledger, []string{node}); err != nil {
		return nil, err
	}
	obs, err := a.Ledger.Observations(node)
	if err != nil {
		return nil, queryFailed(err)
	}
	rows, err := a.Store.Rows(ctx)
	if err != nil {
		return nil, err
	}
	var out []Outcome
	for _, o := range obs {
		if excludedSeq(rows, o.Seq) {
			out = append(out, Outcome{Seq: o.Seq, Excluded: true})
			continue
		}
		oc, err := a.absorb(ctx, o.Seq)             // 이력은 위에서 이 노드로 한 번 견줬다
		if errors.Is(err, ErrObservationExcluded) { // 위에서 읽은 뒤에 제외됐다
			out = append(out, Outcome{Seq: o.Seq, Excluded: true})
			continue
		}
		if err != nil {
			return out, err
		}
		out = append(out, oc)
	}
	return out, a.reprocessRefilled(ctx, out)
}

// reprocessRefilled — 이력에서 원문을 채운 관측을 이어서 다시 처리한다(커밋 하나). 원문을 채우는 커밋과 따로이므로, 여기서 멈추면 뒤에
// [Reprocess]가 마저 한다.
func (a *Absorber) reprocessRefilled(ctx context.Context, out []Outcome) error {
	var seqs []int64
	for _, o := range out {
		if o.Refilled {
			seqs = append(seqs, o.Seq)
		}
	}
	if a.DeferReprocess || len(seqs) == 0 {
		return nil
	}
	if _, err := Reprocess(ctx, a.Store, seqs...); err != nil {
		return fmt.Errorf("the originals were filled in from the history, but reprocessing them failed: %w", err)
	}
	rows, err := a.Store.Rows(ctx)
	if err != nil {
		return err
	}
	for i := range out {
		if out[i].Refilled && rows.linked(out[i].Seq) {
			out[i].Reprocessed, out[i].Unretried = true, false
			if out[i].Reason != ReasonLegacy {
				out[i].Reproduced, out[i].Reason = true, ""
			}
		}
	}
	return nil
}

// linked — 관측 seq를 정책 없이 처리한 연결이 있는가.
func (r *Rows) linked(seq int64) bool {
	return slices.ContainsFunc(r.Processed, func(l ProcessedObservation) bool { return l.Seq == seq })
}

// Absorb — 관측 하나를 흡수한다. 이미 흡수돼 있으면 아무것도 쓰지 않는다. 같은 번호의 기록이 다른 관측의 것이면
// ErrHistoryMismatch다(저장소가 노드 잠금 안에서 본다). 반영 제외가 유효하면 ErrObservationExcluded다.
//
// 「이미 흡수됨」을 판단하거나 쓰기 전에 그 관측의 노드로 [CheckHistory]를 부른다. 이력이 기록보다 뒤처졌으면(이슈 #9) 남아 있는
// 관측 하나를 직접 불러도 ErrHistoryMismatch다. 번호 하나만 견주면 되돌린 이력에 남은 관측은 모두 맞아 보인다.
func (a *Absorber) Absorb(ctx context.Context, seq int64) (Outcome, error) {
	if err := a.sameOrg(); err != nil {
		return Outcome{}, err
	}
	a, err := a.bound(ctx)
	if err != nil {
		return Outcome{}, err
	}
	obs, err := a.Ledger.Observation(seq)
	if err != nil {
		return Outcome{}, queryFailed(err)
	}
	if obs == nil {
		return Outcome{}, fmt.Errorf("%w: observation %d is not in the history", ErrLedgerChanged, seq)
	}
	if err := CheckHistory(ctx, a.Store, a.Ledger, []string{obs.NodeID}); err != nil {
		return Outcome{}, err
	}
	oc, err := a.absorb(ctx, seq)
	if err != nil {
		return Outcome{}, err
	}
	out := []Outcome{oc}
	err = a.reprocessRefilled(ctx, out)
	return out[0], err
}

// absorb — [Absorber.Absorb]에서 이력 검사를 뺀 것. 부르는 쪽이 그 노드로 [CheckHistory]를 먼저 불렀어야 한다.
func (a *Absorber) absorb(ctx context.Context, seq int64) (Outcome, error) {
	obs, err := a.Ledger.Observation(seq)
	if err != nil {
		return Outcome{}, queryFailed(err)
	}
	if obs == nil {
		return Outcome{}, fmt.Errorf("%w: observation %d is not in the history", ErrLedgerChanged, seq)
	}
	in, err := a.input(obs)
	if err != nil {
		return Outcome{}, err
	}
	before, err := a.Store.Rows(ctx)
	if err != nil {
		return Outcome{}, err
	}
	wrote, err := a.Store.Absorb(ctx, in)
	if err != nil {
		return Outcome{}, err
	}
	oc := Outcome{Seq: seq, Absorbed: wrote, Reproduced: in.Absorption.Reproduced, Reason: in.Absorption.Reason}
	if !wrote {
		// 이미 흡수됨: 그때의 기록을 돌려준다. 그때 처리하지 못했고 그 뒤 재처리하지도 않았는데 지금은 할 수 있으면 알린다.
		rows, err := a.Store.Rows(ctx)
		if err != nil {
			return Outcome{}, err
		}
		i := slices.IndexFunc(rows.Absorptions, func(x Absorption) bool { return x.Seq == seq })
		if i >= 0 {
			was := rows.Absorptions[i]
			oc.Reproduced, oc.Reason = was.Reproduced, was.Reason
			oc.Unretried = !was.Reproduced && in.Absorption.Reproduced && !rows.linked(seq)
			if !was.Reproduced && was.Reason != ReasonLegacy && rows.linked(seq) {
				oc.Reproduced, oc.Reason = true, "" // 흡수할 때는 처리하지 못했으나 그 뒤 재처리했다
			}
			oc.Refilled = rows.preserves(seq) && !before.preserves(seq)
		}
	}
	return oc, nil
}

// preserves — 관측 seq의 보존 자료가 있는가.
func (r *Rows) preserves(seq int64) bool {
	return slices.ContainsFunc(r.Observations, func(o PreservedObservation) bool { return o.Seq == seq })
}

// input — 원장에서 관측 하나의 행을 만든다. 저장소에는 아직 쓰지 않는다.
func (a *Absorber) input(obs *history.Observation) (*AbsorbInput, error) {
	abs := Absorption{Seq: obs.Seq, NodeID: obs.NodeID, ObservationKey: obs.ObservationKey,
		ProcessingKey: obs.ProcessingKey, Ruleset: obs.RulesetVersion}
	// 출처 없이 적재된 옛 관측: 원천 결과가 원래 없다. 스냅샷 지문만 남기고 「옛 관측」으로 둔다.
	if obs.ObservationKey == "" && obs.Sources == 0 {
		snap, err := a.Ledger.ByID(obs.SnapshotID)
		if err != nil {
			return nil, queryFailed(err)
		}
		abs.Reason = ReasonLegacy
		pres, err := preserve(a.Ledger, obs, nil, snap)
		if err != nil {
			return nil, err
		}
		if snap == nil { // 흡수하기 전에 정리됐다: 보존할 것이 없다
			return &AbsorbInput{Absorption: abs, Preserved: pres}, nil
		}
		abs.SnapshotDigest = history.ContentHashV1(snap)
		eng, err := reconcile.For(a.Store.Org())
		if err != nil {
			return nil, err
		}
		// 스냅샷을 원천 결과 하나처럼 기록한다(LegacyHashRule). 적재할 때 정책이 뺀 자산은 옛 스냅샷에 없고 수만 있다.
		// 이력이 v2를 저장했으면 v2로 식별한다: v1이 같고 v2가 다른 스냅샷의 검출이 한 근거로 접히지 않는다.
		id := LegacySourceOf(abs.SnapshotDigest, pres.Observation.SnapshotDigestV2)
		ds := snapshotDetections(eng, snap, snap.NodeID, id, UnfilteredLegacyKey)
		return &AbsorbInput{Absorption: abs, Sources: []SourceID{id},
			Results:    []ResultRecord{{Source: id, NodeID: obs.NodeID}},
			Processing: []ProcessingRecord{{Source: id, ProcessingKey: UnfilteredLegacyKey, Ruleset: obs.RulesetVersion, Detections: len(ds)}},
			Detections: ds, UnknownExcluded: snap.ExcludedByScope, Preserved: pres}, nil
	}

	ids, recs, full, err := a.sources(obs)
	if err != nil {
		return nil, err
	}
	results := make([]*discoveryv1.CollectionResult, len(full))
	for i, f := range full {
		results[i] = f.Result
	}
	snap, err := a.Ledger.ByID(obs.SnapshotID)
	if err != nil {
		return nil, queryFailed(err)
	}
	pres, err := preserve(a.Ledger, obs, full, snap)
	if err != nil {
		return nil, err
	}
	in := &AbsorbInput{Sources: ids, Results: recs, Preserved: pres}

	if reason := unprocessable(obs); reason != "" {
		abs.Reason = reason
		in.Absorption = abs
		return in, nil
	}
	abs.Reproduced = true
	in.Absorption = abs
	pk := UnfilteredKey(obs.RulesetVersion)
	eng, err := reconcile.For(a.Store.Org())
	if err != nil {
		return nil, err
	}
	for i, res := range results {
		ds, err := detectionsOf(eng, in.Sources[i], pk, res)
		if err != nil {
			return nil, err
		}
		in.Processing = append(in.Processing, ProcessingRecord{Source: in.Sources[i], ProcessingKey: pk,
			Ruleset: obs.RulesetVersion, Detections: len(ds)})
		in.Detections = append(in.Detections, ds...)
	}
	return in, nil
}

// sources — 관측이 담은 원천 결과의 식별 · 기록 · 원문(메타 포함). 하나라도 읽지 못하면 ErrLedgerChanged다.
func (a *Absorber) sources(obs *history.Observation) (ids []SourceID, recs []ResultRecord, results []*history.SourceResult, err error) {
	refs, err := a.Ledger.ObservationSources(obs.Seq)
	if err != nil {
		return nil, nil, nil, queryFailed(err)
	}
	if len(refs) != obs.Sources {
		return nil, nil, nil, fmt.Errorf("%w: observation %d lists %d sources but %d were read", ErrLedgerChanged, obs.Seq, obs.Sources, len(refs))
	}
	for _, ref := range refs {
		full, err := a.Ledger.SourceResult(ref.HashRule, ref.Hash)
		if err != nil {
			return nil, nil, nil, queryFailed(err)
		}
		if full == nil || full.Result == nil {
			return nil, nil, nil, fmt.Errorf("%w: source %s:%s of observation %d is gone", ErrLedgerChanged, ref.HashRule, ref.Hash, obs.Seq)
		}
		id := SourceID{HashRule: ref.HashRule, Hash: ref.Hash}
		// 원장이 말하는 식별과 원문을 그 규칙(v1 · v2)으로 다시 계산한 식별이 같아야 한다(IC-S30이 고정한 계산).
		if got, err := resultid.OfRule(id.HashRule, full.Result); err != nil || got.HashRule != id.HashRule || got.Hash != id.Hash {
			return nil, nil, nil, fmt.Errorf("source %s of observation %d does not hash to its identity", id, obs.Seq)
		}
		rec, err := resultRecord(id, full.Result)
		if err != nil {
			return nil, nil, nil, err
		}
		ids = append(ids, id)
		recs = append(recs, rec)
		results = append(results, full)
	}
	return ids, recs, results, nil
}

// unprocessable — 관측을 처리할 수 없는 까닭. 처리할 수 있으면 빈 값이다. 처리는 규칙 판에만 의존한다(이슈 #15): 이 빌드가 링크한 판과
// 같으면 어느 정책으로 적재한 관측이든 원천 결과를 정책 없이 처리한다.
func unprocessable(obs *history.Observation) string {
	if obs.RulesetVersion != normalize.RulesetVersion {
		return ReasonRulesetDiffers
	}
	return ""
}

// weakKinds — 상류 jvm 수집기가 「약한 키」라 부르는 배포본 키 종류.
var weakKinds = map[string]bool{"jar-name": true, "java-home": true, "exe-path": true}

const jvmCollector = "jvm-collector"

// NodeNames — 결과 봉투가 적은 노드의 다른 이름. fqdn, 짧은 호스트명, machine-id, 수집기가 스스로 붙인 id 차례다. 빈 값,
// 대상 노드 id와 같은 값, 겹친 값은 뺀다. 흡수가 결과 기록에 남기고, 첫 흡수의 대상을 고를 때도 같은 규칙을 쓴다.
func NodeNames(res *discoveryv1.CollectionResult) []string {
	env := res.GetEnvelope()
	id := env.GetTargetNodeId()
	m := env.GetMachine()
	fqdn := strings.TrimSpace(m.GetFqdn())
	short, _, _ := strings.Cut(fqdn, ".")
	var out []string
	for _, n := range []string{fqdn, short, m.GetMachineId(), m.GetSelfAssignedId()} {
		if n = strings.TrimSpace(n); n != "" && n != id && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// resultRecord — 정책과 무관한 결과 기록. 기준 단위는 수집기이고, JVM은 배포본 키까지 든다(설계안 5.2).
func resultRecord(id SourceID, res *discoveryv1.CollectionResult) (ResultRecord, error) {
	env := res.GetEnvelope()
	r := ResultRecord{Source: id, NodeID: env.GetTargetNodeId(), Collector: env.GetCollectorId(), UnitKey: env.GetCollectorId()}
	r.NodeNames = NodeNames(res)
	if t := env.GetCollectedAt(); t != nil {
		r.CollectedAtNs = t.AsTime().UnixNano()
	}
	for _, l := range res.GetCompleteness().GetLayersCovered() {
		r.CoveredLayers = append(r.CoveredLayers, l.String())
	}
	for _, l := range res.GetCompleteness().GetLayersMissing() {
		r.MissingLayers = append(r.MissingLayers, l.String())
	}
	fs, err := normalize.DeriveFindings(res, "", "")
	if err != nil {
		return ResultRecord{}, fmt.Errorf("reading result %s: %w", id, err)
	}
	var units []string
	weak := false
	for _, f := range fs {
		kind := f.GetJca().GetAppKeyKind()
		if kind == "" {
			continue
		}
		units = append(units, kind+"/"+strings.Join(f.GetAppKeys(), ","))
		weak = weak || weakKinds[kind]
	}
	slices.Sort(units)
	units = slices.Compact(units)
	switch {
	case len(units) > 0:
		r.UnitKey = r.Collector + "/" + strings.Join(units, "+")
		r.UnitWeak = weak
	case r.Collector == jvmCollector && len(fs) == 0:
		// 구성 요소가 없는 JVM 결과: attach 실패(GapResult). 배포본은 노트의 문장에만 있고, 노트는 계약이 아니라 읽지 않는다.
		r.IsGap = true
	}
	return r, nil
}

// detectionsOf — 결과 하나를 정책 없이 처리한 검출 기록. **관측 쪽 키**를 쓴다: 자산은 원천 노드의 이름으로,
// 통신은 상류 EdgeIdentity로. 자산마다 정책 판정에 쓸 값(PolicyInput)을 싣는다. pk는 [UnfilteredKey]다.
// 결과마다 따로 정규화해도 묶음 정규화와 키 집합이 같다는 것은 설계안 5.8 검증 3에서 쟀다.
func detectionsOf(eng *reconcile.Engine, id SourceID, pk string, res *discoveryv1.CollectionResult) ([]DetectionRecord, error) {
	node := res.GetEnvelope().GetTargetNodeId()
	snap, err := normalize.Normalize([]*discoveryv1.CollectionResult{res}, "merge:"+id.Hash, node, normalize.RulesetVersion, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("normalizing result %s: %w", id, err)
	}
	return snapshotDetections(eng, snap, node, id, pk), nil
}

// judgedAt — 정책 없이 처리한 검출을 정책 pol로 판정한 꼴로 바꾼다. 처리 키는 상류 처리 조건 pk다. 이력에 적재하지 않은 결과를 보일 때
// 쓴다(기록 저장소에는 쓰지 않는다).
func judgedAt(ds []DetectionRecord, pk string, pol *scope.AssetPolicy) []DetectionRecord {
	out := make([]DetectionRecord, 0, len(ds))
	for _, d := range ds {
		d.ProcessingKey = pk
		if d.PolicyInput != nil {
			d.Managed, d.PolicyInput = d.PolicyInput.Managed(pol), nil
		}
		out = append(out, d)
	}
	return out
}

// snapshotDetections — 정책 없이 정규화한 스냅샷 하나의 자산과 통신을 검출 기록으로 낸다. 흡수(결과 하나의 스냅샷)와 옛 관측(보존한
// 스냅샷, 원천 결과 없음)이 같은 키를 쓰도록 한 자리에 둔다.
func snapshotDetections(eng *reconcile.Engine, snap *history.Snapshot, node string, id SourceID, pk string) []DetectionRecord {
	var out []DetectionRecord
	inputs := map[string]*PolicyInput{}
	for _, f := range snap.Findings {
		inputs[f.GetId()] = policyInputOf(node, f)
	}
	for _, o := range eng.AssetsFromSnapshotAs(snap, node) {
		out = addDetection(out, DetectionRecord{Source: id, ProcessingKey: pk, Kind: ItemAsset, ItemKey: assetKey(o.Key), EvidenceID: o.FindingID,
			NodeID: node, PolicyInput: inputs[o.FindingID], Summary: DetectionSummary{FindingID: o.FindingID, Fingerprint: o.Fingerprint, Path: o.Path,
				Evidence: o.Evidence}})
	}
	for _, e := range snap.Edges {
		s := DetectionSummary{Count: e.GetObservedCount(), Group: e.GetNegotiatedGroup()}
		if t := e.GetFirstSeen(); t != nil {
			s.FirstSeenNs = t.AsTime().UnixNano()
		}
		if t := e.GetLastSeen(); t != nil {
			s.LastSeenNs = t.AsTime().UnixNano()
		}
		out = addDetection(out, DetectionRecord{Source: id, ProcessingKey: pk, Kind: ItemEdge, ItemKey: normalize.EdgeIdentity(e), NodeID: node,
			Managed: true, Summary: s})
	}
	return out
}

// addDetection — 같은 항목의 근거는 버리지 않는다: 같은 libssl이 두 경로에서 검출되면 근거가 여럿이다.
// 같은 근거(항목 · 근거 식별)가 두 번 나올 때만 하나로 둔다.
func addDetection(out []DetectionRecord, d DetectionRecord) []DetectionRecord {
	if slices.ContainsFunc(out, func(x DetectionRecord) bool {
		return x.Kind == d.Kind && x.ItemKey == d.ItemKey && x.EvidenceID == d.EvidenceID
	}) {
		return out
	}
	return append(out, d)
}

// assetKey — 관측 쪽 자산 키(원천 노드 · 런타임 · 구성 요소). 조직은 넣지 않는다 - 표의 org 열이 맡는다.
func assetKey(k reconcile.AssetKey) string {
	return k.NodeID + "\x1f" + k.Runtime + "\x1f" + k.Component
}
