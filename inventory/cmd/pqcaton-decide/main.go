// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Command pqcaton-decide — 리뷰 큐를 사람이 판정하고 확정하는 자리.
//
// 대조 엔진은 정답을 주지 않는다. 판정 대상을 구조화해 사람에게 넘기고, **확정은 사람이
// 한다**(규정서 §3.1). 그 「사람이 하는 자리」를 파일 왕복으로 연다.
//
//	pqcaton-decide open  <declaration.json> -results <results-dir> [-org 이름] > session.json
//	pqcaton-decide open  <declaration.csv> [이-기계에-붙일-이름] [-org 이름] > session.json
//	pqcaton-decide open  <declaration.json> -merged [-org 이름] > session.json
//	  … 사람이 session.json을 편집한다 (결론 · 승인자 · 서명)
//	pqcaton-decide close <session.json> -o plan.json [-judgments 파일] [-org 이름]
//	pqcaton-decide delta <judgments.jsonl> <declaration.csv> [node]
//	pqcaton-decide delta <judgments.jsonl> <declaration.json> -merged
//
// **파일이 곧 감사 기록이다.** 대화형으로 물어보면 무엇을 근거로 무엇을 정했는지가 화면에서
// 사라진다 — 편집한 파일이 그대로 남는 편이 낫다. 화면(`pqcaton-ui`)도 이 파일을 읽고 쓴다.
//
// 파일 형식과 확정 관문은 `pkg/inventory/review`에 있다 — 명령과 화면이 같은 것을 쓴다.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/randyinthedev-hash/pqcota-common/pkg/org"
	"github.com/randyinthedev-hash/pqcota-inventory/pkg/inventory/declaration"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decision"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/localscan"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/review"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/rulesetround"
	invscope "github.com/sntsoftgit/pqcaton/pkg/inventory/scope"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/store"
)

