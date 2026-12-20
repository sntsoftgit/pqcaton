// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
)

// 머지 항목의 제거 · 제거 취소(v0.41.0). 화면 없는 설치에서도 옮기지 못한 옛 통신 제거(merge/edgekey.go)를 풀 수 있게 한다:
// 옛 제거를 취소하고(cancel-removal), 여전히 뺄 항목은 새 키로 다시 제거한다(remove-item). 기록은 화면이 쓰는 것과 같다
// (merge.RemovalFor, Store.AppendRemoval). 둘 다 머지 버전을 바꾸므로 머지로 연 세션은 다시 세어야 한다.

// removeArgs — remove-item의 입력.
type removeArgs struct {
	kind                 string   // asset · edge
	key                  []string // asset: 노드 · 런타임 · 구성 요소, edge: 통신 키 하나
	declPath             string
	scopeAssets          string
	orgName, upstreamOrg string
	operator, reason     string
}

var errRemoveUsage = errors.New("remove-item needs either asset <node> <runtime> <component> or edge <key> " +
	"(the key pqcaton-report -merged prints), with -decl, -operator and -reason")

// itemKeyOf — 명령의 인자를 머지의 항목 키(관측 쪽 값)로.
func itemKeyOf(kind string, key []string) (merge.ItemKind, string, error) {
	switch {
	case kind == "asset" && len(key) == 3:
		return merge.ItemAsset, strings.Join(key, "\x1f"), nil
	case kind == "edge" && len(key) == 1 && merge.IsCurrentEdgeKey(key[0]):
		return merge.ItemEdge, key[0], nil
	case kind == "edge" && len(key) == 1:
		return "", "", fmt.Errorf("%q is not a current edge key (a JSON array of eleven fields, as pqcaton-report -merged prints it)", key[0])
	}
	return "", "", errRemoveUsage
}

// removeItem — 지금 머지에 있는 항목 하나를 뺀다. 범위는 지금 보이는 근거 전부다. 이미 제거로 빠진 항목은 거절한다.
func removeItem(w io.Writer, a removeArgs) error {
	kind, key, err := itemKeyOf(a.kind, a.key)
	if err != nil {
		return err
	}
	if a.declPath == "" || strings.TrimSpace(a.operator) == "" || strings.TrimSpace(a.reason) == "" {
		return errRemoveUsage
	}
	in, err := loadMerged(a.declPath, a.scopeAssets, a.orgName, a.upstreamOrg)
	if err != nil {
		return err
	}
	found, ok := in.report.Merge.Lookup(kind, key)
	switch {
	case !ok:
		return fmt.Errorf("the merge of %s has no %s item %q; nothing was written", a.declPath, kind, strings.Join(a.key, " "))
	case found.Removed:
		return fmt.Errorf("that item is already removed (removal %v); nothing was written", found.Item.Removal.Seqs)
	}
	ctx := context.Background()
	st, err := openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(a.orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()
	r, err := st.AppendRemoval(ctx, merge.RemovalFor(found.Item, a.operator, a.reason))
	if err != nil {
		return removalError(err)
	}
	fmt.Fprintf(w, "removal %d recorded: the %s item no longer counts as managed, with the %d piece(s) of evidence seen now. "+
		"Evidence collected later shows it again. The merge version changed; rereview the sessions opened from the merge. "+
		"To undo: pqcaton-decide cancel-removal %d\n", r.Seq, kind, len(r.Scope), r.Seq)
	if found.Held {
		fmt.Fprintln(w, "the item was held by an old removal whose edge key could not be moved; cancel that removal too to release it")
	}
	return nil
}

// cancelRemoval — 제거 하나를 순번으로 취소한다. 그 제거가 덮던 항목은 다시 보인다. 옮기지 못한 옛 제거면 그 붙잡기가 풀린다.
func cancelRemoval(w io.Writer, seqArg, orgName, operator, reason string) error {
	seq, err := positiveSeq(seqArg, "the number of a removal (pqcaton-report -merged lists the ones that block finalizing)")
	if err != nil {
		return err
	}
	if strings.TrimSpace(operator) == "" || strings.TrimSpace(reason) == "" {
		return errors.New("cancel-removal needs -operator and -reason")
	}
	if os.Getenv(decision.DSNEnv) == "" {
		return fmt.Errorf("set %s (the pqcaton record store); nothing was read or written", decision.DSNEnv)
	}
	ctx := context.Background()
	st, err := openAbsorbStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()
	r, err := st.AppendRemoval(ctx, merge.Removal{Action: merge.ActionCancel, CancelOf: seq, Operator: operator, Reason: reason})
	if err != nil {
		return removalError(err)
	}
	fmt.Fprintf(w, "cancellation %d recorded: removal %d no longer applies, and an item it held is released. The removal stays on record. "+
		"The merge version changed; rereview the sessions opened from the merge\n", r.Seq, seq)
	return nil
}

// removalError — 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 연결 정보 없는 분류로.
func removalError(err error) error {
	for _, known := range []error{merge.ErrInvalid, merge.ErrCancelTarget, merge.ErrAlreadyCancelled} {
		if errors.Is(err, known) {
			return err
		}
	}
	return errors.New(recordStoreError(err))
}
