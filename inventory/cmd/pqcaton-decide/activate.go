// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package main

// 활성 정책의 명령(이슈 #15 결정 6). activate-scope는 기록 저장소에 활성화 기록 한 줄을 넣는 일만 한다: 결과 폴더도, 이력 대조도, 판정
// 세션도 쓰지 않는다. 머지는 그 뒤의 읽기부터 새 정책을 모든 기록에 적용한다. scope-status는 그 기록을 읽는다.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

// activateArgs — activate-scope의 입력.
type activateArgs struct {
	candidate, scopeSession string // 자산 스코프 세션이 확정한 정책과 그 세션
	adopt                   string // 처음 한 번 채택하는 정책 파일
	adoptNone               bool
	operator                string
	orgName, stateDir       string
	dry                     bool
	old                     bool // v0.43.0까지의 인자(판정 세션 · -decl · -results · -scope-assets)를 주었다
}

var errActivateUsage = errors.New("activate-scope needs one of: -candidate with -scope-session (a policy finalized in an asset scope session), " +
	"-adopt <scope-assets.csv> with -operator, or -adopt-none with -operator; nothing was written")

var errActivateOld = errors.New("activate-scope no longer takes a review session, -decl, -results or -scope-assets: the active policy is " +
	"recorded in the pqcaton record store and applied when the merge is read, so no results are reconciled and no new round is opened. " +
	"Give -candidate and -scope-session, then rereview the open sessions; nothing was written")

// activateScope — 정책을 활성화한다.
func activateScope(w io.Writer, a activateArgs) error {
	in, err := activationOf(a)
	if err != nil {
		return err
	}
	if os.Getenv(decision.DSNEnv) == "" {
		return fmt.Errorf("set %s (the pqcaton record store); nothing was written", decision.DSNEnv)
	}
	ctx := context.Background()
	open := openAbsorbStore
	if a.dry {
		open = openMergedStore
	}
	st, err := open(ctx, os.Getenv(decision.DSNEnv), org.ID(a.orgName))
	if err != nil {
		return fmt.Errorf("opening the pqcaton record store: %s; nothing was written", recordStoreError(err))
	}
	defer st.Close()
	was, err := merge.Active(ctx, st)
	if err != nil && !errors.Is(err, merge.ErrNoActivePolicy) {
		return fmt.Errorf("reading the active policy: %s; nothing was written", recordStoreError(err))
	}
	if a.dry {
		next, add, err := merge.PreviewActivation(was, in)
		if err != nil {
			return activationError(err)
		}
		if add {
			fmt.Fprintf(w, "dry run: activation %d would make %s active, approved by %s\n", next.Seq, next.Digest, next.Approver)
		} else {
			fmt.Fprintf(w, "dry run: that policy is already active (activation %d)\n", next.Seq)
		}
		fmt.Fprintln(w, "nothing was written")
		return nil
	}
	got, wrote, err := st.ActivatePolicy(ctx, in)
	if err != nil {
		return activationError(err)
	}
	if !wrote {
		fmt.Fprintf(w, "that policy is already active (activation %d); nothing was written\n", got.Seq)
		return nil
	}
	fmt.Fprintf(w, "activation %d recorded: %s is the active asset-scope policy of organization %s, approved by %s\n", got.Seq, got.Digest, a.orgName, got.Approver)
	switch {
	case was == nil:
		fmt.Fprintln(w, "  the merge is read under it from now on; sessions judged under another policy need a rereview")
	case was.Digest == got.Digest:
		fmt.Fprintf(w, "  it decides the same as activation %d (only notes or layout differ), so the merge version is unchanged and no session needs a rereview\n", was.Seq)
	default:
		fmt.Fprintf(w, "  was %s (activation %d). The merge applies the new policy to every record from now on; nothing has to be loaded or collected again.\n", was.Digest, was.Seq)
		fmt.Fprintln(w, "  rereview the sessions that are not finalized; plans made under the old policy are not signed or generated")
	}
	return nil
}

// activationOf — 인자를 활성화의 입력으로. 후보는 자산 스코프 세션이 확정한 그대로여야 하고, 승인자는 그 세션의 검토자다.
func activationOf(a activateArgs) (merge.ActivationInput, error) {
	var none merge.ActivationInput
	if a.old {
		return none, errActivateOld
	}
	n := 0
	for _, given := range []bool{a.candidate != "" || a.scopeSession != "", a.adopt != "", a.adoptNone} {
		if given {
			n++
		}
	}
	if n != 1 {
		return none, errActivateUsage
	}
	if a.adopt != "" || a.adoptNone {
		if strings.TrimSpace(a.operator) == "" {
			return none, errActivateUsage
		}
		in := merge.ActivationInput{Approver: a.operator, Source: merge.ActivatedAdopt}
		if a.adopt != "" {
			raw, err := readPolicy(a.adopt)
			if err != nil {
				return none, err
			}
			in.Raw = raw
		}
		return in, nil
	}
	if a.candidate == "" || a.scopeSession == "" {
		return none, errActivateUsage
	}
	if a.operator != "" {
		return none, errors.New("activate-scope -candidate takes no -operator: who approved the policy is the reviewer of the asset scope session; nothing was written")
	}
	raw, err := readPolicy(a.candidate)
	if err != nil {
		return none, fmt.Errorf("%w: %v", rulesetround.ErrNoCandidate, err)
	}
	sf, err := finalizedScope(a, raw)
	if err != nil {
		return none, err
	}
	return merge.ActivationInput{Raw: raw, Approver: sf.Reviewer, Source: merge.ActivatedCandidate, ScopeSession: sf.SessionID}, nil
}

