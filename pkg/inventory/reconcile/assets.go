// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package reconcile

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
)

// observedFromSnapshot — 디스커버리 스냅샷(관측 레인)의 Finding에서 Observed(자산+증거강도)를
// 뽑는다. **조직은 여기서 찍지 않는다** — 찍는 자리는 [Engine.AssetsFromSnapshot] 하나다.
func observedFromSnapshot(snap *history.Snapshot) []Observed {
	if snap == nil {
		return nil
	}
	return observedFromSnapshotAs(snap, snap.NodeID)
}

// observedFromSnapshotAs — 스냅샷의 관측을 **선언 노드 이름**(node)으로 낸다. 스냅샷 위치(원천 노드 ·
// v1 지문 · 규칙 판)는 스냅샷의 것 그대로다. 대조는 선언 이름으로 하고 되짚기는 원천 이름으로
// 한다 — 두 축이 다르다.
func observedFromSnapshotAs(snap *history.Snapshot, node string) []Observed {
	if snap == nil {
		return nil
	}
	loc := locationOf(snap)
	out := observedFrom(node, snap.Findings)
	for i := range out {
		out[i].Snapshot = loc
	}
	return out
}

func locationOf(snap *history.Snapshot) SnapshotLocation {
	return SnapshotLocation{SourceNodeID: snap.NodeID, Digest: history.ContentHashV1(snap), DigestV2: history.ContentHashV2(snap),
		RulesetVersion: snap.RulesetVersion}
}

// GapLayers — 스냅샷 완전성 맵의 미커버 계층(문자열)을 뽑는다. UNOBSERVED 재수집 판정 입력(IC-R4).
func GapLayers(snap *history.Snapshot) []string {
	if snap == nil || snap.Completeness == nil {
		return nil
	}
	var out []string
	for _, l := range snap.Completeness.GetLayersMissing() {
		out = append(out, l.String())
	}
	return out
}

// declaredFromResults — CollectionResult들(선언 레인)을 Finding으로 파생해 선언 AssetKey를
// 뽑는다. 조직은 [Engine.AssetsFromResults]가 찍는다.
func declaredFromResults(results []*discoveryv1.CollectionResult) ([]AssetKey, error) {
	var out []AssetKey
	for _, res := range results {
		fs, err := normalize.DeriveFindings(res, "", "")
		if err != nil {
			return nil, err
		}
		for _, o := range observedFrom(res.GetEnvelope().GetTargetNodeId(), fs) {
			out = append(out, o.Key)
		}
	}
	return out, nil
}

// 런타임 이름. **대조가 낼 수 있는 이름이 이것뿐이다** — 관측의 `CryptoRuntime`을
// 여기서 이 문자열로 옮기고, 선언도 같은 문자열로 적힌다. 다른 이름으로 선언하면 관측과
// 영원히 맞지 않아 늘 미관측으로 남는다.
const (
	RuntimeOpenSSL = "openssl"
	RuntimeJCA     = "jca"
	// RuntimeCNG — Windows의 CNG(pqcota v0.6.0). 이름은 상류가 쓰는 것을 그대로 쓴다.
	RuntimeCNG = "cng"
)

// 컴포넌트 이름. openssl은 라이브러리 파일마다 하나지만, **JCA·CNG는 기계에 하나뿐이라**
// 관측 결과에 고정된 이름으로 나온다 — 사람이 선언에 적을 이름도 그것이다.
const (
	ComponentJCA = "jca-provider-chain"
	ComponentCNG = "cng-providers"
)

// Runtimes — 선언에 적을 수 있는 런타임. 화면의 고르는 칸이 이 목록을 쓴다.
//
// **아래 switch에 갈래를 더하면 여기도 더한다.** 목록에 없는 이름은 화면에서 고를 수
// 없고, switch에 없는 이름은 관측에서 나오지 않는다 — 둘이 어긋나면 사람이 고를 수 있는
// 이름으로 선언해도 대조가 되지 않는다.
func Runtimes() []string { return []string{RuntimeOpenSSL, RuntimeJCA, RuntimeCNG} }

