// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
)

// IC-PR23 — **상류 생성기의 실제 출력을 판마다 읽는다.** testdata/generator의 파일 하나가 그 판의 pqcota-provision이 같은 계획들에서 낸 적용 ·
// 되돌리기 플레이북이다. 생성기가 판을 올리며 바꾼 것은 기본 JCA 조각과 경고뿐이므로 두 판의 판정이 같아야 한다. 생성기가 종료 3으로 알리는
// 조각도 플레이북은 나오므로, L3에서는 여기서 막아야 한다.
//
// 재는 것은 플레이북의 해석과 판정, 등록 조각의 검사, 되돌리기의 해석이다. **자료에 생성기의 종료 상태와 경고는 없다.** 생성기가 종료 3을 내는지는
// 상류의 몫이고, 여기서 다시 판정하지 않는다.
func TestGeneratorOutputIsReadTheSameWay(t *testing.T) {
	type want struct {
		review string // ReviewJCA의 까닭. 비면 통과다
		nodes  int    // 사람에게 보일 L3 JCA 노드
		frags  int    // 그 노드의 조각
		open   string // 확인을 마친 뒤에도 지원하지 않는 까닭
		level  provisioningv1.DeployAutomationLevel
	}
	cases := map[string]want{
		"bc":               {nodes: 1, frags: 1},
		"bc-fja":           {nodes: 1, frags: 1},
		"level-unset":      {nodes: 1, frags: 1, level: lvl3},
		"l1-beside":        {nodes: 1, frags: 1},
		"two-fragments":    {nodes: 1, frags: 2},
		"placeholder":      {review: jcareg.ProblemPlaceholder, open: WhyJCA + " " + WhyFragment},
		"no-registration":  {review: jcareg.ProblemNoRegistration, open: WhyJCA},
		"empty-slot":       {review: jcareg.ProblemNoClass, open: WhyJCA + " " + WhyFragment},
		"default-fragment": {review: jcareg.ProblemEmpty, open: WhyJCA},
		"default-beside":   {review: jcareg.ProblemMixedDefault, open: WhyJCA},
		// L3의 JCA 주입이 없으면 사람에게 확인받을 것도 없다.
		"l2-defaults":       {},
		"config-only":       {},
		"openssl-match":     {},
		"openssl-other":     {},
		"openssl-commented": {},
		"openssl-none":      {},
	}
	for _, version := range []string{"v0.29.0", "v0.30.0"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "generator", version+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]struct {
			Plan            json.RawMessage
			Apply, Rollback string
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(cases) {
			t.Errorf("%s: %d cases, want %d", version, len(got), len(cases))
		}
		for name, w := range cases {
			c := got[name]
			plan := &provisioningv1.FinalizedPlan{}
			if err := protojson.Unmarshal(c.Plan, plan); err != nil {
				t.Fatalf("%s %s: %v", version, name, err)
			}
			if w.level == unset {
				w.level = lvl2
			}
			apply, rollback := ParsePlaybook([]byte(c.Apply)), ParseRollback([]byte(c.Rollback))
			if apply.Malformed || rollback.Malformed || len(apply.Plays) != 1 || len(rollback.Plays) != 1 {
				t.Errorf("%s %s: not read: %+v %+v", version, name, apply, rollback)
				continue
			}
			check := &JCACheck{Playbook: []byte(c.Apply), Plan: plan, Level: w.level}
			r, err := ReviewJCA([]byte(c.Apply), plan, w.level)
			if jcaReason(err) != w.review || (err == nil) != (w.review == "") {
				t.Errorf("%s %s: review %v, want %q", version, name, err, w.review)
			}
			if err == nil {
				check.Confirmed = r.Digest
				if len(r.Nodes) != w.nodes || w.nodes == 1 && len(r.Nodes[0].Fragments) != w.frags {
					t.Errorf("%s %s: nodes %+v", version, name, r.Nodes)
				}
			}
			if got := whys(apply.UnsupportedWith(check, WhyL3, WhyProvider)); got != w.open {
				t.Errorf("%s %s: unsupported %q, want %q", version, name, got, w.open)
			}
			if got := whys(rollback.UnsupportedFor(WhyL3)); got != "" {
				t.Errorf("%s %s: rollback unsupported %q", version, name, got)
			}
		}
	}
}
