// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package ui — 화면을 그리고 폼을 읽는 것.
//
// **어디서 읽고 어디에 쓰는지, 누가 들어올 수 있는지는 부르는 쪽이 정한다.** 로컬 명령은
// 파일에서 읽고 인증이 없으며, 컨트롤 플레인은 DB에서 읽고 앞에 인증이 선다 — 두 배포
// 형태의 차이가 그 둘뿐이라, 나머지(화면)를 여기 한 곳에만 둔다.
//
// 화면을 명령 안에 두면 고칠 곳이 둘이 되고, 고객마다 다른 화면이 생길 길이 열린다.
//
// 템플릿은 templ로 쓰고 생성된 `*_templ.go`를 리포에 함께 둔다 — **빌드에 생성기가
// 필요하지 않다.** 화면을 고치는 사람만 `make generate`를 돌린다.
//
// 자바스크립트는 htmx 한 파일뿐이고 바이너리에 담겨 나간다. 쓰는 자리는 「행 추가」처럼
// **페이지를 다시 띄우면 적던 것이 날아가는 자리**로 한정한다 — 화면의 뼈대는 여전히
// 폼과 링크라, 스크립트가 막힌 환경에서도 읽고 고칠 수 있다.
package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// Page — 화면 한 장에 공통으로 실리는 것.
type Page struct {
	// Title — 브라우저 제목이자 머리글.
	Title string
	// Subtitle — 무엇을 보고 있는지. 대개 대상 파일이다.
	Subtitle string
	// Message · Problem — 방금 무엇이 됐고 무엇이 막았나.
	//
	// **막힌 이유를 안 보여 주면 사람은 화면에서도 고칠 수 없다.** 명령이 무엇이 남았는지
	// 말하는 것과 같은 자리다.
	Message string
	Problem string
	// Warnings — 하기는 했는데 사람이 알아야 하는 것.
	//
	// **Problem과 다르다.** Problem은 하지 않은 것이고, 이것은 한 것이다. 둘을 섞으면
	// 「선언에 맞지 않는 자리가 있다」가 「저장이 안 됐다」로 읽힌다.
	Warnings []string
	// Lang — 이 화면을 그릴 말. **화면만 두 말을 쓴다** — 명령의 출력과 로그는 영어다.
	Lang Lang
	// LangHref — 지금 자리 그대로 말만 바꾸는 주소.
	LangHref string

	// 아래 셋은 **다음 판 껍데기(nextShell)만 본다.** 옛 껍데기는 읽지 않으므로 채워도
	// 지금 화면은 그대로다.
	//
	// HelpAll — 상단에 「이 화면 도움말 펼치기」 단추를 둔다. 구역 도움말(?)을 쓰는 화면만 켠다.
	HelpAll bool
	// Steps — 위쪽에 늘어놓는 절차 카드.
	Steps []Step
	// Org — 상단에 적는 「어느 조직을 다루고 있나」. Results는 화면이 읽는 관측 결과 폴더다(상단에는 보이지 않고 설정 화면에 있다).
	Org     string
	Results string
	// SettingsHref — 설정으로 가는 자리. 절차 카드가 아니라 상단의 탐색 링크다. 복구 · 진단 상태에서는 비어 있다(모든 화면이
	// 그 상태 화면이다).
	SettingsHref string
	// InventoryHref — 조회로 가는 자리. **절차 카드에 넣지 않고 옆에 둔다** — 조회는
	// 단계가 아니라 아무 때나 들어오는 자리라, 번호를 달면 ④ 다음에 하는 일로 읽힌다.
	InventoryHref string
	InventoryText string

	// ScopeHref — 자산 스코프 화면으로 가는 번호 없는 링크. **관측 화면이 열리지 않을 때만** 채운다(작업 폴더 없이 띄웠다).
	// 관측 화면이 있으면 그 화면의 「규칙 고치기」가 유일한 길이라 비워 둔다.
	ScopeHref string
	ScopeText string

	// Self — 이 화면의 주소. 「다시 불러오기」처럼 자기 화면을 다시 받는 조각이 쓴다.
	Self string

	// CSRF — 바꾸는 양식에 숨겨 실을 토큰. 서버는 쿠키와 이 값이 같은지 본다.
	//
	// **비어 있어도 필드는 그린다**(csrfField). 비었다고 필드를 빼면 토큰을 채우지 않은 실수가
	// 화면에서 감춰진다. 빈 값은 서버가 거부하므로 그 실수는 저장할 때 바로 드러난다.
	CSRF string
	// Mode — 이 서버가 지금 저장하는가. 화면 머리에 그대로 적는다(비면 적지 않는다).
	Mode Mode
	// EmptyResults — 관측 결과 폴더가 비어 있으면 그 경로. 대조 · 판정 화면이 「어디에 넣나」를 보인다.
	// 운영자 자신의 기계 경로라 보인다(오류 페이지와 다르다). 비면 적지 않는다.
	EmptyResults string
	// Rev — 이 화면이 그려질 때 본 입력의 지문. 바꾸는 양식에 숨겨 싣는다. CSRF와 같은 까닭으로
	// 비어 있어도 필드를 그린다. 빈 rev는 서버가 「화면이 오래됐다」로 거부한다.
	Rev string
}

