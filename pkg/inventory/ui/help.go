// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
)

// 구역 도움말. 개념과 배경 설명은 제목 옆의 ?(details)에 접어 두고, 화면에는 제목 · 지금 상태 · 다음 동작을 남긴다.
// 막힌 까닭과 바로 할 일 한 줄, 되돌릴 수 없는 동작의 경고는 접지 않는다. 긴 절차는 「해결 방법」에 접는다(fix).

var partNumber = regexp.MustCompile(`^\d+\.\s+`)

// helpLabel — 도움말 단추가 화면 낭독기에 전하는 이름. 구역 제목의 앞 번호(「2. 」)는 뺀다.
func helpLabel(l Lang, title string) string {
	return tHelpFor.F(l, partNumber.ReplaceAllString(title, ""))
}

// withHelpAll — 상단에 화면의 도움말을 한꺼번에 여닫는 단추를 둔 Page.
func (p Page) withHelpAll() Page {
	p.HelpAll = true
	return p
}

// declAccessAnchor — 노드를 고치는 화면의 「접속 정보」 구역.
const declAccessAnchor = "decl-access"

func dash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func osLabel(os string) string {
	if os == "windows" {
		return "Windows"
	}
	return "Linux"
}

func connLabel(c string) string {
	if c == "winrm" {
		return "WinRM"
	}
	return "SSH"
}

// nodeEditHref — 노드 하나만 고치는 화면의 주소.
func nodeEditHref(decl string, l Lang, node string) string {
	q := url.Values{}
	q.Set(LangParam, string(l))
	q.Set(NodeParam, node)
	return decl + "?" + q.Encode()
}

// NodeParam — 고치는 화면이 노드 하나만 보일 때 그 노드의 이름.
const NodeParam = "node"

// nodeDisp — 노드 줄에 함께 두는 표시 이름 칸(접근 정보의 name 열). On이면 열이 있고, Field가 비면 그 노드에 접근 정보
// 줄이 아직 없다(새로 더한 노드).
type nodeDisp struct {
	On           bool
	Field, Value string
	// Index · Host — 그 노드의 접근 정보 줄(양식의 차례와 값). 노드 블록 안에 접속 정보 칸을 그린다.
	Index int
	Host  HostRow
	// Adding — 새 노드를 더하는 화면의 줄이다.
	Adding bool
	// NoDelete — 블록 안에 「이 노드 삭제」를 두지 않는다.
	NoDelete bool
	// Edges — 이 노드가 한쪽 끝인 통신 엣지의 수. 노드 ID를 바꾸면 함께 바뀐다고 알릴 때 쓴다.
	Edges int
}

func (v DeclView) disp(at int, n DeclNode) nodeDisp {
	d := v.disp0(at, n)
	// 노드 하나만 다루는 화면에서는 블록 안에 삭제 단추를 두지 않는다(저장 줄에 있다).
	d.NoDelete = v.Focus != ""
	if n.Was != "" {
		for _, e := range v.Edges {
			if e.Src == n.Was || e.Dst == n.Was {
				d.Edges++
			}
		}
	}
	return d
}

func (v DeclView) disp0(at int, n DeclNode) nodeDisp {
	if v.Access == nil {
		return nodeDisp{}
	}
	// 새로 더하는 노드: 그 노드 줄의 차례를 적어 둔 접속 정보 줄을 쓴다(이름은 저장할 때 노드 ID 칸에서 가져온다).
	if n.Was == "" {
		for i, h := range v.Access.Hosts {
			if h.NewFor == strconv.Itoa(at) {
				h.Hidden = false
				return nodeDisp{On: true, Field: "host.name." + strconv.Itoa(i), Value: h.Name, Index: i, Host: h, Adding: v.Adding}
			}
		}
		if v.Adding {
			return nodeDisp{On: true, Adding: true}
		}
	}
	key := n.Was
	if key == "" {
		key = n.Name
	}
	for i, h := range v.Access.Hosts {
		if !h.Orphan && h.NodeID == key && key != "" {
			h.Hidden = false
			return nodeDisp{On: true, Field: "host.name." + strconv.Itoa(i), Value: h.Name, Index: i, Host: h}
		}
	}
	return nodeDisp{On: true}
}

