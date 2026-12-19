// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"strings"
	"testing"

	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// IC-MG95 — **처리 조건은 노드마다 고르고, 대표 값은 node 규칙이 없으면 그 전과 같다(pqcota v0.27.0).** node 규칙이 없는 정책은
// 모든 노드가 같은 키이고 대표 값이 그 키 자체다(v0.38.0까지 세션에 적힌 값과 같은 바이트). 단일 키(옛 세션)도 같다. node 규칙이
// 있으면 그 노드만 다른 키를 갖고(상류 ProcessingKey(…, node, …)와 같다), 나머지 노드는 기본 키다. 대표 값은 별도 표지의 해시라
// 어느 노드 키와도 같지 않고, 같은 입력이면 같고, 한 노드의 키가 바뀌면 바뀐다.
func TestKeysPerNodeAndRepresentative(t *testing.T) {
	rs := normalize.RulesetVersion
	none := merge.CurrentKeys(nil)
	if !none.Uniform() || none.Representative() != normalize.ProcessingKey(rs, "", nil) || none.NodeMap() != nil {
		t.Fatalf("no policy: %+v, want one key equal to upstream's", none)
	}
	plain := &kscope.AssetPolicy{Rules: []kscope.AssetRule{{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.*"}}}
	if k := merge.KeysOf(rs, plain); !k.Uniform() || k.Representative() != normalize.ProcessingKey(rs, "web-01", plain) {
		t.Errorf("a policy without node rules: %+v, want one key for every node", k)
	}
	if k := merge.SingleKey("pk-old"); k.Representative() != "pk-old" || k.For("db-01") != "pk-old" {
		t.Errorf("a single key: %+v, want it for every node", k)
	}

	withNode := func(node string) *kscope.AssetPolicy {
		return &kscope.AssetPolicy{Rules: append(append([]kscope.AssetRule{}, plain.Rules...),
			kscope.AssetRule{Runtime: "openssl", Lib: "libcrypto.so.*", Node: node})}
	}
	k := merge.KeysOf(rs, withNode("db-01"))
	if k.Uniform() || len(k.ByNode) != 1 {
		t.Fatalf("a node rule for db-01: %+v, want db-01 alone to differ", k)
	}
	if k.For("db-01") != normalize.ProcessingKey(rs, "db-01", withNode("db-01")) || k.For("web-01") != normalize.ProcessingKey(rs, "web-01", withNode("db-01")) {
		t.Errorf("node keys %q · %q are not upstream's", k.For("db-01"), k.For("web-01"))
	}
	if k.For("db-01") == k.For("web-01") {
		t.Error("db-01 has a node rule, yet its key equals the other nodes'")
	}
	r := k.Representative()
	if !strings.HasPrefix(r, merge.NodeKeysPrefix) || r == k.For("db-01") || r == k.Default {
		t.Errorf("representative %q, want the node-keys form, equal to no node key", r)
	}
	if again := merge.KeysOf(rs, withNode("db-01")).Representative(); again != r {
		t.Errorf("same input, representative %q then %q", r, again)
	}
	if other := merge.KeysOf(rs, withNode("db-02")).Representative(); other == r {
		t.Error("the node rule moved to db-02, yet the representative did not change")
	}
	if m := k.NodeMap(); len(m) != 1 || m["db-01"] != k.For("db-01") {
		t.Errorf("node map %v, want db-01 alone", m)
	}
}

// IC-MG96 — **머지는 원천 결과마다 그 노드의 처리 조건으로 처리 여부를 본다.** web은 기본 키로, db는 node 규칙 때문에 다른 키로
// 처리한 기록이 있다. 노드별 키로 계산하면 두 결과가 모두 처리된 것이고 두 항목이 검출이다. 같은 기록을 기본 키 하나로 계산하면
// db의 결과는 미처리다(다른 노드의 키로 처리 여부를 보지 않는다).
func TestComputeUsesEachNodesKey(t *testing.T) {
	const pkDB = "pk-db"
	var b book
	web := b.result("w", "web", "openssl-collector", day(3))
	b.detect(web, merge.ItemAsset, "web/libssl", "f-web", merge.DetectionSummary{})
	db := merge.SourceID{HashRule: "r", Hash: "d"}
	b.rows.Results = append(b.rows.Results, merge.ResultRecord{Source: db, NodeID: "db", Collector: "openssl-collector", UnitKey: "openssl-collector",
		CollectedAtNs: day(3)})
	b.rows.Processing = append(b.rows.Processing, merge.ProcessingRecord{Source: db, ProcessingKey: pkDB})
	b.rows.Detections = append(b.rows.Detections, merge.DetectionRecord{Source: db, ProcessingKey: pkDB, Kind: merge.ItemAsset,
		ItemKey: "db/libssl", EvidenceID: "f-db", NodeID: "db", Managed: true})

	keys := merge.Keys{Default: pkNow, ByNode: map[string]string{"db": pkDB}}
	m := merge.Compute(&b.rows, keys)
	if m.ProcessingKey != keys.Representative() || len(m.Unprocessed) != 0 {
		t.Fatalf("per-node keys: processing key %q · unprocessed %+v, want the representative and nothing unprocessed", m.ProcessingKey, m.Unprocessed)
	}
	for _, key := range []string{"web/libssl", "db/libssl"} {
		if it := item(t, m, key); it.State != merge.StateDetected {
			t.Errorf("%s: %+v, want detected", key, it)
		}
	}
	one := merge.Compute(&b.rows, merge.SingleKey(pkNow))
	if len(one.Unprocessed) != 1 || one.Unprocessed[0].Source != db {
		t.Errorf("one key for every node: unprocessed %+v, want db's result alone", one.Unprocessed)
	}
}
