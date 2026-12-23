// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

func pinOf(policy string) merge.FinalizationInput {
	return merge.FinalizationInput{SessionID: "s-1", PayloadSHA256: "sha256:p1", PolicyDigest: policy, MergeVersion: "mv-1", Items: []merge.PinnedItem{
		{ID: "web-01/openssl/libssl", State: "UNDECLARED", Managed: "MANAGED", Basis: "b1", Evidence: []merge.PinnedEvidence{
			{Management: merge.PinManaged, SourceNodeID: "n1", FindingID: "f-1", Fingerprint: "fp-1", SnapshotDigest: "d1", Result: "r1", ProcessingKey: "pk", Observations: []int64{1, 2}},
			{Management: merge.PinUnknown, SourceNodeID: "n1", FindingID: "f-2", Fingerprint: "fp-2"},
			{Management: merge.PinExcluded, SourceNodeID: "n1", FindingID: "f-3", Fingerprint: "fp-3"}}},
		{ID: "web-01/openssl/<b>&", State: "UNOBSERVED", Managed: "NOT_EVALUATED", Basis: "b2"}}}
}

// IC-MG175 — **확정 고정은 확정한 때의 활성화 · 정책 두 지문 · 항목별 관리 여부와 근거를 남긴다(이슈 #15 결정 8).** 세션의 정책이 활성 정책이
// 아니면 아무것도 쓰지 않는다. 적용 지문이 같으면 활성화 번호와 원문은 그때의 것이다. 같은 고정을 다시 하면 쓰지 않고 처음 것을 돌려주며,
// 같은 키에 다른 내용은 거절한다. 그 뒤 정책을 바꿔도 처음 기록이 그대로다. 고정은 장부 순번을 올리지 않고 머지 버전도 바꾸지 않는다. 도중에
// 실패하면 남지 않고, 시점 재현 저장소는 쓰지 않는다. 메모리와 Postgres가 같다.
func TestPinFinalization(t *testing.T) {
	const rule = policyHeader + "exclude,openssl,libssl*,*,first\n"
	const noted = policyHeader + "exclude,openssl,libssl*,*,second\n"
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			s := k.open(t, uniqOrg("mg175"))
			if _, err := s.PinFinalization(ctx, pinOf("x")); !errors.Is(err, merge.ErrNoActivePolicy) {
				t.Fatalf("before the first activation: %v", err)
			}
			mustActivate(t, s, adopt(nil))
			first := mustActivate(t, s, candidate(rule))
			before := rows(t, s)
			if _, err := s.PinFinalization(ctx, pinOf("another")); !errors.Is(err, merge.ErrActivePolicyChanged) {
				t.Fatalf("another policy: %v", err)
			}
			for name, edit := range map[string]func(*merge.FinalizationInput){
				"no session":         func(in *merge.FinalizationInput) { in.SessionID = "" },
				"no payload":         func(in *merge.FinalizationInput) { in.PayloadSHA256 = "" },
				"an item, no basis":  func(in *merge.FinalizationInput) { in.Items[0].Basis = "" },
				"unknown management": func(in *merge.FinalizationInput) { in.Items[0].Evidence[0].Management = "perhaps" },
			} {
				in := pinOf(first.Digest)
				edit(&in)
				if _, err := s.PinFinalization(ctx, in); !errors.Is(err, merge.ErrInvalid) {
					t.Errorf("%s: %v", name, err)
				}
			}
			boom := errors.New("boom")
			merge.SetFailpoint(s, func(string) error { return boom })
			if _, err := s.PinFinalization(ctx, pinOf(first.Digest)); !errors.Is(err, boom) {
				t.Fatalf("a failure while recording: %v", err)
			}
			merge.SetFailpoint(s, nil)
			if l, err := s.Finalizations(ctx, "s-1"); err != nil || len(l) != 0 {
				t.Fatalf("something was left: %+v %v", l, err)
			}

			in := pinOf(first.Digest)
			f, err := s.PinFinalization(ctx, in)
			if err != nil || f.Activation != first.Seq || f.FileSHA256 != first.FileSHA256 || f.PinnedAt.IsZero() || !reflect.DeepEqual(f.FinalizationInput, in) {
				t.Fatalf("pinned %+v %v", f, err)
			}
			if again, err := s.PinFinalization(ctx, pinOf(first.Digest)); err != nil || !reflect.DeepEqual(again, f) {
				t.Fatalf("again: %+v %v", again, err)
			}
			other := pinOf(first.Digest)
			other.Items[0].Managed = "EXCLUDED_BY_POLICY"
			if _, err := s.PinFinalization(ctx, other); !errors.Is(err, merge.ErrPinConflict) {
				t.Fatalf("other content under the same key: %v", err)
			}
			in.Items[0].Evidence[0].Observations[0] = 99 // 부른 쪽이 넘긴 값을 고쳐도 기록은 그대로다

			second := mustActivate(t, s, candidate(noted))
			g, err := s.PinFinalization(ctx, pinOf(second.Digest))
			if err != nil || g.Activation != second.Seq || g.FileSHA256 != second.FileSHA256 || g.FileSHA256 == f.FileSHA256 {
				t.Fatalf("after a policy that differs in a note: %+v %v", g, err)
			}
			mustActivate(t, s, candidate(policyHeader))
			l, err := s.Finalizations(ctx, "s-1")
			if err != nil || len(l) != 2 || !reflect.DeepEqual(l[0].FinalizationInput, pinOf(first.Digest)) || l[0].Activation != first.Seq || !l[0].PinnedAt.Equal(f.PinnedAt) {
				t.Fatalf("the finalizations %+v %v", l, err)
			}
			if raw, err := s.PolicyOriginal(ctx, l[0].FileSHA256); err != nil || string(raw) != rule {
				t.Fatalf("the original of the first: %q %v", raw, err)
			}
			if x, err := merge.FinalizationOf(ctx, s, "s-1", "sha256:p1", second.Seq); err != nil || x == nil || x.Activation != second.Seq {
				t.Fatalf("by the receipt: %+v %v", x, err)
			}
			if x, err := merge.FinalizationOf(ctx, s, "s-1", "sha256:p1", 99); err != nil || x != nil {
				t.Fatalf("not on record: %+v %v", x, err)
			}
			if after := rows(t, s); !reflect.DeepEqual(after, before) {
				t.Fatalf("pinning changed the merge records:\n%+v\n%+v", before, after)
			}
		})
	}
}

