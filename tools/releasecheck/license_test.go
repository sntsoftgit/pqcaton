// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const licenseFixture = "Licensor:             SNT Soft\n\nLicensed Work:        pqcaton Version 0.34.0.\n" +
	"                      The Licensed Work is (c) 2026 SNT Soft Co., Ltd.\n\nAdditional Use Grant: 3 or fewer nodes\n"

// IC-RC3 — **발행할 판의 사용권 파일을 본다.** LICENSE와 LICENSES/BUSL-1.1.txt가 바이트까지 같고, Licensed Work가 발행할 판에서
// 만든 문구(v0.34.0이면 「pqcaton Version 0.34.0.」)와 꼭 같아야 한다. 두 파일에 옛 판 번호가 남거나, 「or later」가 다시 붙거나,
// 두 파일이 다르거나, 줄이 없으면 실패하고, 실패는 파일 · 기대값 · 실제값을 적는다.
func TestLicenseNamesTheReleasedVersion(t *testing.T) {
	both := func(s string) map[string][]byte {
		return map[string][]byte{licenseMain: []byte(s), licenseCopy: []byte(s)}
	}
	if err := checkLicense(both(licenseFixture), "v0.34.0"); err != nil {
		t.Fatalf("want ok, got %v", err)
	}
	for name, tc := range map[string]struct {
		files   map[string][]byte
		version string
		want    []string // 오류에 들어 있어야 할 것
	}{
		"old version left in both": {both(licenseFixture), "v0.35.0",
			[]string{licenseMain, `"pqcaton Version 0.34.0."`, `"pqcaton Version 0.35.0."`}},
		"or later again": {both(strings.Replace(licenseFixture, "0.34.0.", "0.34.0 or later.", 1)), "v0.34.0",
			[]string{licenseMain, `"pqcaton Version 0.34.0 or later."`, `"pqcaton Version 0.34.0."`}},
		"copy differs": {map[string][]byte{licenseMain: []byte(licenseFixture),
			licenseCopy: []byte(strings.Replace(licenseFixture, "3 or fewer", "5 or fewer", 1))}, "v0.34.0",
			[]string{licenseCopy, "differs from " + licenseMain}},
		"copy has an old version": {map[string][]byte{licenseMain: []byte(licenseFixture),
			licenseCopy: []byte(strings.Replace(licenseFixture, "0.34.0.", "0.33.0.", 1))}, "v0.34.0",
			[]string{licenseCopy, `"pqcaton Version 0.33.0."`, `"pqcaton Version 0.34.0."`}},
		"no line":     {both("Licensor: SNT Soft\n"), "v0.34.0", []string{licenseMain, "no 'Licensed Work:' line"}},
		"bad version": {both(licenseFixture), "0.34.0", []string{`"0.34.0" is not vX.Y.Z`}},
	} {
		err := checkLicense(tc.files, tc.version)
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error %q lacks %q", name, err, w)
			}
		}
	}

	// 명령: 리포의 두 파일을 읽는다.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "LICENSES"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{licenseMain, licenseCopy} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(licenseFixture), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmdLicense([]string{"-repo", dir, "-version", "v0.34.0"}); err != nil {
		t.Fatalf("cmdLicense: want ok, got %v", err)
	}
	if err := cmdLicense([]string{"-repo", dir, "-version", "v0.34.1"}); err == nil {
		t.Fatal("cmdLicense with the next version: want an error")
	}
}
