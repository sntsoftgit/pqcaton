// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package jcareg

import (
	commonv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/common/v1"
	provisioningv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/provisioning/v1"
)

// Level — 조치가 실제로 생성되는 수준. 조치에 수준이 없으면 부르는 쪽이 생성기에 주는 기본 수준이다(상류 provisioning.LevelFor와 같다).
type Level = provisioningv1.DeployAutomationLevel

const (
	levelUnset = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_UNSPECIFIED
	levelL2    = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L2_STAGE_INSTALL
	levelL3    = provisioningv1.DeployAutomationLevel_DEPLOY_AUTOMATION_LEVEL_L3_FULL_AUTO
)

func LevelFor(a *provisioningv1.RemediationAction, fallback Level) Level {
	if l := a.GetAutomationLevel(); l != levelUnset {
		return l
	}
	return fallback
}

// IsJCA — JCA 조치인가.
func IsJCA(a *provisioningv1.RemediationAction) bool {
	return a.GetCryptoRuntime() == commonv1.CryptoRuntime_CRYPTO_RUNTIME_JCA
}

// Injects — provider 모듈을 놓는 조치인가. 수준과 무관하게 놓는다.
func Injects(a *provisioningv1.RemediationAction) bool {
	return a.GetKind() == provisioningv1.RemediationKind_REMEDIATION_KIND_PROVIDER_INJECT
}

// Places — 설정 조각을 놓는 조치인가(L2 이상의 PROVIDER_INJECT · CONFIG_ONLY).
func Places(a *provisioningv1.RemediationAction, fallback Level) bool {
	l := LevelFor(a, fallback)
	return (Injects(a) || a.GetKind() == provisioningv1.RemediationKind_REMEDIATION_KIND_CONFIG_ONLY) && (l == levelL2 || l == levelL3)
}

// Activates — L3로 생성되는 JCA provider 주입인가. 이 판이 조각과 자리의 확인을 요구하는 조치다.
func Activates(a *provisioningv1.RemediationAction, fallback Level) bool {
	return IsJCA(a) && Injects(a) && LevelFor(a, fallback) == levelL3
}

// ClassOf — 이 조치가 등록해야 할 클래스. 계획에 적힌 것이 먼저이고, 없으면 이름에서 아는 것이다.
func ClassOf(a *provisioningv1.RemediationAction) string {
	if c := a.GetProviderClass(); c != "" {
		return c
	}
	return KnownClass(a.GetProviderChoice())
}

// CheckPlan — 계획을 기본 수준 fallback으로 생성했을 때 L3가 되는 JCA 주입을 모두 본다. 걸리는 첫 조치와 까닭을 돌려준다. 없으면 nil이다.
//
// 같은 노드의 다른 JCA 조치가 생성기의 기본 조각을 쓰면 그 내용을 이 판이 알 수 없으므로 함께 막는다.
func CheckPlan(p *provisioningv1.FinalizedPlan, fallback Level) (*provisioningv1.RemediationAction, *Problem) {
	l3 := map[string]bool{}
	for _, a := range p.GetActions() {
		if !Activates(a, fallback) {
			continue
		}
		l3[a.GetTargetNodeId()] = true
		if pr := Check(a.GetConfigArtifact(), ClassOf(a)); pr != nil {
			return a, pr
		}
	}
	ids := map[string]bool{}
	for _, a := range p.GetActions() {
		if !l3[a.GetTargetNodeId()] {
			continue
		}
		if ids[a.GetId()] {
			return a, &Problem{Code: ProblemDuplicateID, Detail: a.GetId()}
		}
		ids[a.GetId()] = true
		if IsJCA(a) && Places(a, fallback) && a.GetConfigArtifact() == "" {
			return a, &Problem{Code: ProblemMixedDefault}
		}
	}
	return nil, nil
}
