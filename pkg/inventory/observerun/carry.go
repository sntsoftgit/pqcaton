// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

package observerun

// 일부 관측: 고른 노드만 관측하고, 고르지 않은 노드는 지금 결과에서 이어 받아 완전한 한 세대를 만든다.
//
// **접속하는 노드와 세대에 드는 노드를 처음부터 따로 적는다.** 실행 기록의 Nodes는 인벤토리에 넣은 노드(n1, n2…)이고 점검 ·
// 관측 · 정리가 이 노드에만 붙는다. 이어 받는 노드는 Carried(c1, c2…)에 두고 인벤토리에 넣지 않는다. 별칭은 그 세대에서만
// 쓴다. 다음 실행은 노드 ID와 지난 세대의 기록에 적힌 별칭으로 그 노드의 파일을 찾는다(지난번 c2였던 노드가 이번에 n1일 수 있다).
//
// **바이트는 시작할 때 고정한다.** 이어 받을 파일을 시작할 때 실행 자리의 carry/로 복사하면서 sha256을 기록에 남긴다. 관측이
// 잘 끝나면 그 파일을 next/로 합치고 지문을 다시 견준 뒤, 새 파일과 같은 확인(노드 · 수집기 · 서명)을 거친다. 서명은 **끝날 때
// 신뢰하는 공개 키**로 본다. 키를 바꿨으면 이어 받은 결과도 통과하지 못하고 세대는 partial/로 간다.
//
// **맞바꾸기 직전에 지금 결과를 다시 견준다.** 실행 ID와, 이어 받은 노드의 파일 목록 · 내용이 시작 때와 같아야 한다. 하나라도
// 더해지거나 빠지거나 바뀌었으면 새 세대를 올리지 않는다.
//
// **노드의 출처는 실제로 관측한 실행이다.** 이어 받은 자리는 Run · At(그 노드를 관측한 실행과 그 실행이 끝난 시각)을 들고 가고,
// 다시 이어 받아도 바뀌지 않는다. 그 노드를 다시 관측하면 새 실행이 출처가 된다.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory"
)

// carryDir: 실행 자리 안에서 이어 받을 파일을 시작 때 복사해 두는 자리.
const carryDir = "carry"

// carryFile: 세대에 든 결과 파일 하나와 그 내용 지문. Name은 그 세대에서의 이름이다. 이어 받은 자리에서는 From이 지난 세대에서의
// 이름이고 SHA256은 시작 때 읽은 내용의 지문이다. 관측한 자리에서는 맞바꿀 때 받은 내용의 지문이다(From 없음).
//
// 다음 일부 관측은 이 지문으로 복사할 바이트를 견준다. 그래서 세대 사이에 results/의 파일이 다른 결과(서명이 맞는 것이라도)로
// 바뀌면, 그 바이트가 처음 관측한 실행의 출처를 물려받지 못한다. 이 칸이 없는 옛 기록은 견줄 것이 없다.
type carryFile struct {
	From   string `json:"from,omitempty"`
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// selection: StartNodes가 시작 전에 정한 것. 실행 안에서 접근 정보와 지금 결과를 다시 읽어 같은 계획이 서는지 본다.
type selection struct {
	nodes []string
	base  string // 이어 받을 결과를 낸 지금 세대의 실행 ID. 모두 골랐으면 비어 있다.
}

// carryPlan: 이어 받을 계획. from은 고르지 않은 노드마다 지난 세대의 자리(차례는 접근 정보의 차례), host는 그 노드의 지금
// 접근 정보다(운영체제로 있어야 할 결과를 정한다).
type carryPlan struct {
	base *runManifest
	from []runSlot
	host []inventory.Host
}

// StartNodes — 고른 노드만 관측한다. 고르지 않은 노드는 지금 results/의 결과를 이어 받아, 관측이 잘 끝나면 노드마다 가장 최근의
// 결과를 합친 한 세대가 지금 결과가 된다. 접근 정보의 노드를 모두 고르면 Start와 같다(지금 결과가 없어도 된다).
//
// 실행을 만들기 전에 거절하면 *RefusedError를 돌려준다(빈 선택, 접근 정보에 없는 노드, 지금 결과에 실행 기록이 없음, 이어 받을
// 결과가 없는 노드). 이미 돌고 있으면 ErrBusy다. 그 밖에는 Start와 같다.
func (r *Runner) StartNodes(window int, nodes []string) error {
	if r.cfg.LoadHosts == nil || r.cfg.CheckHosts == nil {
		return ErrConfig
	}
	if r.Running() {
		return ErrBusy
	}
	chosen := uniq(nodes)
	if len(chosen) == 0 {
		return &RefusedError{Reason: RefuseEmpty}
	}
	hosts, err := r.cfg.LoadHosts()
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", r.hostsName(), err)
	}
	_, plan, err := planCarry(r.cfg.ResultsDir, hosts, chosen, r.resultsManifest())
	if err != nil {
		return err
	}
	sel := &selection{nodes: chosen}
	if plan.base != nil {
		sel.base = plan.base.ID
	}
	return r.start(window, sel)
}

