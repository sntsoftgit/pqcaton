// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// CommandWait: 명령이 남은 기록을 복구할 때 대상 잠금을 기다리는 시간.
const CommandWait = 5 * time.Second

// ErrNeedOutput: 영수증이 있어야 하는 확정(원장에 쓰거나 머지 세션을 확정한다)을 표준출력으로 내려 했다.
var ErrNeedOutput = errors.New("this finalization needs -o <file>")

// OpenCommand: 파일을 바꾸는 명령이 일하기 전에 부른다. 상태 디렉토리를 열고 실행 잠금을 **기다리지
// 않고** 잡는다(서버가 쥐고 있으면 곧바로 ErrBusy). 그다음 쓸 파일의 디렉토리에서 기록 없는 준비
// 파일을 찾고, 남은 기록을 복구한다. 복구 필요가 남아 있으면 일하지 않는다.
//
// 돌려받은 State는 명령이 끝날 때 Close한다.
func OpenCommand(dir string, targets []string, opt Options) (*State, error) {
	st, err := Open(dir, opt)
	if err != nil {
		return nil, err
	}
	if err := st.AcquireRun(); err != nil {
		return nil, err
	}
	var dirs []string
	for _, t := range targets {
		if t != "" {
			dirs = append(dirs, filepath.Dir(t))
		}
	}
	if err := st.CheckOrphans(dirs); err != nil {
		st.Close()
		return nil, err
	}
	if err := st.Recover(CommandWait); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// OpenPreview: 미리 보기(-dry-run)가 OpenCommand 대신 부른다. **아무것도 쓰지 않는다**: 상태 디렉토리와 잠금 파일을 만들지 않고, 남은
// 기록을 복구하지 않는다. 검사는 OpenCommand와 같다. 남은 기록이 있으면 파일이 반쯤 바뀐 상태일 수 있으므로 ErrInProgress이고, 상태
// 디렉토리가 없으면 fs.ErrNotExist다. 실행 잠금은 잡지 않으므로 화면이 떠 있어도 된다. 대신 이미 있는 대상 잠금을 잡아 진행 중인 저장이
// 끝나기를 기다린다.
//
// 돌려받은 함수로 대상 잠금을 놓는다. 이 State로는 쓸 수 없다(실행 잠금이 없다).
func OpenPreview(dir string, targets []string, opt Options) (*State, func(), error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, err
	}
	s := newState(abs, opt)
	if err := platformCheck(s.warn); err != nil {
		return nil, nil, err
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return nil, nil, err
	}
	if err := s.checkDir(fi); err != nil {
		return nil, nil, err
	}
	if err := fsCheck(abs, s.warn); err != nil {
		return nil, nil, err
	}
	if err := s.readID(); err != nil {
		return nil, nil, err
	}
	dirs := dirsOf(targets)
	release, err := s.lockInOrder(dirs, CommandWait, s.openExistingLock)
	if err != nil {
		return nil, nil, err
	}
	check := func() error {
		if err := s.checkTree(); err != nil {
			return err
		}
		recs, err := s.Records()
		if err != nil {
			return err
		}
		if len(recs) > 0 {
			return fmt.Errorf("%w (%s)", ErrInProgress, recs[0].TxID)
		}
		return s.CheckOrphans(dirs)
	}
	if err := check(); err != nil {
		release()
		return nil, nil, err
	}
	return s, release, nil
}

// Describe: 확정 결과를 사람이 읽는 한 줄로(명령의 표준오류).
func (o Outcome) Describe() string {
	switch o.Status {
	case OutcomeAlready:
		return "already finalized with the same content; nothing was written again"
	case OutcomeSuperseded:
		by := "another session"
		if o.By != nil {
			by = fmt.Sprintf("session %s", o.By.SessionID)
		}
		return fmt.Sprintf("the outputs of this session now hold a later finalize by %s; the earlier result was not written again", by)
	}
	return "finalized"
}
