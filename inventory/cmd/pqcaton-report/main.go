// SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd.
// SPDX-License-Identifier: BUSL-1.1

// Command pqcaton-report — 컨트롤러에서 실행. 각 노드가 낸 CollectionResult JSON들을 모아
// 정규화·대조하고 인벤토리 3-상태 뷰 + 크립토 통신 토폴로지(DOT)를 만든다.
//
// usage: pqcaton-report <results-dir> <declaration.json> [topology-out.dot]
//
//	results-dir: *.json (pqcota-nodescan / pqcota-netcap 산출) 모음
//	declaration.json: 고객 선언(assets·edges·scope) — 대조 기준
//
// usage: pqcaton-report -merged [-org 이름] [-upstream-org 이름] [-dot 파일] [[-from 순번] -at 순번 [-policy 지문]] <declaration.json>
//
//	결과 폴더 대신 머지(pqcaton 기록 저장소, PQCATON_DSN)와 pqcota 이력(PQCOTA_DSN)으로 만든다(설계안 5.11 결정 3).
//	흡수하지 않는다 - 흡수는 pqcaton-decide absorb가 한다. -at은 장부 순번의 과거 머지를 기록 저장소만으로 재현한다(이슈 #13).
//	최신 순번이면 PQCOTA_DSN이 있을 때만 지금 머지와 견준다. -transition은 재처리 순번을, -policy는 전에 활성화한 정책을 고정한다(이슈 #15). 정책은 활성화 기록이 정한다. -from S를 더하면 순번 S ~ -at의 기록만으로 재현한다(이슈 #14).
//
// usage: pqcaton-report -merged -timeline [-org 이름] [-before 순번] [-limit 수] <declaration.json>
//
//	머지 타임라인을 기록 저장소(PQCATON_DSN)만으로 보인다.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/sntsoftgit/pqcaton/pkg/inventory/decl"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/merge"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/reconcile"
	"github.com/sntsoftgit/pqcaton/pkg/inventory/report"
)

