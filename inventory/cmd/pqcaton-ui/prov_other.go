// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

//go:build !unix

package main

// 저장을 지원하지 않는 플랫폼에서는 04의 적용도 감독도 없다.

func provSupervise(string, string) int { return 3 }

const provSuperviseFlag = "-provision-supervise"
