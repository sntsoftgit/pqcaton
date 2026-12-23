// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// IC-MG101 — **노드별 정책(pqcota v0.27.0의 node 칸)이 보고서 → 세션 → 확정 검사 · 반영 제외까지 이어진다.** node:ab12에만
// 걸리는 규칙이 든 정책으로 적재 · 흡수하면, 관측은 그 노드의 처리 조건으로 재현되어 미처리가 없다. 세션의 머지 기록은 대표 처리
// 조건(노드별 표지)과 노드별 키(node:ab12)를 들고, 파일로 쓰고 읽어도 같으며, 확정 검사를 지난다. 규칙을 다른 노드로 옮긴 정책을
// 활성화하면 확정 검사가 ErrScopePolicy다. 그 정책으로 다시 적재 · 흡수해 세션을 열면 새 대표 값과 노드별 키를 들고 확정 검사를
// 지난다(재검토는 같은 정책만 받으므로 쓰지 않는다).
// 앞 규칙 판으로 적재한 관측의 반영 제외는 그 노드의 처리 조건으로 판단한다.
func TestNodePolicyThroughSessionCloseRereviewAndExclusion(t *testing.T) {
	const node = "node:ab12"
	led, st := absorbWorld(t)
	polA := writeFile(t, "asset-scope.csv", "action,runtime,lib,app_key,note,node\nexclude,openssl,libgnutls*,*,,"+node+"\n")
	pA, err := merge.LoadPolicy(polA)
	if err != nil {
		t.Fatal(err)
	}
	keysA := merge.CurrentKeys(pA.Policy)
	if keysA.Uniform() || keysA.For(node) == keysA.Default {
		t.Fatalf("the node rule does not give %s its own key: %+v", node, keysA)
	}
	load := func(prefix string, p merge.Policy, sec int64) {
		t.Helper()
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{hostResult(node, "web-01.corp.example", sec)}, ingest.IngestOptions{
			SnapshotPrefix: prefix, RulesetVersion: normalize.RulesetVersion, Store: led, AssetPolicy: p.Policy}); err != nil {
			t.Fatal(err)
		}
	}
	load("a", pA, 1700000100)
	decl := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, decl, []string{polA}, "local", ""); err != nil {
		t.Fatal(err)
	}
	usePolicy(t, st, polA)
	b, in, err := sessionFromMerge(decl, "local", "", polA)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(in.report.Merge.Merged.Unprocessed); n != 0 {
		t.Fatalf("%d result(s) unprocessed under the node key: %+v", n, in.report.Merge.Merged.Unprocessed)
	}
	sf := b.Session
	if sf.Merge.ProcessingKey != keysA.Representative() || !strings.HasPrefix(sf.Merge.ProcessingKey, merge.NodeKeysPrefix) ||
		!maps.Equal(sf.Merge.NodeProcessingKeys, keysA.NodeMap()) {
		t.Fatalf("merge record %+v, want the representative %s and node keys %v", sf.Merge, keysA.Representative(), keysA.NodeMap())
	}
	raw, err := review.Encode(sf)
	if err != nil {
		t.Fatal(err)
	}
	back, err := review.Decode(raw)
	if err != nil || !maps.Equal(back.Merge.NodeProcessingKeys, sf.Merge.NodeProcessingKeys) || back.Merge.ProcessingKey != sf.Merge.ProcessingKey {
		t.Fatalf("the node keys did not survive the file: %+v %v", back.Merge, err)
	}
	if _, _, err := checkMergedClose(sf, decl, "local", "", polA); err != nil {
		t.Fatalf("close check under the same node policy: %v", err)
	}

	// 규칙을 다른 노드로 옮긴다.
	polB := writeFile(t, "asset-scope-b.csv", "action,runtime,lib,app_key,note,node\nexclude,openssl,libgnutls*,*,,node:zz99\n")
	pB, err := merge.LoadPolicy(polB)
	if err != nil {
		t.Fatal(err)
	}
	usePolicy(t, st, polB)
	if _, _, err := checkMergedClose(sf, decl, "local", "", polB); !errors.Is(err, review.ErrScopePolicy) {
		t.Fatalf("close check after moving the node rule: %v, want ErrScopePolicy", err)
	}
	// 정책을 바꾸면 재검토로 넘기지 않는다(재검토는 같은 정책만 받는다). 새 정책으로 다시 적재 · 흡수한 뒤 그 정책으로 세션을 연다.
	load("b", pB, 1700000100) // 같은 결과를 새 정책으로(상류가 새 관측을 만든다)
	if err := absorb(&bytes.Buffer{}, decl, []string{polA, polB}, "local", ""); err != nil {
		t.Fatal(err)
	}
	nb, _, err := sessionFromMerge(decl, "local", "", polB)
	if err != nil {
		t.Fatal(err)
	}
	got := nb.Session
	keysB := merge.CurrentKeys(pB.Policy)
	if got.Merge.ProcessingKey != keysB.Representative() || !maps.Equal(got.Merge.NodeProcessingKeys, keysB.NodeMap()) {
		t.Fatalf("merge record under the moved rule %+v, want %s and %v", got.Merge, keysB.Representative(), keysB.NodeMap())
	}
	if _, _, err := checkMergedClose(got, decl, "local", "", polB); err != nil {
		t.Errorf("close check of the session under the moved rule: %v", err)
	}

	// 반영 제외: 앞 규칙 판으로 적재한 관측은 처리할 수 없고, 판단은 그 노드의 지금 처리 조건(B에서 node:ab12는 기본 키)으로 한다.
	other, err := merge.LoadPolicy(writeFile(t, "other.csv", "action,runtime,lib,app_key,note\nexclude,openssl,libssl*,*,\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{hostResult(node, "web-01.corp.example", 1700000300)}, ingest.IngestOptions{
		SnapshotPrefix: "c", RulesetVersion: "pqcota-enrich/v3", Store: led, AssetPolicy: other.Policy}); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations(node)
	if err != nil {
		t.Fatal(err)
	}
	x, err := (&merge.Excluder{Store: st, Ledger: led, Current: pB}).Preview(context.Background(), obs[len(obs)-1].Seq)
	if err != nil {
		t.Fatal(err)
	}
	if x.ProcessingKey != keysB.For(node) || x.Fingerprint == "" {
		t.Errorf("exclusion under key %s (fingerprint %q), want the node's key %s", x.ProcessingKey, x.Fingerprint, keysB.For(node))
	}
	xa, err := (&merge.Excluder{Store: st, Ledger: led, Current: pA}).Preview(context.Background(), obs[len(obs)-1].Seq)
	if err != nil {
		t.Fatal(err)
	}
	if xa.ProcessingKey != keysA.For(node) || xa.Fingerprint == x.Fingerprint {
		t.Errorf("under the policy naming %s the exclusion key is %s, want %s and another fingerprint", node, xa.ProcessingKey, keysA.For(node))
	}
}

