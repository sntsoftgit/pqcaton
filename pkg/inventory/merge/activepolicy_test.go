// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
)

func adopt(raw []byte) merge.ActivationInput {
	return merge.ActivationInput{Raw: raw, Approver: "kim", Source: merge.ActivatedAdopt}
}

func candidate(raw string) merge.ActivationInput {
	return merge.ActivationInput{Raw: []byte(raw), Approver: "lee", Source: merge.ActivatedCandidate, ScopeSession: "scope-1"}
}

func mustActivate(t *testing.T, s merge.Store, in merge.ActivationInput) merge.PolicyActivation {
	t.Helper()
	a, wrote, err := s.ActivatePolicy(ctx, in)
	if err != nil || !wrote {
		t.Fatalf("activating: %v (written %v)", err, wrote)
	}
	return a
}

// IC-MG165 — **활성화 기록은 조직마다 차례로 쌓이고, 마지막 것이 활성 정책이다(이슈 #15 결정 6).** 기록이 없으면 ErrNoActivePolicy이고
// 「정책 없음」으로 읽지 않는다. 첫 기록은 채택뿐이고, 채택보다 먼저 활성화한 후보는 거절한다. 정책 없음과 규칙이 0개인 파일은 적용 지문이 같지만 두 기록으로 남는다. 메모만 다른 파일도 새 기록과 새
// 원문이고 적용 지문은 같다. 원문까지 같으면 아무것도 쓰지 않는다. 활성화한 뒤에는 다른 정책을 채택하지 못한다. 승인자가 없거나, 출처와
// 입력이 맞지 않거나, 형식이 틀린 정책은 거절한다. 쓰는 도중에 실패하면 원문도 기록도 남지 않는다. 메모리와 Postgres가 같다.
func TestPolicyActivations(t *testing.T) {
	const rule = policyHeader + "exclude,openssl,libssl*,*,first\n"
	const noted = policyHeader + "exclude,openssl,libssl*,*,second\n"
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			s := k.open(t, uniqOrg("mg165"))
			if _, err := merge.Active(ctx, s); !errors.Is(err, merge.ErrNoActivePolicy) {
				t.Fatalf("no activation: %v", err)
			}
			for name, in := range map[string]merge.ActivationInput{
				"no approver":                   {Raw: []byte(rule), Approver: " ", Source: merge.ActivatedAdopt},
				"no source":                     {Raw: []byte(rule), Approver: "kim"},
				"a candidate without a session": {Raw: []byte(rule), Approver: "kim", Source: merge.ActivatedCandidate},
				"a candidate without a file":    {Approver: "kim", Source: merge.ActivatedCandidate, ScopeSession: "scope-1"},
				"adopting with a scope session": {Approver: "kim", Source: merge.ActivatedAdopt, ScopeSession: "scope-1"},
				"a file that is not a policy":   adopt([]byte("not a policy\n1,2\n")),
			} {
				if _, _, err := s.ActivatePolicy(ctx, in); !errors.Is(err, merge.ErrInvalid) {
					t.Errorf("%s: %v, want ErrInvalid", name, err)
				}
			}
			// 첫 기록은 채택뿐이다. 자산 스코프 세션이 확정한 정책도 채택보다 앞서지 못한다.
			if _, _, err := s.ActivatePolicy(ctx, candidate(rule)); !errors.Is(err, merge.ErrNoActivePolicy) {
				t.Fatalf("a candidate before adopting: %v", err)
			}
			if l, err := s.PolicyActivations(ctx); err != nil || len(l) != 0 {
				t.Fatalf("a refused activation left %+v %v", l, err)
			}
			none := mustActivate(t, s, adopt(nil))
			if _, _, err := s.ActivatePolicy(ctx, adopt([]byte(policyHeader))); !errors.Is(err, merge.ErrPolicyAdopted) {
				t.Fatalf("adopting a second policy: %v", err)
			}
			empty := mustActivate(t, s, candidate(policyHeader))
			first := mustActivate(t, s, candidate(rule))

			boom := errors.New("boom")
			merge.SetFailpoint(s, func(string) error { return boom })
			if _, _, err := s.ActivatePolicy(ctx, candidate(noted)); !errors.Is(err, boom) {
				t.Fatalf("a failure while activating: %v", err)
			}
			merge.SetFailpoint(s, nil)
			if a, err := merge.Active(ctx, s); err != nil || a.Seq != first.Seq {
				t.Fatalf("after the failure: %+v %v", a, err)
			}
			second := mustActivate(t, s, candidate(noted))
			if again, wrote, err := s.ActivatePolicy(ctx, candidate(noted)); err != nil || wrote || again.Seq != second.Seq {
				t.Fatalf("the active policy again: %+v %v %v", again, wrote, err)
			}

			list, err := s.PolicyActivations(ctx)
			if err != nil || !reflect.DeepEqual(list, []merge.PolicyActivation{none, empty, first, second}) {
				t.Fatalf("activations %+v %v", list, err)
			}
			for i, a := range list {
				if a.Seq != int64(i+1) || a.ActivatedAt.IsZero() {
					t.Fatalf("activation %d: %+v", i+1, a)
				}
			}
			if none.FileSHA256 != "" || empty.FileSHA256 == "" || none.Digest != empty.Digest || none.Digest != invscope.PolicyDigest(nil) {
				t.Fatalf("no policy %+v and an empty file %+v", none, empty)
			}
			if first.FileSHA256 == second.FileSHA256 || first.Digest != second.Digest || first.Digest == none.Digest {
				t.Fatalf("two files that differ in a note: %+v %+v", first, second)
			}
			for sha, want := range map[string]string{empty.FileSHA256: policyHeader, first.FileSHA256: rule, second.FileSHA256: noted} {
				if raw, err := s.PolicyOriginal(ctx, sha); err != nil || string(raw) != want {
					t.Fatalf("the original %s: %q %v", sha, raw, err)
				}
			}
			if _, err := s.PolicyOriginal(ctx, "missing"); !errors.Is(err, merge.ErrPreservedCorrupt) {
				t.Fatalf("an original that is not there: %v", err)
			}
			if a, err := merge.Active(ctx, s); err != nil || a.Seq != second.Seq || len(a.Policy.Rules) != 1 || a.Policy.Rules[0].Note != "second" {
				t.Fatalf("active %+v %v", a, err)
			}
			// 같은 적용 지문이면 먼저 활성화한 것이다.
			if a, err := merge.ActivatedAs(ctx, s, second.Digest); err != nil || a.Seq != first.Seq {
				t.Fatalf("by digest: %+v %v", a, err)
			}
			if a, err := merge.ActivatedAs(ctx, s, none.Digest); err != nil || a.Seq != 1 || a.Policy != nil {
				t.Fatalf("no policy by digest: %+v %v", a, err)
			}
			if _, err := merge.ActivatedAs(ctx, s, "scope-policy-v1:none"); !errors.Is(err, merge.ErrPolicyNotActivated) {
				t.Fatalf("a digest that is not on record: %v", err)
			}
		})
	}
}