func main() {
	fs := flag.NewFlagSet("pqcaton-report", flag.ExitOnError)
	merged := fs.Bool("merged", false, "build the report from the merge (pqcaton record store, PQCATON_DSN) and the pqcota history (PQCOTA_DSN) instead of a results folder")
	orgName := fs.String("org", decl.DefaultOrg, "-merged: organization of the merge store; must be the declaration's")
	upstreamOrg := fs.String("upstream-org", "", "-merged: organization in the pqcota history; must be -org")
	dotFlag := fs.String("dot", "topology.dot", "-merged: where to write the topology DOT")
	at := fs.Int64("at", 0, "-merged: replay the merge as of commit N of the commit ledger (read-only, does not read the pqcota history)")
	transition := fs.Int64("transition", 0, "-at: read observations absorbed before v0.44.0 as reprocessed up to commit T of the ledger, a reprocess commit, or 0 for none (default: the last one)")
	policyDigest := fs.String("policy", "", "-at: replay under this asset-scope policy, activated earlier, by its digest (scope-policy-v1:... or -v2:...; default: the active policy)")
	from := fs.Int64("from", 0, "-at: replay only the records committed from commit S to the -at commit (read-only)")
	timeline := fs.Bool("timeline", false, "-merged: list the merge timeline (commits that changed the merge version) and stop")
	before := fs.Int64("before", 0, "-timeline: list the slots that start before commit N (the next page)")
	limit := fs.Int("limit", 20, "-timeline: slots per page")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: pqcaton-report <results-dir> <declaration.json> [topology-out.dot]   (env PQCATON_SCOPE_ASSETS = the asset-scope policy file; with PQCATON_DSN set the policy is the active one and the file is only checked against it)")
		fmt.Fprintln(os.Stderr, "       pqcaton-report -merged [-org <name>] [-upstream-org <name>] [-dot <file>] <declaration.json>   (env PQCOTA_DSN, PQCATON_DSN)")
		fmt.Fprintln(os.Stderr, "       pqcaton-report -merged [-from <commit>] -at <commit> [-transition <commit>] [-policy <digest>] [-org <name>] [-upstream-org <name>] [-dot <file>] <declaration.json>   (env PQCATON_DSN; PQCOTA_DSN only to compare the latest commit)")
		fmt.Fprintln(os.Stderr, "       pqcaton-report -merged -timeline [-org <name>] [-before <commit>] [-limit <n>] <declaration.json>   (env PQCATON_DSN)")
		fmt.Fprintln(os.Stderr, "       With -merged the asset-scope policy is the active one in the record store (pqcaton-decide activate-scope); PQCATON_SCOPE_ASSETS, if set, is only checked against it.")
	}
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	args := fs.Args()
	// 옵션은 위치 인자 앞에 온다. 뒤에 둔 옵션은 위치 인자로 읽혀 결과 폴더 보고서가 엉뚱한 파일을 열게 되므로 거절한다.
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			fmt.Fprintf(os.Stderr, "❌ %s comes after a positional argument; put options first\n", a)
			os.Exit(2)
		}
	}
	// 머지 옵션은 -merged에서만 뜻이 있다. 스냅샷 보고서에 주면 무시되는 대신 거절한다.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !*merged && (set["org"] || set["upstream-org"] || set["dot"] || set["at"] || set["transition"] || set["policy"] || set["from"] || set["timeline"]) {
		fmt.Fprintln(os.Stderr, "❌ -org, -upstream-org, -dot, -at, -from, -transition, -policy and -timeline go with -merged; the results-folder report takes positional arguments only")
		os.Exit(2)
	}
	if (set["before"] || set["limit"]) && !*timeline {
		fmt.Fprintln(os.Stderr, "❌ -before and -limit go with -timeline")
		os.Exit(2)
	}
	if *timeline && set["upstream-org"] {
		fmt.Fprintln(os.Stderr, "❌ -timeline reads the record store only; -upstream-org does not go with it")
		os.Exit(2)
	}
	if set["at"] && (*timeline || *at <= 0) {
		fmt.Fprintln(os.Stderr, "❌ -at takes a commit number (1 or more) of the commit ledger and does not go with -timeline")
		os.Exit(2)
	}
	if set["from"] && (!set["at"] || *from <= 0 || *from > *at) {
		fmt.Fprintln(os.Stderr, "❌ -from goes with -at and takes a commit number from 1 to the -at commit")
		os.Exit(2)
	}
	if set["transition"] && (!set["at"] || *transition < 0) {
		fmt.Fprintln(os.Stderr, "❌ -transition goes with -at and takes the number of a reprocess commit, or 0")
		os.Exit(2)
	}
	if set["policy"] && (!set["at"] || *policyDigest == "") {
		fmt.Fprintln(os.Stderr, "❌ -policy goes with -at and takes the digest of a policy that was activated")
		os.Exit(2)
	}
	fixed := transition
	if !set["transition"] {
		fixed = nil
	}
	if !set["from"] {
		*from = 1
	}

	// 자산 스코프 정책 파일(PQCATON_SCOPE_ASSETS). 위치 인자를 늘리지 않으려고 환경변수로 받는다. 기록 저장소(PQCATON_DSN)가 있으면
	// 정책은 활성화 기록이 정하고, 이 파일은 그것과 같은지만 본다(이슈 #15). 없는 결과 폴더 보고서만 이 파일의 정책을 쓴다.
	scopeAssets := os.Getenv("PQCATON_SCOPE_ASSETS")
	pol := policyArgs{file: scopeAssets, digest: *policyDigest}

	var (
		r      *report.Result
		dotOut string
		rep    replayed
		active *merge.ActivePolicy
		source string // 결과 폴더 보고서의 정책 출처
		err    error
	)
	if *merged {
		if err := mergedArgs(args); err != nil {
			fmt.Fprintln(os.Stderr, "❌", err)
			os.Exit(2)
		}
		d := loadDeclaration(args[0])
		switch {
		case *timeline:
			t, err := buildTimeline(d, pol, *orgName, *before, *limit)
			if err != nil {
				fmt.Fprintln(os.Stderr, "❌", err)
				os.Exit(1)
			}
			printTimeline(os.Stdout, t, args[0], *orgName)
			return
		case *at > 0:
			if rep, err = buildReplay(d, pol, *orgName, *upstreamOrg, *from, *at, fixed); err != nil {
				fmt.Fprintln(os.Stderr, "❌", err)
				os.Exit(1)
			}
			r, active = rep.r, rep.policy
		default:
			if r, active, err = buildMerged(d, pol, *orgName, *upstreamOrg); err != nil {
				fmt.Fprintln(os.Stderr, "❌", err)
				os.Exit(1)
			}
		}
		dotOut = *dotFlag
	} else {
		if len(args) < 2 {
			fs.Usage()
			os.Exit(2)
		}
		dir, declPath := args[0], args[1]
		dotOut = "topology.dot"
		if len(args) > 2 {
			dotOut = args[2]
		}
		d := loadDeclaration(declPath)
		policy, from, err := resultsPolicy(scopeAssets, d.OrgOrDefault())
		if err != nil {
			fmt.Fprintln(os.Stderr, "❌", err)
			os.Exit(2)
		}
		source = from
		// **계산은 공용 패키지가 한다.** 화면(`pqcaton-ui`)이 같은 것을 그리므로, 계산이 두
		// 곳에 있으면 화면과 글이 다른 답을 내는 날이 온다.
		if r, err = report.BuildWith(dir, d, policy); err != nil {
			fmt.Fprintln(os.Stderr, "❌", err)
			os.Exit(1)
		}
		for _, sk := range r.Skipped {
			fmt.Fprintln(os.Stderr, "   skipped (unreadable):", sk)
		}
	}
	printReport(r, dotOut)
	if source != "" {
		fmt.Println("\n" + source)
	}
	if *merged {
		printMerged(os.Stdout, r, active, *orgName, args[0])
		if r.Replay != nil {
			printReplay(os.Stdout, rep)
		}
	}
}

