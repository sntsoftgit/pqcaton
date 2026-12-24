// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package scope

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
)

// Session — 스코프 변경을 사람이 승인하는 파일.
//
// 명령과 화면이 같은 파일을 읽고 쓰므로 형식이 한 곳에 있어야 한다. 확정 관문도 여기
// 하나다 — 관문이 둘이면 언젠가 한쪽만 고쳐지고, 그날 화면으로는 확정되는데 명령으로는 안 되는
// 정책이 생긴다.
type Session struct {
	Note string `json:"_how_to_read"`
	Org  string `json:"org"`
	// SessionID — 이 세션의 동일성. **열 때 만들고, 다시 세워도 그대로다**([Reopen]). 확정은 이
	// 값으로 한 번만 일어난다(영수증). 옛 빌드가 쓴 파일에는 없다.
	SessionID string `json:"session_id,omitempty"`
	// RuleIDFormat — 변경의 ID를 만든 규칙([RuleID])의 판. 지금은 [RuleIDFormat]이고, v0.44.0까지의 세션에는 없다.
	RuleIDFormat int    `json:"rule_id_format,omitempty"`
	Reviewer     string `json:"reviewer"`
	Signature    string `json:"signature"`
	// LayerDecisions — 계층 하나에 결론 하나가 기본이다(§3.4). 규칙 한 줄씩 승인하는 리뷰는
	// 수천 대에서 끝나지 않는다. 개별 규칙의 conclusion은 예외를 위한 자리다.
	LayerDecisions map[string]string `json:"layer_decisions"`
	Changes        []ChangeItem      `json:"changes"`
	// Merged — 확정되면 그대로 CSV로 나갈 정책 전문. **바뀐 것만 리뷰하되 나가는 것은
	// 전문이다** — pqcota의 집행기는 정책 전체를 받는다.
	Merged []Rule `json:"policy_on_finalize"`
}

// RuleIDFormat — 규칙 동일성의 판. 1(세션에 적히지 않는다)은 칸을 늘 `/`로 이어 다른 규칙과 겹칠 수 있었다.
const RuleIDFormat = 2

// ErrRuleIdentity — v0.44.0까지의 판이 연 세션이라, 무엇이 바뀌었는지 세션으로는 가릴 수 없다. 다시 열어야 한다.
var ErrRuleIdentity = errors.New("this session was opened by v0.44.0 or earlier, and its rule identities cannot tell apart rules that differ only in " +
	"where a cell ends, so a change may be missing from it or belong to another rule; nothing was finalized. " +
	"Open the same layers again with this release and record the conclusions there")

// unclearRule — 옛 판이 연 세션에서 다른 규칙과 겹칠 수 있는 동일성 하나. 없으면 빈 값이다.
//
// **변경 목록만 보아서는 안 된다.** 옛 판은 서로 바뀐 두 규칙을 변경으로 올리지 못했으므로, 확정될 정책의 규칙도 본다. 거둔 규칙은 정책에
// 없으므로 변경 목록도 본다. 지금 판이 연 세션은 볼 것이 없다.
func (s Session) unclearRule() string {
	if s.RuleIDFormat >= RuleIDFormat {
		return ""
	}
	for _, c := range s.Changes {
		if mayHideAnotherRule(c.ID) {
			return c.ID
		}
	}
	for _, r := range s.Policy().Rules {
		id := RuleID(r)
		if old := ambiguousRuleID(id); old != "" {
			id = old
		}
		if mayHideAnotherRule(id) {
			return id
		}
	}
	return ""
}

// checkRuleIdentity — 규칙을 가릴 수 없는 세션이면 [ErrRuleIdentity].
func (s Session) checkRuleIdentity() error {
	if id := s.unclearRule(); id != "" {
		return fmt.Errorf("%w (%s)", ErrRuleIdentity, id)
	}
	return nil
}

