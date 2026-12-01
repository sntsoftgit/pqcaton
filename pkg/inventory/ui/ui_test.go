// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

func sample() decl.Declaration {
	return decl.Declaration{
		Org: "acme", Scope: []string{"web"},
		Nodes:  []decl.Node{{Name: "web", IPs: []string{"10.0.0.1", "10.0.1.1"}}},
		Assets: []decl.Asset{{Node: "web", Runtime: "openssl", Component: "libssl"}},
		Edges:  []decl.Edge{{Src: "web", Dst: "web", Port: 443, Proto: "TLS"}},
	}
}

// IC-UI1 — **화면이 있는 것을 다 보여 준다.** 표에 안 나온 줄은 폼으로 돌아오지 않으므로
// 저장하는 순간 사라진다 — 화면이 곧 데이터 손실의 자리가 된다.
func TestDeclRenderShowsEverything(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(sample(), ui.Page{Title: "선언"})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{
		`name="org"`,
		`name="node.name.0"`, "10.0.0.1, 10.0.1.1", // 여러 IP를 한 칸에
		`name="asset.0.0.component"`, "libssl",
		`name="edge.port.0"`, "443",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("화면에 %q 가 없다", want)
		}
	}
	// **빈 줄은 미리 열지 않는다.** 적을 것이 있는 사람만 「행 추가」로 연다 — 아무도
	// 안 적을 줄 셋이 표마다 서 있으면, 있는 것을 보러 온 사람이 그만큼 밀린다.
	if strings.Contains(body, `name="node.name.1"`) {
		t.Error("누르지도 않았는데 빈 줄이 열려 있다")
	}
	if !strings.Contains(body, "kind=node") {
		t.Error("「행 추가」가 없어 새 줄을 넣을 길이 없다")
	}
}

// IC-UI2 — **폼을 다시 읽으면 같은 선언이 나온다.** 그리기와 읽기가 어긋나면 저장할 때마다
// 표시 없이 달라진다.
func TestApplyDeclRoundTrip(t *testing.T) {
	in := sample()
	f := url.Values{
		"org":         {in.Org},
		"node.name.0": {"web"}, "node.ips.0": {"10.0.0.1, 10.0.1.1"},
		"asset.0.0.runtime": {"openssl"}, "asset.0.0.component": {"libssl"},
		"edge.src.0": {"web"}, "edge.dst.0": {"web"}, "edge.port.0": {"443"}, "edge.proto.0": {"TLS"},
	}
	got, _ := ui.ApplyDecl(in, f)
	if got.Org != "acme" || len(got.Scope) != 1 {
		t.Fatalf("머리 부분이 다르다: %+v", got)
	}
	if len(got.Nodes) != 1 || len(got.Nodes[0].IPs) != 2 || got.Nodes[0].IPs[1] != "10.0.1.1" {
		t.Fatalf("노드가 다르다: %+v", got.Nodes)
	}
	if len(got.Assets) != 1 || len(got.Edges) != 1 || got.Edges[0].Port != 443 {
		t.Fatalf("자산·엣지가 다르다: %+v %+v", got.Assets, got.Edges)
	}
	if len(decl.Check(got)) != 0 {
		t.Errorf("맞는 선언인데 짚는다: %+v", decl.Check(got))
	}
}

// IC-UI3 — **IP는 쉼표로도 공백으로도 받는다.** 사람이 어느 쪽으로 적는지 외우게 하지 않는다.
func TestApplyDeclSplitsIPsEitherWay(t *testing.T) {
	for _, in := range []string{"10.0.0.1, 10.0.1.1", "10.0.0.1 10.0.1.1", "10.0.0.1,10.0.1.1"} {
		got, _ := ui.ApplyDecl(decl.Declaration{}, url.Values{
			"node.name.0": {"web"}, "node.ips.0": {in},
		})
		if len(got.Nodes) != 1 || len(got.Nodes[0].IPs) != 2 {
			t.Errorf("%q → %+v", in, got.Nodes)
		}
	}
}

// IC-UI4 — **머리말은 사람이 편집할 자리가 아니다.** 생성 도구(declare.py)가 남긴 것이라
// 폼에 없다 — 그래도 저장에서 사라지면 안 된다.
func TestApplyDeclKeepsComment(t *testing.T) {
	prev := decl.Declaration{Comment: "declare.py 가 생성했습니다"}
	got, _ := ui.ApplyDecl(prev, url.Values{"org": {"acme"}})
	if got.Comment != prev.Comment {
		t.Errorf("머리말이 사라졌다: %q", got.Comment)
	}
}

// IC-UI5 — 리뷰 큐는 **정책으로 묶여** 그려진다(§3.4). 한 줄씩 늘어놓으면 화면이 있어도
// 수천 대에서 리뷰가 끝나지 않는다.
func TestReviewViewGroupsByPolicy(t *testing.T) {
	sf := review.Session{Scope: "host://local",
		PolicyDecisions: map[string]string{"openssl/libssl": "교체한다"},
		Items: []review.Item{
			{ID: "a", Policy: "openssl/libssl", Mandatory: true},
			{ID: "b", Policy: "openssl/libssl"},
			{ID: "c", Policy: "jca/provider"},
		},
	}
	v := ui.NewReviewView(sf, ui.Page{Title: "리뷰 큐"})
	if len(v.Policies) != 2 {
		t.Fatalf("정책 묶음 %d개: %+v", len(v.Policies), v.Policies)
	}
	// 정렬해야 실행마다 순서가 흔들리지 않는다.
	if v.Policies[0].Name != "jca/provider" {
		t.Errorf("정렬되지 않았다: %s", v.Policies[0].Name)
	}
	for _, g := range v.Policies {
		if g.Name == "openssl/libssl" {
			if len(g.Items) != 2 || g.Mandatory != 1 || g.Conclusion != "교체한다" {
				t.Errorf("묶음이 다르다: %+v", g)
			}
		}
	}
}

// IC-UI6 — 리뷰 폼을 읽으면 세션에 그대로 얹힌다.
func TestApplyReview(t *testing.T) {
	sf := review.Session{
		PolicyDecisions: map[string]string{"p": ""},
		Items:           []review.Item{{ID: "a", Policy: "p"}},
	}
	got := ui.ApplyReview(sf, url.Values{
		"reviewer": {"보안팀"}, "signature": {"sig"},
		"policy:p": {"교체한다"}, "item:a": {"예외"}, "plan:a": {"on"},
	})
	if got.Reviewer != "보안팀" || got.Signature != "sig" {
		t.Errorf("승인 정보가 안 얹혔다: %+v", got)
	}
	if got.PolicyDecisions["p"] != "교체한다" || got.Items[0].Conclusion != "예외" || !got.Items[0].Plan {
		t.Errorf("판정이 안 얹혔다: %+v", got)
	}
}

// IC-UI7 — 스코프 변경은 **계층으로 묶여** 그려진다(§3.4). 규칙 한 줄씩 승인하는 리뷰는
// 수천 대에서 끝나지 않는다.
func TestScopeViewGroupsByLayer(t *testing.T) {
	sf := scope.Session{
		Org: "acme", LayerDecisions: map[string]string{"corp": "뺀다", "pay": ""},
		Changes: []scope.ChangeItem{
			{ID: "a", Layer: "corp", Kind: scope.KindAdded, Audited: true},
			{ID: "b", Layer: "corp", Kind: scope.KindRemoved},
			{ID: "c", Layer: "pay", Kind: scope.KindAdded, Audited: true},
		},
	}
	v := ui.NewScopeView(sf, ui.Page{Title: "자산 스코프"})
	if len(v.Layers) != 2 {
		t.Fatalf("계층 %d개", len(v.Layers))
	}
	if v.Layers[0].Name != "corp" {
		t.Errorf("정렬되지 않았다: %s", v.Layers[0].Name)
	}
	if v.Layers[0].Audited != 1 || len(v.Layers[0].Changes) != 2 {
		t.Errorf("묶음이 다르다: %+v", v.Layers[0])
	}
	if v.Audited != 2 {
		t.Errorf("근거 필수 %d건, want 2", v.Audited)
	}
}

// IC-UI8 — 스코프 폼을 읽으면 세션에 그대로 얹힌다.
func TestApplyScope(t *testing.T) {
	sf := scope.Session{
		LayerDecisions: map[string]string{"corp": ""},
		Changes:        []scope.ChangeItem{{ID: "a", Layer: "corp"}},
	}
	got := ui.ApplyScope(sf, url.Values{
		"reviewer": {"보안팀"}, "signature": {"sig"},
		"layer:corp": {"뺀다"}, "change:a": {"예외로 둔다"},
	})
	if got.Reviewer != "보안팀" || got.Signature != "sig" {
		t.Errorf("승인 정보가 안 얹혔다: %+v", got)
	}
	if got.LayerDecisions["corp"] != "뺀다" || got.Changes[0].Conclusion != "예외로 둔다" {
		t.Errorf("판정이 안 얹혔다: %+v", got)
	}
}