func printReport(r *report.Result, dotOut string) {
	// ── 출력 ──
	fmt.Println("╔══════════════════════════════════════════════════════════╗")
	fmt.Println("║  pqcota discovery → inventory demo report                ║")
	fmt.Println("╚══════════════════════════════════════════════════════════╝")
	switch {
	case r.Replay != nil:
		fmt.Printf("source: the merge replayed as of commit %d (version %s, read-only), not a results folder\n", r.Replay.At, r.Merge.Version)
	case r.Merge != nil:
		fmt.Printf("source: the merge (version %s), not a results folder\n", r.Merge.Version)
	}
	// 관측 수는 정책이 뺀 것도 든다 - 보았으므로. 관리 수를 따로 적어 둘이 다를 때 그 차이가
	// 「정책이 뺀 것」임을 읽는 사람이 알게 한다.
	managed := ""
	if r.ManagedAssets != r.ObservedAssets {
		managed = fmt.Sprintf(" (managed %d)", r.ManagedAssets)
	}
	fmt.Printf("\nnodes %d · observed assets %d%s · observed edges %d · declared assets %d · declared edges %d\n\n",
		r.Nodes, r.ObservedAssets, managed, r.ObservedEdges, r.DeclaredAssets, r.DeclaredEdges)
	printNameConflicts(os.Stdout, r)

	// ① 관측 - **여기서 시작하는 사람이 있다.** pqcota 데모를 거치지 않고 이 리포트만 보는
	// 사람에게는 대조 앞에 무엇이 있었는지가 안 보인다. 입력은 이미 있으니 보여 준다.
	fmt.Println("──────── ① Observation — what pqcota saw ────────")
	printObservation(r)

	fmt.Println("\n──────── ② Asset inventory (three-state reconciliation) ────────")
	fmt.Print(reconcile.RenderView(r.Assets))

	fmt.Println("\n──────── ③ Communication edges + quantum-resistance grade ────────")
	printEdges(r.Edges, r.Uncovered)
	printUnconfirmed(r.UnconfirmedEdges)

	dot := reconcile.RenderTopologyDOT(r.Edges, r.Uncovered, r.UnconfirmedEdges)
	if err := os.WriteFile(dotOut, []byte(dot), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write dot:", err)
	} else {
		fmt.Printf("\ntopology DOT written: %s\n   to see it drawn, Graphviz (optional): dot -Tsvg %s -o topology.svg\n", dotOut, dotOut)
	}
}

