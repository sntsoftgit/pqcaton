// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"embed"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/a-h/templ"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// static — 화면이 브라우저로 내보내는 것. **바이너리에 담아 나간다.**
//
// CDN을 걸지 않는 이유: 이 화면은 망이 끊긴 기계에서도 떠야 한다. 관측 대상 망이
// 바깥으로 나가지 못하는 것은 이 도구를 쓰는 곳에서 오히려 흔한 조건이다. 그리고
// 남의 서버에서 받아 오는 스크립트는 **우리 라이선스 관문이 볼 수 없다** — 여기 두면
// `checklicenses`가 licenses.txt와 맞대 본다.
//
//go:embed static
var static embed.FS

// StaticPath · RowPath — 화면이 스스로를 가리키는 주소.
//
// 템플릿에 문자열로 적어 두면, 라우터에서 경로를 옮긴 날 템플릿에 남은 옛 주소로 보낸 요청은
// 404 응답을 받는다. 한 자리에 두어 **옮기면 같이 옮겨지게** 한다.
const (
	StaticPath = "/static/"
	RowPath    = "/decl/row"
	// RemovePath — 「제거」가 부르는 자리. **서버는 아무것도 하지 않는다** — 빈 응답을
	// 돌려주면 htmx가 그 줄을 화면에서 지운다. 파일이 달라지는 것은 저장할 때뿐이다.
	RemovePath = "/decl/remove"
	// ScopeRowPath — 자산 스코프의 규칙 한 줄. 선언의 것과 나눈 것은 계층 번호가
	// 하나 더 붙기 때문이다 — 한 주소에 둘을 밀어 넣으면 둘 다 읽기 어려워진다.
	ScopeRowPath = "/scope/row"
	// RuleRemovePath — 자산 스코프 화면 규칙 줄의 「제거」와 「되돌리기」. 그 줄을 표시만 바꿔 다시 그린다. 파일은 「규칙 저장」이 쓴다.
	RuleRemovePath = "/scope/rule/remove"
	// DeclCreatePath — 작업 폴더에 빈 선언을 만든다(POST). 이미 있으면 덮어쓰지 않는다.
	DeclCreatePath = "/decl/create"
	// LayerCreatePath — 작업 폴더에 빈 계층 CSV를 만드는 POST.
	LayerCreatePath = "/scope/layer/create"
	// ReviewNewPath · ScopeNewPath — 확정된 세션에서 새 회차(새 세션 ID)를 여는 POST.
	ReviewNewPath = "/review/new"
	// ReviewRulesetRoundPath — 다른 상류 규칙 판의 세션에서 규칙 전환 회차를 여는 POST.
	ReviewRulesetRoundPath = "/review/ruleset-round"
	// ReviewScopeBaselinePath — 정책 기록이 없는 옛 세션에서 운영자 확인을 받아 기준선 회차를 여는 POST.
	ReviewScopeBaselinePath = "/review/scope-baseline"
	// ReviewScopeActivateConfirmPath · ReviewScopeActivatePath — 자산 스코프 화면에서 확정한 정책을 활성화하는 확인(POST)과 실행(POST).
	ReviewScopeActivateConfirmPath = "/review/scope-activate/confirm"
	ReviewScopeActivatePath        = "/review/scope-activate"
	ScopeNewPath                   = "/scope/new"
	// HostsSavePath — 01 관측 화면의 접근 정보 저장.
	HostsSavePath = "/observe/hosts"
	// RunPath — 관측 실행. GET은 상태 조각, POST는 시작이다. RunStopPath — 돌고 있는 실행을 멈춘다.
	RunPath     = "/observe/run"
	RunStopPath = "/observe/run/stop"
	// SignPath — 04 화면의 승인 서명. GeneratePath — 서명한 계획으로 플레이북을 만든다.
	SignPath        = "/approve/sign"
	SignConfirmPath = "/approve/sign/confirm"
	GeneratePath    = "/approve/generate"
	// IngestPath — 01의 이력 적재. GET은 도는 동안의 상태 조각, POST는 확인을 거친 적재 시작이다. IngestConfirmPath — 적재 전
	// 확인(아무것도 쓰지 않는다).
	IngestPath        = "/observe/ingest"
	IngestConfirmPath = "/observe/ingest/confirm"
	// IngestRunParam — 01에서 보일 적재 실행의 ID. 없으면 가장 최근 것이다.
	IngestRunParam = "ingest_run"
	// IngestPolicyField — 적재 양식에서 어느 정책으로 적재하는지. 없으면 활성 정책, IngestPolicyCandidate면 자산 스코프 화면에서 확정한 새
	// 정책이다.
	IngestPolicyField     = "policy"
	IngestPolicyCandidate = "candidate"
	// ActivateFromField — 활성화 양식을 어느 화면에서 냈는지. ActivateFromObserve면 거절과 끝난 뒤의 이동이 01로 간다.
	ActivateFromField   = "from"
	ActivateFromObserve = "observe"
	// ProvRunPath — 04의 실행 상태 조각(GET). ProvPreviewPath — 대상 노드 미리 보기를 시작한다. ProvStopPath — 멈춘다.
	ProvRunPath     = "/approve/run"
	ProvPreviewPath = "/approve/preview"
	ProvStopPath    = "/approve/run/stop"
	// ProvRecheckPath — 마지막 적용 실행을 재확인한다(그 실행과 같은 입력으로 --check).
	ProvRecheckPath = "/approve/recheck"
	// ProvApplyConfirmPath — 적용 전 확인(아무것도 쓰지 않고 권한을 소비하지 않는다). ProvApplyPath — 확인을 거친 적용 시작.
	ProvApplyConfirmPath = "/approve/apply/confirm"
	ProvApplyPath        = "/approve/apply"
	// ArchivePath — 지난 서명과 그 플레이북을 이름에 시각을 붙여 보관한다(지우지 않는다).
	ArchivePath = "/approve/archive"
	// HealthPath — 떠 있는 화면이 자기 상태 디렉토리의 ID를 알려 주는 자리. 실행기(pqcaton-ui -open)가 적힌 주소의
	// 서버가 같은 작업 폴더의 것인지 견준다.
	HealthPath = "/healthz"
	// RecoveryDiagPath — 복구 필요 상태에서 진단 파일(JSON)을 내려받는 주소. 그 상태에서만 있다.
	RecoveryDiagPath = "/recovery/diagnostics"
)