// readPolicy — 정책 파일의 바이트. 빈 파일은 nil이 아니라 길이 0이다(「정책 없음」과 가른다).
func readPolicy(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		raw = []byte{}
	}
	return raw, nil
}

// finalizedScope — 후보의 바이트 raw와 세션 파일이 모두 자산 스코프 확정이 쓴 그대로인가(그 출력을 적은 scope 영수증이 있다). 읽은 바이트를
// 영수증과 견주므로 검사한 것과 기록하는 것이 같다. 세션도 견주는 까닭은 승인자를 거기서 읽기 때문이다.
func finalizedScope(a activateArgs, raw []byte) (invscope.Session, error) {
	sraw, err := os.ReadFile(a.scopeSession)
	if err != nil {
		return invscope.Session{}, err
	}
	sf, err := invscope.DecodeSession(sraw)
	if err != nil {
		return sf, err
	}
	if sf.SessionID == "" {
		return sf, errors.New("the scope session records no session_id; finalize the policy again in the asset scope session")
	}
	stateDir := a.stateDir
	if stateDir == "" {
		stateDir = store.DefaultDir(a.scopeSession)
	}
	targets := []string{a.scopeSession, a.candidate}
	var st *store.State
	if a.dry { // 미리 보기는 끝나지 않은 저장을 복구하지 않는다: 복구는 파일을 바꾼다
		var release func()
		st, release, err = store.OpenPreview(stateDir, targets, store.Options{})
		switch {
		case errors.Is(err, store.ErrInProgress):
			return sf, fmt.Errorf("%w: a dry run does not recover it. Run the same command without -dry-run, or start the screen, to recover it first; nothing was written", err)
		case errors.Is(err, fs.ErrNotExist):
			return sf, fmt.Errorf("%w: %v; nothing was written", rulesetround.ErrNoCandidate, err)
		case err != nil:
			return sf, err
		}
		defer release()
	} else {
		if st, err = store.OpenCommand(stateDir, targets, store.Options{}); err != nil {
			return sf, err
		}
		defer st.Close()
	}
	id := store.Identity{Kind: "scope", Org: a.orgName, SessionID: sf.SessionID}
	for _, f := range []struct {
		path string
		raw  []byte
	}{{a.candidate, raw}, {a.scopeSession, sraw}} {
		rc, err := st.OutputReceipt(id, f.path)
		if err == nil && !slices.ContainsFunc(rc.Outputs, func(o store.ReceiptFile) bool { return o.SHA256 == store.Sum(f.raw) }) {
			err = store.ErrOutputMismatch
		}
		if err != nil {
			return sf, fmt.Errorf("%w: %s: %v — finalize the policy in the asset scope session; a file edited afterwards is not activated; nothing was written",
				rulesetround.ErrNoCandidate, f.path, err)
		}
	}
	return sf, nil
}

// activationError — 이 리포의 패키지가 만든 문장은 그대로, 드라이버 오류는 연결 정보 없는 분류로.
func activationError(err error) error {
	for _, known := range []error{merge.ErrNoActivePolicy, merge.ErrPolicyAdopted, merge.ErrInvalid} {
		if errors.Is(err, known) {
			return fmt.Errorf("%w; nothing was written", err)
		}
	}
	return fmt.Errorf("activating the policy: %s; nothing was written", recordStoreError(err))
}

// scopeStatus — 활성 정책과, 세션을 주면 그 세션의 정책 잠금을 적는다. 종단 검증이 읽는다(한 줄에 이름과 값). PQCATON_DSN이 없으면
// 활성 정책은 scopeAssets 파일이다.
func scopeStatus(w io.Writer, sessPath, scopeAssets, given string) error {
	var sf review.Session
	if sessPath != "" {
		var err error
		if sf, err = review.Load(sessPath); err != nil {
			return err
		}
	}
	orgName, err := sf.OrgFor(given) // 세션이 없으면 준 조직이다
	if err != nil {
		return err
	}
	var active string
	recorded := os.Getenv(decision.DSNEnv) != ""
	if recorded {
		ctx := context.Background()
		st, err := openMergedStore(ctx, os.Getenv(decision.DSNEnv), org.ID(orgName))
		if err != nil {
			return fmt.Errorf("opening the pqcaton record store: %s", recordStoreError(err))
		}
		defer st.Close()
		a, err := merge.ActiveFor(ctx, st, scopeAssets)
		switch {
		case errors.Is(err, merge.ErrNoActivePolicy):
			fmt.Fprintln(w, "activation none\nactive none")
		case err != nil:
			return mergedError(err)
		default:
			active = a.Digest
			file := a.FileSHA256
			if file == "" {
				file = "none"
			}
			fmt.Fprintf(w, "activation %d\nactive %s\nfile %s\napprover %s\nactivated_at %s\n", a.Seq, a.Digest, file, a.Approver,
				a.ActivatedAt.UTC().Format(time.RFC3339))
		}
	} else {
		if sessPath == "" {
			return fmt.Errorf("scope-status needs %s (the pqcaton record store) or a session", decision.DSNEnv)
		}
		var err error
		if active, err = invscope.PolicyFileDigest(scopeAssets); err != nil {
			return err
		}
		fmt.Fprintf(w, "active %s\n", active)
	}
	if sessPath == "" {
		return nil
	}
	lock := review.ScopeLock(sf, active)
	if lock == "" {
		lock = "none"
	}
	fmt.Fprintf(w, "session %s\nsession_id %s\nlock %s\n", sf.ScopePolicyDigestV1, sf.SessionID, lock)
	return nil
}
