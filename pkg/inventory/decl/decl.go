// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package decl — 선언 인벤토리의 파일 형식과 그 자체 검사.
//
// 선언은 **고객이 「있다」고 말하는 것**이다. 관측과 맞대는 한쪽 레인이라, 여기가 틀리면
// 대조 전체가 틀린다 — 그것도 **오류가 아니라 그럴듯한 결과**로 나온다.
//
// 명령(`pqcaton-report`)과 화면이 같은 파일을 읽고 쓰므로 형식이 한 곳에 있어야 한다.
// 형식이 두 곳에 있으면 화면으로 쓴 것을 명령이 못 읽는 날이 온다.
package decl

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Declaration — 선언 문서 한 장.
type Declaration struct {
	// Comment — 사람이 읽는 머리말. 생성 도구가 남기는 자리다(데모의 declare.py).
	Comment string `json:"_comment,omitempty"`
	// Org — 이 선언이 어느 조직의 것인가. **선언 문서가 조직의 것이므로 여기 적힌다** —
	// 대조 엔진이 이 값으로 열리고, 다른 조직의 자산이 섞이면 대조하지 않고 중단한다.
	Org string `json:"org,omitempty"`
	// Scope — 등재된 노드 이름. 관측 상대가 여기 없으면 off-scope로 표기된다(§1.4).
	Scope []string `json:"scope"`
	// Nodes — 스코프 마스터: 노드↔IP. **관측 IP를 노드로 잇는 유일한 근거다.**
	Nodes []Node `json:"nodes"`
	// Assets — 「이 노드에서 이것을 쓴다」. 자산 대조의 선언 레인.
	Assets []Asset `json:"assets"`
	// Edges — 「이 노드가 저 노드와 이렇게 통신한다」. 엣지 대조의 선언 레인.
	Edges []Edge `json:"edges"`
}

// Node — 노드 하나와 그 주소들. 한 노드가 망 둘에 걸치면 IP도 둘이다.
type Node struct {
	Name string   `json:"name"`
	IPs  []string `json:"ips"`
	// ObservedAs — 관측이 이 노드를 부르는 이름. **자산 대조는 노드 이름이 글자 그대로
	// 같아야 맞는다** — 그런데 collector는 자기가 붙인 id(`node:<해시>`)나 호스트명으로
	// 보내는 일이 흔하다. 이름이 서로 다르면 선언한 자산은 전부 미관측으로, 관측된 자산은
	// 전부 UNDECLARED로 올라온다 — 막히지 않고 그럴듯하게 틀린다.
	//
	// 호스트명이 이름과 같으면 적지 않아도 이어진다. 여기는 **그것으로 안 될 때** 사람이
	// 한 번 적어 두는 자리다.
	ObservedAs []string `json:"observed_as,omitempty"`
}

// Asset — 선언된 자산 하나.
type Asset struct {
	Node      string `json:"node"`
	Runtime   string `json:"runtime"`
	Component string `json:"component"`
}

// Edge — 선언된 통신 엣지 하나.
type Edge struct {
	Src   string `json:"src"`
	Dst   string `json:"dst"`
	Port  uint32 `json:"port"`
	Proto string `json:"proto"`
	// ExpectAt — 이 통신이 **어느 노드에서 관측되기를 기대하는가**. 통신 한 건은 여는 노드와 받는 노드가 각자 기록하므로
	// (상류 netcap v0.18.0부터), 기대도 노드마다 따로 선언한다.
	//
	//   - ExpectSrc: 여는 쪽(src) 노드의 「여는 통신」. 그 노드의 기록이 있어야 맞는다.
	//   - ExpectDst: 받는 쪽(dst) 노드의 「받는 통신」. 그 노드의 기록이 있어야 맞는다. 여는 쪽은 등록하지 않은 상대의
	//     주소일 수 있다.
	//   - 비어 있으면 이 칸이 생기기 전의 선언이다: 어느 쪽에서든 관측되면 맞는다.
	//
	// 같은 통신에 여는 쪽 줄과 받는 쪽 줄이 따로 있을 수 있고, 한 줄을 고치거나 지워도 다른 줄은 그대로다.
	ExpectAt string `json:"expect_at,omitempty"`
}