// IC-UI9 — **「행 추가」가 만드는 줄과 화면이 그리는 줄이 같은 폼 이름을 쓴다.**
//
// 폼 이름이 곧 저장 경로입니다. 둘이 어긋나면 화면은 멀쩡히 그려지고, 새로 추가한
// 줄이 저장에서 빠져도 오류가 보고되지 않습니다. 그래서 같은 조각을 쓰는지 잰다.
func TestAddedRowUsesSameFormNames(t *testing.T) {
	for _, tc := range []struct {
		kind string
		want []string
	}{
		{ui.KindNode, []string{`name="node.name.7"`, `name="node.ips.7"`}},
		// 자산은 어느 노드의 것인지가 폼 이름에 들어간다 — 노드 2의 여덟째 줄이다.
		{ui.KindAsset, []string{`name="asset.2.7.runtime"`, `name="asset.2.7.component"`}},
		{ui.KindEdge, []string{`name="edge.src.7"`, `name="edge.dst.7"`, `name="edge.port.7"`, `name="edge.proto.7"`}},
	} {
		var b strings.Builder
		if err := ui.RenderRow(&b, ui.KO, tc.kind, 2, 7); err != nil {
			t.Fatal(err)
		}
		for _, w := range tc.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: 새 줄에 %q 가 없다", tc.kind, w)
			}
		}
	}
}

// IC-UI10 — **새 줄을 내줄 때마다 다음 번호가 하나 오른다.**
//
// 버튼이 같은 번호를 계속 주면 새 줄이 앞의 것을 덮습니다 — 오류로 드러나지 않은 채 틀리는
// 자리입니다. 번호가 끊기는 것은 `ApplyDecl`이 실제로 온 번호를 모아 읽으므로(IC-UI31) 문제가
// 아닙니다.
func TestAddedRowAdvancesTheButton(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderRow(&b, ui.KO, ui.KindNode, 0, 7); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	if !strings.Contains(body, "i=8") {
		t.Errorf("다음 번호가 8이 아니다:\n%s", body)
	}
	if !strings.Contains(body, "hx-swap-oob") {
		t.Error("버튼이 자기 자신을 갈아 끼우지 않는다 — 다음 줄이 같은 번호로 나온다")
	}
}

// IC-UI11 — **모르는 표는 받지 않는다.** 주소는 밖에서 오는 값이다.
func TestValidKindRefusesUnknown(t *testing.T) {
	for _, k := range []string{ui.KindNode, ui.KindAsset, ui.KindEdge} {
		if !ui.ValidKind(k) {
			t.Errorf("%q 를 막았다", k)
		}
	}
	for _, k := range []string{"", "policy", "node ", "NODE", "../etc"} {
		if ui.ValidKind(k) {
			t.Errorf("%q 를 통과시켰다", k)
		}
	}
}

// IC-UI12 — **스타일과 htmx는 같은 바이너리에서 나온다.**
//
// CDN을 걸면 망이 끊긴 기계에서 화면이 깨지고, 남의 서버에서 오는 스크립트는 우리
// 라이선스 관문이 볼 수도 없습니다. 이 리포를 쓰는 곳에서 바깥으로 못 나가는 망은
// 예외가 아니라 흔한 조건입니다.
func TestStaticIsServedFromTheBinary(t *testing.T) {
	srv := httptest.NewServer(ui.Static())
	defer srv.Close()

	for _, name := range []string{"htmx.min.js", "app.css"} {
		res, err := http.Get(srv.URL + ui.StaticPath + name)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
		if len(body) == 0 {
			t.Errorf("%s 가 비었다", name)
		}
	}
}

// IC-UI13 — 화면이 그 둘을 실제로 부른다. 넣어 두고 부르지 않으면 아무 일도 일어나지 않는다.
func TestPageLoadsStatic(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(sample(), ui.Page{Title: "선언"})); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{ui.StaticPath + "app.css", ui.StaticPath + "htmx.min.js"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("화면이 %q 를 부르지 않는다", want)
		}
	}
}

// layerFiles — 계층 하나짜리 편집 입력.
func layerFiles() []scope.LayerFile {
	return []scope.LayerFile{{Path: "/tmp/corp.csv", Layer: scope.Layer{Name: "corp",
		Rules: []kscope.AssetRule{
			{Exclude: true, Runtime: "openssl", Lib: "libcrypto.so.*", AppKey: "/usr/bin/python*", Note: "python runtime"},
		}}}}
}

// IC-UI14 — **규칙 표를 그리고 다시 읽으면 같은 규칙이 나온다.**
//
// 그리기와 읽기가 어긋나면 저장할 때마다 규칙이 표시 없이 달라집니다. 그 규칙은 pqcota가
// 집행하는 것이라, 어긋난 만큼 인벤토리에서 무엇이 빠지는지가 달라집니다.
func TestApplyLayersRoundTrip(t *testing.T) {
	files := layerFiles()
	f := url.Values{
		"rule.0.0.action": {"exclude"}, "rule.0.0.runtime": {"openssl"},
		"rule.0.0.lib": {"libcrypto.so.*"}, "rule.0.0.app_key": {"/usr/bin/python*"},
		"rule.0.0.note": {"python runtime"},
	}
	got, _ := ui.ApplyLayers(files, f)
	if len(got) != 1 || len(got[0].Layer.Rules) != 1 {
		t.Fatalf("규칙 수가 다르다: %+v", got)
	}
	if got[0].Layer.Rules[0] != files[0].Layer.Rules[0] {
		t.Errorf("규칙이 달라졌다:\n  got  %+v\n  want %+v", got[0].Layer.Rules[0], files[0].Layer.Rules[0])
	}
	if got[0].Path != files[0].Path || got[0].Layer.Name != "corp" {
		t.Error("어느 파일의 어느 계층인지가 날아갔다 — 저장할 곳을 잃는다")
	}
}

// IC-UI15 — **세 칸이 모두 빈 줄은 규칙이 되지 않는다.**
//
// pqcota는 빈 칸을 `*`로 읽습니다. 그대로 만들면 `exclude,*,*,*`, 곧 **인벤토리가 통째로
// 빕니다.** 그래서 조건이 빈 줄은 규칙으로 만들지 않고 그 줄을 짚어 저장을 막습니다(IC-UI66).
// 「전부」를 뜻하려면 `*`를 적어야 합니다.
func TestApplyLayersNeverMakesAnUnconditionalRule(t *testing.T) {
	f := url.Values{
		"rule.0.0.action": {"exclude"}, "rule.0.0.runtime": {"openssl"},
		"rule.0.0.lib": {"libssl.so.3"}, "rule.0.0.app_key": {"*"},
		// 조건 없이 action만 exclude로 남았다
		"rule.0.1.action": {"exclude"}, "rule.0.1.runtime": {""},
		"rule.0.1.lib": {""}, "rule.0.1.app_key": {""}, "rule.0.1.note": {"적다 만 줄"},
	}
	got, bad := ui.ApplyLayers(layerFiles(), f)
	if n := len(got[0].Layer.Rules); n != 1 || len(bad) != 1 {
		t.Fatalf("규칙 %d개, 막은 줄 %d개: 조건 없는 줄이 규칙이 됐거나 막지 않았다: %+v", n, len(bad), got[0].Layer.Rules)
	}
	// 「전부」를 뜻하려면 *를 적는다. 그것은 그대로 규칙이 된다.
	f.Set("rule.0.1.runtime", "*")
	got, bad = ui.ApplyLayers(layerFiles(), f)
	if n := len(got[0].Layer.Rules); n != 2 || len(bad) != 0 {
		t.Fatalf("`*` 를 적었는데 규칙이 되지 않았다: %d개, 막은 줄 %d개", n, len(bad))
	}
}

// IC-UI16 — 줄을 지우는 방법은 **「제거」로 표시하는 것** 하나다. 표시한 줄은 값이 남아 있어도
// 파일에 쓰지 않는다. 그 방법이 먹지 않으면 화면에서 규칙을 뺄 길이 없다.
func TestApplyLayersRemovesAMarkedRule(t *testing.T) {
	f := url.Values{
		"rule.0.0.was": {"1"}, "rule.0.0.remove": {"1"},
		"rule.0.0.action": {"exclude"}, "rule.0.0.runtime": {"openssl"},
		"rule.0.0.lib": {"libcrypto.so.*"}, "rule.0.0.app_key": {"/usr/bin/python*"}, "rule.0.0.note": {"python runtime"},
	}
	got, bad := ui.ApplyLayers(layerFiles(), f)
	if n := len(got[0].Layer.Rules); n != 0 || len(bad) != 0 {
		t.Fatalf("표시한 줄이 남았다: 규칙 %d개, 막은 줄 %d개", n, len(bad))
	}
}

// IC-UI17 — 「행 추가」가 낸 규칙 줄이 화면과 같은 폼 이름을 쓰고, 다음 번호가 오른다.
func TestRuleRowFragment(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderRuleRow(&b, ui.KO, 1, 4); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{
		`name="rule.1.4.action"`, `name="rule.1.4.runtime"`, `name="rule.1.4.lib"`,
		`name="rule.1.4.app_key"`, `name="rule.1.4.note"`, "layer=1&amp;i=5", "hx-swap-oob",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("새 규칙 줄에 %q 가 없다:\n%s", want, body)
		}
	}
	// **빈 줄의 기본은 include다.** exclude가 기본이면 실수 한 번이 인벤토리를 지운다.
	if !strings.Contains(body, `<option value="include" selected`) {
		t.Error("빈 줄의 기본이 include 가 아니다")
	}
}

// IC-UI18 — 계층 파일을 주지 않으면 편집 표를 그리지 않는다. **저장할 곳이 없는 칸을
// 사람이 채우게 하지 않는다.**
func TestScopeScreenIsReadOnlyWithoutLayers(t *testing.T) {
	sf := scope.Session{Org: "acme", LayerDecisions: map[string]string{}}
	var b strings.Builder
	if err := ui.RenderScope(&b, ui.NewScopeView(sf, ui.Page{Title: "자산 스코프"})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), `name="rule.0.0.action"`) {
		t.Error("계층 파일 없이 편집 표를 그렸다")
	}
	var c strings.Builder
	if err := ui.RenderScope(&c, ui.NewScopeView(sf, ui.Page{Title: "자산 스코프"}).Editable(layerFiles())); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.String(), `name="rule.0.0.action"`) {
		t.Error("계층 파일을 줬는데 편집 표가 없다")
	}
}

