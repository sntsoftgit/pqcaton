// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"slices"
	"strconv"
	"strings"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
)

// 처리와 정책 적용을 나눈다(이슈 #15). 원천 결과의 처리는 규칙 판에만 의존하고 모든 자산을 검출 기록으로 남긴다. 관리 · 제외는 머지를
// 읽을 때 그때의 정책으로 정한다. 판정은 상류 scope.AssetPolicy.Managed를 부른다. 규칙을 여기서 다시 해석하지 않는다.

// UnfilteredPrefix — 정책을 적용하지 않은 처리의 처리 키 앞머리. 상류 처리 조건(16진수 64자)과 겹치지 않는다. 이 키의 자산 검출
// 기록에는 판정에 쓸 값([PolicyInput])이 반드시 있다.
const UnfilteredPrefix = "pqcaton-unfiltered/v1|"

// UnfilteredLegacyKey — 옛 관측의 스냅샷을 판정 값과 함께 기록한 처리 키. 옛 관측은 규칙 판을 재현하지 않으므로 규칙 판이 들지 않는다.
const UnfilteredLegacyKey = UnfilteredPrefix + LegacyProcessingKey

// UnfilteredKey — 규칙 판 ruleset으로 정책 없이 처리한 기록의 처리 키. 정책이 없으므로 노드와 무관하다.
func UnfilteredKey(ruleset string) string {
	return UnfilteredPrefix + normalize.ProcessingKey(ruleset, "", nil)
}

// IsUnfilteredKey — 정책을 적용하지 않은 처리의 처리 키인가.
func IsUnfilteredKey(pk string) bool { return strings.HasPrefix(pk, UnfilteredPrefix) }

// PolicyInput — 자산 검출 하나를 정책으로 판정하는 데 상류 AssetPolicy.Managed가 쓰는 값 전부. 줄이거나 합치지 않는다. 상류가 쓰는
// 값을 늘리면 시험이 실패한다(IC-MG147).
type PolicyInput struct {
	NodeID  string   `json:"node"`    // 원천 노드 ID(결과의 target_node_id)
	Runtime string   `json:"runtime"` // CryptoRuntime 열거 값의 이름
	AppKeys []string `json:"app_keys,omitempty"`
	// OpenSSL · JCA — finding이 그 칸을 가졌을 때만 있다. 상류가 자산 이름을 고르는 차례가 칸이 있는지로 갈린다.
	OpenSSL *OpenSSLInput `json:"openssl,omitempty"`
	JCA     *JCAInput     `json:"jca,omitempty"`
}

// OpenSSLInput — OpenSSL 자산의 이름.
type OpenSSLInput struct {
	Lib string `json:"lib"`
}

// JCAInput — JCA 자산의 provider 목록 전체(순서 그대로).
type JCAInput struct {
	ProviderSet []string `json:"provider_set,omitempty"`
}

// policyInputOf — 노드 node의 finding에서 판정 값을 만든다.
func policyInputOf(node string, f *discoveryv1.Finding) *PolicyInput {
	p := &PolicyInput{NodeID: node, Runtime: f.GetCryptoRuntime().String(), AppKeys: emptyNil(slices.Clone(f.GetAppKeys()))}
	if o := f.GetOpenssl(); o != nil {
		p.OpenSSL = &OpenSSLInput{Lib: o.GetLib()}
	}
	if j := f.GetJca(); j != nil {
		p.JCA = &JCAInput{ProviderSet: emptyNil(slices.Clone(j.GetProviderSet()))}
	}
	return p
}

// finding — 판정 값으로 되만든 finding. 판정에 쓰지 않는 칸은 비어 있다.
func (p *PolicyInput) finding() *discoveryv1.Finding {
	f := &discoveryv1.Finding{AppKeys: p.AppKeys}
	if n, ok := commonv1.CryptoRuntime_value[p.Runtime]; ok {
		f.CryptoRuntime = commonv1.CryptoRuntime(n)
	} else if n, err := strconv.ParseInt(p.Runtime, 10, 32); err == nil { // 계약에 없는 값은 이름이 숫자다
		f.CryptoRuntime = commonv1.CryptoRuntime(n)
	}
	switch {
	case p.OpenSSL != nil:
		f.RuntimeAxes = &discoveryv1.Finding_Openssl{Openssl: &discoveryv1.OpensslAxes{Lib: p.OpenSSL.Lib}}
	case p.JCA != nil:
		f.RuntimeAxes = &discoveryv1.Finding_Jca{Jca: &discoveryv1.JcaAxes{ProviderSet: p.JCA.ProviderSet}}
	}
	return f
}

// Managed — 정책 pol(nil이면 정책 없음)에서 관리 대상인가. 상류 판정을 그대로 부른다.
func (p *PolicyInput) Managed(pol *scope.AssetPolicy) bool { return pol.Managed(p.NodeID, p.finding()) }

