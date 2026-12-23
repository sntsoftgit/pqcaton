// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge_test

import (
	"context"
	"strings"
	"testing"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
)

// withJCA — 스냅샷의 finding을 모두 JCA 축으로 바꾼 사본. summary는 v1이 덮지 않고 v2만 덮는 칸이다(pqcota#12의
// providers_summary): summary만 다른 두 사본은 v1이 같고 v2가 다르다.
func withJCA(s *history.Snapshot, summary string) *history.Snapshot {
	cp := *s
	cp.Findings = nil
	for _, f := range s.Findings {
		g := proto.Clone(f).(*discoveryv1.Finding)
		g.RuntimeAxes = &discoveryv1.Finding_Jca{Jca: &discoveryv1.JcaAxes{ProvidersSummary: summary}}
		cp.Findings = append(cp.Findings, g)
	}
	return &cp
}

// jcaLedger — 관측마다 다른 JCA 사본을 스냅샷으로 내는 원장. stored가 거짓인 관측은 저장된 v2가 없다(상류 v0.29.0 전에 쓴 행).
// legacy면 관측을 출처 없이 적재된 옛 관측처럼 낸다(관측 키가 비고 원천 결과가 없다).
type jcaLedger struct {
	upLedger
	summary map[int64]string
	stored  map[int64]bool
	real    map[string]string // 바꾼 스냅샷 id → 원래 id
	legacy  bool
}

func (l *jcaLedger) Observation(seq int64) (*history.Observation, error) {
	o, err := l.upLedger.Observation(seq)
	if o == nil || err != nil {
		return o, err
	}
	if s, ok := l.summary[seq]; ok {
		id := "jca:" + s
		l.real[id] = o.SnapshotID
		o.SnapshotID = id
	}
	if l.legacy {
		o.ObservationKey, o.Sources = "", 0
	}
	return o, nil
}

// Observations — 노드의 관측 목록도 바꾼 스냅샷 id로 낸다(머지 만들기 · 노드 흡수가 이 목록을 읽는다).
func (l *jcaLedger) Observations(node string) ([]history.Observation, error) {
	list, err := l.upLedger.Observations(node)
	for i := range list {
		if s, ok := l.summary[list[i].Seq]; ok {
			id := "jca:" + s
			l.real[id] = list[i].SnapshotID
			list[i].SnapshotID = id
		}
		if l.legacy {
			list[i].ObservationKey, list[i].Sources = "", 0
		}
	}
	return list, err
}

func (l *jcaLedger) snapshot(id string) (*history.Snapshot, bool, error) {
	real, ok := l.real[id]
	if !ok {
		s, err := l.upLedger.ByID(id)
		return s, false, err
	}
	s, err := l.upLedger.ByID(real)
	if s == nil || err != nil {
		return s, true, err
	}
	return withJCA(s, strings.TrimPrefix(id, "jca:")), true, nil
}

func (l *jcaLedger) ByID(id string) (*history.Snapshot, error) {
	s, _, err := l.snapshot(id)
	return s, err
}

func (l *jcaLedger) StoredFingerprints(id string) (string, string, bool, error) {
	s, faked, err := l.snapshot(id)
	if !faked || s == nil || err != nil {
		return l.upLedger.StoredFingerprints(id)
	}
	for seq, sum := range l.summary {
		if "jca:"+sum == id && !l.stored[seq] {
			return history.ContentHashV1(s), "", true, nil
		}
	}
	return history.ContentHashV1(s), history.ContentHashV2(s), true, nil
}

// jcaWorld — 같은 결과를 조건 X · Y · Z로 적재한 관측 셋을 JCA 칸만 다른 스냅샷(a · b · c)으로 읽는 원장. a · b는 저장된 v2가
// 있고 c는 없다. 셋의 v1은 같다.
func jcaWorld(t *testing.T, p pair, o org.ID, legacy bool) (*jcaLedger, merge.Store, []merge.Policy, []history.Observation) {
	t.Helper()
	up, st := p.ledger(t, o), p.store(t, o)
	x, y, z := policyFile(t, ruleSSL, ruleGnu), policyFile(t, ruleGnu, ruleSSL), policyFile(t, ruleSSL)
	a := opensslResult("web-01", 1700000100, "libcrypto")
	ingestUnder(t, up, "x", x, a)
	ingestUnder(t, up, "y", y, a)
	ingestUnder(t, up, "z", z, a)
	list, err := up.Observations("web-01")
	if err != nil || len(list) != 3 {
		t.Fatalf("observations %d %v", len(list), err)
	}
	led := &jcaLedger{upLedger: up, real: map[string]string{}, legacy: legacy,
		summary: map[int64]string{list[0].Seq: "a", list[1].Seq: "b", list[2].Seq: "c"},
		stored:  map[int64]bool{list[0].Seq: true, list[1].Seq: true}}
	return led, st, []merge.Policy{x, y, z}, list
}

