// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package report_test

import (
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
)

// IC-R33 — 빠진 계층은 **선언 노드 ID**에 붙는다.
//
// 수집기는 db를 `db-host`로 부르고, 선언은 `observed_as`로 그것을 db에 잇는다. db-host에서만 PROCESS가
// 빠졌다. 그러면 db의 UNOBSERVED openssl 자산만 재수집 후보이고 web의 것은 아니다. 갭을 수집기가 부른
// 이름으로 적으면 db의 자산이 후보가 되지 못하고, 노드를 가리지 않고 합치면 web의 자산까지 후보가 된다.
// IC-R31은 엔진만 보므로 이 이름 바꾸기가 틀려도 통과한다. 이 시험은 보고서 경로 전체를 본다.
func TestBuildGapsKeyedByDeclaredNode(t *testing.T) {
	dir := t.TempDir()
	web := resultWithApps("web", 100, "libcrypto.so.3", "/usr/sbin/nginx")
	db := resultWithApps("db-host", 100, "libcrypto.so.3", "/usr/sbin/postgres")
	db.Completeness = &commonv1.Completeness{
		LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK},
		LayersMissing: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}}
	writeResults(t, dir, web, db)
	d := decl.Declaration{Org: "acme", Scope: []string{"web", "db"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}},
			{Name: "db", IPs: []string{"10.0.0.2"}, ObservedAs: []string{"db-host"}}},
		Assets: []decl.Asset{{Node: "web", Runtime: "openssl", Component: "libssl-gone"},
			{Node: "db", Runtime: "openssl", Component: "libssl-gone"}}}

	r, err := report.BuildWith(dir, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := r.AssetGapsByNode["db-host"]; ok {
		t.Errorf("갭이 수집기가 부른 이름에 붙었다: %v", r.AssetGapsByNode)
	}
	if got := r.AssetGapsByNode["db"]; len(got) != 1 || got[0] != "COLLECTION_LAYER_PROCESS" {
		t.Errorf("db의 갭 = %v, want [COLLECTION_LAYER_PROCESS]", got)
	}
	want := map[string]bool{"web": false, "db": true}
	seen := 0
	for _, a := range r.Assets {
		if a.Key.Component != "libssl-gone" {
			continue
		}
		seen++
		if a.RescanCandidate != want[a.Key.NodeID] {
			t.Errorf("%s: RescanCandidate = %v, want %v", a.Key.NodeID, a.RescanCandidate, want[a.Key.NodeID])
		}
	}
	if seen != 2 {
		t.Fatalf("선언한 미관측 자산 %d개, want 2: %+v", seen, r.Assets)
	}
}
