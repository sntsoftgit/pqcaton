// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 01 관측의 수집기 서명 키(pqcota v0.15.0의 수집기 ID 결합).
//
// **키는 수집기 ID마다 하나다.** 결과에 적히는 ID는 명령마다 정해져 있다(pqcota-nodescan → openssl-collector,
// pqcota-netcap → network-collector, pqcota-jvmscan → jvm-collector). 같은 ID의 수집기를 여러 노드에서 돌리면 모든 노드가 그 키를
// 함께 쓴다. 상류는 아직 키를 노드에 묶지 않으므로, 그 키를 가진 쪽은 그 ID로 어느 노드의 결과든 서명할 수 있다.
//
// **승인 키와 자리 · 용도를 나눈다.** 서명 키는 사용자 설정 폴더의 pqcaton/collector-keys/<ID>.key(`pqcota-keygen -collector <ID>`의
// 출력)이고, 신뢰할 공개 키는 같은 폴더의 verify.pub(적재에 주는 것과 같은 `PQCOTA_VERIFY_KEY=<ID>:<키>,…` 한 줄)다. 둘 다 작업
// 폴더 밖이다. 검증할 공개 키는 운영자가 둔 verify.pub에서만 가져오고, 개인 키에서 뽑아 쓰지 않는다.
// 설계: pqcaton-aai plans/2026-11-18-v0.31.0-pqcota-v0150-v0160-uptake.md 1 · 2절.

import (
	"path/filepath"
	"strings"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/observerun"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/ui"
)

const (
	collectorKeyFolder  = "collector-keys" // 사용자 설정 폴더의 pqcaton/ 안
	collectorVerifyName = "verify.pub"
)

// collectorKeyPlaces: -collector-keys · -collector-verify-keys가 비면 사용자 설정 폴더의 기본 자리다.
func collectorKeyPlaces(dir, verify string, userConfigDir func() (string, error)) (string, string) {
	if dir == "" {
		if base, err := userConfigDir(); err == nil && base != "" {
			dir = filepath.Join(base, ui.KeyDefaultFolder, collectorKeyFolder)
		}
	}
	if verify == "" && dir != "" {
		verify = filepath.Join(dir, collectorVerifyName)
	}
	return absPath(dir), absPath(verify)
}

// collectorKeyChecks: 01 시작 전 점검의 서명 키 두 줄. 키의 판정(쓸 만한가, 신뢰할 공개 키와 맞물리는가)은 실행부가 하고, 여기서는
// 그 판정을 점검 줄로 옮긴다. 승인 공개 키와 같은 키를 서명 키로 쓰는 것은 화면 쪽(04의 승인 키)을 아는 여기서 막는다(용도를 나눈다).
func (s *server) collectorKeyChecks() []ui.RunCheck {
	keys := s.obs().SigningKeys()
	var ids, bad []string
	for _, k := range keys {
		ids = append(ids, k.ID)
		if k.State != observerun.KeyOK {
			bad = append(bad, k.ID+": "+string(k.State))
		}
	}
	keyDetail := strings.Join(ids, " · ") + " (" + s.collectorKeys + ")"
	if len(bad) > 0 {
		keyDetail = strings.Join(bad, " · ") + " (" + s.collectorKeys + ")"
	}
	out := []ui.RunCheck{{Item: ui.RunCollectorKeys, OK: len(bad) == 0, Blocking: true, Detail: keyDetail}}

	trust := observerun.ReadTrust(s.keyHome(), s.collectorVerify)
	problems := observerun.TrustProblems(trust, keys)
	if trust.State == observerun.KeyOK {
		if ak, _ := s.readKey(); ak.State == ui.KeyOK {
			for _, k := range keys {
				if k.State == observerun.KeyOK && k.Public == ak.Public {
					problems = append(problems, k.ID+": the approval key")
				}
			}
		}
	}
	detail := s.collectorVerify
	if len(problems) > 0 {
		detail = strings.Join(problems, " · ") + " (" + s.collectorVerify + ")"
	}
	return append(out, ui.RunCheck{Item: ui.RunCollectorVerify, OK: len(problems) == 0, Blocking: true, Detail: detail})
}