// langToggle — 말 바꾸기 링크. **여기만 다른 말로 적는 것이 맞다** — 지금 말을 못 읽는
// 사람도 자기 말은 알아봐야 하므로, 영어 화면의 토글은 「한국어」라고 적힌다.
var langToggle = regexp.MustCompile(`<a class="(?:lang|langbtn)"[^>]*>[^<]*</a>`)

// hasHangul — 화면에 한글이 남아 있나. 토글은 덜어내고 본다.
func hasHangul(s string) string {
	s = langToggle.ReplaceAllString(s, "")
	for i, r := range s {
		if r >= 0xAC00 && r <= 0xD7A3 {
			from := max(0, i-70)
			return s[from:min(len(s), i+70)]
		}
	}
	return ""
}

// IC-UI29 — **화면마다 설명이 접혀 있다.**
//
// 여기는 날마다 여는 자리지 읽는 자리가 아닙니다. 절마다 설명을 펼쳐 두면 그만큼
// 표가 아래로 밀리고, 그 표를 보러 온 사람은 문장부터 지나쳐야 합니다. 설명을 없애는
// 대신 「도움말」로 접고, 필요한 사람만 폅니다.
func TestEveryScreenFoldsItsExplanations(t *testing.T) {
	page := ui.Page{Title: "t", Lang: ui.KO}

	d := decl.Declaration{Org: "acme", Scope: []string{"web"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}}}
	rv := review.Session{Scope: "org://acme", PolicyDecisions: map[string]string{"p": ""},
		Items: []review.Item{{ID: "a", Policy: "p", State: "UNDECLARED", Mandatory: true}}}
	sc := scope.Session{Org: "acme", LayerDecisions: map[string]string{"corp": ""}}

	for name, render := range map[string]func(w io.Writer) error{
		"decl":   func(w io.Writer) error { return ui.RenderDecl(w, ui.NewDeclView(d, page)) },
		"review": func(w io.Writer) error { return ui.RenderReview(w, ui.NewReviewView(rv, page)) },
		"scope": func(w io.Writer) error {
			return ui.RenderScope(w, ui.NewScopeView(sc, page).Editable(layerFiles()))
		},
	} {
		var b strings.Builder
		if err := render(&b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// 제목 옆의 ?(help)이든 단추 옆의 「도움말」(tip)이든 접어 둔 설명이다.
		if !strings.Contains(b.String(), `<details class="tip"`) && !strings.Contains(b.String(), `<details class="help"`) {
			t.Errorf("%s 화면에 접어 둔 설명이 없다", name)
		}
	}
}

// IC-UI31 — **가운데 줄을 지워도 뒤의 줄이 살아 남는다.**
//
// 「제거」는 그 줄을 화면에서 지웁니다. 번호는 빈 채로 남습니다 — 예전처럼 끊기는
// 자리에서 읽기를 멈추면 지운 줄 **뒤의 것이 저장에서 통째로 빠져도 오류가 보고되지 않고,**
// 사람은 지운 줄 하나만 사라졌다고 읽습니다.
func TestApplyDeclReadsPastRemovedRows(t *testing.T) {
	got, _ := ui.ApplyDecl(decl.Declaration{}, url.Values{
		"node.name.0": {"web"}, "node.ips.0": {"10.0.0.1"},
		// 1번 노드는 「제거」로 지워져 폼에 오지 않는다
		"node.name.2": {"db"}, "node.ips.2": {"10.0.0.2"},
		"asset.2.0.runtime": {"openssl"}, "asset.2.0.component": {"libssl"},
		// 자산도 가운데가 빈다
		"asset.2.2.runtime": {"jca"}, "asset.2.2.component": {"sunjce"},
		"edge.src.0": {"web"}, "edge.dst.0": {"db"}, "edge.port.0": {"5432"}, "edge.proto.0": {"TLS"},
		"edge.src.3": {"db"}, "edge.dst.3": {"web"}, "edge.port.3": {"443"}, "edge.proto.3": {"TLS"},
	})
	if strings.Join(got.Scope, ",") != "web,db" {
		t.Fatalf("지운 줄 뒤의 노드가 사라졌다: %v", got.Scope)
	}
	if len(got.Assets) != 2 || got.Assets[1].Component != "sunjce" {
		t.Fatalf("지운 줄 뒤의 자산이 사라졌다: %+v", got.Assets)
	}
	if len(got.Edges) != 2 || got.Edges[1].Port != 443 {
		t.Fatalf("지운 줄 뒤의 엣지가 사라졌다: %+v", got.Edges)
	}
}

// IC-UI32 — **제거는 묻고 지운다.** 잘못 누르면 적어 둔 것이 한 번에 사라지는 자리다.
// 그리고 지우는 것은 화면일 뿐이라, 파일에 닿으려면 저장해야 한다는 것도 물음이 알린다.
func TestRemoveButtonsAskFirst(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(sample(), ui.Page{Title: "선언", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	if n := strings.Count(body, `hx-confirm=`); n < 4 {
		t.Errorf("묻지 않고 지우는 자리가 있다 — hx-confirm %d개:\n%s", n, body)
	}
	for _, want := range []string{"저장해야 파일에 반영됩니다", "다시 불러오기", "저장하지 않고 고친 것을 버리고"} {
		if !strings.Contains(body, want) {
			t.Errorf("화면에 %q 가 없다", want)
		}
	}
}

// IC-UI33 — **런타임은 고르고, 낯선 이름은 지우지 않는다.**
//
// 손으로 적으면 오타 하나로 영원히 맞지 않는 선언이 됩니다. 대조는 그것을 「선언했는데
// 관측되지 않았다」로 올리고, 사람은 그 노드에서 그 모듈이 안 쓰인다고 읽습니다.
//
// 다만 파일에 있던 이름을 화면이 알리지 않고 바꿔 쓰면 선언이 사람 몰래 달라집니다 — 상류에
// 런타임이 늘었을 수도 있으므로, 모르는 이름도 고른 채로 남깁니다.
func TestRuntimeIsPickedFromAList(t *testing.T) {
	d := decl.Declaration{Scope: []string{"web"},
		Nodes:  []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}},
		Assets: []decl.Asset{{Node: "web", Runtime: "bouncycastle", Component: "bc-fips"}}}
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(d, ui.Page{Title: "선언", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	if !strings.Contains(body, `<select name="asset.0.0.runtime"`) {
		t.Errorf("런타임이 고르는 칸이 아니다:\n%s", body)
	}
	for _, want := range []string{`value="openssl"`, `value="jca"`, `value="bouncycastle"`} {
		if !strings.Contains(body, want) {
			t.Errorf("런타임 목록에 %q 가 없다", want)
		}
	}
	// 파일에 있던 이름이 고른 채로 남는다 — 저장해도 달라지지 않는다.
	got, _ := ui.ApplyDecl(d, url.Values{
		"node.name.0": {"web"}, "node.ips.0": {"10.0.0.1"},
		"asset.0.0.runtime": {"bouncycastle"}, "asset.0.0.component": {"bc-fips"},
	})
	if len(got.Assets) != 1 || got.Assets[0].Runtime != "bouncycastle" {
		t.Errorf("낯선 런타임이 사라졌다: %+v", got.Assets)
	}
}

// IC-UI34 — **컴포넌트를 어떻게 적는지 화면이 알린다.**
//
// 맞대는 방식이 **글자 그대로 같은가**입니다. 앞뒤 일부 일치도, <code>*</code> 같은 것도 없습니다.
// 그런데 관측 이름은 `.so` 뒤가 떼인 채로 오므로, 관측에 보이는 대로(`libssl.so.3`)
// 적으면 맞지 않습니다 — 그리고 그것이 오류로 드러나지 않은 채 미관측·UNDECLARED로 구분됩니다.
func TestComponentMatchingRuleIsOnScreen(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(sample(), ui.Page{Title: "선언", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{
		"글자 그대로 같아야",         // 일치 방식
		"libssl.so.3",        // 관측 이름을 어떻게 옮겨 적는지
		"libcrypto-fbc9a285", // 벤더링 해시는 떼지 않는다
		"jca-provider-chain",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("컴포넌트 설명에 %q 가 없다", want)
		}
	}
}

// IC-UI35 — **관측된 컴포넌트가 후보로 뜬다.**
//
// 컴포넌트는 글자 그대로 같아야 맞는데, 관측 이름은 `.so` 뒤가 떼인 채로 옵니다 —
// 대조 화면에 보이는 대로 옮겨 적다 틀리면 그것이 오류로 드러나지 않은 채 미관측·UNDECLARED로 구분됩니다.
// 관측 결과에 적힌 이름이 곧 맞는 이름이므로, 그것을 칸에서 고르게 합니다.
func TestObservedComponentsAreOffered(t *testing.T) {
	d := decl.Declaration{Scope: []string{"web"},
		Nodes:  []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}},
		Assets: []decl.Asset{{Node: "web", Runtime: "openssl", Component: "libssl"}}}
	v := ui.NewDeclView(d, ui.Page{Title: "선언", Lang: ui.KO}).WithObserved(
		map[string][]ui.DeclAsset{"web": {
			{Runtime: "openssl", Component: "libssl"},
			{Runtime: "openssl", Component: "libcrypto-fbc9a285"},
			{Runtime: "openssl", Component: "libssl"}, // 같은 것이 여러 번 관측된다
		}}, nil)
	if n := len(v.Nodes[0].Seen); n != 2 {
		t.Fatalf("후보가 %d개 — 같은 것이 겹쳐 있다: %+v", n, v.Nodes[0].Seen)
	}
	var b strings.Builder
	if err := ui.RenderDecl(&b, v); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{`<datalist id="seen-0">`, `value="libcrypto-fbc9a285"`, `list="seen-0"`} {
		if !strings.Contains(body, want) {
			t.Errorf("컴포넌트 칸에 %q 가 뜨지 않는다:\n%s", want, body)
		}
	}
}

// IC-UI36 — **관측이 없으면 후보도 없다.** 목록을 비워 두고 칸에만 매달면, 브라우저는
// 아무것도 뜨지 않으면서 고르는 칸처럼 보인다.
func TestNoObservationNoCandidates(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(sample(), ui.Page{Title: "선언", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), "<datalist") {
		t.Error("관측이 없는데 후보 목록이 있다")
	}
}

// IC-UI37 — **관측 이름을 적으면 그 노드에 붙는다.**
//
// 자산 대조는 노드 이름이 글자 그대로 같아야 맞습니다. collector가 자기가 붙인
// id로 보내면 선언한 자산은 전부 미관측으로, 관측된 자산은 전부 UNDECLARED로 오릅니다 —
// 선언이 틀려서가 아니라 이름이 서로 달라서입니다. 그 이름을 한 번 적어 두는 자리다.
func TestObservedNameRoundTrips(t *testing.T) {
	got, _ := ui.ApplyDecl(decl.Declaration{}, url.Values{
		"node.name.0": {"web"}, "node.ips.0": {"10.0.0.1"},
		"node.seen.0": {"node:1a2b, web.corp.example"},
	})
	if len(got.Nodes) != 1 || strings.Join(got.Nodes[0].ObservedAs, ",") != "node:1a2b,web.corp.example" {
		t.Fatalf("관측 이름이 저장되지 않았다: %+v", got.Nodes)
	}
	// 한 바퀴 돌려도 칸에 그대로 있다.
	v := ui.NewDeclView(got, ui.Page{Lang: ui.KO})
	if v.Nodes[0].ObservedAsText() != "node:1a2b, web.corp.example" {
		t.Fatalf("다시 그리면 달라진다: %q", v.Nodes[0].ObservedAsText())
	}
}

// IC-UI38 — **붙지 않은 관측 이름이 후보로 뜬다.** 어디에도 안 붙었다는 것은 그
// 노드의 자산이 통째로 UNDECLARED로 오른다는 뜻이라, 사람이 가장 먼저 볼 이름이다.
func TestUnmatchedNodeNamesAreOffered(t *testing.T) {
	d := decl.Declaration{Scope: []string{"web"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}}}
	v := ui.NewDeclView(d, ui.Page{Title: "선언", Lang: ui.KO}).
		WithObserved(nil, []string{"node:48596282fd2faf23"})
	var b strings.Builder
	if err := ui.RenderDecl(&b, v); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{`<datalist id="seen-nodes">`, `value="node:48596282fd2faf23"`, `list="seen-nodes"`} {
		if !strings.Contains(body, want) {
			t.Errorf("관측 이름 칸에 %q 가 뜨지 않는다:\n%s", want, body)
		}
	}
}

