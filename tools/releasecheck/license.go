// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// v0.34.0부터 LICENSE의 Licensed Work는 판을 특정한다(「pqcaton Version 0.34.0.」). 발행할 때마다 바뀌는 값이라, 다음 판에 옛
// 판 번호가 남거나 「or later」가 다시 붙으면 태그 전에 막는다.
const (
	licenseMain = "LICENSE"
	licenseCopy = "LICENSES/BUSL-1.1.txt"
)

var licensedWork = regexp.MustCompile(`(?m)^Licensed Work:[ \t]+(.*?)[ \t]*$`)

// expectedWork: 발행할 판(vX.Y.Z)에서 만든 기대 문구.
func expectedWork(version string) (string, error) {
	if !regexp.MustCompile(`^v\d+\.\d+\.\d+$`).MatchString(version) {
		return "", fmt.Errorf("version %q is not vX.Y.Z", version)
	}
	return "pqcaton Version " + strings.TrimPrefix(version, "v") + ".", nil
}

// checkLicense: 두 사용권 파일이 바이트까지 같고, 둘 다 Licensed Work가 기대 문구와 꼭 같은가. 실패는 파일 · 기대값 · 실제값을 적는다.
func checkLicense(files map[string][]byte, version string) error {
	want, err := expectedWork(version)
	if err != nil {
		return err
	}
	for _, name := range []string{licenseMain, licenseCopy} {
		b, ok := files[name]
		if !ok {
			return fmt.Errorf("%s: missing", name)
		}
		m := licensedWork.FindSubmatch(b)
		if m == nil {
			return fmt.Errorf("%s: no 'Licensed Work:' line; want %q", name, want)
		}
		if got := string(m[1]); got != want {
			return fmt.Errorf("%s: Licensed Work is %q, want %q", name, got, want)
		}
	}
	if !bytes.Equal(files[licenseMain], files[licenseCopy]) {
		return errors.New(licenseCopy + " differs from " + licenseMain + "; they must be the same bytes")
	}
	return nil
}

// license: 발행할 판의 사용권 파일을 본다.
func cmdLicense(args []string) error {
	fs := flag.NewFlagSet("license", flag.ContinueOnError)
	repo := fs.String("repo", ".", "repository root")
	version := fs.String("version", "", "version being released")
	if err := fs.Parse(args); err != nil {
		return err
	}
	files := map[string][]byte{}
	for _, name := range []string{licenseMain, licenseCopy} {
		b, err := os.ReadFile(filepath.Join(*repo, name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		files[name] = b
	}
	if err := checkLicense(files, *version); err != nil {
		return err
	}
	want, _ := expectedWork(*version)
	fmt.Printf("✓ license: Licensed Work is %q in %s and %s (same bytes)\n", want, licenseMain, licenseCopy)
	return nil
}
