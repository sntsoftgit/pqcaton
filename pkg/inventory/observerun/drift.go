// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 지금 results/가 그것을 만든 실행의 기록과 같은가(sntsoftgit/pqcaton#2).
//
// **기록된 파일의 출처는 두 갈래다.** 맞바꿀 때 지문을 남기는 기록(이어 받기와 함께 들어옴)은 노드 자리마다 파일 이름과 지문을
// 적는다(runSlot.Files). 그 전의 옛 기록은 자리에 파일이 없고, 받은 파일의 이름 목록(runManifest.Files)만 있다. 옛 기록은 그
// 이름을 별칭으로 노드 자리에 붙이고 지문은 비운다.
//
// **자리의 Files가 비었으면 옛 기록이다.** 이 판별은 「맞바꾸는 세대의 노드마다 확인을 통과한 결과 파일이 하나 이상 있다」에
// 기댄다. 노드마다 있어야 하는 결과(Linux는 openssl · net, Windows는 cng)가 빠지면 세대가 올라가지 않으므로 이 전제는 선다.

import (
	"errors"
	"os"
	"sort"
	"strings"
)

// SourceFile — 지금 세대의 기록에 적힌 결과 파일 하나. SHA256은 서명 확인을 통과한 바이트의 지문이고, 지문이 없는 옛 기록이면
// 비어 있다.
type SourceFile struct {
	Name, Node, SHA256 string
}

// DriftState — 노드 하나의 결과가 기록과 같은가. 여러 가지가 겹치면 앞선 것 하나다:
// changed > missing > extra > unverifiable > same.
type DriftState string

const (
	// DriftChanged — 기록된 파일의 내용이 다르다(이름은 같다).
	DriftChanged DriftState = "changed"
	// DriftMissing — 기록에 있는 파일이 없다. 그 이름 자리에 보통 파일이 아닌 것(디렉터리 · 심볼릭 링크)이 있어도 없는
	// 것이다(결과 로더도 읽지 않는다).
	DriftMissing DriftState = "missing"
	// DriftExtra — 그 노드의 별칭으로 기록에 없는 파일이 있다.
	DriftExtra DriftState = "extra"
	// DriftUnverifiable — 지문이 없는 옛 기록이라 내용은 견줄 수 없다. 이름은 모두 기록과 같다.
	DriftUnverifiable DriftState = "unverifiable"
	// DriftSame — 기록과 같다(이름과 내용).
	DriftSame DriftState = "same"
)

// NodeDrift — 노드 하나의 대조. Extra · Missing · Changed는 해당 파일 이름이다(상태가 하나여도 목록은 모두 채운다).
type NodeDrift struct {
	Node                    string
	State                   DriftState
	Extra, Missing, Changed []string
}

// Drift — 지금 results/와 그 기록(실행 ID)의 대조. Nodes는 세대의 노드 차례(관측한 노드, 이어 받은 노드). Unknown은 결과 로더가
// 읽는 파일 가운데 어느 노드의 것인지 알 수 없는 것이다: 기록에 없는 별칭(old-openssl.json, n9-net.json)과, 결과 파일의
// 이름 끝 넷에 맞지 않는 이름(x.json, n1-notes.json).
type Drift struct {
	ID      string
	Nodes   []NodeDrift
	Unknown []string
}

// ErrResultsChanged — 대조하는 동안 지금 세대가 다른 실행으로 맞바뀌었다(한 번 다시 세도 그랬다). 잠시 뒤 다시 보면 된다.
var ErrResultsChanged = errors.New("the current results changed to another run while they were being compared; look again shortly")

// recordedSlots: 세대의 노드 자리(관측한 노드, 이어 받은 노드)와 자리마다 기록된 파일(이름 → 지문). 옛 기록의 자리는 이름만 있고
// 지문이 비어 있다(hashed가 거짓).
type recordedSlot struct {
	alias, node string
	files       map[string]string
	hashed      bool
}

func (m *runManifest) recordedSlots() []recordedSlot {
	var out []recordedSlot
	for _, sl := range append(append([]runSlot(nil), m.Nodes...), m.Carried...) {
		rs := recordedSlot{alias: sl.Alias, node: sl.Node, files: map[string]string{}}
		if len(sl.Files) > 0 {
			rs.hashed = true
			for _, f := range sl.Files {
				rs.files[f.Name] = f.SHA256
			}
		} else {
			for _, n := range m.Files {
				if a, _, ok := aliasOf(n); ok && a == sl.Alias {
					rs.files[n] = ""
				}
			}
		}
		out = append(out, rs)
	}
	return out
}