func observedFrom(node string, findings []*discoveryv1.Finding) []Observed {
	var out []Observed
	for _, f := range findings {
		var rt, comp, path string
		switch f.GetCryptoRuntime() {
		case commonv1.CryptoRuntime_CRYPTO_RUNTIME_OPENSSL:
			rt = RuntimeOpenSSL
			comp = normalizeComponent(f.GetOpenssl().GetLib())
			path = f.GetOpenssl().GetPath()
		case commonv1.CryptoRuntime_CRYPTO_RUNTIME_JCA:
			rt = RuntimeJCA
			comp = ComponentJCA
		// **CNG도 자산이다**(pqcota v0.6.0). 여기서 걸러 내면 Windows 노드의 암호 자산이
		// 인벤토리에서 통째로 사라진다 — 없는 것과 못 본 것이 같은 얼굴이 되는 자리다.
		case commonv1.CryptoRuntime_CRYPTO_RUNTIME_WIN_CNG:
			rt = RuntimeCNG
			comp = ComponentCNG
		default:
			continue
		}
		out = append(out, Observed{
			Key:         AssetKey{NodeID: node, Runtime: rt, Component: comp},
			Evidence:    evidenceStr(f.GetEvidenceStrength()),
			FindingID:   f.GetId(),
			Path:        path,
			Fingerprint: Fingerprint(f),
			JVMs:        jcareg.JVMsOf(f),
			appKeys:     append([]string(nil), f.GetAppKeys()...),
		})
	}
	return out
}

func evidenceStr(e commonv1.EvidenceStrength) string {
	switch e {
	case commonv1.EvidenceStrength_EVIDENCE_STRENGTH_CONFIRMED:
		return "confirmed"
	case commonv1.EvidenceStrength_EVIDENCE_STRENGTH_INFERRED_HIGH:
		return "inferred-high"
	case commonv1.EvidenceStrength_EVIDENCE_STRENGTH_INFERRED_LOW:
		return "inferred-low"
	default:
		return ""
	}
}

// normalizeComponent — 파일명에서 버전 접미사를 떼어 동일성을 맞춘다(선언 "libssl" ↔ 관측 "libssl.so.3").
// 단 벤더링 해시는 유지 → "libcrypto-fbc9a285.so.3" → "libcrypto-fbc9a285"(선언 "libcrypto"와 불일치=UNDECLARED).
func normalizeComponent(name string) string {
	if i := strings.Index(name, ".so"); i > 0 {
		return name[:i]
	}
	return name
}

// Fingerprint — 이 관측의 **내용** 지문. 동일성(`Finding.Id`)과 다른 것을 잰다.
//
// 상류의 id는 `sha256(노드|이름|런타임|fork)`라 **자산이 같으면 같다**. 그래서 버전이
// 오르고, 검출 방법이 바뀌고, 강화가 낸 `pqc_readiness`·`remediation_class`가 달라져도
// 값이 그대로다. 판정의 근거가 달라졌는데 id만 보면 그 사실을 알 수 없다.
//
// **재수집마다 흔들리는 것은 뺀다.** `derived_from_snapshot_id`는 돌릴 때마다 달라지므로
// 넣으면 관측이 그대로여도 매번 근거가 바뀐 것처럼 보이고, 그런 델타 큐는 아무도 읽지 않는다.
// `ruleset_version`도 뺀다 — 규칙 판은 세션이 따로 들고 가므로 여기 넣으면 두 번 센다.
// `id`는 동일성이고, 동일성은 근거가 아니라 식별자라 뺀다.
func Fingerprint(f *discoveryv1.Finding) string {
	if f == nil {
		return ""
	}
	c, ok := proto.Clone(f).(*discoveryv1.Finding)
	if !ok {
		return ""
	}
	c.Id, c.DerivedFromSnapshotId, c.RulesetVersion = "", "", ""
	// 정준 직렬화 — 맵이 없어 Deterministic이 순서를 고정한다. 이 값이 흔들리면
	// 같은 관측에 매번 델타가 걸린다.
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(c)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
