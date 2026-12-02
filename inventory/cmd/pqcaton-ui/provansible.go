// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 04 프로비저닝이 쓰는 ansible-core 판 확인. 01 관측의 실행부(pkg/inventory/observerun)에서 떼어 둔 것이다(04의 실행부를 옮길 때 함께 간다).

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
)

// provAnsibleCore: 04가 원격 실행(미리 보기 · 적용 · 재확인)을 허용하는 ansible-core 판. **하나뿐이다.**
//
// 04는 「이 노드에는 실행하지 않았다」고 말한다. 그 근거는 Ansible 안의 순서다: 작업을 알린 뒤(callback이 그 줄을 디스크에
// 내린 뒤)에야 그 작업을 노드에 보낸다. 이 순서를 확인한 판이 2.16.3이다(pqcaton-aai
// reports/2026-11-26-provisioning-apply-path.md). 다른 판을 더할 때는 그 판에서 callback 호출 순서와 기록 중단 시의 동작을
// 확인한 뒤에 넓힌다. 01 관측의 지원 범위는 이것과 무관하다.
const provAnsibleCore = "2.16.3"

var coreVersionLine = regexp.MustCompile(`^ansible-playbook \[core ([0-9][0-9A-Za-z.+-]*)\]`)

// ansibleCoreVersion: 그 `ansible-playbook`이 스스로 밝히는 core 판(`--version`의 첫 줄). 읽지 못하면 빈 값이다. 운영자의
// ANSIBLE_* 환경은 넘기지 않는다(ansibleEnv와 같은 허용 목록).
var ansibleCoreVersion = func(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Dir = os.TempDir()
	for _, e := range os.Environ() {
		k, _, _ := strings.Cut(e, "=")
		keep := contains(observerun.EnvKeep, k)
		for _, p := range observerun.EnvKeepPrefixes {
			keep = keep || strings.HasPrefix(k, p)
		}
		if keep {
			cmd.Env = append(cmd.Env, e)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	first, _, _ := strings.Cut(string(out), "\n")
	if m := coreVersionLine.FindStringSubmatch(strings.TrimSpace(first)); m != nil {
		return m[1]
	}
	return ""
}
