// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package review

// L3의 JCA provider 주입(이슈 #19). 생성기의 기본 조각은 언제나 2번 자리를 차지해, 그 자리에 있던 provider가 목록에서 사라진다. 그래서
// L3에는 사람이 적은 조각을 요구하고, 그 번호를 노드의 java.security와 견주었다는 확인을 받는다. 도구는 조각을 지어내지 않고, 밀려나는
// provider는 관측한 목록으로 추정만 한다.

import (
	"errors"
	"fmt"
	"strings"

	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/jcareg"
)

const (
	kindInject = "REMEDIATION_KIND_PROVIDER_INJECT"
	kindConfig = "REMEDIATION_KIND_CONFIG_ONLY"
)

// JCAPlacement — JCA provider 주입 항목 하나의 등록 자리. 화면이 확인을 받기 전에 이것을 보인다.
type JCAPlacement struct {
	// Class — 등록할 클래스. ClassFilled면 사람이 적지 않아 도구가 이름에서 채운 것이고, AssumesBC180이면 그 클래스가 BouncyCastle
	// 1.80 이상을 전제한다.
	Class        string
	ClassFilled  bool
	AssumesBC180 bool
	// Slots — 조각의 등록 줄과, 그 자리에서 밀려날 것으로 추정하는 provider. ListSeen이 거짓이면 관측한 목록이 없어 추정하지 않았다.
	Slots    []jcareg.Slot
	ListSeen bool
	// Gaps — 조각의 번호 사이에서 빠진 번호. 노드의 원본에도 없으면 그 뒤의 provider는 등록되지 않는다.
	Gaps []int
	// Problem — 조각의 문제. L3면 확정을 막는다.
	Problem *jcareg.Problem
	// Key — 이 조각과 이 관측 목록에 대한 확인의 값. 사람이 견주었으면 [Item.JCAPlaceConfirmed]에 적는다.
	Key string
}

// JCAPlacementOf — JCA provider 주입 항목이면 그 등록 자리. 아니면 false다.
func JCAPlacementOf(it Item) (JCAPlacement, bool) {
	if it.Runtime != "jca" || it.Kind != kindInject {
		return JCAPlacement{}, false
	}
	choice, jvms := decision.RouteProvider(it.Runtime, it.FIPS), observedJVMs(it)
	p := JCAPlacement{Class: providerClassOf(it, true), ClassFilled: strings.TrimSpace(it.ProviderClass) == "",
		AssumesBC180: jcareg.AssumesBC180(choice, strings.TrimSpace(it.ProviderClass)), Key: jcareg.PlaceKey(it.Config, jvms)}
	f := jcareg.Read(it.Config)
	p.Gaps, p.Problem = f.Gaps(), jcareg.Check(it.Config, p.Class)
	p.Slots, p.ListSeen = jcareg.Slots(f.Lines, jvms)
	return p, true
}

func observedJVMs(it Item) []jcareg.JVM {
	var out []jcareg.JVM
	for _, s := range it.Sources {
		out = append(out, s.JVMs...)
	}
	return out
}

// providerClassOf — 계약의 provider_class. 사람이 적은 것이 먼저다. fill이면 비었을 때 이름에서 아는 클래스를 채운다.
func providerClassOf(it Item, fill bool) string {
	if it.Runtime != "jca" || it.Kind != kindInject {
		return ""
	}
	if c := strings.TrimSpace(it.ProviderClass); c != "" || !fill {
		return c
	}
	return jcareg.KnownClass(decision.RouteProvider(it.Runtime, it.FIPS))
}

// RequireJCAPlace — L3의 JCA provider 주입에 조각과 자리의 확인을 요구한다. 다른 항목이면 nil이다.
//
// **지문을 만드는 길에서는 부르지 않는다**([PayloadSHA256]). 앞 판에서 확정한 세션의 지문이 나오지 않으면 영수증과 견줄 수 없다.
func RequireJCAPlace(it Item) error {
	p, ok := JCAPlacementOf(it)
	if !ok || strings.ToUpper(it.Level) != "L3" {
		return nil
	}
	if p.Problem != nil {
		return planErr(decision.PlanJCA+p.Problem.Code, fmt.Errorf("item %s is an L3 JCA provider injection: %w", it.ID, p.Problem))
	}
	if it.JCAPlaceConfirmed != p.Key {
		return planErr(decision.PlanJCAPlaceUnconfirmed, fmt.Errorf("item %s is an L3 JCA provider injection — compare these lines with the "+
			"node's java.security and confirm them: %s. A line replaces whatever the file has under that number, and a confirmation made for "+
			"another fragment or provider list does not count (jca_place_confirmed for this one: %q)", it.ID, p.describe(), p.Key))
	}
	return nil
}

