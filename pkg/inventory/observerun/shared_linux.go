// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// ProcStat — /proc/<pid>/stat의 상태 · 부모 · 프로세스 묶음 · 시작 시각. Gone — 읽는 사이에 프로세스가 사라졌다는 오류인가.
// 「회수 필요」로 남긴 프로세스의 지금 상태를 보이는 쪽(화면)이 쓴다.
func ProcStat(pid int) (state string, ppid, pgid int, start string, err error) { return procStat(pid) }

func Gone(err error) bool { return gone(err) }