// IC-UI39 — **플랫폼 조치는 그렇다고 알린다.**
//
// CNG 항목은 계획의 provider 칸이 빕니다 — 갈아 끼울 대상이 없고, FIPS 여부는 알 수
// 없기 때문입니다(§2.5). 화면이 말하지 않으면 **빠뜨린 것으로 읽힙니다.**
func TestPlatformActionIsMarkedInTheQueue(t *testing.T) {
	sf := review.Session{Scope: "org://acme", PolicyDecisions: map[string]string{"p": ""},
		Items: []review.Item{
			{ID: "win-01|cng|cng-providers", Policy: "p", Runtime: "cng", State: "UNDECLARED"},
			{ID: "web|openssl|libssl", Policy: "p", Runtime: "openssl", State: "UNDECLARED"},
		}}
	var b strings.Builder
	if err := ui.RenderReview(&b, ui.NewReviewView(sf, ui.Page{Title: "판정", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	if n := strings.Count(body, "플랫폼 조치"); n != 2 { // 항목 하나 + 도움말 하나
		t.Errorf("「플랫폼 조치」가 %d번 — CNG 항목에만 붙어야 한다:\n%s", n, body)
	}
}

// IC-UI19 — **영어 화면에 한글이 남아 있지 않다.**
//
// 문구를 하나 옮기지 않으면 그 자리만 한국어로 뜹니다. 눈으로는 못 찾습니다 — 화면
// 넷에 문구가 200개 가까이 있고, 새 문구는 계속 늘어납니다. 그래서 **화면을 통째로
// 영어로 그려 놓고 한글이 한 글자라도 있으면 막습니다.**
//
// 입력은 전부 아스키로 둡니다 — 노드 이름 같은 값까지 잡으면 이 케이스가 거짓으로 웁니다.
func TestEnglishScreensHaveNoKorean(t *testing.T) {
	page := ui.Page{Title: "t", Subtitle: "s", Lang: ui.EN, LangHref: "/?lang=ko",
		Steps: ui.StepsFor(ui.EN, ui.ScreenScope, ui.Screens{Decl: true, Scope: true, Survey: true}, ui.StepState{})}

	d := decl.Declaration{Org: "acme", Scope: []string{"web"},
		Nodes:  []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}},
		Assets: []decl.Asset{{Node: "web", Runtime: "openssl", Component: "libssl"}},
		Edges:  []decl.Edge{{Src: "web", Dst: "web", Port: 443, Proto: "TLS"}}}

	rv := review.Session{Scope: "org://acme", PolicyDecisions: map[string]string{"p": ""},
		Items:    []review.Item{{ID: "a", Policy: "p", State: "UNDECLARED", Mandatory: true}},
		Autopass: []review.Item{{ID: "b", Policy: "p", State: "CONFIRMED", Conf: 0.9}}}

	sc := scope.Session{Org: "acme", LayerDecisions: map[string]string{"corp": ""},
		Changes: []scope.ChangeItem{{ID: "r1", Layer: "corp", Kind: scope.KindAdded,
			Rule: "exclude:openssl/lib/app", Audited: true}},
		Merged: []scope.Rule{{Action: "exclude", Runtime: "openssl", Lib: "lib", AppKey: "app"}}}

	for name, render := range map[string]func(w io.Writer) error{
		"decl":   func(w io.Writer) error { return ui.RenderDecl(w, ui.NewDeclView(d, page)) },
		"review": func(w io.Writer) error { return ui.RenderReview(w, ui.NewReviewView(rv, page)) },
		"scope": func(w io.Writer) error {
			return ui.RenderScope(w, ui.NewScopeView(sc, page).Editable(layerFiles()))
		},
		"row":     func(w io.Writer) error { return ui.RenderRow(w, ui.EN, ui.KindNode, 0, 0) },
		"ruleRow": func(w io.Writer) error { return ui.RenderRuleRow(w, ui.EN, 0, 0) },
	} {
		var b strings.Builder
		if err := render(&b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if around := hasHangul(b.String()); around != "" {
			t.Errorf("%s 화면을 영어로 그렸는데 한글이 남았다:\n   …%s…", name, around)
		}
	}
}

// IC-UI20 — **같은 화면이 두 말로 뜬다.** 한쪽만 그려지면 토글이 장식이 된다.
func TestScreenRendersInBothLanguages(t *testing.T) {
	sc := scope.Session{Org: "acme", LayerDecisions: map[string]string{}}
	for _, tc := range []struct {
		lang ui.Lang
		want string
	}{
		{ui.KO, "규칙을 적는 법"},
		{ui.EN, "How to write a rule"},
	} {
		var b strings.Builder
		page := ui.Page{Title: "t", Lang: tc.lang}
		if err := ui.RenderScope(&b, ui.NewScopeView(sc, page).Editable(layerFiles())); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(b.String(), tc.want) {
			t.Errorf("%s 화면에 %q 가 없다", tc.lang, tc.want)
		}
	}
}

// IC-UI24 — **걸러 낸 것을 전부로 읽게 하지 않는다.**
//
// 「5개 중 2개」의 두 숫자는 한국어와 영어에서 자리가 뒤집힙니다(「전체 중 몇 개」 ↔
// 「몇 개 of 전체」). 자리를 번호로 고정하지 않으면 **한쪽 말에서만 숫자 둘이 바뀌어**
// 뜨고, 그 화면을 보는 사람은 걸러 낸 것을 전부로 읽습니다.
func TestShowingCountIsRightInBothLanguages(t *testing.T) {
	r := &report.Result{
		Assets: []reconcile.Reconciled{
			{Key: reconcile.AssetKey{NodeID: "web", Runtime: "openssl", Component: "libssl"}, State: "UNDECLARED"},
			{Key: reconcile.AssetKey{NodeID: "web", Runtime: "openssl", Component: "libcrypto"}, State: "CONFIRMED"},
			{Key: reconcile.AssetKey{NodeID: "db", Runtime: "jca", Component: "provider"}, State: "CONFIRMED"},
		},
	}
	for _, lang := range []ui.Lang{ui.KO, ui.EN} {
		var b strings.Builder
		v := ui.NewInventoryView(r, ui.Filter{Q: "libssl"}, ui.Page{Title: "t", Lang: lang})
		if err := ui.RenderInventory(&b, v); err != nil {
			t.Fatal(err)
		}
		if len(v.Assets) != 1 || v.TotalAssets != 3 {
			t.Fatalf("%s: 좁힌 결과가 %d/%d", lang, len(v.Assets), v.TotalAssets)
		}
		body := b.String()
		// 전체 3, 보이는 것 1 — 두 말 모두 그렇게 읽혀야 한다.
		want := "3개 중 <b>1개</b>"
		if lang == ui.EN {
			want = "<b>1</b> of 3"
		}
		if !strings.Contains(body, want) {
			t.Errorf("%s 화면에 %q 가 없다 — 숫자가 뒤집혔을 수 있다", lang, want)
		}
	}
}

// IC-UI25 — **찾기는 아무 칸에나 걸린다.** 어느 칸인지 미리 고르게 하면 찾는 사람이
// 그 칸을 알아야 합니다 — 무엇을 찾는지 모를 때 여는 화면인데.
func TestInventoryFilterMatchesAnyColumn(t *testing.T) {
	r := &report.Result{
		Assets: []reconcile.Reconciled{
			{Key: reconcile.AssetKey{NodeID: "pay-db", Runtime: "openssl", Component: "libssl"}, State: "CONFIRMED"},
			{Key: reconcile.AssetKey{NodeID: "web-gw", Runtime: "jca", Component: "provider"}, State: "UNDECLARED"},
		},
	}
	page := ui.Page{Title: "t", Lang: ui.EN}
	for _, tc := range []struct {
		q    string
		want int
	}{
		{"pay-db", 1}, // 노드
		{"jca", 1},    // 런타임
		{"libssl", 1}, // 컴포넌트
		{"UNDECL", 1}, // 상태
		{"", 2},       // 안 좁히면 전부
		{"없는것", 0},    // 없는 것은 없다고 한다
	} {
		got := len(ui.NewInventoryView(r, ui.Filter{Q: tc.q}, page).Assets)
		if got != tc.want {
			t.Errorf("q=%q → %d개 (want %d)", tc.q, got, tc.want)
		}
	}
	// 상태로 좁히는 것은 자유 문자열과 따로다 — 둘 다 주면 둘 다 걸린다.
	v := ui.NewInventoryView(r, ui.Filter{Q: "web", State: "CONFIRMED"}, page)
	if len(v.Assets) != 0 {
		t.Errorf("상태와 문자열이 함께 걸리지 않는다: %+v", v.Assets)
	}
}

// IC-UI26 — **한 표가 두 목록을 대신한다.**
//
// 선언 파일에는 「관리 대상 노드」(`scope`)와 「노드 주소」(`nodes`)가 따로 있었고,
// 화면도 그렇게 둘로 물었습니다. 그래서 **같은 것을 두 번 적게 하고**, 어긋나면 짚어
// 줬습니다 — 한 곳에 적었으면 애초에 생기지 않을 어긋남입니다.
//
// 합친 표에서: 스코프에만 있던 노드는 IP가 빈 줄로, 주소 표에만 있던 노드도 한 줄로
// 올라옵니다. **아직 IP를 모르는 노드**를 적는 길은 그대로 남습니다 — IP 칸을 비우면
// 그것이 예전의 「스코프에만 있는 노드」입니다.
func TestDeclMergesScopeAndAddressesIntoOneTable(t *testing.T) {
	d := decl.Declaration{
		Scope: []string{"web", "db"}, // db는 주소 표에 없다
		Nodes: []decl.Node{
			{Name: "web", IPs: []string{"10.0.0.1"}},
			{Name: "cache", IPs: []string{"10.0.0.9"}}, // 스코프에 없다
		},
	}
	v := ui.NewDeclView(d, ui.Page{Title: "선언", Lang: ui.KO})
	var names []string
	for _, n := range v.Nodes {
		names = append(names, n.Name+"="+strings.Join(n.IPs, ","))
	}
	// 스코프 순서가 앞이고, 주소 표에만 있던 것이 뒤에 붙는다.
	if got := strings.Join(names, " "); got != "web=10.0.0.1 db= cache=10.0.0.9" {
		t.Fatalf("합쳐진 표가 다르다: %s", got)
	}
}

// IC-UI27 — **IP가 없는 노드는 저장하지 않는다.**
//
// IP가 없으면 관측에 찍힌 주소를 이 이름과 이을 근거가 없습니다. 예전에는 그런 줄을 저장에서 빼고 알렸는데,
// 그러면 마지막 IP를 실수로 지운 기존 노드와 그 자산이 함께 빠졌습니다. 이제 IP 칸을 짚고 선언을 만들지
// 않습니다. 아무것도 적지 않은 새 줄만 버립니다.
func TestApplyDeclRefusesANodeWithoutAnIP(t *testing.T) {
	_, bad := ui.ApplyDecl(decl.Declaration{}, url.Values{
		"node.name.0": {"web"}, "node.ips.0": {"10.0.0.1"},
		"node.name.1": {"db"}, "node.ips.1": {" "}, // 새 줄에 이름만 적었다
		"node.name.2": {""}, "node.ips.2": {""}, // 쓰지 않은 새 줄은 버린다
		"node.was.3": {"cache"}, "node.name.3": {"cache"}, "node.ips.3": {""}, // 기존 노드의 마지막 IP를 지웠다
		"asset.3.0.was": {"libssl"}, "asset.3.0.runtime": {"openssl"}, "asset.3.0.component": {"libssl"},
	})
	if got := codes(bad); got != "node.ips.1=ip-missing node.ips.2=ip-missing" {
		t.Fatalf("막은 칸이 다르다: %q", got)
	}
	got, bad := ui.ApplyDecl(decl.Declaration{}, url.Values{
		"node.name.0": {"web"}, "node.ips.0": {"10.0.0.1"},
		"node.name.2": {""}, "node.ips.2": {""},
	})
	if len(bad) != 0 || strings.Join(got.Scope, ",") != "web" || len(got.Nodes) != 1 {
		t.Fatalf("쓰지 않은 새 줄: 막은 칸 %q, 선언 %+v", codes(bad), got)
	}
}

// IC-UI30 — **손으로 고친 파일의 IP 없는 이름은 표에 올린다.**
//
// 그 줄은 IP를 채우거나 「제거」해야 저장됩니다(IC-UI27). 화면에서 지워 버리면 IP를 채워 넣을 자리조차 없어집니다.
func TestScopeOnlyNameStillShowsForFixing(t *testing.T) {
	v := ui.NewDeclView(decl.Declaration{Scope: []string{"web", "db"},
		Nodes: []decl.Node{{Name: "web", IPs: []string{"10.0.0.1"}}}}, ui.Page{Lang: ui.KO})
	if len(v.Nodes) != 2 || v.Nodes[1].Name != "db" || len(v.Nodes[1].IPs) != 0 {
		t.Fatalf("IP 없는 이름이 표에서 사라졌다: %+v", v.Nodes)
	}
}

// IC-U26 — **요약과 편집 폼이 한 화면에 있다.**
//
// 요약은 무엇을 할지 가리키기만 하고, 고치는 일은 지금 쓰던 그 칸에서 합니다. 폼이
// 빠지면 가리키기만 하고 고칠 자리가 없는 화면이 됩니다.
func TestDeclNextCarriesSummaryAndForm(t *testing.T) {
	var b strings.Builder
	if err := ui.RenderDecl(&b, ui.NewDeclView(sample(), ui.Page{Title: "선언", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{
		`class="ui-next"`,      // 새 스타일을 가두는 울타리
		`<h2 class="eyebrow">`, // 화면의 제목(설명 문장은 두지 않는다)
		`id="decl-edit"`,       // 요약에서 폼으로 보내는 자리
		`action="/decl/save"`,  // 폼은 지금 쓰던 그 저장 경로다
		`name="node.name.0"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("%q 가 없다 — 요약과 폼 가운데 한쪽이 빠졌다", want)
		}
	}
}

// IC-U27 — **연결할 이름이 없으면 없다고 적는다.**
//
// 빈 자리는 「아직 안 불러온 것」으로 읽힙니다. 할 일이 없다는 것도 알려 주어야 사람이
// 다음 단계로 넘어갑니다.
func TestDeclNextTellsWhenNothingIsLeft(t *testing.T) {
	page := ui.Page{Title: "선언", Lang: ui.KO}

	var quiet strings.Builder
	if err := ui.RenderDecl(&quiet, ui.NewDeclView(sample(), page)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(quiet.String(), "연결할 관측 이름이 없습니다") {
		t.Error("할 일이 없는데 그렇다고 적지 않았다")
	}
	if strings.Contains(quiet.String(), `class="next"`) {
		t.Error("할 일이 없는데 경고 상자를 띄웠다")
	}

	v := ui.NewDeclView(sample(), page).WithObserved(nil, []string{"node:1a2b", "node:3c4d"})
	var loud strings.Builder
	if err := ui.RenderDecl(&loud, v); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"관측 이름이 2개 있습니다", "node:1a2b", "node:3c4d"} {
		if !strings.Contains(loud.String(), want) {
			t.Errorf("%q 가 없다 — 붙지 않은 이름을 그대로 보여 주어야 고칠 수 있다", want)
		}
	}
}

// IC-U28 — **요약의 숫자는 뷰가 센다.**
//
// templ 안에서 세면 같은 계산이 화면마다 흩어지고, 그러면 화면과 요약이 다른 답을 내는
// 날이 옵니다. 자산은 노드에 흩어져 있어 합쳐 세야 합니다.
func TestDeclSummaryCounts(t *testing.T) {
	d := sample()
	d.Nodes = append(d.Nodes, decl.Node{Name: "db", IPs: []string{"10.0.0.2"}})
	d.Assets = append(d.Assets, decl.Asset{Node: "db", Runtime: "jca", Component: "jca-provider-chain"})

	v := ui.NewDeclView(d, ui.Page{Title: "선언", Lang: ui.KO}).WithObserved(nil, []string{"node:1a2b"})
	got := v.Summary()
	if got.Nodes != 2 || got.Assets != 2 || got.Unlinked != 1 {
		t.Fatalf("센 값이 %+v — 노드 2 · 자산 2 · 안 붙은 이름 1 이어야 한다", got)
	}
}

// IC-U29 — **관측된 자산이 있으면 그 노드에는 관측이 붙은 것이다.**
//
// 배지가 상태를 잘못 말하면 사람은 멀쩡한 노드를 고치러 갑니다. 가르는 것은 그 노드에서
// 관측된 자산이 있는지이고, 없을 때 어디에도 안 붙은 이름이 남아 있으면 그 가운데 하나일
// 수 있으니 고르라고 띄웁니다.
func TestDeclNextLinkTag(t *testing.T) {
	page := ui.Page{Title: "선언", Lang: ui.KO}
	seen := map[string][]ui.DeclAsset{"web": {{Runtime: "openssl", Component: "libssl"}}}

	linked := ui.NewDeclView(sample(), page).WithObserved(seen, nil)
	if tag, warn := linked.LinkTag(linked.Nodes[0]); tag.In(ui.KO) != "연결됨" || warn {
		t.Errorf("관측이 붙은 노드를 %q(warn=%v) 로 말한다", tag.In(ui.KO), warn)
	}

	candidate := ui.NewDeclView(sample(), page).WithObserved(nil, []string{"node:1a2b"})
	if tag, warn := candidate.LinkTag(candidate.Nodes[0]); tag.In(ui.KO) != "연결 후보 있음" || !warn {
		t.Errorf("고를 후보가 있는데 %q(warn=%v) 로 말한다", tag.In(ui.KO), warn)
	}

	awaiting := ui.NewDeclView(sample(), page).WithObserved(nil, nil)
	if tag, warn := awaiting.LinkTag(awaiting.Nodes[0]); tag.In(ui.KO) != "관측 대기" || warn {
		t.Errorf("관측도 후보도 없는데 %q(warn=%v) 로 말한다", tag.In(ui.KO), warn)
	}
}

// IC-U32 — **카드는 그 노드의 줄로 보낸다.**
//
// 폼 머리로 보내면 노드가 여럿일 때 어느 줄을 고쳐야 하는지 다시 찾아야 하고, 그러면
// 요약이 가리킨 뜻이 사라집니다. 「연결 검토」도 마찬가지로 **붙일 데가 있는 첫 노드**로
// 갑니다. 그런 노드가 없으면 폼 머리로 갑니다.
func TestDeclNextLinksToTheRightNode(t *testing.T) {
	d := sample()
	d.Nodes = append(d.Nodes, decl.Node{Name: "db", IPs: []string{"10.0.0.2"}})
	page := ui.Page{Title: "선언", Lang: ui.KO}

	var b strings.Builder
	v := ui.NewDeclView(d, page).WithObserved(
		map[string][]ui.DeclAsset{"web": {{Runtime: "openssl", Component: "libssl"}}},
		[]string{"node:1a2b"})
	if err := ui.RenderDecl(&b, v); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{`href="#node-0"`, `href="#node-1"`} {
		if !strings.Contains(body, want) {
			t.Errorf("%q 가 없다 — 카드가 제 노드로 보내지 않는다", want)
		}
	}
	// web은 관측이 붙었으니 건너뛰고 db로 간다.
	if got := v.FirstToLinkAnchor(); got != "node-1" {
		t.Errorf("「연결 검토」가 %q 로 간다 — 관측이 붙은 노드는 건너뛰어야 한다", got)
	}

	// 붙일 데가 없으면 폼 머리로.
	all := ui.NewDeclView(sample(), page).WithObserved(
		map[string][]ui.DeclAsset{"web": {{Runtime: "openssl", Component: "libssl"}}}, nil)
	if got := all.FirstToLinkAnchor(); got != "decl-edit" {
		t.Errorf("할 일이 없는데 %q 로 간다", got)
	}
}

// IC-U33 — **절차 카드가 지금 상태를 한 줄로 알린다.**
//
// 번호와 이름만 있는 탭은 어디부터 볼지 말해 주지 않습니다. 아직 세지 않는 화면은
// **그렇다고 적습니다** — 빈 자리는 「할 일이 없다」로 읽힙니다.
func TestStepsCarryState(t *testing.T) {
	// 선언은 카드가 아니다. 01 관측에 속하고, 그 화면(ScreenDecl)에 있을 때 관측 카드가 「지금 여기」다. 선언의 상태 한 줄은
	// 관측 화면의 첫 구역이 보인다(DeclState).
	open := ui.Screens{Decl: true, Scope: true, Observe: true, Survey: true, Inventory: true}
	st := ui.StepState{Decl: &ui.DeclSummary{Nodes: 3, Unlinked: 2}, Observe: &ui.ObserveSummary{NoRemote: true}}
	steps := ui.StepsFor(ui.KO, ui.ScreenDecl, open, st)
	if len(steps) != 4 {
		t.Fatalf("카드가 %d개 — 절차는 넷이다", len(steps))
	}
	if state, dot := ui.DeclState(ui.KO, open, st); state != "연결할 관측 이름 2개" || dot != "warn" {
		t.Errorf("선언의 상태가 %q(%s) — 센 값을 말해야 한다", state, dot)
	}
	if !steps[0].Here || steps[0].Num != "01" || steps[0].Href != ui.ScreenObserve {
		t.Error("선언 화면에서 01 관측 카드를 짚지 않았다")
	}
	for _, st := range steps[1:] {
		if st.State == "" {
			t.Errorf("%s 카드가 빈 상태다 — 아직 세지 않는다고 적어야 한다", st.Num)
		}
	}

	if _, dot := ui.DeclState(ui.KO, open, ui.StepState{Decl: &ui.DeclSummary{Nodes: 3}}); dot != "ok" {
		t.Errorf("붙일 이름이 없는데 점이 %q 다", dot)
	}
}

// IC-U34 — **입력을 주지 않은 화면은 닫힌 카드다.**
//
// 없는 것을 눌러 보게 하지 않습니다. 다만 카드는
// **자리를 비우지 않고 왜 닫혔는지 적습니다** — 넷이 늘 보여야 절차가 몇 걸음인지 읽힙니다.
func TestStepsMarkWhatIsClosed(t *testing.T) {
	steps := ui.StepsFor(ui.KO, ui.ScreenReview, ui.Screens{}, ui.StepState{})
	if len(steps) != 4 {
		t.Fatalf("닫혔다고 카드를 뺐다: %d개", len(steps))
	}
	if steps[0].Open || steps[0].State != "입력 파일을 주지 않았습니다" {
		t.Errorf("관측 카드가 open=%v %q", steps[0].Open, steps[0].State)
	}
	// 판정은 입력이 따로 없어 늘 열린다.
	if !steps[2].Open {
		t.Error("판정 카드가 닫혔다")
	}
}

// scopeSession — 요약을 재는 데 쓰는 스코프 세션. 변경 셋 가운데 둘은 근거가 있고
// 하나는 없다 — **근거 없는 것이 확정을 막는 자리**라 그 수를 따로 센다.
func scopeSession() scope.Session {
	return scope.Session{
		Org: "acme", LayerDecisions: map[string]string{"corp": "", "pay": ""},
		Changes: []scope.ChangeItem{
			{ID: "a", Layer: "corp", Kind: scope.KindAdded, Audited: true},
			{ID: "b", Layer: "corp", Kind: scope.KindRemoved},
			{ID: "c", Layer: "pay", Kind: scope.KindAdded, Audited: true},
		},
	}
}

// IC-U36 — **스코프 요약도 뷰가 센다.** 계층과 규칙은 자리가 갈려 있어 합쳐 세야 한다.
//
// **근거가 필요한 수를 따로 셉니다.** 다 승인해 놓고 확정이 막히면 사람은 무엇이
// 모자란지 화면에서 알 수 없습니다.
func TestScopeSummaryCounts(t *testing.T) {
	v := ui.NewScopeView(scopeSession(), ui.Page{Title: "스코프", Lang: ui.KO})
	got := v.Summary()
	if got.Changes == 0 {
		t.Fatalf("판정할 변경을 하나도 세지 않았다: %+v", got)
	}
	if got.Audited > got.Changes {
		t.Errorf("근거 필요 %d 가 변경 %d 보다 많다", got.Audited, got.Changes)
	}
}

// surveyResult — 요약을 재는 대조 결과. 셋 가운데 하나는 **다시 관측해 봐야 하는** 것이다.
func surveyResult(rescan bool) *report.Result {
	return &report.Result{
		Org: "acme",
		Assets: []reconcile.Reconciled{
			{Key: reconcile.AssetKey{NodeID: "web", Runtime: "openssl", Component: "libssl"},
				State: "UNDECLARED"},
			{Key: reconcile.AssetKey{NodeID: "web", Runtime: "openssl", Component: "libcrypto"},
				State: "CONFIRMED"},
			{Key: reconcile.AssetKey{NodeID: "db", Runtime: "jca", Component: "provider"},
				State: "UNOBSERVED", RescanCandidate: rescan},
		},
	}
}

// IC-U38 — **대조 요약은 세 상태를 그대로 세고, 재관측 후보를 따로 센다.**
//
// 확정된 것은 기계가 답을 냈으므로 「사람이 볼 항목」에서 뺍니다. 재관측 후보는 상태가
// 아니라 **그 상태를 믿어도 되는지**를 말하므로 따로 셉니다.
func TestSurveySummaryCounts(t *testing.T) {
	page := ui.Page{Title: "대조", Lang: ui.KO}
	got := ui.NewSurveyView(surveyResult(true), page).Summary()
	if got.Undeclared != 1 || got.Unobserved != 1 || got.Confirmed != 1 {
		t.Fatalf("상태를 %+v 로 셌다", got)
	}
	if got.ToJudge != 2 {
		t.Errorf("사람이 볼 항목을 %d 로 셌다 — 확정된 것은 빼야 한다", got.ToJudge)
	}
	if got.Rescan != 1 {
		t.Errorf("재관측 후보를 %d 로 셌다", got.Rescan)
	}
}

// IC-U39 — **재관측 후보가 판정보다 앞선다.**
//
// 못 본 것을 없는 것으로 확정하는 실수가 이 도구가 막으려는 바로 그 자리입니다. 관측이
// 아직 닿지 않았는데 UNOBSERVED를 부재로 읽으면 **실재하는 자산이 장부에서 사라집니다.**
func TestSurveyNextWarnsBeforeJudging(t *testing.T) {
	page := ui.Page{Title: "대조", Lang: ui.KO}

	var loud strings.Builder
	if err := ui.RenderSurvey(&loud, ui.NewSurveyView(surveyResult(true), page)); err != nil {
		t.Fatal(err)
	}
	body := loud.String()
	warn := strings.Index(body, "관측 범위가 부족합니다")
	judge := strings.Index(body, "data-survey-to-judge")
	if warn < 0 || judge < 0 {
		t.Fatalf("경고(%d)나 판정 안내(%d)가 없다", warn, judge)
	}
	if warn > judge {
		t.Error("판정 안내가 재관측 경고보다 먼저 나온다 — 못 본 것을 없는 것으로 확정하게 된다")
	}

	// 재관측할 것이 없으면 그 경고는 뜨지 않는다. 늘 뜨는 경고는 아무도 안 읽는다.
	var quiet strings.Builder
	if err := ui.RenderSurvey(&quiet, ui.NewSurveyView(surveyResult(false), page)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(quiet.String(), "관측 범위가 부족합니다") {
		t.Error("재관측할 것이 없는데 경고를 띄웠다")
	}
}

// reviewSession — 요약을 재는 판정 세션. 정책 둘 가운데 하나만 결론이 차 있다.
func reviewSession(concluded, reviewer, signature string) review.Session {
	return review.Session{
		// 실제 세션은 열 때 규칙 판을 박는다. 비어 있으면 옛 빌드의 파일로 보고 규칙 전환 상자가 대신 나온다.
		Scope: "org://acme", Reviewer: reviewer, Signature: signature, RulesetVersion: review.RulesetVersion,
		PolicyDecisions: map[string]string{"openssl/libssl": concluded, "jca/provider": ""},
		Items: []review.Item{
			{ID: "a", Policy: "openssl/libssl", Mandatory: true},
			{ID: "b", Policy: "jca/provider", Mandatory: true},
			{ID: "c", Policy: "jca/provider", Mandatory: true},
		},
	}
}

// IC-U41 — **확정을 막는 것은 정책 수가 아니라 그 정책이 안고 있는 필수 항목이다.**
//
// 결론이 빈 정책 하나가 필수 항목 셋을 안고 있으면, 남은 것은 하나가 아니라 셋입니다.
// 서명은 **승인자와 서명이 둘 다** 차야 채운 것입니다.
func TestReviewSummaryCounts(t *testing.T) {
	page := ui.Page{Title: "판정", Lang: ui.KO}

	got := ui.NewReviewView(reviewSession("교체한다", "", ""), page).Summary()
	if got.Policies != 2 || got.Open != 1 {
		t.Fatalf("정책을 %+v 로 셌다", got)
	}
	if got.Mandatory != 2 {
		t.Errorf("남은 필수 항목을 %d 로 셌다 — 결론이 빈 정책이 안고 있는 수여야 한다", got.Mandatory)
	}
	if got.Signed {
		t.Error("승인자도 서명도 없는데 채웠다고 본다")
	}
	// 하나만 있으면 채운 것이 아니다.
	half := ui.NewReviewView(reviewSession("교체한다", "김검토", ""), page).Summary()
	if half.Signed {
		t.Error("서명 없이 승인자만 있는데 채웠다고 본다")
	}
}

// IC-U42 — **무엇이 확정을 막는지 갈라 적는다.**
//
// 결론이 빈 정책과 서명은 서로 다른 이유로 확정을 막습니다. 화면이 둘을 뭉뚱그리면
// 사람은 **결론을 다 채워 놓고 왜 여전히 막히는지 모릅니다.**
func TestReviewNextSaysWhatBlocksFinalizing(t *testing.T) {
	page := ui.Page{Title: "판정", Lang: ui.KO}
	render := func(sf review.Session) string {
		var b strings.Builder
		if err := ui.RenderReview(&b, ui.NewReviewView(sf, page)); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}

	// 결론도 서명도 모자랄 때
	if got := render(reviewSession("교체한다", "", "")); !strings.Contains(got, "남은 필수 판정 2건, 승인 서명도 남았습니다") {
		t.Error("결론과 서명이 함께 모자란 것을 말하지 않는다")
	}
	// 결론은 다 찼고 서명만 없을 때
	full := reviewSession("교체한다", "", "")
	full.PolicyDecisions["jca/provider"] = "뺀다"
	if got := render(full); !strings.Contains(got, "승인 서명이 남았습니다") {
		t.Error("결론이 다 찼는데 서명이 남았다고 말하지 않는다")
	}
	// 둘 다 찼을 때
	ready := reviewSession("교체한다", "김검토", "서명")
	ready.PolicyDecisions["jca/provider"] = "뺀다"
	got := render(ready)
	if !strings.Contains(got, "확정할 수 있습니다") {
		t.Error("다 찼는데 확정할 수 있다고 말하지 않는다")
	}
	if strings.Contains(got, "남았습니다") {
		t.Error("다 찼는데 아직 남았다고 말한다")
	}
}

// IC-U44 — **살아 있는 승인은 다시 볼 것이 아니다.**
//
// 제외분 재검토는 「승인이 없거나 만료된 것」만 셉니다(`Reason`이 비면 승인이 살아
// 있다는 뜻입니다). 전부 세면 **뺄 때마다 재검토 수가 늘어** 아무도 그 숫자를 안 봅니다.
func TestInventorySummaryCounts(t *testing.T) {
	v := ui.NewInventoryView(surveyResult(false), ui.Filter{}, ui.Page{Title: "조회", Lang: ui.KO})
	v.Unseen = []ui.UnseenRow{
		{Subject: "a", Reason: "never_judged", StillObserved: true},
		{Subject: "b"}, // 살아 있는 승인
		{Subject: "c", Reason: "approval_stale"},
	}
	v.Stale = []ui.JudgmentRow{{Subject: "d"}}

	got := v.Summary()
	if got.Assets != 3 {
		t.Errorf("자산을 %d 로 셌다", got.Assets)
	}
	if got.Unseen != 2 {
		t.Errorf("재검토 대상을 %d 로 셌다 — 살아 있는 승인은 빼야 한다", got.Unseen)
	}
	if got.Stale != 1 {
		t.Errorf("근거가 바뀐 판정을 %d 로 셌다", got.Stale)
	}
}

// IC-U45 — **걸리는 것이 없으면 없다고 적는다.**
//
// 이 화면은 절차의 한 단계가 아니라 아무 때나 들어오는 자리입니다. 빈 자리를 두면
// 「아직 안 불러온 것」으로 읽힙니다.
func TestInventoryNextTellsWhenNothingIsFlagged(t *testing.T) {
	page := ui.Page{Title: "조회", Lang: ui.KO}

	var quiet strings.Builder
	if err := ui.RenderInventory(&quiet, ui.NewInventoryView(surveyResult(false), ui.Filter{}, page)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(quiet.String(), "지금 걸리는 것이 없습니다") {
		t.Error("걸리는 것이 없는데 그렇다고 적지 않았다")
	}

	v := ui.NewInventoryView(surveyResult(false), ui.Filter{}, page)
	v.Unseen = []ui.UnseenRow{{Subject: "a", Reason: "never_judged"}}
	var loud strings.Builder
	if err := ui.RenderInventory(&loud, v); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(loud.String(), "제외분 재검토") {
		t.Error("걸리는 것이 있는데 카드를 세우지 않았다")
	}
	if strings.Contains(loud.String(), "지금 걸리는 것이 없습니다") {
		t.Error("걸리는 것이 있는데 없다고 적었다")
	}
}

// IC-U46 — **조회는 절차 카드에 넣지 않는다.**
//
// 단계가 아니라 아무 때나 들어오는 자리라, 번호를 달면 ④ 다음에 하는 일로 읽힙니다.
// 옛 이동 링크가 조회에만 번호를 안 붙인 것과 같은 선입니다.
func TestInventoryIsNotAStep(t *testing.T) {
	steps := ui.StepsFor(ui.KO, ui.ScreenInventory,
		ui.Screens{Decl: true, Scope: true, Survey: true, Inventory: true}, ui.StepState{})
	if len(steps) != 4 {
		t.Fatalf("절차 카드가 %d개 — 조회가 섞였다", len(steps))
	}
	for _, st := range steps {
		if st.Href == ui.ScreenInventory {
			t.Error("조회가 절차 카드에 들어갔다")
		}
	}
}

// IC-UI40 — **자동통과 항목의 계획 칸도 폼에서 세션으로 얹힌다.** 리뷰 항목과 같은 이름의 칸을 쓰고,
// 결론은 리뷰 항목에만 얹힌다. 되돌림 메모도 계획 축의 칸이라 함께 온다.
func TestApplyReviewWritesAutopassPlanFields(t *testing.T) {
	sf := review.Session{
		PolicyDecisions: map[string]string{"p": ""},
		Items:           []review.Item{{ID: "a", Policy: "p"}},
		Autopass:        []review.Item{{ID: "b", Policy: "p", State: "CONFIRMED"}},
	}
	got := ui.ApplyReview(sf, url.Values{
		"plan:b": {"on"}, "kind:b": {"REMEDIATION_KIND_CONFIG_ONLY"}, "target:b": {"ML-KEM (FIPS 203)"},
		"level:b": {"L2"}, "rollback:b": {"cnf 조각 제거"}, "item:b": {"이건 얹히면 안 된다"},
	})
	b := got.Autopass[0]
	if !b.Plan || b.Kind != "REMEDIATION_KIND_CONFIG_ONLY" || b.TargetAlgorithm != "ML-KEM (FIPS 203)" || b.Level != "L2" || b.RollbackNote != "cnf 조각 제거" {
		t.Errorf("자동통과의 계획 칸이 안 얹혔다: %+v", b)
	}
	if b.Conclusion != "" {
		t.Errorf("자동통과에 결론이 얹혔다: %q", b.Conclusion)
	}
}

// IC-UI41 — **원장 화면은 계획 선택 행을 판정으로 보이지 않는다.** 결론 칸이 빈 것을 판정으로 읽으면
// 사람이 판정을 안 적은 줄 안다. 이력에는 두 행이 다 보이되, 계획 선택 행은 그 말이 선다.
func TestLedgerMarksPlanSelectionRows(t *testing.T) {
	all := []decision.Judgment{
		{ID: "s@1", Subject: "s", Conclusion: "실존", DecidedAt: 1, ConfidenceEvaluated: true},
		{ID: "s@2#plan", Subject: "s", DecidedAt: 2, RecordKind: decision.RecordPlanSelection, ConfidenceEvaluated: true},
	}
	r := &report.Result{Assets: []reconcile.Reconciled{{Key: reconcile.AssetKey{NodeID: "n", Runtime: "openssl", Component: "s"}, State: "CONFIRMED"}}}
	v := ui.NewInventoryView(r, ui.Filter{}, ui.Page{Title: "t", Lang: ui.KO}).WithLedger(all, map[string]string{}, "s")
	if len(v.History) != 2 {
		t.Fatalf("이력 %d행, want 2", len(v.History))
	}
	var plan, judged int
	for _, h := range v.History {
		if h.PlanSelection {
			plan++
		} else {
			judged++
		}
	}
	if plan != 1 || judged != 1 {
		t.Errorf("종류가 갈리지 않았다: 계획 선택 %d · 판정 %d", plan, judged)
	}
	var b strings.Builder
	if err := ui.RenderInventory(&b, v); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "계획에 넣기로 한 기록") {
		t.Error("화면이 계획 선택 행을 판정처럼 보인다")
	}
}

// IC-UI42 — **바꾸는 양식은 모두 CSRF 토큰을 싣는다.**
//
// 서버는 쿠키와 숨은 필드가 같아야 받는다. 양식 하나라도 필드를 빠뜨리면 그 화면의 저장이
// 늘 막힌다. 새 화면도 같은 양식을 쓰므로 함께 본다. **값이 비어도 필드는 그린다.** 비었다고
// 빼면 토큰을 채우지 않은 실수가 화면에서 감춰진다.
func TestEveryPostFormCarriesTheCSRFToken(t *testing.T) {
	form := regexp.MustCompile(`(?s)<form method="post"[^>]*>(.*?)</form>`)
	renders := map[string]func(io.Writer, ui.Page) error{
		"선언": func(w io.Writer, p ui.Page) error { return ui.RenderDecl(w, ui.NewDeclView(sample(), p)) },
		"새 선언": func(w io.Writer, p ui.Page) error {
			return ui.RenderDecl(w, ui.NewDeclView(sample(), p))
		},
		"스코프 승인": func(w io.Writer, p ui.Page) error {
			return ui.RenderScope(w, ui.NewScopeView(scopeSession(), p))
		},
		"스코프 편집": func(w io.Writer, p ui.Page) error {
			return ui.RenderScope(w, ui.NewScopeView(scopeSession(), p).Editable(layerFiles()))
		},
		"새 스코프": func(w io.Writer, p ui.Page) error {
			return ui.RenderScope(w, ui.NewScopeView(scopeSession(), p).Editable(layerFiles()))
		},
		"판정": func(w io.Writer, p ui.Page) error {
			return ui.RenderReview(w, ui.NewReviewView(reviewSession("", "", ""), p))
		},
		"새 판정": func(w io.Writer, p ui.Page) error {
			return ui.RenderReview(w, ui.NewReviewView(reviewSession("", "", ""), p))
		},
	}
	for name, render := range renders {
		for _, tok := range []string{"tok-123", ""} {
			var b strings.Builder
			if err := render(&b, ui.Page{Title: name, Lang: ui.KO, CSRF: tok}); err != nil {
				t.Fatal(err)
			}
			forms := form.FindAllStringSubmatch(b.String(), -1)
			if len(forms) == 0 {
				t.Errorf("%s: 바꾸는 양식이 없다. 이 케이스가 재는 것이 없다", name)
			}
			want := `<input type="hidden" name="` + ui.CSRFField + `" value="` + tok + `">`
			for i, f := range forms {
				if !strings.Contains(f[1], want) {
					t.Errorf("%s (토큰 %q): %d번째 양식에 토큰 필드가 없다", name, tok, i)
				}
			}
		}
	}
}

// IC-UI54 — **설치가 둘 이상인 항목에 설치 목록과 두 선택이 보이고, 「전부에 적용」은 사람이 본 목록일 때만 받는다.**
// 목록의 표지가 지금 목록과 다르면 확인으로 받지 않는다. 설치가 하나면 그 줄을 그리지 않는다.
func TestInstallationsAreShownAndConfirmedAgainstTheListSeen(t *testing.T) {
	it := review.Item{ID: "web/openssl/libssl", Policy: "p", Runtime: "openssl", State: "UNDECLARED", Plan: true,
		Sources: []review.EvidenceSource{
			{FindingID: "f-sys", Path: "/usr/lib/libssl.so.3", SourceNodeID: "web"},
			{FindingID: "f-app", Path: "/opt/app/libssl.so.3", SourceNodeID: "web"},
		}}
	single := review.Item{ID: "db/openssl/libssl", Policy: "p", Runtime: "openssl", State: "UNDECLARED",
		Sources: []review.EvidenceSource{{FindingID: "f-db", Path: "/usr/lib/libssl.so.3", SourceNodeID: "db"}}}
	sf := review.Session{Scope: "org://acme", PolicyDecisions: map[string]string{"p": ""}, Items: []review.Item{it, single}}
	var b strings.Builder
	if err := ui.RenderReview(&b, ui.NewReviewView(sf, ui.Page{Title: "판정", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	body := b.String()
	for _, want := range []string{"/usr/lib/libssl.so.3", "/opt/app/libssl.so.3", "설치 전부에 적용됨을 확인합니다", `name="installs:web/openssl/libssl"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the review screen lacks %q", want)
		}
	}
	if strings.Contains(body, `name="installs:db/openssl/libssl"`) {
		t.Error("a single installation got the confirmation row")
	}
	if !strings.Contains(body, "관측 출처:") {
		t.Error("the sources that saw the installations are not shown")
	}
	// 같은 경로를 원천 이름 둘이 봤으면 설치 하나라 확인 줄이 없다.
	seenTwice := review.Item{ID: "pay/openssl/libssl", Policy: "p", Runtime: "openssl", State: "UNDECLARED",
		Sources: []review.EvidenceSource{
			{FindingID: "f-a", Path: "/usr/lib/libssl.so.3", SourceNodeID: "pay-a"},
			{FindingID: "f-b", Path: "/usr/lib/libssl.so.3", SourceNodeID: "pay-b"},
		}}
	var b2 strings.Builder
	sf2 := review.Session{Scope: "org://acme", PolicyDecisions: map[string]string{"p": ""}, Items: []review.Item{seenTwice}}
	if err := ui.RenderReview(&b2, ui.NewReviewView(sf2, ui.Page{Title: "판정", Lang: ui.KO})); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b2.String(), `name="installs:pay/openssl/libssl"`) {
		t.Error("one path seen from two sources got the confirmation row")
	}

	tok := ui.InstallationsToken(review.Installations(it))
	got := ui.ApplyReview(sf, url.Values{"installs:web/openssl/libssl": {"all:" + tok}})
	if !review.InstallationsConfirmedNow(got.Items[0]) {
		t.Error("confirming the list seen did not count")
	}
	stale := ui.ApplyReview(sf, url.Values{"installs:web/openssl/libssl": {"all:0000000000000000"}})
	if len(stale.Items[0].InstallationsConfirmed) != 0 {
		t.Error("a confirmation for another list was taken")
	}
	each := ui.ApplyReview(sf, url.Values{"installs:web/openssl/libssl": {"each"}})
	if !each.Items[0].PerInstallation {
		t.Error("「each installation differs」 was not recorded")
	}
}