// sourceFiles: Source.Files(노드 차례, 그 안에서 이름 차례).
func (m *runManifest) sourceFiles() []SourceFile {
	var out []SourceFile
	for _, rs := range m.recordedSlots() {
		var names []string
		for n := range rs.files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			out = append(out, SourceFile{Name: n, Node: rs.node, SHA256: rs.files[n]})
		}
	}
	return out
}

// loaderFile: 결과 로더가 읽는 파일인가(`*.json` · `*.jsonl`, 점으로 시작하지 않는 보통 파일).
func loaderFile(e os.DirEntry) bool {
	n := e.Name()
	return !strings.HasPrefix(n, ".") && e.Type().IsRegular() && (strings.HasSuffix(n, ".json") || strings.HasSuffix(n, ".jsonl"))
}

// ResultsDrift — 지금 results/를 그 세대의 기록과 견준다. 기록이 없으면(관측을 돌린 적이 없거나 화면 밖에서 채웠으면) nil, nil이다.
// 파일을 읽지 못하면 오류다(차이로 치지 않는다).
//
// **끝에 실행 ID를 다시 읽는다.** 대조하는 동안 세대가 맞바뀌었으면 한 번 다시 세고, 그래도 바뀌면 ErrResultsChanged다. 읽기
// 오류가 났을 때도 먼저 실행 ID를 다시 읽는다: 목록을 읽은 뒤 세대가 바뀌면 앞 세대에만 있던 이름을 열다가 「파일 없음」으로
// 실패하는데, 그것은 읽기 오류가 아니라 맞바뀜이다. 실행 ID가 그대로일 때만 읽기 오류를 돌려준다. 이 재확인은 세대가 맞바뀐
// 경우만 잡는다. 같은 세대 안에서 읽는 도중에 파일이 바뀌면 결과는 「읽은 시점의 모습」이다. 잠금 없이
// results/를 쓰는 다른 프로세스까지 막지는 않는다.
func (r *Runner) ResultsDrift() (*Drift, error) {
	for try := 0; try < 2; try++ {
		m := r.resultsManifest()
		if m == nil {
			return nil, nil
		}
		d, err := driftOf(r.cfg.ResultsDir, m)
		if again := r.resultsManifest(); again == nil || again.ID != m.ID {
			continue // 맞바뀌었다: 그 사이의 결과(읽기 오류 포함)는 쓰지 않고 다시 센다
		}
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	return nil, ErrResultsChanged
}

// driftOf: 기록 m과 dir의 대조 한 번.
func driftOf(dir string, m *runManifest) (*Drift, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	slots := m.recordedSlots()
	byAlias := map[string]int{}
	for i, rs := range slots {
		byAlias[rs.alias] = i
	}
	present := make([][]string, len(slots))
	d := &Drift{ID: m.ID}
	for _, e := range ents {
		if !loaderFile(e) {
			continue
		}
		alias, _, ok := aliasOf(e.Name())
		i, known := byAlias[alias]
		if !ok || !known {
			d.Unknown = append(d.Unknown, e.Name())
			continue
		}
		present[i] = append(present[i], e.Name())
	}
	sort.Strings(d.Unknown)
	for i, rs := range slots {
		nd := NodeDrift{Node: rs.node}
		if rs.hashed {
			_, fd, err := compareFiles(dir, present[i], rs.files)
			if err != nil {
				return nil, err
			}
			nd.Extra, nd.Missing, nd.Changed = fd.Extra, fd.Missing, fd.Changed
		} else {
			// 옛 기록: 이름으로만 견준다.
			have := map[string]bool{}
			for _, n := range present[i] {
				have[n] = true
				if _, ok := rs.files[n]; !ok {
					nd.Extra = append(nd.Extra, n)
				}
			}
			for n := range rs.files {
				if !have[n] {
					nd.Missing = append(nd.Missing, n)
				}
			}
			sort.Strings(nd.Extra)
			sort.Strings(nd.Missing)
		}
		switch {
		case len(nd.Changed) > 0:
			nd.State = DriftChanged
		case len(nd.Missing) > 0:
			nd.State = DriftMissing
		case len(nd.Extra) > 0:
			nd.State = DriftExtra
		case !rs.hashed:
			nd.State = DriftUnverifiable
		default:
			nd.State = DriftSame
		}
		d.Nodes = append(d.Nodes, nd)
	}
	return d, nil
}