const usage = `usage:
  pqcaton-decide open  <declaration.json> -results <results-dir> [-org <name>]
        Reconcile **observations pqcota collected** against the declaration and raise a
        draft review session. This is the path for many nodes, and it is the same
        computation the reconciliation screen shows

  pqcaton-decide open  <declaration.csv> [label-for-this-machine] [-org <name>]
        **Scan this machine**, reconcile against the declaration and raise a draft
        review session (a shortcut, for trying it out).

  pqcaton-decide open  <declaration.json> -merged [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
        Reconcile **the merge** (what pqcaton-report -merged shows) against the declaration
        and raise a draft review session. The session records the merge version, the
        declaration digest, the processing conditions and the nodes, and counts the reasons
        an item could not be confirmed and the removals on it in its basis. Both stores are
        only read (PQCOTA_DSN, PQCATON_DSN); absorbing is pqcaton-decide absorb. Refused
        together with -results or a label for this machine

  Every open path takes -view to also print the reconciliation as a table.
        The second argument is a **label** put on the result, not the thing observed -
        to observe another node, run pqcota's collector there and gather the results
        with pqcaton-report. Without /proc (non-Linux) this refuses

  pqcaton-decide close <session.json> -o <plan.json> [-scope-assets <csv>] [-judgments <file>] [-org <name>] [-state-dir <dir>]
        Check the judgments and write the finalized plan to -o. The session, the plan
        (the previous one kept as .prev), the judgments (-judgments, audit record) and a
        receipt are written as one transaction, through the same state directory as
        pqcaton-ui. Finalizing the same session again writes nothing.
        Without -o the plan goes to stdout and nothing else is written; -judgments then
        is refused, as the ledger and stdout cannot be one transaction.
        Give -scope-assets the same file the session was opened with: close reads it again and
        refuses unless it matches the policy recorded in the session (no -scope-assets means
        "no policy", which a session opened with a policy file does not match). A session file
        that records no policy is refused; open a new one.
        For a session opened with -merged the policy is the active one (activate-scope), and -scope-assets, if
        given, is only checked against it. Such a session also needs -decl <declaration.json> (and -upstream-org if used):
        close rebuilds the merge, read-only, and refuses unless the declaration digest, the merge
        version, the processing conditions and the nodes match the session and no observation in
        the pqcota history is left unabsorbed; it says whether to rereview or absorb first

  pqcaton-decide new-round <old-session.json> -decl <declaration.json> -results <results-dir> -o <new-session.json>
        [-report <file>] [-scope-assets <csv>] [-org <name>] [-state-dir <dir>]
        Open a **ruleset change round**: the old session was judged under another upstream ruleset, so it
        cannot be finalized as it is. The results are reconciled again under the current rules into a new
        session with a new id; earlier conclusions and plan fields go only into "previous" (reference
        values) and the current ones stay empty, so each item has to be judged again. A change report is
        written beside the new session (or at -report). If -o is the old session file, the old bytes are
        moved to an archive next to it first. All of this and a round marker are one transaction, through
        the same state directory as pqcaton-ui; the same round is opened only once

  pqcaton-decide new-round <old-session.json> -decl <declaration.json> -merged -o <new-session.json>
        [-report <file>] [-scope-assets <csv>] [-org <name>] [-upstream-org <name>] [-state-dir <dir>]
        Change the input of a session opened from a results folder to **the merge** (as open -merged) in a
        new round, under the same upstream ruleset, the same asset-scope policy and the same organization.
        The conclusions are not carried even where the evidence looks the same, because the merge counts
        its basis by another rule: they go only into "previous". The report, the archive and the one
        transaction are as above. Refused if the session is already opened from the merge, or an observation
        in the pqcota history is left unabsorbed. A session opened by scanning this machine is refused too:
        it records the label given to the machine, not an organization. Both stores are only read

  pqcaton-decide baseline <session.json> -decl <declaration.json> -results <results-dir> [-scope-assets <csv>]
        [-org <name>] [-upstream-org <name>] [-state-dir <dir>]
        Adopt the current asset-scope policy as the **baseline** for a session made before v0.26.0 (it records
        no policy). A new round rebuilt from the results opens; earlier conclusions go only into "previous".
        The pqcota history (PQCOTA_DSN) is always reconciled first: every node's latest snapshot must match
        this policy, within 10 seconds in all, or nothing is written. A session can take a baseline round
        only once

  pqcaton-decide activate-scope -candidate <asset-scope.csv> -scope-session <scope-session.json>
        [-org <name>] [-state-dir <dir>] [-dry-run]
        Make the policy finalized in an asset scope session the **active policy** of the organization, in the
        pqcaton record store (PQCATON_DSN). The merge applies it from then on to every record, including
        observations absorbed earlier; nothing has to be loaded or collected again. Who approved it is the
        reviewer of that session. A candidate or session that is not exactly what was finalized is refused.
        Sessions opened from the merge under another policy need a rereview. If the file is the active one
        already, nothing is written. -dry-run checks the same and writes nothing

  pqcaton-decide activate-scope -adopt <scope-assets.csv> -operator <name> [-org <name>] [-dry-run]
  pqcaton-decide activate-scope -adopt-none -operator <name> [-org <name>] [-dry-run]
        Record the policy in use, or that there is none, as the first activation of an organization. Until then
        the commands that show or judge what is managed in the merge stop; absorb, reprocess and the exclusion
        and restore commands work. Refused once another policy is active

  pqcaton-decide scope-status [<session.json>] [-scope-assets <csv>] [-org <name>]
        Print the active policy (its activation number, digest, file fingerprint, who approved it and when) from
        the record store (PQCATON_DSN). With a session, also the session's digest and id, and the policy lock
        (none, baseline, unactivated), one per line. Without PQCATON_DSN the policy is the -scope-assets file

  pqcaton-decide absorb <declaration.json> [-results <results-dir>] [-org <name>] [-upstream-org <name>]
        Absorb the observations of every node in the pqcota history (PQCOTA_DSN) that links to the
        declaration (by name, observed_as, or the host names its results carry) into the pqcaton
        record store (PQCATON_DSN), which the merged report reads (pqcaton-report -merged). Every asset is
        recorded whatever policy the observation was loaded under, and the asset-scope policy is applied
        when the merge is read; policy files given here are accepted and not used. Each node's line counts
        newly absorbed, already absorbed and not reproduced observations, with the reasons; an observation
        that was not reproduced (another ruleset, or loaded without sources) is kept as a record. The
        originals of observations absorbed before v0.40.0 are filled in from the history and reprocessed
        With -results, the run record an observation run left in that folder links each result to the run
        that observed it, so the merge can tell a JVM deployment missing from the node's latest run

  pqcaton-decide reprocess [-dry-run] [-org <name>] [-upstream-org <name>]
        Process the observations absorbed before v0.44.0 again, without a policy, from the originals kept in
        the pqcaton record store (PQCATON_DSN), so that a policy change applies to them as well. Run it once for
        each organization after prepare-store: until then the merge can be read, but a session opened from it
        cannot be finalized. Nothing already recorded is changed, and one run is one commit; running it
        again writes only what is missing. -dry-run writes nothing and counts the observations that can be
        reprocessed, need absorb first, or can no longer be; with PQCOTA_DSN set it also looks in the history

  pqcaton-decide prepare-store [-org <name>]
        Create the tables of the pqcaton record store (PQCATON_DSN) that are missing, and absorb nothing. Run
        it once when installing and after each upgrade; it also converts the tables of an earlier release, which
        that release can then no longer use. Without the rights to create them it prints the
        statements for the table owner to run. Do not use absorb for this: it also absorbs, and an
        observation absorbed without being reproduced can no longer be excluded

  pqcaton-decide exclude-observation <observation> -dry-run [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
  pqcaton-decide exclude-observation <observation> -confirm <fingerprint> -operator <name> -reason <text>
        [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
        Exclude one observation of the pqcota history from absorbing, when it was
        loaded under another ruleset and cannot be processed, so that it no longer blocks
        finalizing. Refused if it can be absorbed or already is. -scope-assets is accepted and not used. -dry-run
        writes nothing: for each result it shows whether a result already absorbed covers it, and a
        fingerprint of that. -confirm records the exclusion only if the fingerprint is still the same. Items
        that nothing covers are shown as not confirmed. The exclusion is kept in the reports and changes the
        merge version, so sessions opened from the merge need a rereview. It is not a removal of an item

  pqcaton-decide restore-history [-dry-run] [-allow-before-retention] [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
        Restore the pqcota history (PQCOTA_DSN, an account that can write) from the originals the pqcaton record
        store (PQCATON_DSN) kept when it absorbed them, after the history was lost. Each node's observations are
        restored in their original order with their observation keys; pqcota numbers them again, and the record
        store keeps the pairs so the merge, absorb and exclusions keep using the original numbers. Observations
        without a kept original (loaded without sources, absorbed before v0.40.0, excluded) are left out and
        listed with the reason. Running it again continues where it stopped. At the end it checks that every
        restored observation is in the history with its key and snapshot, in order, and that nothing of those
        nodes is left unabsorbed. -dry-run lists what would be restored and left out, and writes nothing.
        -allow-before-retention also restores observations older than a retention cut of the history

  pqcaton-decide cancel-exclusion <exclusion> -operator <name> -reason <text> [-org <name>]
        Cancel an exclusion by its number. The exclusion stays on record. If the observation is still in the
        pqcota history, it blocks finalizing again until it is absorbed

  pqcaton-decide remove-item asset <node> <runtime> <component> -decl <declaration.json> -operator <name> -reason <text>
        [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
  pqcaton-decide remove-item edge <key> -decl <declaration.json> -operator <name> -reason <text>
        [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
        Remove one item of the merge, as the screen does: it no longer counts as managed, over the evidence seen
        now; evidence collected later shows it again. An edge is given by its key as pqcaton-report -merged
        prints it. Use it after cancel-removal for an item that still has to go. Changes the merge version

  pqcaton-decide cancel-removal <removal> -operator <name> -reason <text> [-org <name>]
        Cancel a removal by its number. The removal stays on record and its item shows again. An old edge removal
        that v0.41.0 could not move to the current edge key holds its items and blocks finalizing until it is
        cancelled (pqcaton-report -merged lists them). Changes the merge version

  pqcaton-decide rereview <session.json> -decl <declaration.json> [-o <new-session.json>] [-scope-assets <csv>]
        [-org <name>] [-upstream-org <name>] [-state-dir <dir>]
        Reconcile the merge again for a session opened with -merged, keeping its id. An item whose
        basis is unchanged keeps its conclusion and plan fields; a changed or new item does not (earlier
        values go to "previous"). A policy conclusion is kept only if the policy's items are the same and
        all unchanged. If the declaration changed, every conclusion goes to "previous". Anything changed
        removes the signature. Written as one transaction through the state directory; the replaced
        bytes are kept as .prev. Without -o the session file itself is rewritten

  pqcaton-decide delta <judgments.jsonl> <declaration> [node] [-org <name>] [-results <dir>]
  pqcaton-decide delta <judgments.jsonl> <declaration.json> -merged [-scope-assets <csv>] [-org <name>] [-upstream-org <name>]
        Compare recorded judgments against the current observation and pick out
        **only those whose basis changed**. Give it the same input as open, or the
        basis will not line up: judgments closed from a session opened with -merged
        need -merged here too (the merge counts more in its basis), and judgments from
        a results folder or this machine need the same without -merged. The ledger
        records which rule each judgment was counted with, and delta stops when the
        judgments it would compare were counted with another rule than the session.
        After new-round -merged, delta -merged can compare once the new session is finalized
        into the ledger

  Edit what open emits, then feed it to close. If any mandatory item has an empty
  conclusion, or the signature is missing, close does not finalize and says why.`

