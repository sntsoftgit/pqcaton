// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

// JCA provider 주입이 든 L3 플레이북의 대조(이슈 #19). 플레이북만 보고는 조각이 계획의 클래스를 등록하는지, 놓는 것이 계획과 같은지 알 수
// 없다. 그래서 확정한 계획과 함께 보고, 사람이 확인한 내용을 해시로 묶는다.

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"
	"google.golang.org/protobuf/proto"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
)

// 상류 생성기가 JCA에 쓰는 경로(pqcota-provisioning의 StageDir · JCAConfigPath · SplitConfigPath)과 모듈의 파일 이름(ModuleFile). 다르면 대조가 거절한다.
const (
	jcaModuleDir   = "/opt/pqcota"
	jcaConfigStem  = "/etc/pqcota/java.security"
	jcaConfigExt   = ".pqcota"
	jcaModuleExt   = ".jar"
	jcaConfirmForm = "pqcaton-jca-run/v1"
)

// BindJCA — [Binding]에 넣는 JCA 확인의 이름. 값은 [JCAReview.Digest]다. 조각이나 계획이 바뀌면 적용 권한도 무효가 된다. JAR의 내용은 여기
// 들지 않으므로, 검증한 모듈마다의 해시도 지금처럼 함께 넣는다.
const BindJCA = "jca-confirmation"

// ErrJCA — L3의 JCA provider 주입을 돌리지 않는다: 계획이 없거나, 플레이북이 계획과 다르거나, 조각이 provider를 바르게 등록하지 않는다.
var ErrJCA = errors.New("L3 JCA provider injection")

// JCAError — Reason은 jcareg.Problem*이나 아래의 값이다.
type JCAError struct{ Reason, Node, Detail string }

const (
	JCANoPlan      = "no-plan"        // 계획을 받지 못했다
	JCAMalformed   = "malformed"      // 플레이북이 이 판이 아는 꼴이 아니다
	JCANodes       = "nodes-differ"   // JCA 조치가 있는 노드가 플레이북과 계획에서 다르다
	JCAFragments   = "fragments"      // 놓는 조각이 계획과 다르다
	JCAModules     = "modules-differ" // 놓는 provider 모듈이 계획과 다르다
	JCAUnconfirmed = "unconfirmed"    // 확인이 없거나 지금 계획 · 플레이북의 것이 아니다
)