// 표의 종류. 「행 추가」가 무엇을 한 줄 더 낼지 고르는 값이다.
const (
	KindNode  = "node"
	KindAsset = "asset"
	KindEdge  = "edge"
	// KindOwnEdge — 노드 하나를 고치는 화면의 통신 줄. 보내는 쪽은 그 노드라 칸이 없다(EdgeOwnField).
	KindOwnEdge = "ownedge"
	// KindInEdge — 노드 하나를 고치는 화면의 「받는 통신」 줄. 받는 쪽은 그 노드라 칸이 없다(EdgeInField).
	KindInEdge = "inedge"
	// KindHost — 01 관측 화면의 접근 정보 한 줄.
	KindHost = "host"
)

// ValidKind — 모르는 종류는 받지 않는다. 주소는 밖에서 오는 값이다.
func ValidKind(kind string) bool {
	switch kind {
	// 접근 정보의 줄은 선언의 노드가 정한다. 화면에서 줄을 더하지 않는다(KindHost는 그 표의 이름으로만 쓴다).
	case KindNode, KindAsset, KindEdge, KindOwnEdge, KindInEdge:
		return true
	}
	return false
}

// Static — `/static/` 아래를 내주는 핸들러.
func Static() http.Handler {
	sub, err := fs.Sub(static, "static")
	if err != nil {
		// embed는 빌드 시점에 정해진다 — 여기서 실패하면 프로그램이 잘못 만들어진 것이다.
		panic(err)
	}
	return http.StripPrefix(StaticPath, http.FileServer(http.FS(sub)))
}

func rowsID(kind string) string { return "rows-" + kind }

// assetRowsID · assetField — 자산은 노드마다 표가 따로 있으므로 노드 번호가 이름에
// 들어간다. **어느 노드의 것인지를 폼 이름이 들고 있다** — 사람이 노드 이름을 다시
// 적지 않는다.
func assetRowsID(node int) string { return "rows-asset-" + strconv.Itoa(node) }

func assetField(node, i int, field string) string {
	return "asset." + strconv.Itoa(node) + "." + strconv.Itoa(i) + "." + field
}

// nodeBlockID — 노드 한 덩어리(이름·IP·그 노드의 자산)를 담는 자리.
func nodeBlockID(node int) string { return "node-" + strconv.Itoa(node) }

// addRowID · addTarget — 「행 추가」 버튼과 그 버튼이 줄을 붙일 자리. **자산은 노드마다
// 표가 따로라 버튼도 따로다** — 한 이름을 쓰면 어느 노드에 붙일지 브라우저가 고를 수 없다.
func addRowID(kind string, node int) string {
	if kind == KindAsset {
		return "add-asset-" + strconv.Itoa(node)
	}
	if kind == KindOwnEdge {
		kind = KindEdge
	}
	return "add-" + kind
}