func main() {
	// 아래 넷은 인자 없이 부를 수 있다. 나머지 명령의 모자란 인자는 아래 need가 본다.
	if len(os.Args) < 2 || (len(os.Args) < 3 && !slices.Contains([]string{"prepare-store", "reprocess", "scope-status", "activate-scope"}, os.Args[1])) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	sub, args := os.Args[1], os.Args[2:]

	fs := flag.NewFlagSet(sub, flag.ExitOnError)
	judgments := fs.String("judgments", "", "file to append judgments to (JSONL, append-only)")
	results := fs.String("results", "", "directory of collected results. Given this, **this machine is not scanned** and those results are reconciled instead (declaration is JSON)")
	scopeAssets := fs.String("scope-assets", "", "asset-scope policy (scope-assets.csv) for a results folder or this machine: give the SAME file pqcota-ingest was given, or the snapshot fingerprints will not match the central history and the plan's evidence cannot be traced back. For the merge it does not choose the policy: it is only checked against the active one (activate-scope)")
	view := fs.Bool("view", false, "also print the reconciliation as a table (the session still goes to stdout)")
	orgName := fs.String("org", "local", "organization the reconciliation and judgments are bound to")
	out := fs.String("o", "", "close: file to write the finalized plan to (needed with -judgments); rereview: where to write the session (default: the session file)")
	stateDir := fs.String("state-dir", "", "close -o, new-round, rereview, activate-scope: state directory (default: .pqcaton next to the session file). Use the one pqcaton-ui uses")
	declPath := fs.String("decl", "", "new-round, rereview, remove-item, close of a merged session: declaration (declaration.json) to reconcile against")
	reportPath := fs.String("report", "", "new-round: where to write the change report (default: beside the new session)")
	adopt := fs.String("adopt", "", "activate-scope: adopt this asset-scope policy (scope-assets.csv) as the first active policy of the organization")
	adoptNone := fs.Bool("adopt-none", false, "activate-scope: record that the organization uses no asset-scope policy, as its first activation")
	candidate := fs.String("candidate", "", "activate-scope: the policy finalized on the asset scope screen (asset-scope.csv)")
	scopeSession := fs.String("scope-session", "", "activate-scope: the asset scope session that finalized -candidate")
	_ = fs.Bool("verify-upstream", false, "baseline: accepted for compatibility; the pqcota history reconciliation always runs (PQCOTA_DSN)")
	confirmIngest := fs.Bool("confirm-ingest", false, "baseline: no longer supported (an operator statement does not replace the pqcota history reconciliation)")
	upstreamOrg := fs.String("upstream-org", "", "baseline, absorb, exclude-observation, restore-history, reprocess, remove-item, open -merged, new-round -merged, rereview, close of a merged session: organization in the pqcota history; must be -org (the default), any other value is refused before the lookup")
	merged := fs.Bool("merged", false, "open, new-round, delta: reconcile the merge (pqcaton-report -merged) instead of a results folder or this machine")
	dry := fs.Bool("dry-run", false, "activate-scope: check what would be activated; write nothing. exclude-observation: show what would be recorded; write nothing. restore-history: list what would be restored; write nothing. reprocess: count what would be reprocessed; write nothing")
	allowBeforeRetention := fs.Bool("allow-before-retention", false, "restore-history: also restore observations older than a retention cut of the pqcota history")
	operator := fs.String("operator", "", "activate-scope -adopt, exclude-observation, cancel-exclusion, remove-item, cancel-removal: who decides")
	reason := fs.String("reason", "", "exclude-observation, cancel-exclusion, remove-item, cancel-removal: why")
	confirm := fs.String("confirm", "", "exclude-observation: the fingerprint -dry-run printed")
	// 위치 인자를 먼저 걷고 나머지를 플래그로 넘긴다 - 순서를 사람이 외우지 않게.
	var pos []string
	var flags []string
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
	need := func(n int) {
		if len(pos) < n {
			fmt.Fprintln(os.Stderr, usage)
			os.Exit(2)
		}
	}

	if *merged && sub != "open" && sub != "new-round" && sub != "delta" {
		fmt.Fprintln(os.Stderr, "❌ -merged is for open, new-round and delta only; rereview and close read it from the session")
		os.Exit(2)
	}
	var err error
	switch sub {
	case "open":
		need(1)
		if *merged {
			err = openMerged(pos, *results, *orgName, *upstreamOrg, *scopeAssets, *view)
			break
		}
		node := localscan.DefaultNode
		if len(pos) > 1 {
			node = pos[1]
		}
		err = open(pos[0], node, *orgName, *results, *scopeAssets, *view)
	case "close":
		need(1)
		err = closeSession(pos[0], *judgments, *orgName, *out, *stateDir, *scopeAssets, *declPath, *upstreamOrg)
	case "new-round":
		need(1)
		if *merged {
			err = newRoundMerged(pos[0], *declPath, *results, *scopeAssets, *orgName, *upstreamOrg, *out, *reportPath, *stateDir)
			break
		}
		err = newRound(pos[0], *declPath, *results, *scopeAssets, *orgName, *out, *reportPath, *stateDir)
	case "baseline":
		need(1)
		// -upstream-org는 비었거나 -org와 같아야 한다(reconcileUpstream이 조회 전에 본다)
		err = baselineRound(pos[0], *declPath, *results, *scopeAssets, *orgName, *stateDir, *upstreamOrg, *confirmIngest)
	case "activate-scope":
		err = activateScope(os.Stdout, activateArgs{candidate: *candidate, scopeSession: *scopeSession, adopt: *adopt, adoptNone: *adoptNone,
			operator: *operator, orgName: *orgName, stateDir: *stateDir, dry: *dry,
			old: len(pos) > 0 || *declPath != "" || *results != "" || *scopeAssets != "" || *confirmIngest})
	case "scope-status":
		sess := ""
		if len(pos) > 0 {
			sess = pos[0]
		}
		err = scopeStatus(os.Stdout, sess, *scopeAssets, *orgName)
	case "rereview":
		need(1)
		err = rereview(pos[0], *declPath, *out, *orgName, *upstreamOrg, *scopeAssets, *stateDir)
	case "absorb":
		need(1)
		err = absorbWith(os.Stdout, pos[0], pos[1:], *orgName, *upstreamOrg, *results)
	case "prepare-store":
		err = prepareStore(os.Stdout, *orgName)
	case "reprocess":
		err = reprocess(os.Stdout, *orgName, *upstreamOrg, *dry)
	case "exclude-observation":
		need(1)
		err = excludeObservation(os.Stdout, excludeArgs{seq: pos[0], policies: pos[1:], scopeAssets: *scopeAssets, orgName: *orgName,
			upstreamOrg: *upstreamOrg, operator: *operator, reason: *reason, confirm: *confirm, dry: *dry})
	case "restore-history":
		err = restoreHistory(os.Stdout, *orgName, *upstreamOrg, *scopeAssets, *allowBeforeRetention, *dry)
	case "cancel-exclusion":
		need(1)
		err = cancelExclusion(os.Stdout, pos[0], *orgName, *operator, *reason)
	case "remove-item":
		need(2)
		err = removeItem(os.Stdout, removeArgs{kind: pos[0], key: pos[1:], declPath: *declPath, scopeAssets: *scopeAssets,
			orgName: *orgName, upstreamOrg: *upstreamOrg, operator: *operator, reason: *reason})
	case "cancel-removal":
		need(1)
		err = cancelRemoval(os.Stdout, pos[0], *orgName, *operator, *reason)
	case "delta":
		need(2)
		if *merged {
			err = deltaMerged(pos, *results, *orgName, *upstreamOrg, *scopeAssets)
			break
		}
		node := localscan.DefaultNode
		if len(pos) > 2 {
			node = pos[2]
		}
		declPath, orgName, resultsDir, scopeAssets := pos[1], *orgName, *results, *scopeAssets
		err = delta(pos[0], orgName, func() (review.Session, error) {
			sf, _, err := session(declPath, node, orgName, resultsDir, scopeAssets)
			return sf, err
		})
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

// open - 대조해서 리뷰 세션을 낸다.
func open(declPath, node, orgName, resultsDir, scopeAssets string, view bool) error {
	sf, recs, err := session(declPath, node, orgName, resultsDir, scopeAssets)
	if err != nil {
		return err
	}
	// **표는 표준오류로 낸다.** 세션 JSON이 표준출력으로 나가므로 섞이면 파이프가 깨진다.
	if view {
		fmt.Fprint(os.Stderr, "\n", reconcile.RenderView(recs), "\n")
	}
	fmt.Fprintf(os.Stderr, "%d to review (%d mandatory) · %d policies · %d auto-pass candidates\n",
		len(sf.Items), countMandatory(sf.Items), len(sf.PolicyDecisions), len(sf.Autopass))
	return write(sf)
}

// session - 지금 이 기계를 관측해 선언과 대조하고 리뷰 세션을 만든다.
//
// **open과 delta가 같은 함수를 쓴다.** 근거 해시가 이 결과에서 나오므로, 두 곳이 어긋나면
// 델타 리뷰가 "바뀌지 않은 것"을 바뀌었다고 부른다.
// session — 리뷰 세션과 **그것을 만든 대조 결과**를 함께 낸다.
//
// 세션에는 리뷰 대상만 담기므로(자동통과는 이름만), `-view`가 대조 전체를 표로 보이려면
// 원본이 필요하다.
func session(declPath, node, orgName, resultsDir, scopeAssets string) (review.Session, []reconcile.Reconciled, error) {
	if resultsDir != "" {
		return sessionFromResults(declPath, orgName, resultsDir, scopeAssets)
	}
	var sf review.Session
	// **대조도 조직에 묶인다.** 엔진이 조직을 들고, 다른 조직의 자산이 섞이면 대조하지
	// 않고 중단한다 - 섞인 채로 돌면 오류가 아니라 그럴듯한 결과가 나온다.
	eng, err := reconcile.For(org.ID(orgName))
	if err != nil {
		return sf, nil, err
	}
	// **같은 정책을 건다.** 전에는 이 갈래가 -scope-assets를 받고도 쓰지 않아, 같은 정책 파일을
	// 주고도 결과 파일 경로와 다른 관리 상태를 냈다. 플래그가 무시되는 것보다 나쁘다 - 무시되면
	// 아무 일도 안 일어나지만, 이쪽은 틀린 값이 나온다.
	policy, err := review.LoadAssetPolicy(scopeAssets)
	if err != nil {
		return sf, nil, err
	}
	// **이 기계를 스캔한다.** 노드 이름은 결과에 붙이는 이름표일 뿐이고, /proc을 못 열면
	// 중단한다 - 그 상태로 대조하면 「못 본 것」이 「없는 것」으로 읽힌다.
	scan, err := localscan.Scan(node, policy)
	if err != nil {
		return sf, nil, err
	}
	for _, w := range scan.Warnings {
		fmt.Fprintln(os.Stderr, "⚠", w)
	}
	snap := scan.Snapshot
	f, err := os.Open(declPath)
	if err != nil {
		return sf, nil, err
	}
	defer f.Close()
	decl, err := declaration.ImportCSV(f)
	if err != nil {
		return sf, nil, fmt.Errorf("reading the declaration: %w", err)
	}
	declared, err := eng.AssetsFromResults(decl)
	if err != nil {
		return sf, nil, fmt.Errorf("declared assets: %w", err)
	}

	recs, err := eng.Reconcile(declared, eng.AssetsFromSnapshot(snap),
		eng.ExcludedFromSnapshotAs(scan.All, snap.NodeID, policy), reconcile.NodeGaps{snap.NodeID: reconcile.GapLayers(snap)})
	if err != nil {
		return sf, nil, err
	}
	autopass, queue := reconcile.BuildReviewQueue(recs)

	sf = review.Session{Note: review.Note, Scope: node, PolicyDecisions: map[string]string{},
		RulesetVersion: review.RulesetVersion, SessionID: review.NewSessionID(),
		// 스캔에 건 그 정책의 지문. close가 다시 읽은 정책과 견준다.
		ScopePolicyDigestV1: invscope.PolicyDigest(policy)}
	for _, it := range queue {
		item := review.ItemOf(it.Rec, it.Mandatory)
		sf.Items = append(sf.Items, item)
		if _, ok := sf.PolicyDecisions[item.Policy]; !ok {
			sf.PolicyDecisions[item.Policy] = "" // 사람이 채울 자리를 미리 열어 둔다
		}
	}
	for _, a := range autopass {
		sf.Autopass = append(sf.Autopass, review.ItemOf(a, false))
	}
	sort.Slice(sf.Autopass, func(i, j int) bool { return sf.Autopass[i].ID < sf.Autopass[j].ID })
	fmt.Fprintf(os.Stderr, "scan: %d accessible · %d denied (this machine)\n", scan.Accessible, scan.Denied)
	return sf, recs, nil
}

// sessionFromResults — **pqcota가 모은 관측**으로 리뷰 세션을 만든다.
//
// 이것이 주경로다. 여러 노드를 관측해 놓고도 판정할 수 없으면 「관측을 판정으로 잇는다」가
// 코드로는 거짓이 된다 — 확정 계획을 낼 수 있는 것이 명령을 돌린 그 기계 하나뿐이었다.
//
// **대조는 `report`가 한다.** 대조 화면(`pqcaton-ui`)이 보는 것과 같은 계산이라, 화면에서
// 본 UNDECLARED가 리뷰 큐에 그대로 올라온다 — 따로 계산하면 사람이 본 것과 판정할 것이 달라진다.
func sessionFromResults(declPath, orgName, resultsDir, scopeAssets string) (review.Session, []reconcile.Reconciled, error) {
	var sf review.Session
	d, err := decl.Load(declPath)
	if err != nil {
		return sf, nil, err
	}
	policy, err := review.LoadAssetPolicy(scopeAssets)
	if err != nil {
		return sf, nil, err
	}
	// **세우는 일은 review 패키지가 한다.** 화면(`pqcaton-ui`)이 같은 것을 부른다 — 두
	// 곳에서 따로 계산하면 화면에서 본 UNDECLARED와 명령이 올린 리뷰 큐가 달라진다.
	b, err := review.FromResultsWith(resultsDir, d, orgName, policy)
	if err != nil {
		return sf, nil, err
	}
	for _, w := range b.Warnings {
		fmt.Fprintln(os.Stderr, "⚠", w)
	}
	fmt.Fprintf(os.Stderr, "%d nodes observed · CONFIRMED %d · UNDECLARED %d · UNOBSERVED %d\n",
		b.Nodes, b.Confirmed, b.Undeclared, b.Unobserved)
	return b.Session, b.Assets, nil
}

// ── close ──────────────────────────────────────────────────────────────────

// activePolicy: close가 다시 읽은 정책의 지문. -scope-assets가 없으면 「정책 없음」의 지문이다.
func activePolicy(scopeAssets string) (string, error) {
	return invscope.PolicyFileDigest(scopeAssets)
}

func closeSession(path, judgmentPath, orgName, out, stateDir, scopeAssets, declPath, upstreamOrg string) error {
	if out != "" {
		return closeToFile(path, judgmentPath, orgName, out, stateDir, scopeAssets, declPath, upstreamOrg)
	}
	// **원장과 표준출력은 한 트랜잭션으로 묶이지 않는다.** 출력 도중 파이프가 끊기면 원장에만 판정이
	// 남는다. 원장에 쓰려면 -o로 파일에 낸다.
	if judgmentPath != "" {
		return fmt.Errorf("%w: the ledger and stdout cannot be written as one transaction - pass -o plan.json", store.ErrNeedOutput)
	}
	sf, err := review.Load(path)
	if err != nil {
		return err
	}
	if _, _, err := checkMergedClose(sf, declPath, orgName, upstreamOrg, scopeAssets); err != nil {
		return err
	}
	// **관문은 review.Finalize 하나다.** 화면도 같은 것을 쓴다 — 관문이 둘이면 언젠가
	// 한쪽만 고쳐지고, 그날 화면과 명령의 확정이 어긋난다.
	res, err := review.Finalize(sf)
	if err != nil {
		return err
	}
	for pol, n := range res.Batched {
		fmt.Fprintf(os.Stderr, "policy %s: %d judged in one batch\n", pol, n)
	}
	raw, err := review.PlanJSON(res)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "finalized (stdout only, no ledger, no receipt): %s · %d actions — this is the input to `pqcota-provision plan.json`\n",
		res.Scope, len(res.Plan.GetActions()))
	_, err = os.Stdout.Write(raw)
	return err
}

// closeToFile — **M1이 보장하는 확정의 길이다.** 세션 · 계획(앞 판은 .prev) · 판정 원장 · 영수증이 한
// 트랜잭션이고, 화면과 같은 상태 디렉토리와 같은 잠금을 쓴다. 같은 세션을 같은 내용으로 다시 확정하면
// 아무것도 다시 쓰지 않는다.
// newRound — 규칙 전환 회차를 연다. 화면과 같은 함수(rulesetround.Open)를 쓴다. 여러 파일을 한 트랜잭션으로 바꾸므로
// 표준출력으로 내는 길은 두지 않는다.
func newRound(oldPath, declPath, resultsDir, scopeAssets, orgName, out, reportPath, stateDir string) error {
	if declPath == "" || resultsDir == "" || out == "" {
		return errors.New("new-round needs -decl, -results and -o: the new session is reconciled again from the results " +
			"under the current rules, and it is written to a file as one transaction with the report")
	}
	if stateDir == "" {
		stateDir = store.DefaultDir(oldPath)
	}
	req := rulesetround.Request{OldPath: oldPath, OutPath: out, ReportPath: reportPath, Org: orgName, NewID: review.NewSessionID(),
		Rebuild: func() (review.Session, error) {
			sf, _, err := sessionFromResults(declPath, orgName, resultsDir, scopeAssets)
			return sf, err
		}}
	targets, err := rulesetround.Targets(req)
	if err != nil {
		return err
	}
	st, err := store.OpenCommand(stateDir, targets, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	// 화면과 같은 네 입력의 지문을 먼저 재어 넘긴다. 다시 세우는 사이에 하나라도 바뀌면 아무것도 쓰지 않는다.
	chk, err := rulesetround.Snapshot(rulesetround.Inputs(oldPath, declPath, resultsDir, scopeAssets))
	if err != nil {
		return err
	}
	res, err := rulesetround.Open(st, req, chk, store.CommandWait)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "new round %s under %s\n   session: %s\n   report:  %s\n", res.NewSessionID, review.RulesetVersion, out, res.Report)
	if res.Archive != "" {
		fmt.Fprintf(os.Stderr, "   the old session was moved to %s\n", res.Archive)
	}
	fmt.Fprintln(os.Stderr, "   earlier conclusions are reference values only (\"previous\"); judge each item again before close")
	return nil
}

func closeToFile(path, judgmentPath, orgName, out, stateDir, scopeAssets, declPath, upstreamOrg string) error {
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
	sf, err := review.Load(path)
	if err != nil {
		return err
	}
	payload, err := review.PayloadSHA256(sf, orgName, withJudg)
	if err != nil {
		return err
	}
	id := store.Identity{Kind: "review", Org: orgName, SessionID: sf.SessionID}
	var written review.Output
	res, err := st.FinalizeChecked(id, targets, store.Check{}, payload, store.CommandWait, func() (store.Parts, error) {
		// 잠금 안에서 다시 읽는다. 그 사이 세션이 바뀌었으면 지문이 달라 쓰지 않는다. 정책은 여기서 읽어 대조한다.
		sf, err := review.Load(path)
		if err != nil {
			return store.Parts{}, err
		}
		// 정책을 견주고, 머지 기반 세션이면 지금의 머지와도 견준다. 잠금 안에서 해야 견준 세션과 쓰는 세션이 같다. 이미 확정한 세션이면
		// 여기까지 오지 않는다: 영수증이 먼저이므로, 확정한 뒤 정책이 바뀌었어도 「이미 확정함」이다(이슈 #15 결정 8).
		active, merged, err := checkMergedClose(sf, declPath, orgName, upstreamOrg, scopeAssets)
		if err != nil {
			return store.Parts{}, err
		}
		o, err := review.Outputs(sf, orgName, withJudg, time.Now().Unix())
		if err != nil {
			return store.Parts{}, err
		}
		p, err := review.PayloadSHA256(sf, orgName, withJudg)
		if err != nil {
			return store.Parts{}, err
		}
		written = o
		// 대조가 통과한 지문만 계획과 형식 2 영수증의 근거로 쓴다.
		parts := store.Parts{PayloadSHA256: p, ScopePolicy: active, Merge: merged, Replace: []store.Change{
			{Path: path, Content: o.Session}, {Path: out, Content: o.Plan, Backup: true}}}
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
	for pol, n := range written.Result.Batched {
		fmt.Fprintf(os.Stderr, "policy %s: %d judged in one batch\n", pol, n)
	}
	if withJudg {
		fmt.Fprintf(os.Stderr, "%d judgments appended to %s (append-only)\n", written.Judged, judgmentPath)
	}
	fmt.Fprintf(os.Stderr, "finalized: %s · %d actions written to %s — this is the input to `pqcota-provision`\n",
		written.Result.Scope, len(written.Result.Plan.GetActions()), out)
	return nil
}

// ── delta ──────────────────────────────────────────────────────────────────

// delta - 쌓인 판정을 지금 관측과 대조해 **근거가 바뀐 것만** 고른다.
//
// 전면 재리뷰가 아니다. 재관측할 때마다 전부 다시 보게 하면 아무도 안 본다 - 바뀐 것만
// 걸어야 그 큐가 읽힌다(§3.6).
//
// now는 지금 관측으로 세션을 세운다. open이 쓰는 것과 같은 경로여야 값이 맞는다: 결과 폴더 · 이 기계 스캔은 [session],
// 머지는 [sessionFromMerge]다. 근거 계산식이 세션에 따라 다르므로([review.Session.Basis]), 머지 판정 원장을 결과 폴더
// 세션과 견주면 바뀌지 않은 근거도 모두 바뀐 것으로 잡힌다. 그래서 견줄 판정 행의 계산식 판이 세션과 다르면 멈춘다
// ([decision.CheckDeltaRule]).
func delta(judgmentPath, orgName string, now func() (review.Session, error)) error {
	store, err := decision.NewFileJudgmentStore(org.ID(orgName), judgmentPath)
	if err != nil {
		return err
	}
	saved, err := store.All()
	if err != nil {
		return err
	}
	if len(saved) == 0 {
		return fmt.Errorf("no judgments in %s - was close run with -judgments?", judgmentPath)
	}
	prior := make([]decision.Judgment, 0, len(saved))
	for _, j := range saved {
		prior = append(prior, *j)
	}
	prior = decision.LatestPerSubject(prior) // append-only 로그에서 대상별 최신만

	sf, err := now()
	if err != nil {
		return err
	}
	basis := make(map[string]string, len(sf.Items))
	for _, it := range sf.Items {
		basis[it.ID] = sf.Basis(it)
	}
	// 다른 계산식으로 센 판정과 견주지 않는다. 견주면 바뀌지 않은 근거도 모두 바뀐 것으로 나와, 입력 실수가 「다시 볼 것」
	// 목록으로 둔갑한다.
	if err := decision.CheckDeltaRule(prior, basis, sf.BasisRule()); err != nil {
		if sf.BasisRule() == "" {
			return fmt.Errorf("%w; these judgments were closed from a session opened with -merged: run delta again with -merged", err)
		}
		return fmt.Errorf("%w; these judgments were closed from a results-folder or local session. If a new round changed that session's "+
			"input to the merge (new-round -merged), finalize the new session into this ledger first, then compare. Otherwise run delta "+
			"again without -merged, with the input that session was opened with", err)
	}

	out := decision.DeltaReview(prior, basis)
	// **빈 결과도 배열이다.** nil로 두면 `null`이 찍혀 받는 쪽이 길이를 셀 수 없다.
	need := make([]decision.Judgment, 0)
	for _, j := range out {
		if j.NeedsReReview {
			need = append(need, j)
		}
	}
	fmt.Fprintf(os.Stderr, "%d judgments, %d of them resting on a basis that changed\n", len(out), len(need))
	if len(need) == 0 {
		fmt.Fprintln(os.Stderr, "nothing to look at again - the observation has not changed")
	}
	return write(need)
}

// ── 공통 ───────────────────────────────────────────────────────────────────

func countMandatory(items []review.Item) int {
	n := 0
	for _, it := range items {
		if it.Mandatory {
			n++
		}
	}
	return n
}

func write(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
