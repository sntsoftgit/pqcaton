// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package jcareg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"

	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
)

// Provider — 관측한 provider 하나. Class가 비면 클래스를 알지 못했다(정적 관측, 옛 수집기).
type Provider struct {
	Name  string `json:"name"`
	Class string `json:"class,omitempty"`
}

// JVM — 한 배포본에서 같은 설정으로 관측한 JVM 묶음. Providers의 순서는 관측한 등록 순서이고 **설정 번호가 아니다**: 앱이 실행 중에
// provider를 앞자리에 더할 수 있다.
type JVM struct {
	JavaHome string `json:"java_home,omitempty"`
	// Count — JVM 수. 0이면 세지 못했다(배포본 요약만 있는 옛 결과).
	Count int `json:"count,omitempty"`
	// Live — 그 가운데 실행 중 JVM에 붙어 읽은 수. 나머지는 설정 파일로 읽었거나 읽지 못했다.
	Live int `json:"live,omitempty"`
	// Seen — provider 목록을 보았다. 거짓이면 Providers가 빈 것은 「없다」가 아니라 「보지 못했다」다.
	Seen      bool       `json:"seen,omitempty"`
	Providers []Provider `json:"providers,omitempty"`
}

// JVMsOf — finding(배포본 하나)의 JVM 묶음. JCA가 아니면 nil이다.
func JVMsOf(f *discoveryv1.Finding) []JVM {
	j := f.GetJca()
	if j == nil {
		return nil
	}
	list := func(ps []*discoveryv1.JcaProvider, names []string) []Provider {
		var out []Provider
		for _, p := range ps {
			out = append(out, Provider{Name: p.GetName(), Class: p.GetClassName()})
		}
		if len(out) == 0 {
			for _, n := range names {
				out = append(out, Provider{Name: n})
			}
		}
		return out
	}
	var out []JVM
	for _, in := range j.GetInstances() {
		v := JVM{JavaHome: in.GetJavaHome(), Count: int(in.GetCount()), Seen: in.GetChainObserved()}
		if v.Seen {
			v.Providers = list(in.GetProviders(), in.GetProviderSet())
			for _, m := range in.GetModeCounts() {
				if m.GetMode() == commonv1.JcaRegistrationMode_JCA_REGISTRATION_MODE_DYNAMIC {
					v.Live += int(m.GetCount())
				}
			}
		}
		out = append(out, v)
	}
	if len(out) == 0 && len(j.GetProviderSet()) > 0 {
		out = append(out, JVM{Seen: true, Providers: list(j.GetProviders(), j.GetProviderSet())})
	}
	return out
}

// Occupant — 관측한 목록에서 그 번호째에 있던 provider. **추정이다**: 관측은 설정 번호를 알지 못한다.
type Occupant struct {
	Provider Provider `json:"provider"`
	JavaHome string   `json:"java_home,omitempty"`
	// Live — 실행 중 JVM의 목록에서 왔다. 거짓이면 설정 파일을 읽은 정적 관측이다.
	Live bool `json:"live"`
}

// Slot — 조각의 등록 줄 하나와, 그 자리에서 밀려날 것으로 추정하는 provider들(JVM마다 다르면 모두).
type Slot struct {
	Line      Line       `json:"line"`
	Occupants []Occupant `json:"occupants,omitempty"`
}

// Slots — 등록 줄마다의 추정. seen은 목록을 본 JVM이 하나라도 있는가다. 거짓이면 추정하지 않은 것이지 밀려나는 것이 없다는 뜻이 아니다.
func Slots(lines []Line, jvms []JVM) (out []Slot, seen bool) {
	for _, l := range lines {
		s := Slot{Line: l}
		for _, v := range jvms {
			if !v.Seen {
				continue
			}
			seen = true
			if l.Num > len(v.Providers) {
				continue
			}
			p := v.Providers[l.Num-1]
			if p.Class == l.Class || p.Name == l.Class {
				continue
			}
			if o := (Occupant{Provider: p, JavaHome: v.JavaHome, Live: v.Live > 0}); !slices.Contains(s.Occupants, o) {
				s.Occupants = append(s.Occupants, o)
			}
		}
		out = append(out, s)
	}
	return out, seen
}

// PlaceKey — 「이 자리를 노드의 java.security와 견주었다」는 확인이 묶이는 값: 조각의 내용과 관측한 provider 목록. 둘 중 하나라도 바뀌면
// 값이 달라진다. JVM 수만 달라진 것은 목록이 같으므로 넣지 않는다.
func PlaceKey(fragment string, jvms []JVM) string {
	var lists []string
	for _, v := range jvms {
		b, _ := json.Marshal(JVM{JavaHome: v.JavaHome, Live: min(v.Live, 1), Seen: v.Seen, Providers: v.Providers})
		if !slices.Contains(lists, string(b)) {
			lists = append(lists, string(b))
		}
	}
	slices.Sort(lists)
	b, _ := json.Marshal(struct {
		Fragment string
		Lists    []string
	}{Trim(fragment), lists})
	sum := sha256.Sum256(b)
	return "jca-place/v1:" + hex.EncodeToString(sum[:])
}
