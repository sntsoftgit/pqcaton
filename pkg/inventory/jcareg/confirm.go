// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package jcareg

import (
	"slices"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
)

// Status — 적용한 뒤 다시 관측해 본 등록의 상태.
type Status string

const (
	Confirmed   Status = "confirmed"   // 모든 JVM에 새 provider가 있고 기존 provider가 하나도 빠지지 않았다
	Mismatch    Status = "mismatch"    // 새 provider가 없는 JVM이 있거나, 모든 JVM에 있던 provider가 빠진 JVM이 있다
	Unconfirmed Status = "unconfirmed" // 어느 쪽인지 말할 수 없다. 까닭은 Why다
)

// 확인하지 못한 까닭.
const (
	WhyNoDeployment    = "no-deployment"         // 적용 전이나 뒤의 결과에 같은 배포본이 없다
	WhyJavaHome        = "java-home-changed"     // 같은 JAVA_HOME의 JVM이 적용 전이나 뒤에 없다
	WhyCount           = "jvm-count-differs"     // JVM 수가 다르다(Before · After)
	WhyNotLive         = "not-all-live"          // 실행 중 JVM에서 읽지 못한 것이 섞였다(정적 관측 · 관측 실패 · 수를 모름)
	WhyNoClass         = "provider-class-unseen" // provider의 클래스를 읽지 못한 관측이 있다
	WhyPartlyInstalled = "provider-was-partial"  // 적용 전에 일부 JVM에만 있던 provider가 보이지 않는 JVM이 있다(Missing)
)

// Registration — 배포본 하나 · JAVA_HOME 하나의 확인 결과. 변형 키와 보안 속성 설정은 적용하면 바뀌므로 JVM을 잇는 데 쓰지 않는다.
// 어느 JVM이 어느 JVM이 됐는지는 알 수 없어, 묶음끼리 견준다.
type Registration struct {
	FindingID string
	AppKeys   []string
	JavaHome  string
	Status    Status
	Why       []string
	// Before · After — 적용 전과 뒤의 JVM 수.
	Before, After int
	// NewMissing — 새 provider가 없는 실행 중 JVM이 있다(Mismatch).
	NewMissing bool
	// Missing — 빠진 기존 provider. Mismatch면 적용 전의 모든 JVM에 있던 것, Unconfirmed면 일부에만 있던 것이다.
	Missing []Provider
}

// CheckRegistration — 적용 전(before)과, 적용하고 재시작한 뒤 다시 관측한(after) 같은 노드의 finding으로 class의 등록을 확인한다. 설정을
// 놓은 것과 등록된 것은 다르므로 적용 결과로 이것을 대신할 수 없다.
func CheckRegistration(before, after []*discoveryv1.Finding, class string) []Registration {
	was, now := map[string][]JVM{}, map[string][]JVM{}
	keys := map[string][]string{}
	var ids []string
	add := func(m map[string][]JVM, fs []*discoveryv1.Finding) {
		for _, f := range fs {
			if f.GetJca() == nil {
				continue
			}
			id := f.GetId()
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
			keys[id] = f.GetAppKeys()
			m[id] = append(m[id], JVMsOf(f)...)
		}
	}
	add(was, before)
	add(now, after)
	slices.Sort(ids)
	var out []Registration
	for _, id := range ids {
		_, a := was[id]
		_, b := now[id]
		for _, home := range homes(was[id], now[id]) {
			r := compare(at(was[id], home), at(now[id], home), class)
			r.FindingID, r.AppKeys, r.JavaHome = id, keys[id], home
			if (!a || !b) && r.Status == Unconfirmed {
				r.Why = []string{WhyNoDeployment}
			}
			out = append(out, r)
		}
	}
	return out
}

func homes(a, b []JVM) []string {
	out := []string{}
	for _, v := range append(slices.Clone(a), b...) {
		if !slices.Contains(out, v.JavaHome) {
			out = append(out, v.JavaHome)
		}
	}
	if len(out) == 0 { // 배포본은 있는데 JVM을 하나도 보지 못했다
		out = append(out, "")
	}
	slices.Sort(out)
	return out
}

func at(vs []JVM, home string) []JVM {
	return slices.DeleteFunc(slices.Clone(vs), func(v JVM) bool { return v.JavaHome != home })
}

func compare(before, after []JVM, class string) Registration {
	r := Registration{Before: count(before), After: count(after)}
	why := func(code string, on bool) {
		if on && !slices.Contains(r.Why, code) {
			r.Why = append(r.Why, code)
		}
	}
	lacks := func(v JVM, want []Provider) {
		for _, p := range want {
			if !slices.Contains(v.Providers, p) && !slices.Contains(r.Missing, p) {
				r.Missing = append(r.Missing, p)
			}
		}
	}
	full := complete(before)
	common, union := inAll(before), inAny(before)

	// 어긋남을 먼저 본다. 일부 JVM만 성공한 것을 확인으로 적지 않는다. 실행 중 관측이고 클래스를 모두 읽은 JVM만 근거가 된다.
	for _, v := range after {
		if v.Live == 0 || !classes(v) {
			continue
		}
		if !hasClass(v, class) {
			r.NewMissing = true
		}
		if full {
			lacks(v, common)
		}
	}
	if r.NewMissing || len(r.Missing) > 0 {
		r.Status = Mismatch
		return r
	}

	why(WhyJavaHome, len(before) == 0 || len(after) == 0)
	why(WhyCount, r.Before != r.After && len(before) > 0 && len(after) > 0)
	for _, v := range append(slices.Clone(before), after...) {
		why(WhyNotLive, !live(v))
		why(WhyNoClass, v.Seen && !classes(v))
	}
	if len(r.Why) == 0 {
		for _, v := range after {
			lacks(v, union)
		}
		why(WhyPartlyInstalled, len(r.Missing) > 0)
	}
	r.Status = Confirmed
	if len(r.Why) > 0 {
		r.Status = Unconfirmed
	}
	return r
}

func count(vs []JVM) int {
	n := 0
	for _, v := range vs {
		n += v.Count
	}
	return n
}

func live(v JVM) bool { return v.Seen && v.Count > 0 && v.Live == v.Count }

func classes(v JVM) bool {
	return v.Seen && !slices.ContainsFunc(v.Providers, func(p Provider) bool { return p.Class == "" })
}

func hasClass(v JVM, class string) bool {
	return class != "" && slices.ContainsFunc(v.Providers, func(p Provider) bool { return p.Class == class })
}

// complete — 적용 전의 모든 JVM을 실행 중에 보았고 클래스까지 읽었는가. 그때만 교집합이 「모두에 있던 것」이다.
func complete(vs []JVM) bool {
	return len(vs) > 0 && !slices.ContainsFunc(vs, func(v JVM) bool { return !live(v) || !classes(v) })
}

func inAny(vs []JVM) []Provider {
	var out []Provider
	for _, v := range vs {
		for _, p := range v.Providers {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func inAll(vs []JVM) []Provider {
	return slices.DeleteFunc(inAny(vs), func(p Provider) bool {
		return slices.ContainsFunc(vs, func(v JVM) bool { return !slices.Contains(v.Providers, p) })
	})
}