// CSRFField — 바꾸는 양식이 토큰을 싣는 필드 이름.
const CSRFField = "csrf_token"

// RevField — 바꾸는 양식이 rev(화면이 그려질 때 본 입력의 지문)를 싣는 필드 이름. 서버는 저장
// 잠금 안에서 rev를 다시 계산해 견주고, 다르면 저장하지 않는다.
const RevField = "rev"

// ── 리뷰 큐 ────────────────────────────────────────────────────────────────

// ReviewView — 리뷰 큐 화면이 보는 것. 세션을 **정책으로 묶어** 보여 준다 — 그것이 판정의
// 기본 단위다(§3.4). 한 줄씩 늘어놓으면 화면이 있어도 수천 대에서 리뷰가 끝나지 않는다.
type ReviewView struct {
	Page
	// Finalized — 이 세션은 확정되었다(영수증이 있다). 화면은 읽기 전용이고 새 회차를 여는 단추를 둔다.
	Finalized bool
	Scope     string
	Reviewer  string
	Signature string
	Policies  []PolicyGroup
	// Autopass — 기계가 답한 항목. 판정 칸은 없고 **계획 칸만** 있다. 자동통과는 「사람이 볼
	// 필요가 없다」이지 「바꿀 필요가 없다」가 아니다.
	Autopass []review.Item
	// LegacyAutopass — 옛 세션의 식별자만 있는 후보. 보이기만 하고 계획에 넣을 수 없다.
	LegacyAutopass []string
	// RulesetVersion — 세션의 규칙 판. 옛 칸(미평가)을 어떻게 읽을지가 여기에 달린다.
	RulesetVersion string
	// RulesetChanged — 세션이 지금 도구와 다른 상류 규칙 판이다(비었어도). 칸을 잠그고 규칙 전환 회차 단추를 둔다.
	RulesetChanged bool
	// ScopeLock — 저장된 세션을 지금 자산 스코프 정책으로 이어 쓸 수 없는 까닭(review.ScopeLock*). 비면 이어 쓴다. 칸을
	// 잠그고, 기준선이면 운영자 확인과 기준선 회차 단추를, 승인되지 않은 변경이면 두 가지 할 일만 보인다.
	ScopeLock string
	// Activation — 자산 스코프 화면에서 확정한 정책이 활성 정책과 달라 활성화할 수 있으면 그 내용. 없으면 nil이다.
	Activation *ActivationOffer
	// RulesetChange · Report — 이 세션이 규칙 전환 회차로 열렸으면 그 기록과 변환 보고서(서버가 읽어 넣는다. 없으면 nil).
	RulesetChange *review.RulesetChangeRef
	Report        *review.RulesetChangeReport
	// ScopeChange — 이 세션이 정책 회차(기준선 · 활성화)로 열렸으면 그 기록. 03이 정책과 근거를 보인다. 근거가 운영자
	// 진술이면 상류 이력으로 증명하지 않았다고 적는다.
	ScopeChange *review.ScopeChangeRef
}

// Locked — 칸을 잠그는가. 확정됐거나, 다른 규칙 판의 세션이다.
func (v ReviewView) Locked() bool { return v.Finalized || v.RulesetChanged || v.ScopeLock != "" }

// 정책 잠금의 두 종류. 화면 파일들이 review를 들여오지 않고 쓰도록 여기 옮겨 둔다.
const (
	scopeLockBaseline    = review.ScopeLockBaseline
	scopeLockUnactivated = review.ScopeLockUnactivated
)

// NeedsBaseline — 정책 기록이 없는 옛 세션이라 기준선 회차가 필요하다.
func (v ReviewView) NeedsBaseline() bool { return v.ScopeLock == scopeLockBaseline }

// Unactivated — 활성화 기록 없이 정책이 바뀌었다. 회차 단추 없이 두 가지 할 일만 보인다.
func (v ReviewView) Unactivated() bool { return v.ScopeLock == scopeLockUnactivated }

// ReportChanges — 보고서에서 달라진 항목(같음은 뺀다).
func (v ReviewView) ReportChanges() []review.ItemChange {
	if v.Report == nil {
		return nil
	}
	var out []review.ItemChange
	for _, c := range v.Report.Items {
		if c.Change != review.ChangeSame {
			out = append(out, c)
		}
	}
	return out
}

// PolicyGroup — 한 정책과 그에 묶인 항목들.
type PolicyGroup struct {
	Name       string
	Conclusion string
	// Previous — 규칙 전환 회차가 옮겨 온 옛 정책 결론(참고값). 없으면 빈다.
	Previous  string
	Items     []review.Item
	Mandatory int
}