// IC-MG166 — **활성화는 머지 기록과 커밋 장부를 바꾸지 않고, 머지는 활성 정책의 적용 지문만 따른다.** 메모만 다른 정책을 활성화하면 머지
// 버전이 그대로다. 뜻이 다른 정책이면 다시 적재하지 않아도 관리 여부와 버전이 바뀌고, 그 뒤 옛 지문으로 찾은 정책의 재현은 바꾸기 전과
// 식별 · 버전이 같다. 메모리와 Postgres가 같다.
func TestActivationAppliesWhenTheMergeIsRead(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			o := uniqOrg("mg166")
			led, s := p.ledger(t, o), p.store(t, o)
			ingestUnder(t, led, "a", merge.Policy{}, opensslResult("web-01", 1700000100, "libssl"))
			absorbAll(t, s, led)
			before := rows(t, s)
			read := func() *merge.View {
				t.Helper()
				a, err := merge.Active(ctx, s)
				if err != nil {
					t.Fatal(err)
				}
				v, err := merge.Build(ctx, s, led, []string{"web-01"}, a.Keys())
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			replay := func(digest string) (string, merge.ReplayIdentity) {
				t.Helper()
				a, err := merge.ActivatedAs(ctx, s, digest)
				if err != nil {
					t.Fatal(err)
				}
				r, err := merge.BuildAt(ctx, s, 1, func(*merge.Rows) []string { return []string{"web-01"} }, a.Keys())
				if err != nil {
					t.Fatal(err)
				}
				return r.Version, r.Identity
			}
			first := mustActivate(t, s, adopt([]byte(policyHeader+"exclude,openssl,libcrypto*,*,first\n")))
			was := read()
			version, identity := replay(first.Digest)
			mustActivate(t, s, candidate(policyHeader+"exclude,openssl,libcrypto*,*,second\n"))
			if now := read(); now.Version != was.Version {
				t.Fatalf("a note changed the merge version: %s → %s", was.Version, now.Version)
			}
			mustActivate(t, s, candidate(policyHeader+"exclude,openssl,libssl*,*,third\n"))
			now := read()
			if now.Version == was.Version || now.Merged.Items[0].Management != merge.ManagementExcluded || was.Merged.Items[0].Management != merge.ManagementManaged {
				t.Fatalf("the new policy is not applied: %s %s → %s %s", was.Version, was.Merged.Items[0].Management, now.Version, now.Merged.Items[0].Management)
			}
			if v, id := replay(first.Digest); v != version || !reflect.DeepEqual(id, identity) {
				t.Fatalf("the replay under the earlier policy changed: %+v → %+v", identity, id)
			}
			if !reflect.DeepEqual(rows(t, s), before) {
				t.Fatal("activating changed the merge records or the ledger")
			}
		})
	}
}

