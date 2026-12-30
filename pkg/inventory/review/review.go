// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package review — 사람이 판정하는 세션의 파일 형식과 **확정 관문**.
//
// 명령에서 떼어 둔 것은 관문이 둘이 되면 안 되기 때문이다. `pqcaton-decide close`와
// 화면의 확정 버튼이 각자 관문을 들고 있으면 언젠가 한쪽만 고쳐지고, 그날 화면으로는
// 확정되는데 명령으로는 안 되는(또는 그 반대의) 계획이 생긴다.
//
// **파일 형식이 곧 감사 기록이다.** 화면이 생겨도 산출물은 파일이다 — 무엇을 근거로 무엇을
// 정했는지가 화면에서 사라지지 않는다.
package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/kernel/sign"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// Session — 사람이 편집하는 파일. **라이브러리 타입을 그대로 쓰지 않는다** — 편집하는
// 사람에게 필요한 것과 상태기계가 필요한 것이 다르다.
type Session struct {
	Note      string `json:"_how_to_read"`
	Scope     string `json:"scope"`
	Reviewer  string `json:"reviewer"`
	Signature string `json:"signature"`
	// PolicyDecisions — 정책 하나에 결론 하나. **이것이 기본 단위다**(§3.4) — 수천 대를
	// 한 건씩 보는 리뷰는 끝나지 않는다. 개별 항목의 Conclusion은 예외를 위한 자리다.
	PolicyDecisions map[string]string `json:"policy_decisions"`
	// RulesetVersion — 이 세션을 연 시점의 규칙 판. **여는 순간 박고 확정할 때 다시 찍지
	// 않는다.** 검토 도중 도구가 올라가도 실제 검토 근거가 보존되어야 하기 때문이다.
	RulesetVersion string `json:"ruleset_version,omitempty"`
	// ScopePolicyDigestV1 — 이 세션을 세울 때 **실제로 읽은** 자산 스코프 정책의 지문(scope.PolicyDigest). 정책 없이
	// 세웠으면 규칙 0개의 지문이다. 확정은 정책을 다시 읽어 이 값과 견주고, 같을 때만 그 지문을 계획과 영수증의 근거로
	// 쓴다(CheckScopePolicy). 세션 값만 믿으면 손으로 고친 지문을, 확정 때 준 정책만 믿으면 세션을 세울 때와 다른 파일을
	// 받아들인다. 비어 있으면 이 칸이 생기기 전의 파일이다. **빈 정책으로 읽지 않는다.**
	ScopePolicyDigestV1 string `json:"scope_policy_digest_v1,omitempty"`
	// PolicySource — 그 정책을 기록 저장소의 활성 정책에서 읽었으면 [PolicySourceActive](이슈 #15 결정 9). 파일의 정책이면 비어 있다. 활성
	// 정책으로 판정한 세션을 기록 저장소 없이 확정하면 고정 기록이 남지 않으므로, 확정이 이 값을 보고 거절한다. 머지 세션은 언제나 활성
	// 정책이라 적지 않는다.
	PolicySource string `json:"policy_source,omitempty"`
	// Org — 이 기계를 스캔한 세션의 조직. 그 세션의 Scope는 이름표라 조직을 담지 못한다. 다른 세션은 Scope(`org://…`)가 조직이고 이 칸은
	// 비어 있다. 읽을 때는 [Session.OrgName]을 쓴다.
	Org string `json:"org,omitempty"`
	// SessionID — 이 세션의 동일성. **열 때 만들고, 다시 열어도 그대로다.** 계약으로 나가는 계획의
	// id가 이 값을 담고 판정 원장 행도 이 값을 들고 가서, 계획에서 원장으로 되짚는 식별자가 된다.
	// 「어느 계획 사건인가」를 답하는 값이라 내용 해시가 아니다 — 같은 내용이 두 번 승인·실행될
	// 수 있고, 그때 감사 기록이 겹치면 안 된다. 근거 해시([BasisOf])에는 넣지 않는다 — 동일성이지
	// 판정의 근거가 아니다.
	SessionID string `json:"session_id,omitempty"`
	Items     []Item `json:"items"`
	// Autopass — 기계가 답한 항목(CONFIRMED + 고신뢰). **판정을 다시 받지 않지만 계획에는 들어갈 수
	// 있다.** 자동통과는 「사람이 볼 필요가 없다」이지 「바꿀 필요가 없다」가 아니다 - 선언과 맞고
	// 확인된 자산이야말로 가장 자연스러운 조치 대상이다. Item과 같은 형이라 계획 칸을 든다.
	// 결론 칸은 쓰지 않는다.
	Autopass []Item `json:"autopass_candidates"`
	// LegacyAutopass — 옛 빌드가 남긴 식별자 문자열. **표시용이고 계획에 넣을 수 없다.** ID 밖에
	// 없어 노드·근거·관리 판정을 복원할 방법이 없고, 빈 칸을 채워 일반 항목으로 올리면 사람이 새
	// 후보로 읽는다. 관측에서 같은 ID를 찾으면 Carry가 치환한다. 이름을 새로 둔 것은 같은 이름에
	// 두 형을 허용하면 읽는 코드가 형을 살펴야 하고 그 분기는 한 번 쓰면 지워지지 않기 때문이다.
	LegacyAutopass []string `json:"autopass_candidates_legacy,omitempty"`
	// PreviousPolicyDecisions — 규칙 전환 회차가 옛 세션에서 옮겨 온 정책 결론. **참고값이다**: 현재 결론
	// (PolicyDecisions)은 비어 있고, 사람이 정책마다 다시 채택해야 현재 값이 된다([AdoptPolicy]).
	PreviousPolicyDecisions map[string]string `json:"previous_policy_decisions,omitempty"`
	// RulesetChange — 이 세션이 규칙 전환 회차로 열렸으면 그 기록. 화면이 보고서를 찾고 머리에 알린다.
	RulesetChange *RulesetChangeRef `json:"ruleset_change,omitempty"`
	// ScopeChange — 이 세션이 정책 회차(기준선 · 전환)로 열렸으면 그 기록.
	ScopeChange *ScopeChangeRef `json:"scope_change,omitempty"`
	// MergeChange — 이 세션이 입력 전환 회차(결과 폴더 → 머지)로 열렸으면 그 기록.
	MergeChange *MergeChangeRef `json:"merge_change,omitempty"`
	// Merge — 머지 기반으로 연 세션이면 그 기록(설계안 5.11). 없으면 결과 폴더 · 이 기계 스캔으로 연 세션이고, 동작은 전과
	// 같다. 있으면 확정이 머지를 다시 만들어 이 값과 견준다([MergeRef]).
	Merge *MergeRef `json:"merge,omitempty"`
}

// RulesetChangeRef — 규칙 전환 회차의 기록. 보고서는 세션 파일과 같은 폴더의 그 이름이다.
type RulesetChangeRef struct {
	FromSessionID string `json:"from_session_id"`
	FromRuleset   string `json:"from_ruleset"`
	Report        string `json:"report"`
	Archive       string `json:"archive,omitempty"`
}

// Previous — 규칙 전환 회차가 옛 세션의 같은 항목에서 옮겨 온 사람의 값. **참고값이다**: 현재 칸(결론 · 계획 칸)은
// 비어 있고, 사람이 [Adopt]로 다시 채택해야 현재 값이 된다. 옛 근거는 다른 규칙으로 셈한 것이라 그대로 옮기면 사람이
// 본 적 없는 근거가 판정된 것이 된다.
type Previous struct {
	SessionID              string   `json:"session_id"`
	RulesetVersion         string   `json:"ruleset_version"`
	Conclusion             string   `json:"conclusion,omitempty"`
	Plan                   bool     `json:"include_in_plan,omitempty"`
	Level                  string   `json:"deploy_level,omitempty"`
	FIPS                   bool     `json:"fips_required,omitempty"`
	Kind                   string   `json:"remediation_kind,omitempty"`
	TargetAlgorithm        string   `json:"target_algorithm,omitempty"`
	Config                 string   `json:"config_artifact,omitempty"`
	RollbackNote           string   `json:"rollback_note,omitempty"`
	Pre                    string   `json:"activation_pre,omitempty"`
	Activate               string   `json:"activation_activate,omitempty"`
	Deactivate             string   `json:"activation_deactivate,omitempty"`
	Restart                string   `json:"activation_restart,omitempty"`
	InstallationsConfirmed []string `json:"installations_confirmed,omitempty"`
	PerInstallation        bool     `json:"per_installation_actions,omitempty"`
	ProviderClass          string   `json:"provider_class,omitempty"`
}