// NewReviewView — 세션을 화면이 보는 모양으로 옮긴다.
func NewReviewView(sf review.Session, page Page) ReviewView {
	byPolicy := map[string]*PolicyGroup{}
	var order []string
	for _, it := range sf.Items {
		g, ok := byPolicy[it.Policy]
		if !ok {
			g = &PolicyGroup{Name: it.Policy, Conclusion: sf.PolicyDecisions[it.Policy], Previous: sf.PreviousPolicyDecisions[it.Policy]}
			byPolicy[it.Policy] = g
			order = append(order, it.Policy)
		}
		g.Items = append(g.Items, it)
		if it.Mandatory {
			g.Mandatory++
		}
	}
	sort.Strings(order)
	v := ReviewView{Page: page, Scope: sf.Scope, Reviewer: sf.Reviewer,
		Signature: sf.Signature, Autopass: sf.Autopass, LegacyAutopass: sf.LegacyAutopass,
		RulesetVersion: sf.RulesetVersion, RulesetChange: sf.RulesetChange, ScopeChange: sf.ScopeChange,
		RulesetChanged: review.UpstreamRuleset(sf.RulesetVersion) != review.UpstreamRuleset(review.RulesetVersion)}
	for _, name := range order {
		v.Policies = append(v.Policies, *byPolicy[name])
	}
	return v
}

// ApplyReview — 폼에서 온 값을 세션에 얹는다.
//
// **받은 세션을 고쳐서 돌려준다** — 부르는 쪽이 방금 읽어 온 것에 얹으므로, 그 사이 파일이나
// DB를 고친 사람의 편집이 사라지지 않는다.
func ApplyReview(sf review.Session, f url.Values) review.Session {
	sf.Reviewer = strings.TrimSpace(f.Get("reviewer"))
	sf.Signature = strings.TrimSpace(f.Get("signature"))
	if sf.PolicyDecisions == nil {
		sf.PolicyDecisions = map[string]string{}
	}
	for pol := range sf.PolicyDecisions {
		sf.PolicyDecisions[pol] = strings.TrimSpace(f.Get("policy:" + pol))
	}
	// 결론은 리뷰 항목에만 있다. 자동통과는 판정을 다시 받지 않는다.
	for i, it := range sf.Items {
		sf.Items[i].Conclusion = strings.TrimSpace(f.Get("item:" + it.ID))
	}
	// 계획 칸은 양쪽에 같은 것 하나다. 실행 필드는 사람이 고른다. 도구가 관측에서 파생해 채우면
	// 「무엇을 바꿀지는 사람이 정한다」가 무너진다. 비워 두는 것도 선택이라 그대로 넘긴다 —
	// 상류가 그 빈칸을 이름으로 알리고 종료 상태로 구분한다.
	// 제외 전용은 화면에서 고를 수 없지만(칸이 잠긴다) 폼을 손으로 보내면 올 수 있다 - 그때는
	// 확정이 막는다(review.RequireDecisions). 여기서 알리지 않고 지우면 사람이 왜 안 켜지는지 모른다.
	apply := func(items []review.Item) {
		for i, it := range items {
			items[i].Plan = f.Get("plan:"+it.ID) != ""
			items[i].Kind = strings.TrimSpace(f.Get("kind:" + it.ID))
			items[i].TargetAlgorithm = strings.TrimSpace(f.Get("target:" + it.ID))
			items[i].Level = strings.TrimSpace(f.Get("level:" + it.ID))
			items[i].Pre = strings.TrimSpace(f.Get("pre:" + it.ID))
			items[i].Activate = strings.TrimSpace(f.Get("activate:" + it.ID))
			items[i].Deactivate = strings.TrimSpace(f.Get("deactivate:" + it.ID))
			items[i].Restart = strings.TrimSpace(f.Get("restart:" + it.ID))
			items[i].RollbackNote = strings.TrimSpace(f.Get("rollback:" + it.ID))
			// 「설치 전부에 적용」은 사람이 본 목록의 표지(InstallationsToken)와 함께 온다. 지금 목록과 다르면 확인으로
			// 받지 않는다 - 사람이 보지 않은 설치에 확인이 붙는다.
			items[i].InstallationsConfirmed, items[i].PerInstallation = nil, false
			switch v := f.Get("installs:" + it.ID); {
			case v == "all:"+InstallationsToken(review.Installations(it)):
				items[i].InstallationsConfirmed = review.Installations(it)
			case v == "each":
				items[i].PerInstallation = true
			}
		}
	}
	apply(sf.Items)
	apply(sf.Autopass)
	// 「다시 채택」: 규칙 전환 회차의 참고값을 그 항목 하나, 그 정책 하나만 현재 값으로 옮긴다. 폼의 다른 값을 얹은 뒤라
	// 채택한 항목의 칸은 참고값이 이긴다(누른 것이 그 뜻이다).
	if id := strings.TrimSpace(f.Get("adopt")); id != "" {
		review.Adopt(&sf, id)
	}
	if pol := strings.TrimSpace(f.Get("adopt-policy")); pol != "" {
		review.AdoptPolicy(&sf, pol)
	}
	return sf
}

// confCell — 신뢰도 칸. **미평가는 숫자로 보이지 않는다** - 0.30은 「재 봤더니 낮다」로 읽히는데
// 재지 않은 값이다. 옛 세션(v2 이하)은 칸이 없어도 평가된 값이다.
func confCell(it review.Item, rulesetVersion string) string {
	if !review.ConfidenceEvaluated(it, rulesetVersion) {
		return "n/a"
	}
	return fmt.Sprintf("%.2f", it.Conf)
}