// IC-MG123 — **흡수는 이력이 저장한 v2 지문을 보존하고, 복원은 그 값을 그대로 넘긴다(상류 v0.29.0 반영 결정 2).** v1이 같고
// v2가 다른 두 스냅샷(JCA 칸만 다르다)은 v2 칸에 따로 남아 복원 입력이 각자의 스냅샷을 싣는다. v1 칸에는 저장된 v2가 없던
// 스냅샷(상류 v0.29.0 전)만 남는다: v2가 있는 스냅샷을 v1 칸에 먼저 넣으면 v1이 같은 셋째 스냅샷이 그것을 읽는다. 셋째는 저장된 v2가
// 빈 값으로 남고 복원도 빈 값을 넘기며, 복원 입력은 셋째 자신의 내용을 싣는다. 다시 계산한 값을 지어 넣지 않는다.
func TestAbsorbKeepsStoredV2(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			led, st, pols, list := jcaWorld(t, p, uniqOrg("v2"), false)
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: pols}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			r := rows(t, st)
			if len(r.Observations) != 3 {
				t.Fatalf("preserved %+v", r.Observations)
			}
			by := map[int64]merge.PreservedObservation{}
			for _, po := range r.Observations {
				by[po.Seq] = po
			}
			pa, pb, pc := by[list[0].Seq], by[list[1].Seq], by[list[2].Seq]
			if pa.SnapshotDigest != pb.SnapshotDigest || pa.SnapshotDigest != pc.SnapshotDigest {
				t.Fatalf("v1 digests differ: %s %s %s", pa.SnapshotDigest, pb.SnapshotDigest, pc.SnapshotDigest)
			}
			if pa.SnapshotDigestV2 == "" || pb.SnapshotDigestV2 == "" || pa.SnapshotDigestV2 == pb.SnapshotDigestV2 || pc.SnapshotDigestV2 != "" {
				t.Fatalf("stored v2: %q %q %q", pa.SnapshotDigestV2, pb.SnapshotDigestV2, pc.SnapshotDigestV2)
			}
			if _, v1, v2, err := merge.PreservedSnapshotCounts(ctx, st); err != nil || v1 != 1 || v2 != 2 {
				t.Fatalf("originals: %d under v1, %d under v2 (%v); want only the one without a stored v2 under v1", v1, v2, err)
			}
			v2, err := st.PreservedSnapshotsV2(ctx, []string{pa.SnapshotDigestV2, pb.SnapshotDigestV2})
			if err != nil || len(v2) != 2 {
				t.Fatalf("v2 originals %d %v", len(v2), err)
			}
			for _, c := range []struct {
				po      merge.PreservedObservation
				summary string
			}{{pa, "a"}, {pb, "b"}, {pc, "c"}} {
				in, skip, err := merge.RestoreInputOf(ctx, st, c.po)
				if err != nil || skip != "" || in.Snapshot == nil {
					t.Fatalf("restore input of %d: %q %v", c.po.Seq, skip, err)
				}
				if in.ContentHashV1 != c.po.SnapshotDigest || in.ContentHashV2 != c.po.SnapshotDigestV2 {
					t.Fatalf("restore input of %d passes %s / %q", c.po.Seq, in.ContentHashV1, in.ContentHashV2)
				}
				if in.Snapshot.Findings[0].GetJca().GetProvidersSummary() != c.summary {
					t.Fatalf("restore input of %d carries another snapshot", c.po.Seq)
				}
			}
		})
	}
}

// IC-MG125 — **출처 없는 옛 관측의 근거는 저장된 v2가 있으면 v2로 식별한다(v0.41.0).** v1이 같고 v2가 다른 옛 관측 스냅샷 둘은
// 서로 다른 근거(`pqcaton-legacy-snapshot/v2`)가 되어 검출이 한 근거로 접히지 않는다. 저장된 v2가 없는 스냅샷은 지금까지처럼 v1
// 근거(`pqcaton-legacy-snapshot/v1`)다. 세 근거의 원문은 모두 「보존됨」이고, 머지는 세 근거를 모두 옛 관측으로 다룬다.
func TestLegacySourceUsesStoredV2(t *testing.T) {
	for _, p := range pairs() {
		t.Run(p.name, func(t *testing.T) {
			ctx := context.Background()
			led, st, pols, list := jcaWorld(t, p, uniqOrg("legacy-v2"), true)
			ab := &merge.Absorber{Store: st, Ledger: led, Policies: pols}
			if _, err := ab.AbsorbNode(ctx, "web-01"); err != nil {
				t.Fatal(err)
			}
			r := rows(t, st)
			by := map[int64]merge.PreservedObservation{}
			for _, po := range r.Observations {
				by[po.Seq] = po
			}
			want := map[int64]merge.SourceID{
				list[0].Seq: {HashRule: merge.LegacyHashRuleV2, Hash: by[list[0].Seq].SnapshotDigestV2},
				list[1].Seq: {HashRule: merge.LegacyHashRuleV2, Hash: by[list[1].Seq].SnapshotDigestV2},
				list[2].Seq: merge.LegacySource(by[list[2].Seq].SnapshotDigest),
			}
			got := map[int64]merge.SourceID{}
			for _, a := range r.AbsorbedSources {
				got[a.Seq] = a.Source
			}
			if len(got) != 3 || want[list[0].Seq] == want[list[1].Seq] {
				t.Fatalf("legacy sources %v", got)
			}
			for seq, w := range want {
				if got[seq] != w || w.Hash == "" {
					t.Fatalf("observation %d: source %v, want %v", seq, got[seq], w)
				}
			}
			bySource := map[merge.SourceID]int{}
			for _, d := range r.Detections {
				bySource[d.Source]++
			}
			for seq, w := range want {
				if bySource[w] == 0 {
					t.Fatalf("observation %d has no detections under %v", seq, w)
				}
			}
			v, err := merge.Build(ctx, st, led, []string{"web-01"}, merge.CurrentKeys(pols[0].Policy))
			if err != nil {
				t.Fatal(err)
			}
			if len(v.Unavailable) != 0 || len(v.Merged.Unprocessed) != 0 {
				t.Fatalf("unavailable %v, unprocessed %v", v.Unavailable, v.Merged.Unprocessed)
			}
		})
	}
}