// printObservation — 대조 앞에 무엇이 있었는지. **여기서 처음 보는 사람을 위한 절이다.**
//
// 특히 「못 본 계층」을 보인다 - 그것이 없으면 다음 절의 UNOBSERVED가 「없다」인지
// 「원리상 못 봤다」인지 읽는 사람이 가를 수 없다(§2.6 갭 != 부재).
func printObservation(r *report.Result) {
	seenBy, gaps, uncovered := r.SeenBy, r.GapLayers(), r.Uncovered
	byRuntime := r.ObservedByRuntime()
	nodes := r.SeenNodes()

	fmt.Println("  The collector was carried to each target node, run, and taken back. Nothing is left behind.")
	for _, n := range nodes {
		c := seenBy[n]
		sort.Strings(c)
		fmt.Printf("    %-12s %s\n", n, strings.Join(report.Uniq(c), ", "))
	}
	fmt.Printf("\n  assets observed in actual use: ")
	rts := make([]string, 0, len(byRuntime))
	for r := range byRuntime {
		rts = append(rts, r)
	}
	sort.Strings(rts)
	parts := make([]string, 0, len(rts))
	for _, r := range rts {
		parts = append(parts, fmt.Sprintf("%s %d", r, byRuntime[r]))
	}
	fmt.Println(strings.Join(parts, " · "))
	fmt.Printf("  connections negotiated in a handshake: %d (graded in the next section)\n", r.ObservedEdges)

	fmt.Print("\n  not seen: ")
	if len(gaps) == 0 && len(uncovered) == 0 {
		fmt.Println("nothing — observation is complete for this scope")
	} else {
		if len(gaps) > 0 {
			labels := make([]string, 0, len(gaps))
			for _, g := range gaps {
				labels = append(labels, report.LayerLabel(g))
			}
			fmt.Printf("layer %s", strings.Join(labels, ", "))
		}
		if len(uncovered) > 0 {
			if len(gaps) > 0 {
				fmt.Print(" ")
			}
			un := make([]string, 0, len(uncovered))
			for n := range uncovered {
				un = append(un, n)
			}
			sort.Strings(un)
			fmt.Printf("· nodes whose traffic was not observed: %s", strings.Join(un, ", "))
		}
		fmt.Println()
	}
	fmt.Println("  **Not seen is not the same as not there.** Which one an UNOBSERVED below means")
	fmt.Println("  is settled by the line above — if listed there, collect again first; otherwise a person judges.")
}

func printEdges(recs []reconcile.ReconciledEdge, uncovered map[string]bool) {
	report.WriteEdges(os.Stdout, recs, uncovered)
}

// printNameConflicts — 이름이 서로 다른 선언 노드로 이어져 잇지 못한 노드. 아래의 수와 등급을 읽기 전에 알아야 하므로 맨 앞에 적는다.
func printNameConflicts(w io.Writer, r *report.Result) {
	for _, c := range r.NameConflicts {
		fmt.Fprintf(w, "⚠ node name conflict — %s\n\n", c)
	}
}

// printUnconfirmed — 역할을 확인하지 못한 기록. 없으면 아무것도 찍지 않는다(없는 것이 보통이다).
func printUnconfirmed(us []reconcile.UnconfirmedEdge) {
	if len(us) == 0 {
		return
	}
	fmt.Printf("\n  role not confirmed: %d (no port and no negotiated group, so not reconciled and not counted above)\n", len(us))
	for _, u := range us {
		flag := ""
		if u.OffScopePeer {
			flag = " [off-scope peer]"
		}
		fmt.Printf("  ↔ %-10s — %-18s %-6s%s\n", u.Node, u.Peer, u.Proto, flag)
	}
}

// loadDeclaration - 선언을 읽는다. 형식은 `pkg/inventory/decl`에 있다 - 화면이 같은
// 파일을 편집하므로 형식이 한 곳에 있어야 한다.
func loadDeclaration(path string) decl.Declaration {
	d, err := decl.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "declaration:", err)
		os.Exit(1)
	}
	// **앞뒤가 안 맞으면 알린다.** 막지는 않는다 - 그대로 두면 대조 결과가 오류로 드러나지 않은 채 틀린다.
	if p := decl.Check(d); len(p) > 0 {
		fmt.Fprintf(os.Stderr, "\u26a0 %d places where the declaration does not add up - open it with `pqcaton-ui -decl`\n", len(p))
		for _, x := range p {
			fmt.Fprintf(os.Stderr, "   %s - %s\n", x.Where, x.What())
		}
	}
	return d
}

func keys(m map[string]bool) []string {
	var s []string
	for k := range m {
		s = append(s, k)
	}
	sort.Strings(s)
	return s
}
