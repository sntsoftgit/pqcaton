// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Package jcareg — JCA provider 등록(이슈 #19). java.security 조각의 등록 줄을 읽고, 관측한 provider 목록으로 밀려나는 것을 추정하고,
// 적용한 뒤 다시 관측한 결과로 등록을 확인한다. 확정 · 서명과 생성 · 실행이 조각을 이 패키지 하나로 읽는다.
package jcareg

import (
	"slices"
	"strconv"
	"strings"
)

// 조각의 문제. 경우마다 코드가 다르다.
const (
	ProblemEmpty          = "fragment-empty"         // 조각이 비었다. 생성기의 기본 조각이 쓰이고, 그것은 언제나 2번 자리를 차지한다
	ProblemUnreadable     = "fragment-unreadable"    // 줄 이어쓰기 · 이스케이프 · 템플릿 등이 있어 적힌 대로 읽히지 않는다
	ProblemNoRegistration = "fragment-no-provider"   // 살아 있는 등록 줄이 없다
	ProblemNoClass        = "fragment-no-class"      // 등록 줄의 클래스가 비었다
	ProblemPlaceholder    = "fragment-placeholder"   // 클래스가 자리표시자(`<…>`)다
	ProblemDuplicate      = "fragment-same-number"   // 같은 번호가 두 번 나온다. JDK는 마지막 줄을 쓴다
	ProblemClassMissing   = "fragment-class-missing" // 계획의 클래스를 등록하는 줄이 없다
	ProblemClassUnknown   = "provider-class-unknown" // 계획에 클래스가 없고 provider 이름으로도 알 수 없다
	ProblemMixedDefault   = "fragment-default-mixed" // 같은 노드의 다른 JCA 조치가 생성기의 기본 조각을 쓴다
	ProblemDuplicateID    = "action-id-duplicate"    // 조치 id가 겹쳐 어느 조각이 어디에 놓이는지 정할 수 없다
)

const (
	providerKey = "security.provider."
	// oddBreaks — YAML이 줄바꿈으로 읽거나 거절하는 글자. Java의 속성 파일은 그렇게 읽지 않는다.
	oddBreaks = "\u0085\u2028\u2029\x00"
)

// Problem — 조각이나 계획이 막히는 까닭 하나. Detail은 걸린 줄이나 클래스다.
type Problem struct{ Code, Detail string }

func (p *Problem) Error() string {
	var s string
	switch p.Code {
	case ProblemEmpty:
		s = "no config_artifact: the generator's default fragment always takes over slot 2, so an L3 injection needs its own fragment"
	case ProblemUnreadable:
		s = "the fragment is not read as it is written (a line continuation, an escape, a template or an unusual line break)"
	case ProblemNoRegistration:
		s = "the fragment has no active security.provider.<n> line, so nothing is registered"
	case ProblemNoClass:
		s = "a registration line names no provider class"
	case ProblemPlaceholder:
		s = "a registration line still has a placeholder instead of a class name"
	case ProblemDuplicate:
		s = "the same slot number is written twice; the JDK uses the last one"
	case ProblemClassMissing:
		s = "no registration line names the provider class of the plan"
	case ProblemClassUnknown:
		s = "the plan names no provider_class and it cannot be derived from the provider name"
	case ProblemMixedDefault:
		s = "another JCA action on the same node uses the generator's default fragment; give that action a config_artifact as well"
	case ProblemDuplicateID:
		s = "two actions share an id, so it cannot be told which fragment goes where"
	default:
		s = p.Code
	}
	if p.Detail != "" {
		s += " (" + p.Detail + ")"
	}
	return s
}

// Line — 살아 있는 등록 줄 하나(`security.provider.<Num>=<Class> [인자]`).
type Line struct {
	Num   int    `json:"num"`
	Class string `json:"class"`
	Text  string `json:"text"`
}

// Fragment — 조각에서 읽은 등록 줄. Problem이 있으면 Lines는 그 앞까지 읽은 것이다.
type Fragment struct {
	Lines   []Line
	Problem *Problem
}

// Trim — 견줄 때 쓰는 조각의 꼴: 끝의 줄바꿈만 뗀다. 생성기가 그렇게 적는다. 줄 안의 공백은 그대로다.
func Trim(fragment string) string { return strings.TrimRight(fragment, "\n") }

