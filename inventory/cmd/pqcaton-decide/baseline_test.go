// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

// v0.38.0의 코드(상류 pqcota v0.21.0)로 아래와 같은 입력에서 구한 값. node 규칙이 없는 정책이면 v0.39.0도 같은 값을 내야 한다.
const (
	baselinePolicy     = "action,runtime,lib,app_key,note\nexclude,openssl,libgnutls*,*,not managed\n"
	baselineOther      = "action,runtime,lib,app_key,note\nexclude,openssl,libssl*,*,another policy\n"
	baselineDecl       = `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`
	v038PolicyDigest   = "scope-policy-v1:b7baed5cce6959c9a8dd7d12b57e9bb8e2de1c4c6346ba7251ab87331e7a718a"
	v038ProcessingKey  = "edaf8322681c727a54912aeecb7c73096b1d510108d4f7116a35c7a41bcc1270"
	v038MergeVersion   = "pqcaton-merge/v1:3e17042d90e20c55f3eec750aeec7ac54a71fbdaa7f10075d02cba278953b623"
	v038MergeRef       = `{"version":"pqcaton-merge/v1:3e17042d90e20c55f3eec750aeec7ac54a71fbdaa7f10075d02cba278953b623","declaration_digest":"sha256:3258c9740efc8c24af4a6c6774be1739368f874cd30166ecf86ee8c45fb5943a","processing_key":"edaf8322681c727a54912aeecb7c73096b1d510108d4f7116a35c7a41bcc1270","nodes":["node:ab12","web-01"],"basis_rule":"pqcaton-basis/merge-v1"}`
	v038ExclusionPrint = "pqcaton-absorb-exclusion/v1:965d5fcbcb2041ad548f949a32bd32a50f67f2c34de2b8afe1d4bfd4955f4cb6"
)

// IC-MG100 — **node 규칙이 없는 정책은 v0.38.0과 같은 값을 내고, v0.38.0이 쓴 세션이 그대로 이어진다.** v0.38.0이 쓴 원장(원천
// 결과가 v1 행)을 흉내 내 같은 입력을 적재 · 흡수하면, 정책 지문 · 대표 처리 조건 · 머지 버전 · 세션의 머지 기록(JSON 바이트까지) ·
// 반영 제외 판단 지문이 v0.38.0의 코드로 구한 값과 같다. v0.38.0이 쓴 세션 파일(testdata)은 읽히고, 지금 만든 세션과 머지 기록이
// 같으며, 확정 검사(checkMergedClose)를 지난다. 세션 파일에 노드별 처리 조건 칸은 없다.
func TestV038BaselineAndOldSession(t *testing.T) {
	led, st := absorbWorld(t)
	pol := writeFile(t, "asset-scope.csv", baselinePolicy)
	p, err := merge.LoadPolicy(pol)
	if err != nil {
		t.Fatal(err)
	}
	other, err := merge.LoadPolicy(writeFile(t, "other.csv", baselineOther))
	if err != nil {
		t.Fatal(err)
	}
	r1 := hostResult("node:ab12", "web-01.corp.example", 1700000100)
	r2 := hostResult("node:ab12", "web-01.corp.example", 1700000200)
	r2.CbomCyclonedx = []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[{"type":"cryptographic-asset",` +
		`"name":"libcrypto.so.3","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"}]}]}`)
	r3 := hostResult("node:ab12", "web-01.corp.example", 1700000300)
	old := v1Ledger{led}
	for i, r := range []*discoveryv1.CollectionResult{r1, r2} {
		if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r}, ingest.IngestOptions{SnapshotPrefix: fmt.Sprint("g", i),
			RulesetVersion: normalize.RulesetVersion, Store: old, AssetPolicy: p.Policy}); err != nil {
			t.Fatal(err)
		}
	}
	decl := writeFile(t, "declaration.json", baselineDecl)
	if err := absorb(&bytes.Buffer{}, decl, []string{pol}, "local", ""); err != nil {
		t.Fatal(err)
	}
	b, in, err := sessionFromMerge(decl, "local", "", pol)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := json.Marshal(b.Session.Merge)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ what, got, want string }{
		{"policy digest", invscope.PolicyDigest(p.Policy), v038PolicyDigest},
		{"session policy digest", b.Session.ScopePolicyDigestV1, v038PolicyDigest},
		{"representative processing key", in.report.Merge.ProcessingKey, v038ProcessingKey},
		{"merge version", in.report.Merge.Version, v038MergeVersion},
		{"merge record", string(ref), v038MergeRef},
	} {
		if c.got != c.want {
			t.Errorf("%s changed from v0.38.0:\n got  %s\n want %s", c.what, c.got, c.want)
		}
	}

	raw, err := os.ReadFile("testdata/session-v0.38.0.json")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("node_processing_keys")) {
		t.Fatal("the v0.38.0 session already has node processing keys")
	}
	was, err := review.Decode(raw)
	if err != nil {
		t.Fatalf("the v0.38.0 session does not read: %v", err)
	}
	if !reflect.DeepEqual(was.Merge, b.Session.Merge) {
		t.Errorf("the v0.38.0 session's merge record %+v differs from the one made now %+v", was.Merge, b.Session.Merge)
	}
	if _, err := checkMergedClose(was, decl, "local", "", pol); err != nil {
		t.Errorf("the v0.38.0 session does not pass the close check: %v", err)
	}

	// 반영 제외의 판단 지문: 다른 정책으로 적재한 관측은 재현되지 않는다.
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r3}, ingest.IngestOptions{SnapshotPrefix: "g9",
		RulesetVersion: normalize.RulesetVersion, Store: old, AssetPolicy: other.Policy}); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations("node:ab12")
	if err != nil {
		t.Fatal(err)
	}
	x, err := (&merge.Excluder{Store: st, Ledger: led, Current: p}).Preview(context.Background(), obs[len(obs)-1].Seq)
	if err != nil {
		t.Fatal(err)
	}
	if x.ProcessingKey != v038ProcessingKey || x.Fingerprint != v038ExclusionPrint {
		t.Errorf("exclusion changed from v0.38.0: key %s · fingerprint %s, want %s · %s", x.ProcessingKey, x.Fingerprint, v038ProcessingKey, v038ExclusionPrint)
	}
}
