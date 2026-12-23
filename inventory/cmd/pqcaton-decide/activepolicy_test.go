// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// IC-MG168 — **첫 활성화 전에는 정책과 무관한 명령만 된다(이슈 #15 결정 6).** 활성화 기록이 없으면 open · new-round · delta -merged, rereview,
// remove-item, 머지 세션의 새 확정이 ErrNoActivePolicy로 멈추고 채택 명령을 안내하며 아무것도 쓰지 않는다. absorb · reprocess ·
// prepare-store · restore-history · exclude-observation · cancel-exclusion · cancel-removal은 활성화 때문에 멈추지 않는다. 흡수와 재처리가 남기는
// 기록은 활성화한 조직과 같다.
func TestCommandsBeforeTheFirstActivation(t *testing.T) {
	ctx := context.Background()
	led, active := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	path := openMergedFile(t, declPath, planned)

	st, err := merge.NewMemStore(org.ID("local"))
	if err != nil {
		t.Fatal(err)
	}
	openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) { return memMerge{st}, nil }
	openMergedStore = openAbsorbStore
	if err := prepareStore(io.Discard, "local"); err != nil {
		t.Fatal(err)
	}
	if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	if err := reprocess(io.Discard, "local", "", false); err != nil {
		t.Fatal(err)
	}
	pol := writeFile(t, "asset-scope.csv", cmdPolicyA)
	var out bytes.Buffer
	if err := restoreHistory(&out, "local", "", pol, false, true); err != nil || !strings.Contains(out.String(), "is not used") {
		t.Fatalf("restore-history: %v\n%s", err, out.String())
	}
	for name, err := range map[string]error{
		"exclude-observation": excludeObservation(io.Discard, excludeArgs{seq: "1", orgName: "local", dry: true}),
		"cancel-exclusion":    cancelExclusion(io.Discard, "9", "local", "kim", "why"),
		"cancel-removal":      cancelRemoval(io.Discard, "9", "local", "kim", "why"),
	} {
		if err == nil || errors.Is(err, merge.ErrNoActivePolicy) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// 기록은 활성화와 무관하다. 시각만 다르다.
	records := func(s merge.Store) *merge.Rows {
		t.Helper()
		r, err := s.Rows(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for i := range r.Absorptions {
			r.Absorptions[i].AbsorbedAt = time.Time{}
		}
		for i := range r.Commits {
			r.Commits[i].At = time.Time{}
		}
		return r
	}
	if a, b := records(active), records(st); !reflect.DeepEqual(a, b) {
		t.Fatalf("the records differ with an activation:\n%+v\n%+v", a, b)
	}

	dir := t.TempDir()
	plan := filepath.Join(dir, "plan.json")
	session := read(t, path)
	for name, run := range map[string]func() error{
		"open -merged":      func() error { return openMerged([]string{declPath}, "", "local", "", "", false) },
		"delta -merged":     func() error { _, _, err := sessionFromMerge(declPath, "local", "", ""); return err },
		"new-round -merged": func() error { _, err := loadMerged(declPath, "", "local", ""); return err },
		"rereview":          func() error { return rereview(path, declPath, "", "", "local", "", "", "") },
		"remove-item": func() error {
			return removeItem(io.Discard, removeArgs{kind: "asset", key: []string{"web-01", "openssl", "libssl"}, declPath: declPath, orgName: "local",
				operator: "kim", reason: "retired"})
		},
		"close":    func() error { return closeSession(path, "", "local", "", "", "", declPath, "") },
		"close -o": func() error { return closeSession(path, "", "local", plan, "", "", declPath, "") },
	} {
		got, err := stdout(t, run)
		if !errors.Is(err, merge.ErrNoActivePolicy) || !strings.Contains(err.Error(), "activate-scope -adopt") || got != "" {
			t.Errorf("%s: %v (stdout %q)", name, err, got)
		}
	}
	if read(t, path) != session || read(t, plan) != "<absent>" {
		t.Error("a refused command wrote a file")
	}
}

// IC-MG169 — **머지 세션은 활성 정책으로만 확정하고, 이미 확정한 세션의 확인은 활성 정책을 보지 않는다(이슈 #15 결정 6 · 8).** 다른 뜻의
// 정책을 활성화하면 새 확정이 ErrScopePolicy로 멈추고 재검토를 안내한다. 메모만 다른 정책이면 그대로 확정한다. -scope-assets에 활성
// 정책이 아닌 파일을 주면 멈춘다. 확정한 뒤 정책이 바뀌어도 같은 세션의 close는 「이미 확정함」이고 저장소를 열지 않는다.
func TestCloseFollowsTheActivePolicy(t *testing.T) {
	led, st := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000100)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(io.Discard, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	other := writeFile(t, "other.csv", cmdPolicyB)
	path := openMergedFile(t, declPath, planned)
	plan := filepath.Join(filepath.Dir(path), "plan.json")
	closeWith := func(file string) error { return closeSession(path, "", "local", plan, "", file, declPath, "") }

	if err := closeWith(other); !errors.Is(err, merge.ErrPolicyFileDiffers) {
		t.Fatalf("a file that is not the active policy: %v", err)
	}
	usePolicy(t, st, other)
	if err := closeWith(""); !errors.Is(err, review.ErrScopePolicy) || !strings.Contains(err.Error(), "rereview") {
		t.Fatalf("another active policy: %v", err)
	}
	if read(t, plan) != "<absent>" {
		t.Fatal("a refused close wrote the plan")
	}
	usePolicy(t, st, writeFile(t, "empty.csv", "action,runtime,lib,app_key,note\n")) // 정책 없음과 적용 지문이 같다
	if err := closeWith(""); err != nil {
		t.Fatal(err)
	}
	written := read(t, plan)
	usePolicy(t, st, other)
	openMergedStore = func(context.Context, string, org.ID) (absorbStore, error) {
		return nil, errors.New("must not be opened")
	}
	if err := closeWith(""); err != nil || read(t, plan) != written {
		t.Fatalf("the same session again after the policy changed: %v", err)
	}
}
