// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

// 리포에 든 그림은 생성기가 만드는 것과 바이트까지 같다. 그림만 손으로 고치거나 생성기만 고치고 다시 만들지 않으면 여기서 막힌다.
// 만든 그림은 모두 XML로 읽힌다.
func TestCommittedImagesAreWhatTheGeneratorMakes(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := render(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 7 {
		t.Fatalf("the generator makes %d files, want 7", len(files))
	}
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is not what the generator makes; run make generate", rel)
		}
		if err := xml.Unmarshal(want, new(struct{ XMLName xml.Name })); err != nil {
			t.Errorf("%s is not well-formed XML: %v", rel, err)
		}
	}
}