// IC-MG124 — **내용으로 스냅샷을 찾을 때는 v2로 고른다.** JCA 칸만 다른 두 finding은 판정 지문이 다르고, 두 스냅샷은 v1이 같고
// v2가 다르다. 저장된 v2가 있으면 그것으로 찾고, 없으면(상류 v0.29.0 전) v1 후보의 내용으로 v2를 계산해 정확히 하나를 고른다. 같은
// 내용이 둘이면 고르지 않는다. v2를 모르면 v1로만 찾는다. 최신 여부도 v2까지 같아야 「같은 내용」이다.
func TestFindByContentUsesV2(t *testing.T) {
	base := &history.Snapshot{ID: "s0", NodeID: "web-01", RulesetVersion: "r",
		Findings: []*discoveryv1.Finding{{Id: "f1"}}}
	sa, sb := withJCA(base, "a"), withJCA(base, "b")
	sa.ID, sb.ID = "sa", "sb"
	if reconcile.Fingerprint(sa.Findings[0]) == reconcile.Fingerprint(sb.Findings[0]) {
		t.Fatal("the judgement fingerprint misses the JCA fields")
	}
	v1, va, vb := history.ContentHashV1(sa), history.ContentHashV2(sa), history.ContentHashV2(sb)
	if v1 != history.ContentHashV1(sb) || va == vb {
		t.Fatal("the fixture is not v1-equal and v2-different")
	}
	stored := fakeLookup{snaps: []*history.Snapshot{sa, sb}, v2: map[string]string{"sa": va, "sb": vb}}
	old := fakeLookup{snaps: []*history.Snapshot{sa, sb}}
	for _, c := range []struct {
		name string
		l    fakeLookup
		v2   string
		want string
	}{
		{"stored v2", stored, vb, "sb"},
		{"no stored v2", old, vb, "sb"},
		{"no v2", stored, "", "sa"},
		{"twice the same content", fakeLookup{snaps: []*history.Snapshot{sa, sb, withJCA(base, "b")}}, vb, ""},
	} {
		got, err := merge.FindByContent(c.l, "web-01", "r", v1, c.v2)
		if err != nil || got == nil && c.want != "" || got != nil && got.ID != c.want {
			t.Errorf("%s: got %v %v, want %q", c.name, got, err, c.want)
		}
	}
	if merge.SameContent(sa, v1, vb) || !merge.SameContent(sb, v1, vb) || !merge.SameContent(sa, v1, "") {
		t.Error("SameContent does not compare v2")
	}
}

// fakeLookup — 노드 · 규칙 판 하나의 스냅샷들. v2는 저장된 v2 지문이다(없으면 v2 조회가 찾지 못한다).
type fakeLookup struct {
	snaps []*history.Snapshot
	v2    map[string]string
}

func (f fakeLookup) ByContentHashV1(_, _, d string) (*history.Snapshot, error) {
	for _, s := range f.snaps {
		if history.ContentHashV1(s) == d {
			return s, nil
		}
	}
	return nil, nil
}

func (f fakeLookup) ByContentHashV2(_, _, d string) (*history.Snapshot, error) {
	for _, s := range f.snaps {
		if f.v2[s.ID] == d {
			return s, nil
		}
	}
	return nil, nil
}

func (f fakeLookup) SnapshotsByContentHashV1(_, _, d string) ([]*history.Snapshot, error) {
	var out []*history.Snapshot
	for _, s := range f.snaps {
		if history.ContentHashV1(s) == d {
			out = append(out, s)
		}
	}
	return out, nil
}
