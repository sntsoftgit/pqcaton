// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Command pqcaton-scope — 자산 스코프 정책을 사람이 승인하고 배포하는 자리(설계 §1.6).
//
// **규칙을 다시 만들지 않는다.** 형식과 집행은 pqcota의 `scope.AssetPolicy`가 갖고, 여기는
// 그 위의 거버넌스만 둔다 — 계층 상속, 변경 승인, 감사 기록, 제외분 재검토.
//
//	pqcaton-scope open   <계층.csv>... [-base 현재.csv] [-org 이름] > session.json
//	  … 사람이 session.json을 편집한다 (결론 · 승인자 · 서명)
//	pqcaton-scope close  <session.json> -o asset-scope.csv [-judgments 파일] [-org 이름]
//	pqcaton-scope review <정책.csv> <results-dir> [-judgments 파일] [-org 이름]
//
// 계층은 준 순서대로 겹친다 — 조직, 환경, 노드군 순으로 준다. 같은 자산에 규칙이 여럿
// 걸리면 **뒤 계층의 것이 적용된다.**
//
// **파일이 곧 감사 기록이다.** `pqcaton-decide`와 같은 왕복이라 조작을 따로 외울 것이 없다.
// 파일 형식과 확정 관문은 `pkg/inventory/scope`에 있다 — 화면(`pqcaton-ui`)이 같은 것을 쓴다.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	discoveryv1 "github.com/randyinthedev-hash/pqcota-common/gen/pqcota/discovery/v1"
	kscope "github.com/randyinthedev-hash/pqcota-common/pkg/kernel/scope"
	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

const usage = `usage:
  pqcaton-scope open   <layer.csv>... [-base <in-force.csv>] [-org <name>]
        Stack the layers and raise a draft review session with **only the rules that changed**.
        Layers stack in the order given - pass them org, environment, node group.
        When several rules match one asset, the later layer wins

  pqcaton-scope close  <session.json> -o <asset-scope.csv> [-judgments <file>] [-org <name>] [-state-dir <dir>]
        Check the approval and write **the policy CSV (pqcota's format)** to -o.
        It takes effect when pqcaton-decide activate-scope records it as the active policy.
        An added exclude is not finalized without a conclusion - dropping an asset is auditable.
        The session, the policy (the previous one kept as .prev), the judgments and a receipt
        are written as one transaction, through the same state directory as pqcaton-ui.
        Without -o the CSV goes to stdout and nothing else is written; -judgments then is refused

  pqcaton-scope review <policy.csv> <results-dir> [-judgments <file>] [-org <name>] [-ttl <days>]
        Name the assets the policy dropped with the rule that dropped them, and list again only
        the ones whose rule has no valid approval in the ledger that close wrote: never approved,
        stale, withdrawn, or recorded by v0.44.0 or earlier, which does not say whether the rule was
        added or withdrawn. A judgment of the asset itself is not an approval of the exclusion. To
        renew approvals, open the same layers without -base (every rule comes up) and close with
        -judgments. It only lists: nothing is written. An exclusion is not a permanent exemption

  To work through a screen instead, use pqcaton-ui - same files, same gate.`

// 제외 승인의 기본 유효기간. 넘으면 「빼 둔 사이 달라졌을 수 있다」로 다시 올린다.
const defaultTTLDays = 180

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	sub, args := os.Args[1], os.Args[2:]

	fs := flag.NewFlagSet(sub, flag.ExitOnError)
	base := fs.String("base", "", "the policy CSV in force. Given this, only changed rules come up for review")
	judgments := fs.String("judgments", "", "file to append judgments to (JSONL, append-only)")
	orgName := fs.String("org", "local", "organization the policy and judgments are bound to")
	ttlDays := fs.Int("ttl", defaultTTLDays, "how long an exclusion approval stays valid (days)")
	out := fs.String("o", "", "close: file to write the finalized policy CSV to (needed with -judgments)")
	stateDir := fs.String("state-dir", "", "close -o: state directory (default: .pqcaton next to the session file). Use the one pqcaton-ui uses")

	// 위치 인자를 먼저 걷고 나머지를 플래그로 넘긴다 - pqcaton-decide와 같은 규칙이다.
	var pos, flags []string
	for i := 0; i < len(args); i++ {
		if strings.HasPrefix(args[i], "-") {
			flags = append(flags, args[i:]...)
			break
		}
		pos = append(pos, args[i])
	}
	if err := fs.Parse(flags); err != nil {
		os.Exit(2)
	}

	var err error
	switch sub {
	case "open":
		if len(pos) < 1 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		err = open(pos, *base, *orgName)
	case "close":
		if len(pos) < 1 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		err = closeSession(pos[0], *judgments, *orgName, *out, *stateDir)
	case "review":
		if len(pos) < 2 {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
		err = review(pos[0], pos[1], *judgments, *orgName, int64(*ttlDays)*24*3600)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "❌", err)
		os.Exit(1)
	}
}