// ExpectAt의 값.
const (
	ExpectSrc = "src"
	ExpectDst = "dst"
)

// DefaultOrg — 조직을 적지 않은 선언의 조직. 한 조직만 다루는 자리다.
const DefaultOrg = "local"

// OrgOrDefault — 적힌 조직, 비었으면 [DefaultOrg].
func (d Declaration) OrgOrDefault() string {
	if strings.TrimSpace(d.Org) == "" {
		return DefaultOrg
	}
	return d.Org
}

// Load — 선언 파일을 읽는다.
func Load(path string) (Declaration, error) {
	var d Declaration
	raw, err := os.ReadFile(path)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, fmt.Errorf("declaration file: %w", err)
	}
	// 모르는 값을 「어느 쪽에서든」으로 읽으면 오타 하나가 기대를 느슨하게 만든다. 읽지 않고 멈춘다.
	for _, e := range d.Edges {
		switch e.ExpectAt {
		case "", ExpectSrc, ExpectDst:
		default:
			return d, fmt.Errorf("declaration file: edge %s→%s: expect_at is %q, want %q, %q or no value", e.Src, e.Dst, e.ExpectAt, ExpectSrc, ExpectDst)
		}
	}
	return d, nil
}

// Save — 선언 파일을 쓴다. 화면이 편집한 것을 되돌려 놓는 자리다.
func Save(path string, d Declaration) error {
	raw, err := Encode(d)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

// Encode — 선언 파일의 바이트. Save가 쓰는 것과 같다.
func Encode(d Declaration) ([]byte, error) {
	raw, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// Code — 무엇이 어긋났나. **문장이 아니라 코드다.**
//
// 같은 문제를 명령은 영어로 내고 화면은 보는 사람의 말로 내야 한다. 여기에 문장을
// 담으면 그 둘 중 하나는 반드시 남의 말로 뜬다.
//
// 영어 문장은 이 패키지가 갖고(아래 [Problem.What] · [Problem.Why]), 한국어는 화면
// 카탈로그에 있다 — **영어를 두 곳에 두지 않는 것**이 이 갈래의 요점이다.
type Code string

const (
	NodeNotInScope  Code = "node_not_in_scope"
	NodeHasNoIP     Code = "node_has_no_ip"
	IPMalformed     Code = "ip_malformed"
	IPClaimedTwice  Code = "ip_claimed_twice"
	ObservedAsTwice Code = "observed_name_claimed_twice"
	NodeMissingIP   Code = "node_missing_from_ip_table"
	AssetOffScope   Code = "asset_points_off_scope"
	EdgeSrcOffScope Code = "edge_source_off_scope"
	EdgePortZero    Code = "edge_port_zero"
)

// Problem — 선언 자체가 앞뒤가 안 맞는 자리.
type Problem struct {
	// Where — 어디가 문제인가. 화면이 그 자리를 짚는 데 쓴다.
	Where string
	// Code — 무엇이 잘못됐나.
	Code Code
	// Detail — 값이 붙는 것만. 형식이 틀린 IP, 그 IP를 함께 주장하는 노드들.
	Detail string
}

// 영어 문장. **여기가 영어의 유일한 자리다.**
var (
	whatEN = map[Code]string{
		NodeNotInScope:  "this node is not in scope",
		NodeHasNoIP:     "this node has no IP",
		IPMalformed:     "not an IP address: %s",
		IPClaimedTwice:  "%s is claimed by more than one node",
		ObservedAsTwice: "the observed name %s is claimed by more than one node",
		NodeMissingIP:   "missing from the IP table",
		AssetOffScope:   "points at a node that is not in scope",
		EdgeSrcOffScope: "the sending side is not in scope",
		EdgePortZero:    "the port is 0",
	}
	whyEN = map[Code]string{
		NodeNotInScope: "it is not reconciled, so this IP row is never used",
		NodeHasNoIP: "observed traffic to this node cannot be resolved, so **declared edges " +
			"show as unobserved and observed edges show as UNDECLARED**",
		IPMalformed: "resolution only works on an exact string match — a port or a hostname will not match",
		IPClaimedTwice: "resolution flips to whichever node comes last, so **traffic gets " +
			"attached to the wrong node**",
		// IP를 겹쳐 주장하는 것과 **같은 사태다** — 이어지는 자리만 엣지에서 자산으로
		// 옮겨 갔을 뿐이다.
		ObservedAsTwice: "only one node can win, so **that machine's assets get attached to " +
			"the wrong node** — and the other node's declared assets stay unobserved",
		// IP가 비어 있는 것과 **결과가 같다.** 한쪽만 약하게 말하면 고칠 이유의 무게가
		// 달라 보인다.
		NodeMissingIP: "observed traffic to this node cannot be resolved, so **declared edges " +
			"show as unobserved and observed edges show as UNDECLARED**",
		AssetOffScope:   "it is declared but no observation attaches, so it stays **UNOBSERVED** forever",
		EdgeSrcOffScope: "no observation attaches, so it stays unobserved forever",
		EdgePortZero:    "the port is part of an edge's identity, so it will not match an observed edge",
	}
)

// What — 무엇이 잘못됐나(영어).
func (p Problem) What() string { return fill(whatEN[p.Code], p.Detail) }

// Why — 그대로 두면 무슨 일이 생기나(영어).
//
// **이것이 없으면 사람은 고칠 이유를 모른다.**
func (p Problem) Why() string { return whyEN[p.Code] }

// fill — 값 자리가 있는 문장에만 값을 넣는다. 없는 문장에 넣으면 %!(EXTRA …)가 붙는다.
func fill(tmpl, detail string) string {
	if !strings.Contains(tmpl, "%s") {
		return tmpl
	}
	return fmt.Sprintf(tmpl, detail)
}

// claimedNames — 관측 이름 하나를 어느 노드들이 주장하는가.
//
// 다른 노드의 **이름**과 부딪히는 것도 같은 자리다. `pay-db` 라는 노드가 있는데 다른
// 노드가 그 이름을 관측 이름으로 적어 두면, 그 기계의 관측이 어느 쪽에 붙을지는 순서가
// 정한다.
func claimedNames(nodes []Node) map[string][]string {
	owners := map[string]map[string]bool{}
	claim := func(key, by string) {
		key = strings.ToLower(strings.TrimSpace(key))
		by = strings.TrimSpace(by)
		if key == "" || by == "" {
			return
		}
		if owners[key] == nil {
			owners[key] = map[string]bool{}
		}
		owners[key][by] = true
	}
	for _, n := range nodes {
		for _, a := range n.ObservedAs {
			claim(a, n.Name)
		}
	}
	// 이름은 **관측 이름으로 주장된 것만** 견준다. 이름끼리 겹치는 것은 다른 문제다.
	for _, n := range nodes {
		if key := strings.ToLower(strings.TrimSpace(n.Name)); owners[key] != nil {
			claim(n.Name, n.Name)
		}
	}
	out := map[string][]string{}
	for key, by := range owners {
		names := make([]string, 0, len(by))
		for n := range by {
			names = append(names, n)
		}
		sort.Strings(names)
		out[key] = names
	}
	return out
}

// Check — 선언이 스스로 앞뒤가 맞는지 본다.
//
// **여기서 잡지 못하면 대조 결과가 오류로 드러나지 않은 채 틀린다.** 노드↔IP가 없거나 겹치면 관측 IP가
// 노드로 이어지지 않고, 그러면 선언 엣지와 영영 맞지 않아 **CONFIRMED여야 할 통신이
// UNDECLARED로 올라온다**(§1.4, IC-R8) — 오류가 아니라 그럴듯한 결과라 눈으로는
// 안 잡힌다. 사람이 파일을 저장하기 전에 짚어 주는 것이 이 함수의 일이다.
//
// **막지는 않는다.** 선언은 고객의 문서이고, 아직 IP를 모르는 노드를 적어 두는 것도 정당한
// 상태다 — 무엇이 어긋나는지 말하되 저장을 거부하지 않는다.
func Check(d Declaration) []Problem {
	var out []Problem
	inScope := map[string]bool{}
	for _, n := range d.Scope {
		if strings.TrimSpace(n) == "" {
			continue
		}
		inScope[n] = true
	}

	// 노드↔IP — 잇는 근거다.
	byIP := map[string][]string{}
	named := map[string]bool{}
	for _, n := range d.Nodes {
		named[n.Name] = true
		if !inScope[n.Name] {
			out = append(out, Problem{Where: "nodes/" + n.Name, Code: NodeNotInScope})
		}
		if len(n.IPs) == 0 {
			out = append(out, Problem{Where: "nodes/" + n.Name, Code: NodeHasNoIP})
		}
		for _, ip := range n.IPs {
			ip = strings.TrimSpace(ip)
			if ip == "" {
				continue
			}
			if net.ParseIP(ip) == nil {
				out = append(out, Problem{
					Where: "nodes/" + n.Name, Code: IPMalformed, Detail: strconv.Quote(ip),
				})
				continue
			}
			byIP[ip] = append(byIP[ip], n.Name)
		}
	}
	for ip, owners := range byIP {
		if len(owners) > 1 {
			sort.Strings(owners)
			out = append(out, Problem{
				Where: "nodes/" + strings.Join(owners, "+"), Code: IPClaimedTwice, Detail: ip,
			})
		}
	}

	// 관측 이름도 겹치면 짚는다. **IP를 겹쳐 주장하는 것과 같은 사태다** — 이어지는
	// 자리만 엣지에서 자산으로 옮겨 갔을 뿐이라, 한쪽 노드의 자산이 남의 노드에 붙는다.
	//
	// 대소문자는 가리지 않는다 — 잇는 쪽이 가리지 않으므로, 여기서 가리면 화면은
	// 멀쩡하다고 하는데 대조에서는 겹친다.
	for name, owners := range claimedNames(d.Nodes) {
		if len(owners) > 1 {
			out = append(out, Problem{
				Where: "nodes/" + strings.Join(owners, "+"), Code: ObservedAsTwice, Detail: name,
			})
		}
	}
	for _, n := range d.Scope {
		if n != "" && !named[n] {
			out = append(out, Problem{Where: "scope/" + n, Code: NodeMissingIP})
		}
	}

	// 자산·엣지가 가리키는 노드.
	for _, a := range d.Assets {
		if a.Node != "" && !inScope[a.Node] {
			out = append(out, Problem{
				Where: "assets/" + a.Node + "/" + a.Component, Code: AssetOffScope,
			})
		}
	}
	for _, e := range d.Edges {
		// 받는 쪽 노드가 선언한 「받는 통신」의 여는 쪽은 등록하지 않은 상대(주소)일 수 있다.
		if e.Src != "" && !inScope[e.Src] && e.ExpectAt != ExpectDst {
			out = append(out, Problem{
				Where: fmt.Sprintf("edges/%s→%s", e.Src, e.Dst), Code: EdgeSrcOffScope,
			})
		}
		if e.Port == 0 {
			out = append(out, Problem{
				Where: fmt.Sprintf("edges/%s→%s", e.Src, e.Dst), Code: EdgePortZero,
			})
		}
	}
	return out
}

// DigestV1 — 선언의 내용 지문. 머지 기반 세션이 연 선언과 확정 · 재검토 때의 선언이 같은지 견준다(설계안 5.11).
//
// 사람이 읽는 머리말(Comment)은 넣지 않는다. 조직은 기본값을 채운 뒤 넣어, 적지 않은 것과 기본 조직을 적은 것이 같다.
// 노드 · 자산 · 통신의 순서는 그대로 센다: 순서를 바꾼 선언은 다른 파일이고, 같은 내용인지 재는 일은 사람이 다시 여는 것이 낫다.
func DigestV1(d Declaration) string {
	d.Comment = ""
	d.Org = d.OrgOrDefault()
	raw, err := json.Marshal(d)
	if err != nil {
		panic(fmt.Sprintf("declaration digest: %v", err)) // 문자열과 슬라이스뿐이라 실패하지 않는다
	}
	sum := sha256.Sum256(append([]byte("pqcaton-declaration/v1\n"), raw...))
	return "sha256:" + hex.EncodeToString(sum[:])
}