// InstallationsToken — 설치 목록의 표지. 화면이 「전부에 적용」 선택에 실어 보내, 사람이 본 목록과 지금 목록이 같은지 견준다.
func InstallationsToken(installs []string) string {
	h := sha256.Sum256([]byte(strings.Join(installs, "\n")))
	return hex.EncodeToString(h[:8])
}

// installRows — 설치 줄에 보일 것: 이름(경로, 또는 경로를 확인하지 못한 설치 후보의 finding id)과 그 설치를 본 원천 노드들.
type installRow struct {
	Path, Finding string // 둘 가운데 하나만 찬다
	SeenBy        string // 원천 노드들(관측 출처). 설치의 동일성이 아니다
}

func installRows(it review.Item) []installRow {
	src := review.InstallationSources(it)
	var out []installRow
	for _, k := range review.Installations(it) {
		r := installRow{SeenBy: strings.Join(src[k], ", ")}
		if id, ok := strings.CutPrefix(k, review.UnknownPathPrefix); ok {
			r.Finding = id
		} else {
			r.Path = k
		}
		out = append(out, r)
	}
	return out
}

// changeLabel — 보고서 변화 종류의 화면 말.
func changeLabel(l Lang, c string) string {
	switch c {
	case review.ChangeOnlyOld:
		return tChangeOnlyOld.In(l)
	case review.ChangeOnlyNew:
		return tChangeOnlyNew.In(l)
	default:
		return tChangeChanged.In(l)
	}
}

// plannable — 계획에 넣을 수 있는 항목인가. 제외 전용은 관리 대상이 아니라 칸을 잠근다.
func plannable(it review.Item) bool { return review.ManagedOf(it) != reconcile.ExcludedByPolicy }

// ── 선언 ───────────────────────────────────────────────────────────────────

// DeclView — 선언 편집 화면이 보는 것.
//
// **노드마다 그 노드의 암호 자산을 함께 묶는다.** 자산은 「이 노드에서 이 모듈이
// 쓰인다」는 말이라, 노드와 떼어 놓은 표에서는 노드 이름을 사람이 다시 적어야 했다 —
// 오타 하나면 선언은 있는데 아무 노드에도 붙지 않는 자산이 된다.
type DeclView struct {
	Page
	// Focus — 비어 있지 않으면 그 노드 하나만 보인다. 나머지(조직 · 다른 노드 · 통신 엣지)는 양식에 숨은 채로 실려, 저장해도
	// 그대로 남는다.
	Focus string
	// Adding — 새 노드 하나를 더하는 화면이다(Focus는 NodeNew). 맨 끝의 빈 노드 줄만 보인다.
	Adding bool
	// Access — 노드의 접속 정보 양식(작업 폴더 모드에서만). 노드를 고치는 이 화면에서 함께 고친다. 저장은 따로 한다
	// (접속 정보는 hosts.csv에, 노드와 기대 상태는 선언 파일에 쓴다).
	Access *ObserveView
	Org    string
	// Nodes — 관리 대상 노드와, 그 노드에 선언한 자산.
	Nodes []DeclNode
	// Edges — 통신 엣지. 노드 둘을 잇는 것이라 노드 안에 넣지 않는다.
	Edges []DeclEdge
	// EdgeHidden — 노드 하나를 다루는 화면에서 숨겨 싣는 통신 줄(다른 노드 사이의 통신). WithNodeEdges가 채운다.
	EdgeHidden []bool
	// EdgeTable — 노드 하나를 다루는 화면에서 그 줄이 보이는 표(「여는 통신」 · 「받는 통신」). 숨겨 싣는 줄은 비어 있다.
	EdgeTable []string
	// Comment — 생성 도구가 남긴 머리말. 화면에 칸은 없지만 저장에서 사라지면 안 된다.
	Comment string
	// Unmatched — 관측에는 있는데 **어느 선언 노드에도 붙지 않은** 노드 이름.
	//
	// 「관측 이름」 칸의 후보다. 붙지 않았다는 것은 그 노드의 자산이 통째로 UNDECLARED로
	// 오른다는 뜻이고, 그것은 선언이 틀려서가 아니라 이름이 서로 달라서다.
	Unmatched []string
	// Problems — 선언이 스스로 앞뒤가 안 맞는 자리(decl.Check). **막지는 않고 짚는다.**
	Problems []DeclProblem
	// Refused · FieldErrors — 방금 저장을 거절했고, 그 까닭이 된 칸들(declform.go). 이때 화면의 값은 파일이 아니라
	// 사람이 적은 그대로다.
	Refused     bool
	FieldErrors []DeclFieldError
}

// DeclProblem — 선언 문제 하나. 어느 자리(노드 · 자산 · 엣지)의 어느 칸이, 무엇이 어긋났고 그대로 두면
// 무슨 일이 생기는지.
type DeclProblem struct {
	Where, Field, What, Why string
}

