// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package reconcile

import (
	"reflect"
	"strings"
	"testing"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
)

const (
	gPQC, gOld = "X25519MLKEM768", "x25519"
	qPQC       = discoveryv1.QuantumPosture_QUANTUM_POSTURE_PQC_HYBRID
	qOld       = discoveryv1.QuantumPosture_QUANTUM_POSTURE_CLASSICAL
	qUnknown   = discoveryv1.QuantumPosture_QUANTUM_POSTURE_UNSPECIFIED
)

// opened · accepted — 같은 통신 web → app:8443을 연 쪽과 받은 쪽에서 본 기록.
func opened(group string, n uint64) *discoveryv1.ObservedEdge {
	e := withRole(oe("web", "app", "10.0.0.2:8443", 8443, discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, group), discoveryv1.EdgeRole_EDGE_ROLE_CLIENT)
	e.ObservedCount = n
	return e
}

func accepted(group string, n uint64) *discoveryv1.ObservedEdge {
	e := withRole(oe("app", "web", "10.0.0.1", 8443, discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS, group), discoveryv1.EdgeRole_EDGE_ROLE_SERVER)
	e.ObservedCount = n
	return e
}

// permute — 입력의 모든 순서.
func permute(in []*discoveryv1.ObservedEdge, f func([]*discoveryv1.ObservedEdge)) {
	var rec func(int)
	rec = func(k int) {
		if k == len(in) {
			f(append([]*discoveryv1.ObservedEdge(nil), in...))
			return
		}
		for i := k; i < len(in); i++ {
			in[k], in[i] = in[i], in[k]
			rec(k + 1)
			in[k], in[i] = in[i], in[k]
		}
	}
	rec(0)
}