// ChangeItem — 사람이 판정하는 변경 하나.
type ChangeItem struct {
	ID    string `json:"id"`
	Layer string `json:"layer"`
	// Kind — [KindAdded] | [KindRemoved].
	//
	// **값은 코드다.** 화면이 두 언어라 여기에 사람이 읽는 말을 담으면, 파일에 담긴
	// 말과 화면에 뜨는 말이 어긋난다 — 그리고 그 파일은 다른 언어로 연 화면에서 읽힌다.
	Kind string `json:"change"`
	Rule string `json:"rule"`
	Note string `json:"note,omitempty"`
	// Audited — 결론 없이 확정할 수 없다. exclude 추가가 그것이다.
	Audited bool `json:"reason_required"`

	// ── 사람이 채우는 자리 ──
	Conclusion string `json:"conclusion"`
}

// Rule — 확정될 정책의 한 줄. 상류 형식 그대로다.
type Rule struct {
	Action  string `json:"action"`
	Runtime string `json:"runtime,omitempty"`
	Lib     string `json:"lib,omitempty"`
	AppKey  string `json:"app_key,omitempty"`
	Note    string `json:"note,omitempty"`
	// Node — 이 규칙이 걸리는 노드 ID(pqcota v0.27.0의 node 칸). 비면 모든 노드다. `*`는 실제 노드 ID `*`다.
	Node string `json:"node,omitempty"`
}

// 변경의 종류. 화면이 이 값을 보고 그 언어의 말을 고른다.
const (
	KindAdded   = "added"
	KindRemoved = "removed"
)

// SessionNote — 세션 파일 첫 줄에 적히는 사용법.
const SessionNote = "Write one conclusion per layer under layer_decisions and every rule in " +
	"that layer is judged at once (recommended). Use a change's own conclusion only for " +
	"exceptions. Fill in reviewer and signature (both are required; blank or spaces only is empty), then feed this to `pqcaton-scope close`. " +
	"A change marked reason_required is not finalized without a conclusion."

// NewSession — 계층을 겹치고 지금 정책과 견줘 리뷰 세션을 만든다.
func NewSession(layers []Layer, base *kscope.AssetPolicy, orgName string) Session {
	merged := Merge(layers...)
	sf := Session{Note: SessionNote, Org: orgName, SessionID: decision.NewSessionID(), RuleIDFormat: RuleIDFormat, LayerDecisions: map[string]string{}}
	for _, c := range Diff(base, layers) {
		kind := KindAdded
		if !c.Added {
			kind = KindRemoved
		}
		sf.Changes = append(sf.Changes, ChangeItem{
			ID: RuleID(c.Rule), Layer: c.Layer, Kind: kind,
			Rule: RuleID(c.Rule), Note: c.Rule.Note, Audited: c.Audited,
		})
		if _, ok := sf.LayerDecisions[c.Layer]; !ok {
			sf.LayerDecisions[c.Layer] = "" // 사람이 채울 자리를 미리 연다
		}
	}
	for _, r := range merged.Rules {
		act := "include"
		if r.Exclude {
			act = "exclude"
		}
		sf.Merged = append(sf.Merged, Rule{Action: act, Runtime: r.Runtime,
			Lib: r.Lib, AppKey: r.AppKey, Note: r.Note, Node: r.Node})
	}
	return sf
}

// LoadSession — 세션 파일을 읽는다.
func LoadSession(path string) (Session, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Session{}, err
	}
	return DecodeSession(raw)
}

// DecodeSession — 세션 파일의 바이트를 읽는다. LoadSession이 읽는 것과 같다.
func DecodeSession(raw []byte) (Session, error) {
	var sf Session
	if err := json.Unmarshal(raw, &sf); err != nil {
		return sf, fmt.Errorf("session file: %w", err)
	}
	return sf, nil
}