// declProblems: decl.Check의 문제를 화면이 보는 모양으로. 자리 표기(`nodes/이름` 등)는 그 말의 행 이름으로 옮긴다.
func declProblems(l Lang, ps []decl.Problem) []DeclProblem {
	var out []DeclProblem
	for _, p := range ps {
		kind, rest, _ := strings.Cut(p.Where, "/")
		var where string
		switch kind {
		case "nodes", "scope":
			where = tRowNode.In(l) + " " + strings.ReplaceAll(rest, "+", " · ")
		case "assets":
			where = tRowAsset.In(l) + " " + strings.Replace(rest, "/", " · ", 1)
		case "edges":
			where = tRowEdge.In(l) + " " + strings.ReplaceAll(rest, "→", " → ")
		default:
			where = p.Where
		}
		what, why := declProblemText(l, p)
		out = append(out, DeclProblem{Where: where, Field: declProblemField(p.Code).In(l), What: what, Why: why})
	}
	return out
}

// declProblemField: 문제가 걸린 칸. 선언 화면의 칸 이름과 같다.
func declProblemField(c decl.Code) T {
	switch c {
	case decl.NodeHasNoIP, decl.IPMalformed, decl.IPClaimedTwice, decl.NodeMissingIP:
		return tColIP
	case decl.ObservedAsTwice:
		return tColObservedAs
	case decl.AssetOffScope:
		return tColNode
	case decl.EdgeSrcOffScope:
		return tColSrc
	case decl.EdgePortZero:
		return tColPort
	}
	return tColName
}

// DeclNode — 노드 한 대와 그 안의 자산.
type DeclNode struct {
	Name string
	IPs  []string
	// Was — 파일에 있던 이름. **이 줄이 기존 노드라는 표시다**(양식의 숨은 칸 `node.was.N`). 새로 추가한 줄은 비어 있다.
	// 기존 노드의 이름을 비우면 지운 것으로 읽지 않고 저장을 거절한다.
	Was string
	// Typed — 양식에서 읽은 줄이다. IP와 관측 이름 칸에 **적은 글자 그대로**(IPsTyped · SeenTyped) 되돌려 보인다.
	Typed               bool
	IPsTyped, SeenTyped string
	// Assets — 그 노드에서 쓰인다고 선언한 암호 런타임과 컴포넌트.
	Assets []DeclAsset
	// ObservedAs — 관측이 이 노드를 부르는 이름. 호스트명이 이름과 같으면 비워 둔다.
	ObservedAs []string
	// Seen — 그 노드에서 **관측된** 자산. 컴포넌트 칸에 후보로 띄운다.
	//
	// **옮겨 적다 틀리는 자리를 없앤다.** 대조는 컴포넌트가 글자 그대로 같을 때만
	// 맞는데, 관측 이름은 `.so` 뒤가 떼인 채로 온다 — 화면에 보이는 대로 적으면 맞지
	// 않고, 그것이 오류로 드러나지 않은 채 미관측·UNDECLARED로 구분된다. 여기 있는 이름이 맞는 이름이다.
	Seen []DeclAsset
}

// DeclAsset — 자산 한 줄. 노드는 묶인 자리가 말하므로 여기 없다.
type DeclAsset struct {
	Runtime   string
	Component string
	// Was — 파일에 있던 컴포넌트. 기존 자산이라는 표시다(`asset.N.M.was`). 관측 후보(Seen)에서는 비어 있다.
	Was string
}

// IPText · ObservedAsText — 여러 값을 한 칸에 넣을 문자열.
func (n DeclNode) IPText() string {
	if n.Typed {
		return n.IPsTyped
	}
	return strings.Join(n.IPs, ", ")
}

func (n DeclNode) ObservedAsText() string {
	if n.Typed {
		return n.SeenTyped
	}
	return strings.Join(n.ObservedAs, ", ")
}

// WithObserved — 관측된 자산을 노드마다 후보로 붙인다. 관측이 없으면(결과 디렉터리를
// 주지 않았으면) 붙일 것이 없고, 화면은 그대로 손으로 적는 자리가 된다.
func (v DeclView) WithObserved(seen map[string][]DeclAsset, unmatched []string) DeclView {
	sort.Strings(unmatched)
	v.Unmatched = unmatched
	for i := range v.Nodes {
		got := seen[v.Nodes[i].Name]
		if len(got) == 0 {
			continue
		}
		sort.Slice(got, func(a, b int) bool {
			if got[a].Runtime != got[b].Runtime {
				return got[a].Runtime < got[b].Runtime
			}
			return got[a].Component < got[b].Component
		})
		var out []DeclAsset
		for j, a := range got {
			if j > 0 && a == got[j-1] {
				continue // 노드 하나에서 같은 것이 여러 번 관측된다
			}
			out = append(out, a)
		}
		v.Nodes[i].Seen = out
	}
	return v
}

// NewDeclView — 선언을 화면이 보는 모양으로 옮긴다.
//
// 앞뒤가 안 맞는 자리(decl.Check)도 함께 옮긴다. 화면이 칸 단위로 짚는다(v0.23.0).
func NewDeclView(d decl.Declaration, page Page) DeclView {
	return DeclView{Page: page, Org: d.Org, Comment: d.Comment,
		Nodes: groupByNode(d), Edges: declEdges(d.Edges), Problems: declProblems(page.Lang, decl.Check(d))}
}