// ── open ───────────────────────────────────────────────────────────────────

func open(layerPaths []string, basePath, orgName string) error {
	if _, err := org.Parse(orgName); err != nil {
		return err
	}
	var layers []scope.Layer
	for _, p := range layerPaths {
		rules, err := scope.LoadPolicyFile(p)
		if err != nil {
			return err
		}
		layers = append(layers, scope.Layer{Name: layerName(p), Rules: rules.Rules})
	}
	var basePolicy *kscope.AssetPolicy
	if basePath != "" {
		var err error
		if basePolicy, err = scope.LoadPolicyFile(basePath); err != nil {
			return err
		}
	}

	sf := scope.NewSession(layers, basePolicy, orgName)
	fmt.Fprintf(os.Stderr, "%d layers · %d policy rules · %d changes (%d need a recorded reason)\n",
		len(layers), len(sf.Merged), len(sf.Changes), sf.AuditedCount())
	if len(sf.Changes) == 0 {
		fmt.Fprintln(os.Stderr, "no rules changed - nothing to approve")
	}
	return write(sf)
}

// ── close ──────────────────────────────────────────────────────────────────

func closeSession(path, judgmentPath, orgName, out, stateDir string) error {
	if out != "" {
		return closeToFile(path, judgmentPath, orgName, out, stateDir)
	}
	// **원장과 표준출력은 한 트랜잭션으로 묶이지 않는다.** 원장에 쓰려면 -o로 파일에 낸다.
	if judgmentPath != "" {
		return fmt.Errorf("%w: the ledger and stdout cannot be written as one transaction - pass -o asset-scope.csv", store.ErrNeedOutput)
	}
	sf, err := scope.LoadSession(path)
	if err != nil {
		return err
	}
	// **관문은 scope.Finalize 하나다.** 화면도 같은 것을 쓴다 — 관문이 둘이면 언젠가 한쪽만
	// 고쳐지고, 그날 화면과 명령의 확정이 어긋난다.
	res, err := scope.Finalize(sf, orgName)
	if err != nil {
		return err
	}
	for layer, n := range res.Batched {
		fmt.Fprintf(os.Stderr, "layer %s: %d judged in one batch\n", layer, n)
	}
	fmt.Fprintf(os.Stderr, "finalized (stdout only, no ledger, no receipt): %d rules — `pqcaton-decide activate-scope -candidate` takes only a policy written with -o\n",
		len(res.Policy.Rules))
	return scope.WriteCSV(os.Stdout, res.Policy)
}

