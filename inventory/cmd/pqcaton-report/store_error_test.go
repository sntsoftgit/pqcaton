// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

// IC-MG92 — 보고서도 권한이 빠진 저장소를 가리킨다.
func TestReportPrivilegeErrorsNameTheRightStore(t *testing.T) {
	denied := &pgconn.PgError{Code: "42501", Message: "permission denied for table secret_table"}
	for _, c := range []struct {
		err         error
		want, avoid string
	}{
		{fmt.Errorf("reading: %w", denied), merge.ClassStoreNoPrivilege, upstream.ClassNoPrivilege},
		{fmt.Errorf("%w: %w", merge.ErrQueryFailed, denied), upstream.ClassNoPrivilege, merge.ClassStoreNoPrivilege},
	} {
		if got := storeError(c.err).Error(); !strings.Contains(got, c.want) || strings.Contains(got, c.avoid) || strings.Contains(got, "secret_table") {
			t.Errorf("%v: %s", c.err, got)
		}
	}
}