// IC-E10 — **한 엣지에서 협상된 그룹을 모두 싣고, 대표 등급은 가장 약한 것이다(이슈 #18).** 하나라도 고전이면 PQC라고 하지 않고, 불명이
// 섞여도 PQC라고 하지 않는다. 섞인 것은 따로 알린다. 연 쪽과 받은 쪽의 횟수는 더하지 않는다. 입력의 모든 순서에서 대조 결과와 그림이 같다.
func TestEveryNegotiatedGroupIsKept(t *testing.T) {
	scope := map[string]bool{"web": true, "app": true}
	c := func(group string, p discoveryv1.QuantumPosture, opens, accepts uint64) EdgeGroup {
		return EdgeGroup{Group: group, Posture: p, SeenByClient: opens > 0, SeenByServer: accepts > 0, ClientCount: opens, ServerCount: accepts}
	}
	for name, tc := range map[string]struct {
		in      []*discoveryv1.ObservedEdge
		posture discoveryv1.QuantumPosture
		group   string
		mix     EdgeMix
		groups  []EdgeGroup
		drawn   string
	}{
		"PQC only": {[]*discoveryv1.ObservedEdge{opened(gPQC, 29)}, qPQC, gPQC, MixNone,
			[]EdgeGroup{c(gPQC, qPQC, 29, 0)}, `label="🟢 TLS X25519MLKEM768", color="#22aa22"`},
		"classical only": {[]*discoveryv1.ObservedEdge{opened(gOld, 60)}, qOld, gOld, MixNone,
			[]EdgeGroup{c(gOld, qOld, 60, 0)}, `label="🔴 TLS x25519", color="#cc2222"`},
		"unknown only": {[]*discoveryv1.ObservedEdge{opened("", 5)}, qUnknown, "", MixNone,
			[]EdgeGroup{c("", qUnknown, 5, 0)}, `label="⚪ TLS unknown", color="#999999"`},
		"PQC and classical": {[]*discoveryv1.ObservedEdge{opened(gOld, 60), opened(gPQC, 29)}, qOld, gOld, MixPQCClassical,
			[]EdgeGroup{c(gOld, qOld, 60, 0), c(gPQC, qPQC, 29, 0)}, `label="🔴 TLS x25519\n🟢 TLS X25519MLKEM768", color="#cc2222:#22aa22"`},
		"PQC, classical and unknown": {[]*discoveryv1.ObservedEdge{opened(gPQC, 29), opened("", 1), opened(gOld, 60)}, qOld, gOld, MixPQCClassical,
			[]EdgeGroup{c(gOld, qOld, 60, 0), c("", qUnknown, 1, 0), c(gPQC, qPQC, 29, 0)}, `color="#cc2222:#999999:#22aa22"`},
		"PQC and unknown": {[]*discoveryv1.ObservedEdge{opened(gPQC, 29), opened("", 1)}, qUnknown, "", MixPQCUnknown,
			[]EdgeGroup{c("", qUnknown, 1, 0), c(gPQC, qPQC, 29, 0)}, `label="⚪ TLS unknown\n🟢 TLS X25519MLKEM768", color="#999999:#22aa22"`},
		"classical and unknown": {[]*discoveryv1.ObservedEdge{opened("", 1), opened(gOld, 60)}, qOld, gOld, MixClassicalUnknown,
			[]EdgeGroup{c(gOld, qOld, 60, 0), c("", qUnknown, 1, 0)}, `color="#cc2222:#999999"`},
		"both nodes saw the same connections": {[]*discoveryv1.ObservedEdge{opened(gOld, 60), opened(gPQC, 29), accepted(gOld, 60), accepted(gPQC, 28)},
			qOld, gOld, MixPQCClassical, []EdgeGroup{c(gOld, qOld, 60, 60), c(gPQC, qPQC, 29, 28)}, `color="#cc2222:#22aa22"`},
		"each side saw another group": {[]*discoveryv1.ObservedEdge{opened(gPQC, 29), accepted(gOld, 60)}, qOld, gOld, MixPQCClassical,
			[]EdgeGroup{c(gOld, qOld, 0, 60), c(gPQC, qPQC, 29, 0)}, `color="#cc2222:#22aa22"`},
		"one side could not read the group": {[]*discoveryv1.ObservedEdge{opened("", 3), accepted(gPQC, 3)}, qUnknown, "", MixPQCUnknown,
			[]EdgeGroup{c("", qUnknown, 3, 0), c(gPQC, qPQC, 0, 3)}, `color="#999999:#22aa22"`},
		"two classical groups, the fewer first by name": {[]*discoveryv1.ObservedEdge{opened(gOld, 60), opened("secp256r1", 1)}, qOld, "secp256r1", MixNone,
			[]EdgeGroup{c("secp256r1", qOld, 1, 0), c(gOld, qOld, 60, 0)}, `label="🔴 TLS secp256r1\n🔴 TLS x25519", color="#cc2222"`},
		"two groups with the same short name": {[]*discoveryv1.ObservedEdge{opened("curve25519-sha256@libssh.org", 1), opened("curve25519-sha256", 2), opened("ecdh-sha2-nistp256", 3)},
			qOld, "curve25519-sha256", MixNone,
			[]EdgeGroup{c("curve25519-sha256", qOld, 2, 0), c("curve25519-sha256@libssh.org", qOld, 1, 0), c("ecdh-sha2-nistp256", qOld, 3, 0)},
			`label="🔴 TLS curve25519-sha256\n🔴 TLS curve25519-sha256@libssh.org\n🔴 TLS ecdh-sha2-nistp256", color="#cc2222"`},
		"two records of one side add up": {[]*discoveryv1.ObservedEdge{opened(gPQC, 2), opened(gPQC, 5)}, qPQC, gPQC, MixNone,
			[]EdgeGroup{c(gPQC, qPQC, 7, 0)}, `color="#22aa22"`},
	} {
		dot := ""
		permute(tc.in, func(in []*discoveryv1.ObservedEdge) {
			es := recEdges(t, []EdgeKey{ek("web", "app", 8443, "TLS")}, in, scope, nil)
			if len(es) != 1 || es[0].State != Confirmed || es[0].Posture != tc.posture || es[0].Group != tc.group || es[0].Mix() != tc.mix ||
				!reflect.DeepEqual(es[0].Groups, tc.groups) || es[0].Earlier != nil {
				t.Errorf("%s: %+v", name, es)
				return
			}
			got := RenderTopologyDOT(es, nil, nil)
			if !strings.Contains(got, tc.drawn) || strings.Contains(got, "parallel lines") != (tc.mix != MixNone) || dot != "" && got != dot {
				t.Errorf("%s: drawn as\n%s\nwant %s", name, got, tc.drawn)
			}
			dot = got
		})
	}
}