// closeToFile — **M1이 보장하는 확정의 길이다.** 세션 · 정책 CSV(앞 판은 .prev) · 판정 원장 · 영수증이
// 한 트랜잭션이고, 화면과 같은 상태 디렉토리와 같은 잠금을 쓴다.
func closeToFile(path, judgmentPath, orgName, out, stateDir string) error {
	if stateDir == "" {
		stateDir = store.DefaultDir(path)
	}
	targets := []string{path, out}
	withJudg := judgmentPath != ""
	if withJudg {
		targets = append(targets, judgmentPath)
	}
	st, err := store.OpenCommand(stateDir, targets, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	sf, err := scope.LoadSession(path)
	if err != nil {
		return err
	}
	// 확정은 세션 ID로 한 번만 일어난다. 옛 빌드가 연 세션에는 없다.
	if sf.SessionID == "" {
		return fmt.Errorf("this session records no session_id - it was raised by an older build. " +
			"raise it again (`pqcaton-scope open`) so a finalize can be recognized when it is repeated")
	}
	payload, err := scope.PayloadSHA256(sf, orgName, withJudg)
	if err != nil {
		return err
	}
	id := store.Identity{Kind: "scope", Org: orgName, SessionID: sf.SessionID}
	var written scope.Output
	res, err := st.FinalizeChecked(id, targets, store.Check{}, payload, store.CommandWait, func() (store.Parts, error) {
		sf, err := scope.LoadSession(path)
		if err != nil {
			return store.Parts{}, err
		}
		o, err := scope.Outputs(sf, orgName, withJudg, time.Now().Unix())
		if err != nil {
			return store.Parts{}, err
		}
		p, err := scope.PayloadSHA256(sf, orgName, withJudg)
		if err != nil {
			return store.Parts{}, err
		}
		written = o
		parts := store.Parts{PayloadSHA256: p, Replace: []store.Change{
			{Path: path, Content: o.Session}, {Path: out, Content: o.Policy, Backup: true}}}
		if withJudg && len(o.Judgments) > 0 {
			parts.Append = []store.Addition{{Path: judgmentPath, Data: o.Judgments}}
		}
		return parts, nil
	})
	if err != nil {
		return err
	}
	if res.Status != store.OutcomeDone {
		fmt.Fprintln(os.Stderr, res.Describe())
		return nil
	}
	for layer, n := range written.Result.Batched {
		fmt.Fprintf(os.Stderr, "layer %s: %d judged in one batch\n", layer, n)
	}
	if withJudg {
		fmt.Fprintf(os.Stderr, "%d records appended to %s (append-only)\n", written.Judged, judgmentPath)
	}
	fmt.Fprintf(os.Stderr, "finalized: %d rules written to %s — not in force yet. Activate it with:\n  %s\n",
		len(written.Result.Policy.Rules), out, activateCommand(out, path, orgName, stateDir))
	return nil
}

// activateCommand — 확정한 정책을 활성화하는 명령. 그대로 붙여 넣어 실행할 수 있게 값을 셸에 맞게 인용한다. 활성화는 확정과 같은 상태
// 디렉토리의 영수증을 찾으므로, 기본 자리가 아니면 그것도 적는다.
func activateCommand(out, session, orgName, stateDir string) string {
	c := "pqcaton-decide activate-scope -candidate " + shellQuote(out) + " -scope-session " + shellQuote(session) + " -org " + shellQuote(orgName)
	if stateDir != store.DefaultDir(session) {
		c += " -state-dir " + shellQuote(stateDir)
	}
	return c
}

// shellQuote — POSIX 셸이 한 단어로 읽는 꼴. 뜻이 있는 글자가 없으면 그대로 두고, 있으면 작은따옴표로 감싼다.
func shellQuote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:@%+=,", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ── review ─────────────────────────────────────────────────────────────────

func review(policyPath, dir, judgmentPath, orgName string, ttl int64) error {
	p, err := scope.LoadPolicyFile(policyPath)
	if err != nil {
		return err
	}
	results, err := loadResults(dir)
	if err != nil {
		return err
	}

	// **화면과 같은 계산이다.** 따로 계산하면 화면에서 본 「안 보고 있는 것」과 여기 세는
	// 것이 어긋난다.
	ex, err := scope.ExcludedFromResults(p, results)
	if err != nil {
		return err
	}

	var prior []decision.Judgment
	if judgmentPath != "" {
		store, err := decision.NewFileJudgmentStore(org.ID(orgName), judgmentPath)
		if err != nil {
			return err
		}
		saved, err := store.All()
		if err != nil {
			return err
		}
		for _, j := range saved {
			prior = append(prior, *j)
		}
	}

	need := scope.Review(ex, prior, time.Now().Unix(), ttl)

	fmt.Fprintf(os.Stderr, "%d results · %d assets dropped by the policy · %d to look at again\n",
		len(results), len(ex), len(need))
	if len(ex) > 0 && len(need) == 0 {
		fmt.Fprintln(os.Stderr, "things were dropped, but every approval is still valid")
	}
	// **뺀 것을 이름으로 낸다.** pqcota는 수만 세지만, 사고 뒤에 답하려면 이름이 있어야 한다.
	for _, e := range ex {
		fmt.Fprintf(os.Stderr, "   dropped: %s (%s) by %s\n", e.Subject(), evidenceOrUnknown(e.Evidence), e.Rule)
	}
	// **왜 다시 보라는지 알린다.** JSON에는 코드가 담기므로(화면이 그 말로 그린다),
	// 사람이 읽는 줄은 여기서 낸다.
	for _, n := range need {
		fmt.Fprintf(os.Stderr, "   look again: %s — %s\n", n.Subject(), scope.EnglishReason(n.Reason))
	}
	return write(need)
}

func evidenceOrUnknown(s string) string {
	if s == "" {
		return "reason unknown"
	}
	return s
}

// ── 공통 ───────────────────────────────────────────────────────────────────

// loadResults — 노드들이 낸 CollectionResult JSON을 읽는다.
func loadResults(dir string) ([]*discoveryv1.CollectionResult, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	var out []*discoveryv1.CollectionResult
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		res := &discoveryv1.CollectionResult{}
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(raw, res); err != nil {
			// **한 파일이 깨졌다고 전부 멈추지 않는다.** 다만 알리지 않고 넘기지도 않는다 —
			// 빠진 노드를 모르면 "관측 안 됨"과 "못 읽음"이 뒤섞인다.
			fmt.Fprintf(os.Stderr, "   skipped (unreadable): %s — %v\n", filepath.Base(p), err)
			continue
		}
		out = append(out, res)
	}
	return out, nil
}

// layerName — 계층 이름은 파일 이름에서 온다. `prod.csv` → `prod`.
func layerName(path string) string {
	b := filepath.Base(path)
	return strings.TrimSuffix(b, filepath.Ext(b))
}

func write(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
