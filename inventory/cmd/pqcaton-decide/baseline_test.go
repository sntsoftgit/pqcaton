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
	"strings"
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
	v038Ruleset        = "pqcota-enrich/v4"
)

// v0.41.0의 코드(상류 pqcota v0.29.0, 규칙 묶음 v5)로 위와 같은 입력에서 구한 값. 정책 지문은 규칙 묶음을 읽지 않아 v0.38.0과 같다.
const (
	v041ProcessingKey  = "12a1fa357a5d8336e615057de30ae7c68fb6451e8505468101fe423f3e5373fb"
	v041MergeVersion   = "pqcaton-merge/v1:457589bf738a53ea90240fbcc34cbd806e44fbdfe71f46b280cabd1c3cfb11e2"
	v041MergeRef       = `{"version":"pqcaton-merge/v1:457589bf738a53ea90240fbcc34cbd806e44fbdfe71f46b280cabd1c3cfb11e2","declaration_digest":"sha256:3258c9740efc8c24af4a6c6774be1739368f874cd30166ecf86ee8c45fb5943a","processing_key":"12a1fa357a5d8336e615057de30ae7c68fb6451e8505468101fe423f3e5373fb","nodes":["node:ab12","web-01"],"basis_rule":"pqcaton-basis/merge-v1"}`
	v041ExclusionPrint = "pqcaton-absorb-exclusion/v1:32ea60c61c38d9978c70770f8bb0ea25bf823cc15543cdc262343da8c21d6bae"
)

// 머지 버전 계산식 v2(v0.44.0 ~, 이슈 #15)로 v0.41.0의 값과 같은 입력에서 구한 값. 처리 조건과 정책 지문은 그대로다. 반영 제외 지문은
// 대상이 앞 규칙 판의 관측으로 바뀌어 다르다.
const (
	v044MergeVersion   = "pqcaton-merge/v2:7c993e8072de33c9caa99da9b246618702c871193888d54de60cc393928f6897"
	v044MergeRef       = `{"version":"pqcaton-merge/v2:7c993e8072de33c9caa99da9b246618702c871193888d54de60cc393928f6897","declaration_digest":"sha256:3258c9740efc8c24af4a6c6774be1739368f874cd30166ecf86ee8c45fb5943a","processing_key":"12a1fa357a5d8336e615057de30ae7c68fb6451e8505468101fe423f3e5373fb","nodes":["node:ab12","web-01"],"basis_rule":"pqcaton-basis/merge-v1"}`
	v044ExclusionPrint = "pqcaton-absorb-exclusion/v1:e27ddad0547f3ec3e4c7b40f004a31a6ae75c109fb5971ed68a4052bcc1904ff"
)

// IC-MG100 — **node 규칙이 없는 정책은 같은 규칙 묶음 안에서 v0.38.0과 같은 값을 낸다. v0.38.0의 기준값은 그대로 둔다.**
//   - 규칙 묶음 v4(v0.38.0 ~ v0.40.0): 정책 지문과, 규칙 묶음 판을 v4로 준 대표 처리 조건(`merge.KeysOf`)이 v0.38.0의 코드로 구한
//     값과 같다. 머지 버전 · 머지 기록 · 반영 제외 지문은 정규화 전체를 거치므로 v5 라이브러리로 v4 값을 다시 만들 수 없다. 그
//     세 값은 v0.38.0의 상수로 남겨 두고 아래 v5 값과 다르다는 것만 본다.
//   - 규칙 묶음 v5(v0.41.0 ~): v0.38.0이 쓴 원장(원천 결과가 v1 행)을 흉내 내 같은 입력을 적재 · 흡수하면, 대표 처리 조건 · 머지
//     버전 · 세션의 머지 기록(JSON 바이트까지) · 반영 제외 판단 지문이 기준값과 같다(IC-MG118). 처리 조건은 v0.41.0의 값 그대로이고,
//     나머지 셋은 머지 버전 계산식 v2(이슈 #15)의 값이다.
//   - v0.38.0이 쓴 세션 파일(testdata)은 그대로 읽히고 노드별 처리 조건 칸이 없다. 규칙 묶음이 바뀌었으므로 확정 검사
//     (checkMergedClose)는 처리 조건이 다르다며 멈춘다(재검토 · 규칙 판 회차로 간다).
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
	usePolicy(t, st, pol)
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
		{"v4 representative processing key", merge.KeysOf(v038Ruleset, p.Policy).Representative(), v038ProcessingKey},
		{"representative processing key", in.report.Merge.ProcessingKey, v041ProcessingKey},
		{"merge version", in.report.Merge.Version, v044MergeVersion},
		{"merge record", string(ref), v044MergeRef},
	} {
		if c.got != c.want {
			t.Errorf("%s changed:\n got  %s\n want %s", c.what, c.got, c.want)
		}
	}
	for _, c := range []struct{ what, v4, v5 string }{
		{"processing key", v038ProcessingKey, v041ProcessingKey},
		{"merge version", v038MergeVersion, v041MergeVersion},
		{"exclusion fingerprint", v038ExclusionPrint, v041ExclusionPrint},
	} {
		if c.v4 == c.v5 {
			t.Errorf("the %s is the same under v4 and v5: the ruleset no longer reaches it", c.what)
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
	if was.Merge == nil || was.Merge.Version != v038MergeVersion || was.Merge.ProcessingKey != v038ProcessingKey {
		t.Errorf("the v0.38.0 session's merge record reads as %+v", was.Merge)
	}
	if reflect.DeepEqual(was.Merge, b.Session.Merge) {
		t.Error("the v0.38.0 session's merge record equals the one made under v5")
	}
	if _, _, err := checkMergedClose(was, decl, "local", "", pol); err == nil || !strings.Contains(err.Error(), "processing conditions") {
		t.Errorf("the v0.38.0 session under v5: close check err = %v, want the processing conditions to differ", err)
	}

	// 반영 제외의 판단 지문: 앞 규칙 판으로 적재한 관측은 처리할 수 없다.
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{r3}, ingest.IngestOptions{SnapshotPrefix: "g9",
		RulesetVersion: v038Ruleset, Store: old, AssetPolicy: other.Policy}); err != nil {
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
	if x.ProcessingKey != v041ProcessingKey || x.Fingerprint != v044ExclusionPrint {
		t.Errorf("exclusion changed: key %s · fingerprint %s, want %s · %s", x.ProcessingKey, x.Fingerprint, v041ProcessingKey, v044ExclusionPrint)
	}
}