// describe — 등록 줄과 추정을 한 줄로. 명령이 읽는 영어다.
func (p JCAPlacement) describe() string {
	var parts []string
	for _, s := range p.Slots {
		t := s.Line.Text
		var who []string
		for _, o := range s.Occupants {
			from := "from the config files"
			if o.Live {
				from = "from a running JVM"
			}
			who = append(who, fmt.Sprintf("%s (%s, java.home %s)", o.Provider.Name, from, o.JavaHome))
		}
		if len(who) > 0 {
			t += " [number " + fmt.Sprint(s.Line.Num) + " in the observed list, an estimate: " + strings.Join(who, "; ") + "]"
		}
		parts = append(parts, t)
	}
	if !p.ListSeen {
		parts = append(parts, "no provider list was observed, so nothing is estimated")
	}
	if len(p.Gaps) > 0 {
		parts = append(parts, fmt.Sprintf("the fragment skips %v: if the node's file has no such number either, the JDK stops there", p.Gaps))
	}
	return strings.Join(parts, "; ")
}

// jcaNotes — 막지 않고 알릴 것. L3 아래에서는 조각의 문제도 여기로 온다.
func jcaNotes(it Item) []string {
	if n := jcaConfigNote(it); n != "" {
		return []string{n}
	}
	p, ok := JCAPlacementOf(it)
	if !ok {
		return nil
	}
	var out []string
	if p.AssumesBC180 {
		out = append(out, fmt.Sprintf("item %s: provider_class was filled in as %s, which assumes BouncyCastle 1.80 or newer; "+
			"set provider_class if the JAR is older", it.ID, p.Class))
	}
	if strings.ToUpper(it.Level) == "L3" {
		return out
	}
	if p.Problem != nil {
		return append(out, fmt.Sprintf("item %s: %v. It is not blocked below L3, but do not activate this fragment as it is", it.ID, p.Problem))
	}
	return append(out, fmt.Sprintf("item %s: compare with the node's java.security before activating: %s", it.ID, p.describe()))
}

// jcaConfigNote — JCA의 설정 변경만으로는 하이브리드 그룹이 켜지지 않는다. JDK의 TLS는 jdk.tls.namedGroups를 시스템 속성에서 읽고
// java.security에서는 읽지 않는다(상류 v0.30.0의 실측). 조각을 놓지 않는 L1에는 알리지 않는다. **막지 않고, 계획 · 영수증 · 지문에
// 적지 않는다**: 이미 확정한 세션의 지문이 그대로 나와야 한다.
func jcaConfigNote(it Item) string {
	level := strings.ToUpper(it.Level)
	if it.Runtime != "jca" || it.Kind != kindConfig || level == "L1" {
		return ""
	}
	n := fmt.Sprintf("item %s: a JCA config-only action does not turn on a hybrid group, because the JDK's TLS does not read jdk.tls.namedGroups "+
		"from java.security. pqcota-provision v0.30.0 reports it as incomplete (exit 3). Check first what the application's own TLS negotiates; "+
		"if it needs a hybrid group, plan a JDK upgrade or a proxy", it.ID)
	if level == "L3" {
		n += ". At L3 the activation and restart commands of the plan run all the same"
	}
	return n
}

// ErrPlanProvider — 계획의 L3 JCA provider 주입을 그대로 생성하면 provider가 등록되지 않거나 기존 provider가 밀려난다.
var ErrPlanProvider = errors.New("plan provider")

// PlanProviderError — 어느 조치가 왜 걸렸나. Reason은 jcareg.Problem*이다.
type PlanProviderError struct {
	Action, Node, Reason string
	problem              *jcareg.Problem
}

func (e *PlanProviderError) Error() string {
	return fmt.Sprintf("action %s (node %s) is an L3 JCA provider injection that cannot be signed or generated: %v. "+
		"Open a new round, fix the fragment and finalize it again", e.Action, e.Node, e.problem)
}

func (e *PlanProviderError) Unwrap() error { return ErrPlanProvider }

// CheckPlanProviders — 이미 확정한 계획을 서명하고 생성해도 되는가([CheckPlanRuleset]과 함께 부른다). 되면 nil이다.
//
// fallback은 **부르는 쪽이 생성기에 줄 기본 수준**이다. 수준이 적히지 않은 조치는 그 수준으로 생성되므로, 이것을 빼고 보면 L3로 생성될
// 조치를 놓친다. 자리의 확인은 계획에 실리지 않아 여기서 볼 수 없다. 확정이 맡는다.
func CheckPlanProviders(p *provisioningv1.FinalizedPlan, fallback provisioningv1.DeployAutomationLevel) error {
	if a, pr := jcareg.CheckPlan(p, fallback); pr != nil {
		return &PlanProviderError{Action: a.GetId(), Node: a.GetTargetNodeId(), Reason: pr.Code, problem: pr}
	}
	return nil
}