// access — 노드를 고치는 화면에 싣는 접속 정보. 표시 이름 칸은 노드 줄에 있다.
func (v DeclView) access() ObserveView {
	a := *v.Access
	a.NameAbove = true
	return a
}

// NodeNew — 고치는 화면이 「새 노드 하나를 더하는 화면」일 때 NodeParam의 값. 노드 이름으로는 쓰지 않는 글자다.
const NodeNew = "+"

// hideNode — 노드 하나만 다루는 화면에서 이 노드 줄을 숨기는가.
func (v DeclView) hideNode(at int, n DeclNode) bool {
	if v.Focus == "" {
		return false
	}
	if v.Adding {
		return at != len(v.Nodes)-1
	}
	return n.Name != v.Focus
}

// NodeDeleteField — 노드 수정 화면의 「이 노드 삭제」가 보내는 칸. 값은 지울 노드의 이름(파일에 있던 이름)이다.
const NodeDeleteField = "node.delete"

// DropNode — 양식에서 그 노드의 줄과 그 안의 자산 칸, 그 노드가 한쪽 끝인 통신 엣지의 줄을 뺀다. 줄이 빠진 양식은 「그 노드를 지웠다」로 읽힌다
// (블록의 삭제 단추가 그 블록의 칸을 양식에서 빼는 것과 같다). 뺀 줄이 있었는지 돌려준다.
func DropNode(f url.Values, was string) bool {
	found := false
	for _, i := range formRows(f, "node.was.", "") {
		at := strconv.Itoa(i)
		if strings.TrimSpace(f.Get("node.was."+at)) != was || was == "" {
			continue
		}
		found = true
		for k := range f {
			if strings.HasPrefix(k, "node.") && strings.HasSuffix(k, "."+at) && strings.Count(k, ".") == 2 {
				f.Del(k)
			}
			if strings.HasPrefix(k, "asset."+at+".") {
				f.Del(k)
			}
		}
	}
	if !found {
		return false
	}
	// 그 노드가 한쪽 끝인 통신 엣지도 함께 뺀다. 남겨 두면 없는 노드를 가리키는 엣지가 된다.
	for _, i := range formRows(f, "edge.src.", "") {
		at := strconv.Itoa(i)
		if strings.TrimSpace(f.Get("edge.src."+at)) != was && strings.TrimSpace(f.Get("edge.dst."+at)) != was {
			continue
		}
		for k := range f {
			if strings.HasPrefix(k, "edge.") && strings.HasSuffix(k, "."+at) && strings.Count(k, ".") == 2 {
				f.Del(k)
			}
		}
	}
	return true
}

// HostsRevField — 노드를 고치는 양식이 함께 싣는 접근 정보 파일의 rev. 양식을 연 뒤 접근 정보 파일이 바뀌었으면, 양식에
// 숨어 실린 옛 값으로 그 변경을 덮지 않게 저장을 거절한다.
const HostsRevField = "hosts.rev"