// groupByNode — 파일의 세 목록(scope · nodes · assets)을 노드마다 한 덩어리로 묶는다.
//
// **같은 것을 여러 번 적는 자리였다.** 스코프에 이름, 주소 표에 같은 이름, 자산 표에 또
// 같은 이름 — 한 곳에 적었으면 애초에 생기지 않을 어긋남을 그동안 화면이 짚어 왔다.
//
// 손으로 고친 파일에 **IP 없는 스코프 이름**이나 **어느 노드에도 없는 자산의 노드
// 이름**이 있으면 그것도 올린다. 저장하면 관리 대상에서 빠지지만, 화면에서 지워 버리면
// 고쳐 넣을 자리조차 없어진다.
func groupByNode(d decl.Declaration) []DeclNode {
	at := map[string]int{}
	var out []DeclNode
	add := func(name string) int {
		name = strings.TrimSpace(name)
		if name == "" {
			return -1
		}
		if i, seen := at[name]; seen {
			return i
		}
		at[name] = len(out)
		out = append(out, DeclNode{Name: name, Was: name})
		return at[name]
	}
	// **스코프 순서를 앞세운다** — 사람이 관리 대상을 적은 차례가 그 사람의 순서다.
	for _, n := range d.Scope {
		add(n)
	}
	for _, n := range d.Nodes {
		if i := add(n.Name); i >= 0 {
			out[i].IPs = append(out[i].IPs, n.IPs...)
			out[i].ObservedAs = append(out[i].ObservedAs, n.ObservedAs...)
		}
	}
	for _, a := range d.Assets {
		if i := add(a.Node); i >= 0 {
			out[i].Assets = append(out[i].Assets, DeclAsset{Runtime: a.Runtime, Component: a.Component, Was: strings.TrimSpace(a.Component)})
		}
	}
	return out
}

// RenderRow — 「행 추가」가 돌려주는 조각: 빈 줄 하나와, 번호가 하나 오른 버튼.
//
// **화면과 같은 조각을 쓴다**(decl.templ의 nodeBlock·assetRow·edgeRow). 폼 이름이 곧
// 저장 경로라, 둘로 갈라지면 새로 추가한 줄이 저장에서 빠져도 오류가 보고되지 않는다.
//
// node는 자산일 때만 쓴다 — 자산은 어느 노드의 것인지가 폼 이름에 들어간다.
// RenderEdgeRow — 노드 화면의 「엣지 추가」가 돌려주는 조각(edgeFragment). out · in은 두 표에 지금 있는 줄의 수다.
func RenderEdgeRow(w io.Writer, l Lang, kind string, i, out, in int) error {
	return edgeFragment(l, kind, i, out, in).Render(context.Background(), w)
}

func RenderRow(w io.Writer, l Lang, kind string, node, i int) error {
	return rowFragment(l, kind, node, i).Render(context.Background(), w)
}