// IC-E11 — **신뢰도는 기록 가운데 가장 높아지는 근거로 정하고, 입력 순서에 좌우되지 않는다.** 모름과 추정 낮음이 섞이면 모름의 것이다(계수가 더
// 크다). 기록이 더해져 내려가지 않는다.
func TestEdgeConfidenceTakesTheBestRecord(t *testing.T) {
	by := func(m commonv1.DetectionMethod, group string) *discoveryv1.ObservedEdge {
		e := opened(group, 1)
		e.DetectionMethod = m
		return e
	}
	unknown, low, sure := commonv1.DetectionMethod_DETECTION_METHOD_UNSPECIFIED, commonv1.DetectionMethod_DETECTION_METHOD_SYMBOL_ANALYSIS,
		commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION
	only := func(m commonv1.DetectionMethod) float64 {
		return recEdges(t, nil, []*discoveryv1.ObservedEdge{by(m, gPQC)}, nil, nil)[0].Confidence
	}
	if !(only(low) < only(unknown) && only(unknown) < only(sure)) {
		t.Fatalf("low %v, unknown %v, sure %v", only(low), only(unknown), only(sure))
	}
	for name, c := range map[string]struct {
		in   []*discoveryv1.ObservedEdge
		want float64
	}{
		"unknown and low":       {[]*discoveryv1.ObservedEdge{by(unknown, gPQC), by(low, gOld)}, only(unknown)},
		"sure and low":          {[]*discoveryv1.ObservedEdge{by(sure, gPQC), by(low, gPQC)}, only(sure)},
		"sure, unknown and low": {[]*discoveryv1.ObservedEdge{by(sure, gPQC), by(unknown, gPQC), by(low, gOld)}, only(sure)},
	} {
		permute(c.in, func(in []*discoveryv1.ObservedEdge) {
			if got := recEdges(t, nil, in, nil, nil); got[0].Confidence != c.want {
				t.Errorf("%s: %v, want %v", name, got[0].Confidence, c.want)
			}
		})
	}
}

// IC-E12 — **한쪽에서 관측된 엣지는 선언한 쪽에서 보지 못했어도 그림에 등급과 그룹이 나온다.** 합계에는 등급으로 세면서 그림에는 회색으로만
// 그리면 섞인 통신이 보이지 않는다. 어느 쪽에서도 보지 못한 엣지는 전처럼 회색 점선이다.
func TestEdgeUnseenOnTheDeclaringSideKeepsItsGrade(t *testing.T) {
	k := ek("web", "app", 8443, "TLS")
	es, err := eng(t).ReconcileEdgesBySide([]DeclaredEdge{{Key: k, Side: DeclAtSrc}, {Key: k}},
		[]*discoveryv1.ObservedEdge{accepted(gPQC, 1), accepted(gOld, 1)}, map[string]bool{"web": true, "app": true}, nil)
	if err != nil || len(es) != 1 || es[0].State != Unobserved || es[0].Posture != qOld {
		t.Fatalf("%+v %v", es, err)
	}
	if dot := RenderTopologyDOT(es, nil, nil); !strings.Contains(dot,
		`label="🔴 TLS x25519\n🟢 TLS X25519MLKEM768\nUNOBSERVED on the declaring side", color="#cc2222:#22aa22", style=dashed`) {
		t.Errorf("drawn as\n%s", dot)
	}
	none := RenderTopologyDOT(recEdges(t, []EdgeKey{k}, nil, nil, nil), nil, nil)
	if !strings.Contains(none, `label="UNOBSERVED", color="#999999", style=dashed`) {
		t.Errorf("not seen at all:\n%s", none)
	}
}