// RenameInForm — 같은 양식에서 노드 ID를 바꿨으면 그 노드를 출발지나 도착지로 적은 통신 엣지의 칸도 새 ID로 바꾼다.
// 새 ID가 다른 노드 줄과 겹치면 그 칸을 오류로 돌려준다(아무것도 바꾸지 않는다). 바꾼 엣지 칸의 수를 함께 돌려준다.
func RenameInForm(f url.Values) (moved int, errs []DeclFieldError) {
	rename := map[string]string{}
	count := map[string]int{}
	rows := formRows(f, "node.name.", "")
	for _, i := range rows {
		if name := strings.TrimSpace(f.Get("node.name." + strconv.Itoa(i))); name != "" {
			count[name]++
		}
	}
	for _, i := range rows {
		at := strconv.Itoa(i)
		was, name := strings.TrimSpace(f.Get("node.was."+at)), strings.TrimSpace(f.Get("node.name."+at))
		if name != "" && count[name] > 1 && was != name {
			errs = append(errs, DeclFieldError{Field: "node.name." + at, Code: FieldNameDup, Value: name})
		}
		if was != "" && name != "" && was != name {
			rename[was] = name
		}
	}
	if len(errs) > 0 || len(rename) == 0 {
		return 0, errs
	}
	for _, side := range []string{"edge.src.", "edge.dst."} {
		for _, i := range formRows(f, side, "") {
			k := side + strconv.Itoa(i)
			if to, ok := rename[strings.TrimSpace(f.Get(k))]; ok {
				f.Set(k, to)
				moved++
			}
		}
	}
	return moved, nil
}

// focusRow — 양식에서 읽은 노드 줄 가운데 그 화면이 다루는 줄의 번호. 없으면 -1이다. focus가 NodeNew면 맨 끝의 새 줄이다.
func focusRow(nodes []DeclNode, focus string) int {
	at := -1
	for i, n := range nodes {
		if (focus == NodeNew && i == len(nodes)-1 && n.Was == "") || (focus != NodeNew && n.Was == focus) {
			at = i
		}
	}
	return at
}

// ownErrors — 저장을 막을 칸 가운데 그 노드 줄(과 그 자산)의 것만.
func ownErrors(errs []DeclFieldError, at int) []DeclFieldError {
	var out []DeclFieldError
	for _, e := range errs {
		if (e.kind == KindNode || e.kind == KindAsset) && e.node == at {
			out = append(out, e)
		}
	}
	return out
}

// OwnErrors — 저장을 막은 칸 가운데 그 노드 화면이 다루는 줄의 것만. 노드 하나를 고치는 저장은 다른 줄을 검사하지 않는다.
func (v DeclView) OwnErrors(focus string) []DeclFieldError {
	return ownErrors(v.FieldErrors, focusRow(v.Nodes, focus))
}

// DeclNodeNames — 선언이 아는 노드 이름 모두(스코프 · 주소 표 · 자산의 노드). 화면의 노드 표에 오르는 이름과 같다.
func DeclNodeNames(d decl.Declaration) []string {
	var out []string
	for _, n := range groupByNode(d) {
		out = append(out, n.Name)
	}
	return out
}

