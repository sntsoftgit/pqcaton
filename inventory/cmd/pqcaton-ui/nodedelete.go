// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 노드 삭제. 「이 노드 삭제」는 확인 화면(GET)으로 가고, 삭제는 그 화면의 양식(POST)이 한다. 확인 화면은 지워질 것을 전부
// 보인다: 노드, 접근 정보의 행, 기대 자산, 그 노드가 한쪽 끝인 통신 엣지. 삭제할 때 잠금 안에서 지금 파일로 대상을 다시
// 만들어 확인 화면이 본 지문과 견준다. 다르면 아무것도 쓰지 않고 다시 확인받는다. 선언 파일과 접근 정보 파일은 한 저장에서
// 함께 쓰이거나 함께 쓰이지 않는다.

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

var (
	errNodeGone          = errors.New("the node is not in the declaration")
	errNodeTargetChanged = errors.New("the deletion target changed after it was confirmed")
)

// nodeDeleteTarget: 지금 파일에서 본 삭제 대상. 노드가 선언에 없으면 ok가 false다.
func nodeDeleteTarget(d decl.Declaration, hosts []inventory.Host, name string) (v ui.NodeDeleteView, ok bool) {
	for _, n := range d.Nodes {
		if n.Name == name {
			v.Node, v.IPs, ok = n.Name, n.IPs, true
		}
	}
	if !ok {
		return v, false
	}
	for _, a := range d.Assets {
		if a.Node == name {
			v.Assets = append(v.Assets, ui.DeclAsset{Runtime: a.Runtime, Component: a.Component})
		}
	}
	for _, e := range d.Edges {
		if e.Src == name || e.Dst == name {
			v.Edges = append(v.Edges, ui.DeclEdge{Src: e.Src, Dst: e.Dst, Port: strconv.FormatUint(uint64(e.Port), 10), Proto: e.Proto})
		}
	}
	for _, h := range hosts {
		if h.NodeID == name {
			v.HasAccess = true
			parts := []string{h.IP}
			if h.Port != 0 {
				parts = append(parts, strconv.Itoa(h.Port))
			}
			v.Access = strings.Join(append(parts, h.SSHUser, h.Conn), " · ")
		}
	}
	return v, true
}

// nodeDeleteInputs: 삭제가 쓰는 두 파일. 확인 화면이 이 둘의 rev를 싣고, 삭제할 때 잠금 안에서 다시 잰다. 확인한 뒤 어느
// 한쪽이라도 달라졌으면(그 노드의 키 경로나 별칭만 고쳐도) 다시 확인받는다. 값 자체는 화면에도 양식에도 싣지 않는다.
func (s *server) nodeDeleteInputs() []store.Input {
	in := []store.Input{{Name: "declaration", Path: s.decl}}
	if s.hosts != "" {
		in = append(in, store.Input{Name: "hosts", Path: s.hosts})
	}
	return in
}

func (s *server) nodeDeleteView(r *http.Request, name string) (ui.NodeDeleteView, bool) {
	// rev는 읽기 전과 뒤에 재어 같을 때만 싣는다(읽는 사이 바뀌었으면 빈 값이고, 그 확인은 거절된다).
	before, _ := store.Rev(s.nodeDeleteInputs())
	d, err := decl.Load(s.decl)
	if err != nil {
		return ui.NodeDeleteView{}, false
	}
	var hosts []inventory.Host
	if s.hosts != "" {
		hosts, _ = s.loadHosts()
	}
	v, ok := nodeDeleteTarget(d, hosts, name)
	if !ok {
		return v, false
	}
	wd := s.load()
	v.Page = s.nextPage(r, ui.ScreenDecl, s.decl, s.steps(wd))
	v.Page.Org = d.OrgOrDefault()
	v.Page.Rev = ""
	if after, err := store.Rev(s.nodeDeleteInputs()); err == nil && after == before {
		v.Page.Rev = after
	}
	return v, true
}

