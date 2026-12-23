// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

const (
	policyHeader = "action,runtime,lib,app_key,note\n"
	ruleSSL      = "exclude,openssl,libssl*,*,not managed\n"
	ruleGnu      = "exclude,openssl,libgnutls*,*,not managed\n"
)

func at(sec int64) *timestamppb.Timestamp { return timestamppb.New(time.Unix(sec, 0).UTC()) }

func cbom(comps ...string) []byte {
	return []byte(`{"bomFormat":"CycloneDX","specVersion":"1.6","components":[` + strings.Join(comps, ",") + `]}`)
}

func opensslComp(lib string) string {
	return `{"type":"cryptographic-asset","name":"` + lib + `","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"}]}`
}

// opensslAt — 경로까지 적은 openssl 구성 요소. 상류는 경로가 다르면 다른 finding으로 본다.
func opensslAt(lib, path string) string {
	return `{"type":"cryptographic-asset","name":"` + lib + `","properties":[{"name":"pqcota:crypto_runtime","value":"openssl"},
        {"name":"pqcota:openssl.version","value":"3.0.2"},{"name":"pqcota:openssl.fork","value":"OpenSSL"},
        {"name":"pqcota:openssl.path","value":"` + path + `"}]}`
}

// opensslResult — 노드 하나의 openssl 결과. 시각을 달리 주면 다른 원천 결과다.
func opensslResult(node string, sec int64, libs ...string) *discoveryv1.CollectionResult {
	var comps []string
	for _, l := range libs {
		comps = append(comps, opensslComp(l))
	}
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "openssl-collector", CollectedAt: at(sec),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx: cbom(comps...), CyclonedxSpecVersion: "1.6",
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_PROCESS}},
	}
}

// netResult — 노드 하나의 network 결과. 연결을 연 쪽 기록 하나.
func netResult(node string, sec int64, addr string, port uint32) *discoveryv1.CollectionResult {
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "network-collector", CollectedAt: at(sec),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		ObservedEdges: []*discoveryv1.ObservedEdge{{SrcNodeId: node, DstAddr: addr, Port: port,
			Role: discoveryv1.EdgeRole_EDGE_ROLE_CLIENT, Protocol: discoveryv1.NetworkProtocol_NETWORK_PROTOCOL_TLS,
			NegotiatedGroup: "X25519MLKEM768", ObservedCount: 3, FirstSeen: at(sec - 60), LastSeen: at(sec)}},
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_NETWORK}},
	}
}

// jvmResult — 배포본 하나의 jvm 결과(키 종류와 키).
func jvmResult(node string, sec int64, kind, key string) *discoveryv1.CollectionResult {
	comp := `{"type":"cryptographic-asset","name":"jca-provider-chain","properties":[{"name":"pqcota:crypto_runtime","value":"jca"},
        {"name":"pqcota:jca.provider_set","value":"SUN,SunRsaSign"},{"name":"pqcota:jca.app_key_kind","value":"` + kind + `"},
        {"name":"pqcota:app_keys","value":"` + key + `"}]}`
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "jvm-collector", CollectedAt: at(sec),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		CbomCyclonedx: cbom(comp), CyclonedxSpecVersion: "1.6",
		Completeness: &commonv1.Completeness{LayersCovered: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_JVM_INTROSPECTION}},
	}
}

// gapResult — 배포본을 알 수 없는 jvm 관측 실패(상류 GapResult와 같은 꼴).
func gapResult(node string, sec int64) *discoveryv1.CollectionResult {
	return &discoveryv1.CollectionResult{
		Envelope: &commonv1.Envelope{TargetNodeId: node, CollectorId: "jvm-collector", CollectedAt: at(sec),
			DetectionMethod: commonv1.DetectionMethod_DETECTION_METHOD_RUNTIME_INTROSPECTION},
		Completeness: &commonv1.Completeness{LayersMissing: []commonv1.CollectionLayer{commonv1.CollectionLayer_COLLECTION_LAYER_JVM_INTROSPECTION},
			Note: "attach failed"},
	}
}

