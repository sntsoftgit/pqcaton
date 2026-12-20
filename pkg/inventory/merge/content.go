// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
)

// 내용으로 스냅샷 찾기(v0.41.0, 상류 v0.29.0 반영 설계안 결정 2). 상류는 v0.29.0부터 v2 지문으로 스냅샷을 접는다. v1은 새 JCA 칸과
// 구분자가 든 값을 가르지 못해, v1이 같고 내용이 다른 스냅샷이 생긴다. 그래서 「이 내용의 스냅샷이 이력에 있는가」는 v2로 본다.
//
// v2에는 두 가지가 있다. **내용으로 계산한 v2**(history.ContentHashV2)와 **이력이 저장한 v2**다. 상류 v0.29.0 전에 쓴 스냅샷에는
// 저장된 v2가 없다. 계산한 v2를 저장된 v2처럼 써서 찾으면 옛 스냅샷을 놓친다. 그래서 저장된 v2로 먼저 찾고, 없으면 v1이 같은 후보
// 전부의 내용으로 v2를 계산해 정확히 하나를 고른다. v1 하나만으로 「같다」고 하지 않는다.

// ContentLookup — v1 · v2 지문으로 스냅샷을 찾는 상류 조회. 상류 메모리 · Postgres 저장소가 다 맞는다.
type ContentLookup interface {
	ByContentHashV1(node, ruleset, digest string) (*history.Snapshot, error)
	history.SnapshotLookupV2
}

// FindByContent — 노드 · 규칙 판에서 내용이 v1 · v2(계산한 값)와 같은 스냅샷. 없거나 v1 후보 가운데 같은 것이 둘 이상이면 nil이다.
// v2가 비면 v1로만 찾는다(v2를 모르는 옛 호출).
func FindByContent(l ContentLookup, node, ruleset, v1, v2 string) (*history.Snapshot, error) {
	if v2 == "" {
		return l.ByContentHashV1(node, ruleset, v1)
	}
	snap, err := l.ByContentHashV2(node, ruleset, v2)
	if err != nil || snap != nil {
		return snap, err
	}
	cands, err := l.SnapshotsByContentHashV1(node, ruleset, v1)
	if err != nil {
		return nil, err
	}
	var got *history.Snapshot
	for _, c := range cands {
		if history.ContentHashV2(c) != v2 {
			continue
		}
		if got != nil {
			return nil, nil // 같은 내용이 둘: 고르지 않는다
		}
		got = c
	}
	return got, nil
}

// SameContent — 스냅샷 s의 내용이 v1 · v2(계산한 값)와 같은가. v2가 비면 v1만 본다.
func SameContent(s *history.Snapshot, v1, v2 string) bool {
	return s != nil && history.ContentHashV1(s) == v1 && (v2 == "" || history.ContentHashV2(s) == v2)
}