// gnutlsResult — libgnutls를 검출한 node 수집기의 결과.
func gnutlsResult(node, fqdn string, sec int64) *discoveryv1.CollectionResult {
	r := hostResult(node, fqdn, sec)
	r.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset",` +
		`"name":"libgnutls.so.30","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}]}`)
	return r
}

// IC-MG101 (두 노드) — **node 규칙은 그 원천 노드의 자산만 뺀다.** 같은 자산(libgnutls)을 검출한 두 원천 노드(node:ab12 · node:cd34)
// 가운데 node:ab12에만 제외 규칙을 건 정책으로 적재 · 흡수하고, 선언 이름(web-01 · db-01)으로 이은 머지 보고서를 만든다. web-01의
// libgnutls는 정책 제외(EXCLUDED_BY_POLICY)이고 판정 대기열에 들지 않는다. db-01의 같은 자산은 관리 대상이고 대기열에 든다. 규칙이 없는
// 정책이면 두 노드 모두 관리 대상이다.
func TestNodeRuleExcludesOnlyThatNode(t *testing.T) {
	for _, c := range []struct {
		name, policy string
		webExcluded  bool
	}{
		{"node rule for node:ab12", "action,runtime,lib,app_key,note,node\nexclude,openssl,libgnutls*,*,,node:ab12\n", true},
		{"no rule", "action,runtime,lib,app_key,note\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			led, st := absorbWorld(t)
			decl := writeFile(t, "declaration.json", `{"scope":["web-01","db-01"],"nodes":[{"name":"web-01","ips":[]},{"name":"db-01","ips":[]}]}`)
			pol := writeFile(t, "asset-scope.csv", c.policy)
			p, err := merge.LoadPolicy(pol)
			if err != nil {
				t.Fatal(err)
			}
			rs := []*discoveryv1.CollectionResult{gnutlsResult("node:ab12", "web-01.corp.example", 1700000100),
				gnutlsResult("node:cd34", "db-01.corp.example", 1700000100)}
			if _, err := ingest.IngestWith(rs, ingest.IngestOptions{SnapshotPrefix: c.name, RulesetVersion: normalize.RulesetVersion,
				Store: led, AssetPolicy: p.Policy}); err != nil {
				t.Fatal(err)
			}
			if err := absorb(&bytes.Buffer{}, decl, []string{pol}, "local", ""); err != nil {
				t.Fatal(err)
			}
			usePolicy(t, st, pol)
			b, in, err := sessionFromMerge(decl, "local", "", pol)
			if err != nil {
				t.Fatal(err)
			}
			managed := map[string]reconcile.ManagedState{}
			for _, a := range in.report.Assets {
				if strings.HasPrefix(a.Key.Component, "libgnutls") {
					managed[a.Key.NodeID] = a.Managed
				}
			}
			wantWeb := reconcile.Managed
			if c.webExcluded {
				wantWeb = reconcile.ExcludedByPolicy
			}
			if managed["web-01"] != wantWeb || managed["db-01"] != reconcile.Managed {
				t.Fatalf("libgnutls by declared node %v, want web-01 %s and db-01 %s", managed, wantWeb, reconcile.Managed)
			}
			queued := map[string]bool{}
			for _, it := range b.Session.Items {
				if strings.Contains(it.ID, "libgnutls") {
					queued[strings.SplitN(it.ID, "/", 2)[0]] = true
				}
			}
			if queued["web-01"] == c.webExcluded || !queued["db-01"] {
				t.Errorf("queued libgnutls by node %v, want web-01 %v and db-01 true", queued, !c.webExcluded)
			}
		})
	}
}
