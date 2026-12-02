// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package observerun

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
)

// IC-U287 — **선언된 노드를 관측하는 실행부는 접근 정보를 다시 읽는 함수와 선언 대조 함수를 둘 다 받아야 시작한다.** 하나라도
// 빠진 Config로 Start를 부르면 ErrConfig이고, 실행 자리(observations/)도 감독도 만들지 않으며 가짜 ansible-playbook도 불리지 않는다.
// 둘 다 있으면 시작한다.
func TestStartNeedsBothHostFunctions(t *testing.T) {
	s := runReady(t, "ok")
	load := s.cfg.LoadHosts
	check := func([]inventory.Host) error { return nil }
	for name, cfg := range map[string]Config{
		"no LoadHosts":  func() Config { c := s.cfg; c.LoadHosts = nil; return c }(),
		"no CheckHosts": func() Config { c := s.cfg; c.CheckHosts = nil; return c }(),
		"neither":       func() Config { c := s.cfg; c.LoadHosts, c.CheckHosts = nil, nil; return c }(),
	} {
		r := New(cfg)
		if err := r.Start(DefaultWindow); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: Start = %v, want ErrConfig", name, err)
		}
		if r.Status() != nil || r.Running() {
			t.Errorf("%s: a run was set up", name)
		}
		if _, err := os.Stat(r.runsDir()); !os.IsNotExist(err) {
			t.Errorf("%s: the run folder was made (%v)", name, err)
		}
		if fakeOut(t, "env.txt") != "" {
			t.Errorf("%s: ansible-playbook was called", name)
		}
	}
	cfg := s.cfg
	cfg.LoadHosts, cfg.CheckHosts = load, check
	r := New(cfg)
	if st := startAndWait(t, r); st.State != StateDone {
		t.Errorf("with both functions the run ended %s\n%s", st.State, st.Log)
	}
}

// IC-U288 — **Playbooks가 돌려주는 것은 사본이다.** 돌려받은 플레이북을 고쳐도 다시 부르면 원문 그대로이고, 실행에 쓰는 원문도
// 그대로다.
func TestPlaybooksAreCopies(t *testing.T) {
	want := map[string][]byte{}
	for name, b := range Playbooks() {
		want[name] = bytes.Clone(b)
		for i := range b {
			b[i] = 'X'
		}
	}
	if len(want) != 3 {
		t.Fatalf("%d playbooks, want 3", len(want))
	}
	for name, b := range Playbooks() {
		if !bytes.Equal(b, want[name]) {
			t.Errorf("%s changed after the caller wrote into the returned bytes", name)
		}
	}
	if !bytes.Equal(observePlaybook, want["pqcaton observation"]) || !bytes.Equal(checkPlaybook, want["pqcaton observation check"]) ||
		!bytes.Equal(cleanupPlaybook, want["pqcaton observation cleanup"]) {
		t.Error("the playbooks the runs use changed")
	}
}

// IC-U291 — **프로세스를 다루는 공개 함수는 표지의 형식이 다르면 찾거나 끝내기 전에 거절한다.** 형식만 본다(호출 조건은 shared.go). FindMarked · KillMarked · Reap에 빈 표지,
// 실행 ID가 빠졌거나 다른 모양인 표지, 아예 다른 환경 변수를 넘기면 ErrMark이고 아무것도 찾거나 끝내지 않는다. NewRunID로 만든
// 실행 ID의 표지는 받고, 그 실행의 프로세스가 없으면 빈 결과다.
func TestKillersTakeOnlyRunMarks(t *testing.T) {
	for _, m := range []string{"", "PQCATON_RUN=", "PQCATON_RUN=abc", "PQCATON_RUN=20261029T000000-ZZZZZZZZZZZZ",
		"PQCATON_RUN=20261029T000000-000000000000\x00", "PATH=/usr/bin", " PQCATON_RUN=20261029T000000-000000000000"} {
		mark := Mark{Marker: m}
		if ps, err := FindMarked(mark); !errors.Is(err, ErrMark) || ps != nil {
			t.Errorf("FindMarked(%q) = %v, %v", m, ps, err)
		}
		if ps, err := KillMarked(mark, time.Millisecond); !errors.Is(err, ErrMark) || ps != nil {
			t.Errorf("KillMarked(%q) = %v, %v", m, ps, err)
		}
		if ps, err := Reap(mark, time.Millisecond); !errors.Is(err, ErrMark) || ps != nil {
			t.Errorf("Reap(%q) = %v, %v", m, ps, err)
		}
	}
	id, err := NewRunID()
	if err != nil {
		t.Fatal(err)
	}
	mark := Mark{Marker: Marker(id)}
	if ps, err := FindMarked(mark); err != nil || len(ps) != 0 {
		t.Errorf("FindMarked of a fresh run = %v, %v", ps, err)
	}
	if ps, err := Reap(mark, time.Millisecond); err != nil || len(ps) != 0 {
		t.Errorf("Reap of a fresh run = %v, %v", ps, err)
	}
}
