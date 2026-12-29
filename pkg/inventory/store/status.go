// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package store

// 복구 상태 보기. **읽기만 한다.** 복구 필요는 자동으로 고치지 않으므로, 운영자가 무엇이 어긋났는지
// 보고 판단할 재료를 낸다(-recover-status). 일반 --force는 두지 않는다.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
)

// 항목 판정.
const (
	VerdictDone     = "done"
	VerdictPending  = "pending"
	VerdictPartial  = "partial"
	VerdictMismatch = "mismatch"
)

// ItemStatus: 항목 하나의 지금 상태.
type ItemStatus struct {
	Item
	AbsPath string `json:"abs_path"`
	Current string `json:"current"`
	Size    int64  `json:"size"`
	// AbsPrepared: 준비 파일(이 항목에 쓰려던 내용)의 전체 경로. 복구 절차가 이 파일을 대상 자리에 둔다. 준비 파일이 없는
	// 항목(지우기)이면 비어 있고 PreparedPresent · PreparedMatches는 거짓이다.
	AbsPrepared     string `json:"abs_prepared"`
	PreparedPresent bool   `json:"prepared_present"`
	PreparedMatches bool   `json:"prepared_matches"`
	Verdict         string `json:"verdict"`
}

// RecordStatus: 남은 기록 하나.
type RecordStatus struct {
	Record *Record      `json:"record"`
	Items  []ItemStatus `json:"items"`
}

// 기록을 읽지 못한 까닭.
const (
	// UnreadableNotJSON: 내용을 기록으로 해석할 수 없다.
	UnreadableNotJSON = "not_json"
	// UnreadableFormat: 이 판이 모르는 기록 형식이다.
	UnreadableFormat = "unknown_format"
	// UnreadableName: 파일 이름과 기록 안의 TxID가 다르거나 TxID의 모양이 아니다.
	UnreadableName = "name_mismatch"
	// UnreadableContent: JSON이고 형식 번호도 맞지만 상태 · 항목 · 경로 · 해시 · 길이가 이 도구가 쓰는 꼴이 아니다.
	UnreadableContent = "invalid_content"
	// UnreadableFile: 파일을 열지 않았거나 열지 못했다(링크 · 소유자 · 권한 · 읽기 오류).
	UnreadableFile = "file"
)

// UnreadableRecord: 읽지 못한 기록 하나. **내용은 담지 않는다.** 해석 오류의 원문에도 내용이 섞이므로 싣지 않는다.
type UnreadableRecord struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// SHA256: 파일 내용의 해시. 내용을 읽지 못했으면(UnreadableFile) 비어 있다.
	SHA256 string `json:"sha256"`
	Reason string `json:"reason"`
	Why    string `json:"why"`

	err error
}

// ErrUnreadableRecords: 읽지 못한 기록이 있다. Status가 이 오류와 **함께 채운 보고서**를 돌려준다.
var ErrUnreadableRecords = errors.New("transaction records could not be read")

// UnreadableError: 읽지 못한 기록들. ErrUnreadableRecords와 기록마다의 원인(ErrDamaged · ErrUnsafeFile)으로 가린다.
type UnreadableError struct{ Records []UnreadableRecord }

func (e *UnreadableError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d %s; no save or recovery runs while they are there", len(e.Records), ErrUnreadableRecords)
	for _, r := range e.Records {
		sum := r.SHA256
		if sum == "" {
			sum = "not read"
		}
		fmt.Fprintf(&b, "\n  %s: %s (%d bytes, sha256 %s)", r.Path, r.Why, r.Size, sum)
	}
	b.WriteString("\n  Nothing was changed. Keep a copy of these files.")
	return b.String()
}

func (e *UnreadableError) Unwrap() []error {
	out := []error{ErrUnreadableRecords}
	for _, r := range e.Records {
		out = append(out, r.err)
	}
	return out
}

// Report: 상태 디렉토리의 복구 상태.
type Report struct {
	StateDir string         `json:"state_dir"`
	StateID  string         `json:"state_id"`
	Taken    time.Time      `json:"taken"`
	Records  []RecordStatus `json:"records"`
	// Unreadable: 읽지 못한 기록. 비어 있지 않으면 Records가 비었어도 「남은 기록이 없다」가 아니다.
	Unreadable []UnreadableRecord `json:"unreadable"`
}

