// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"strconv"
	"strings"
)

// NodeDeletePath — 노드 삭제. GET은 확인 화면, POST는 삭제다.
const NodeDeletePath = "/decl/delete"

// NodeDeleteTokenField — 확인 화면이 본 삭제 대상의 지문. 삭제할 때 지금 파일로 다시 재어 견준다.
const NodeDeleteTokenField = "target"

// NodeDeleteView — 노드 삭제의 확인 화면. 무엇이 함께 지워지는지 전부 보인다.
type NodeDeleteView struct {
	Page
	Node string
	IPs  []string
	// HasAccess — 접근 정보 파일에 이 노드의 행이 있다. Access는 그 행에서 보일 값(주소 · 포트 · 계정 · 접속 방법)이다.
	// 비밀번호와 키는 싣지 않는다.
	HasAccess bool
	Access    string
	Assets    []DeclAsset
	Edges     []DeclEdge
	// Changed — 확인한 뒤 삭제 대상이 달라져 다시 확인받는 화면이다.
	Changed bool
}

// Token — 이 화면이 보인 삭제 대상의 지문. 노드 · 접속 행 · 기대 자산 · 통신 엣지 가운데 하나라도 달라지면 달라진다.
func (v NodeDeleteView) Token() string {
	var b strings.Builder
	w := func(parts ...string) {
		for _, p := range parts {
			b.WriteString(strconv.Itoa(len(p)))
			b.WriteByte(':')
			b.WriteString(p)
		}
		b.WriteByte('\n')
	}
	w("node", v.Node)
	w(v.IPs...)
	w("access", strconv.FormatBool(v.HasAccess), v.Access)
	for _, a := range v.Assets {
		w("asset", a.Runtime, a.Component)
	}
	for _, e := range v.Edges {
		w("edge", e.Src, e.Dst, e.Port, e.Proto)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// RenderNodeDelete — 노드 삭제의 확인 화면.
func RenderNodeDelete(w io.Writer, v NodeDeleteView) error {
	return nodeDeletePage(v).Render(context.Background(), w)
}
