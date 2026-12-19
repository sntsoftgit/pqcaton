// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package resultid_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

func result(addr string) *discoveryv1.CollectionResult {
	return &discoveryv1.CollectionResult{Envelope: &commonv1.Envelope{CollectorId: "network-collector", TargetNodeId: "web-01"},
		ObservedEdges: []*discoveryv1.ObservedEdge{{SrcNodeId: "web-01", DstAddr: addr, Port: 443, ObservedCount: 1}}}
}

// ledger — (규칙, 해시) → 저장된 결과. 저장된 결과는 r을 복제해 두므로 바꿔 끼울 수 있다.
type ledger map[resultid.ID]*discoveryv1.CollectionResult

func (l ledger) lookup(rule, hash string) (*history.SourceResult, error) {
	r, ok := l[resultid.ID{HashRule: rule, Hash: hash}]
	if !ok {
		return nil, nil
	}
	return &history.SourceResult{HashRule: rule, Hash: hash, NodeID: r.GetEnvelope().GetTargetNodeId(), Result: r,
		StoredAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}, nil
}

// IC-MG93 — **원천 결과 식별은 상류 적재와 같은 순서로 고른다(pqcota v0.26.1).** 새 규칙은 v2이고 옛 v1과 값이 다르다. 원장에 행이
// 없으면 v2이고 저장되지 않은 것이다. v2 행이 있으면 그 행, v2 행이 없고 v1 행만 있으면 그 v1 행(옛 판이 저장한 결과)이다. v1 · v2
// 행이 섞인 묶음에서도 결과마다 따로 고른다.
func TestResolvePicksTheStoredRuleLikeUpstream(t *testing.T) {
	a, b := result("10.0.0.1"), result("10.0.0.2")
	if resultid.Of(a).HashRule != history.ResultHashRule || resultid.OfV1(a).HashRule != history.ResultHashRuleV1 {
		t.Fatalf("rules %q · %q, want upstream's %q · %q", resultid.Of(a).HashRule, resultid.OfV1(a).HashRule, history.ResultHashRule, history.ResultHashRuleV1)
	}
	if resultid.Of(a).Hash == resultid.OfV1(a).Hash {
		t.Fatal("the v1 and v2 hashes of one result are equal, want them to differ")
	}
	if _, err := resultid.OfRule("no-such-rule", a); err == nil {
		t.Error("an unknown rule was accepted")
	}

	empty := ledger{}
	if id, stored, err := resultid.Resolve(a, empty.lookup); err != nil || stored || id != resultid.Of(a) {
		t.Errorf("no row: %v %v %v, want the v2 identity, not stored", id, stored, err)
	}
	mixed := ledger{resultid.OfV1(a): proto.Clone(a).(*discoveryv1.CollectionResult), resultid.Of(b): proto.Clone(b).(*discoveryv1.CollectionResult)}
	if id, stored, err := resultid.Resolve(a, mixed.lookup); err != nil || !stored || id != resultid.OfV1(a) {
		t.Errorf("only a v1 row: %v %v %v, want that v1 row", id, stored, err)
	}
	if id, stored, err := resultid.Resolve(b, mixed.lookup); err != nil || !stored || id != resultid.Of(b) {
		t.Errorf("a v2 row: %v %v %v, want that v2 row", id, stored, err)
	}
	both := ledger{resultid.OfV1(a): proto.Clone(a).(*discoveryv1.CollectionResult), resultid.Of(a): proto.Clone(a).(*discoveryv1.CollectionResult)}
	if id, _, err := resultid.Resolve(a, both.lookup); err != nil || id != resultid.Of(a) {
		t.Errorf("v1 and v2 rows: %v %v, want the v2 row first", id, err)
	}
	failing := func(string, string) (*history.SourceResult, error) { return nil, errors.New("down") }
	if _, _, err := resultid.Resolve(a, failing); err == nil {
		t.Error("a failing lookup was taken as no row")
	}
}

// IC-MG94 — **해시가 같아도 저장된 내용이 다르면 같은 결과로 보지 않는다.** 고른 행이 v2이든 v1이든 저장된 결과를 v2 정준형으로
// 받은 결과와 맞대고, 다르면 *ConflictError다(errors.Is로 resultid.ErrConflict · history.ErrSourceConflict). 문구에는 노드와 저장된
// 식별만 있고 결과 본문은 없다. 서명 필드만 다른 것은 같은 결과다.
func TestResolveRefusesADifferentStoredResult(t *testing.T) {
	a, other := result("10.0.0.1"), result("10.0.0.9")
	for name, id := range map[string]resultid.ID{"v2": resultid.Of(a), "v1": resultid.OfV1(a)} {
		l := ledger{id: other}
		_, _, err := resultid.Resolve(a, l.lookup)
		var ce *resultid.ConflictError
		if !errors.As(err, &ce) || !errors.Is(err, resultid.ErrConflict) || !errors.Is(err, history.ErrSourceConflict) {
			t.Fatalf("%s row with other content: %v, want a ConflictError", name, err)
		}
		if ce.Stored != id || ce.NodeID != "web-01" {
			t.Errorf("%s: conflict names %v · %q, want %v · web-01", name, ce.Stored, ce.NodeID, id)
		}
		if msg := err.Error(); len(msg) == 0 || strings.Contains(msg, "10.0.0.") {
			t.Errorf("%s: message %q carries the result body", name, msg)
		}
	}
	signed := proto.Clone(a).(*discoveryv1.CollectionResult)
	signed.GetEnvelope().Signature = "ed25519-c2:pqcaton-test" // 실제 서명이 아니라 시험 문자열이다
	if resultid.Of(signed) != resultid.Of(a) {
		t.Fatal("the signature field changed the identity")
	}
	l := ledger{resultid.Of(a): signed}
	if _, stored, err := resultid.Resolve(a, l.lookup); err != nil || !stored {
		t.Errorf("a stored copy differing only in its signature: %v %v, want the same result", stored, err)
	}
}
