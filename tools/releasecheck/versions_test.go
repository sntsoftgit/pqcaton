// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// 공개 코어의 판을 정하는 자리들. 화면이 화면 리포로 간 뒤에도 공개 코어의 판별 표 · README · 데모 안내 · go.mod는 여기 남으므로,
// 화면 시험에 있던 판 검사 가운데 공개 코어의 몫을 이 리포에서 잰다(화면 쪽은 화면 리포가 자기 문서로 잰다).
var (
	latestNote  = regexp.MustCompile(`(?m)^## (v\d+\.\d+\.\d+): `)
	readmeClone = regexp.MustCompile(`git clone --branch (v[^\s]+) https://github\.com/sntsoftgit/pqcaton`)
	readmeUp    = regexp.MustCompile(`pqcota \*\*(v\d+\.\d+\.\d+)\*\*`)
	demoUp      = regexp.MustCompile(`pqcota는 (v\d+\.\d+\.\d+)(?:으로|로) 받습니다|git clone --branch (v\d+\.\d+\.\d+) `)
	noteUp      = regexp.MustCompile("(?s)^## v[^\n]*\n.*?\n### [^\n]*\n\\s*- [^\n]*pqcota:\\s*[`*]*(v\\d+\\.\\d+\\.\\d+)")
	compatTop   = regexp.MustCompile(`(?m)^\| (v\d+\.\d+\.\d+)(?: ~ (v\d+\.\d+\.\d+))? \| (v\d+\.\d+\.\d+) \|`)
	goModUp     = regexp.MustCompile(`(?m)^\s*github\.com/randyinthedev-hash/(pqcota[a-z-]*) (v\d+\.\d+\.\d+)`)
)

func readRepo(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", p))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// IC-RC1 — **README의 빠른 시작이 받으라는 판은 최신 릴리스다.** 두 판 README의 `git clone --branch`가 릴리스 노트 맨 위 절의
// 판과 같다. 새 판을 내며 README를 두면 옛 판을 받게 된다(v0.23.1에서 v0.23.0을 받게 하던 것).
func TestReadmeClonesTheLatestRelease(t *testing.T) {
	m := latestNote.FindSubmatch(readRepo(t, "RELEASE_NOTES.md"))
	if m == nil {
		t.Fatal("no release section in RELEASE_NOTES.md")
	}
	for _, readme := range []string{"README.md", "README.ko.md"} {
		found := readmeClone.FindAllSubmatch(readRepo(t, readme), -1)
		if len(found) == 0 {
			t.Errorf("%s: no git clone --branch of this repository found", readme)
		}
		for _, f := range found {
			if string(f[1]) != string(m[1]) {
				t.Errorf("%s: git clone takes %s, want the latest release %s", readme, f[1], m[1])
			}
		}
	}
}

// IC-RC2 — **판별 표(docs/compatibility.ko.md)의 맨 위 줄은 지금 판이다.** 그 줄의 pqcaton 판(범위면 끝 판)은 릴리스 노트 맨 위
// 절의 판과 같다. `go.mod`의 pqcota 계열 모듈은 모두 같은 판이고, 표 · README · 데모 안내 · 맨 위 릴리스 노트 절이 적은 pqcota 판은
// 그 판과 같다. 새 판을 내며 표를 두면 사용자가 옛 조합을 따르고, 모듈 하나만 다른 판이면 상류가 검증하지 않은 조합이 된다.
func TestCompatibilityTableIsCurrent(t *testing.T) {
	note := latestNote.FindSubmatch(readRepo(t, "RELEASE_NOTES.md"))
	mods := goModUp.FindAllSubmatch(readRepo(t, "go.mod"), -1)
	top := compatTop.FindSubmatch(readRepo(t, filepath.Join("docs", "compatibility.ko.md")))
	if note == nil || len(mods) == 0 || top == nil {
		t.Fatalf("could not read the latest note (%v), go.mod (%d pqcota modules) or the table's top row (%v)", note != nil, len(mods), top != nil)
	}
	pinned := string(mods[0][2])
	for _, m := range mods[1:] {
		if string(m[2]) != pinned {
			t.Errorf("go.mod pins %s %s but %s %s: the pqcota modules must share one tag", mods[0][1], pinned, m[1], m[2])
		}
	}
	pqcaton := string(top[1])
	if len(top[2]) > 0 {
		pqcaton = string(top[2])
	}
	if pqcaton != string(note[1]) {
		t.Errorf("the table's top row is pqcaton %s, but the latest release is %s", pqcaton, note[1])
	}
	if string(top[3]) != pinned {
		t.Errorf("the table's top row pins pqcota %s, but go.mod requires %s", top[3], pinned)
	}
	readme := readmeUp.FindAllSubmatch(readRepo(t, "README.ko.md"), -1)
	if len(readme) < 3 {
		t.Errorf("README names the pqcota version in %d places, want the intro, the prerequisites and the matching-versions note", len(readme))
	}
	for _, m := range readme {
		if string(m[1]) != pinned {
			t.Errorf("README names pqcota %s, but go.mod requires %s", m[1], pinned)
		}
	}
	demo := demoUp.FindAllSubmatch(readRepo(t, filepath.Join("demo", "README.ko.md")), -1)
	if len(demo) < 2 {
		t.Errorf("the demo guide does not name the pqcota version and the clone tag")
	}
	for _, m := range demo {
		if v := string(m[1]) + string(m[2]); v != pinned {
			t.Errorf("the demo guide names pqcota %s, but go.mod requires %s", v, pinned)
		}
	}
	// v0.25.0 뒤의 절은 첫 소제목의 첫 항목에 함께 쓰는 pqcota를 적는다. 영어 노트와 한국어 노트 둘 다 본다.
	if string(note[1]) != "v0.25.0" {
		for _, f := range []string{"RELEASE_NOTES.md", "RELEASE_NOTES.ko.md"} {
			notes := readRepo(t, f)
			top := notes[latestNote.FindIndex(notes)[0]:]
			if m := noteUp.FindSubmatch(top); m == nil || string(m[1]) != pinned {
				t.Errorf("%s: the first item of the latest release section does not name `pqcota: %s`", f, pinned)
			}
		}
	}
}
