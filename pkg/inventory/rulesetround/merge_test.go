// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package rulesetround_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

const mergeV1 = "merge-version-1"

// folderSession — 지금 규칙으로 결과 폴더에서 연 세션. libssl과 머지에 없을 libgone에 사람의 값이 있다.
func folderSession() review.Session {
	sf := oldSession()
	sf.RulesetVersion = review.RulesetVersion
	sf.Items[0].Sources = []review.EvidenceSource{{FindingID: "f-1", Fingerprint: "fp-1", SourceNodeID: "n1"}}
	gone := sf.Items[0]
	gone.ID, gone.Conclusion = "n1/openssl/libgone", "제거한다"
	sf.Items = append(sf.Items, gone)
	return sf
}

// builtFromMerge — 지금의 머지로 세운 세션. libssl의 근거는 folderSession과 같은 finding · 지문이다.
func builtFromMerge(edit func(*review.Built)) func() (*review.Built, error) {
	return func() (*review.Built, error) {
		sf, _ := rebuilt()
		sf.Items[0].Sources = []review.EvidenceSource{{FindingID: "f-1", Fingerprint: "fp-1", SourceNodeID: "n1"}}
		sf.Merge = &review.MergeRef{Version: mergeV1, DeclarationDigest: "d", ProcessingKey: "pk", Nodes: []string{"n1"},
			BasisRule: review.BasisRuleMergeV1}
		b := &review.Built{Session: sf, Org: "acme"}
		if edit != nil {
			edit(b)
		}
		return b, nil
	}
}

func mergeRequest(path string, edit func(*review.Built)) rulesetround.Request {
	return rulesetround.Request{OldPath: path, OutPath: path, Org: "acme", NewID: newID,
		Merge: &rulesetround.MergeInput{Version: mergeV1, Rebuild: builtFromMerge(edit)}}
}

// mergeWorld: folderSession을 edit로 고친 세션 파일과 상태 폴더.
func mergeWorld(t *testing.T, edit func(*review.Session), fault func(point, path string) error) (string, *store.State) {
	t.Helper()
	path, st := world(t, fault)
	sf := folderSession()
	if edit != nil {
		edit(&sf)
	}
	if err := review.Save(path, sf); err != nil {
		t.Fatal(err)
	}
	return path, st
}

