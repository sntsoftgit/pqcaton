// SPDX-FileCopyrightText: 2026 S&T Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 실행 출처(이슈 #5 요구 4-h). 결과 폴더의 지금 세대 기록(.pqcaton-run)을 읽어, 결과마다 그 결과를 낸 실행을 적는다. 새로
// 수집한 파일은 이 실행이, 이어 받은 파일은 그 결과를 실제로 관측한 원래 실행이 낸 것이다. 머지는 이것으로 노드의 최근 JVM
// 실행에 빠진 배포본을 가린다. 기록이 없는 결과(외부에서 가져온 결과)에는 실행 출처를 만들지 않는다.

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/resultio"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/resultid"
)

// LinkedByRecord — 실행 출처를 누가 이었는지에 적는 값.
const LinkedByRecord = "observerun-record"

// RunSources — resultsDir의 지금 세대 기록으로 낸 실행 출처. 관측 실행이 쓴 적이 없으면(기록 파일이 없으면) nil이고, 기록은
// 있으나 이을 것이 없으면 nil이 아닌 빈 목록이다.
//
// 기록이 보증하는 결과만 잇는다. 실행이 다 끝나지 않았으면(done이 아니면) 아무것도 잇지 않는다. 노드 자리마다 적힌 파일만 보고,
// 파일의 내용 지문이 기록과 같아야 하며(실행 뒤 바뀐 파일은 그 실행의 결과가 아니다), 결과의 대상 노드가 그 자리의 노드와 같아야
// 한다. 자리에 지문이 없는 옛 기록(v0.24 무렵 맞바꾼 세대)은 무엇이 그 실행의 결과였는지 확인할 수 없어 잇지 않는다. 잇지 않은
// 것은 까닭과 함께 skipped에 싣는다.
//
// 원천 결과 식별은 lookup(상류 원장)으로 상류 적재와 같은 순서로 고른다([resultid.Resolve]). 그래야 옛 v1 행으로 이어진 결과도
// 머지의 결과 기록과 같은 식별로 이어진다. lookup이 nil이면 새 규칙(v2) 식별이다.
//
// **원장 조회가 실패하거나 원장 행과 내용이 다른 결과가 있으면 아무것도 돌려주지 않고 오류다.** 건너뛰고 나머지만 이으면 일부
// 출처만 이어진 채 성공으로 끝난다. 조회 실패는 [ErrSourceLookup]으로, 내용 충돌은 [resultid.ErrConflict]로 가린다.
func RunSources(resultsDir string, lookup resultid.Lookup) (out []merge.RunSource, skipped []string, err error) {
	b, err := os.ReadFile(filepath.Join(resultsDir, currentMark))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var m runManifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, nil, fmt.Errorf("reading the run record of %s: %w", resultsDir, err)
	}
	if m.ID == "" {
		return nil, nil, fmt.Errorf("the run record of %s has no run id", resultsDir)
	}
	if m.State != StateDone {
		return []merge.RunSource{}, []string{fmt.Sprintf("run %s is %q, not done: nothing is linked", m.ID, cmp.Or(string(m.State), "without a state"))}, nil
	}
	out = []merge.RunSource{}
	var fatal error
	started := int64(0)
	if !m.Started.IsZero() {
		started = m.Started.UnixNano()
	}
	add := func(sl runSlot, f carryFile, from string) {
		if fatal != nil {
			return
		}
		raw, err := os.ReadFile(filepath.Join(resultsDir, f.Name))
		if err != nil {
			skipped = append(skipped, f.Name+": "+err.Error())
			return
		}
		sum := sha256.Sum256(raw)
		got := hex.EncodeToString(sum[:])
		if f.SHA256 != got {
			skipped = append(skipped, f.Name+": the content differs from the run record")
			return
		}
		rs, flaws := resultio.Decode(raw)
		for _, fl := range flaws {
			skipped = append(skipped, f.Name+": "+fl.Error())
		}
		for _, r := range rs {
			node := r.GetEnvelope().GetTargetNodeId()
			if node == "" || node != sl.Node {
				skipped = append(skipped, fmt.Sprintf("%s: a result for node %q in the slot of node %q", f.Name, node, sl.Node))
				continue
			}
			id := resultid.Of(r)
			if lookup != nil {
				var err error
				if id, _, err = resultid.Resolve(r, lookup); err != nil {
					if errors.Is(err, resultid.ErrConflict) {
						fatal = fmt.Errorf("%s: %w", f.Name, err)
					} else {
						fatal = fmt.Errorf("%w (%s): %w", ErrSourceLookup, f.Name, err)
					}
					return
				}
			}
			out = append(out, merge.RunSource{RunID: m.ID, Source: merge.SourceID{HashRule: id.HashRule, Hash: id.Hash}, NodeID: node,
				FileName: f.Name, FileSHA256: got, CarriedFromRun: from, RunStartedNs: started, LinkedBy: LinkedByRecord})
		}
	}
	slot := func(sl runSlot, from string) {
		if len(sl.Files) == 0 {
			skipped = append(skipped, fmt.Sprintf("node %q (%s): the run record has no file digests (an old record), not linked", sl.Node, sl.Alias))
			return
		}
		for _, f := range sl.Files {
			add(sl, f, from)
		}
	}
	for _, sl := range m.Nodes {
		slot(sl, "")
	}
	for _, sl := range m.Carried {
		slot(sl, cmp.Or(sl.Run, m.Base))
	}
	if fatal != nil {
		return nil, nil, fatal
	}
	return out, skipped, nil
}

// ErrSourceLookup — 실행 출처를 잇다가 상류 원장에서 원천 결과를 찾지 못했다(조회 실패). 원래 오류에는 연결 정보가 섞일 수 있어
// 부르는 쪽이 분류만 적는다.
var ErrSourceLookup = errors.New("looking up a source result in the pqcota history failed")
