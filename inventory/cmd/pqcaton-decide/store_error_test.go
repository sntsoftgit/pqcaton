// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/history"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/upstream"
)

var errDenied = fmt.Errorf("writing: %w", &pgconn.PgError{Code: "42501", Message: "permission denied for table secret_table"})

// deniedStore — 읽기(read) 또는 쓰기가 권한으로 거절되는 기록 저장소.
type deniedStore struct {
	memMerge
	read bool
}

func (d deniedStore) Rows(ctx context.Context) (*merge.Rows, error) {
	if d.read {
		return nil, errDenied
	}
	return d.memMerge.Rows(ctx)
}

func (deniedStore) Absorb(context.Context, *merge.AbsorbInput) (bool, error) { return false, errDenied }

// deniedHistory — 원천 결과를 읽을 권한이 없는 이력.
type deniedHistory struct{ memHistory }

func (deniedHistory) SourceResult(string, string) (*history.SourceResult, error) {
	return nil, errDenied
}

// IC-MG92 — **권한 오류는 권한이 빠진 저장소를 가리킨다.** 기록 저장소에 쓰지 못하면(흡수) 또는 읽지 못하면(흡수 · 머지 세션) pqcaton
// 기록 저장소를, 이력을 읽지 못하면 pqcota 이력을 든다(머지 세션에서는 멈추지 않고 미반영 확인에 실패한 까닭으로, 이슈 #9).
// 드라이버 문구는 싣지 않는다.
func TestPrivilegeErrorsNameTheRightStore(t *testing.T) {
	led, st := absorbWorld(t)
	declPath := writeFile(t, "declaration.json", `{"scope":["web-01"],"nodes":[{"name":"web-01","ips":[]}]}`)
	ingestHost(t, led, "a0", "web-01", "web-01.corp.example", 1700000100)
	hist := openAbsorbHistory
	runAbsorb := func() error { return absorb(&bytes.Buffer{}, declPath, nil, "local", "") }
	open := func() error { _, err := loadMerged(declPath, "", "local", ""); return err }
	// 머지 세션은 이력을 읽지 못해도 멈추지 않는다(이슈 #9). 미반영 확인에 실패한 까닭이 이력을 가리키는지 본다.
	openCheck := func() error {
		in, err := loadMerged(declPath, "", "local", "")
		if err != nil {
			return err
		}
		if c := in.report.UpstreamCheck(); !c.Checked {
			return errors.New(upstreamNote(c))
		}
		return nil
	}
	for _, c := range []struct {
		name        string
		store       absorbStore
		deniedHist  bool
		run         func() error
		want, avoid string
	}{
		{"absorb cannot write", deniedStore{memMerge: memMerge{st}}, false, runAbsorb, merge.ClassStoreNoPrivilege, upstream.ClassNoPrivilege},
		{"absorb cannot read the records", deniedStore{memMerge{st}, true}, false, runAbsorb, merge.ClassStoreNoPrivilege, upstream.ClassNoPrivilege},
		{"a merged session cannot read the records", deniedStore{memMerge{st}, true}, false, open, merge.ClassStoreNoPrivilege, upstream.ClassNoPrivilege},
		{"absorb cannot read the history", memMerge{st}, true, runAbsorb, upstream.ClassNoPrivilege, merge.ClassStoreNoPrivilege},
		{"a merged session cannot read the history", memMerge{st}, true, openCheck, upstream.ClassNoPrivilege, merge.ClassStoreNoPrivilege},
	} {
		t.Run(c.name, func(t *testing.T) {
			openAbsorbStore = func(context.Context, string, org.ID) (absorbStore, error) { return c.store, nil }
			openAbsorbHistory = hist
			if c.deniedHist {
				openAbsorbHistory = func(string, string) (absorbHistory, error) { return deniedHistory{memHistory{led}}, nil }
			}
			openMergedStore, openMergedHistory = openAbsorbStore, openAbsorbHistory
			err := c.run()
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), c.avoid) || strings.Contains(err.Error(), "secret_table") {
				t.Fatalf("%v", err)
			}
		})
	}
	if r, err := st.Rows(context.Background()); err != nil || len(r.Absorptions) != 0 {
		t.Fatalf("something was written: %+v %v", r, err)
	}
}
