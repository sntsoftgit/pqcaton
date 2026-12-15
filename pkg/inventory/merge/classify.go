// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package merge

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

// ClassStoreNoPrivilege — 기록 저장소의 권한이 빠졌다. 조회 전용 계정으로 쓰려 한 때도 이것이다.
const ClassStoreNoPrivilege = "this account lacks privileges on the pqcaton record store " +
	"(SELECT on its tables to read; INSERT on them and USAGE on their sequences to write)"

// ClassifyStore — **기록 저장소**의 드라이버 오류를 연결 정보가 없는 한 줄로. 원래 문구는 호스트 · 사용자 · 표 이름을 실을 수 있어
// 쓰지 않는다. 상류 이력을 조회하다 난 오류([ErrQueryFailed])는 여기 넣지 않는다: 그것은 upstream.Classify의 일이다.
func ClassifyStore(err error) string {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.As(err, &pg) && pg.Code == "42501": // insufficient_privilege
		return ClassStoreNoPrivilege + " (SQLSTATE 42501)"
	case errors.As(err, &pg):
		return "server error SQLSTATE " + pg.Code
	}
	return "connection or query failed"
}

// queryFailed — 상류 이력의 조회 오류에 출처를 단다. 달지 않으면 부르는 쪽이 기록 저장소의 오류와 가릴 수 없다.
func queryFailed(err error) error { return fmt.Errorf("%w: %w", ErrQueryFailed, err) }