// nodeDeleteConfirm: 확인 화면(GET). 아무것도 쓰지 않는다.
func (s *server) nodeDeleteConfirm(w http.ResponseWriter, r *http.Request) {
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	v, ok := s.nodeDeleteView(r, r.URL.Query().Get(ui.NodeParam))
	if !ok {
		http.Redirect(w, r, ui.ScreenObserve+"?"+ui.LangParam+"="+string(ui.PickLang(r)), http.StatusSeeOther)
		return
	}
	html(w, r, func(out io.Writer) error { return ui.RenderNodeDelete(out, v) })
}

// nodeDelete: 삭제(POST).
func (s *server) nodeDelete(w http.ResponseWriter, r *http.Request) {
	back := ui.ScreenObserve
	if s.decl == "" {
		missingInput(w, r, "declaration")
		return
	}
	if !s.writable(w, r, back) {
		return
	}
	name, token := r.PostForm.Get(ui.NodeParam), r.PostForm.Get(ui.NodeDeleteTokenField)
	paths := []string{s.decl}
	if s.hosts != "" {
		paths = append(paths, s.hosts)
	}
	var left decl.Declaration
	id := store.Identity{Kind: kindDecl, Org: s.orgName(), SessionID: "declaration"}
	chk := store.Check{Inputs: s.nodeDeleteInputs(), Rev: r.PostForm.Get(ui.RevField)}
	err := s.st.SaveChecked(id, paths, chk, s.waitTime(), func() ([]store.Change, error) {
		prev, err := decl.Load(s.decl)
		if err != nil {
			return nil, err
		}
		var (
			hosts []inventory.Host
			raw   []byte
		)
		if s.hosts != "" {
			if hosts, err = s.loadHosts(); err != nil {
				return nil, err
			}
			if raw, err = os.ReadFile(s.hosts); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, err
			}
		}
		// 확인 화면이 본 대상과 지금 대상이 같은가.
		now, ok := nodeDeleteTarget(prev, hosts, name)
		if !ok {
			return nil, errNodeGone
		}
		if now.Token() != token {
			return nil, errNodeTargetChanged
		}
		left = prev
		left.Scope, left.Nodes, left.Assets, left.Edges = nil, nil, nil, nil
		for _, n := range prev.Scope {
			if n != name {
				left.Scope = append(left.Scope, n)
			}
		}
		for _, n := range prev.Nodes {
			if n.Name != name {
				left.Nodes = append(left.Nodes, n)
			}
		}
		for _, a := range prev.Assets {
			if a.Node != name {
				left.Assets = append(left.Assets, a)
			}
		}
		for _, e := range prev.Edges {
			if e.Src != name && e.Dst != name {
				left.Edges = append(left.Edges, e)
			}
		}
		b, err := decl.Encode(left)
		if err != nil {
			return nil, err
		}
		changes := []store.Change{{Path: s.decl, Content: b}}
		if now.HasAccess {
			var saved []inventory.Host
			var from []int
			for i, h := range hosts {
				if h.NodeID != name {
					saved, from = append(saved, h), append(from, i)
				}
			}
			hb, err := ui.EncodeHostsKeeping(raw, hosts, saved, from)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(hb, raw) {
				changes = append(changes, store.Change{Path: s.hosts, Content: hb})
			}
		}
		return changes, nil
	})
	switch {
	case errors.Is(err, errNodeTargetChanged), errors.Is(err, store.ErrStale):
		// 다시 확인받는다. 지금 대상을 새로 그리고, 새 지문을 싣는다.
		v, ok := s.nodeDeleteView(r, name)
		if !ok {
			http.Redirect(w, r, back+"?"+ui.LangParam+"="+string(ui.PickLang(r)), http.StatusSeeOther)
			return
		}
		v.Changed = true
		writePage(w, http.StatusConflict, func(out io.Writer) error { return ui.RenderNodeDelete(out, v) })
		return
	case errors.Is(err, errNodeGone):
		http.Redirect(w, r, back+"?"+ui.LangParam+"="+string(ui.PickLang(r)), http.StatusSeeOther)
		return
	case err != nil:
		s.fail(w, r, back, err, file(ui.PickLang(r), "declaration", s.decl))
		return
	}
	redirect(w, r, back, []ui.Notice{ui.N(ui.NoticeDeclSaved, len(left.Nodes), len(left.Assets), len(left.Edges))}, nil)
}
