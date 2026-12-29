// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// leftMove: 계획을 새 이름으로 옮기다(create 뒤 remove) at번째 항목 앞에서 멈춘 상태 디렉토리.
func leftMove(t *testing.T, w world, at string) (*State, string) {
	t.Helper()
	s := w.open(t, (&stopAt{point: FaultApply, path: at}).hook)
	to := filepath.Join(w.data, "plan.T1.json")
	if _, err := s.MoveChecked(Identity{Kind: "archive", Org: "local", SessionID: "a"},
		[]Move{{From: w.plan, To: to}}, Check{}, time.Second); !errors.Is(err, errStop) {
		t.Fatalf("MoveChecked: %v, want the injected stop", err)
	}
	s.Close()
	return w.open(t, nil), to
}

func itemOf(t *testing.T, rep Report, kind string) ItemStatus {
	t.Helper()
	for _, r := range rep.Records {
		for _, it := range r.Items {
			if it.Kind == kind {
				return it
			}
		}
	}
	t.Fatalf("no %s item in %+v", kind, rep.Records)
	return ItemStatus{}
}

// IC-W65: 지우는 저장이 남아도 상태와 진단을 읽는다. 지우기 항목은 준비 파일을 읽지 않고, 판정이 apply와 같다(없음 done · 적용 전
// 해시 pending · 그 밖 mismatch). 같은 기록의 만들기 항목도 함께 나온다.
func TestStatusOfALeftRemoval(t *testing.T) {
	cases := []struct {
		name, at       string
		touch          func(t *testing.T, w world)
		remove, create string
		recovers       bool
	}{
		{"before anything is applied", "0", nil, VerdictPending, VerdictPending, true},
		{"the new name is made, the old file is still there", "1", nil, VerdictPending, VerdictDone, true},
		{"the old file is gone", "1", func(t *testing.T, w world) {
			if err := os.Remove(w.plan); err != nil {
				t.Fatal(err)
			}
		}, VerdictDone, VerdictDone, true},
		{"the old file was changed outside", "1", func(t *testing.T, w world) {
			if err := os.WriteFile(w.plan, []byte("someone else\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, VerdictMismatch, VerdictDone, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			s, to := leftMove(t, w, c.at)
			if c.touch != nil {
				c.touch(t, w)
			}
			rep, err := s.Status()
			if err != nil {
				t.Fatalf("Status: %v", err)
			}
			rm, cr := itemOf(t, rep, ItemRemove), itemOf(t, rep, ItemCreate)
			if rm.Verdict != c.remove || cr.Verdict != c.create {
				t.Errorf("verdicts: remove %q, create %q; want %q, %q", rm.Verdict, cr.Verdict, c.remove, c.create)
			}
			if rm.AbsPath != w.plan || rm.AbsPrepared != "" || rm.PreparedPresent || rm.PreparedMatches {
				t.Errorf("a removal has no prepared copy, got %+v", rm)
			}
			if cr.AbsPath != to || cr.AbsPrepared == "" || cr.PreparedPresent != (c.create == VerdictPending) {
				t.Errorf("the create item = %+v", cr)
			}
			if b, err := s.Diagnostics(); err != nil || !strings.Contains(string(b), `"verdict": "`+c.remove+`"`) {
				t.Errorf("Diagnostics: %v\n%s", err, b)
			}
			// 판정은 복구가 실제로 하는 일과 같다.
			if err := s.Recover(time.Second); (err == nil) != c.recovers || (!c.recovers && !errors.Is(err, ErrNeedsRecovery)) {
				t.Errorf("Recover: %v, want recovered = %v", err, c.recovers)
			}
		})
	}

	// 멈춘 자리가 지우기 바로 뒤여도(FaultDone) 읽는다.
	w := newWorld(t)
	s := w.open(t, (&stopAt{point: FaultDone}).hook)
	if err := s.Do(Tx{Kind: "archive", Org: "local", SessionID: "a", Remove: []string{w.plan}}, time.Second); !errors.Is(err, errStop) {
		t.Fatalf("Do: %v, want the injected stop", err)
	}
	if rep, err := s.Status(); err != nil || itemOf(t, rep, ItemRemove).Verdict != VerdictDone {
		t.Errorf("after the removal: %+v, %v", rep.Records, err)
	}
}

// IC-W66: 읽지 못한 기록이 있어도 상태와 진단은 그 기록의 경로 · 크기 · 해시 · 까닭과 읽은 기록의 상태를 함께 준다. 기록의 내용은 담지
// 않는다. 읽은 기록이 하나도 없어도 「남은 기록이 없다」로 끝나지 않고, 저장과 복구는 그대로 막히며 파일을 바꾸지 않는다.
func TestStatusWithUnreadableRecords(t *testing.T) {
	const secret = "zz-content-of-the-record"
	other := strings.Repeat("ab", 16)
	cases := []struct {
		name, body, reason string
		mode               os.FileMode
		cause              error
	}{
		{"cut short", "{", UnreadableNotJSON, 0o600, ErrDamaged},
		{"empty", "", UnreadableNotJSON, 0o600, ErrDamaged},
		{"a value of the wrong type", `{"format":1,"created":"` + secret + `"}`, UnreadableNotJSON, 0o600, ErrDamaged},
		{"another format", `{"format":99,"kind":"` + secret + `"}`, UnreadableFormat, 0o600, ErrDamaged},
		{"another transaction id", `{"format":1,"txid":"` + secret + `"}`, UnreadableName, 0o600, ErrDamaged},
		{"open to other users", "{", UnreadableFile, 0o644, ErrUnsafeFile},
	}
	for _, c := range cases {
		for _, alone := range []bool{false, true} {
			name := c.name + ", next to a readable record"
			if alone {
				name = c.name + ", alone"
			}
			t.Run(name, func(t *testing.T) {
				w := newWorld(t)
				s, _ := leftMove(t, w, "0")
				txns, err := filepath.Glob(filepath.Join(w.stateDir, txnDir, "*.json"))
				if err != nil || len(txns) != 1 {
					t.Fatalf("records = %v, %v", txns, err)
				}
				bad := filepath.Join(w.stateDir, txnDir, other+".json")
				if alone {
					bad = txns[0]
				}
				if err := os.WriteFile(bad, []byte(c.body), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(bad, c.mode); err != nil {
					t.Fatal(err)
				}

				rep, err := s.Status()
				var ue *UnreadableError
				if !errors.Is(err, ErrUnreadableRecords) || !errors.Is(err, c.cause) || !errors.As(err, &ue) {
					t.Fatalf("Status: %v, want ErrUnreadableRecords and %v", err, c.cause)
				}
				if len(rep.Unreadable) != 1 || len(ue.Records) != 1 {
					t.Fatalf("unreadable = %+v", rep.Unreadable)
				}
				sum := Sum([]byte(c.body))
				if c.reason == UnreadableFile {
					sum = ""
				}
				if u := rep.Unreadable[0]; u.Path != bad || u.Size != int64(len(c.body)) || u.SHA256 != sum || u.Reason != c.reason || u.Why == "" {
					t.Errorf("unreadable = %+v, want %s, %d bytes, %q, %s", u, bad, len(c.body), sum, c.reason)
				}
				if want := 1; !alone && (len(rep.Records) != want || itemOf(t, rep, ItemRemove).Verdict != VerdictPending) {
					t.Errorf("the readable record is not in the report: %+v", rep.Records)
				}
				if alone && len(rep.Records) != 0 {
					t.Errorf("records = %+v, want none", rep.Records)
				}
				if !strings.Contains(err.Error(), bad) || !strings.Contains(err.Error(), sum) {
					t.Errorf("the error does not name the record: %v", err)
				}

				diag, err := s.Diagnostics()
				if err != nil {
					t.Fatalf("Diagnostics: %v", err)
				}
				var back Report
				if err := json.Unmarshal(diag, &back); err != nil || len(back.Unreadable) != 1 || back.Unreadable[0].Reason != c.reason ||
					len(back.Records) != len(rep.Records) {
					t.Errorf("the diagnostics do not carry the same: %v\n%s", err, diag)
				}
				if strings.Contains(string(diag), secret) || strings.Contains(ue.Error(), secret) {
					t.Errorf("the content of the record is shown:\n%s\n%v", diag, ue)
				}
				out := filepath.Join(t.TempDir(), "diag.json")
				if err := s.ExportDiagnostics(out); err != nil {
					t.Errorf("ExportDiagnostics: %v", err)
				}

				// 저장과 복구는 그대로 막힌다. 읽을 수 있는 기록도 적용하지 않는다.
				if err := s.Recover(time.Second); !errors.Is(err, c.cause) {
					t.Errorf("Recover: %v, want %v", err, c.cause)
				}
				if err := s.Do(Tx{Kind: "x", Org: "local", Replace: []Change{{Path: w.session, Content: []byte(sessV2)}}}, time.Second); !errors.Is(err, c.cause) {
					t.Errorf("Do: %v, want %v", err, c.cause)
				}
				if read(t, w.plan) != planV1 || read(t, w.session) != sessV1 || read(t, bad) != c.body {
					t.Error("a file was changed")
				}
			})
		}
	}

	// 남은 기록이 없으면 unreadable은 빈 목록이다(없는 칸이 아니다).
	s := newWorld(t).open(t, nil)
	if b, err := s.Diagnostics(); err != nil || !strings.Contains(string(b), `"unreadable": []`) {
		t.Errorf("Diagnostics of a clean state: %v\n%s", err, b)
	}
}

// leftFinalize: 확정 하나를 PREPARED로 남긴다. 원장 추가의 절반이 쓰인 채일 수 있다.
func leftFinalize(t *testing.T, w world, stop stopAt) (*State, string) {
	t.Helper()
	s := w.open(t, stop.hook)
	if err := s.Do(w.tx(), time.Second); !errors.Is(err, errStop) {
		t.Fatalf("Do: %v, want the injected stop", err)
	}
	s.Close()
	recs, err := filepath.Glob(filepath.Join(w.stateDir, txnDir, "*.json"))
	if err != nil || len(recs) != 1 {
		t.Fatalf("records = %v, %v", recs, err)
	}
	return w.open(t, nil), recs[0]
}

// IC-W67: JSON은 맞지만 값이 손상된 기록도 읽지 못한 기록이다. 상태 · 항목 종류 · 경로 · 준비 파일 · 해시 · 길이가 저장이 쓰는 꼴이 아니면
// 진단은 값 없이 까닭만 주고, 복구는 **앞선 정상 기록도 적용하지 않는다.** 비정상 종료하지 않는다.
func TestStatusOfARecordWithDamagedValues(t *testing.T) {
	const secret = "zz-content-of-the-record"
	item := func(kind string, edit func(it *Item)) func(r *Record) {
		return func(r *Record) {
			for i := range r.Items {
				if r.Items[i].Kind == kind {
					edit(&r.Items[i])
					return
				}
			}
			panic("no " + kind)
		}
	}
	cases := map[string]func(r *Record){
		"an unknown state":                     func(r *Record) { r.State = secret },
		"no state":                             func(r *Record) { r.State = "" },
		"no items":                             func(r *Record) { r.Items, r.Prepared = nil, nil },
		"an unknown kind":                      item(ItemReplace, func(it *Item) { it.Kind = secret }),
		"no path":                              item(ItemReplace, func(it *Item) { it.Path = "" }),
		"a path out of the workspace":          item(ItemReplace, func(it *Item) { it.Path = "../" + secret }),
		"a hash before that is not one":        item(ItemReplace, func(it *Item) { it.Before = secret }),
		"a hash after that is not one":         item(ItemReplace, func(it *Item) { it.After = secret }),
		"no hash after":                        item(ItemCreate, func(it *Item) { it.After = "" }),
		"no prepared copy":                     item(ItemCreate, func(it *Item) { it.Prepared = "" }),
		"a prepared copy that is another file": item(ItemReplace, func(it *Item) { it.Prepared = it.Path }),
		"a removal with a prepared copy":       item(ItemCreate, func(it *Item) { it.Kind = ItemRemove }),
		"a create with a hash before":          item(ItemCreate, func(it *Item) { it.Before = it.After }),
		"an append with a hash before":         item(ItemAppend, func(it *Item) { it.Before = it.After }),
		"items out of order":                   func(r *Record) { r.Items = reversed(r.Items); r.Prepared = reversed(r.Prepared) },
		"the same file twice": func(r *Record) {
			r.Items = append(r.Items, Item{Kind: ItemRemove, Path: r.Items[1].Path, Before: r.Items[1].After})
		},
		"a backup of something else": item(ItemBackup, func(it *Item) { it.After = Sum([]byte(secret)) }),
		"a backup without its replacement": func(r *Record) {
			r.Items = append(r.Items[:1:1], r.Items[2:]...)
			r.Prepared = append(r.Prepared[:1:1], r.Prepared[2:]...)
		},
		"an append of zero bytes with a hash":   item(ItemAppend, func(it *Item) { it.Length = 0 }),
		"a base size of zero with a hash":       item(ItemAppend, func(it *Item) { it.BaseSize = 0 }),
		"a negative base size":                  item(ItemAppend, func(it *Item) { it.BaseSize = -1 }),
		"a negative length":                     item(ItemAppend, func(it *Item) { it.Length = -1 }),
		"a ledger hash that is not one":         item(ItemAppend, func(it *Item) { it.BaseHash = secret }),
		"a length on a replacement":             item(ItemReplace, func(it *Item) { it.BaseSize = 1 }),
		"a prepared list with another file":     func(r *Record) { r.Prepared[0] = "session.json" },
		"a prepared list with one file more":    func(r *Record) { r.Prepared = append(r.Prepared, "session.json") },
		"PREPARING, with another file to clean": func(r *Record) { r.State, r.Prepared[0] = statePreparing, "session.json" },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			s, good := leftFinalize(t, w, stopAt{point: FaultApply, path: "0"})
			var r Record
			if err := json.Unmarshal([]byte(read(t, good)), &r); err != nil {
				t.Fatal(err)
			}
			// 정상 기록보다 뒤에 만들어진 기록. 고치지 않으면 그대로 읽힌다(아래에서 확인).
			id := strings.Repeat("ab", 16)
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(strings.ReplaceAll(string(b), r.TxID, id)), &r); err != nil {
				t.Fatal(err)
			}
			r.Created = r.Created.Add(time.Hour)
			bad := filepath.Join(w.stateDir, txnDir, id+".json")
			put := func() {
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(bad, b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			put()
			if recs, err := s.Records(); err != nil || len(recs) != 2 {
				t.Fatalf("before the damage: %d records, %v", len(recs), err)
			}
			edit(&r)
			put()

			rep, err := s.Status()
			if !errors.Is(err, ErrUnreadableRecords) || !errors.Is(err, ErrDamaged) {
				t.Fatalf("Status: %v, want ErrUnreadableRecords and ErrDamaged", err)
			}
			if len(rep.Records) != 1 || len(rep.Unreadable) != 1 || rep.Unreadable[0].Path != bad ||
				rep.Unreadable[0].Reason != UnreadableContent || rep.Unreadable[0].SHA256 != Sum([]byte(read(t, bad))) {
				t.Errorf("report = %d records, unreadable %+v", len(rep.Records), rep.Unreadable)
			}
			diag, derr := s.Diagnostics()
			if derr != nil || strings.Contains(string(diag), secret) || strings.Contains(err.Error(), secret) {
				t.Errorf("Diagnostics: %v; the content must not be shown:\n%s\n%v", derr, diag, err)
			}
			if err := s.Recover(time.Second); !errors.Is(err, ErrDamaged) {
				t.Errorf("Recover: %v, want ErrDamaged", err)
			}
			if err := s.Do(Tx{Kind: "x", Org: "local", Replace: []Change{{Path: w.session, Content: []byte("x")}}}, time.Second); !errors.Is(err, ErrDamaged) {
				t.Errorf("Do: %v, want ErrDamaged", err)
			}
			same(t, w.snapshot(t), before)
			if _, err := os.Stat(good); err != nil {
				t.Errorf("the readable record is gone: %v", err)
			}

			// 손상된 기록을 옮기면 남은 정상 기록은 끝까지 간다.
			if err := os.Remove(bad); err != nil {
				t.Fatal(err)
			}
			if err := s.Recover(time.Second); err != nil {
				t.Fatalf("Recover without the damaged record: %v", err)
			}
			same(t, w.snapshot(t), after)
		})
	}
}

// IC-W68: 원장 추가의 길이가 꼴은 맞지만 실제와 다르면(기준 길이가 파일보다 큼 · 추가분 길이가 준비 파일과 다름) 진단은 mismatch이고
// 복구는 복구 필요로 멈춘다. 기록의 길이만큼 메모리를 잡거나 준비 파일 밖을 읽지 않는다.
func TestStatusOfWrongLedgerLengths(t *testing.T) {
	cases := map[string]func(it *Item){
		"a base size beyond the file":          func(it *Item) { it.BaseSize = 1 << 60 },
		"a length beyond the prepared entry":   func(it *Item) { it.Length = 1 << 60 },
		"a length shorter than what is there":  func(it *Item) { it.Length = 1 },
		"a base size inside the ledger before": func(it *Item) { it.BaseSize = 1 },
	}
	stops := []struct {
		name, extra string
		stop        stopAt
	}{
		{"nothing appended yet", "", stopAt{point: FaultApply, path: "0"}},
		{"half appended", "", stopAt{point: FaultAppendHalf}},
		{"more bytes than the entry", strings.Repeat("more\n", 40), stopAt{point: FaultAppendHalf}},
	}
	for name, edit := range cases {
		for _, at := range stops {
			t.Run(name+", "+at.name, func(t *testing.T) {
				w := newWorld(t)
				s, rec := leftFinalize(t, w, at.stop)
				var r Record
				if err := json.Unmarshal([]byte(read(t, rec)), &r); err != nil {
					t.Fatal(err)
				}
				for i := range r.Items {
					if r.Items[i].Kind == ItemAppend {
						edit(&r.Items[i])
					}
				}
				b, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(rec, b, 0o600); err != nil {
					t.Fatal(err)
				}
				ledger := read(t, w.ledger) + at.extra
				if err := os.WriteFile(w.ledger, []byte(ledger), 0o600); err != nil {
					t.Fatal(err)
				}
				rep, err := s.Status()
				if err != nil {
					t.Fatalf("Status: %v", err)
				}
				it := itemOf(t, rep, ItemAppend)
				if it.Verdict != VerdictMismatch {
					t.Errorf("verdict = %q, want %q", it.Verdict, VerdictMismatch)
				}
				if want := it.Length == int64(len(ledgerAdd)); it.PreparedMatches != want {
					t.Errorf("prepared_matches = %v, want %v", it.PreparedMatches, want)
				}
				if err := s.Recover(time.Second); !errors.Is(err, ErrNeedsRecovery) {
					t.Errorf("Recover: %v, want ErrNeedsRecovery", err)
				}
				if read(t, w.ledger) != ledger {
					t.Error("the ledger was changed")
				}
			})
		}
	}
}

func reversed[T any](in []T) []T {
	out := slices.Clone(in)
	slices.Reverse(out)
	return out
}

// IC-W69: 손상된 이동 기록이 파일을 잃게 하지 않는다. 지우기가 만들기보다 앞서거나 만들기에 적용 전 해시가 있으면, 옮길 자리에 다른 파일이
// 있어도 원본을 지우지 않고 그 파일을 덮어쓰지 않는다. 고치지 않은 기록은 같은 자리에서 복구 필요로 멈추고 역시 둘 다 남는다.
func TestADamagedMoveLosesNoFile(t *testing.T) {
	const taken = "someone else's\n"
	cases := map[string]struct {
		edit func(r *Record)
		want error
	}{
		"as written":             {func(*Record) {}, ErrNeedsRecovery},
		"the removal is first":   {func(r *Record) { r.Items = reversed(r.Items) }, ErrDamaged},
		"a hash before the move": {func(r *Record) { r.Items[0].Before = Sum([]byte(taken)) }, ErrDamaged},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			s, to := leftMove(t, w, "0")
			recs, err := filepath.Glob(filepath.Join(w.stateDir, txnDir, "*.json"))
			if err != nil || len(recs) != 1 {
				t.Fatalf("records = %v, %v", recs, err)
			}
			var r Record
			if err := json.Unmarshal([]byte(read(t, recs[0])), &r); err != nil {
				t.Fatal(err)
			}
			c.edit(&r)
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(recs[0], b, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(to, []byte(taken), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Status(); errors.Is(err, ErrUnreadableRecords) != (c.want == ErrDamaged) {
				t.Errorf("Status: %v", err)
			}
			if err := s.Recover(time.Second); !errors.Is(err, c.want) {
				t.Errorf("Recover: %v, want %v", err, c.want)
			}
			if read(t, w.plan) != planV1 || read(t, to) != taken {
				t.Errorf("the original = %q, the destination = %q", read(t, w.plan), read(t, to))
			}
		})
	}
}

// IC-W70: 다시 읽을 때 손상으로 볼 기록은 처음부터 쓰지 않는다. 한 파일을 두 항목이 바꾸는 저장은 아무것도 쓰지 않고 거절하고, 바꿀 것이
// 없는 저장도 거절한다. 빈 추가와 한 파일을 두 이름으로 옮기는 저장은 앞 판처럼 된다.
func TestASaveWritesOnlyRecordsItCanRead(t *testing.T) {
	w := newWorld(t)
	s := w.open(t, nil)
	err := s.Do(Tx{Kind: "x", Org: "local", Replace: []Change{{Path: w.plan, Content: []byte(planV2)}}, Remove: []string{w.plan}}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "same file") {
		t.Errorf("replace and remove of one file: %v, want a refusal", err)
	}
	if err := s.Do(Tx{Kind: "x", Org: "local"}, time.Second); err == nil {
		t.Error("an empty save was accepted")
	}
	same(t, w.snapshot(t), before)
	w.clean(t, s)
	s.Close()

	s = w.open(t, (&stopAt{point: FaultApply, path: "0"}).hook)
	if err := s.Do(Tx{Kind: "x", Org: "local", Append: []Addition{{Path: w.ledger}}}, time.Second); !errors.Is(err, errStop) {
		t.Fatalf("Do: %v, want the injected stop", err)
	}
	s.Close()
	s = w.open(t, nil)
	if rep, err := s.Status(); err != nil || itemOf(t, rep, ItemAppend).Verdict != VerdictDone {
		t.Errorf("an append of nothing: %+v, %v", rep.Records, err)
	}
	if err := s.Recover(time.Second); err != nil {
		t.Errorf("Recover: %v", err)
	}
	same(t, w.snapshot(t), before)
	w.clean(t, s)

	one, two := filepath.Join(w.data, "one.json"), filepath.Join(w.data, "two.json")
	if _, err := s.MoveChecked(Identity{Kind: "archive", Org: "local", SessionID: "a"},
		[]Move{{From: w.plan, To: one}, {From: w.plan, To: two}}, Check{}, time.Second); err != nil {
		t.Errorf("one file moved to two names: %v", err)
	}
	if read(t, one) != planV1 || read(t, two) != planV1 || read(t, w.plan) != "<absent>" {
		t.Error("the move did not finish")
	}
	w.clean(t, s)
}