// IC-MG167 — **Postgres의 활성화 기록: 동시 활성화 · 권한 · 조직 격리 · 손상.** 동시에 활성화해도 번호가 겹치거나 비지 않는다. 쓰기 롤은
// 활성화하고, 조회 롤은 읽기만 하며, 어느 롤도 기록을 고치거나 지우지 못한다. 다른 조직의 정책은 보이지 않는다. 원문이 기록과 다르면
// ErrPreservedCorrupt이고 그 정책으로 읽지 않는다.
func TestPolicyActivationsOnPostgres(t *testing.T) {
	super := superDSN(t)
	prepareRoles(t, super)
	o, other := uniqOrg("mg167"), uniqOrg("mg167-other")
	w := openPg(t, roleDSN(t, super, writerRole), o)
	mustActivate(t, w, adopt(nil))
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = w.ActivatePolicy(ctx, candidate(policyHeader+fmt.Sprintf("exclude,openssl,lib%d*,*,\n", i)))
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	list, err := w.PolicyActivations(ctx)
	if err != nil || len(list) != 9 {
		t.Fatalf("%d activations: %v", len(list), err)
	}
	for i, a := range list {
		if a.Seq != int64(i+1) {
			t.Fatalf("activation numbers %+v", list)
		}
	}

	r, err := merge.OpenPgStoreReadOnly(ctx, roleDSN(t, super, readerRole), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	if a, err := merge.Active(ctx, r); err != nil || a.Seq != 9 {
		t.Fatalf("a read-only account: %+v %v", a, err)
	}
	if _, _, err := r.ActivatePolicy(ctx, candidate(policyHeader)); err == nil {
		t.Fatal("a read-only account activated a policy")
	}
	raw := rawConn(t, roleDSN(t, super, writerRole), string(o))
	for _, q := range []string{`UPDATE pqcaton_merge_policy_activations SET approver='eve'`, `DELETE FROM pqcaton_merge_policy_activations`,
		`UPDATE pqcaton_merge_policy_originals SET content=''`, `DELETE FROM pqcaton_merge_policy_originals`} {
		if _, err := raw.Exec(ctx, q); err == nil {
			t.Errorf("the writer role ran %s", q)
		}
	}
	x := openPg(t, roleDSN(t, super, writerRole), other)
	if _, err := merge.Active(ctx, x); !errors.Is(err, merge.ErrNoActivePolicy) {
		t.Fatalf("another organization: %v", err)
	}
	if _, err := x.PolicyOriginal(ctx, list[8].FileSHA256); !errors.Is(err, merge.ErrPreservedCorrupt) {
		t.Fatalf("the policy of another organization: %v", err)
	}
	var n int
	if err := rawConn(t, roleDSN(t, super, writerRole), string(other)).QueryRow(ctx,
		`SELECT (SELECT count(*) FROM pqcaton_merge_policy_activations) + (SELECT count(*) FROM pqcaton_merge_policy_originals)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d row(s) of other organizations are visible: %v", n, err)
	}

	if _, err := rawConn(t, os.Getenv("PQCOTA_TEST_DSN"), string(o)).Exec(ctx,
		`UPDATE pqcaton_merge_policy_originals SET content=$1 WHERE org=$2 AND file_sha256=$3`, []byte(policyHeader), string(o), list[8].FileSHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := merge.Active(ctx, w); !errors.Is(err, merge.ErrPreservedCorrupt) {
		t.Fatalf("an original that was changed: %v", err)
	}
}
