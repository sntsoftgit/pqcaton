// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package upstream — pqcota 이력 대조. 새 정책으로 재적재한 pqcota 결과가 실제로 준비됐는지 pqcota 이력과 견준다.
//
// 정책 활성화 · 기준선 채택은 이 대조를 **반드시** 거친다. pqcaton은 pqcota가 연결되어 동작하는 환경에서만 실행하며, 운영자
// 진술은 이 대조를 대신하지 못한다. 이 리포가 그 정책으로 결과를 대조해 얻은 노드별 v1 지문(history.ContentHashV1)이 pqcota
// 이력에 **하나도 빠짐없이** 있어야 한다. 결과 폴더의 원천 노드는 관리 자산이 0개여도 모두 대상이다. 지문이 같다는 것은
// pqcota가 같은 결과를 같은 규칙 · 같은 정책으로 적재했다는 뜻이다.
//
// 조회는 조직(이력 핸들)과 노드로 좁힌다. 그리고 **그 노드의 최신 스냅샷이 그 지문이어야** 한다. 과거 실행에 같은 지문이
// 있었다는 것만으로는 지금 pqcota가 이 정책으로 적재돼 있다는 뜻이 아니다(그 뒤 다른 정책으로 다시 적재했을 수 있다).
// 대조는 확인 시점의 일치만 말한다(reconcile.go의 한계).
package upstream

import (
	"errors"
	"sort"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
)

// Ref — 상류 이력에서 찾아야 할 스냅샷 하나. 계획의 근거가 상류에서 찾히는 키와 같다. DigestV2는 같은 내용으로 계산한 v2
// 지문이다(v0.41.0): v1이 같고 JCA 칸만 다른 스냅샷을 가른다. 비면 v1로만 본다.
type Ref struct{ Node, Ruleset, Digest, DigestV2 string }

// Lookup — 상류 이력. history.PgStore와 history.MemStore가 이것을 만족한다.
type Lookup interface {
	merge.ContentLookup
	Latest(node string) (*history.Snapshot, error)
}

// ErrNothingToVerify — 대조 결과에 근거가 하나도 없다. 증명할 것이 없으면 증명된 것이 아니다.
var ErrNothingToVerify = errors.New("pqcota history: the results carry no evidence to reconcile")

// ErrMissing — pqcota 이력에 없는 스냅샷이 있거나, 있어도 그 노드의 최신 스냅샷이 아니다. 확인 시점에 pqcota가 이 정책으로
// 적재돼 있지 않았다.
var ErrMissing = errors.New("pqcota history: snapshots are missing, or are not the latest for their node")

// Refs — 대조 결과가 기대하는 상류 스냅샷들. **결과 폴더에 있는 모든 원천 노드**의 스냅샷(report.Result.Snapshots)이고,
// 관리 자산이 0개인 노드도 든다. 정책이 노드의 자산을 모두 빼면 그 노드의 스냅샷은 비지만(제외 건수만 남는다) 상류는 그것도
// 적재하므로 지문을 견줄 수 있다. 상류가 그 스냅샷을 갖고 있지 않으면 확인은 실패한다. 자산 근거가 가리키는 스냅샷도
// 더한다(같은 것이라 겹치지 않는다). 겹치지 않게 정렬해 돌려준다.
func Refs(r *report.Result) []Ref {
	seen := map[Ref]bool{}
	var out []Ref
	add := func(ref Ref) {
		if ref.Digest == "" || seen[ref] {
			return
		}
		seen[ref] = true
		out = append(out, ref)
	}
	for _, s := range r.Snapshots {
		add(Ref{Node: s.SourceNodeID, Ruleset: s.RulesetVersion, Digest: s.Digest, DigestV2: s.DigestV2})
	}
	for _, a := range r.Assets {
		for _, s := range a.Sources {
			add(Ref{Node: s.Snapshot.SourceNodeID, Ruleset: s.Snapshot.RulesetVersion, Digest: s.Snapshot.Digest, DigestV2: s.Snapshot.DigestV2})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Node != out[j].Node {
			return out[i].Node < out[j].Node
		}
		return out[i].Digest < out[j].Digest
	})
	return out
}

// Verify — refs가 모두 상류 이력에 있는가. 없으면 ErrNothingToVerify, 빠진 것이 있으면 그것들과 *MissingError다(ErrMissing을
// 감싸고, 「있지만 최신이 아님」이 하나라도 있으면 ErrRevert도 감싼다). 조회 오류는 그대로 돌려준다. 제한 시간과 오류 분류는 [Reconcile]이 한다.
func Verify(l Lookup, refs []Ref) ([]Ref, error) {
	if len(refs) == 0 {
		return nil, ErrNothingToVerify
	}
	return verify(l, refs, nil) // 결과 폴더가 없으니 되돌림은 판별하지 않는다
}