// formRows — 폼에 실제로 온 줄 번호를 차례대로.
//
// **번호가 끊겨도 읽는다.** 화면에서 「제거」로 가운데 줄을 지우면 그 번호가 빈 채로
// 남는다. 예전처럼 끊기는 자리에서 읽기를 멈추면, 지운 줄 뒤의 것이 **저장에서 빠져도 오류가
// 보고되지 않는다** — 사람은 지운 줄 하나만 사라졌다고 읽는다.
func formRows(f url.Values, prefix, suffix string) []int {
	var rows []int
	for k := range f {
		if len(k) <= len(prefix)+len(suffix) || !strings.HasPrefix(k, prefix) || !strings.HasSuffix(k, suffix) {
			continue
		}
		n, err := strconv.Atoi(k[len(prefix) : len(k)-len(suffix)])
		if err != nil || n < 0 {
			continue
		}
		rows = append(rows, n)
	}
	sort.Ints(rows)
	return rows
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// splitLines — 줄 단위 입력. 빈 줄은 버린다.
func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// splitList — 쉼표나 공백으로 나눈 목록. 사람이 어느 쪽으로 적어도 받는다.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DeclSummary — 선언 요약 화면(`/decl-next`)이 쓰는 숫자.
//
// **세는 일을 뷰에 둔다.** templ 안에서 세면 같은 계산이 화면마다 흩어지고, 그러면
// 화면과 요약이 다른 답을 내는 날이 온다.
type DeclSummary struct {
	// Nodes — 관리 대상 노드.
	Nodes int
	// Unlinked — 관측에는 있는데 어느 선언 노드에도 붙지 않은 이름.
	Unlinked int
	// Assets — 선언한 암호 자산. 노드에 흩어져 있어 합쳐 센다.
	Assets int
	// Problems — 앞뒤가 안 맞는 자리.
	Problems int
}

// Summary — 요약의 숫자 셋.
func (v DeclView) Summary() DeclSummary {
	s := DeclSummary{Nodes: len(v.Nodes), Unlinked: len(v.Unmatched), Problems: len(v.Problems)}
	for _, n := range v.Nodes {
		s.Assets += len(n.Assets)
	}
	return s
}

// LinkTag — 노드 카드의 배지와, 눈에 띄어야 하는지.
//
// **관측된 자산이 있으면 그 노드에는 관측이 붙은 것이다**(Seen). 붙지 않았는데 어디에도
// 안 붙은 이름이 남아 있으면 그 가운데 하나일 수 있으니 고르라고 띄운다. 남은 이름이
// 없으면 아직 관측되지 않은 것이라 사람이 할 일이 없다.
func (v DeclView) LinkTag(n DeclNode) (T, bool) {
	switch {
	case len(n.Seen) > 0:
		return tNextLinked, false
	case len(v.Unmatched) > 0:
		return tNextCandidate, true
	default:
		return tNextAwaiting, false
	}
}

// ObservedText — 카드에 적을 관측 이름. 비었으면 「비어 있음」이라고 적는다 —
// **빈 칸으로 두면 무엇이 비었는지 읽히지 않는다.**
func (v DeclView) ObservedText(n DeclNode) string {
	if len(n.ObservedAs) > 0 {
		return strings.Join(n.ObservedAs, " · ")
	}
	return tNextEmpty.In(v.Page.Lang)
}

// declEditAnchor — 요약에서 폼으로 보내는 자리. **같은 화면 안이라 이동이 아니라 스크롤이다** —
// 새 주소로 보내면 고치다 만 것이 날아간다.
const declEditAnchor = "decl-edit"

// RenderDecl — 선언 화면(`/decl`).
func RenderDecl(w io.Writer, v DeclView) error {
	return declNextPage(v).Render(context.Background(), w)
}

// FirstToLinkAnchor — 「연결 검토」가 보낼 자리.
//
// **붙일 데가 있는 첫 노드로 보낸다.** 폼 머리로 보내면 노드가 여럿일 때 어느 줄을
// 고쳐야 하는지 다시 찾아야 하고, 그러면 요약이 가리킨 뜻이 사라진다. 관측 이름이 이미
// 적힌 노드는 건너뛴다 — 거기는 할 일이 없다.
func (v DeclView) FirstToLinkAnchor() string {
	for i, n := range v.Nodes {
		if len(n.ObservedAs) == 0 && len(n.Seen) == 0 {
			return nodeBlockID(i)
		}
	}
	return declEditAnchor
}

// ReviewSummary — 판정 요약 화면(`/review-next`)이 쓰는 숫자.
type ReviewSummary struct {
	// Policies — 결론을 남겨야 하는 정책 묶음.
	Policies int
	// Open — 그 가운데 아직 결론이 비어 있는 것.
	Open int
	// Mandatory — 결론이 비어 있는 정책들이 안고 있는 **필수 항목** 수. 확정을 막는 것이
	// 이 수다 — 정책 수가 아니라.
	Mandatory int
	// Signed — 승인자와 서명이 둘 다 채워졌나. **하나만 있으면 채운 것이 아니다.**
	Signed bool
	// Autopass — 기계가 답을 낸 항목. 사람이 볼 것에서 뺀다.
	Autopass int
	// RulesetChanged — 세션이 지금과 다른 상류 규칙 판이다. 잠겨 있어 결론이 다 차 있어도 확정할 수 없다.
	RulesetChanged bool
	// ScopeLock — 정책 잠금(review.ScopeLock*). 잠겨 있어 결론이 다 차 있어도 확정할 수 없다.
	ScopeLock string
}

// Summary — 요약의 숫자.
func (v ReviewView) Summary() ReviewSummary {
	s := ReviewSummary{
		Policies: len(v.Policies), Autopass: len(v.Autopass),
		Signed:         strings.TrimSpace(v.Reviewer) != "" && strings.TrimSpace(v.Signature) != "",
		RulesetChanged: v.RulesetChanged, ScopeLock: v.ScopeLock,
	}
	for _, p := range v.Policies {
		if strings.TrimSpace(p.Conclusion) == "" {
			s.Open++
			s.Mandatory += p.Mandatory
		}
	}
	return s
}

// Ready — 확정할 수 있나. **결론이 다 찼고 서명도 있어야** 한다.
func (s ReviewSummary) Ready() bool {
	return s.Open == 0 && s.Signed && !s.RulesetChanged && s.ScopeLock == ""
}

// reviewEditAnchor — 요약에서 판정 폼으로 보내는 자리.
const reviewEditAnchor = "review-edit"

// SurveyOpen — 대조 화면이 열려 있는가(절차 카드로 안다). 자산 스코프 화면이 돌아갈 곳을 낼 때 쓴다.
func (p Page) SurveyOpen() bool {
	for _, st := range p.Steps {
		if st.Href == ScreenSurvey {
			return st.Open
		}
	}
	return false
}

// ObserveOpen — 관측 화면이 열려 있는가(절차 카드로 안다). 자산 스코프 화면이 돌아갈 곳을 낼 때 쓴다.
func (p Page) ObserveOpen() bool {
	for _, st := range p.Steps {
		if st.Href == ScreenObserve {
			return st.Open
		}
	}
	return false
}

// scopeActivateAnchor — 01의 「활성화할 확정 정책: 재적재와 활성화」. 자산 스코프 화면 · 02 · 03의 안내가 이리로 잇는다(03의 안내 상자도 같은 id다).
const scopeActivateAnchor = "scope-activate"

// ScopeActivateAnchor — 처리기가 거절 뒤 01의 활성화 구역으로 돌려보낼 때 쓴다.
const ScopeActivateAnchor = scopeActivateAnchor

// RenderReview — 판정 화면(`/review`).
func RenderReview(w io.Writer, v ReviewView) error {
	return reviewNextPage(v).Render(context.Background(), w)
}

// DeclCreateView — 선언 만들기 화면. Org는 처음 칸에 넣어 둘 조직 이름(서버의 -org)이다.
type DeclCreateView struct {
	Page
	Org string
}

// RecoveryView — 복구 필요 화면. 서버가 저장소의 복구 상태를 값으로 옮겨 넣는다(ui는 저장소를 모른다).
// Ref는 복구 상태를 읽지 못했을 때의 참조 번호다.
type RecoveryView struct {
	Page
	Records  []RecoveryRecord
	DiagHref string
	Ref      string
}

// RecoveryRecord — 남은 기록 하나. Kind는 기록의 종류 코드(review · scope · create), Started는 시작 시각이다.
type RecoveryRecord struct {
	Kind, Started string
	Items         []RecoveryItem
}

// RecoveryItem — 기록의 항목 하나. File은 파일 이름뿐이다(전체 경로는 진단 파일에). Kind는 replace · append ·
// create, Verdict는 done · pending · partial · mismatch다.
type RecoveryItem struct {
	File, Kind, Verdict string
}

// 항목 판정 코드. 저장소(store.Verdict*)와 같은 값이다.
const (
	VerdictDone     = "done"
	VerdictPending  = "pending"
	VerdictPartial  = "partial"
	VerdictMismatch = "mismatch"
)

// NewRecovery — 복구 필요 화면의 틀. 제목을 그 말로 채운다.
func NewRecovery(p Page) RecoveryView {
	p.Title = tRecoveryHead.In(p.Lang)
	return RecoveryView{Page: p}
}

// RenderRecovery — 복구 필요 화면을 그린다.
func RenderRecovery(w io.Writer, v RecoveryView) error {
	return recoveryPage(v).Render(context.Background(), w)
}

// LayerCreateView — 계층 만들기 화면.
type LayerCreateView struct {
	Page
}

// LayerNamePattern — 계층 이름(곧 파일 이름). 서버도 같은 식으로 다시 본다.
const LayerNamePattern = "[a-z0-9][a-z0-9_-]{0,39}"

// RenderLayerCreate — 계층 만들기 화면을 그린다.
func RenderLayerCreate(w io.Writer, v LayerCreateView) error {
	return layerCreatePage(v).Render(context.Background(), w)
}

// RenderDeclCreate — 선언 만들기 화면을 그린다.
func RenderDeclCreate(w io.Writer, v DeclCreateView) error {
	return declCreatePage(v).Render(context.Background(), w)
}

// ActivationOffer — 자산 스코프 화면에서 확정한 정책이 활성 정책과 달라 활성화를 기다린다. 01이 재적재와 활성화를 띄우고 02 · 03이 알린다. From · To는 활성 정책과 자산 스코프 화면에서 확정한 정책의 지문이다.
type ActivationOffer struct {
	From, To string
	// Candidate · Results — 화면 적재가 설정되지 않았을 때 01에 보일 터미널 명령의 두 경로. 작업 폴더(세션 파일이 있는 폴더) 기준의
	// 상대 경로다. 비면 기본 이름(asset-scope.csv · results)을 보인다.
	Candidate, Results string
	// Org — 판정 조직. pqcota 재적재도 이 조직으로 한다(PQCOTA_ORG). 비면 명령에 싣지 않는다.
	Org string
}

// VerifyCommand — 01의 터미널 안내에서 적재 전에 보일 확인 명령. 01이 받은 결과의 수집기 서명을 상류 적재와 같은
// 판정으로 확인하고 저장하지 않는다(pqcota v0.15.0). PQCOTA_VERIFY_KEY는 싣지 않는다(01이 신뢰하는 verify.pub과 같은 값을 준다).
func (o ActivationOffer) VerifyCommand() string {
	r := o.Results
	if r == "" {
		r = "results"
	}
	return "pqcota-ingest -verify-keys " + r
}

// IngestCommand — 01의 터미널 안내에 보일 적재 명령. 작업 폴더에서 실행하는 상대 경로다. 연결 정보(PQCOTA_DSN)는
// 싣지 않는다.
func (o ActivationOffer) IngestCommand() string {
	c, r := o.Candidate, o.Results
	if c == "" {
		c = "asset-scope.csv"
	}
	if r == "" {
		r = "results"
	}
	cmd := "pqcota-ingest -scope-assets " + c + " " + r
	if o.Org != "" {
		// pqcota 이력의 조직은 판정 조직이다. 적재도 그 조직으로 해야 03의 대조가 찾는다.
		cmd = "PQCOTA_ORG=" + o.Org + " " + cmd
	}
	return cmd
}