// Status: 남은 기록마다 파일의 지금 해시와 기대 해시, 준비 파일이 있는지를 모은다.
//
// 읽지 못한 기록이 있으면 읽은 기록의 상태와 Unreadable을 모두 채운 보고서를 *UnreadableError(errors.Is로
// ErrUnreadableRecords)와 함께 돌려준다. 오류 없이 돌려주면 Unreadable을 모르는 호출자가 「남은 기록이 없다」로 보인다.
// 다른 오류면 보고서는 완전하지 않다.
func (s *State) Status() (Report, error) {
	rep := Report{StateDir: s.Dir, StateID: s.ID, Taken: time.Now().UTC(), Unreadable: []UnreadableRecord{}}
	recs, bad, err := s.scanRecords()
	if err != nil {
		return rep, err
	}
	rep.Unreadable = append(rep.Unreadable, bad...)
	for _, r := range recs {
		rs := RecordStatus{Record: r}
		for _, it := range r.Items {
			st, err := s.itemStatus(it)
			if err != nil {
				return rep, err
			}
			rs.Items = append(rs.Items, st)
		}
		rep.Records = append(rep.Records, rs)
	}
	if len(bad) > 0 {
		return rep, &UnreadableError{Records: bad}
	}
	return rep, nil
}

func (s *State) itemStatus(it Item) (ItemStatus, error) {
	st := ItemStatus{Item: it, AbsPath: s.abs(it.Path)}
	cur, size, err := currentHash(st.AbsPath)
	if err != nil {
		return st, err
	}
	st.Current, st.Size = cur, size
	// 지우기에는 준비 파일이 없다. 빈 경로를 풀면 상태 디렉토리의 부모를 가리킨다.
	if it.Prepared != "" {
		st.AbsPrepared = s.abs(it.Prepared)
		prep, size, err := currentHash(st.AbsPrepared)
		if err != nil {
			return st, err
		}
		st.PreparedPresent = prep != ""
		st.PreparedMatches = prep == it.After && (it.Kind != ItemAppend || size == it.Length)
		if prep == it.After && !st.PreparedMatches {
			// 준비 파일은 그대로인데 기록의 길이가 다르다. 원장이 아직 그대로여도 복구가 이 항목에서 멈춘다.
			st.Verdict = VerdictMismatch
			return st, nil
		}
	}
	if it.Kind != ItemAppend {
		switch cur {
		case it.After:
			st.Verdict = VerdictDone
		case it.Before:
			st.Verdict = VerdictPending
		default:
			st.Verdict = VerdictMismatch
		}
		return st, nil
	}
	st.Verdict, err = s.appendVerdict(it, st.AbsPath)
	return st, err
}

func (s *State) appendVerdict(it Item, path string) (string, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		if it.BaseSize == 0 {
			return VerdictPending, nil
		}
		return VerdictMismatch, nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	// 기록의 길이를 믿고 메모리를 잡지 않는다. 파일이 그만큼 있을 때만 읽는다.
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if it.BaseSize < 0 || fi.Size() < it.BaseSize {
		return VerdictMismatch, nil
	}
	prefix := make([]byte, it.BaseSize)
	if _, err := io.ReadFull(f, prefix); err != nil {
		return VerdictMismatch, nil
	}
	if Sum(prefix) != it.BaseHash {
		return VerdictMismatch, nil
	}
	tail, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	switch n := int64(len(tail)); {
	case n == it.Length && Sum(tail) == it.After:
		return VerdictDone, nil
	case n == 0:
		return VerdictPending, nil
	case n < it.Length:
		chunk, err := os.ReadFile(s.abs(it.Prepared))
		if err == nil && Sum(chunk) == it.After && int64(len(chunk)) == it.Length && bytes.Equal(tail, chunk[:n]) {
			return VerdictPartial, nil
		}
	}
	return VerdictMismatch, nil
}

// Diagnostics: 진단 묶음(복구 상태의 JSON). ExportDiagnostics와 화면의 내려받기가 같은 것을 낸다.
// 읽지 못한 기록은 묶음의 unreadable에 담기므로 오류로 돌려주지 않는다.
func (s *State) Diagnostics() ([]byte, error) {
	rep, err := s.Status()
	if err != nil && !errors.Is(err, ErrUnreadableRecords) {
		return nil, err
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// ExportDiagnostics: 복구 상태를 JSON으로 내보낸다. 0600으로 새로 만들고, 있는 파일은 덮지 않는다.
// 내용에는 경로와 해시만 있고 파일 내용은 없다.
func (s *State) ExportDiagnostics(path string) error {
	b, err := s.Diagnostics()
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, filePerm)
	if err != nil {
		return err
	}
	if err := f.Chmod(filePerm); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