func (e *JCAError) Error() string {
	why := map[string]string{
		JCANoPlan:      "the finalized plan is needed to check it",
		JCAMalformed:   "the playbook is not in a form this version reads",
		JCANodes:       "the nodes with JCA actions differ between the plan and the playbook",
		JCAFragments:   "the java.security fragments the playbook places are not the ones of the plan",
		JCAModules:     "the provider modules the playbook places are not the ones of the plan",
		JCAUnconfirmed: "it has not been confirmed for this plan and playbook",
	}[e.Reason]
	if why == "" {
		why = e.Reason
	}
	s := fmt.Sprintf("%v: %s", ErrJCA, why)
	if e.Node != "" {
		s += " (node " + e.Node + ")"
	}
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

func (e *JCAError) Unwrap() error { return ErrJCA }

// JCACheck — 실행을 확인한 근거. 부르는 쪽은 [ReviewJCA]가 돌려준 것을 사람에게 보이고, 확인받은 [JCAReview.Digest]를 Confirmed에 둔다.
// 판정할 때 여기 든 계획과 플레이북으로 다시 만들어 견준다. **참 · 거짓으로 받지 않는다**: 확인한 뒤 파일이 바뀌면 드러나야 한다.
type JCACheck struct {
	Playbook []byte
	Plan     *provisioningv1.FinalizedPlan
	// Level — 플레이북을 생성할 때 준 기본 수준. 수준이 없는 조치가 이 수준으로 생성된다.
	Level     provisioningv1.DeployAutomationLevel
	Confirmed string
}

// JCAReview — 사람이 확인할 것.
type JCAReview struct {
	Digest string
	Nodes  []JCANode
}

// JCANode — L3의 JCA provider 주입이 있는 노드 하나.
type JCANode struct {
	Node      string
	Fragments []JCAFragment
	Modules   []string // 노드에 놓이는 JAR의 경로
}

// JCAFragment — 놓이는 조각 하나와 그 등록 줄. Gaps는 번호 사이에서 빠진 번호다(jcareg.Fragment.Gaps).
type JCAFragment struct {
	Dest, Text string
	Lines      []jcareg.Line
	Gaps       []int
}

// ReviewJCA — 플레이북이 놓는 JCA 조각과 모듈을 계획과 견준다. 노드마다 **정확히 같아야 한다**: 더 있어도 덜 있어도 거절한다. 같으면
// 사람에게 보일 것과 그 확인이 묶일 해시를 돌려준다. L3의 JCA 주입이 하나도 없으면 Nodes가 비고, 해시는 그때도 낸다(같은 노드의 다른
// 조치가 L3일 때 플레이북만으로는 이 사실을 알 수 없다).
func ReviewJCA(playbook []byte, plan *provisioningv1.FinalizedPlan, level provisioningv1.DeployAutomationLevel) (*JCAReview, error) {
	if plan == nil {
		return nil, &JCAError{Reason: JCANoPlan}
	}
	pb := ParsePlaybook(playbook)
	if pb.Malformed {
		return nil, &JCAError{Reason: JCAMalformed}
	}
	if a, pr := jcareg.CheckPlan(plan, level); pr != nil {
		return nil, &JCAError{Reason: pr.Code, Node: a.GetTargetNodeId(), Detail: pr.Error()}
	}
	byNode := map[string][]*provisioningv1.RemediationAction{}
	l3 := map[string]bool{}
	for _, a := range plan.GetActions() {
		if jcareg.IsJCA(a) && (jcareg.Injects(a) || jcareg.Places(a, level)) {
			byNode[a.GetTargetNodeId()] = append(byNode[a.GetTargetNodeId()], a)
		}
		l3[a.GetTargetNodeId()] = l3[a.GetTargetNodeId()] || jcareg.Activates(a, level)
	}
	out := &JCAReview{}
	seen := map[string]bool{}
	for _, p := range pb.Plays {
		if seen[p.Node] {
			return nil, &JCAError{Reason: JCANodes, Node: p.Node, Detail: "two plays target it"}
		}
		seen[p.Node] = true
		frags, modules, err := pb.jcaFiles(p)
		if err != nil {
			return nil, err
		}
		as := byNode[p.Node]
		if want := wantModules(as); !slices.Equal(modules, want) {
			return nil, &JCAError{Reason: JCAModules, Node: p.Node, Detail: "plan " + describe(want) + ", playbook " + describe(modules)}
		}
		want, known := wantFragments(as, level)
		if !known {
			// 생성기의 기본 조각이 있다. L3 주입이 있는 노드면 CheckPlan이 이미 막았다. 없는 노드는 자리만 견준다.
			if len(frags) == 0 {
				return nil, &JCAError{Reason: JCAFragments, Node: p.Node, Detail: "the playbook places none"}
			}
			continue
		}
		if !slices.Equal(frags, want) {
			return nil, &JCAError{Reason: JCAFragments, Node: p.Node, Detail: "expected at " + dests(want) + ", placed at " + dests(frags)}
		}
		if !l3[p.Node] {
			continue
		}
		n := JCANode{Node: p.Node}
		for _, m := range modules {
			n.Modules = append(n.Modules, m.Dest)
		}
		for _, f := range frags {
			r := jcareg.Read(f.text)
			n.Fragments = append(n.Fragments, JCAFragment{Dest: f.dest, Text: f.text, Lines: r.Lines, Gaps: r.Gaps()})
		}
		out.Nodes = append(out.Nodes, n)
	}
	for _, a := range plan.GetActions() {
		if n := a.GetTargetNodeId(); len(byNode[n]) > 0 && !seen[n] {
			return nil, &JCAError{Reason: JCANodes, Node: n, Detail: "the playbook does not target it"}
		}
	}
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(plan)
	if err != nil {
		return nil, err
	}
	// 부분마다의 해시를 이어 묶는다. 길이가 고정돼 경계가 모호하지 않다.
	out.Digest = jcaConfirmForm + ":" + Hash([]byte(jcaConfirmForm+"\n"+level.String()+"\n"+Hash(raw)+"\n"+Hash(playbook)))
	return out, nil
}

// verify — 확인이 지금도 맞는가. plays는 돌리거나 판정하려는 것이고, 확인받은 플레이북에서 읽은 것이어야 한다.
func (c *JCACheck) verify(plays []Play) error {
	if c == nil {
		return &JCAError{Reason: JCANoPlan}
	}
	r, err := ReviewJCA(c.Playbook, c.Plan, c.Level)
	if err != nil {
		return err
	}
	if c.Confirmed == "" || c.Confirmed != r.Digest || !samePlays(ParsePlaybook(c.Playbook).Plays, plays) {
		return &JCAError{Reason: JCAUnconfirmed}
	}
	return nil
}

// samePlays — 같은 플레이북에서 읽은 같은 play들인가. 명령과 조각의 원문은 저장했다 읽은 plays에 없으므로 원문 전체의 해시(Source)로 견준다.
// 해시가 비었으면 어느 플레이북의 것인지 모르므로 같다고 하지 않는다.
func samePlays(a, b []Play) bool {
	return slices.EqualFunc(a, b, func(x, y Play) bool {
		return x.Source != "" && x.Source == y.Source && x.Node == y.Node && slices.EqualFunc(x.Tasks, y.Tasks, func(s, t Task) bool {
			return s.Name == t.Name && s.Module == t.Module && s.Why == t.Why && s.Kind == t.Kind && s.Provider == t.Provider
		})
	})
}

type fragmentAt struct{ dest, text string }

func dests(fs []fragmentAt) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.dest)
	}
	return fmt.Sprint(out)
}