func addTarget(kind string, node int) string {
	if kind == KindAsset {
		return assetRowsID(node)
	}
	if kind == KindOwnEdge {
		kind = KindEdge
	}
	return rowsID(kind)
}

// addLabel — 무엇을 하나 더 넣는 버튼인지. 「행 추가」로는 무슨 행인지 알 수 없다 —
// 노드 안에 자산 표가 들어앉은 뒤로는 버튼이 둘씩 붙어 있다.
func addLabel(l Lang, kind string) string {
	switch kind {
	case KindNode:
		return tAddNode.In(l)
	case KindAsset:
		return tAddAsset.In(l)
	case KindHost:
		return tAddHost.In(l)
	}
	return tAddEdge.In(l)
}

// ruleRowsID · ruleField — 계층마다 표가 따로 있으므로 번호가 이름에 들어간다.
func ruleRowsID(layer int) string { return "rows-rule-" + strconv.Itoa(layer) }

func ruleField(layer, i int, field string) string {
	return "rule." + strconv.Itoa(layer) + "." + strconv.Itoa(i) + "." + field
}

// unmatchedListID — 어느 선언 노드에도 붙지 않은 관측 노드 이름의 목록. 노드마다 표가
// 따로인 자산과 달리, 이 후보는 화면에 하나면 된다 — 어느 노드의 것인지 아직 모르는
// 이름들이라 노드에 매어 둘 수 없다.
const unmatchedListID = "seen-nodes"

// seenListID — 그 노드에서 관측된 컴포넌트 후보 목록의 이름.
//
// 「행 추가」로 나온 줄도 같은 이름을 부른다 — 목록은 노드 덩어리에 한 번만 있고,
// 그 안의 줄들이 같이 쓴다. 관측이 없어 목록이 없으면 브라우저는 그냥 무시한다.
func seenListID(node int) string { return "seen-" + strconv.Itoa(node) }

// platformFix — 이 런타임의 조치가 **provider를 갈아 끼우는 일이 아닌가.**
//
// CNG가 그렇다. 갈아 끼울 대상이 관측에 없고, 쓸 수 있는 알고리즘은 Windows 빌드가,
// FIPS는 OS 정책이 정한다 — 그래서 계획의 provider 칸이 빈다(`decision.RouteProvider`).
// 화면이 그것을 말하지 않으면 **빠뜨린 것으로 읽힌다.**
func platformFix(runtime string) bool { return runtime == reconcile.RuntimeCNG }

// runtimeOptions — 런타임 칸에 뜰 이름들.
//
// **관측 결과에 나올 수 있는 이름만 고르게 한다**(reconcile.Runtimes). 손으로 적으면 오타
// 하나로 영원히 맞지 않는 선언이 되는데, 대조 결과에는 「선언했는데 관측되지 않았다」로
// 오른다 — 사람은 그 노드에서 그 모듈이 안 쓰인다고 읽는다.
//
// 다만 **파일에 있던 낯선 이름은 지우지 않는다.** 손으로 적었거나 상류에 런타임이 는
// 것일 수 있고, 화면이 알리지 않고 바꿔 쓰면 선언이 사람 몰래 달라진다.
func runtimeOptions(current string) []string {
	out := reconcile.Runtimes()
	for _, rt := range out {
		if rt == current {
			return out
		}
	}
	if strings.TrimSpace(current) == "" {
		return out
	}
	return append(out, current)
}

// portText — 포트를 칸에 넣을 문자열로. 0도 그대로 보인다 — 「안 적었다」와 「0이라고
// 적었다」를 화면이 대신 판단하지 않는다. 그 판정은 decl.Check가 한다.
func portText(p uint32) string { return strconv.FormatUint(uint64(p), 10) }

// oobAttr — 「행 추가」 버튼이 자기 자신을 갈아 끼울 때만 붙는 표시.
func oobAttr(oob bool) templ.Attributes {
	if !oob {
		return nil
	}
	return templ.Attributes{"hx-swap-oob": "true"}
}

// layerBlockID — 계층 하나를 고치는 자리. 요약의 카드가 이 자리로 보낸다.
func layerBlockID(layer int) string { return "layer-" + strconv.Itoa(layer) }

// baseName — 카드에 적을 파일 이름. **전체 경로는 카드를 넘친다** — 어느 파일인지는
// 이름으로 알아보고, 어디 있는지는 마우스를 올려 본다(title 속성).
func baseName(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}