// ApplyDeclNode — 노드 하나를 고치는(또는 더하는) 화면의 저장. **지금 선언에서 그 노드의 것만 바꾼다.**
//
// 그 화면은 다른 노드의 줄을 숨겨 싣는다. 전체를 다시 만드는 ApplyDecl로 읽으면, 손으로 고친 선언에 전부터 있던 다른 줄의
// 흠(스코프 목록에만 있고 IP가 없는 노드)이 지금 고치는 노드의 저장까지 막는다. 그래서 숨은 줄은 읽지 않고 파일의 것을
// 그대로 둔다. 그 노드의 칸이 파일과 같으면 선언은 한 글자도 달라지지 않는다(접속 정보만 고친 저장).
//
// errs는 그 노드 줄의 것만이다. 하나라도 있으면 선언을 만들지 않는다. 양식에 그 노드의 줄이 없으면 ApplyDecl로 읽는다.
func ApplyDeclNode(prev decl.Declaration, f url.Values, focus string) (d decl.Declaration, errs []DeclFieldError) {
	form := readDeclForm(f)
	at := focusRow(form.nodes, focus)
	if at < 0 {
		return ApplyDecl(prev, f)
	}
	if errs = ownErrors(form.errs, at); len(errs) > 0 {
		return decl.Declaration{}, errs
	}
	n := form.nodes[at]
	was := n.Was
	if was != "" {
		for _, old := range groupByNode(prev) {
			if old.Name == was && sameDeclNode(old, n) {
				return prev, nil
			}
		}
	}
	d = decl.Declaration{Comment: prev.Comment, Org: prev.Org}
	// 스코프: 있던 자리에서 이름만 바꾼다. 없었으면(새 노드, 주소 표에만 있던 노드) 끝에 더한다.
	inScope := false
	for _, s := range prev.Scope {
		if was != "" && strings.TrimSpace(s) == was {
			if !inScope {
				d.Scope = append(d.Scope, n.Name)
			}
			inScope = true
			continue
		}
		d.Scope = append(d.Scope, s)
	}
	if !inScope {
		d.Scope = append(d.Scope, n.Name)
	}
	// 주소 표: 같은 자리에 한 줄로. 없었으면 끝에 더한다.
	node, placed := decl.Node{Name: n.Name, IPs: n.IPs, ObservedAs: n.ObservedAs}, false
	for _, o := range prev.Nodes {
		if was != "" && strings.TrimSpace(o.Name) == was {
			if !placed {
				d.Nodes = append(d.Nodes, node)
			}
			placed = true
			continue
		}
		d.Nodes = append(d.Nodes, o)
	}
	if !placed {
		d.Nodes = append(d.Nodes, node)
	}
	// 자산: 그 노드의 것을 있던 자리에서 통째로 바꾼다.
	var mine []decl.Asset
	for _, a := range n.Assets {
		mine = append(mine, decl.Asset{Node: n.Name, Runtime: a.Runtime, Component: a.Component})
	}
	placed = false
	for _, a := range prev.Assets {
		if was != "" && strings.TrimSpace(a.Node) == was {
			if !placed {
				d.Assets = append(d.Assets, mine...)
			}
			placed = true
			continue
		}
		d.Assets = append(d.Assets, a)
	}
	if !placed {
		d.Assets = append(d.Assets, mine...)
	}
	// 통신 엣지: 노드 ID를 바꿨으면 양끝이 새 ID를 따른다.
	for _, e := range prev.Edges {
		if was != "" && was != n.Name {
			if e.Src == was {
				e.Src = n.Name
			}
			if e.Dst == was {
				e.Dst = n.Name
			}
		}
		d.Edges = append(d.Edges, e)
	}
	return d, nil
}

// sameDeclNode — 양식의 노드 줄이 파일의 그 노드와 같은가(이름 · IP · 관측 이름 · 자산).
func sameDeclNode(old, n DeclNode) bool {
	if old.Name != n.Name || !slices.Equal(old.IPs, n.IPs) || !slices.Equal(old.ObservedAs, n.ObservedAs) || len(old.Assets) != len(n.Assets) {
		return false
	}
	for i, a := range old.Assets {
		if a.Runtime != n.Assets[i].Runtime || a.Component != n.Assets[i].Component {
			return false
		}
	}
	return true
}

// ErrorsOutside — 저장을 막은 칸 가운데 그 노드(이름이 focus인 줄, NodeNew면 맨 끝의 새 줄)의 것이 아닌 것이 있는가.
// 노드 하나만 다루는 화면은 다른 줄을 숨기므로, 그런 오류가 있으면 전체를 보여야 한다.
func (v DeclView) ErrorsOutside(focus string) bool {
	at := -1
	for i, n := range v.Nodes {
		if (focus == NodeNew && i == len(v.Nodes)-1 && n.Was == "") || (focus != NodeNew && (n.Was == focus || n.Name == focus)) {
			at = i
		}
	}
	own := strconv.Itoa(at)
	for _, e := range v.FieldErrors {
		parts := strings.Split(e.Field, ".")
		switch {
		case len(parts) == 3 && parts[0] == "node" && parts[2] == own:
		case len(parts) == 4 && parts[0] == "asset" && parts[1] == own:
		default:
			return true
		}
	}
	return false
}
