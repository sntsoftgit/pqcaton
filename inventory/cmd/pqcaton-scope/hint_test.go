// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// throughShell — 명령 한 줄을 셸에 그대로 넣었을 때 pqcaton-decide가 받는 인자.
func throughShell(t *testing.T, line string) []string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pqcaton-decide"), []byte("#!/bin/sh\nprintf '%s\\0' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", line)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("sh -c %s: %v", line, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

// IC-S35 — **확정한 뒤 알려 주는 활성화 명령은 그대로 실행된다.** 경로 · 조직에 셸이 해석하는 글자가 있어도 값마다 한 인자로 전달되고,
// 없으면 따옴표 없이 적는다. 상태 디렉토리는 기본 자리가 아닐 때만 적는다.
func TestScopeCloseActivationHintRuns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "it's a $(touch x); dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sf := decidedSession(t, dir)
	sf.Reviewer, sf.Signature = "kim", "ok"
	session, out, state := saveSession(t, dir, sf), filepath.Join(dir, "asset scope.csv"), filepath.Join(dir, "state dir")

	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	err = closeSession(session, "", "acme", out, state)
	os.Stderr = old
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	buf := new(strings.Builder)
	if _, err := r.WriteTo(buf); err != nil {
		t.Fatal(err)
	}
	_, line, ok := strings.Cut(buf.String(), "Activate it with:\n")
	if !ok {
		t.Fatalf("no activation command:\n%s", buf)
	}
	want := []string{"activate-scope", "-candidate", out, "-scope-session", session, "-org", "acme", "-state-dir", state}
	if got := throughShell(t, line); !slices.Equal(got, want) {
		t.Fatalf("arguments\n got %q\nwant %q", got, want)
	}

	org := "acme `id` \"co\" & 'x'"
	if got := throughShell(t, activateCommand("a.csv", "s.json", org, ".pqcaton")); !slices.Equal(got, []string{"activate-scope", "-candidate", "a.csv", "-scope-session", "s.json", "-org", org}) {
		t.Fatalf("organization: %q", got)
	}
	if got := activateCommand("/w/a.csv", "s.json", "acme", ".pqcaton"); got != "pqcaton-decide activate-scope -candidate /w/a.csv -scope-session s.json -org acme" {
		t.Fatalf("plain values: %s", got)
	}
}