func byDest(a, b fragmentAt) int { return strings.Compare(a.dest+"\x00"+a.text, b.dest+"\x00"+b.text) }

// jcaFiles — 이 play가 놓는 JCA 조각과 모듈(정렬).
func (pb Playbook) jcaFiles(p Play) (frags []fragmentAt, modules []Provider, err error) {
	for j, t := range p.Tasks {
		if t.fragment != nil && strings.HasPrefix(t.fragment.dest, jcaConfigStem) {
			if t.extra {
				return nil, nil, &JCAError{Reason: JCAFragments, Node: p.Node, Detail: "unexpected arguments in " + t.Name}
			}
			frags = append(frags, *t.fragment)
		}
		if t.Kind != KindProviderPlace {
			continue
		}
		i := slices.IndexFunc(pb.Providers, func(v Provider) bool { return v.ID == t.Provider })
		if i < 0 || t.Why == WhyProviderVar || t.Why == WhyRewritten {
			return nil, nil, &JCAError{Reason: JCAModules, Node: p.Node, Detail: t.Name}
		}
		v := pb.Providers[i]
		if !isJAR(v) {
			continue
		}
		if t.extra || !checked(p.Tasks[j+1:], v) {
			return nil, nil, &JCAError{Reason: JCAModules, Node: p.Node, Detail: v.Dest + " is not placed and then checked by its hash as the generator writes it"}
		}
		modules = append(modules, v)
	}
	slices.SortFunc(frags, byDest)
	slices.SortFunc(modules, byModule)
	return frags, modules, nil
}

func isJAR(p Provider) bool {
	return strings.HasSuffix(p.File, jcaModuleExt) || strings.HasSuffix(p.Dest, jcaModuleExt)
}

// checked — 놓은 모듈의 해시를 바로 다음 두 작업(stat · assert)이 확인하는가. 견주는 변수도, stat이 읽은 결과를 담는
// 변수도 그 모듈의 것이어야 한다. 다르면 다른 파일의 해시를 견줄 수 있다.
func checked(next []Task, v Provider) bool {
	stat := "pqcota_stat_" + v.ID
	return len(next) >= 2 && !next[0].extra && !next[1].extra && next[0].register == stat && next[1].register == "" &&
		next[0].Kind == KindProviderCheck && next[0].Provider == v.ID && next[0].Module == "ansible.builtin.stat" && next[0].check == v.Dest &&
		next[1].Kind == KindProviderCheck && next[1].Provider == v.ID && next[1].Module == "ansible.builtin.assert" &&
		next[1].check == fmt.Sprintf("%s.stat.checksum == (%s | default(pqcota_module_sha256))", stat, v.SHA256Var)
}

func byModule(a, b Provider) int {
	return strings.Compare(a.Dest+"\x00"+a.File+"\x00"+a.ID, b.Dest+"\x00"+b.File+"\x00"+b.ID)
}