func policyFile(t *testing.T, rules ...string) merge.Policy {
	t.Helper()
	path := filepath.Join(t.TempDir(), "asset-scope.csv")
	if err := os.WriteFile(path, []byte(policyHeader+strings.Join(rules, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := merge.LoadPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// ingestUnder — 상류 적재 그대로(ingest.IngestWith). 정책 파일은 상류와 같은 파서로 읽는다.
func ingestUnder(t *testing.T, led history.Store, prefix string, pol merge.Policy, rs ...*discoveryv1.CollectionResult) {
	t.Helper()
	ingestRuleset(t, led, prefix, normalize.RulesetVersion, pol, rs...)
}

// oldRuleset — 이 빌드가 링크한 것과 다른 규칙 판. 그 판으로 적재한 관측은 처리할 수 없다.
const oldRuleset = "pqcota-enrich/v3"

// ingestRuleset — 규칙 판을 정해 적재한다.
func ingestRuleset(t *testing.T, led history.Store, prefix, ruleset string, pol merge.Policy, rs ...*discoveryv1.CollectionResult) {
	t.Helper()
	if _, err := ingest.IngestWith(rs, ingest.IngestOptions{SnapshotPrefix: prefix, RulesetVersion: ruleset,
		Store: led, AssetPolicy: pol.Policy}); err != nil {
		t.Fatal(err)
	}
}

// ledgerIn — 조직 o의 상류 메모리 원장. 머지 저장소와 조직이 같아야 흡수가 열린다(IC-MG16).
func ledgerIn(t *testing.T, o org.ID) *history.MemStore {
	t.Helper()
	led, err := history.NewMemStoreIn(string(o))
	if err != nil {
		t.Fatal(err)
	}
	return led
}

func lastSeq(t *testing.T, led history.ObservationLedger, node string) int64 {
	t.Helper()
	obs, err := led.Observations(node)
	if err != nil || len(obs) == 0 {
		t.Fatalf("no observation of %s: %v", node, err)
	}
	return obs[len(obs)-1].Seq
}

// pkOf — node 규칙이 없는 정책의 처리 조건(모든 노드가 같다).
func pkOf(p merge.Policy) string {
	return normalize.ProcessingKey(normalize.RulesetVersion, "", p.Policy)
}

func idOf(r *discoveryv1.CollectionResult) merge.SourceID {
	s := upstream.SourceOf(r)
	return merge.SourceID{HashRule: s.HashRule, Hash: s.Hash}
}

// storeKind — 같은 시험을 메모리와 Postgres에서 돌린다. Postgres는 PQCOTA_TEST_DSN이 있을 때만이고,
// `make test-pg`는 건너뜀을 통과로 치지 않는다.
type storeKind struct {
	name string
	open func(t *testing.T, o org.ID) merge.Store
}

func storeKinds() []storeKind {
	return []storeKind{
		{"mem", func(t *testing.T, o org.ID) merge.Store {
			s, err := merge.NewMemStore(o)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}},
		{"pg", func(t *testing.T, o org.ID) merge.Store { return openPg(t, superDSN(t), o) }},
	}
}

// transitionOnce — 시험 DB의 머지 표가 앞 판이 만든 것이면 한 번 전환한다(운영에서는 pqcaton-decide prepare-store가 한다).
var transitionOnce sync.Once

func openPg(t *testing.T, dsn string, o org.ID) *merge.PgStore {
	t.Helper()
	transitionOnce.Do(func() {
		if _, err := merge.Transition(context.Background(), os.Getenv("PQCOTA_TEST_DSN")); err != nil {
			t.Fatal(err)
		}
	})
	s, err := merge.NewPgStore(context.Background(), dsn, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func superDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("PQCOTA_TEST_DSN")
	if dsn == "" {
		t.Skip("PQCOTA_TEST_DSN 미설정 — Postgres 통합 테스트 스킵")
	}
	return dsn
}

// uniqOrg — 시험마다 다른 조직. 같은 데이터베이스를 여러 시험이 써도 행이 섞이지 않는다.
func uniqOrg(prefix string) org.ID {
	return org.ID(prefix + "-" + strconv.FormatInt(time.Now().UnixNano(), 36))
}

func rows(t *testing.T, s merge.Store) *merge.Rows {
	t.Helper()
	r, err := s.Rows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// upLedger — 시험이 쓰는 상류 원장: 머지가 읽는 것, 적재, 보존 정리.
type upLedger interface {
	merge.History
	history.Store
	Prune(p history.Policy, apply bool) (*history.PruneReport, error)
}

// pair — 상류 원장과 머지 저장소 한 쌍. 「pg」는 둘 다 실제 Postgres다(상류 pqcota의 Postgres 저장소와 머지 저장소).
type pair struct {
	name   string
	ledger func(t *testing.T, o org.ID) upLedger
	store  func(t *testing.T, o org.ID) merge.Store
}

func pairs() []pair {
	kinds := storeKinds()
	return []pair{
		{"mem", func(t *testing.T, o org.ID) upLedger { return ledgerIn(t, o) }, kinds[0].open},
		{"pg", func(t *testing.T, o org.ID) upLedger {
			st, err := history.NewPgStoreIn(context.Background(), superDSN(t), string(o))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(st.Close)
			return st
		}, kinds[1].open},
	}
}

// appendLegacy — 출처 없이 스냅샷만 적재한다(v0.21.0 이전의 적재 경로). 상류가 관측 키 없고 원천 결과 0인 옛 관측을 만든다.
func appendLegacy(t *testing.T, led history.Store, res *discoveryv1.CollectionResult) {
	t.Helper()
	node := res.GetEnvelope().GetTargetNodeId()
	snap, err := normalize.Normalize([]*discoveryv1.CollectionResult{res}, "legacy-"+node+"-"+strconv.FormatInt(time.Now().UnixNano(), 36),
		node, normalize.RulesetVersion, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := led.Append(snap); err != nil {
		t.Fatal(err)
	}
}

// v1Ledger — pqcota v0.26.0까지의 원장처럼 원천 결과를 v1 규칙으로 저장하는 메모리 원장. 상류 적재가 넘기는 v1 해시(HashV1)를
// 식별로 쓴다. 옛 판이 남긴 원장으로 기준값을 잴 때 쓴다.
type v1Ledger struct{ *history.MemStore }

func (l v1Ledger) AppendObservation(s *history.Snapshot, in history.ObservationInput) (history.ObservationRef, error) {
	for i := range in.Sources {
		src := &in.Sources[i]
		src.HashRule, src.Hash, src.HashV1 = history.ResultHashRuleV1, src.HashV1, ""
	}
	in.Sources, _ = history.NormalizeSources(in.Sources) // 식별이 바뀌었으니 상류가 요구하는 순서로 다시 정렬한다
	return l.MemStore.AppendObservation(s, in)
}
