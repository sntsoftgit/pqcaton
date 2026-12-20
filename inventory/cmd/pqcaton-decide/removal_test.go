// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// IC-MG122 — **화면 없이 머지 항목을 제거하고 제거를 취소한다(v0.41.0).** remove-item은 통신을 새 키(JSON 배열)로, 자산을 노드 ·
// 런타임 · 구성 요소로 받아 지금 보이는 근거 전부를 범위로 제거한다. 옛 키 · 모르는 종류 · 머지에 없는 항목 · 사유나 선언이 없는 입력은
// 거절하고 아무것도 쓰지 않는다. 이미 제거된 항목은 거절한다. cancel-removal은 순번으로 취소하고, 번호가 아니거나 사유가 없거나 대상이
// 제거가 아니면 거절한다. 같은 제거를 두 번 취소하지 않는다.
func TestRemovalCommands(t *testing.T) {
	led, st := absorbWorld(t)
	e := &discoveryv1.ObservedEdge{SrcNodeId: "web-01", DstAddr: "10.0.0.9", Port: 443, Role: discoveryv1.EdgeRole_EDGE_ROLE_SERVER,
		Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, AppKey: "nginx|worker", AppKeyKind: "exe-path", ObservedCount: 1}
	net := &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: "web-01", CollectorId: "network-collector", CollectedAt: timestamppb.New(time.Unix(1700000100, 0)),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		ObservedEdges: []*discoveryv1.ObservedEdge{e},
		Completeness:  &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK}},
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{net, hostResult("web-01", "web-01.corp.example", 1700000100)},
		ingest.IngestOptions{SnapshotPrefix: "a", RulesetVersion: normalize.RulesetVersion, Store: led}); err != nil {
		t.Fatal(err)
	}
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	rows, err := st.Rows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var asset []string
	for _, d := range rows.Detections {
		if d.Kind == merge.ItemAsset {
			asset = strings.Split(d.ItemKey, "\x1f")
		}
	}
	key := normalize.EdgeIdentity(e)
	base := removeArgs{kind: "edge", key: []string{key}, declPath: declPath, orgName: "local", operator: "보안팀", reason: "폐기한 통신"}
	run := func(edit func(*removeArgs)) (string, error) {
		a := base
		edit(&a)
		var out bytes.Buffer
		err := removeItem(&out, a)
		return out.String(), err
	}
	for what, edit := range map[string]func(*removeArgs){
		"옛 키":     func(a *removeArgs) { a.key = []string{strings.ReplaceAll(strings.Trim(key, "[]\""), `","`, "|")} },
		"모르는 종류":  func(a *removeArgs) { a.kind = "node" },
		"자산 칸 부족": func(a *removeArgs) { a.kind, a.key = "asset", asset[:2] },
		"없는 항목":   func(a *removeArgs) { a.kind, a.key = "asset", []string{"web-01", "openssl", "nothing"} },
		"사유 없음":   func(a *removeArgs) { a.reason = " " },
		"선언 없음":   func(a *removeArgs) { a.declPath = "" },
	} {
		if _, err := run(edit); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	if rows, _ := st.Rows(context.Background()); len(rows.Removals) != 0 {
		t.Fatalf("a refused removal wrote %d records", len(rows.Removals))
	}

	out, err := run(func(*removeArgs) {})
	if err != nil || !strings.Contains(out, "removal 1 recorded") || !strings.Contains(out, "cancel-removal 1") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := run(func(*removeArgs) {}); err == nil || !strings.Contains(err.Error(), "already removed") {
		t.Fatalf("removed twice: %v", err)
	}
	if out, err := run(func(a *removeArgs) { a.kind, a.key = "asset", asset }); err != nil || !strings.Contains(out, "removal 2 recorded") {
		t.Fatalf("asset: %v\n%s", err, out)
	}
	rows, _ = st.Rows(context.Background())
	if len(rows.Removals) != 2 || rows.Removals[0].ItemKey != key || rows.Removals[0].Kind != merge.ItemEdge || len(rows.Removals[0].Scope) != 1 {
		t.Fatalf("removals %+v", rows.Removals)
	}

	cancel := func(seq, reason string) (string, error) {
		var out bytes.Buffer
		err := cancelRemoval(&out, seq, "local", "보안팀", reason)
		return out.String(), err
	}
	for what, in := range map[string][2]string{"번호 아님": {"first", "x"}, "사유 없음": {"1", ""}, "없는 제거": {"9", "x"}} {
		if _, err := cancel(in[0], in[1]); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	if out, err := cancel("1", "다시 쓰는 통신"); err != nil || !strings.Contains(out, "cancellation 3 recorded: removal 1") {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, err := cancel("1", "again"); !errors.Is(err, merge.ErrAlreadyCancelled) {
		t.Fatalf("cancelled twice: %v", err)
	}
	if _, err := cancel("3", "a cancellation"); !errors.Is(err, merge.ErrCancelTarget) {
		t.Fatalf("cancelled a cancellation: %v", err)
	}
	if out, err := run(func(*removeArgs) {}); err != nil || !strings.Contains(out, "removal 4 recorded") {
		t.Fatalf("removing again after the cancellation: %v\n%s", err, out)
	}
}