func describe(ms []Provider) string {
	out := []string{}
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%s -> %s (%s, %s)", m.File, m.Dest, m.SourceVar, m.SHA256Var))
	}
	return "[" + strings.Join(out, "; ") + "]"
}

// moduleFor — 생성기의 명명 규칙(ModuleFile · ModulePath · varSuffix)대로 만든, 이 이름의 JCA 모듈. 변수 이름에서는 영숫자가 아닌 글자가 모두
// 밑줄이 된다.
func moduleFor(name string) Provider {
	id := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, name)
	return newProvider(id, name+jcaModuleExt, path.Join(jcaModuleDir, name+jcaModuleExt))
}

// wantModules — 생성기는 주입 조치마다 놓는 작업을 하나씩 낸다. 같은 모듈을 쓰는 조치가 둘이면 작업도 둘이다.
func wantModules(as []*provisioningv1.RemediationAction) []Provider {
	var out []Provider
	for _, a := range as {
		if !jcareg.Injects(a) {
			continue
		}
		name := a.GetProviderChoice()
		if name == "" {
			name = "provider"
		}
		out = append(out, moduleFor(name))
	}
	slices.SortFunc(out, byModule)
	return out
}

// wantFragments — 생성기(ConfigDests)가 놓을 조각. **나누는 기준은 계획에 적힌 원문 그대로이고**, 견주는 내용은 끝 줄바꿈을 뗀 것이다. 생성기의
// 기본 조각을 쓰는 조치가 있으면 내용을 알 수 없어 known이 거짓이다.
func wantFragments(as []*provisioningv1.RemediationAction, level provisioningv1.DeployAutomationLevel) (out []fragmentAt, known bool) {
	first := map[string]string{} // 조각 → 그 조각을 처음 쓴 조치의 id
	var order []string
	for _, a := range as {
		if !jcareg.Places(a, level) {
			continue
		}
		c := a.GetConfigArtifact()
		if c == "" {
			return nil, false
		}
		if _, ok := first[c]; !ok {
			first[c] = a.GetId()
			order = append(order, c)
		}
	}
	for _, c := range order {
		dest := jcaConfigStem + jcaConfigExt
		if len(order) > 1 {
			dest = jcaConfigStem + "." + first[c] + jcaConfigExt
		}
		out = append(out, fragmentAt{dest: dest, text: jcareg.Trim(c)})
	}
	slices.SortFunc(out, byDest)
	return out, true
}

// markJCA — L3 명령과 JAR이 함께 있는 play. 이 판은 그 JCA 주입이 L3인지를 플레이북만으로 가릴 수 없으므로 계획과 확인을 요구한다(WhyJCA).
// 등록 줄이 깨진 조각은 확인으로도 풀리지 않는다(WhyFragment). 확인이 원문에 묶이고 앞 판이 저장한 것과
// 구별되도록, L3 명령과 provider 모듈이 함께 있는 노드가 있으면 원문의 해시를 play마다 적는다.
func (pb *Playbook) markJCA(source []byte) {
	for i := range pb.Plays {
		tasks := pb.Plays[i].Tasks
		if !slices.ContainsFunc(tasks, func(t Task) bool { return t.Kind == KindCommand }) {
			continue
		}
		jar := false
		for j := range tasks {
			t := &tasks[j]
			k := slices.IndexFunc(pb.Providers, func(v Provider) bool { return v.ID == t.Provider })
			if t.Kind == KindProviderPlace && k >= 0 && isJAR(pb.Providers[k]) {
				jar = true
				if t.Why == WhyProvider {
					t.Why = WhyJCA
				}
			}
		}
		for j := range tasks {
			t := &tasks[j]
			if !jar || t.fragment == nil || !strings.HasPrefix(t.fragment.dest, jcaConfigStem) {
				continue
			}
			// 등록 줄이 없는 조각은 provider를 등록하지 않는 설정 조치의 것일 수 있다. 계획과 견줄 때 가린다.
			if pr := jcareg.Read(t.fragment.text).Problem; pr != nil && pr.Code != jcareg.ProblemNoRegistration && pr.Code != jcareg.ProblemEmpty {
				t.Why = WhyFragment
			}
		}
	}
	if slices.ContainsFunc(pb.Plays, func(p Play) bool { return p.has(KindCommand) && p.has(KindProviderPlace) }) {
		h := Hash(source)
		for i := range pb.Plays {
			pb.Plays[i].Source = h
		}
	}
}