// Item — 판정 대상 하나.
type Item struct {
	ID string `json:"id"`
	// Node · Runtime — **id에서 되찾지 않고 여기 적어 둔다.** 노드가 `host://local` 같은
	// URI면 `/`로 쪼개 복원할 수 없다 — 조치가 엉뚱한 노드를 겨누고, 런타임이 비어
	// 기본값으로 표시 없이 떨어진다. 대조할 때 이미 알던 값이므로 그대로 들고 간다.
	Node    string `json:"node"`
	Runtime string `json:"runtime"`
	// FindingID — 이 항목을 낸 관측의 id. **조치의 근거로 상류까지 간다**(계약의 `finding_id`).
	// 사람이 채우는 자리가 아니라 대조가 들고 온 사실이다. UNOBSERVED는 관측이 없어 빈다.
	FindingID string `json:"finding_id,omitempty"`
	// Fingerprint — 근거 관측의 **내용** 지문(`reconcile.Fingerprint`). 사람이 채우는 자리가
	// 아니라 대조가 들고 온 사실이다. `finding_id`는 자산이 같으면 같으므로, 버전이 오르거나
	// 강화 판정이 달라진 것을 id로는 알 수 없다 — 그 자리를 이 값이 맡는다.
	Fingerprint string `json:"evidence_fingerprint,omitempty"`
	// Sources — 근거 전부. 같은 자산을 원천 노드 여럿이 봤으면 여럿이고 주 근거가 앞이다
	// (`FindingID`·`Fingerprint`는 주 근거의 것). 계약의 `evidence_sources`로 나간다. 근거 해시에는
	// 정렬된 (finding, 지문, 원천 노드) 묶음이 들어간다 — 주 근거만 보면 보조 근거가 바뀌어도 판정
	// 서명이 살아남는다. 스냅샷 지문은 근거 해시에 넣지 않는다 — 위치이지 근거가 아니다.
	Sources []EvidenceSource `json:"evidence_sources,omitempty"`
	// Managed — 관리 축(대조의 ManagedState). **세션 파일에 적는다.** BasisOf가 이 값을 덮고,
	// 계획 차단이 이 값을 본다. 파일에 없으면 다시 열 때 사라져, 해시가 관리 판정을 덮지 못하고
	// 손으로 고친 파일을 막을 수도 없다. 옛 파일(v2 이하)에는 이 칸이 없다 - 큐에 오른 항목은
	// 전부 관리 대상이었으므로 빈 값을 MANAGED로 읽는다.
	Managed string `json:"managed,omitempty"`
	// ExcludedSources — 정책이 뺀 근거. **계약으로 나가지 않는다**(형이 다르다). 해시에는 들어간다 -
	// 근거 구성이 바뀌면 서명이 무효가 돼야 하기 때문이다.
	ExcludedSources []ExcludedSource `json:"excluded_sources,omitempty"`
	// Policy — 같은 정책의 항목은 한 번에 판정한다(§3.4).
	Policy string  `json:"policy"`
	State  string  `json:"state"`
	Conf   float64 `json:"confidence"`
	// ConfEvaluated — Conf가 잰 값인가. 거짓이면 UNOBSERVED의 상태 기본값 같은 것이다. 옛 파일(v2
	// 이하)에는 이 칸이 없어 거짓으로 읽히는데, 그 판에는 미평가라는 개념이 없었으므로 규칙 판을
	// 보고 참으로 읽는다([Item.ConfidenceEvaluated]).
	ConfEvaluated bool `json:"confidence_evaluated,omitempty"`
	// Mandatory — 이 항목은 결론 없이 확정할 수 없다(§3.3②).
	Mandatory bool `json:"mandatory"`
	// Rescan — UNOBSERVED인데 커버리지 갭으로 설명된다. **「없다」가 아니라 「못 봤다」**이므로
	// 재수집이 먼저다(§2.6).
	Rescan bool `json:"rescan_candidate,omitempty"`
	// Unconfirmed — 머지 기반 세션에서만: 선언 자산을 지난 결과에서는 검출했지만 최근 결과에서 확인하지 못한 이유.
	// 상태는 UNOBSERVED 그대로다. 근거 계산식 merge-v1의 입력이다.
	Unconfirmed []string `json:"unconfirmed,omitempty"`
	// Removals — 머지 기반 세션에서만: 이 자산의 머지 항목에 걸린 유효한 제거 기록의 순번. 근거 계산식 merge-v1의 입력이다.
	Removals []int64 `json:"removals,omitempty"`

	// ── 사람이 채우는 자리 ──
	Conclusion string `json:"conclusion"`
	Plan       bool   `json:"include_in_plan"`
	Level      string `json:"deploy_level,omitempty"` // L1 | L2 | L3
	FIPS       bool   `json:"fips_required,omitempty"`
	// Kind — 조치 종류. 계약의 통제 어휘다(`REMEDIATION_KIND_*`). **비우면 확정되지 않는다.**
	Kind string `json:"remediation_kind,omitempty"`
	// TargetAlgorithm — 무엇으로 바꾸는가. 비우면 상류가 낸 config 조각의 `Groups` 줄이 주석으로
	// 나가 **배치해도 아무것도 켜지지 않는다.** 도구가 고르지 않는 값이라 사람이 적는다.
	TargetAlgorithm string `json:"target_algorithm,omitempty"`
	// Config — provider 설정 조각. **도구가 지어내지 않는다.** L3의 JCA provider 주입에는 반드시 있어야 한다([RequireJCAPlace]).
	Config string `json:"config_artifact,omitempty"`
	// ProviderClass — JCA provider의 등록 클래스(FQCN). 비우면 이름에서 아는 클래스를 계획에 적는다. JCA 주입이 아니면 쓰지 않는다.
	ProviderClass string `json:"provider_class,omitempty"`
	// JCAPlaceConfirmed — 「조각의 번호를 노드의 java.security와 견주었다」는 확인([JCAPlacement.Key]). 조각이나 관측한 provider 목록이
	// 바뀌면 값이 달라져 확인은 무효다.
	JCAPlaceConfirmed string `json:"jca_place_confirmed,omitempty"`
	// RollbackNote — 계약의 rollback_note. **계획 축의 값이다.** 전에는 판정 결론을 그대로 넣었는데,
	// 결론은 「어떻게 판정했나」이고 이것은 「어떻게 되돌리나」다. 자동통과 항목은 결론을 요구하지
	// 않으므로 결론에 기대면 빈 값이 계약으로 나간다. 옛 판(v2 이하)의 세션에서 비어 있으면 결론으로
	// 물러선다 - 그 자리에 있던 값이 실제로 되돌림 메모 구실을 해 왔다. v3부터 빈 값은 비우기로 한 것이다.
	RollbackNote string `json:"rollback_note,omitempty"`
	// InstallationsConfirmed — 「이 조치는 아래 설치 전부에 적용된다」를 사람이 확인한 그때의 설치 목록([Installations]).
	// **목록째 적는다.** 지금 목록과 다르면(재수집으로 설치가 늘거나 경로가 바뀌면) 확인은 무효다. 설치가 하나면 쓰지 않는다.
	InstallationsConfirmed []string `json:"installations_confirmed,omitempty"`
	// PerInstallation — 설치마다 다른 조치가 필요하다고 사람이 골랐다. **이 판은 그것을 표현하지 못한다**: 계획에 넣으면
	// 확정이 막힌다. 경로별 자산 키는 별도 판에서 다룬다.
	PerInstallation bool `json:"per_installation_actions,omitempty"`
	// Previous — 규칙 전환 회차가 옮겨 온 옛 값(참고값). 현재 값이 아니다.
	Previous *Previous `json:"previous,omitempty"`
	// 활성화 훅 — L3에서만 쓰인다. **도구가 추측하지 않는다**(상류 §2.5): 활성화 지점은 앱
	// 기동 방식에 달려 있어 관측으로 알 수 없다. 비면 상류가 무엇이 일어나지 않는지 알린다.
	Pre        string `json:"activation_pre,omitempty"`
	Activate   string `json:"activation_activate,omitempty"`
	Deactivate string `json:"activation_deactivate,omitempty"`
	Restart    string `json:"activation_restart,omitempty"`
}