// planCarry: 고른 노드와 이어 받을 노드를 가른다. 돌려주는 hosts는 관측할(인벤토리에 넣을) 노드다. 모두 골랐으면 이어 받을 것이
// 없고 base도 보지 않는다. 계획이 서지 않으면 *RefusedError다. 이어 받을 노드는 지난 세대의 기록에 있고 **results/에 그 노드의
// 결과 파일이 있어야** 한다(기록만 남고 파일이 지워졌으면 이어 받을 것이 없다).
func planCarry(results string, hosts []inventory.Host, chosen []string, base *runManifest) ([]inventory.Host, carryPlan, error) {
	in := map[string]bool{}
	for _, h := range hosts {
		in[h.NodeID] = true
	}
	want := map[string]bool{}
	var unknown []string
	for _, n := range chosen {
		want[n] = true
		if !in[n] {
			unknown = append(unknown, n)
		}
	}
	if len(chosen) == 0 {
		return nil, carryPlan{}, &RefusedError{Reason: RefuseEmpty}
	}
	if len(unknown) > 0 {
		return nil, carryPlan{}, &RefusedError{Reason: RefuseUnknown, Nodes: unknown}
	}
	var observe, rest []inventory.Host
	for _, h := range hosts {
		if want[h.NodeID] {
			observe = append(observe, h)
		} else {
			rest = append(rest, h)
		}
	}
	if len(rest) == 0 {
		return observe, carryPlan{}, nil
	}
	if base == nil {
		return nil, carryPlan{}, &RefusedError{Reason: RefuseNoBase}
	}
	plan := carryPlan{base: base}
	var none []string
	for _, h := range rest {
		sl, ok := base.slotOf(h.NodeID)
		if ok {
			names, err := filesOf(results, sl.Alias)
			if err != nil {
				return nil, carryPlan{}, fmt.Errorf("cannot read the current results: %w", err)
			}
			ok = len(names) > 0
		}
		if !ok {
			none = append(none, h.NodeID)
			continue
		}
		plan.from = append(plan.from, sl)
		plan.host = append(plan.host, h)
	}
	if len(none) > 0 {
		return nil, carryPlan{}, &RefusedError{Reason: RefuseNotCarried, Nodes: none}
	}
	return observe, plan, nil
}

// slotOf: 이 세대에서 그 노드의 자리(관측한 자리든 이어 받은 자리든). 관측한 자리면 Run · At을 이 실행으로 채운다. Files는 그
// 세대가 기록한 이름과 지문이다.
func (m *runManifest) slotOf(node string) (runSlot, bool) {
	for _, sl := range m.Nodes {
		if sl.Node == node {
			sl.Run, sl.At = m.ID, m.Ended
			return sl, true
		}
	}
	for _, sl := range m.Carried {
		if sl.Node == node {
			return sl, true
		}
	}
	return runSlot{}, false
}

// origins: 이 세대의 노드마다 실제로 관측한 실행. 관측한 노드가 먼저, 이어 받은 노드가 뒤다.
func (m *runManifest) origins() []Origin {
	var out []Origin
	for _, sl := range m.Nodes {
		out = append(out, Origin{Node: sl.Node, Run: m.ID, At: m.Ended})
	}
	for _, sl := range m.Carried {
		out = append(out, Origin{Node: sl.Node, Run: sl.Run, At: sl.At, Carried: true})
	}
	return out
}

