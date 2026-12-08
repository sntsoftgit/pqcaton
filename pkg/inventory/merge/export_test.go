// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

// SetFailpoint — 흡수 도중 실패를 끼운다(시험 전용).
func SetFailpoint(s Store, f func(step string) error) {
	switch x := s.(type) {
	case *MemStore:
		x.failpoint = f
	case *PgStore:
		x.failpoint = f
	}
}

// SetReadFile — 정책 파일을 읽는 함수를 바꿔 끼운다(시험 전용). 되돌리는 함수를 돌려준다.
func SetReadFile(f func(string) ([]byte, error)) (restore func()) {
	old := readFile
	readFile = f
	return func() { readFile = old }
}