// EvidenceSource — 근거 하나. 대조의 Source를 세션 파일에 적는 꼴이다.
type EvidenceSource struct {
	FindingID string `json:"finding_id"`
	// Path — 설치 경로. **계약으로 나가지 않는다**(계획의 근거에는 경로 칸이 없다). 세션 · 화면 · 보고서가 쓴다.
	Path        string `json:"path,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Evidence    string `json:"evidence,omitempty"`
	// JVMs — JCA 근거면 관측한 JVM과 provider 목록. 밀려날 provider의 추정에 쓴다. **계약으로 나가지 않고 근거 해시에도 들지 않는다.**
	// v0.45.0 전의 세션에는 없다.
	JVMs []jcareg.JVM `json:"jvms,omitempty"`
	// ManagementUnknown — 이 근거의 관리 여부를 그때 정책으로 확인할 수 없었다(이슈 #15). 머지 세션에만 있다. 관리 근거가 함께 있는
	// 항목은 MANAGED라 항목의 관리 축에는 드러나지 않으므로, 근거마다 적고 **근거 해시에 넣는다**.
	ManagementUnknown bool `json:"management_unknown,omitempty"`
	// 스냅샷 위치. 원천 노드는 봉투의 이름이라 항목의 Node(선언 이름)와 다를 수 있다.
	SourceNodeID    string `json:"source_node_id"`
	SnapshotDigest  string `json:"snapshot_digest"`
	SnapshotRuleset string `json:"snapshot_ruleset"`
	// SnapshotDigestV2 — 머지 근거의 스냅샷에 pqcota 이력이 저장한 v2 지문(v0.41.0). 있으면 계획이 v2 참조로 적는다. 결과 폴더
	// 세션과 v0.41.0 전의 세션, 상류 v0.29.0 전에 쓴 스냅샷에는 없다(그때는 v1 참조다). 근거 해시에 들지 않는다.
	SnapshotDigestV2 string `json:"snapshot_digest_v2,omitempty"`
	// 머지 근거면 그 근거를 낸 보존 기록(reconcile.EvidencePin). 확정한 판정의 근거를 되짚는 열쇠다([JudgedRefs]). **계약으로
	// 나가지 않고 근거 해시에도 들지 않는다**: 위치이지 근거가 아니다. 결과 폴더 세션과 v0.36.0 전의 머지 세션에는 없다.
	Result        string  `json:"source_result,omitempty"`
	ProcessingKey string  `json:"processing_key,omitempty"`
	Observations  []int64 `json:"observations,omitempty"`
}

// All — 이 세션의 항목 전부(Items + Autopass). **읽기 전용이다.**
//
// 돌려주는 것은 값의 복사본이므로 여기에 쓰면 세션은 바뀌지 않는다. 해시·비교·선택 수집처럼
// **읽는** 자리에만 쓴다. 값을 고치는 자리(Carry·화면 저장)는 [update]로 실제 컬렉션의 자리를
// 찾아 쓴다 - 복사본에 쓰면 쓰고 나서 아무 일도 일어나지 않는 코드가 된다.
//
// **판정 생성·결론 검사·판정 원장은 이 함수를 쓰지 않는다.** 그 자리는 Items만 본다 - 자동통과는
// 판정을 다시 받지 않는다. 여기에 넣으면 결론을 요구하게 된다.
func All(sf Session) []Item {
	out := make([]Item, 0, len(sf.Items)+len(sf.Autopass))
	out = append(out, sf.Items...)
	out = append(out, sf.Autopass...)
	return out
}

// Selected — 계획에 고른 것(Plan=true). 리뷰 항목과 자동통과 양쪽에서. 읽기 전용이다.
func Selected(sf Session) []Item {
	var out []Item
	for _, it := range All(sf) {
		if it.Plan {
			out = append(out, it)
		}
	}
	return out
}

// update — ID로 실제 컬렉션의 자리를 찾아 그 항목을 고친다. 찾았으면 참이다.
func update(sf *Session, id string, fn func(*Item)) bool {
	for i := range sf.Items {
		if sf.Items[i].ID == id {
			fn(&sf.Items[i])
			return true
		}
	}
	for i := range sf.Autopass {
		if sf.Autopass[i].ID == id {
			fn(&sf.Autopass[i])
			return true
		}
	}
	return false
}

// checkNoDuplicateIDs — 한 자산은 한 컬렉션에만 있다. 양쪽에 같은 ID가 있으면 대조의 결함이므로
// 오류로 중단한다 - 그대로 두면 Carry가 한쪽에만 쓰고 다른 쪽이 그것을 덮는다.
func checkNoDuplicateIDs(sf Session) error {
	seen := map[string]string{}
	for _, it := range sf.Items {
		seen[it.ID] = "items"
	}
	for _, it := range sf.Autopass {
		if where, dup := seen[it.ID]; dup {
			return fmt.Errorf("item %s appears in both %s and autopass_candidates — one asset belongs in exactly one of them", it.ID, where)
		}
	}
	return nil
}

// ExcludedSource — 정책이 뺀 근거 하나. 대조의 ExcludedSource를 세션 파일에 적는 꼴이다.
// **EvidenceSource와 형이 다르다** - 계약 변환(evidenceOf)이 이 값을 받지 못한다. 스냅샷 위치가
// 없는 것은 이 finding이 중앙 이력에 없기 때문이다.
type ExcludedSource struct {
	FindingID    string   `json:"finding_id"`
	Fingerprint  string   `json:"fingerprint"`
	Evidence     string   `json:"evidence,omitempty"`
	SourceNodeID string   `json:"source_node_id"`
	AppKeys      []string `json:"app_keys,omitempty"`
	// 머지 근거면 그 보존 기록([EvidenceSource]와 같다).
	Result        string  `json:"source_result,omitempty"`
	ProcessingKey string  `json:"processing_key,omitempty"`
	Observations  []int64 `json:"observations,omitempty"`
}

// ExcludedSourcesOf — 대조 결과의 제외 근거를 세션 항목의 꼴로. SourcesOf와 짝이다.
func ExcludedSourcesOf(r reconcile.Reconciled) []ExcludedSource {
	out := make([]ExcludedSource, 0, len(r.ExcludedSources))
	for _, x := range r.ExcludedSources {
		e := ExcludedSource{FindingID: x.FindingID, Fingerprint: x.Fingerprint, Evidence: x.Evidence,
			SourceNodeID: x.SourceNodeID, AppKeys: append([]string(nil), x.AppKeys...)}
		if p := x.Pin; p != nil {
			e.Result, e.ProcessingKey, e.Observations = p.Result, p.ProcessingKey, slices.Clone(p.Observations)
		}
		out = append(out, e)
	}
	return out
}

// ItemOf — 대조 결과 하나를 세션 항목으로. **항목을 만드는 자리는 여기 하나다.** 명령과 화면이
// 따로 만들면 한쪽만 칸을 더하는 날이 오고, 그날 그 칸은 한쪽 세션 파일에만 있다.
func ItemOf(r reconcile.Reconciled, mandatory bool) Item {
	return Item{
		ID: Key(r.Key), Policy: PolicyOf(r.Key),
		Node: r.Key.NodeID, Runtime: r.Key.Runtime,
		FindingID: r.FindingID, Fingerprint: r.Fingerprint, Sources: SourcesOf(r),
		Managed: string(r.Managed), ExcludedSources: ExcludedSourcesOf(r),
		// 위임 수준은 **실제 값으로 저장한다.** 화면에만 기본으로 보여 주고 비워 두면
		// 검토자가 고르지 않은 값이 나중에 기본값으로 채워지고, 그 결과에 승인 서명이
		// 붙는다. 저장해 두면 검토자에게 보이고 승인 대상에 들어간다. 바꾸는 것은 화면에서 한다.
		Level: "L2",
		State: string(r.State), Conf: r.Confidence, ConfEvaluated: r.ConfidenceEvaluated,
		Mandatory: mandatory, Rescan: r.RescanCandidate,
		Unconfirmed: r.Unconfirmed, Removals: r.Removals,
	}
}

// ManagedOf — 항목의 관리 축. 옛 파일(빈 값)은 MANAGED다 - 그 판에서 큐에 오른 항목은 전부
// 관리 대상이었다.
func ManagedOf(it Item) reconcile.ManagedState {
	if it.Managed == "" {
		return reconcile.Managed
	}
	return reconcile.ManagedState(it.Managed)
}

// ConfidenceEvaluated — 항목의 신뢰도가 잰 값인가. 규칙 판이 v2 이하이면 칸의 부재를 평가됨으로
// 읽는다 - 그 판에는 미평가라는 개념이 없었다. v3부터는 칸의 값 그대로다.
func ConfidenceEvaluated(it Item, rulesetVersion string) bool {
	if it.ConfEvaluated {
		return true
	}
	return !rulesetAtLeastV3(rulesetVersion)
}

// SourcesOf — 대조 결과의 근거를 세션 항목의 꼴로 옮긴다.
func SourcesOf(r reconcile.Reconciled) []EvidenceSource {
	out := make([]EvidenceSource, 0, len(r.Sources))
	for _, s := range r.Sources {
		e := EvidenceSource{FindingID: s.FindingID, Path: s.Path, Fingerprint: s.Fingerprint, Evidence: s.Evidence,
			JVMs: s.JVMs, ManagementUnknown: s.ManagementUnknown, SourceNodeID: s.Snapshot.SourceNodeID, SnapshotDigest: s.Snapshot.Digest, SnapshotRuleset: s.Snapshot.RulesetVersion}
		if p := s.Snapshot.Pin; p != nil {
			e.Result, e.ProcessingKey, e.Observations = p.Result, p.ProcessingKey, slices.Clone(p.Observations)
			// 머지 근거의 v2는 이력이 저장한 값이다. 결과 폴더의 v2는 내용으로 계산한 값이라 상류가 그 값으로 찾을 수 있는지 모른다.
			e.SnapshotDigestV2 = s.Snapshot.DigestV2
		}
		out = append(out, e)
	}
	return out
}

// RulesetVersion — **이 판정의 근거가 된 규칙 판.** 상류의 강화 규칙과 이 리포의 대조·계획
// 규칙을 합친 것이다. 파생 결과를 바꿀 수 있는 규칙이 어느 쪽에서든 바뀌면 값이 달라진다.
//
// **릴리스 버전과 같지 않다.** 화면을 고치거나 문구를 다듬는다고 같은 관측에서 다른 판정이
// 나오지 않는다. 반대로 대조 규칙이나 계획 변환이 바뀌면, 릴리스를 내지 않아도 이 값은 올라야
// 한다 — 그때 옛 판정의 근거가 지금 규칙과 다르다는 사실이 이 문자열로 드러난다.
//
// **사용자가 입력하지 않는다.** 도구가 부여하고, 세션을 **열 때** 넣어 둔다(확정할 때가 아니다).
// 검토 도중 도구가 올라가도 실제로 검토한 근거가 그대로 남아야 하기 때문이다.
//
// v2 — 주 근거를 입력 순서가 아니라 가장 강한 증거로 고르고, 계약 변환이 근거 여럿을 낸다. 같은 관측에서
// 다른 판정·다른 계획이 나오므로 올렸다. 상류도 같은 이유(병합 규칙)로 v2다.
//
// v3 — 판정 축과 계획 축, 대조 축과 관리 축을 나눴다. 자동통과 자산이 계획에 들어올 수 있고, 정책이
// 뺀 선언 자산이 리뷰 큐에서 빠진다 - 같은 관측에서 다른 계획이 나온다. 근거 해시가 관리 판정·제외
// 근거·미평가 여부를 덮으므로 **v3으로 다시 열어 Carry한 세션의 서명은 무효**다. 저장된 옛 세션을
// 그대로 확정하면 서명은 살아 있고 경고만 난다([Finalize]) - 검토 중인 세션이 도구 교체로 버려지면
// 사람이 한 일이 사라진다.
//
// v4 — JCA provider 주입의 등록 클래스를 계획에 적는다(이슈 #19). v3 세션이 만드는 계획에는 채우지 않는다: 이미 확정한 계획과
// 견줄 수 있어야 한다.
const RulesetVersion = normalize.RulesetVersion + "+pqcaton-plan/v4"

// ErrRulesetChanged — 세션을 연 때의 상류 규칙 판(`pqcota-enrich/…`)이 지금 도구와 다르다.
//
// **계획 규칙 판이 낮은 것과 다르다.** 그쪽은 이 리포의 대조 · 계획 규칙만 바뀐 것이라 근거의 자리는 그대로이고, 경고만
// 한다. 상류 규칙 판이 바뀌면 자산 ID와 스냅샷 지문이 달라져, 옛 세션의 근거는 지금 상류 이력에서 찾히지 않는다.
// 그 세션으로 낸 계획은 한 계획 안에 두 규칙 판을 섞는다. 그래서 막는다. 세션 파일은 그대로 남으므로 막아도 사람이
// 한 일이 버려지지 않는다.
var ErrRulesetChanged = errors.New("ruleset changed")

// RulesetChanged — [ErrRulesetChanged]에 두 판을 싣는다. 명령이 읽는 영어 문장이다.
type RulesetChanged struct{ Session, Tool string }

func (e *RulesetChanged) Error() string {
	was := "under " + e.Session
	if e.Session == "" {
		was = "by an older build that recorded no ruleset_version"
	}
	return fmt.Sprintf("this session was opened %s, but the tool now runs %s: the upstream ruleset differs, "+
		"so its evidence cannot be found in the current upstream history. Nothing was saved or finalized. "+
		"Moving a session to the current rules (a new round) is still being built for v0.25.0; until then use pqcaton v0.24.1", was, e.Tool)
}

func (e *RulesetChanged) Unwrap() error { return ErrRulesetChanged }

// ErrScopeChanged — 저장된 세션의 자산 스코프 정책 지문이 지금 활성 정책과 다르거나 없다. 저장 · 확정하지 않는다.
var ErrScopeChanged = errors.New("asset-scope policy changed")

// 정책 잠금의 종류.
const (
	// ScopeLockBaseline — 세션에 정책 지문이 없다(이 판보다 먼저 만든 세션). 운영자가 지금 정책을 기준선으로 채택하는
	// 기준선 회차로 넘어간다.
	ScopeLockBaseline = "baseline"
	// ScopeLockUnactivated — 세션의 지문과 지금 정책이 다르다. 확정하지 않은 세션은 재검토로 잇고, 확정한 세션의 계획은 옛 정책의
	// 것이라 서명 · 생성하지 않는다.
	ScopeLockUnactivated = "unactivated"
)

// ScopeChanged — [ErrScopeChanged]에 종류와 두 지문을 싣는다. 명령이 읽는 영어 문장이다.
type ScopeChanged struct{ Lock, Session, Active string }

func (e *ScopeChanged) Error() string {
	if e.Lock == ScopeLockBaseline {
		return "this session records no asset-scope policy (it was made before v0.26.0). Nothing was saved or finalized. " +
			"Adopt the current policy as the baseline in a new round, after loading the results into pqcota without -scope-assets (the round reconciles the pqcota history first)"
	}
	return fmt.Sprintf("this session was judged under %s, but the asset-scope policy is now %s. "+
		"Nothing was saved or finalized. Rereview the session under it (pqcaton-decide rereview), or give the previous policy file if it was changed by mistake", e.Session, e.Active)
}

func (e *ScopeChanged) Unwrap() error { return ErrScopeChanged }

// ScopeLock — 저장된 세션 sf를 지금 정책(지문 active)으로 이어 쓸 수 있는가. 되면 빈 값이다. 지문이
// 다르면 언제나 ScopeLockUnactivated다.
func ScopeLock(sf Session, active string) string {
	switch {
	case sf.ScopePolicyDigestV1 == "":
		return ScopeLockBaseline
	case sf.ScopePolicyDigestV1 != active:
		return ScopeLockUnactivated
	}
	return ""
}

// UpstreamRuleset — 결합 판에서 상류 쪽(`pqcota-enrich/…`)을 꺼낸다. 계획 규칙 판이 붙어 있지 않으면 통째로 상류 판이다.
func UpstreamRuleset(rulesetVersion string) string {
	if i := strings.LastIndex(rulesetVersion, "+pqcaton-plan/v"); i >= 0 {
		return rulesetVersion[:i]
	}
	return rulesetVersion
}

// planRulesetNumber — 결합 판 문자열에서 이 리포의 계획 규칙 판 번호를 꺼낸다. 없거나 못 읽으면
// 0이다(옛 빌드가 연 세션, 또는 규칙 판을 안 적은 것).
func planRulesetNumber(rulesetVersion string) int {
	const tag = "+pqcaton-plan/v"
	i := strings.LastIndex(rulesetVersion, tag)
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(rulesetVersion[i+len(tag):])
	if err != nil {
		return 0
	}
	return n
}

// rulesetAtLeastV3 — 이 세션이 v3 이후 규칙으로 열렸나. 세션 파일의 옛 칸(관리 축 · 미평가 ·
// 되돌림 메모)을 어떻게 읽을지가 여기에 달린다. **세션이 들고 있는 규칙 판을 본다** - 지금 실행
// 파일의 상수가 아니다. 검토 도중 도구가 올라갈 수 있다.
func rulesetAtLeastV3(rulesetVersion string) bool { return planRulesetNumber(rulesetVersion) >= 3 }

// rulesetAtLeastV4 — 이 세션의 계획에 JCA 등록 클래스를 채우나.
func rulesetAtLeastV4(rulesetVersion string) bool { return planRulesetNumber(rulesetVersion) >= 4 }

// NewSessionID — 세션을 **열 때** 한 번 만든다. UUID v4다. 표준 라이브러리만 쓴다 — 식별자
// 하나를 위해 의존성을 들이지 않는다.
//
// 세션을 다시 열면 [Carry]가 앞 세션의 것을 옮기므로 새로 만들지 않는다. 새 세션이면 내용이
// 같아도 다른 값이다.
func NewSessionID() string { return decision.NewSessionID() }

// Note — 세션 파일 첫 줄에 적히는 사용법.
const Note = "Write one conclusion per policy under policy_decisions and every item in that " +
	"policy is judged at once (recommended). Use an item's own conclusion only for exceptions. " +
	"Fill in reviewer and signature (both are required; blank or spaces only is empty), then feed this to `pqcaton-decide close`. " +
	"Set include_in_plan to true for items that go into the finalized plan — each of those also needs " +
	"deploy_level and remediation_kind chosen, target_algorithm when the kind delivers through config, " +
	"and the activation hooks when the level is L3. New items start at deploy_level L2 for you to confirm " +
	"or change; nothing else is filled in, and nothing empty is corrected at finalize time. Your signature " +
	"here records who judged; it is not the execution approval. The plan goes out as IN_REVIEW and " +
	"`pqcota-approve` (upstream, with the approver's own key) raises it to FINALIZED. That approval " +
	"covers every field, so a silent default would put an approver's name on a decision nobody made."

// Load — 세션 파일을 읽는다.
func Load(path string) (Session, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Session{}, err
	}
	return Decode(raw)
}

// sessionWire — 세션 파일의 표면. autopass_candidates가 판에 따라 객체 배열이거나 문자열 배열이라,
// 형을 정하지 않고 먼저 받는다. **Session에 직접 붙이지 않는다** - 형이 안 맞으면 Unmarshal이
// 그 자리에서 실패해 변환 코드에 닿지 못한다. 나머지 칸은 Session을 그대로 판다.
type sessionWire struct {
	Session
	Autopass json.RawMessage `json:"autopass_candidates"`
}

// Decode — 세션 파일의 바이트를 읽는다. 옛 형식의 자동통과 목록(문자열 배열)은 **표시용으로
// 보존**하고 계획에는 넣지 못하게 둔다 - ID 밖에 없어 노드·근거·관리 판정을 복원할 수 없고,
// 빈 칸을 채워 일반 항목으로 올리면 사람이 새 후보로 읽는다. 모르는 형식은 오류로 중단한다 -
// 「모르니 비워 둔다」로 넘기면 사람이 검토한 목록이 표시 없이 사라진다.
func Decode(raw []byte) (Session, error) {
	var w sessionWire
	if err := json.Unmarshal(raw, &w); err != nil {
		return Session{}, fmt.Errorf("session file: %w", err)
	}
	sf := w.Session
	sf.Autopass = nil
	if err := checkMergeRef(sf); err != nil {
		return Session{}, err
	}
	if len(w.Autopass) == 0 || string(w.Autopass) == "null" {
		return sf, nil
	}
	var items []Item
	if err := json.Unmarshal(w.Autopass, &items); err == nil {
		sf.Autopass = items
		return sf, nil
	}
	var legacy []string
	if err := json.Unmarshal(w.Autopass, &legacy); err != nil {
		return Session{}, fmt.Errorf("session file: autopass_candidates is neither a list of items nor a list of ids: %w", err)
	}
	sf.LegacyAutopass = append(sf.LegacyAutopass, legacy...)
	return sf, nil
}

// Save — 세션 파일을 쓴다. 화면이 판정을 채워 넣는 자리다.
//
// **덮어쓰되 형식은 그대로다.** 화면으로 채운 파일을 명령이 그대로 읽을 수 있어야 한다 —
// 아니면 두 길이 어긋난다.
func Save(path string, sf Session) error {
	raw, err := Encode(sf)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// Encode — 세션 파일의 바이트. Save가 쓰는 것과 같다.
func Encode(sf Session) ([]byte, error) {
	raw, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// Result — 확정이 통과한 결과.
type Result struct {
	Plan *provisioningv1.FinalizedPlan
	// Decided — 실제로 판정된 항목의 결론. 정책 일괄로 붙은 것도 들어온다.
	Decided map[string]string
	// Batched — 정책별 일괄 판정 건수. 무엇이 한 번에 정해졌는지 사람에게 보여 주는 값이다.
	Batched map[string]int
	Scope   string
}

// Finalize — **이 리포에서 반드시 거쳐야 하는 관문**(§3.7).
//
// 필수 항목의 결론과 승인 서명이 모두 있어야 통과한다. 통과하지 못하면 왜 안 되는지
// [Pending]이 알린다 — 무엇을 더 채워야 하는지 모르면 사람은 파일도 화면도 고칠 수 없다.
//
// **명령과 화면이 이 함수 하나를 쓴다.** 관문이 둘이면 언젠가 한쪽만 고쳐진다.
func Finalize(sf Session) (*Result, error) { return finalize(sf, true) }

// finalize — strict가 거짓이면 지문용 관문([decision.Session.FinalizeForDigest])을 지난다.
func finalize(sf Session, strict bool) (*Result, error) {
	items := make([]decision.Item, 0, len(sf.Items))
	for _, it := range sf.Items {
		items = append(items, decision.Item{ID: it.ID, Policy: it.Policy, Mandatory: it.Mandatory})
	}
	s := decision.NewSession(sf.Scope, items)
	if err := s.StartReview(); err != nil {
		return nil, err
	}

	batched := map[string]int{}
	// **정책이 먼저다**(§3.4). 개별 결론은 그 뒤에 얹혀 예외를 만든다.
	for pol, c := range sf.PolicyDecisions {
		if strings.TrimSpace(c) != "" {
			if n := s.DecidePolicy(pol, c); n > 0 {
				batched[pol] = n
			}
		}
	}
	for _, it := range sf.Items {
		if strings.TrimSpace(it.Conclusion) != "" {
			s.Decide(it.ID, it.Conclusion)
		}
	}
	if sf.Reviewer != "" || sf.Signature != "" {
		s.Sign(sf.Reviewer, sf.Signature)
	}
	gate := s.Finalize
	if !strict {
		gate = s.FinalizeForDigest
	}
	if err := gate(); err != nil {
		return nil, &decision.NotFinalized{Err: err, Missing: Pending(sf)}
	}

	// **계획은 리뷰 항목과 자동통과 양쪽에서 고른다.** 판정은 위에서 Items만 봤다 - 자동통과는
	// 판정을 다시 받지 않는다. 계획에 넣는 문턱(RequireNode·RequireDecisions)은 양쪽에 같은 것 하나다.
	if err := checkNoDuplicateIDs(sf); err != nil {
		return nil, err
	}
	plan := make([]decision.PlanItem, 0)
	picked := make([]Item, 0)
	for _, it := range Selected(sf) {
		if err := RequireNode(it); err != nil {
			return nil, err
		}
		if err := RequireDecisions(it); err != nil {
			return nil, err
		}
		if err := requireSnapshots(sf, it); err != nil {
			return nil, err
		}
		if strict {
			if err := RequireJCAPlace(it); err != nil {
				return nil, err
			}
			for _, n := range jcaNotes(it) {
				fmt.Fprintln(os.Stderr, "note: "+n)
			}
		}
		plan = append(plan, decision.PlanItem{
			NodeID: it.Node, RemediationClass: it.Conclusion,
			DeployAutomationLevel: it.Level,
			ProviderChoice:        decision.RouteProvider(it.Runtime, it.FIPS),
		})
		picked = append(picked, it)
	}
	// 옛 목록의 항목은 계획에 넣을 수 없다. 파일을 고쳐 넣으려 해도 ID 뿐이라 여기까지 오지 않지만,
	// 그 목록이 남아 있는 세션에서 계획을 내는 것은 사람이 「저 후보들은?」을 물을 자리라 알린다.
	if len(sf.LegacyAutopass) > 0 {
		fmt.Fprintf(os.Stderr, "note: %d auto-pass candidate(s) from an older session are listed by id only and cannot be put in a plan — "+
			"reopen the session from the results (`pqcaton-decide open -results …`) to make them selectable\n", len(sf.LegacyAutopass))
	}
	// 규칙 판은 **세션이 들고 있던 것**을 쓴다. 여기서 지금 실행 파일의 것을 찍으면, 검토 도중
	// 도구가 올라갔을 때 실제로 검토한 근거가 아닌 판이 계획에 적힌다.
	if sf.RulesetVersion == "" {
		return nil, fmt.Errorf("this session records no ruleset_version — it was raised by an older build. " +
			"raise it again from the results (`pqcaton-decide open`) rather than stamping today's rules onto " +
			"a judgement made under rules we cannot name")
	}

	// 세션 id도 **세션이 들고 있던 것**을 쓴다. 없으면 옛 빌드가 연 세션이다. 여기서 새로
	// 찍으면 그 세션의 판정 원장 행들은 세션 id가 비어 있어 계획에서 되짚을 수 없다 —
	// 계획은 세션을 가리키는데 원장에는 그 세션이 없는 상태가 된다.
	if sf.SessionID == "" {
		return nil, fmt.Errorf("this session records no session_id — it was raised by an older build. " +
			"raise it again from the results (`pqcaton-decide open`) so its judgments and its plan " +
			"share one session id; finalizing it as-is would leave a plan nothing in the ledger points back to")
	}

	// **상류 규칙 판이 다르면 막는다**([ErrRulesetChanged]). 아래의 계획 규칙 판 경고보다 먼저 본다.
	if have, now := UpstreamRuleset(sf.RulesetVersion), UpstreamRuleset(RulesetVersion); have != now {
		return nil, &RulesetChanged{Session: sf.RulesetVersion, Tool: RulesetVersion}
	}

	// 규칙 판이 지금 도구보다 낮은 세션이다. 막지는 않는다 - 검토 중인 세션이 도구 교체로 버려지면
	// 사람이 한 일이 사라진다. 다만 그 세션의 근거 해시는 옛 규칙으로 계산됐고 서명도 그것을 덮은
	// 것이라, 무엇으로 판정됐는지를 값으로 알린다.
	if have, now := planRulesetNumber(sf.RulesetVersion), planRulesetNumber(RulesetVersion); have < now {
		fmt.Fprintf(os.Stderr, "warning: this session was judged under %s; the tool now runs %s. "+
			"Its basis hashes and signature are the old rules' — reopen it from the results to judge under the current rules\n",
			sf.RulesetVersion, RulesetVersion)
	}

	// **관문은 여기다.** 판정이 끝나지 않은 세션에서는 계획 자체가 만들어지지 않는다.
	p, err := decision.BuildPlan(s, plan)
	if err != nil {
		return nil, err
	}
	if err := decision.ReadyForApproval(p); err != nil {
		return nil, err
	}
	out, err := ToContract(p, picked, sf.RulesetVersion, sf.SessionID)
	if err != nil {
		return nil, err
	}
	return &Result{Plan: out, Decided: decidedOf(s), Batched: batched, Scope: p.Scope}, nil
}

// Pending — 무엇이 남았는지. 「안 된다」만 말하면 사람은 고칠 수 없다.
func Pending(sf Session) []decision.Missing {
	out := decision.Approval(sf.Reviewer, sf.Signature)
	for _, it := range sf.Items {
		if it.Mandatory && strings.TrimSpace(it.Conclusion) == "" &&
			strings.TrimSpace(sf.PolicyDecisions[it.Policy]) == "" {
			out = append(out, decision.Missing{
				Code: decision.MissingConclusion, Subject: it.ID, Detail: it.State,
			})
		}
	}
	// 계획 칸은 **고른 것만** 본다. 자동통과에는 결론을 요구하지 않는다.
	for _, it := range Selected(sf) {
		err := RequireDecisions(it)
		if err == nil {
			err = requireSnapshots(sf, it)
		}
		if err == nil {
			err = RequireJCAPlace(it)
		}
		if err != nil {
			out = append(out, decision.Missing{Code: decision.MissingPlanField, Subject: it.ID, Detail: err.Error(),
				Reason: planReason(err)})
		}
	}
	return out
}

// RequireNode — **지어내지 않고 중단한다.** node가 비면 겨눌 곳을 모르는 것이고, 빈 채로
// 내보내면 pqcota가 이름 없는 노드에 조치를 건다. v0.1.0이 낸 세션 파일이 여기 걸린다.
func RequireNode(it Item) error {
	if it.Node == "" {
		return fmt.Errorf("item %s has no node — this is a v0.1.0 format session. "+
			"run `pqcaton-decide open` again, or give the screen -results and let it raise a new one", it.ID)
	}
	return nil
}

// RequireDecisions — 계획에 넣는 항목이 **검토자가 골랐어야 할 것을 다 골랐는지** 본다.
//
// pqcaton은 승인·확정 계층이다. 여기서 비운 값을 기본값으로 채우면 사용자가 하지 않은 정책
// 결정을 도구가 대신 내리고 **그 결과에 승인 서명이 붙는다.** 서명은 조치의 내용을 덮으므로,
// 승인자는 자기가 고르지 않은 수준과 조치에 책임을 지게 된다.
//
// 상류(pqcota)도 빈칸을 이름으로 알리고 종료 상태 3으로 끝내지만, 그것은 **직접 쓴 계획을 위한
// 최후 안전장치**다. 여기서 통과시키고 거기서 걸리게 두면 계층의 역할이 뒤바뀐다.
//
// 필수의 범위는 상류의 완결성 기준을 따른다. 목표 알고리즘은 **config로 배달하는 조치**에만
// 필요하다 — 그 조치의 조각에만 `Groups` 줄이 있고, 비면 배치해도 아무것도 켜지지 않는다.
// 포크 교체나 폐기에는 적을 자리가 없으므로 요구하지 않는다.
// UnknownPathPrefix — 경로를 모르는 근거의 설치 식별자 앞머리. 뒤에 finding id가 붙는다(「경로를 확인하지 못한 설치 후보」).
const UnknownPathPrefix = "finding:"

// installationOf — 근거 하나가 가리키는 설치. 경로가 있으면 경로이고, 없으면 finding id로 보수적으로 가른다.
func installationOf(s EvidenceSource) string {
	if s.Path != "" {
		return s.Path
	}
	return UnknownPathPrefix + s.FindingID
}

// Installations — 이 항목이 가리키는 설치들. 정렬하고 겹친 것을 지운다.
//
// **원천 노드는 설치의 동일성이 아니다.** 관측 봉투의 이름이라 선언 노드와 다를 수 있고, 계획은 항목의 노드 하나로
// 나간다. 같은 경로를 원천 이름 둘이 봤으면 설치 하나, 근거 둘이다. 원천 노드는 [InstallationSources]가 관측 출처로
// 따로 보인다. 근거 해시([BasisOf])에는 원천 노드가 그대로 들어가므로, 출처가 바뀌면 판정 근거는 여전히 무효가 된다.
func Installations(it Item) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range it.Sources {
		if k := installationOf(s); !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// InstallationSources — 설치마다 그것을 본 원천 노드들(정렬, 겹침 없음). 화면이 관측 출처로 보인다.
func InstallationSources(it Item) map[string][]string {
	out := map[string][]string{}
	for _, s := range it.Sources {
		k := installationOf(s)
		if !slices.Contains(out[k], s.SourceNodeID) {
			out[k] = append(out[k], s.SourceNodeID)
		}
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// InstallationsConfirmedNow — 「설치 전부에 적용」의 확인이 지금 설치 목록과 맞는가.
func InstallationsConfirmedNow(it Item) bool {
	now := Installations(it)
	if len(it.InstallationsConfirmed) != len(now) {
		return false
	}
	was := append([]string(nil), it.InstallationsConfirmed...)
	sort.Strings(was)
	for i := range now {
		if was[i] != now[i] {
			return false
		}
	}
	return true
}

func RequireDecisions(it Item) error {
	// **관리 대상이 아닌 자산에 조치를 세우지 않는다.** 이미 한 번 잡힌 결함이다 - 정책을 무시하던
	// 동안 뺀 자산에 조치 계획을 세우고 있었다. 화면에서 고를 수 없고, 세션 파일을 손으로 고쳐
	// 켜도 여기서 막힌다. 관리 축이 세션 파일에 있어야 이 검사가 가능하다.
	if ManagedOf(it) == reconcile.ExcludedByPolicy {
		return planErr(decision.PlanExcluded, fmt.Errorf("item %s is excluded by the asset-scope policy — it was observed, but it is not managed, "+
			"so no action can be planned for it. Change the policy or the declaration first", it.ID))
	}
	// 결론은 낼 수 있지만, 관리하는지 모르는 자산에 조치를 세우지는 않는다.
	if ManagedOf(it) == reconcile.ManagementUnknown {
		return planErr(decision.PlanManagementUnknown, fmt.Errorf("item %s: whether the current asset-scope policy manages it is unknown — "+
			"its record was made under another policy without the values needed to decide. Observe the node again (or run pqcaton-decide reprocess), "+
			"absorb, then rereview, or leave it out of the plan", it.ID))
	}
	if it.Level == "" {
		return planErr(decision.PlanNoLevel, fmt.Errorf("item %s: no deploy level — pick L1, L2 or L3. "+
			"an older session has none recorded, so it has to be chosen again", it.ID))
	}
	if _, err := levelOf(it.Level); err != nil {
		return planErr(decision.PlanBadLevel, fmt.Errorf("item %s: %w", it.ID, err))
	}
	// **설치가 둘 이상이면 한 조치가 그 전부에 간다.** 사람이 그것을 확인해야 하고, 설치마다 달라야 한다고 했으면
	// 이 판에서는 계획에 넣지 못한다. 확인 없이 지나가면 서로 다른 설치에 조치 하나가 말없이 적용된다.
	if ins := Installations(it); len(ins) > 1 {
		if it.PerInstallation {
			return planErr(decision.PlanPerInstallation, fmt.Errorf("item %s: different actions per installation were asked for, "+
				"which this version cannot express — leave it out of the plan (installations: %s)", it.ID, strings.Join(ins, "; ")))
		}
		if !InstallationsConfirmedNow(it) {
			return planErr(decision.PlanInstallsUnconfirmed, fmt.Errorf("item %s: one action goes to all %d installations (%s) — "+
				"confirm that on the review screen; a confirmation made for a different list does not count", it.ID, len(ins), strings.Join(ins, "; ")))
		}
	}
	if it.Kind == "" {
		return planErr(decision.PlanNoKind, fmt.Errorf("item %s: no remediation kind — what to do is a review decision, not a default", it.ID))
	}
	if _, err := kindOf(it.Kind); err != nil {
		return planErr(decision.PlanBadKind, fmt.Errorf("item %s: %w", it.ID, err))
	}
	switch it.Kind {
	case "REMEDIATION_KIND_CONFIG_ONLY", "REMEDIATION_KIND_PROVIDER_INJECT":
		if strings.TrimSpace(it.TargetAlgorithm) == "" {
			return planErr(decision.PlanNoTarget, fmt.Errorf("item %s: %s delivers its change through a config fragment, "+
				"so it needs a target_algorithm — without one the fragment turns nothing on", it.ID, it.Kind))
		}
	}
	// L3는 활성화까지 간다. 상류가 무엇이 **일어나지 않는지** 알리는 자리를 여기서 먼저 막는다:
	// activate가 없으면 조각이 놓이기만 하고 참조되지 않으며, restart가 없으면 새 provider가
	// 로드되지 않고, deactivate가 없으면 롤백이 활성화를 되돌리지 못한다.
	if strings.ToUpper(it.Level) == "L3" {
		for _, h := range []struct {
			name, cmd, why string
		}{
			{"activation.activate", it.Activate, "the fragment is placed but never referenced"},
			{"activation.restart", it.Restart, "the new provider may never be loaded"},
			{"activation.deactivate", it.Deactivate, "rollback cannot undo the activation"},
		} {
			if strings.TrimSpace(h.cmd) == "" {
				return planErr(decision.PlanL3+h.name, fmt.Errorf("item %s is L3 but has no %s — %s", it.ID, h.name, h.why))
			}
		}
	}
	return nil
}

// SaveJudgments — 판정을 append-only로 남긴다.
//
// **근거 해시를 함께 적는다.** 그것이 없으면 나중에 「근거가 바뀌었나」를 물을 수 없고,
// 델타 리뷰가 성립하지 않는다(§3.6).
func SaveJudgments(path, orgName string, sf Session, decided map[string]string) (int, error) {
	store, err := decision.NewFileJudgmentStore(org.ID(orgName), path)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, j := range judgmentsOf(sf, decided, time.Now().Unix()) {
		if err := store.Save(j); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// judgmentsOf — 확정이 원장에 남길 행. now만 다르면 같은 행이 나온다.
func judgmentsOf(sf Session, decided map[string]string, now int64) []*decision.Judgment {
	var out []*decision.Judgment
	// **판정 행은 리뷰 항목에서만 난다.** 자동통과는 판정을 다시 받지 않는다.
	for _, it := range sf.Items {
		c, ok := decided[it.ID]
		if !ok {
			continue
		}
		out = append(out, &decision.Judgment{
			ID: fmt.Sprintf("%s@%d", it.ID, now), Subject: it.ID, Conclusion: c,
			Reviewer: sf.Reviewer, Signature: sf.Signature,
			BasisHash: sf.Basis(it), Confidence: it.Conf,
			ConfidenceEvaluated: ConfidenceEvaluated(it, sf.RulesetVersion), DecidedAt: now,
			SessionID: sf.SessionID, RecordKind: decision.RecordJudgment, BasisRule: sf.BasisRule(),
		})
	}
	// **계획 선택 행은 계획에 고른 항목마다 난다** - 리뷰 항목이든 자동통과든. 「이 자산을 이렇게
	// 판정했다」와 「이 자산을 이 계획에 넣기로 했다」는 다른 사실이라, 결론이 있는 리뷰 항목을
	// 계획에 넣으면 두 행이 다 생긴다. 결론 칸은 비운다 - 사람이 내린 결론이 없거나(자동통과),
	// 있어도 이 행의 사실이 아니다. id에 접미를 붙여 같은 초의 판정 행과 부딪히지 않게 한다.
	//
	// Reviewer·Signature는 세션에 적힌 자유 문자열이다. 이 행이 답하는 것은 「누가 넣었나」가
	// 아니라 「누가 넣었다고 기록됐나」다. 검증된 신원은 상류의 실행 승인에만 있다.
	for _, it := range Selected(sf) {
		out = append(out, &decision.Judgment{
			ID: fmt.Sprintf("%s@%d#plan", it.ID, now), Subject: it.ID,
			Reviewer: sf.Reviewer, Signature: sf.Signature,
			BasisHash: sf.Basis(it), Confidence: it.Conf,
			ConfidenceEvaluated: ConfidenceEvaluated(it, sf.RulesetVersion), DecidedAt: now,
			SessionID: sf.SessionID, RecordKind: decision.RecordPlanSelection, BasisRule: sf.BasisRule(),
		})
	}
	return out
}

// BasisOf — 이 판정이 무엇을 보고 내려졌나. **근거를 세는 자리는 여기 하나다.**
//
// 델타 리뷰(무엇을 다시 봐야 하나)와 서명 무효화(승인이 아직 유효한가)는 같은 물음의 두
// 얼굴이다. 전에는 둘이 따로 셌다 — 원장은 상태·신뢰도·정책을 보고, 서명은 id와 상태만
// 봤다. 그래서 신뢰도가 움직이면 델타는 걸리는데 승인 서명은 그대로 살아남았다.
//
// 근거에 넣는 것:
//
//   - **규칙 판**. 같은 관측이어도 규칙이 달라지면 다른 판정이 나온다. 인자로 받는 것은
//     세션이 **열릴 때** 박은 값을 써야 하기 때문이다(지금 상수가 아니다).
//   - **대조 상태와 신뢰도, 정책**. 판정을 요구하는 이유 자체다.
//   - **관측 내용 지문**. `finding_id`는 자산 동일성이라 버전이 오르고 검출 방법이 바뀌고
//     강화 판정이 달라져도 그대로다. 지문이 없으면 그 변화를 통째로 놓친다.
//   - **재수집 후보 여부**. 「없다」와 「못 봤다」가 갈리는 자리라 결론이 달라진다.
//   - **근거 전부**. 정렬된 (finding, 관측 지문, 원천 노드, 관리 여부를 모르면 그 표지) 묶음. 주 근거만 보면 보조 근거가
//     더해지거나 빠지거나 바뀌어도 판정 서명이 살아남는다. 스냅샷 지문은 넣지 않는다 — 관측
//     지문이 내용을 이미 덮고, 그것은 그 관측이 속한 스냅샷의 위치다.
//
// **관측이 그대로면 몇 번을 다시 돌려도 걸리지 않는다**(§3.6, IC-D2/D3). 그래서 지문은
// 재수집마다 흔들리는 스냅샷 id를 빼고 만든다(`reconcile.Fingerprint`).
func BasisOf(it Item, rulesetVersion string) string {
	return decision.HashBasis(basisParts(it, rulesetVersion)...) // HashBasis가 정렬한다 — 근거의 순서는 근거가 아니다
}

// basisParts — BasisOf의 입력 줄. 머지 기반 세션의 계산식([BasisRuleMergeV1])이 이 위에 더한다.
func basisParts(it Item, rulesetVersion string) []string {
	parts := []string{
		"ruleset=" + rulesetVersion,
		"state=" + it.State,
		fmt.Sprintf("conf=%.2f", it.Conf),
		"policy=" + it.Policy,
		"evidence=" + it.Fingerprint,
		fmt.Sprintf("rescan=%t", it.Rescan),
	}
	// v3부터 관리 축과 미평가 여부도 근거다. 관리 판정이 MANAGED에서 EXCLUDED로 바뀌면 다른
	// 판정 대상이고, 미평가와 0.00을 해시가 가르지 못하면 정책이 바뀌어 평가 대상에서 빠진 것이
	// 서명을 살려 둔다. 옛 판(v2 이하)의 해시는 그대로 두어야 그 세션의 원장 행과 델타 비교가
	// 어긋나지 않는다 - 그 판의 세션에는 이 칸들이 없고, 있어도 뜻이 없다.
	if rulesetAtLeastV3(rulesetVersion) {
		parts = append(parts,
			"managed="+string(ManagedOf(it)),
			fmt.Sprintf("conf_evaluated=%t", ConfidenceEvaluated(it, rulesetVersion)))
		for _, x := range it.ExcludedSources {
			parts = append(parts, "excluded="+x.FindingID+"|"+x.Fingerprint+"|"+x.SourceNodeID)
		}
	}
	for _, s := range it.Sources {
		p := "source=" + s.FindingID + "|" + s.Fingerprint + "|" + s.SourceNodeID
		// 경로가 바뀌면 다른 설치를 본 것이다. 경로를 모르는 근거의 해시는 전과 같게 둔다.
		if s.Path != "" {
			p += "|path=" + s.Path
		}
		// 관리 여부를 모르던 근거가 관리로 확인되면 다른 근거다. 확인된 근거의 해시는 전과 같게 둔다.
		if s.ManagementUnknown {
			p += "|management=unknown"
		}
		parts = append(parts, p)
	}
	return parts
}

// evidenceOf — 항목의 근거를 계약의 꼴로. 주 근거가 앞이다. 스냅샷 참조는 **내용 지문**이다 — 이
// 리포는 상류 이력의 id를 모른다. 원천 노드는 봉투의 이름이고, 규칙 판은 **스냅샷의** 것이다
// (계획의 결합 판이 아니다). 상류는 (org, 원천 노드, 규칙 판, 지문)으로 찾고, 찾은 스냅샷에 그
// finding이 실제로 있는지까지 본다. 지문이 비면(옛 세션) 참조 없이 finding만 낸다 — 상류가
// 모양이 틀렸다고 알린다. 알리지 않고 빼지 않는다.
func evidenceOf(it Item) []*provisioningv1.ActionEvidenceSource {
	out := make([]*provisioningv1.ActionEvidenceSource, 0, len(it.Sources))
	for _, s := range it.Sources {
		e := &provisioningv1.ActionEvidenceSource{FindingId: s.FindingID}
		if s.SnapshotDigest != "" {
			// 저장된 v2가 있으면 v2 참조다(v0.41.0): 상류는 v1 참조가 여러 스냅샷에 맞으면 풀지 않는다.
			format, digest := history.SnapshotContentFormatV1, s.SnapshotDigest
			if s.SnapshotDigestV2 != "" {
				format, digest = history.SnapshotContentFormatV2, s.SnapshotDigestV2
			}
			e.Snapshot = &provisioningv1.SnapshotReference{
				SourceNodeId: s.SourceNodeID,
				Reference: &provisioningv1.SnapshotReference_Content{Content: &provisioningv1.SnapshotContentReference{
					FormatVersion: format, Digest: digest, RulesetVersion: s.SnapshotRuleset}},
			}
		}
		out = append(out, e)
	}
	return out
}

// ToContract — 판정이 끝난 계획을 pqcota 계약(`provisioningv1.FinalizedPlan`)으로 옮긴다.
//
// 어휘의 단일 출처는 계약이다 — 이 리포는 그 어휘로 적고 자기 형식을 새로 만들지 않는다.
//
// **판정과 실행 승인은 다른 단계다.** 이 함수가 내는 것은 판정이 끝난 계획이지 실행 근거가
// 아니다. 그래서 상태는 IN_REVIEW이고, approval_signatures와 finalized_at은 **비운다** — 둘 다
// 실행 승인의 자리라 상류의 pqcota-approve가 채운다. 전에는 판정자의 자유 문자열을
// approval_signatures에 넣고 FINALIZED를 달았는데, 그 이름표는 검증되지 않는 것이라 아무것도
// 증명하지 않으면서 상류 구조 관문의 「승인 항목 있음」을 충족하는 모양이 됐다.
//
// 계획 id는 세션 id를 담는다. 판정 원장 행도 같은 값을 들고 있어, 계획에서 원장으로 되짚는
// 식별자다. 검토자가 적은 문자열은 id에 넣지 않는다 — 전에는 그 앞 여덟 글자가 id에 들어갔다.
func ToContract(p *decision.JudgedPlan, items []Item, rulesetVersion, sessionID string) (*provisioningv1.FinalizedPlan, error) {
	if sessionID == "" {
		return nil, fmt.Errorf("a plan needs the session id it came from — without it nothing in the ledger points back to this plan")
	}
	// 되짚을 근거 가운데 **도구가 아는 것은 도구가 채운다.** 계획 id와 규칙 판이 그렇다 —
	// 사람에게 물을 값이 아니다. 관측 스냅샷 id는 계획이 여러 노드에 걸치는데 계약의 그 칸이
	// 계획마다 하나라 비운다.
	out := &provisioningv1.FinalizedPlan{
		Id:             "pqcaton:" + p.Scope + ":" + sessionID,
		Scope:          p.Scope,
		Status:         provisioningv1.PlanStatus_PLAN_STATUS_IN_REVIEW,
		RulesetVersion: rulesetVersion,
	}
	for i, it := range items {
		kind, err := kindOf(it.Kind)
		if err != nil {
			return nil, err
		}
		lvl, err := levelOf(p.Items[i].DeployAutomationLevel)
		if err != nil {
			return nil, err
		}
		out.Actions = append(out.Actions, &provisioningv1.RemediationAction{
			Id:              fmt.Sprintf("a%d", i+1),
			TargetNodeId:    p.Items[i].NodeID,
			CryptoRuntime:   runtimeOf(it.Runtime),
			Kind:            kind,
			AutomationLevel: lvl,
			TargetAlgorithm: it.TargetAlgorithm,
			ProviderChoice:  p.Items[i].ProviderChoice,
			ProviderClass:   providerClassOf(it, rulesetAtLeastV4(rulesetVersion)),
			FindingId:       it.FindingID,
			EvidenceSources: evidenceOf(it),
			Activation:      hooksOf(it),
			ConfigArtifact:  it.Config,
			RollbackNote:    rollbackNoteOf(it, rulesetVersion),
		})
	}
	// **승인 정규형이 모호해지는 계획은 확정하지 않는다.** 문자열에 NUL이 있으면 서로 다른 계획이 같은 정규형이 되어, 한
	// 계획의 승인이 다른 계획에서 통과한다(상류 v0.10.6까지). 상류가 서명 · 승인 확인 · 생성에서 쓰는 검사를 가장 이른 자리인
	// 여기서도 부른다. 확정된 계획은 고칠 수 없으므로, 쓰기 전에 막아야 새 회차를 열지 않고 그 자리에서 고친다.
	if err := sign.CheckPlanText(out); err != nil {
		return nil, err
	}
	return out, nil
}

// rollbackNoteOf — 계약의 rollback_note. v3부터는 계획 칸 그대로이고 빈 값은 빈 값이다. v2 이하의
// 세션에서만 빈 값을 결론으로 채운다 - 그 판에는 이 칸이 없었다. 판단 기준은 **세션이 들고 있는
// 규칙 판**이다. 지금 실행 파일의 상수로 보면 v3 사용자가 일부러 비운 자리에 결론이 다시 들어간다.
func rollbackNoteOf(it Item, rulesetVersion string) string {
	if it.RollbackNote != "" || rulesetAtLeastV3(rulesetVersion) {
		return it.RollbackNote
	}
	return it.Conclusion
}

// Key — 자산 식별자의 문자열 표현. 판정 원장의 대상 id가 된다.
func Key(k reconcile.AssetKey) string {
	return k.NodeID + "/" + k.Runtime + "/" + k.Component
}

// PolicyOf — 같은 정책으로 묶는 기준. 런타임과 컴포넌트 이름에서 만든다.
//
// 컴포넌트에 붙는 **버전 해시만** 뗀다(`libssl-e2f2d68a` → `libssl`). 같은 라이브러리의 여러
// 판이 한 묶음이 되는 것이 정책 단위 리뷰가 뜻하는 것이다(§3.4).
//
// **해시처럼 생긴 것만 뗀다.** 길이로만 자르면 `jca-provider-chain`의 `-chain`까지 떼어
// 이름이 다른 컴포넌트가 한 정책으로 묶인다.
func PolicyOf(k reconcile.AssetKey) string {
	c := k.Component
	if i := strings.LastIndex(c, "-"); i > 0 && isHex(c[i+1:]) {
		c = c[:i]
	}
	return k.Runtime + "/" + c
}

func isHex(s string) bool {
	if len(s) < 8 {
		return false
	}
	for _, r := range s {
		if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f') {
			return false
		}
	}
	return true
}

func decidedOf(s *decision.Session) map[string]string {
	out := map[string]string{}
	for _, it := range s.Items {
		if it.Decided {
			out[it.ID] = it.Conclusion
		}
	}
	return out
}

func runtimeOf(s string) commonv1.CryptoRuntime {
	if s == "jca" {
		return commonv1.CryptoRuntime_CRYPTO_RUNTIME_JCA
	}
	return commonv1.CryptoRuntime_CRYPTO_RUNTIME_OPENSSL
}

// kindOf — **모르는 값도 빈 값도 지어내지 않고 중단한다.** 계약의 통제 어휘라 오타가 표시 없이
// UNSPECIFIED로 떨어지면 그 조치는 아무것도 하지 않고, 빈 값을 기본 조치로 채우면 사용자가
// 하지 않은 결정에 승인 서명이 붙는다.
func kindOf(s string) (provisioningv1.RemediationKind, error) {
	if s == "" {
		return 0, fmt.Errorf("no remediation_kind — what to do is a review decision, not a default")
	}
	if v, ok := provisioningv1.RemediationKind_value[s]; ok && v != 0 {
		return provisioningv1.RemediationKind(v), nil
	}
	return 0, fmt.Errorf("unknown remediation_kind: %q — must be one of the contract's REMEDIATION_KIND_*", s)
}

// levelOf — 위임 수준. **모르는 값을 L2로 삼키지 않는다.** 전에는 미지정도 오타도 모두 L2가
// 되어, 사용자가 하지 않은 정책 결정을 이 도구가 대신 내리고 그 결과에 승인 서명이 붙었다.
// 확정 전에 RequireDecisions가 막으므로 여기까지 빈 값이 오면 그것은 배선이 샌 것이다.
func levelOf(s string) (provisioningv1.DeployAutomationLevel, error) {
	switch strings.ToUpper(s) {
	case "L1":
		return provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L1_STAGE_ONLY, nil
	case "L2":
		return provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L2_STAGE_INSTALL, nil
	case "L3":
		return provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L3_FULL_AUTO, nil
	default:
		return 0, fmt.Errorf("unknown deploy level %q — it has to be L1, L2 or L3", s)
	}
}

// hooksOf — 사람이 적은 활성화 명령. **하나도 없으면 nil을 준다** — 빈 훅 묶음을 붙이면
// 상류가 「훅이 있는데 명령이 비었다」와 「훅 자체가 없다」를 가리지 못한다.
func hooksOf(it Item) *provisioningv1.ActivationHooks {
	if it.Pre == "" && it.Activate == "" && it.Deactivate == "" && it.Restart == "" {
		return nil
	}
	return &provisioningv1.ActivationHooks{
		Pre: it.Pre, Activate: it.Activate, Deactivate: it.Deactivate, Restart: it.Restart,
	}
}

// planFieldError — 계획 칸 거절. 영어 문장(명령이 읽는 것)과 함께 **사유 코드**를 든다. 화면은 문장을
// 해석하지 않고 코드로 그 말의 문구를 고른다.
type planFieldError struct {
	reason string
	err    error
}

func (e *planFieldError) Error() string { return e.err.Error() }
func (e *planFieldError) Unwrap() error { return e.err }

func planErr(reason string, err error) error { return &planFieldError{reason: reason, err: err} }

// planReason — 계획 칸 거절의 사유 코드. 사유를 모르면 빈 값이다.
func planReason(err error) string {
	var pe *planFieldError
	if errors.As(err, &pe) {
		return pe.reason
	}
	return ""
}