// Read — java.util.Properties가 읽는 규칙으로 등록 줄을 찾는다. **그대로 읽을 수 없는 것은 풀이하지 않고 문제로 알린다.** 사람이 본 줄과
// 노드에서 쓰이는 줄이 달라질 수 있기 때문이다.
func Read(fragment string) Fragment {
	var out Fragment
	if strings.TrimSpace(fragment) == "" {
		out.Problem = &Problem{Code: ProblemEmpty}
		return out
	}
	text := strings.ReplaceAll(fragment, "\r\n", "\n")
	if strings.ContainsAny(text, "\r"+oddBreaks) || strings.Contains(text, "{{") || strings.Contains(text, "{%") || strings.Contains(text, "{#") {
		out.Problem = &Problem{Code: ProblemUnreadable}
		return out
	}
	seen := map[int]bool{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimLeft(raw, " \t\f")
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		if strings.Contains(line, `\`) {
			out.Problem = &Problem{Code: ProblemUnreadable, Detail: line}
			return out
		}
		key, value := line, ""
		if i := strings.IndexAny(line, "=: \t\f"); i >= 0 {
			key, value = line[:i], strings.TrimLeft(line[i:], " \t\f")
			if value != "" && (value[0] == '=' || value[0] == ':') {
				value = strings.TrimLeft(value[1:], " \t\f")
			}
		}
		// include — JDK 24부터 다른 파일을 읽어 들인다. 그 파일의 등록 줄은 여기서 보이지 않는다.
		if key == "include" {
			out.Problem = &Problem{Code: ProblemUnreadable, Detail: line}
			return out
		}
		num, ok := strings.CutPrefix(key, providerKey)
		if !ok {
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil || n < 1 || strconv.Itoa(n) != num { // `02`나 `x`는 JDK가 읽지 않는 번호다
			out.Problem = &Problem{Code: ProblemUnreadable, Detail: line}
			return out
		}
		class := ""
		if f := strings.Fields(value); len(f) > 0 {
			class = f[0]
		}
		switch {
		case class == "":
			out.Problem = &Problem{Code: ProblemNoClass, Detail: line}
		case strings.ContainsAny(value, "<>"):
			out.Problem = &Problem{Code: ProblemPlaceholder, Detail: line}
		case seen[n]:
			out.Problem = &Problem{Code: ProblemDuplicate, Detail: line}
		}
		if out.Problem != nil {
			return out
		}
		seen[n] = true
		out.Lines = append(out.Lines, Line{Num: n, Class: class, Text: line})
	}
	if len(out.Lines) == 0 {
		out.Problem = &Problem{Code: ProblemNoRegistration}
	}
	return out
}

// Check — 조각이 class를 등록하는가. 되면 nil이다.
func Check(fragment, class string) *Problem {
	f := Read(fragment)
	switch {
	case f.Problem != nil:
		return f.Problem
	case class == "":
		return &Problem{Code: ProblemClassUnknown}
	case !slices.ContainsFunc(f.Lines, func(l Line) bool { return l.Class == class }):
		return &Problem{Code: ProblemClassMissing, Detail: class}
	}
	return nil
}

// Gaps — 조각의 가장 작은 번호와 가장 큰 번호 사이에서 빠진 번호. 노드의 원본에도 그 번호가 없으면 JDK는 거기서 멈추고 뒤 번호를 읽지
// 않는다. 원본은 보지 못하므로 막지 않고 알린다.
func (f Fragment) Gaps() []int {
	if len(f.Lines) == 0 {
		return nil
	}
	var nums []int
	for _, l := range f.Lines {
		nums = append(nums, l.Num)
	}
	slices.Sort(nums)
	var out []int
	for i := 1; i < len(nums); i++ {
		for n := nums[i-1] + 1; n < nums[i] && len(out) < 16; n++ { // 번호가 아주 커도 목록은 짧게 둔다
			out = append(out, n)
		}
	}
	return out
}

const (
	bcClass     = "org.bouncycastle.jce.provider.BouncyCastleProvider"
	bcFIPSClass = "org.bouncycastle.jcajce.provider.BouncyCastleFipsProvider"
)

// KnownClass — provider 이름에서 아는 등록 클래스. 모르면 빈 값이다. BouncyCastle은 1.80 이상의 클래스다([AssumesBC180]).
func KnownClass(choice string) string {
	switch choice {
	case "BouncyCastle", "BC", "":
		return bcClass
	case "BC-FJA", "BCFIPS":
		return bcFIPSClass
	}
	return ""
}

// AssumesBC180 — 도구가 채운 클래스가 BouncyCastle 1.80 이상을 전제하는가. 1.78.x와 그 앞에서는 이 클래스에 ML-KEM이 없고
// Kyber가 org.bouncycastle.pqc.jcajce.provider.BouncyCastlePQCProvider에 따로 있다.
func AssumesBC180(choice, explicit string) bool {
	return explicit == "" && KnownClass(choice) == bcClass
}