func (p *PolicyInput) clone() *PolicyInput {
	if p == nil {
		return nil
	}
	c := *p
	c.AppKeys = emptyNil(slices.Clone(p.AppKeys))
	if p.OpenSSL != nil {
		o := *p.OpenSSL
		c.OpenSSL = &o
	}
	if p.JCA != nil {
		c.JCA = &JCAInput{ProviderSet: emptyNil(slices.Clone(p.JCA.ProviderSet))}
	}
	return &c
}

// Management — 근거나 항목의 관리 여부. 읽을 때 정책으로 정한다.
type Management string

const (
	ManagementManaged  Management = "managed"
	ManagementExcluded Management = "excluded" // 정책이 뺐다. 「없음」이 아니다
	// ManagementUnknown — 확인할 수 없음. 원문이 없는 옛 기록이라 판정 값이 없고, 기록된 판정은 지금과 다른 정책의 것이다.
	ManagementUnknown Management = "unknown"
)

// reading — 원천 결과마다 어느 처리 기록을 읽고, 그 검출의 관리 여부를 어떻게 정하는가.
//
// 읽는 기록은 원천 결과마다 하나다. 정책 없이 처리한 기록이 있으면 그것이고, 없으면 옛 기록이다. 옛 기록은 지금 정책의 처리 조건과 같은
// 것을 먼저 고르고, 없으면 규칙 판이 같은 것을 고른다(어느 조건으로 처리했든 제외한 자산까지 든 같은 집합이다).
//
// 옛 기록의 관리 여부(판정 값이 없다)는 다음 차례로 정한다.
//
//  1. 지금 정책으로 계산한 그 노드의 처리 조건과 같으면 기록된 값이다.
//  2. 지금 정책에 그 노드에 적용되는 규칙이 없으면 관리 대상이다. 규칙이 없으면 상류 판정은 입력과 무관하게 참이다.
//  3. 그 밖에는 「확인할 수 없음」이다. 짐작하지 않는다.
type reading struct {
	keys Keys
	none string // 적용되는 규칙이 없는 노드의 처리 조건
	node map[SourceID]string
	use  map[SourceID]string
}

func (r *Rows) reading(keys Keys) *reading {
	rd := &reading{keys: keys, none: normalize.ProcessingKey(keys.Ruleset(), "", nil), node: map[SourceID]string{}, use: map[SourceID]string{}}
	for _, res := range r.Results {
		rd.node[res.Source] = res.NodeID
	}
	unfiltered := UnfilteredKey(keys.Ruleset())
	rank := map[SourceID]int{}
	for _, p := range r.Processing {
		n := 0
		switch {
		case p.ProcessingKey == unfiltered || p.ProcessingKey == UnfilteredLegacyKey:
			n = 3
		case p.ProcessingKey == keys.For(rd.node[p.Source]) || p.ProcessingKey == LegacyProcessingKey:
			n = 2
		case !IsUnfilteredKey(p.ProcessingKey) && p.Ruleset == keys.Ruleset():
			n = 1
		default:
			continue
		}
		if was := rank[p.Source]; n > was || (n == was && p.ProcessingKey < rd.use[p.Source]) {
			rank[p.Source], rd.use[p.Source] = n, p.ProcessingKey
		}
	}
	return rd
}

// processed — 원천 결과를 지금 규칙 판으로 처리한 기록이 있는가. 관리 여부를 확인할 수 없는 옛 기록도 처리한 것이다.
func (rd *reading) processed(s SourceID) bool { _, ok := rd.use[s]; return ok }

// uses — 이 머지가 읽는 검출인가.
func (rd *reading) uses(d DetectionRecord) bool { return rd.use[d.Source] == d.ProcessingKey }

// management — 검출 하나의 관리 여부. 통신은 정책의 대상이 아니므로 언제나 관리다.
func (rd *reading) management(d DetectionRecord) Management {
	of := func(managed bool) Management {
		if managed {
			return ManagementManaged
		}
		return ManagementExcluded
	}
	if d.Kind != ItemAsset {
		return ManagementManaged
	}
	if d.PolicyInput != nil {
		if !rd.keys.known {
			return ManagementUnknown
		}
		return of(d.PolicyInput.Managed(rd.keys.policy))
	}
	node, ok := rd.node[d.Source]
	if !ok {
		node = d.NodeID
	}
	switch rd.keys.For(node) {
	case d.ProcessingKey:
		return of(d.Managed)
	case rd.none:
		return ManagementManaged
	}
	return ManagementUnknown
}

// stateOf — 원천 결과의 처리 상태와, 처리하지 못했으면 그 흡수들이 남긴 이유. 이유는 지금 규칙 판의 흡수만 든다.
func (rd *reading) stateOf(r *Rows, src SourceID) (ProcessingState, []string) {
	if rd.processed(src) {
		return Processed, nil
	}
	seqs := map[int64]bool{}
	for _, a := range r.AbsorbedSources {
		if a.Source == src {
			seqs[a.Seq] = true
		}
	}
	state := NotAbsorbed
	var reasons []string
	for _, a := range r.Absorptions {
		if seqs[a.Seq] && !a.Reproduced && a.Ruleset == rd.keys.Ruleset() {
			state = Unreproduced
			reasons = append(reasons, a.Reason)
		}
	}
	return state, reasons
}