// aliasOf: 결과 파일 이름의 별칭과 종류(이름 끝). 결과 파일이 아니면 ok가 거짓이다.
func aliasOf(name string) (alias, kind string, ok bool) {
	for suf := range collectorOf {
		if strings.HasSuffix(name, suf) && len(name) > len(suf) {
			return strings.TrimSuffix(name, suf), suf, true
		}
	}
	return "", "", false
}

// filesOf: dir에서 그 별칭의 결과 파일(이름 차례). 숨은 파일과 일반 파일이 아닌 것은 세지 않는다.
func filesOf(dir, alias string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") || !e.Type().IsRegular() {
			continue
		}
		if a, _, ok := aliasOf(e.Name()); ok && a == alias {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// readResult: 결과 파일을 읽는 함수. 시험이 읽기 실패를 넣는다(권한으로 만든 실패는 root에서 일어나지 않는다).
var readResult = os.ReadFile

// fileDiff: 한 별칭의 파일들을 기록과 견준 결과. Extra는 기록에 없는 이름, Missing은 기록에 있는데 없는 이름, Changed는 둘 다
// 있는데 내용의 지문이 다른 이름이다(모두 이름 차례).
type fileDiff struct{ Extra, Missing, Changed []string }

func (d fileDiff) sameNames() bool { return len(d.Extra) == 0 && len(d.Missing) == 0 }

// compareFiles: dir의 names를 기록(recorded: 이름 → 지문)과 견주고, 읽은 바이트를 이름마다 돌려준다. 이어 받기와 지금 결과의
// 대조가 함께 쓰는 아래쪽 비교다. **recorded가 비면 견주지 않는다**(견줄 기록이 없다: 지문이 없는 옛 기록). 그때는 읽기만 하고
// 차이는 비어 있다. 읽지 못하면 오류다(차이로 치지 않는다).
func compareFiles(dir string, names []string, recorded map[string]string) (map[string][]byte, fileDiff, error) {
	got := map[string][]byte{}
	var d fileDiff
	for _, n := range names {
		b, err := readResult(filepath.Join(dir, n))
		if err != nil {
			return nil, fileDiff{}, fmt.Errorf("%s: %w", n, err)
		}
		got[n] = b
		if len(recorded) == 0 {
			continue
		}
		want, ok := recorded[n]
		switch {
		case !ok:
			d.Extra = append(d.Extra, n)
		case digest(b) != want:
			d.Changed = append(d.Changed, n)
		}
	}
	for n := range recorded {
		if _, ok := got[n]; !ok {
			d.Missing = append(d.Missing, n)
		}
	}
	sort.Strings(d.Extra)
	sort.Strings(d.Missing)
	sort.Strings(d.Changed)
	return got, d, nil
}

// copyCarry: 이어 받을 파일을 지금 결과에서 실행 자리의 carry/로 복사하고 지문을 남긴다. 그 노드의 결과 파일이 하나도 없으면
// 이어 받을 것이 없는 것이다.
func copyCarry(results, dir string, plan carryPlan) ([]runSlot, error) {
	cd := filepath.Join(dir, carryDir)
	if err := os.MkdirAll(cd, 0o700); err != nil {
		return nil, err
	}
	var out []runSlot
	for i, from := range plan.from {
		alias := "c" + strconv.Itoa(i+1)
		names, err := filesOf(results, from.Alias)
		if err != nil {
			return nil, fmt.Errorf("cannot read the current results: %w", err)
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("no current result to carry over for %s", from.Node)
		}
		// 지난 세대가 그 노드의 파일 이름과 지문을 기록했으면, 지금 results/의 파일이 바로 그것이어야 한다.
		recorded := map[string]string{}
		for _, f := range from.Files {
			recorded[f.Name] = f.SHA256
		}
		// 지문이 없는 옛 기록이면(recorded가 빔) 견주지 않고 그대로 복사한다.
		got, d, err := compareFiles(results, names, recorded)
		switch {
		case err != nil:
			return nil, fmt.Errorf("cannot read the current result of %s: %w", from.Node, err)
		case !d.sameNames():
			return nil, fmt.Errorf("the current results of %s are not the files run %s recorded", from.Node, plan.base.ID)
		case len(d.Changed) > 0:
			return nil, fmt.Errorf("the current result %s of %s is not the one run %s recorded", d.Changed[0], from.Node, plan.base.ID)
		}
		sl := runSlot{Alias: alias, Node: from.Node, OS: plan.host[i].OS, From: from.Alias, Run: from.Run, At: from.At}
		for _, name := range names {
			b := got[name] // 견준 바로 그 바이트를 복사한다
			_, kind, _ := aliasOf(name)
			f := carryFile{From: name, Name: alias + kind, SHA256: digest(b)}
			if err := os.WriteFile(filepath.Join(cd, f.Name), b, 0o600); err != nil {
				return nil, err
			}
			sl.Files = append(sl.Files, f)
		}
		out = append(out, sl)
	}
	return out, nil
}

// withDigests: 관측한 자리마다 그 별칭의 파일 이름과 지문(digests: 확인에 쓴 바이트의 SHA-256)을 채운 사본. 다음 일부 관측이
// 견줄 근거다.
func withDigests(slots []runSlot, digests map[string]string) []runSlot {
	out := append([]runSlot(nil), slots...)
	for i := range out {
		out[i].Files = nil
		var names []string
		for n := range digests {
			if a, _, ok := aliasOf(n); ok && a == out[i].Alias {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			out[i].Files = append(out[i].Files, carryFile{Name: n, SHA256: digests[n]})
		}
	}
	return out
}

// mergeCarry: 시작 때 복사한 파일을 next/로 합친다. 지문이 다르거나 읽지 못하면 그 까닭을 돌려준다(세대는 partial/로 간다).
func mergeCarry(dir, next string, carried []runSlot) []string {
	var bad []string
	for _, sl := range carried {
		label := sl.Node + " (carried over from run " + sl.Run + ")"
		for _, f := range sl.Files {
			b, err := os.ReadFile(filepath.Join(dir, carryDir, f.Name))
			switch {
			case err != nil:
				bad = append(bad, label+": "+f.Name+" cannot be read")
				continue
			case digest(b) != f.SHA256:
				bad = append(bad, label+": "+f.Name+" changed after the run started")
				continue
			}
			if err := os.WriteFile(filepath.Join(next, f.Name), b, 0o600); err != nil {
				bad = append(bad, label+": "+f.Name+" could not be merged ("+writeFailure(err)+")")
			}
		}
	}
	return bad
}

// baseChanged: 지금 results/가 시작 때 이어 받은 그 세대인가. 아니면 그 까닭이다.
func baseChanged(results string, m runManifest) string {
	cur := (&Runner{cfg: Config{ResultsDir: results}}).resultsManifest()
	if cur == nil {
		return "the current results no longer have a run record (they were run " + m.Base + " when this run started)"
	}
	if cur.ID != m.Base {
		return "the current results are now run " + cur.ID + ", not run " + m.Base + " this run carries over from"
	}
	for _, sl := range m.Carried {
		names, err := filesOf(results, sl.From)
		if err != nil {
			return "the current results cannot be read"
		}
		recorded := map[string]string{}
		for _, f := range sl.Files {
			recorded[f.From] = f.SHA256
		}
		// 이어 받은 자리에는 늘 시작 때 복사한 파일이 있다. 기록이 비었는데 파일이 있으면 더해진 것이다.
		if len(recorded) == 0 && len(names) > 0 {
			return "the current results of " + sl.Node + " gained or lost files after this run started"
		}
		_, d, err := compareFiles(results, names, recorded)
		switch {
		case err != nil:
			return "the current results of " + sl.Node + " cannot be read after this run started"
		case !d.sameNames():
			return "the current results of " + sl.Node + " gained or lost files after this run started"
		case len(d.Changed) > 0:
			return "the current result " + d.Changed[0] + " of " + sl.Node + " changed after this run started"
		}
	}
	return ""
}

// countFiles: 받은 결과 파일 가운데 이번에 받은 것과 이어 받은 것의 수.
func countFiles(files []string, carried []runSlot) (received, carriedFiles int) {
	c := map[string]bool{}
	for _, sl := range carried {
		c[sl.Alias] = true
	}
	for _, f := range files {
		if a, _, ok := aliasOf(f); ok && c[a] {
			carriedFiles++
		} else {
			received++
		}
	}
	return received, carriedFiles
}

// carriedNodes: 상태로 내보낼 이어 받은 노드.
func carriedNodes(slots []runSlot) []CarriedNode {
	var out []CarriedNode
	for _, sl := range slots {
		out = append(out, CarriedNode{Alias: sl.Alias, Node: sl.Node, Run: sl.Run, At: sl.At})
	}
	return out
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
