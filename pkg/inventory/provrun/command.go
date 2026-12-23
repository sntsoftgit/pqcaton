// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package provrun

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// shellOptions — ansible.builtin.shell에 글로 준 명령에서 Ansible이 옵션으로 떼어 가는 이름(ansible-core 2.16.3의 parse_kv).
var shellOptions = []string{"creates", "removes", "chdir", "executable", "warn", "stdin", "stdin_add_newline", "strip_empty_ends"}

// rewritten — Ansible이 노드에 보내기 전에 명령을 고치는가. 그러면 사람이 확인한 명령과 실행되는 명령이 다르다(이슈 #16 요구 1).
//
//   - 템플릿(`{{` · `{%` · `{#`)은 풀이한다.
//   - `creates=/경로` 같은 조각은 옵션으로 떼어 간다. 그 파일이 있으면 명령을 돌리지 않고도 결과를 ok로 낸다.
//   - `=`를 `\=`로 적은 조각은 `\`를 뗀다.
//   - `\N{이름}`은 유니코드 글자로 푼다. 이름에 공백이 있어 아래처럼 공백으로 나누면 놓치므로, 들었으면 막는다.
//   - 홀로 있는 `\`는 지운다. 줄을 잇는 것이면 셸에서 뜻이 같지만, here-document 안이나 `\ `로 적은 공백에서는 내용이 달라진다.
//   - 공백 한 칸으로 들여쓴 줄에서는 그 공백을 지울 때가 있다. here-document의 내용이 달라진다.
//   - YAML은 `\n` 말고도 줄을 나누는 글자가 있어, 그것이 든 명령은 파일에 적힌 대로 읽히지 않는다.
//
// 따옴표는 보지 않는다. 그래서 `"… creates=x"`처럼 Ansible이 그대로 두는 것도 막을 수 있다. 막는 쪽으로 틀린다.
func rewritten(cmd string) bool {
	if hasTemplate(cmd) || strings.Contains(cmd, `\N{`) || strings.ContainsAny(cmd, "\r\u0085\u2028\u2029") {
		return true
	}
	heredoc := strings.Contains(cmd, "<<")
	lines := strings.Split(cmd, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "  ") {
			return true
		}
		toks := strings.Split(line, " ")
		for j, tok := range toks {
			// 줄을 잇는 ` \`만 남긴다. here-document 안이거나, 다음 줄이 없거나, 줄 끝이 아니면(`\ `로 적은 공백) 뜻이 달라진다. 셸은 주석을
			// 잇지 않는데 Ansible은 이으므로, 주석 끝의 `\`는 다음 줄의 명령을 없앤다.
			joins := j > 0 && j == len(toks)-1 && i < len(lines)-1 && !heredoc && !strings.Contains(line, "#")
			if tok == `\` && !joins || tokenRewritten(tok) {
				return true
			}
		}
	}
	return false
}

func hasTemplate(s string) bool {
	return strings.Contains(s, "{{") || strings.Contains(s, "{%") || strings.Contains(s, "{#")
}

// tokenRewritten — parse_kv가 조각 하나를 다루는 순서를 따른다: 이스케이프를 풀고, `=`가 있으면 둘째 글자부터 `\`가 앞서지 않은 첫 `=`를
// 찾는다. 없으면 푼 것을 쓰고, 있으면 그 앞이 옵션의 이름일 때만 떼어 간다.
func tokenRewritten(tok string) bool {
	x := unescape(tok)
	if !strings.Contains(x, "=") {
		return false
	}
	for i := 1; i < len(x); i++ {
		if x[i] == '=' && x[i-1] != '\\' {
			return slices.Contains(shellOptions, x[:i])
		}
	}
	return strings.ReplaceAll(x, `\=`, "=") != tok
}

var escapeSeq = regexp.MustCompile(`\\(U[0-9a-fA-F]{8}|u[0-9a-fA-F]{4}|x[0-9a-fA-F]{2}|[\\'"abfnrtv])`)

// unescape — Ansible의 _decode_escapes.
func unescape(s string) string {
	return escapeSeq.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) > 2 {
			n, _ := strconv.ParseUint(m[2:], 16, 32)
			return string(rune(n))
		}
		switch m[1] {
		case 'a':
			return "\a"
		case 'b':
			return "\b"
		case 'f':
			return "\f"
		case 'n':
			return "\n"
		case 'r':
			return "\r"
		case 't':
			return "\t"
		case 'v':
			return "\v"
		}
		return m[1:]
	})
}