func marker(t *testing.T, st *store.State) *store.Round {
	t.Helper()
	m, err := st.RoundFrom(store.Identity{Kind: rulesetround.Kind, Org: "acme", SessionID: oldSession().SessionID})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// IC-MG74 — **결과 폴더 세션을 같은 규칙 · 정책에서 머지 기반 새 회차로 넘긴다(이슈 #6).** 미리 보기는 아무것도 쓰지 않고 보관 ·
// 보고서 자리, 이전 · 새 판정 대상 수, 머지 버전을 알려 준다. 연 새 세션은 새 id · 머지 기록을 들고, 근거의 finding과 지문이 같은
// 항목도 결론 · 계획 칸 · 정책 결론 · 검토자 · 서명이 비고 옛 값은 참고값으로만 있다. 머지에 없는 항목은 보고서에만 남는다. 까닭은
// 규칙 전환 · 정책 회차와 따로 적힌다(세션 · 보고서 · 회차 표지). 보관본은 옛 바이트 그대로다. 멈춘 뒤 복구하면 끊김 없이 연
// 것과 같은 바이트이고, 쓰기가 정해지기 전에 멈췄으면 이전 상태 그대로다. 같은 요청은 두 번 열리지 않는다.
func TestMergeRoundFromAResultsFolderSession(t *testing.T) {
	path, st := mergeWorld(t, nil, nil)
	defer st.Close()
	oldBytes, _ := os.ReadFile(path)
	before := entries(filepath.Dir(path))
	pre, err := rulesetround.PreviewMerge(mergeRequest(path, nil))
	if err != nil {
		t.Fatal(err)
	}
	if after := entries(filepath.Dir(path)); len(after) != len(before) {
		t.Fatalf("the preview wrote files: %v", after)
	}
	if pre.Merge.Version != mergeV1 || pre.Old != (rulesetround.QueueSize{Items: 2, Mandatory: 2}) ||
		pre.New != (rulesetround.QueueSize{Items: 1, Mandatory: 1}) || pre.FromSessionID != oldSession().SessionID {
		t.Errorf("preview %+v", pre)
	}
	res, err := rulesetround.Open(st, mergeRequest(path, nil), store.Check{}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if res.Archive != pre.Archive || res.Report != pre.Report {
		t.Errorf("written to %+v, the preview said %s and %s", res, pre.Archive, pre.Report)
	}
	want := files(t, res, path)
	if want["archive"] != string(oldBytes) {
		t.Error("the archive is not the old session byte for byte")
	}

	next, err := review.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if next.SessionID != newID || next.BasisRule() != review.BasisRuleMergeV1 || next.Reviewer != "" || next.Signature != "" ||
		next.PolicyDecisions["openssl/libssl"] != "" || next.PreviousPolicyDecisions["openssl/libssl"] != "교체" {
		t.Errorf("the new session: %+v", next)
	}
	if len(next.Items) != 1 {
		t.Fatalf("an item the merge does not have was carried: %+v", next.Items)
	}
	if it := next.Items[0]; it.Conclusion != "" || it.Plan || it.Kind != "" || it.Previous == nil ||
		it.Previous.Conclusion != "교체한다" || !it.Previous.Plan || it.Previous.SessionID != oldSession().SessionID {
		t.Errorf("current or reference values: %+v / %+v", it, it.Previous)
	}
	ref := review.MergeChangeRef{Reason: review.MergeRoundInput, FromSessionID: oldSession().SessionID, MergeVersion: mergeV1,
		Report: filepath.Base(res.Report), Archive: filepath.Base(res.Archive)}
	if next.MergeChange == nil || *next.MergeChange != ref || next.RulesetChange != nil || next.ScopeChange != nil {
		t.Errorf("the reason of the round: %+v, ruleset %+v, scope %+v", next.MergeChange, next.RulesetChange, next.ScopeChange)
	}
	rep, err := review.DecodeReport([]byte(want["report"]))
	if err != nil || rep.Reason != review.MergeRoundInput || rep.MergeVersion != mergeV1 || rep.FromSessionID != oldSession().SessionID ||
		rep.ToSessionID != newID {
		t.Fatalf("report %+v (%v)", rep, err)
	}
	changes := map[string]string{}
	for _, c := range rep.Items {
		changes[c.ID] = c.Change + " " + c.PreviousConclusion
	}
	if changes["n1/openssl/libgone"] != review.ChangeOnlyOld+" 제거한다" || len(changes) != 2 {
		t.Errorf("report items %v", changes)
	}
	if m := marker(t, st); m == nil || m.Reason != review.MergeRoundInput || m.To != newID || m.FromRuleset != m.ToRuleset {
		t.Errorf("round marker %+v", m)
	}
	n := entries(filepath.Dir(path))
	if _, err := rulesetround.Open(st, mergeRequest(path, nil), store.Check{}, time.Second); !errors.Is(err, review.ErrMergeRound) {
		t.Errorf("the same round again: %v", err)
	}
	if after := entries(filepath.Dir(path)); len(after) != len(n) {
		t.Error("a second request made files")
	}

	for _, c := range []struct {
		point     string
		committed bool
	}{{store.FaultPrepared, false}, {store.FaultRecordPrepared, false}, {store.FaultApply, true}, {store.FaultDone, true}} {
		t.Run(c.point, func(t *testing.T) {
			fired := false
			p2, st2 := mergeWorld(t, nil, func(pt, _ string) error {
				if pt == c.point && !fired {
					fired = true
					return errors.New("stopped")
				}
				return nil
			})
			res2, err := rulesetround.Open(st2, mergeRequest(p2, nil), store.Check{}, time.Second)
			if err == nil {
				t.Fatal("the injected stop did not happen")
			}
			st2.Close()
			again := openState(t, filepath.Dir(p2), nil)
			defer again.Close()
			if err := again.Recover(time.Second); err != nil {
				t.Fatal(err)
			}
			if c.committed {
				if got := files(t, res2, p2); !reflect.DeepEqual(got, want) || marker(t, again) == nil {
					t.Error("after recovery the round differs from an uninterrupted one")
				}
				return
			}
			now, _ := os.ReadFile(p2)
			if string(now) != string(oldBytes) || len(entries(filepath.Dir(p2))) != len(before) || marker(t, again) != nil {
				t.Errorf("after recovery the previous state is not intact: %v", entries(filepath.Dir(p2)))
			}
		})
	}
}

// IC-MG75 — **입력 전환 회차를 열 수 없는 경우(이슈 #6).** 이미 머지 기반인 세션, 다른 상류 규칙 판, 정책 지문이 없거나 다른 세션,
// 다른 조직, 이 기계 스캔으로 연 세션(스코프가 조직이 아니라 이름표다), 흡수하지 않은 관측, 머지가 아닌 보고서로 세운 세션, 확인한
// 머지 버전이 없는 요청, 정책 회차와 함께 쓴 요청을 저마다의 오류로 거절한다. 미리 보기도 같은 오류를 낸다. 어느 경우도 파일 ·
// 회차 표지를 남기지 않고 세션은 바이트 그대로다. 계획 규칙 판만 다른 옛 세션은 갈 다른 회차가 없으므로 열린다.
func TestMergeRoundRefusals(t *testing.T) {
	scopeLock := func(lock string) func(error) bool {
		return func(err error) bool {
			var sc *review.ScopeChanged
			return errors.As(err, &sc) && sc.Lock == lock
		}
	}
	is := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }
	for name, c := range map[string]struct {
		old      func(*review.Session)
		built    func(*review.Built)
		req      func(*rulesetround.Request)
		want     func(error) bool
		openOnly bool
	}{
		"already merged": {old: func(s *review.Session) {
			b, _ := builtFromMerge(nil)()
			s.Merge = b.Session.Merge
		}, want: is(review.ErrMergeRound)},
		"another ruleset":     {old: func(s *review.Session) { s.RulesetVersion = oldSession().RulesetVersion }, want: is(review.ErrMergeRoundRuleset)},
		"no policy digest":    {old: func(s *review.Session) { s.ScopePolicyDigestV1 = "" }, want: scopeLock(review.ScopeLockBaseline)},
		"another policy":      {built: func(b *review.Built) { b.Session.ScopePolicyDigestV1 = "other" }, want: scopeLock(review.ScopeLockUnactivated)},
		"another org":         {req: func(r *rulesetround.Request) { r.Org = "globex" }, want: is(rulesetround.ErrOrgMismatch)},
		"rebuilt another org": {built: func(b *review.Built) { b.Session.Scope = "org://globex" }, want: is(rulesetround.ErrOrgMismatch)},
		"local scan":          {old: func(s *review.Session) { s.Scope = "host://local" }, want: is(rulesetround.ErrOrgMismatch)},
		"unabsorbed":          {built: func(b *review.Built) { b.Unabsorbed = 1 }, want: is(review.ErrMergeRoundUnabsorbed)},
		"not from the merge":  {built: func(b *review.Built) { b.Session.Merge = nil }, want: is(review.ErrNotMerged)},
		"no confirmed version": {req: func(r *rulesetround.Request) { r.Merge.Version = "" }, want: is(rulesetround.ErrNoMergeVersion),
			openOnly: true},
		"with a baseline": {req: func(r *rulesetround.Request) { r.Baseline, r.Upstream = "x", &review.UpstreamCheck{} },
			want: func(err error) bool { return err != nil }},
	} {
		t.Run(name, func(t *testing.T) {
			path, st := mergeWorld(t, c.old, nil)
			defer st.Close()
			raw, _ := os.ReadFile(path)
			before := entries(filepath.Dir(path))
			req := mergeRequest(path, c.built)
			if c.req != nil {
				c.req(&req)
			}
			if _, err := rulesetround.PreviewMerge(req); !c.openOnly && !c.want(err) {
				t.Errorf("preview: %v", err)
			}
			if _, err := rulesetround.Open(st, req, store.Check{}, time.Second); !c.want(err) {
				t.Errorf("open: %v", err)
			}
			now, _ := os.ReadFile(path)
			if after := entries(filepath.Dir(path)); !reflect.DeepEqual(after, before) || string(now) != string(raw) || marker(t, st) != nil {
				t.Errorf("a refused round wrote something: %v → %v", before, after)
			}
		})
	}

	path, st := mergeWorld(t, func(s *review.Session) {
		s.RulesetVersion = review.UpstreamRuleset(review.RulesetVersion) + "+pqcaton-plan/v1"
	}, nil)
	defer st.Close()
	if _, err := rulesetround.Open(st, mergeRequest(path, nil), store.Check{}, time.Second); err != nil {
		t.Errorf("a session that differs only in the plan ruleset: %v", err)
	}
}

// IC-MG76 — **확인과 실행 사이에 이전 세션 · 선언 · 정책이나 머지가 바뀌면 아무것도 쓰지 않는다(이슈 #6).** 파일은 입력 지문으로,
// 머지는 확인한 버전으로 잠금 안에서 견준다.
func TestMergeRoundStopsWhenSomethingChanged(t *testing.T) {
	for _, which := range []string{"session", "declaration", "scope-assets", "merge"} {
		t.Run(which, func(t *testing.T) {
			path, st, in := inputsWorld(t)
			defer st.Close()
			if err := review.Save(path, folderSession()); err != nil {
				t.Fatal(err)
			}
			chk, err := rulesetround.Snapshot(rulesetround.Inputs(path, in["declaration"], "", in["scope-assets"]))
			if err != nil {
				t.Fatal(err)
			}
			req := mergeRequest(path, nil)
			pre, err := rulesetround.PreviewMerge(req)
			if err != nil {
				t.Fatal(err)
			}
			req.Merge.Version = pre.Merge.Version
			if which == "merge" {
				req.Merge.Rebuild = builtFromMerge(func(b *review.Built) { b.Session.Merge.Version = "merge-version-2" })
			} else if which == "session" {
				sf := folderSession()
				sf.Items[0].Conclusion = "다시 생각했다"
				if err := review.Save(path, sf); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(in[which], []byte("v2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(path)
			before := entries(filepath.Dir(path))
			if _, err := rulesetround.Open(st, req, chk, time.Second); !errors.Is(err, store.ErrStale) {
				t.Fatalf("err = %v, want ErrStale", err)
			}
			now, _ := os.ReadFile(path)
			if after := entries(filepath.Dir(path)); !reflect.DeepEqual(after, before) || string(now) != string(raw) || marker(t, st) != nil {
				t.Errorf("something was written: %v → %v", before, after)
			}
		})
	}
}