// IC-MG176 — **활성 정책의 확인과 고정 기록의 커밋 사이에 활성화가 끼어들지 못한다(이슈 #15 결정 8).** 고정이 확인을 마치고 쓰기 직전에 멈춘
// 동안 다른 연결의 활성화는 기다린다. 고정은 확인한 활성화의 번호로 남고 활성화는 그 뒤에 된다. 거꾸로 활성화가 커밋하기 전이면 고정이
// 기다렸다가 새 정책을 보고 거절된다.
func TestPinAndActivationTakeTurnsOnPostgres(t *testing.T) {
	o := uniqOrg("mg176")
	a, b := openPg(t, superDSN(t), o), openPg(t, superDSN(t), o)
	first := mustActivate(t, a, adopt([]byte(policyHeader)))

	// hold — first가 failpoint에서 멈춘 동안 second가 끝나지 않는지 본 뒤 놓아 준다.
	hold := func(s merge.Store, stopped, waits func() error) (error, error) {
		t.Helper()
		reached, release := make(chan struct{}), make(chan struct{})
		merge.SetFailpoint(s, func(string) error { close(reached); <-release; return nil })
		defer merge.SetFailpoint(s, nil)
		one, two := make(chan error, 1), make(chan error, 1)
		go func() { one <- stopped() }()
		<-reached
		go func() { two <- waits() }()
		select {
		case err := <-two:
			t.Errorf("the other did not wait: %v", err)
			two <- err
		case <-time.After(300 * time.Millisecond):
		}
		close(release)
		return <-one, <-two
	}
	var f merge.Finalization
	pinErr, actErr := hold(a, func() (err error) { f, err = a.PinFinalization(context.Background(), pinOf(first.Digest)); return err },
		func() error {
			_, _, err := b.ActivatePolicy(context.Background(), candidate(policyHeader+"exclude,openssl,libssl*,*,\n"))
			return err
		})
	if pinErr != nil || actErr != nil || f.Activation != first.Seq {
		t.Fatalf("pinned %+v: %v, activation %v", f, pinErr, actErr)
	}
	now, err := merge.Active(ctx, a)
	if err != nil || now.Seq != first.Seq+1 {
		t.Fatalf("active %+v %v", now, err)
	}
	actErr, pinErr = hold(b, func() error {
		_, _, err := b.ActivatePolicy(context.Background(), candidate(policyHeader+"exclude,openssl,libcrypto*,*,\n"))
		return err
	},
		func() error { _, err := a.PinFinalization(context.Background(), pinOf(now.Digest)); return err })
	if actErr != nil || !errors.Is(pinErr, merge.ErrActivePolicyChanged) {
		t.Fatalf("activation %v, pin %v", actErr, pinErr)
	}
}
