// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/ingest"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/normalize"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
)

// stderrOf — fn이 표준 오류에 쓴 것.
func stderrOf(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	ferr := fn()
	os.Stderr = old
	w.Close()
	var b bytes.Buffer
	if _, err := b.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return b.String(), ferr
}

// IC-MG87 — **명령으로 제외하면 막힌 확정이 열리고, 취소하면 다시 막힌다(이슈 #7).** 정책 파일이 없는 관측은 흡수하기 전의 확정을 막는다.
// -dry-run은 판단과 지문만 내고 아무것도 쓰지 않으며, -confirm은 그 지문으로만 쓴다. 둘 다 없거나 함께 있으면 거절한다. 제외하면
// 머지 버전이 바뀌어 재검토를 안내하고, 재검토하고 서명하면 확정되며 제외한 사실과 사유를 함께 알린다. 흡수는 그 관측을 건너뛴 것으로
// 세어 알린다. 취소하면 흡수를 안내하며 다시 막는다.
func TestExclusionCommands(t *testing.T) {
	led, st := absorbWorld(t)
	ingestHost(t, led, "a0", "node:ab12", "web-01.corp.example", 1700000200)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	if err := absorb(&bytes.Buffer{}, declPath, nil, "local", ""); err != nil {
		t.Fatal(err)
	}
	path := openMergedFile(t, declPath, planned)

	lost, err := merge.LoadPolicy(writeFile(t, "lost.csv", "action,runtime,lib,app_key,note\nexclude,openssl,libzzz*,*,x\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.IngestWith([]*discoveryv1.CollectionResult{hostResult("node:ab12", "web-01.corp.example", 1700000100)},
		ingest.IngestOptions{SnapshotPrefix: "lost", RulesetVersion: normalize.RulesetVersion, Store: led, AssetPolicy: lost.Policy}); err != nil {
		t.Fatal(err)
	}
	obs, err := led.Observations("node:ab12")
	if err != nil || len(obs) != 2 {
		t.Fatalf("%v %v", obs, err)
	}
	seq := fmt.Sprint(obs[1].Seq)
	closeIt := func() (string, error) {
		return stderrOf(t, func() error {
			_, err := stdout(t, func() error { return closeSession(path, "", "local", "", "", "", declPath, "") })
			return err
		})
	}
	if _, err := closeIt(); !errors.Is(err, review.ErrMergeStale) || !strings.Contains(err.Error(), "pqcaton-decide absorb") {
		t.Fatalf("an unabsorbed observation should block: %v", err)
	}

	// 표를 준비하는 명령은 흡수하지 않는다. 막고 있던 관측은 그대로 제외할 수 있다.
	var ps bytes.Buffer
	if err := prepareStore(&ps, "local"); err != nil || !strings.Contains(ps.String(), "nothing was absorbed") {
		t.Fatalf("%v\n%s", err, ps.String())
	}
	if rows, _ := st.Rows(context.Background()); len(rows.Absorptions) != 1 {
		t.Fatalf("prepare-store absorbed: %d", len(rows.Absorptions))
	}

	base := excludeArgs{seq: seq, orgName: "local", operator: "보안팀", reason: "정책 파일이 없다"}
	run := func(edit func(*excludeArgs)) (string, error) {
		a := base
		edit(&a)
		var out bytes.Buffer
		err := excludeObservation(&out, a)
		return out.String(), err
	}
	for what, edit := range map[string]func(*excludeArgs){
		"둘 다 없음": func(*excludeArgs) {},
		"둘 다 있음": func(a *excludeArgs) { a.dry, a.confirm = true, "x" },
		"사유 없음":  func(a *excludeArgs) { a.confirm, a.reason = "x", " " },
		"번호 아님":  func(a *excludeArgs) { a.dry, a.seq = true, "first" },
		"다른 지문":  func(a *excludeArgs) { a.confirm = "x" },
		"맞는 정책":  func(a *excludeArgs) { a.dry, a.policies = true, []string{lost.Path} },
	} {
		if _, err := run(edit); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	out, err := run(func(a *excludeArgs) { a.dry, a.operator, a.reason = true, "", "" })
	if err != nil {
		t.Fatal(err)
	}
	fp := regexp.MustCompile(`-confirm (\S+)`).FindStringSubmatch(out)
	if fp == nil || !strings.Contains(out, merge.ReasonNoPolicy) || !strings.Contains(out, merge.StandWhyPartialUnknown) ||
		!strings.Contains(out, "1 of 1 result(s)") || !strings.Contains(out, "nothing was written") {
		t.Fatalf("preview:\n%s", out)
	}
	if rows, _ := st.Rows(context.Background()); len(rows.AbsorbExclusions) != 0 {
		t.Fatal("-dry-run or a refusal wrote an exclusion")
	}
	if out, err = run(func(a *excludeArgs) { a.confirm = fp[1] }); err != nil || !strings.Contains(out, "exclusion 1 recorded") {
		t.Fatalf("%v\n%s", err, out)
	}

	if _, err := closeIt(); !errors.Is(err, review.ErrMergeStale) || !strings.Contains(err.Error(), "rereview") {
		t.Fatalf("the exclusion should ask for a rereview: %v", err)
	}
	if err := rereview(path, declPath, "", "local", "", "", ""); err != nil {
		t.Fatal(err)
	}
	resign(t, path)
	warned, err := closeIt()
	if err != nil || !strings.Contains(warned, "1 observation(s) are excluded") || !strings.Contains(warned, "정책 파일이 없다") {
		t.Fatalf("after the rereview: %v\n%s", err, warned)
	}

	var ab bytes.Buffer
	if err := absorb(&ab, declPath, nil, "local", ""); err != nil || !strings.Contains(ab.String(), "skipped: observation "+seq) {
		t.Fatalf("%v\n%s", err, ab.String())
	}
	if rows, _ := st.Rows(context.Background()); len(rows.Absorptions) != 1 {
		t.Fatalf("%d absorptions", len(rows.Absorptions))
	}

	for _, a := range [][3]string{{"0", "o", "r"}, {"1", "", "r"}, {"1", "o", " "}, {"9", "o", "r"}} {
		if err := cancelExclusion(&bytes.Buffer{}, a[0], "local", a[1], a[2]); err == nil {
			t.Errorf("cancel %v: accepted", a)
		}
	}
	var cx bytes.Buffer
	if err := cancelExclusion(&cx, "1", "local", "보안팀", "파일을 찾았다"); err != nil || !strings.Contains(cx.String(), "exclusion 1 no longer applies") {
		t.Fatalf("%v\n%s", err, cx.String())
	}
	if _, err := closeIt(); !errors.Is(err, review.ErrMergeStale) || !strings.Contains(err.Error(), "pqcaton-decide absorb") {
		t.Fatalf("after the cancellation: %v", err)
	}
	if err := absorb(&ab, declPath, []string{lost.Path}, "local", ""); err != nil {
		t.Fatal(err)
	}
	if rows, _ := st.Rows(context.Background()); len(rows.Absorptions) != 2 {
		t.Fatalf("the found policy should absorb it: %d", len(rows.Absorptions))
	}

	// 저장소를 열지 못한 이유에 연결 문자열이 새지 않는다.
	const secret = "postgres://w:s3cret@db.internal/x"
	t.Setenv(decision.DSNEnv, secret)
	openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) { return nil, errors.New("dial " + secret) }
	if err := prepareStore(&bytes.Buffer{}, "local"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("prepare-store leaked the connection string or lost the failure: %v", err)
	}
	if err := cancelExclusion(&bytes.Buffer{}, "1", "local", "o", "r"); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("the connection string leaked or the failure was lost: %v", err)
	}
}
