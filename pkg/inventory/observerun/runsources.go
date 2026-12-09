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

// RunSources — resultsDir의 지금 세대 기록으로 낸 실행 출처. 관측 실행이 쓴 적이 없으면(기록 파일이 없으면) nil이다.
// 기록에 적힌 파일이 없거나 내용 지문이 다르면(이어 받은 파일) 그 파일은 잇지 않고 skipped에 싣는다.
func RunSources(resultsDir string) (out []merge.RunSource, skipped []string, err error) {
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
	started := int64(0)
	if !m.Started.IsZero() {
		started = m.Started.UnixNano()
	}
	add := func(name, wantSHA, from string) {
		raw, err := os.ReadFile(filepath.Join(resultsDir, name))
		if err != nil {
			skipped = append(skipped, name+": "+err.Error())
			return
		}
		sum := sha256.Sum256(raw)
		got := hex.EncodeToString(sum[:])
		if wantSHA != "" && wantSHA != got {
			skipped = append(skipped, name+": the content differs from the run record")
			return
		}
		rs, flaws := resultio.Decode(raw)
		for _, f := range flaws {
			skipped = append(skipped, name+": "+f.Error())
		}
		for _, r := range rs {
			node := r.GetEnvelope().GetTargetNodeId()
			if node == "" {
				continue
			}
			id := resultid.Of(r)
			out = append(out, merge.RunSource{RunID: m.ID, Source: merge.SourceID{HashRule: id.HashRule, Hash: id.Hash}, NodeID: node,
				FileName: name, FileSHA256: got, CarriedFromRun: from, RunStartedNs: started, LinkedBy: LinkedByRecord})
		}
	}
	for _, name := range m.Files {
		add(name, "", "")
	}
	for _, sl := range m.Carried {
		for _, f := range sl.Files {
			add(f.Name, f.SHA256, cmp.Or(sl.Run, m.Base))
		}
	}
	return out, skipped, nil
}