// SaveSession — 세션 파일을 쓴다. 화면이 판정을 채워 넣는 자리다.
func SaveSession(path string, sf Session) error {
	raw, err := EncodeSession(sf)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// EncodeSession — 세션 파일의 바이트. SaveSession이 쓰는 것과 같다.
func EncodeSession(sf Session) ([]byte, error) {
	raw, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// AuditedCount — 근거 없이 확정할 수 없는 변경 수.
func (s Session) AuditedCount() int {
	n := 0
	for _, c := range s.Changes {
		if c.Audited {
			n++
		}
	}
	return n
}

// Policy — 확정될 정책을 상류 타입으로.
func (s Session) Policy() *kscope.AssetPolicy {
	p := &kscope.AssetPolicy{}
	for _, r := range s.Merged {
		p.Rules = append(p.Rules, kscope.AssetRule{
			Exclude: r.Action == "exclude", Runtime: r.Runtime,
			Lib: r.Lib, AppKey: r.AppKey, Note: r.Note, Node: r.Node,
		})
	}
	return p
}

// FinalizeResult — 확정이 통과한 결과.
type FinalizeResult struct {
	// Batched — 계층별 일괄 판정 건수.
	Batched map[string]int
	// Decided — 실제로 판정된 변경의 결론.
	Decided map[string]string
	Policy  *kscope.AssetPolicy
}

// Finalize — **관문이다.** 근거 필수인 변경에 결론이 없거나 서명이 없으면 정책이 나가지 않는다.
//
// 명령과 화면이 이 함수 하나를 쓴다.
func Finalize(sf Session, orgName string) (*FinalizeResult, error) {
	return finalize(sf, orgName, true)
}

// finalize — strict가 거짓이면 지문용 관문([decision.Session.FinalizeForDigest])을 지난다.
func finalize(sf Session, orgName string, strict bool) (*FinalizeResult, error) {
	// **세션에 적힌 조직과 지금 준 조직이 다르면 중단한다.** 남의 조직 정책을 확정하는 것은
	// 사고다 — 대조 엔진·판정 원장과 같은 규칙이다.
	if sf.Org != "" && orgName != "" && sf.Org != orgName {
		return nil, fmt.Errorf("the session belongs to organization %q but finalization was asked for %q", sf.Org, orgName)
	}
	// 지문은 이미 확정한 세션을 알아보는 데 쓰므로 막지 않는다. 새로 확정하는 것만 막는다.
	if strict {
		if err := sf.checkRuleIdentity(); err != nil {
			return nil, err
		}
	}
	items := make([]decision.Item, 0, len(sf.Changes))
	for _, c := range sf.Changes {
		items = append(items, decision.Item{ID: c.ID, Policy: c.Layer, Mandatory: c.Audited})
	}
	s := decision.NewSession("scope://"+orgName, items)
	if err := s.StartReview(); err != nil {
		return nil, err
	}
	batched := map[string]int{}
	// **계층이 먼저다**(§3.4). 개별 결론은 그 뒤에 얹혀 예외를 만든다.
	for layer, c := range sf.LayerDecisions {
		if strings.TrimSpace(c) != "" {
			if n := s.DecidePolicy(layer, c); n > 0 {
				batched[layer] = n
			}
		}
	}
	for _, c := range sf.Changes {
		if strings.TrimSpace(c.Conclusion) != "" {
			s.Decide(c.ID, c.Conclusion)
		}
	}
	if sf.Reviewer != "" || sf.Signature != "" {
		s.Sign(sf.Reviewer, sf.Signature)
	}
	gate := s.Finalize
	if !strict {
		gate = s.FinalizeForDigest
	}
	if err := gate(); err != nil {
		return nil, &decision.NotFinalized{Err: err, Missing: Pending(sf)}
	}
	decided := map[string]string{}
	for _, it := range s.Items {
		if it.Decided {
			decided[it.ID] = it.Conclusion
		}
	}
	return &FinalizeResult{Batched: batched, Decided: decided, Policy: sf.Policy()}, nil
}

// Pending — 무엇이 남았는지. 모르면 사람은 파일도 화면도 고칠 수 없다.
func Pending(sf Session) []decision.Missing {
	out := decision.Approval(sf.Reviewer, sf.Signature)
	for _, c := range sf.Changes {
		if c.Audited && strings.TrimSpace(c.Conclusion) == "" &&
			strings.TrimSpace(sf.LayerDecisions[c.Layer]) == "" {
			out = append(out, decision.Missing{
				Code: decision.MissingConclusion, Subject: c.ID, Detail: "layer " + c.Layer,
			})
		}
	}
	return out
}

// SaveJudgments — 확정된 변경을 원장에 남긴다. **관문을 지난 뒤에만** 남긴다.
func SaveJudgments(path, orgName string, sf Session, decided map[string]string) (int, error) {
	// 확정([Finalize])을 거치지 않고 부를 수 있으므로 여기서도 막는다. 원장을 열기 전이라 파일도 생기지 않는다.
	if err := sf.checkRuleIdentity(); err != nil {
		return 0, err
	}
	store, err := decision.NewFileJudgmentStore(org.ID(orgName), path)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, j := range ledgerRows(sf, decided, time.Now().Unix()) {
		if err := store.Save(j); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ledgerRows — 확정이 원장에 남길 행. now만 다르면 같은 행이 나온다.
//
// **변경의 종류를 행에 적는다.** 규칙의 추가와 철회는 대상 키([RuleID])가 같아, 종류가 없으면 철회 승인이 제외 승인으로 읽힌다.
// **철회는 결론이 없어도 남긴다.** 철회에는 결론을 요구하지 않으므로, 결론이 있는 것만 남기면 원장에는 앞의 승인만 남아 그것이
// 아직 유효한 것으로 읽힌다. 종류를 모르는 변경(옛 세션 파일)은 종류를 비운다. 지어내지 않는다.
func ledgerRows(sf Session, decided map[string]string, now int64) []*decision.Judgment {
	var out []*decision.Judgment
	for _, c := range sf.Changes {
		concl, ok := decided[c.ID]
		if !ok && c.Kind != KindRemoved {
			continue
		}
		j := judgmentOf(sf, c, concl, now)
		switch c.Kind {
		case KindAdded:
			j.RecordKind = decision.RecordScopeAdded
		case KindRemoved:
			j.RecordKind = decision.RecordScopeRemoved
		}
		out = append(out, j)
	}
	return out
}

// digestRows — 확정 내용의 지문([PayloadSHA256])에 넣는 행. **v0.44.0까지 원장에 쓰던 꼴 그대로다.** 원장의 꼴을 따라 바꾸면 앞 판이
// 이미 확정한 세션의 지문이 달라져, 다시 확정할 때 「이미 확정함」 대신 다른 내용이라고 거절한다. 원장에 더 적는 것(종류 · 결론 없는
// 철회)은 지문에 함께 드는 세션 원문에서 나오므로 놓치는 것이 없다.
func digestRows(sf Session, decided map[string]string, now int64) []*decision.Judgment {
	var out []*decision.Judgment
	for _, c := range sf.Changes {
		concl, ok := decided[c.ID]
		if !ok {
			continue
		}
		out = append(out, judgmentOf(sf, c, concl, now))
	}
	return out
}

func judgmentOf(sf Session, c ChangeItem, concl string, now int64) *decision.Judgment {
	return &decision.Judgment{
		ID: fmt.Sprintf("%s@%d", c.ID, now), Subject: c.ID, Conclusion: concl,
		Reviewer: sf.Reviewer, Signature: sf.Signature,
		// 근거는 규칙 그 자체다 — 규칙이 달라지면 대상 id가 달라지므로 새 판정이 된다.
		BasisHash: decision.HashBasis(c.ID), DecidedAt: now,
	}
}

// LoadPolicyFile — 정책 CSV를 읽는다. 형식과 판정은 상류 것을 그대로 쓴다.
func LoadPolicyFile(path string) (*kscope.AssetPolicy, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	p, err := kscope.LoadAssetPolicy(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return p, nil
}
