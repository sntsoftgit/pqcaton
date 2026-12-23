// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"testing"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// IC-MG102 — **반영 시각은 저장소가 처음 쓴 시각이고, 다시 흡수해도 바뀌지 않는다(이슈 #10).** 흡수하는 쪽이 넣은 시각은 쓰지
// 않는다. 재현하지 못한 채 흡수한 관측을 맞는 정책으로 다시 불러도 처음 시각 그대로다.
func TestAbsorbedAtIsTheFirstWrite(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg102")
			w := newWorld(t, o)
			s := k.open(t, o)
			from := time.Now().Add(-time.Minute)
			mustAbsorb(t, w.absorber(s), w.seqP) // 정책 없이: 재현 실패
			mustAbsorb(t, w.absorber(s, w.polB), w.seqQ)
			first := map[int64]time.Time{}
			for _, a := range rows(t, s).Absorptions {
				if a.AbsorbedAt.IsZero() || a.AbsorbedAt.Before(from) || a.AbsorbedAt.After(time.Now().Add(time.Minute)) {
					t.Fatalf("observation %d: absorbed at %v", a.Seq, a.AbsorbedAt)
				}
				first[a.Seq] = a.AbsorbedAt
			}
			if len(first) != 2 {
				t.Fatalf("absorptions: %v", first)
			}
			time.Sleep(10 * time.Millisecond)
			mustAbsorb(t, w.absorber(s, w.polB), w.seqP) // 맞는 정책으로 다시: 다시 처리하지 않는다
			mustAbsorb(t, w.absorber(s, w.polB), w.seqQ)
			for _, a := range rows(t, s).Absorptions {
				if !a.AbsorbedAt.Equal(first[a.Seq]) {
					t.Errorf("observation %d: absorbed at moved from %v to %v", a.Seq, first[a.Seq], a.AbsorbedAt)
				}
			}
		})
	}
}

// IC-MG103 — **머지 한 벌은 흡수 기록 수 · 재현한 수 · 마지막 반영 시각을 준다(이슈 #10).** 처리하지 못한 관측도 기록 수에 든다.
// 대상 노드 밖의 기록은 세지 않는다. 흡수 기록이 없으면 0과 영 시각이다.
func TestViewAbsorbed(t *testing.T) {
	for _, k := range storeKinds() {
		t.Run(k.name, func(t *testing.T) {
			o := uniqOrg("mg103")
			w := newWorld(t, o)
			s := k.open(t, o)
			keys := merge.CurrentKeys(w.polB.Policy)
			v, err := merge.Build(ctx, s, w.led, []string{"web-01"}, keys)
			if err != nil {
				t.Fatal(err)
			}
			if n, re, last := v.Absorbed(); n != 0 || re != 0 || !last.IsZero() {
				t.Fatalf("empty merge: %d %d %v", n, re, last)
			}
			mustAbsorb(t, w.absorber(s), w.seqP)
			mustAbsorb(t, w.absorber(s, w.polB), w.seqQ)
			var latest time.Time
			for _, a := range rows(t, s).Absorptions {
				if a.AbsorbedAt.After(latest) {
					latest = a.AbsorbedAt
				}
			}
			v, err = merge.Build(ctx, s, w.led, []string{"web-01"}, keys)
			if err != nil {
				t.Fatal(err)
			}
			if n, re, last := v.Absorbed(); n != 2 || re != 2 || !last.Equal(latest) {
				t.Fatalf("Absorbed() = %d, %d, %v; want 2, 2, %v", n, re, last, latest)
			}
			other, err := merge.Build(ctx, s, w.led, []string{"db-01"}, keys)
			if err != nil {
				t.Fatal(err)
			}
			if n, _, _ := other.Absorbed(); n != 0 {
				t.Errorf("another node's merge counted %d absorptions", n)
			}
		})
	}
}
