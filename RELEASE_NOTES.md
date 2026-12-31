English · [한국어](RELEASE_NOTES.ko.md)

# Release notes: pqcaton

[Overview](README.md) · **Release notes** · [Journey](docs/journey.md) · [Design](docs/developers.md) · [Acceptance criteria](docs/testcases.md) · [Demo](demo/README.md) · [Structure diagram](README.md#how-it-fits-together)

The **goal** and the **results** of each version, updated as versions advance, newest on top.

**Two languages.** From v0.28.0 this English edition is the default and the Korean edition [RELEASE_NOTES.ko.md](RELEASE_NOTES.ko.md)
is its pair. New sections are added to both. Sections of versions before v0.28.0 exist only in the Korean edition. The GitHub release
body is made from the English section, with a link at the top to the same version in the Korean edition, fixed to the tag.

Sections are split by the **kind** of content: **what was built**, **what was learned**, **what was fixed**. Defects are not dressed up as
features; they get their own section, which states three things: **what was wrong, since which version, and what came out wrong** (or that
nothing did). **Sections of published versions are not changed.** A defect is recorded in the version that fixed it, stating where it
started.

**Each version names the pqcota it is used with.** Sections after v0.25.0 put `pqcota: vX` and a link to the
[version table](docs/compatibility.md) in the first item of "What changes for the receiving side". The GitHub release body is made from
the section, so the same information goes out with it. Sections already published are not changed retroactively.

> These rules are the same as [pqcota's release notes](https://github.com/randyinthedev-hash/pqcota/blob/main/RELEASE_NOTES.md), so that
> someone reading both repositories finds the same thing in the same place.

**Wording is still fixed after publication.** "Published sections are not changed" protects **what was said to be built and what was
said to be wrong**; it is not a rule to leave awkward sentences. A sentence that does not read is noise, not a record. The claims stay word
for word and only the wording changes.

**Some sections were not published.** Sections are opened when work starts, so if the next version ships meanwhile, a section stays
without a tag. Such a section carries "not published" in its title and states at the top which release it went out with. **They are not
folded together**, because what was built and why stops reading once it becomes one lump.

**Each version's Apache-2.0 conversion date is written with it.** The license sets four years from the release date
([licensing.md](docs/licensing.md)), so each version opens on a different day. Whichever version you use, check here when it opens.

> **§ notation**: unless stated otherwise, section numbers of the pqcota
> [regulation (v0.9.1)](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/docs/regulation.md).

---

## Roadmap: planned releases

A direction, not a commitment. Each version becomes a proper section under the rules above when it starts and finishes.

**The screen's boundary is set.** *What ends in files on one machine is pqcaton; what spans several machines, several people or time is
the control plane.* The license divides **only by the number of nodes** (§Additional Use Grant), so the free edition is not weakened by
removing features. The goal is that a 5-node user **can go around once without a terminal**, achieved in v0.12.0.

What goes on the screen **already exists as commands**; the work is attaching a screen, not building something new, starting where people
type, because writing CSV and JSON by hand is the most inconvenient place now.

**Not on the screen**

| | Where | Why |
|---|---|---|
| Runner registration · status · areas | Control plane | Several machines |
| Organizations · users · permissions | Control plane | Several people |
| Judgment history · drift · alerts | Control plane | Time |

**Connection information is on the screen from v0.24.0.** The observation screen (01 now, 03 up to v0.33.0) edits the workspace's `hosts.csv` (owner-only), and a password
written there stays in that file and its backups. The Ansible inventory for a run exists only while it runs. The upstream principle that the
pqcota inventory keeps no access secrets (§1.5) stays, and pqcaton puts no access information in that inventory.

### Not on the roadmap: things we do not build

Not a direction but **a boundary**, written so nobody waits for them.

| Not built | Instead |
|---|---|
| **The collectors themselves** | The operator takes pqcota-discovery's collectors. The screen only runs them with the operator's Ansible |
| **Applying changes** | The screen only runs the playbooks the upstream generator made, with the operator's Ansible; there is no remote execution engine of our own. An apply (with activation and restart for L3) and a rollback each need a person's confirmation, and nothing is rolled back by itself |
| **Automatic judgment**: "this is dangerous, change it" | It structures what is to be judged; **people finalize** ([§3.1](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/docs/regulation.md)) |
| **Machine-finalizing UNOBSERVED** | Whether something exists but was not seen, or is already gone, only people know |

---

## v0.46.0: Upstream pqcota v0.30.0, and a runner that also sends JVM results and keeps the ones it could not send (2026-12-31)

**Apache-2.0 conversion: 2030-12-31** (four years from the release date)

**Goal**: use the generator of upstream pqcota v0.30.0, and fix two defects of the runner. It left JVM results out
([#21](https://github.com/sntsoftgit/pqcaton/issues/21)), and its log did not show results the receiving side had taken but not yet loaded
([#22](https://github.com/sntsoftgit/pqcaton/issues/22)).

### What changes for the receiving side

- **Used with `pqcota: v0.30.0`** ([compatibility table](docs/compatibility.md)). Take all five upstream repositories at v0.30.0 together. **The store
  is not converted and no observation is loaded again.** Upstream changed only the generator; the ruleset, plan ruleset, fingerprint rules and the
  tables of the record store are the same as v0.45.0. Coming straight from v0.43.0 or earlier, follow "When upgrading to v0.44.0" in
  [the journey](docs/journey.md) with the commands of v0.46.0.
- **Change the collectors to v0.30.0 too.** `pqcaton-collectors` now fetches that version. A screen on the v0.46.0 core does not start an observation
  with collectors of another version.
- **A JCA config-only action does not turn on a hybrid group.** The JDK's TLS does not read `jdk.tls.namedGroups` from `java.security`. With a JCA
  config-only action at L2 or above, `pqcaton-decide close` reports this on standard error. **It does not refuse to finalize**, and at L3 the
  activation and restart commands run all the same. First see what the application's TLS negotiates now, and if needed change the plan to a JDK
  upgrade or a proxy. The digests and receipts of sessions already finalized stay valid.
- **The upstream generator may end a finalized plan with exit status 3.** The playbook is issued, but placing it as it is does not reach the goal.
  Upstream v0.30.0 also gives this status for the JCA config-only action above, and when a fragment you wrote lacks the target group or the provider
  registration. Check whether a script that calls `pqcota-provision` takes only 0 as success and stops. What to do in each case is in the
  [developer guide](docs/developers.md#when-the-generator-exits-with-status-3). Use `--allow-incomplete` only after checking each warning.
- **The generator's default JCA fragment changed.** A playbook holding it differs from the one an earlier version made. Before upgrading upstream,
  keep the rollback playbooks of plans already applied.
- **If you use the runner, check its results directory before upgrading** ([runner guide](saas/runner/README.md), in Korean).
  - **Every `.jsonl` left there is picked up for sending on the first run.** A broken file is not sent and goes to `bad/`. Up to v0.45.0 the runner
    did not read these files, so they stayed there. They may include old results of nodes you no longer observe. Move what should not be sent
    elsewhere before the first run.
  - **With a playbook set, results that could not be sent are moved to `unsent/` before the next observation, and are never deleted automatically.**
    Without a playbook they stay in the results directory. When the server is out of reach for long they grow with every run, so watch the disk. A
    round the server refuses for its content (400, 413, 422) stays there, and runs end with an error until someone checks it and moves it away.
  - The log has `results` (how many results were sent) and `pending` (how many were taken and not yet loaded). "results sent" appears once per
    request, so a run may have several, and "done" has the totals of the run. **"done" appears only for a run that ended without an error.** When one
    round is refused with 413 and the next one is sent, "results sent" appears, but the run ends with "the run failed" and exit status 1, without
    "done". Check any program that reads the log.

### What was built

- **The limit of a JCA config-only action is reported when finalizing** (IC-P61). `review.Finalize` writes it to standard error as a `note:`, and not
  in the plan or the receipt.
- **The runner keeps results it could not send** (RUN-27, RUN-31 to RUN-36). Before running the playbook it moves them to `unsent/<time>/`, and sends
  them oldest first, one request per round. A backlog does not stop new observations. If the results cannot be moved, the playbook is not run and the
  run ends with an error. Delayed rounds go to `sent/<time>/` once sent, and unreadable files in them to `bad/<time>/`. Results of the current run go
  directly under `sent/` and `bad/` as before.
- **The demo fails when the plan has no action, if it runs with the default policy or as the evidence trace test.** With the default policy it also
  checks for the OpenSSL action of `pay-db`. An ordinary run with another policy activated reports the reason and ends normally. The JVM of `pay-app`
  is left out of the plan because the evidence is not enough to decide an action, and the reason is kept in its conclusion.

### What was learned

- **A hybrid connection on a node does not mean the JVM on that node is hybrid.** In the demo, the X25519MLKEM768 of `web-gw→pay-app` was negotiated
  by a Go program on the same node, not by the JVM.
- **pqcaton judges the playbooks of the new generator the same.** The apply and rollback playbooks that v0.29.0 and v0.30.0 made from the same sixteen
  plans get the same judgment (IC-PR23). That test does not measure the generator's exit status or warnings. The exit status 3 described above was
  checked separately, by running the v0.30.0 generator.

### What was fixed

- **The runner did not send JVM results** ([#21](https://github.com/sntsoftgit/pqcaton/issues/21)). Since v0.1.0. It read only files whose name ends
  in `.json`, while the upstream reference playbook writes JVM results as `.jsonl`. **What came out wrong**: only the JVM results were missing on the
  receiving side, and with nothing in the log it looked as if there were no JVM assets. Both are now read and told apart by content. If one line is
  broken, nothing in that file is sent, and the file and line number are reported.
- **The next observation overwrote results that had failed to send.** Since v0.1.0. The playbook always writes a node's results under the same name,
  and the runner left unsent files in place while running it. **What came out wrong**: an observation that failed to send was replaced by the new
  result on the next run and was never sent again. When no playbook is set and another tool places the results, the runner still cannot keep them;
  that tool must not overwrite them.
- **Without a results directory the runner worked on files in the current directory.** Since v0.1.0. **What came out wrong**: an `enroll/*.json` there
  was sent as a connectivity check, and files past their retention period were deleted from `sent/` and `bad/`. Without the setting it now neither
  reads nor deletes anything.
- **The copy of a long-delayed result could be deleted at once.** Since v0.1.0. Retention was counted from when the file was made, so a file older
  than that was deleted in the same run that moved it to `sent/` or `bad/`. It is now counted from the move. The results sent were not wrong.
- **The log did not show results that were taken but not yet loaded** ([#22](https://github.com/sntsoftgit/pqcaton/issues/22)). Since v0.1.0. With a
  server that loads results later, after a check, all four numbers were 0 even for results it had taken. Nothing was sent wrongly; it was only missing
  from the log. It now appears as `pending`, which is 0 for a server that does not give it.

## v0.45.0: Every negotiation of a mixed edge is shown, an L3 JCA provider injection is confirmed first, and JVMs of ordinary accounts are observed (2026-12-30)

**Apache-2.0 conversion: 2030-12-30** (four years from the release date)

**Goal**: fix three defects found while observing and changing real JVMs and connections. A connection with both PQC and classical looked like PQC
only ([#18](https://github.com/sntsoftgit/pqcaton/issues/18)), injecting a JCA provider at L3 made an existing provider disappear
([#19](https://github.com/sntsoftgit/pqcaton/issues/19)), and the running providers of a JVM under an ordinary account could not be read
([#20](https://github.com/sntsoftgit/pqcaton/issues/20)).

### What changes for the receiving side

- **The pqcota used with it stays v0.29.0** ([compatibility table](docs/compatibility.md)). The tables of the record store are the same as v0.44.2,
  so nothing is converted coming from v0.44.0 or later. Coming straight from v0.43.0 or earlier, follow "When upgrading to v0.44.0" in
  [the journey](docs/journey.md) with the commands of v0.45.0.
- **The review screen is fixed only by a version on the v0.45.0 core.** With new commands and a screen still on a v0.44.2 or earlier core:
  - **Do not finalize or run a JCA provider injection at L3 on that screen.** It checks neither the fragment nor its place, and it finalizes even a
    session opened by v0.45.0 without the confirmation.
  - When that screen saves a session, the new fields (`provider_class`, `jca_place_confirmed`, the observed provider lists) are lost and the place
    has to be confirmed again.
  - A mixed edge may be PQC on the screen and classical in the commands. An observation started from the screen still cannot attach to a JVM of an
    ordinary account.
- **An L3 JCA provider injection needs two more things to be finalized**: a fragment that registers the provider (`config_artifact`), and a
  confirmation that its number was compared with the java.security settings that apply on the node (`jca_place_confirmed`). The tool does not make up a fragment. The
  steps are in the [developer guide](docs/developers.md#registering-a-jca-provider-at-l3). L2 and below are not refused; problems are reported on
  standard error.
- **Do not run L3 JCA plans and playbooks made by an earlier version; make them again.** The same guide has the command to find them and the
  steps. If one was already applied, check before rolling back that nothing was deployed to the same paths afterwards: a rollback deletes the
  files that are there now and does not restore earlier ones. pqcaton cannot stop someone from running `ansible-playbook` directly.
- **An edge counted as PQC may now be classical or unknown.** When several groups were negotiated on an edge, the edge takes the weakest grade:
  classical for PQC with classical, unknown for PQC with unknown. Observation results and stored records do not change; make the report
  again. If you track the PQC total as progress, do not compare it directly with the number from an earlier version.
- **When the names of an observed node lead to different declared nodes, it is now linked to none of them and reported.** This can happen when a node
  was renamed or results of different times remain. Earlier versions attached it to the node of the first name found, which could change
  with the file order in a results folder. Its assets and connections now appear under the observed id. When the report shows
  `node name conflict` or a session warns of the same, write that id in `observed_as` of the right declared node. A merge also looks at names
  from earlier results, so it can report a conflict that the results folder does not.
- The grade totals in the text report may carry `(PQC also seen on N)`, and the line of a mixed edge lists the count of each group. Check any
  program that reads this text. The topology draws a mixed edge as two or three parallel lines.
- The `confidence` of an edge with records of different detection methods may be higher than before, because the evidence that gives the
  highest value is used.
- The plan ruleset is `pqcaton-plan/v4`. The plan of a JCA provider injection carries the class to register (`providerClass`). When none is
  written, the class known for the name is filled in, and `BouncyCastle` assumes 1.80 or newer; write `provider_class` for an older JAR. Plans of
  sessions opened by an earlier version are not filled in, so the digests and receipts of sessions already finalized stay valid.
- **Library**
  - `reconcile.ReconciledEdge` has `Groups` (every negotiation in the latest results), `Earlier` (negotiations found only in earlier results) and
    `Mix`. `Posture` and `Group` stay as the representative values. Where a screen shows the grade, show `Mix` too. `report.Result.MixedEdges`
    counts mixed edges, `report.GroupText` writes one negotiation as text, and `report.EarlierGroupText` one found only in earlier
    results.
  - `report.Result.NameConflicts` and the session warning `review.WarnNameConflict` (`node_name_conflict`) are new. A screen should show them.
    `merge.Merged.ResultNames` holds the names of a node per result.
  - The new package `pkg/inventory/jcareg` reads a fragment (`Check`), estimates the displaced provider (`Slots`) and confirms registration from
    a new observation (`CheckRegistration`).
  - `review.JCAPlacementOf` returns what to confirm and the value of the confirmation. Call `review.CheckPlanProviders` together with
    `CheckPlanRuleset` before signing or generating, with the same default level you give the generator.
  - `provrun` holds back a node with both an L3 command and a JCA provider, with the reason `jca`. Check it against the plan with `ReviewJCA`, put the
    digest a person confirmed in a `JCACheck`, and pass it to `UnsupportedWith` and `EvalOptions.JCA`. Put the digest in the run binding as
    `BindJCA` too. The playbook to run and to judge must be the confirmed one down to its text: `Play.Source` holds its hash, so store plays as they are.
  - **Runs stored by v0.44.x that have both an L3 command and a provider module on a node are no longer judged complete from the stored plays
    alone**, OpenSSL modules included, because those versions did not record which kind the module was. `Verdict.PlaybookNeeded` lists the nodes.
    Read the run's playbook again with `ParsePlaybook` and judge with those plays; a JCA one also needs the confirmation. After an apply, `Verdict.RegistrationUnchecked` lists the nodes whose registration was not checked.

### What was fixed

- **The observation agent could not attach to a JVM that runs as a non-root account** ([#20](https://github.com/sntsoftgit/pqcaton/issues/20)).
  Since v0.24.0. The temporary directory the observation makes on a node was 0700, so the target JVM's account could not open the
  `collector.jar` in it. **What came out wrong**: the list from the JDK's configuration file appeared instead of the running providers,
  and PQC services came out as unknown. Providers the app registered at run time or added with `-Djava.security.properties` were missing. Each
  observation left `Error opening zip file` in the app's standard error. The directory is now 0711: other accounts can only pass through and
  cannot list it, and signing keys are never placed there. Observe again with this version to get the running providers.
- **Injecting a JCA provider at L3 did not register the provider, or made an existing one disappear**
  ([#19](https://github.com/sntsoftgit/pqcaton/issues/19)). The screen could run L3 from v0.44.0; before that, running the generated playbook by
  hand did the same. With `config_artifact` empty the generator's default fragment is used, which always takes slot 2 and had a placeholder
  instead of a class. **What went wrong**: on real JDK 17 and 21, `SunRsaSign` disappeared from the list and BouncyCastle was not registered,
  so every TLS 1.2 and 1.3 connection to a server with an RSA certificate failed. Such a fragment is now refused when finalizing and when
  running, and also when signing and generating if the caller runs `review.CheckPlanProviders`. **Whether a number displaces an existing
  provider is an estimate from the observation**: once a person confirms it against the java.security settings that apply on the node, it can be finalized.
- **An edge with both PQC and classical connections could come out as PQC only** ([#18](https://github.com/sntsoftgit/pqcaton/issues/18)). With
  several negotiations on an edge, only the group of the record that came first was kept. **What came out wrong**: a server reached 60 times
  with a classical group and 29 times with PQC could appear as one PQC edge and count as PQC in the totals. It could also appear as classical
  only, and a record whose group could not be read was filled with the group of another record. Now every group is kept and the edge is
  marked as mixed. In a merge the grade comes from the latest results only, and a negotiation found only in earlier results is listed with its
  count and the time it was last seen. **A classical client that did not connect during the observation is still not seen, so seeing only PQC
  does not mean the migration is complete.**
- **Reconciling a results folder did not link the observing node of a connection to the declared node.** When the name a collector sent differed
  from the declared name (a node linked by `observed_as` or by host name), the declared connection came out as unobserved and that node's records
  as undeclared connections. If the peer also saw the connection, one connection split into two edges, and a mixed one could look confirmed as
  PQC. Reconciling a merge did not have this problem. Both now use the same rule, with the names from every result of the node. The snapshot
  digests of the evidence do not change.
- An edge seen on one side but not on the side that declared it was drawn as a gray `UNOBSERVED` line only, although it counted in the grade
  totals. It is now a dashed line in the colour of its grade, with its groups.
- The new cases are IC-R34, IC-R35, IC-E10 to IC-E13, IC-OR1, IC-OR2, IC-P54 to IC-P60, IC-PR19 to IC-PR22, IC-MG189 and IC-MG190.

### Good to know

- For each JVM it attached to natively, `/tmp/pqcota-providers-<PID>.txt` stays on the node after the observation. Before, it stayed only for JVMs
  running as root; now it also stays for JVMs of other accounts. The file belongs to the JVM's account and holds the provider list with versions,
  registered classes, PQC services and JDK information. When it attached through the JDK client, the temporary file is removed.

---

## v0.44.2: The diagnostics can be read when a save is unfinished or a save record is damaged (2026-12-29)

**Apache-2.0 conversion: 2030-12-29** (four years from the release date)

**Goal**: fix that the diagnostics failed just when recovery had stopped and they were needed
([#17](https://github.com/sntsoftgit/pqcaton/issues/17)). With a save record whose structure is wrong, recovery now stops without applying anything.

### What changes for the receiving side

- **pqcota: v0.29.0**, unchanged ([version table](docs/compatibility.md)). The format of save records and the tables of the record store are
  those of v0.44.1, so coming from v0.44.0 or later there is nothing to convert. Coming straight from v0.43.0 or earlier, follow "When upgrading
  to v0.44.0" in the [journey](docs/journey.md) with the commands of v0.44.2.
- **Code that uses the library (`pkg/inventory/store`) itself**: when a save record cannot be read, `State.Status()` returns the filled report
  **together with** an error. When `errors.Is(err, store.ErrUnreadableRecords)`, the report can be used as it is; with any other error it is
  incomplete. The causes seen before (`ErrDamaged`, `ErrUnsafeFile`) can be told from the same error.
- `Report` gains `Unreadable`: the path, size, SHA-256 and reason of each record that could not be read, and never its content. The reason codes
  are `not_json`, `unknown_format`, `name_mismatch`, `invalid_content` and `file`. `invalid_content` is a record that is valid JSON but whose
  state, items or their order, paths, hashes or lengths are not what a save writes. `file` is a file not opened because of a link, its owner or its permissions, or
  one that could not be read; its SHA-256 is empty.
- `State.Diagnostics()` and `ExportDiagnostics()` succeed when there are such records and carry the same in `unreadable` of the JSON. The list
  is empty when there are none.

### What was fixed

- **The status and the diagnostics could not be read when a save that removes a file was left over**, from v0.24.0. With a single record of an
  interrupted move or removal, `State.Status()` and `State.Diagnostics()` failed with `is a directory`, and the other records could not be seen
  either. They tried to read a prepared copy, which a removal does not have. Recovery itself worked correctly, so no file was written wrong.
- **One damaged save record hid the state of all the others**, from v0.21.0. A damaged record is still never guessed at, applied or removed.
- **A save record with damaged values was read as a good one**, from v0.21.0. As long as it was valid JSON, a wrong state, item kind or length
  went through, so recovery could apply another record made earlier before it stopped. A ledger length that was negative or larger than the
  real one could crash the diagnostics and recovery. In the record of a move, a removal placed before the create, or a create with a hash
  before, could make recovery remove the original or overwrite another file at the destination. Records written normally by a save do not
  cause this. The structure of every record is now checked first, and nothing is applied when that of any record is wrong.
- **The recovery-needed error said "Nothing was changed" although earlier items could have been applied**, from v0.21.0. Recovery applies the
  items in order and stops at the one whose file and record do not match, so even with a record written normally earlier items may already have
  been applied. That has not changed. The message now says only that the files it lists were not changed.
- New cases IC-W65 to IC-W70.

### Good to know

- **A save record has no checksum of its whole content.** Damage that leaves values a save could have written cannot be told.
- **`State.Status()` still fails when a target file has become a folder or cannot be read.** Damaged receipts and round markers are not in these
  diagnostics either.

---

## v0.44.1: The re-review of exclusions and the restore preview are corrected, and the documents match what the commands do (2026-12-24)

**Apache-2.0 conversion: 2030-12-24** (four years from the release date)

**Goal**: fix what a comparison of the commands and the documents up to v0.44.0, from the beginning, found not to agree. Four are defects in the
code and the rest are in the documents. There are no new features.

### What changes for the receiving side

- **pqcota: v0.29.0**, unchanged ([version table](docs/compatibility.md)). The tables of the record store are those of
  v0.44.0, so coming from v0.44.0 there is nothing to convert. Coming straight from v0.43.0 or earlier, follow "When upgrading to v0.44.0" in the
  [journey](docs/journey.md) with the commands of v0.44.1.
- **The result of `pqcaton-scope review -judgments` changes.** It now looks at the approval of the exclusion rule. The rule records in a ledger
  written by v0.44.0 or earlier do not say whether the rule was added or withdrawn, so all of them come up once as "cannot be told"
  (`approval_unverifiable`). Opening the same layer files with `pqcaton-scope open` without `-base` and finalizing clears them
  ([procedure](docs/journey.md#looking-at-exclusion-approvals-again)).
- **The rows an asset-scope finalization writes to the ledger carry a kind** (`scope-added`, `scope-removed`). A rule withdrawn without a
  conclusion leaves a row too. Receipts of sessions already finalized stay valid, and closing them again says already finalized.
- **A rule without a `node` condition and with a `/` in the runtime or library cell gets a new identity** (a JSON array starting with `rule/v1:`). Other rules keep theirs.
- **An asset-scope session opened by v0.44.0 or earlier and not finalized yet may have to be opened again.** It is refused when any of its rules
  without a `node` condition has a `/` in the runtime, the library or the app key (the app key `/usr/sbin/sshd` is a common case): the old session does not tell that rule from one that differs only in where a cell ends, so
  a change may be missing from it. Run `pqcaton-scope open` on the same layer files again and record the conclusions there. Sessions already
  finalized are not affected.
- **Library**: `scope.Excluded` gains `Rule`, and `scope.Review` finds the approval by `Rule` instead of `Subject()`. Code that builds
  `Excluded` itself must fill in `Rule`. The reason codes `ReasonWithdrawn` and `ReasonUnverifiable`, and `decision.RecordScopeAdded` and
  `RecordScopeRemoved`, are new. A session (`scope.Session`) records the version of its rule identities as `rule_id_format`, and finalizing
  (`Finalize`, `Outputs`) and `SaveJudgments` refuse the earlier sessions above with `scope.ErrRuleIdentity`.

### What was fixed

- **The re-review of exclusions did not find the approvals of the scope finalization.** This is `pqcaton-scope review` with `-judgments`, from
  v0.3.0 up to v0.44.0. Finalizing recorded the approval by rule, and the re-review looked for it by asset. An exclusion approved a moment
  ago came up as never approved; and when the same ledger held an ordinary judgment of the asset, an exclusion nobody approved was left out as
  approved. The re-review only lists, so policies and finalized results were not wrong.
- **Two rules that differ only in where one cell ends were taken for the same rule**, from v0.3.0: for example library `libcrypto.so.3/` with app
  key `usr/bin/x`, and library `libcrypto.so.3` with app key `/usr/bin/x`. Replacing one with the other did not come up as a change and was
  finalized without approval, and the ledger could not tell the approval of one from the other. It happens only when one of
  the two has no `node` condition and a `/` in the runtime or library cell. Their identities now differ, and when only a record of v0.44.0 or earlier exists it "cannot be told".
- **With `PQCATON_REQUIRE_RLS=1`, opening a store as a superuser or a `BYPASSRLS` role was refused only after tables had been created or
  changed.** So `prepare-store` of v0.42.0 to v0.44.0 could report a failure with the conversion already done. The conversion itself is
  complete and there is nothing to undo. It is now refused before anything changes. To convert a store of v0.41.0 or earlier, leave the
  value out for that one run ([environment variables](docs/environment-variables.md)).
- **`restore-history -dry-run` could touch the schema of the record store**, from v0.40.0. With the table owner's connection it created missing
  tables and set the row level security policies again. It wrote no records and nothing to the history. It now opens the store read only
  and, when a table is missing, stops and points to `prepare-store`.
- **Documents**: following the first four of these as written failed or left something out.
  - The rights to grant when upgrading straight from v0.41.0 or earlier to v0.44.0 left out the tables of the versions in between. **If you
    upgraded that way with the notes and the guide of v0.44.0 and the writing role gets permission errors**, run the second SQL of "When
    upgrading to v0.44.0" in the [journey](docs/journey.md).
  - The `REVOKE` of "Closing the old records" left out five tables (`pqcaton_merge_commits`, `_processed_observations`,
    `_policy_originals`, `_policy_activations`, `_finalizations`). **If you closed a store with that SQL**, run the corrected one again.
  - `open` in "Running it once with commands" had no `-org acme`, so `close` refused the session.
  - The lists of commands that read and write with `PQCATON_DSN` and `PQCOTA_DSN` left out `restore-history`, `remove-item`,
    `cancel-removal` and others.
  - Confidence, priority, expiry of judgments and judging edges are now split into what is implemented and what is future design. That nodes
    outside the declared `scope` come up for mandatory judgment, that a replay of a past merge uses the policy and the reprocessing of today, and
    that the re-review of exclusions only lists, now match what the commands do.
  - The number of modules, the list of commands, the sample output of the demo and the roadmap's words on applying playbooks were corrected.
- New cases IC-S36 to IC-S41, IC-W64 and IC-MG186 to IC-MG188.

### Good to know

- **If an approved rule later drops a newly observed asset, that is not announced separately**, because an approval belongs to the rule.
  `pqcaton-scope review` names every dropped asset, so check them there.

---

## v0.44.0: The asset-scope policy is applied when reading (2026-12-23)

**Apache-2.0 conversion: 2030-12-23** (four years from the release date)

**Goal**: Until now the asset-scope policy of the time of loading and absorbing was fixed into the records, so a change of policy did
not reach observations already absorbed. Observations are now processed without a policy, and the report, the sessions and finalizing
apply the organization's one **active policy** when they read
([#15](https://github.com/sntsoftgit/pqcaton/issues/15)). Changing the policy needs no new collection and no new load. Besides, the
verdicts of a provisioning run now cover L3 commands, provider modules and rollback playbooks
([#16](https://github.com/sntsoftgit/pqcaton/issues/16)).

### What changes for the receiving side

- **pqcota stays at v0.29.0** ([version table](docs/compatibility.md)). The upstream version, ruleset and contract are the same as
  v0.43.0.
- **Installing the new commands is not enough: the record store is converted once.** The commands and the GRANT statement are in
  [the journey](docs/journey.md), "When upgrading to v0.44.0".
  1. Stop the commands, screens and scheduled jobs of **every organization** using the same record store.
  2. Install the v0.44.0 commands and run **v0.44.0's** `pqcaton-decide prepare-store` with the connection of the owner of the merge
     tables. Coming straight from v0.41.0 or earlier it also does the transition of v0.42.0, which needs a superuser's connection, or an
     owner with `BYPASSRLS`. Do not give operating roles `BYPASSRLS`.
  3. Grant roles other than the owner `SELECT, INSERT` on the new tables `pqcaton_merge_processed_observations`,
     `pqcaton_merge_policy_originals`, `pqcaton_merge_policy_activations` and `pqcaton_merge_finalizations` (`SELECT` for read-only
     roles).
  4. Run `pqcaton-decide reprocess` for each organization; `-dry-run` shows it first. If it reports observations whose originals are
     only in the pqcota history, run `absorb` for that organization.
  5. For each organization, adopt the policy in use once with `activate-scope -adopt <file> -operator <name>`, or `-adopt-none` if there
     is none. Until then the report and the sessions on the merge stop.
  6. **Take `-scope-assets` out of the pqcota ingest commands and scheduled jobs.** To finalize a plan in a session opened from a
     results folder, load the latest results once without a policy.
  7. Upgrade the screen and scheduled jobs to a version that uses the v0.44.0 core, only then resume them, and `rereview` the open merged
     sessions.
- **After the conversion, v0.43.0 and earlier can neither read nor write the record store.**
- **`-scope-assets` and `PQCATON_SCOPE_ASSETS` mean something else.** With `PQCATON_DSN` they do not choose the policy: the file given is
  only checked against the active policy. Without `PQCATON_DSN`, the report and the sessions on a results folder use that file's policy as
  before.
- **`activate-scope` does something else.** The first activation can only adopt (`-adopt` or `-adopt-none`). After that it takes only a
  policy finalized by `pqcaton-scope close`, and adds one activation record. It does not reconcile with the pqcota history or check that
  anything was loaded, so it does not need `PQCOTA_DSN`.
- **Finalizing under the active policy changes.** `close` needs `-o`, and the account that runs it needs the writing rights on the record
  store. If the active policy changed after the session was opened, it does not finalize and points to `rereview`.
  - **A session opened under the active policy cannot be finalized without `PQCATON_DSN`.** Giving the same file as the active policy with
    `-scope-assets` is refused too: finalizing that way would leave no record of the finalization in the record store. The same goes for
    rereviewing it and for opening a new round from it.
- **Finalizing a session opened from a results folder checks the plan's evidence in the pqcota history.** It checks only when `PQCOTA_DSN`
  is set, and does not finalize if the evidence of an item chosen for the plan is not in the history or the history cannot be read. Where
  the policy came from makes no difference. The history checks of the other two kinds of session stay as they were: a merged session is
  compared with the merge rebuilt now, and a session scanned from this machine was never loaded into pqcota, so the history is not looked
  at.
- **A session belongs to one organization.** Closing or rereviewing with an `-org` other than the session's is refused. Judgments
  finalized without `-org` up to v0.43.0 stand under `local` in the ledger. With such a ledger, give `-judgments` a new file for the next
  finalization of another organization, and name it with `delta -legacy-local-ledger` when comparing.
- **Merge versions and replay identities change.** The merge version rule is `pqcaton-merge/v2` and the replay rule
  `pqcaton-merge-replay/v3`. Do not compare them as they are with those of earlier versions.
- **Library**
  - `merge.Store` gains six methods: `Reprocess`, `ActivatePolicy`, `PolicyActivations`, `PolicyOriginal`, `PinFinalization` and
    `Finalizations`. Code implementing it must add them.
  - Changed signatures: `localscan.Scan` no longer takes a policy, and `Result.All` is gone. `merge.Rows.ProcessingOf` takes
    `merge.Keys` instead of a processing key string.
  - Added, of use to a screen: `merge.Active`, `ActiveFor`, `ActivatedAs`, `PreviewActivation`; `merge.PlanReprocess`, `Reprocess`;
    `merge.BuildRangeAt`, `report.BuildReplayRangeAt`; `merge.FinalizationOf`, `review.PinnedItems`; `review.Session.PolicySource`,
    `Org`, `OrgFor`; `upstream.CheckPlanEvidence`; `store.OpenPreview`.
  - `provrun` opens the new kinds only as far as the caller declares. `Playbook.Unsupported` still returns L3 and provider
    tasks as unsupported, so a screen that only upgrades the core does not start running them without a confirmation step. `Evaluate` is
    stricter: a playbook with an unsupported task is not judged complete (`ready`, `no-change`, `applied`) even when the record is all
    success. Before, it could be. Added:
    `ParseRollback`; `Playbook.UnsupportedFor`, `Providers`; `EvaluateWith`, `EvalOptions`; `Verdict.CanApply`, `Unverified`; the outcome
    `PreviewReadyCommands` (`ready-commands`); the node state `NodeUnverified`; `Kind`, `Command` and `Provider` of a task; the reasons
    `WhyRewritten` and `WhyProviderVar`.

### What was built

- **Processing without a policy**: absorbing no longer asks for a policy file. Each asset keeps the values a policy is judged on, and the
  merge, the reconciliation and the replay decide from them whether it is managed. pqcota's `AssetPolicy.Managed` still decides which
  assets are managed.
- **Reprocessing**: `pqcaton-decide reprocess` processes the observations absorbed by earlier versions again from the preserved originals.
  It is one ledger line per organization and changes no earlier record.
- **A record of the active policy**: the original policy file and each activation (number, approver, time) are kept per organization in
  append-only tables. The report states which activation's policy it used.
- **Finalized judgments are pinned**: finalizing records the activation number, whether each item was managed, and the evidence in the
  record store. A later change of policy does not change this record.
- **Replay under an earlier policy**: `pqcaton-report -merged -at <commit> -policy <digest>` reads with a policy activated before.
  `-transition` chooses up to which reprocessing the observations of earlier versions are read.
- **Rereview takes a change of policy**: `rereview` keeps the conclusions of items whose evidence and management are the same, and clears
  the signature if the policy changed. Sessions on a results folder are rereviewed too, with `-results`.
- **The activation command is printed**: `pqcaton-scope close -o` prints the `activate-scope` command to run next, ready to paste.
- **Verdicts for L3 commands** (`provrun`): the original text of a command is returned with its line breaks, to show before applying. A
  preview allows only a command skipped because of `--check`, gives `ready-commands`, and returns the list of tasks it could not verify.
  An apply allows no skip. The text of a command is not kept in the run record.
- **Commands Ansible rewrites are refused** (`provrun`): those with a template, a piece Ansible takes away as an option such as
  `creates=/path`, an escape such as `\N{name}`, or a `\` or a space that it drops with a change of meaning. For example, if the file of
  `creates=` exists, the command does not run and is still recorded as successful.
- **Verdicts for provider modules** (`provrun`): a preview allows a skipped check only for a provider whose expected hash the caller says it
  verified before placing it. An apply also needs the hash check of the file on the node to succeed.
- **Verdicts for rollback playbooks** (`provrun`): the preview, the grant and the result follow the same rules as an apply. When to roll back
  is not decided here.
- New cases IC-MG146 to IC-MG185, IC-S35, and IC-PR12 to IC-PR18.

### Worth knowing

- **An asset may show its management as unknown.** This happens for observations absorbed by an earlier version whose originals are
  nowhere. A person must judge it, and it cannot go into a plan.
- **While an observation that can be reprocessed is not**, the report still works but a merged session cannot be finalized.
- **Assets left out of an observation loaded through a policy** are not in the pqcota snapshot. To manage one and put it in a plan, load
  the same results once without a policy and absorb them.
- **What pqcota outputs itself also includes the excluded assets.** `pqcota-inventory` queries and CBOM do not look at the active policy.
- **Nothing changes when only pqcota is used.** `pqcota-ingest -scope-assets` works as before.

### Checked

- **The demo was run end to end with upstream v0.29.0** (observe, reconcile, judge, approve, generate, apply, roll back), along with
  running it again, and with changing the policy and then finalizing and generating without another load.
- **The upgrade from v0.43.0** was run on the demo's record store in the order above with the same GRANT statement. It has not been run on
  a record store in operation.
- **The verdicts for L3, providers and rollback** were checked on real records: playbooks from the upstream generator v0.29.0, run by
  ansible-core 2.16.3 in an isolated container. The review screen does not use these verdicts yet.
- The whole test suite and the Postgres tests, one package at a time, passed. The case, prose and documentation gates passed.
- The results are reported with the summary of the release gate (`make release-check`) when asking for release approval.

---

## v0.43.0: Replaying the merge over a range of the commit ledger (2026-12-22)

**Apache-2.0 conversion: 2030-12-22** (four years from the release date)

**Goal**: The replay of v0.42.0 only went from the start to commit N. It now also takes a start commit, makes the merge from the
records committed in between and reconciles it with the declaration ([#14](https://github.com/sntsoftgit/pqcaton/issues/14)).

### What changes for the receiving side

- **From v0.42.0, only install the new commands.** pqcota stays at v0.29.0 ([version table](docs/compatibility.md)), and the tables
  and rights of the record store do not change, so `prepare-store` is not run again. When upgrading straight from v0.41.0 or earlier,
  do the transition in [the v0.42.0 section](#v0420-a-commit-ledger-and-timeline-to-replay-the-merge-in-record-order-2026-12-20)
  first; the `prepare-store` of v0.43.0 can be used for it.
- **The merge itself does not change.** Merge versions, items, sessions and plans stay the same, so open sessions go on as they are.
- **The identity of a replay changes.** It now includes the start commit, and the replay rule becomes `pqcaton-merge-replay/v2`. The
  identity line of the report and the timeline reads `commits S-E` instead of `commit N`. Do not compare an identity noted down with
  v0.42.0 against one from v0.43.0 as is; replay the same commit again and compare that. The replay of commit N is the same merge as
  in v0.42.0.
- **Library**: no signature of an existing interface or function changed.
  - `merge.ReplayIdentity` gains `From`, and `merge.ReplayView` gains `From`, `FromCommit` and `NoAbsorbInRange`.
  - Added: `merge.Rows.Range`, `merge.BuildRange`, `report.BuildReplayRange`.
  - Range replays, too, are supported on the provided stores (`merge.MemStore` and `PgStore`) only.

### What was built

- **Range replay**: `pqcaton-report -merged -from <start commit> -at <end commit>` makes the merge from the observations absorbed in
  between and the results, processing and detections they brought. A source first absorbed before the range keeps its results.
  Processing and detections are only those made under the processing conditions of the absorbs in the range. `-from 1` is the same as
  leaving `-from` out.
- **Removals and absorb exclusions apply as they stood at the end commit.** An item removed before the range does not come back, and a
  removal cancelled inside the range is lifted.
- **Run source links** of the sources the absorbs in the range use are all included up to the end commit, so a source linked before the
  range and absorbed again in it keeps its run.
- **Target nodes with nothing absorbed in the range** are listed apart from nodes never observed.
- **Read-only**: a range replay, too, cannot open a session or be used to rereview, finalize or remove.
- New cases IC-MG138 to IC-MG145.

### Worth knowing

- **Records from before the transition cannot be split into ranges.** They are all in ledger commit 1: `-from 1` includes all of them
  and `-from 2` or later none. The results used by absorbs in the range, and the removals and exclusions in force at the end commit,
  still apply.
- **A range replay is not compared with the latest merge.** To see what differs between two points, replay each with `-at` and compare.
- The processing conditions are today's policy, as with the replay of v0.42.0.
- **The demo was not run end to end** (the end-to-end column of the version table says "not run").

### Checked

- The whole test suite and the Postgres tests, one package at a time, passed. The case, prose and documentation gates passed.
- The results are reported with the summary of the release gate (`make release-check`) when asking for release approval.

---

## v0.42.0: A commit ledger and timeline to replay the merge in record order (2026-12-20)

**Apache-2.0 conversion: 2030-12-20** (four years from the release date)

**Goal**: The record store keeps the order in which merge records were added, and a past merge can be seen again in that order
([#13](https://github.com/sntsoftgit/pqcaton/issues/13)). Until now the order of records was not kept, so there was no way to tell
when and by which write the merge changed.

### What changes for the receiving side

- **pqcota stays at v0.29.0** ([version table](docs/compatibility.md)). The upstream version, ruleset, contract and fingerprint rules
  are the same as v0.41.0, so upstream is not upgraded.
- **The record store is converted once** (also in [the journey](docs/journey.md), "When upgrading to v0.42.0").
  1. Stop the absorbing commands, screens and scheduled jobs of **every organization** using the same record store. The transition is
     once for the whole database.
  2. Install the v0.42.0 commands and run **v0.42.0's** `pqcaton-decide prepare-store` with a superuser connection or a role that owns
     the merge tables and has `BYPASSRLS`. The merge tables force row-level security, so an ordinary owner cannot see other
     organizations' records and stops without changing anything. Do not give operating roles `BYPASSRLS`.
  3. Grant roles other than the owner `SELECT, INSERT` on **the new table `pqcaton_merge_commits` only** (`SELECT` for read-only
     roles). UPDATE and DELETE are still not granted.
  4. Upgrade the screen and scheduled jobs to a version that uses the v0.42.0 core, and only then resume them.
- **After the transition, v0.41.0 and earlier cannot write to the record store.** The fourteen merge tables get a `merge_seq` column and
  a constraint refuses writes that leave it empty. In turn, v0.42.0 stops on a record store not yet converted and says to run
  `prepare-store`.
- **Records from before the transition all go into ledger commit 1 (`transition`).** Their order among themselves was never recorded,
  so it is not guessed, and no state before commit 1 is replayed. The transition is one transaction; if the fingerprint of an
  organization's records differs between before and commit 1, everything is rolled back.
- **The merge itself does not change.** Merge versions, items, sessions and plans stay the same, so open sessions go on as they are.
- **Library**: no signature of an existing interface or function changed.
  - `merge.Rows` gains `Head` and `Commits`, and `merge.View` gains `Head`.
  - **Replays and the timeline are supported on the provided stores (`merge.MemStore` and `PgStore`) only.** The ledger number on each
    row is an unexported field, so code implementing `merge.Store` itself cannot set it with the public API. On such a store the latest
    merge works as before, but replay and timeline results are not guaranteed.
  - Added: `merge.CommitKind`, `CommitRecord`, `CommitTargets`, `Rows.At`, `Rows.TargetsOf`; `merge.BuildAt`, `ReplayView`,
    `ReplayIdentity`, `KeysDigest`, `NodesAt`, `FixedNodes`, `View.Replay`, `Item.IsReplay`; `merge.BuildTimeline`, `Timeline`, `Slot`,
    `TimelineCommit`; `merge.Transition`, `TransitionReport`; errors `ErrReplayReadOnly`, `ErrReplaySeq`, `ErrReplayNoHistory`,
    `ErrSchemaNeedsTransition`, `ErrTransitionRole`, `ErrTransitionMismatch`; `report.BuildReplay`, `FromReplay`, `ReplayTargets`,
    `TimelineOf`, `CompareReplay`, `ReplayDiff`, `Result.Replay`, `Result.IsReplay`.

### What was built

- **Commit ledger**: when absorbing, filling preserved originals, a removal or its cancellation, an absorb exclusion or its
  cancellation, linking run sources, or a pair of restored numbers adds records, one per-organization number is taken, attached to
  those rows, and the ledger keeps the number, kind, rows added and time recorded. A write that adds no row takes no number. The
  number is taken under a per-organization lock, so concurrent absorbs neither overlap nor leave gaps.
- **Replaying a past merge**: `pqcaton-report -merged -at <commit>` computes the merge again from the records up to that commit and
  reconciles it with the declaration. Its targets also come from the declaration and the records up to that commit, so a later absorb
  does not change a past replay. The report states which line it is and the identity of the replay (organization, commit, computation
  version, processing conditions, declaration and policy digests, target nodes).
- **Read-only**: a replayed merge and its report cannot open a session or be used to rereview, finalize or remove
  (`ErrReplayReadOnly`). The replay mark is inside the merge, so it follows a report rebuilt from the replayed merge.
- **Timeline**: `pqcaton-report -merged -timeline` shows each run of commits with the same merge version as one slot. Each slot has the
  identity of its replay and, for each ledger line in it, the number, kind, rows, time and targets (nodes, observations, items). A page
  holds 20 slots and is turned with `-before` and `-limit`.
- **The record store alone**: both commands need only `PQCATON_DSN`. The replay itself does not read the pqcota history, and neither
  does the timeline. Only when `-at` replays the latest commit and `PQCOTA_DSN` is set does the report also read the history, to build
  the latest merge, compare and show the difference (such as target nodes widened by the history). Without `PQCOTA_DSN`, or if the
  ledger moved in between, the report says it did not compare and why.
- New cases IC-MG127 to IC-MG137.

### Worth knowing

- **The processing conditions are today's policy.** If the policy changed since, the replay is the merge seen under different
  conditions from then; the policy digest in the identity tells them apart.
- **A replay does not read the pqcota history.** Observations not absorbed then are not shown, and neither the target nodes the latest
  merge widens with the history nor the old edge keys it moves are reflected.
- **The demo was not run end to end** (the end-to-end column of the version table says "not run"). The transition was run once on a
  test database (about 17,000 organizations and 170,000 rows) and took 13 seconds; it was not run on a record store in operation. The
  merge tables are locked while it runs.

### Checked

- The whole test suite and the Postgres tests, one package at a time, passed. The case, prose and documentation gates passed.
- The results are reported with the summary of the release gate (`make release-check`) when asking for release approval.

---

## v0.41.0: Upstream pqcota v0.29.0, ruleset v5, new edge keys and v2 snapshot fingerprints (2026-12-20)

**Apache-2.0 conversion: 2030-12-20** (four years from the release date)

**Goal**: take upstream pqcota v0.29.0. Its ruleset is `pqcota-enrich/v5`, its edge keys are JSON arrays instead of values joined with
`|`, and its history folds snapshots by a v2 content fingerprint that also covers the new JCA fields. Move the records v0.40.0 wrote to
the new edge keys, keep the v2 fingerprint with what is absorbed, and add commands to remove a merged item and cancel a removal without
the screen.

### What changes for the receiving side

- **pqcota: v0.29.0** ([version table](docs/compatibility.md)). Take the five repositories at the same tag. The ruleset is
  `pqcota-enrich/v5`.
- **The upstream contract gained JDK and provider fields.** These are additions; no field was removed or renamed.
  - Discovery (`cbom.proto`): `JcaAxes` gains `providers` and `providers_summary`, and `jdk_vendor` and `jdk_version`, which were
    always empty before, are now filled by normalization. `JcaInstance` gains `jdk_runtime`, `jdk_release`, `jdk_mismatch` and
    `providers`. New are the messages `JcaProvider` and `JdkIdentity` and the enum `JcaVersionMethod`. The CBOM property
    `pqcota:jca.instances` carries the same new fields.
  - Provisioning (`plan.proto`): `SnapshotContentReference.format_version` also takes `pqcota-snapshot-content/v2`.
  - Results from collectors older than v0.29.0 leave these fields empty. pqcaton keeps them in snapshots and fingerprints but does
    not show them yet.
- **Upgrade in this order** (also in [the journey](docs/journey.md), "When upgrading to v0.41.0"):
  1. Stop the absorbing commands, screens and scheduled jobs of pqcaton (`absorb`, opening and rereviewing merged sessions,
     absorb exclusions).
  2. Install the v0.41.0 commands and run **v0.41.0's** `pqcaton-decide prepare-store` with the record store's table owner. It creates
     two tables: `pqcaton_merge_observation_fingerprints` and `pqcaton_merge_snapshot_originals_v2`. A role that is not the owner gets
     `SELECT, INSERT` on these two tables only (a read-only role `SELECT`); still no UPDATE or DELETE.
  3. Upgrade the screen and scheduled jobs to a version that uses the v0.41.0 core. Do not resume them yet.
  4. Upgrade every upstream controller program together to v0.29.0 and run upstream `-init-schema` once as the schema owner. It adds
     one column, so the upstream rights stay as they are.
  5. Check that every other reader of the same history is upgraded.
  6. Resume what you stopped in step 1.
  7. Upgrade the JVM collector (`pqcota-jvmscan` · `collector.jar`). The new JCA fields appear in results loaded after that.
     `pqcaton-collectors` now fetches the collectors of upstream v0.29.0.
- **Load and absorb again, and open the ruleset change round.** The ruleset is part of the processing conditions, so observations
  loaded under v4 drop out of the merge, and open sessions stop at the close check until the ruleset change round
  (`pqcota-enrich/v5+pqcaton-plan/v3`) is opened. Sessions and plans of v3 and v4 are refused as before. The first load after
  upgrading upstream makes a new snapshot even when the content is the same.
- **Old edge keys are moved, or held.** v0.41.0 moves the edge detections and removals that v0.40.0 wrote to the new key by
  normalizing their source result again (the kept original first, the history only when it was checked). When it cannot, because the
  old key matches two edges (`ambiguous-edge`), none (`no-matching-edge`), or the result is in neither place
  (`original-unavailable`), the detection stays out of the merge and the removal holds the items it might have covered (its node when
  there are no candidates). Held items are not managed, and finalizing stops (`ErrMergeStale`) until the operator cancels that removal
  with `cancel-removal` and removes what still has to go with `remove-item edge` and its new key. `pqcaton-report -merged` and the
  warnings of `close` list them.
- **Findings whose id holds `|`** in the node id, name, runtime, fork or path get a new id upstream (`pqcota-finding-id/v2`). Judgments
  and plans that pointed to such an asset do not carry over: judge and plan them again. This is rare.
- **Plans refer to snapshots by v2** (`pqcota-snapshot-content/v2`) when the history stored a v2 fingerprint for the snapshot of the
  evidence. Snapshots written before upstream v0.29.0 have none and are referred to by v1 as before.
- **Library**: things changed.
  - `merge.Store` gains `PreservedSnapshotsV2`, and `merge.Ledger` gains `StoredFingerprints`. `upstream.Lookup` and
    `merge.WorkLedger` need `ByContentHashV2` and `SnapshotsByContentHashV1` (`merge.ContentLookup`). Code that implements these
    interfaces must change with them.
  - `review.CheckMerge` takes the number of unmigrated removals as a new last argument. Callers, the screen included, must pass it.
  - `report.EdgeFromIdentity` reads the new JSON key only.
  - Added: `merge.FindByContent` · `SameContent`, `merge.LegacyHashRuleV2` · `LegacySourceOf` · `IsLegacySource`,
    `merge.UnmigratedEdge` · `UnmigratedRemoval` with `Merged.UnmigratedEdges` · `UnmigratedRemovals` · `Held` and `ItemLookup.Held`,
    `report.Result.UnmigratedRemovals`, `merge.IsCurrentEdgeKey` · `LegacyEdgeIdentity`, the v2 fields `Location.DigestV2`,
    `reconcile.SnapshotLocation.DigestV2`, `review.EvidenceSource.SnapshotDigestV2`, `PreservedObservation.SnapshotDigestV2` and
    `Rows.PreservedSnapshotDigestsV2`.

### What was built

- **Moving old edge keys**: detections and removals written with keys joined by `|` are read back from the one source result they came
  from and moved to the JSON key. A legacy observation is read from its snapshot. What cannot be moved is listed with its reason and
  holds its items, as above.
- **`remove-item` and `cancel-removal`**: `pqcaton-decide remove-item edge <key>` and `remove-item asset <node> <runtime> <component>`
  record a removal over every evidence now visible and print the command that undoes it. `cancel-removal <removal>` cancels it once.
  Old keys, unknown kinds, items not in the merge, items already removed and input without a reason or a declaration are refused and
  write nothing.
- **Keeping the v2 fingerprint**: absorbing keeps the v2 fingerprint the history stored for the snapshot (empty when there was none, so
  that "there was none" is kept too) and keeps such snapshots under v2 only; the v1 table holds only snapshots without a stored v2, so
  snapshots that v1 folds together stay apart. Restoring passes the stored v2 as it is.
- **Looking up by v2**: the upstream check and the work folder find snapshots by the stored v2 and, without one, tell the v1 candidates
  apart by their computed v2. Content is the same only if v2 is the same too.
- **Legacy evidence by v2**: the evidence of a legacy observation whose snapshot has a stored v2 is identified as
  `pqcaton-legacy-snapshot/v2`. Records made before v0.41.0 keep their v1 evidence. Checking that the record store and the history
  belong together also compares the kept v2 of legacy observations; records without one are compared by v1 alone.
- New cases IC-MG118 to IC-MG126. The descriptions of IC-S25, IC-P51, IC-P53, IC-MG52 and IC-MG100 changed with the behaviour; the v4
  baseline values of v0.38.0 stay and the v5 values are added beside them.

### Worth knowing

- **The new JCA fields are not shown yet** (JDK and provider versions). They are kept in the snapshots and fingerprints, and showing
  them is left for a later version.
- **The demo was not run end to end with upstream v0.29.0** (the end-to-end column of the version table says "not run"). Only the
  upstream version in the demo guide changed. Moving old edge keys was tested on records built in the tests, not on a record store
  that v0.40.0 wrote in use.
- When the test packages run at the same time against one database, the Postgres tests sometimes fail with a deadlock while the
  upstream history store adds its columns. Run one package at a time (`make test-pg`, `go test -p 1`) and they pass.

### Checked

- The full test suite and the Postgres tests, one package at a time, pass. The case, prose and document gates pass.
- The results are reported with the summary of the release gate (`make release-check`) when asking for release approval.

---

## v0.40.0: Kept originals and history restore, reviewer required, absorbed time, with upstream pqcota v0.28.0 (2026-12-20)

**Apache-2.0 conversion: 2030-12-20** (four years from the release date)

**Goal**: keep the originals of absorbed observations in the record store, so that the merge can be read and judged without the pqcota
history and a lost history can be restored ([#9](https://github.com/sntsoftgit/pqcaton/issues/9)). Block finalizing with an empty
reviewer ([#11](https://github.com/sntsoftgit/pqcaton/issues/11)), give the absorbed time in the merge
([#10](https://github.com/sntsoftgit/pqcaton/issues/10)), and record why a provisioning run failed
([#12](https://github.com/sntsoftgit/pqcaton/issues/12)). Take upstream pqcota v0.28.0.

### What changes for the receiving side

- **pqcota: v0.28.0** ([version table](docs/compatibility.md)). The ruleset (`pqcota-enrich/v4`), contract and fingerprint rules are the
  same as v0.39.0. Take the five repositories at the same tag.
- **Do not upgrade to the upstream v0.29.0 controller programs and JVM collector yet.** Wait for the next core version. Upstream v0.29.0
  stores snapshots with new fields (JDK and provider versions), and v0.40.0, built with the v0.28.0 library, cannot read them. On a node
  with such a snapshot, the report and merged sessions are expected to build the merge from the record store and say that observations
  not absorbed could not be checked, while absorbing, excluding and `restore-history` are expected to stop. This combination was not run.
- **Upgrade in order.**
  1. Stop the commands, screens and scheduled jobs of pqcaton v0.39.0 that absorb (`absorb`, opening and rereviewing merged sessions,
     exclusions).
  2. Upgrade every upstream `pqcota-ingest`, on every host and in every scheduled job, to v0.28.0 **together**, and do not mix it with a
     v0.27.0 ingest. Upstream v0.28.0 changes how the key of a return observation is built, so two versions loading the same node give
     the same switch different keys and make one more observation. The collectors did not change; their order does not matter.
  3. Run `pqcota-inventory -init-schema` once as the upstream schema owner, whatever `PQCOTA_AUTO_DDL` is. Until the two restore tables
     (`pqcota_observation_restores`, `pqcota_restore_closures`) exist, the query commands stop, and with `PQCOTA_AUTO_DDL=0` the writing
     commands too. Without default privileges (`ALTER DEFAULT PRIVILEGES`), grant the upstream query and writing accounts **the two new
     tables only**. Upstream only reads and inserts into them, and there is no new sequence.

     ```sql
     GRANT SELECT ON pqcota_observation_restores, pqcota_restore_closures TO pqcota_read;
     GRANT SELECT, INSERT ON pqcota_observation_restores, pqcota_restore_closures TO pqcota_write;
     ```

     Do not grant `ON ALL TABLES IN SCHEMA`: if pqcaton's merge tables and judgment ledger are in the same schema, the upstream ingesting
     account could then change and delete them (confirmed in v0.35.0). `restore-history` connects with the upstream writing account.
  4. Install the pqcaton commands at v0.40.0 and run **v0.40.0's** `pqcaton-decide prepare-store` with the connection of the record store's
     table owner. Commands of v0.39.0 and earlier do not create the new tables. It creates three tables that keep the originals and one
     that keeps the number pairs of a restore. Give a role that is not the owner `SELECT, INSERT` on the new tables ("When upgrading to
     v0.40.0" in the [journey](docs/journey.md)). UPDATE and DELETE are still granted to no one.
  5. Resume the screens and scheduled jobs stopped in 1 only after each is upgraded to a version that uses the v0.40.0 core.
  6. Running `absorb` once more while the history still has them fills in the originals of observations absorbed before v0.40.0.
- **Finalizing needs the reviewer (#11).** Both judgment and asset-scope sessions require the reviewer and the signature, and a value of
  only spaces counts as empty. The refusal codes are `reviewer` and `signature`; the asset-scope session no longer gives `approval`. A
  screen that reads these codes has to draw the new ones. A session an earlier release finalized with an empty reviewer stays "already
  finalized" when closed again with the same content, and an empty reviewer already in the ledger is read as it is.
- **The merge is built from the record store alone (#9).** The pqcota history is used only to check for observations not absorbed. When
  the history cannot be checked (unreachable, not matching, behind, changing while read, or a failed query), the report and merged
  sessions still give the merge and say that observations not absorbed could not be checked, with the class (`history-unreachable`,
  `history-mismatch`, `history-changed`, `history-query-failed`). Absorbing and excluding still stop.
- **Finalizing is not blocked when the check could not be done.** The close receipt gets an optional `merge` field with the merge version
  and whether the check was done, and if not, its class. No connection details are written.
- **The merge version counts every absorption.** Up to v0.39.0 it counted only the absorbed observations still in the upstream history. So
  in an installation where pruning has removed absorbed observations from the history, **the upgrade alone changes the version, and open
  merged sessions can go to rereview.** After the upgrade, pruning the history no longer changes the version and causes no rereview. A pruned source is read from its kept original and is not shown as unavailable.
- **Observations absorbed before v0.40.0 are listed as needing the history.** Their originals are not in the record store, so their
  evidence is read from the history only when the check passes.
- **After a restore, only the history restored last is used.** In the history from before the restore, or in an earlier restore, absorbing
  and excluding stop with `superseded-restore` before writing. Point `PQCOTA_DSN` at the restored history.
- **Library**: some things changed.
  - `merge.Store` gains `PreservedSources`, `PreservedSnapshots` and `RecordEpoch`. Code that implements this interface itself has to
    follow.
  - `merge.Build` returns a `View` instead of an error when the history cannot be checked, with the reason in `View.Check`
    (`UpstreamCheck`, `Class()`). `View.NeedsHistory` gives the numbers that need the history, and `View.Absorbed()` the number of
    absorptions, the number reproduced and the last absorbed time. The report gives the same through `Result.UpstreamCheck()`.
  - On a restored history the observation numbers `merge.WorkFolder` gives are history numbers. Move them to record numbers with
    `merge.RecordNumbers` before passing them to absorbing or excluding.
  - Added: `merge.Restorer`, `RestoreTarget`, `ErrRestoreVerify`, `merge.Unreachable`, `ErrHistoryUnreachable`,
    `merge.ErrPreservedCorrupt`, `merge.MismatchSuperseded`, `store.ReceiptMerge`, `decision.Approval`, and `Reason` in the provisioning run
    record.

### What was built

- **Kept originals (#9 requirements 1 to 3)**: absorbing writes the original results, the snapshot, the observation metadata and the load
  attempts in the same transaction as the absorption. The same content is stored once by digest; the digest is computed again when read,
  and a difference is refused with `ErrPreservedCorrupt`.
- **History restore (#9 requirement 6)**: `pqcaton-decide restore-history` puts the kept observations into an empty history, per node in
  their order and with their observation keys (upstream v0.28.0's restore path). pqcota numbers them again; the record store keeps the
  pairs, so sessions, plans and the judgment ledger keep their numbers. Observations loaded without sources, absorbed without keeping,
  whose key basis was not kept, with a part of the original missing, or excluded are left out with the reason. At the end it checks keys,
  snapshot digests, the order per node and that nothing is left unabsorbed. `-dry-run` writes nothing, and a stopped run continues when
  run again. A restored history is still recognized after pruning, through pqcota's restore records.
- **A check for a history behind the record store (#9 addendum)**: per node, when the largest number an absorption or an exclusion points
  to is larger than the history's largest number for that node, it is `history-behind`. This catches a history restored from an older
  backup. Pruning never removes a node's latest observation, so a pruned history is not caught.
- **Absorbed time (#10)**: each absorption keeps the time the store first wrote it (`created_at` in Postgres), and absorbing the same
  observation again does not move it.
- **Why a provisioning run failed (#12)**: screen 04's record callback adds one code from a closed list as `reason` to a `failed` or
  `unreachable` result: `become-password`, `become-failed`, `sshpass-missing`, `auth`, `host-key`, `connect`, `timeout`, `module`,
  `other`. It classifies only by fixed sentences measured with ansible-core 2.16.3 and by which fields the result has, and still writes no
  message. An older record gives empty, an unknown value `other`. Password login needs `sshpass` on the controller.
- **Upstream v0.28.0's return key**: when the same results are loaded under conditions X, Y, then X again, upstream builds the key of the
  last X from the previous observation's key (v2). The work folder reads both v2 and the v0.27.0 key (v1), and on a restored history
  computes a v1 key with the original number.
- New cases IC-F8, IC-PR9 to IC-PR11, IC-MG102 to IC-MG117. The descriptions of IC-MG27, 28, 29, 30, 44, 51, 52, 68, 71, 72, 88, 91, 92
  and 104 follow their changed behavior.

### Worth knowing

- **Restoring was not run on a real history holding v0.27.0 return keys (v1).** The current upstream cannot make v1 keys, so the test
  turns the kept observations of the record store into the v0.27.0 form.
- **The demo was not run end to end with upstream v0.28.0** (the end-to-end column of the version table says "not run"). Only the
  upstream version in the demo guide changed.
- During testing, one Postgres test failed once with a deadlock while the upstream history store created its schema, and did not repeat
  when run again. The cause was not found.

### Checked

- The full test suite and the Postgres tests (`PQCOTA_TEST_DSN`, nothing skipped) pass.
- The results are reported with the summary of the release gate (`make release-check`) when asking for release approval.

---

## v0.39.0: Asset-scope rules that apply to one node, and the new identity of source results, with upstream pqcota v0.27.0 (2026-12-20)

**Apache-2.0 conversion: 2030-12-20** (four years from the release date)

**Goal**: take upstream pqcota v0.27.0. An asset-scope rule can apply to one node only
([pqcota#10](https://github.com/randyinthedev-hash/pqcota/issues/10)), and the merge, absorption and reconciliation follow the identity of
source results changed in upstream v0.26.1 and the loading behavior changed in v0.27.0.

### What changes for the receiving side

- **pqcota: v0.27.0** ([version table](docs/compatibility.md)). The ruleset (`pqcota-enrich/v4`), contract and fingerprint rules are the
  same as v0.38.0. Take the five repositories at the same tag.
- **Upgrade in order.**
  1. **Before upgrading the first ingest**, stop the commands, screens and scheduled jobs of pqcaton v0.38.0 that absorb (`absorb`, opening
     and rereviewing merged sessions, exclusions). v0.38.0 cannot absorb results loaded under the new identity, and such results can be
     loaded while the hosts are upgraded one by one. If they are not stopped, an absorption can fail partway, and the absorptions finished
     before the failure stay recorded.
  2. Upgrade every upstream `pqcota-ingest` that loads results, on every host and in every scheduled job. Upstream v0.26.1 adds a column to
     the refusal table, so with `PQCOTA_AUTO_DDL=0` run upstream `pqcota-inventory -init-schema` first. After that, do not go back to an
     earlier ingest on the same database.
  3. Then upgrade the collectors on the nodes (the v0.27.0 collectors that `pqcaton-collectors` fetches). An earlier ingest does not accept
     their signatures.
  4. Upgrade pqcaton to v0.39.0. Resume the screens, commands and scheduled jobs stopped in 1 only after each is upgraded to a version that
     uses the v0.39.0 core. If only the commands are upgraded and a screen keeps an earlier core, absorbing from that screen still fails.
  5. Deploy a policy with a `node` column only after everything that reads the policy file (`pqcota-ingest`, pqcaton and screens built on its
     core) is upgraded.
- **A policy without `node` rules gives the values of v0.38.0.** The policy digest, processing conditions, merge version, the session's
  merge record and the exclusion fingerprint are unchanged, so open sessions and merge records are used as they are. This was tested with
  values computed by the v0.38.0 code from fixed inputs and with a session file written by v0.38.0.
- **A policy with `node` rules gives other values.** Its digest starts with `scope-policy-v2:`, the representative of the processing
  conditions starts with `pqcaton-processing-nodes/v1:`, and the session's merge record carries the processing conditions per node
  (`node_processing_keys`). Using such a policy for the first time changes the processing conditions: load and absorb under it again, then
  open a new session. A session opened under the earlier policy stops at the close check.
- **Commands of v0.38.0 and earlier, and tools built on that core (screens included), do not know the `node` column.** Reading it, they
  apply the rule to every node; saving the policy, they drop the column.
- **Loading the same results again under another policy makes a new observation** (upstream v0.27.0). The advice after a policy was
  reverted is therefore split three ways (see "What was built").
- **Library**: some signatures changed.
  - `merge.Compute` and `merge.Build` take `merge.Keys` instead of a processing-conditions string. Wrap one with `merge.SingleKey`, or get
    them from a policy with `merge.CurrentKeys` or `merge.KeysOf`.
  - `observerun.RunSources` takes a ledger lookup (`resultid.Lookup`). A failed lookup ends with `observerun.ErrSourceLookup` and a different
    stored content with `resultid.ErrConflict`, and nothing is returned.
  - Added: `resultid.Resolve`, `OfRule` and `OfV1`, `scope.HasNodeRules`, the `Reload` and `Newer` fields of `upstream.MissingError` and
    `Unknown()`.

### What was built

- **Rules for one node (the `node` column)**: a policy with `node` rules is written with the six-column header, one without keeps five
  columns. Only an empty value means every node; `*` is a real node ID. The value is the source node ID (the node of the collected result),
  not the display name in the declaration. A `node` rule has an identity of its own form, so it never matches an old rule whatever the
  fields hold. It is kept through a review session.
- **Processing conditions per node**: the merge, absorption, work folder and exclusions judge each observation under the processing
  conditions of its node. In the reconciliation report an asset excluded by a `node` rule is excluded by policy (`EXCLUDED_BY_POLICY`) on
  that node only.
- **The identity of source results**: each result is linked to the row with the new identity (v2) in the ledger, or, if there is none, to
  the row with the old identity (v1). Once a row is chosen, the stored and the received result are compared by content, and a difference
  stops instead of linking. Absorption, the work folder and linking run sources all use this one rule. When `absorb -results` cannot read
  the ledger while linking run sources, it stops and says the observations counted above were written and no run source was linked.
- **Three kinds of advice after a policy revert**: when a node's latest observation is not under the current policy, whether loading the
  results of the reconciled folder again fixes it is judged by upstream's rule. If it does, the advice is to load these results again; if
  they were already loaded under this policy and sending them again does not help, to load the results of the latest observation or collect
  again; if it cannot be told, to collect again.
- New cases IC-S32 ~ IC-S34, IC-MG93 ~ IC-MG101.

### What to know

- **A baseline archive whose policy digest is `scope-policy-v2:` gets `v2-` in its name.** Policies without `node` rules are unchanged.
- Rows with the old identity (v1) cannot be made with upstream now, so the tests used a ledger stand-in that stores the v1 identity.
  Upgrading on a real history written by upstream v0.21.0 was not run.
- **The demo was not run to the end with upstream v0.27.0** (the end-to-end column of the version table says "not run"). Only the upstream
  version in the demo guide was changed.

### What was checked

- All tests and the Postgres tests (`PQCOTA_TEST_DSN`, nothing skipped) passed.
- For a policy without `node` rules, the five values (policy digest, processing conditions, merge version, the session's merge record and
  the exclusion fingerprint) equal the values computed by the v0.38.0 code. This is compatibility for the tested inputs, not a claim that
  all of upstream's normalization is unchanged.
- The results are reported with the release gate (`make release-check`) summary when the release is approved.

---

## v0.38.0: Stopping when the pqcota history was replaced, and steps to restart such an organization, with upstream pqcota v0.21.0 (2026-12-16)

**Apache-2.0 conversion: 2030-12-16** (four years from the release date)

**Goal**: not to count an observation that was never absorbed as absorbed after the pqcota history was created anew, and to say how such an
organization starts again ([issue #8](https://github.com/sntsoftgit/pqcaton/issues/8)).

### What changes for the receiving side

- **pqcota: v0.21.0** ([version table](docs/compatibility.md)), the same as v0.37.0. The ruleset, contract, fingerprint rules and the
  tables of the record store are unchanged. An installation on v0.37.0 has nothing to prepare. One that uses the merge and comes from
  v0.35.0 or v0.36.0 first creates the table that v0.37.0 added, with `pqcaton-decide prepare-store`.
- **If the history was replaced, the commands that use the merge now stop** with `the pqcaton record store and the pqcota history do not
  belong together`, and write nothing. They went on before. This also appears if the history was replaced on an earlier version. First check
  that `PQCOTA_DSN` and `PQCATON_DSN` are the two databases used together; if the history was really replaced, follow
  [the steps to restart](docs/journey.md#restarting-an-organization-whose-history-was-replaced).
- **Go 1.26.12 is required** (1.26.11 before). With the default setting (`GOTOOLCHAIN=auto`) the go command fetches it by itself;
  otherwise install it first. This is a security update, described under "What was fixed".
- If the history was not replaced, the merge version is the same as in v0.37.0 and open merged sessions stay valid. A copy restored from a
  backup and observations removed by retention are not a mismatch.
- Commands of v0.37.0 and earlier, and tools built on that core (screens included), do not detect a replaced history.
- **Library**: additions only. `merge.Build`, `AbsorbNode`, `Absorb` and the exclusion calls can now return `merge.ErrHistoryMismatch`.
  Failed history reads while absorbing or excluding now carry `merge.ErrQueryFailed`.

### What was built

- **Detecting a replaced history**: for every number that an absorption or an effective exclusion points to, the node, observation key,
  processing conditions and ruleset are compared with the observation that has this number now. An observation ingested without a source
  is compared by the content digest of its snapshot. This comes before "already absorbed" and "excluded", and the store compares again
  inside the writing transaction. `absorb` checks every target node before it writes anything.
  - `merge.HistoryMismatchError` names the organization, the observation number, the recorded node and the current node.
    `merge.CheckHistory` runs only the check.
- **Steps to restart an organization whose history was replaced** ([journey](docs/journey.md#restarting-an-organization-whose-history-was-replaced)):
  keep the merge tables, judgment ledger, sessions, plans and state directory as one set, and start again with an empty database and a new
  work folder. How to close the old records depends on whether the database and the account are shared with other organizations.
- New cases IC-MG88 ~ IC-MG92.

### What was fixed

- **An observation that was never absorbed was counted as absorbed** (from v0.35.0). Absorptions were matched by observation number only,
  and a history created anew numbers from 1 again. `absorb` skipped such an observation as already absorbed and the report did not list it
  as unabsorbed, so a session could be finalized without it. From v0.37.0 an exclusion could apply to another observation in the same way.
- **A missing right on the record store was reported as a missing right on the pqcota history** (from v0.35.0). It happened in `absorb`,
  the merged sessions and the merged report, and from v0.37.0 in the exclusion commands. The commands did stop; only the advice named the
  wrong store. The error now names the store whose rights are missing.
- **Security: Go 1.26.12, which fixes three `net/http` advisories, is now required, and `golang.org/x/net` goes from v0.62.0 to v0.64.0**
  (advisories published 2026-12-08). `govulncheck` reported call paths to all three from `pqcaton-collectors` and the runner
  (`saas/runner`), whose code is the same as in v0.37.0. The tool finds paths the code could reach; it does not judge whether the conditions
  for the problem are met. Reading the code against those conditions gave the following. We did not try to reproduce any of them.
  - [GO-2026-7049](https://pkg.go.dev/vuln/GO-2026-7049): if a client sends an unencrypted request to a server through an `https://` proxy and
    then an HTTPS request to the same server, the proxy can see its content. `pqcaton-collectors` sends HTTPS requests only, so it does not
    meet this condition. The runner could, when it uses an `https://` proxy, `PQCATON_API` is an `http://` address and the server redirects
    to HTTPS.
  - [GO-2026-7051](https://pkg.go.dev/vuln/GO-2026-7051): processing a very long, invalid host name uses excessive CPU. The names these two
    programs handle come from a fixed or configured address and from redirects sent by the server. It applies only when such a name arrives.
  - [GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052): this happens when an HTTP server or `ReverseProxy` handles a very large number of
    trailers. Both programs are HTTP clients, and neither the commands nor the runner in this repository contain an HTTP server or a
    `ReverseProxy`, so we found no place that is actually affected.

### What to know

- **A replacement whose numbers do not overlap is not detected.** If the new history has no observation with that number, it looks the same
  as one removed by retention. After replacing a history, follow the steps to restart even when no error appears.
- Do not empty only the merge tables. If the old judgment ledger stays, `delta` may answer that nothing changed.
- An absorbed observation that is no longer in the history takes one more query each time a merge is made. How much this adds when many were
  removed was not measured.

### What was checked

- All tests and the Postgres tests (`make test-pg`, nothing skipped) passed.
- The steps to restart were run with the commands on an isolated Postgres where two organizations share the databases. Restarting on the
  screen, and restarting with an observation to exclude, were not checked.
- The results are reported with the release gate (`make release-check`) summary when the release is approved.

---

## v0.37.0: Excluding observations that cannot be reproduced, and a new round that hands a results-folder session over to the merge, with upstream pqcota v0.21.0 (2026-12-10)

**Apache-2.0 conversion: 2030-12-10** (four years from the release date)

**Goal**: open two places that blocked judging on the merge. One observation that cannot be reproduced no longer blocks finalizing for
good once a person records the decision ([issue #7](https://github.com/sntsoftgit/pqcaton/issues/7)), and a session opened from a results
folder is handed over to the merge ([issue #6](https://github.com/sntsoftgit/pqcaton/issues/6)).

### What changes for the receiving side

- **pqcota: v0.21.0** ([version table](docs/compatibility.md)), the same as v0.36.0. The ruleset, contract and fingerprint rules are
  unchanged, so the workspace, sessions, plans and the pqcota history are used as they are.
- **An installation that uses the merge creates one table in the record store before upgrading**, even if it excludes nothing. Without
  the table (`pqcaton_merge_absorb_exclusions`) the commands that read the merge stop instead of reading "no exclusions". Put the table
  owner's connection in `PQCATON_DSN` and run the command of this version once. It creates only the missing tables and absorbs nothing.

  ```bash
  pqcaton-decide prepare-store -org <organization>
  ```

  If you cannot run commands as the owner, run the same command as the writing role: it prints the SQL for the owner to run and stops. An
  installation that writes as another role grants rights on the new table and sequence only (adjust the role name). A read-only role gets
  `SELECT` only.

  ```sql
  GRANT SELECT, INSERT ON pqcaton_merge_absorb_exclusions TO pqcaton_app;
  GRANT USAGE ON SEQUENCE pqcaton_merge_absorb_exclusions_seq_seq TO pqcaton_app;
  ```

- **Do not run `absorb` to create the table.** It goes on to absorb. It also records an observation it cannot reproduce, as not
  reproduced; such an observation can no longer be excluded, and is not processed again when its policy file turns up. If there is an
  observation to exclude, exclude it first and then run `absorb`.
- **Upgrade every installation that shares the record store together.** Commands of v0.36.0 and earlier, and tools built on that core
  (screens included), do not know exclusions: they count an excluded observation as unabsorbed and may absorb it. The new table does not
  change how v0.36.0 works, so it can be created ahead of time.
- Without any exclusion the merge version is the same as in v0.36.0, and merged sessions opened on v0.36.0 stay valid. Excluding or
  cancelling changes the version, so merged sessions opened before it go to `rereview`.
- **Library**: the `merge.Store` interface has two more methods (`ExcludeObservation`, `CancelExclusion`). Code that implements the
  interface itself has to follow. Everything else is additions; nothing was renamed or removed.

### What was built

- **Excluding an observation from absorbing** (`exclude-observation`, `cancel-exclusion`, issue #7): a person takes an observation that
  cannot be reproduced, because it was ingested under an older ruleset or its policy file is lost, out of the merge's input, with a reason.
  No absorption is recorded.
  - `-dry-run` writes nothing and shows, for each source result of the observation, whether a result already absorbed stands in for it, and
    a fingerprint. `-confirm` records the exclusion only if the fingerprint is still the same right before writing. An observation that can
    be absorbed, is already absorbed, or was ingested without a source is refused.
  - To stand in, one absorbed result must have observed the same node and unit at a later time, be processed under the current conditions and
    cover every layer to keep. Whether the collector could access everything is still not in the result, so it is shown as a range to accept.
  - Items of a unit that nothing stands in for are not "detected" but "not confirmed" (`newer-result-excluded`). This is recounted for every
    merge; the judgment at the time of recording stays on record.
  - The report and the output of `close` show excluded observations apart from unabsorbed ones, with the reason and the judgment.
    Observations pruned from the history after they were excluded are counted separately. A cancellation keeps the record and the
    observation blocks finalizing again.
- **A round that hands a results-folder session over to the merge** (`new-round -merged`, issue #6): opens a new session on the merge under
  the same upstream ruleset, asset-scope policy and organization. Earlier conclusions are carried only as reference values, also where the
  evidence looks the same. The archive of the old session, the change report and the round marker are one transaction. The session's
  `merge_change` and the report's `to_merge_version` record it. In the library, pass the merge version confirmed with
  `rulesetround.PreviewMerge` in `Request.Merge`.
- **Preparing the tables** (`prepare-store`): creates only the missing tables of the record store and absorbs nothing. The message for
  missing tables now points to this command instead of `absorb`.
- New cases IC-MG74 ~ IC-MG87.

### What to know

- For a unit with a weak deployment key (such as a jar name), or a result that does not say what it covered, observing again does not clear
  `newer-result-excluded`. Only cancelling the exclusion does.
- An undeclared item that becomes "not confirmed" moves to the past list and is no longer a required judgment.
- A session opened by scanning this machine cannot be handed over to the merge, because it records the label given to the machine, not an
  organization. Open a new one with `open -merged`.

### What was checked

- All tests and the Postgres tests (`make test-pg`, nothing skipped) passed. The merge version without exclusions was compared with the
  value computed by the code of v0.36.0.
- The results are reported with the release gate (`make release-check`) summary when the release is approved.

---

## v0.36.0: The rest of issue #5, load state of the work folder, run sources, and per-side and per-unit states, with upstream pqcota v0.21.0 (2026-12-10)

**Apache-2.0 conversion: 2030-12-10** (four years from the release date)

**Goal**: finish [issue #5](https://github.com/sntsoftgit/pqcaton/issues/5). v0.35.0 shipped the merge on absorbed records; the
consumer functions that compare the work folder with the history, and the states the issue asked for item by item, are added here.

### What changes for the receiving side

- **pqcota: v0.21.0** ([version table](docs/compatibility.md)), the same as v0.35.0. No schema, privilege or ruleset change: the
  workspace, sessions, plans and the record store are used as they are.
- **`pqcaton-decide absorb -results <results-dir>`** also links each result in that folder to the observation run that produced it,
  read from the run record an observation run leaves there. Only what the record vouches for is linked: a finished run, files whose
  content matches the digest recorded for them, and results for the node of their slot. A run that did not finish and an old record
  without file digests link nothing and say why. Without the flag, or for a folder without a run record (results gathered outside an
  observation run), nothing is linked and the merge works as before.
- **Linking run sources changes the merge version** when there are any, because they decide the state of JVM deployments; a session
  opened before the link is sent to `rereview`. Without run sources the version is computed as in v0.35.0, so sessions opened on
  v0.35.0 stay valid.
- **The merge states have one new reason.** A JVM deployment whose latest result is not from the node's latest JVM run is "not
  confirmed" with `not-in-latest-run`. A JVM result without a run source keeps its detection and times, and only its participation in
  the latest run is marked unverifiable (`Item.RunUnverifiable`). Results without run sources are never judged by a run they may not
  have joined.
- New fields only; nothing was renamed or removed, so library callers keep compiling.

### What was built

- **Load state of the work folder** (`merge.WorkFolder`, `merge.WorkFolderDir`), per source node: whether each result is stored as a
  source result, whether one observation processed the node's whole result set under the current ruleset and asset policy (upstream
  `NormalizeSources` → `SourcesKey` → `ObservationKey`, and `normalize.ProcessingKey`), "unverifiable" with a content check on legacy
  history, and whether the results are older than the history or the times cannot be compared, per unit (node, collector and for JVM
  the deployment key, the merge's units: `WorkNode.Units`); an old OpenSSL result is not hidden by a newer JVM result in the same
  folder, and the node's value is the worst of its units. While the node is not loaded under the
  current conditions, the items of all its results come back as unloaded evidence with the merge's item keys, stored or not.
- **Before an observation** `merge.Unloaded` returns the chosen nodes whose work-folder results are not loaded yet, and
  `merge.ModeFrom` says whether merging is enabled (both `PQCOTA_DSN` and `PQCATON_DSN` set) without opening a connection.
- **Run sources**: `observerun.RunSources` reads the current-generation run record of a results folder; carried files link to the run
  that observed them. Only a finished run's files whose digest matches their slot and whose results are for that slot's node are linked.
- **Items**: the checked time apart from the last detection time (`CheckedNs`), the collectors, the absorbed observation numbers of
  each piece of evidence, and the state per unit (`Item.Units`), so an external CBOM keeps its own state beside the run observations.
- **Edges**: the merged report carries the state of each end (`Result.EdgeSides`): detected, not in the latest result, or no result
  on that side.
- **Lookup** (`View.Lookup`): an item of the current merge with its preserved evidence, removed items included, which source results
  can no longer be read after an upstream prune, and its removals. A removal now pins its target observation numbers in its scope
  (the stored JSON, no schema change), so reprocessing the same result later does not add to them; those later observations are listed
  apart as related. Removals recorded by v0.35.0 have no pinned targets and say so.
- **Evidence of a finalized judgment** (`View.Judged`, `review.JudgedRefs`): a merged session now pins each piece of evidence to the
  record it came from (source result, processing key, the observation numbers that had absorbed it), in new optional fields of the
  session file (`source_result`, `processing_key`, `observations`). They do not go into the plan or the basis hash. The lookup follows
  only the pinned records and checks the content fingerprint, so a newer result with the same content, a reprocessing under another
  policy or a removal does not change a finalized judgment's evidence; only whether the original can still be read changes. Merged
  sessions opened on v0.35.0 have no pins: their evidence is reported as unpinned rather than guessed.
- New cases IC-MG59 ~ IC-MG73. `make test-pg` now also prints the messages of failing tests (lines with the DSN are filtered).

### Decisions written down for issue #5

- The pqcaton record store is the preserved source of the merge rather than a cache, so the merge survives an upstream prune.
- There is no "not detected in the latest result" state: no collector contract says what range a result covered. An item missing from
  the latest result is "not confirmed".
- A declared asset that was removed stays in the reconciliation as UNOBSERVED with its removal shown, until it is judged or taken out
  of the declaration. A removed undeclared item leaves the judgment.
- The observation run handles Linux nodes only; cng results loaded separately are merged by the same rules as other collectors.

### What was checked

- All tests and the Postgres tests (`make test-pg`, nothing skipped) passed.
- The results are reported with the release gate (`make release-check`) summary when the release is approved.

---

## v0.35.0: Judging on the merge of the latest results per node and collector from observations taken apart, with upstream pqcota v0.21.0 (2026-12-09)

**Apache-2.0 conversion: 2030-12-09** (four years from the release date)

**Goal**: nodes observed at different times can be judged in one session. The observations in the pqcota history are absorbed into the
pqcaton record store into a merge of the latest results per node and collector (for JVM, per deployment key), and reports and review sessions open from that merge. Finalizing and
showing changes compare the merge the session was opened from and the rule of the judgment ledger. Upstream is v0.21.0, which carries
pqcota#9 (linking source results).

### What changes for the receiving side

- **pqcota: v0.21.0** ([version table](docs/compatibility.md)). The ruleset (`pqcota-enrich/v4`), contract and fingerprint rules are
  the same as v0.20.0, so the workspace, sessions and plans are used as they are. Upstream v0.21.0 adds four tables and four columns of
  the observation table to the database, so run upstream `-init-schema` with the role that owns the tables first, then upgrade pqcaton and the
  upstream tools. The demo takes the five upstream repositories at v0.21.0.

  On an installation that gave no default privileges (`ALTER DEFAULT PRIVILEGES`), `-init-schema` alone does not give the existing
  reading and ingesting accounts rights on the new tables. Upgraded like that, pqcaton names the missing privilege and does not start,
  and an upstream ingest is refused without writing anything. After updating the schema, the upstream table owner grants rights **only on
  the four tables and the one sequence upstream created** (the account names are upstream's; use your installation's). Do not grant
  `ON ALL TABLES IN SCHEMA`: if pqcaton's merge tables and judgment ledger are in the same schema, the ingesting account could then
  change or delete those records, and row-level security does not stop that within the same organization. The judgment ledger
  `pqcota_judgments` starts with `pqcota_` but is pqcaton's table, so do not pick by prefix.

  ```sql
  GRANT SELECT ON pqcota_source_results, pqcota_observation_sources, pqcota_load_attempts, pqcota_load_attempt_sources TO pqcota_read;
  GRANT SELECT, INSERT, UPDATE, DELETE ON pqcota_source_results, pqcota_observation_sources, pqcota_load_attempts, pqcota_load_attempt_sources TO pqcota_write;
  GRANT USAGE ON SEQUENCE pqcota_load_attempts_id_seq TO pqcota_write;
  ```
- **The judgment ledger table has a new column `basis_rule`.** It records the rule each judgment's basis was counted with. Opened with
  the rights that created the table (DDL rights), the column is added by itself. If you use a connection without DDL rights so that
  row-level security applies, the table owner runs this statement before upgrading; otherwise the ledger does not open and names the
  statement for the owner. The review screen on the same ledger needs the same column.

  ```sql
  ALTER TABLE pqcota_judgments ADD COLUMN IF NOT EXISTS basis_rule TEXT NOT NULL DEFAULT '';
  ```

  Rows from before the column keep an empty value and are read under the old rule. An unknown rule is neither written nor read.
- **Judging on the merge.** There are new commands ([running it on the merge](docs/journey.md#running-it-on-the-merge-from-v0350)),
  and a new connection `PQCATON_DSN` (the pqcaton record store) is needed ([environment variables](docs/environment-variables.md)).
  - The merge picks the latest result per node and collector. JVM has a result per deployment, so it picks per deployment key. A new
    OpenSSL observation therefore does not replace an earlier JVM observation.
  - `pqcaton-decide absorb`: absorbs the observations of the nodes that link to the declaration. Processing conditions are reproduced
    only with the policy files given. An observation with source results that is not reproduced is kept as a record only and makes no
    detections. An old observation ingested without a source before upstream v0.21.0 has no source result to reproduce, so the managed
    assets and communications left in its snapshot are kept as "unverifiable" evidence. The seven tables of the record
    store (`pqcaton_merge_*`) are created with DDL rights; without them the statements for the owner are named.
  - `pqcaton-report -merged`: the report built from the merge. It only reads; it does not absorb.
  - `pqcaton-decide open -merged`, `rereview`, `close -decl` of a merged session, `delta -merged`.
  - A merged session's plan points each piece of evidence to a pqcota snapshot that holds it with the same content. An item with no
    evidence, or with no such snapshot, is refused with the new reason `no-snapshot`.
  - The paths that open from a results folder or a scan of this machine stay as they are. Judgments finalized on those paths go to
    `delta` without `-merged`, and judgments finalized from a merged session go with `-merged`. On a mismatched input `delta` stops
    and names the right one.
- **After a policy is rolled back, the remedy is "observe again".** From upstream v0.21.0, ingesting the same result under the same
  processing conditions again returns the first observation and does not move the node's latest. So the missing-reconciliation message
  names every rolled-back node and says to observe them anew and ingest that. When nodes never ingested are mixed in, both remedies are
  given.
- **Peers outside the scope are written "off-scope peer"** (issue #3). The topology picture's label and the text report no longer ask
  for a decision, since communication edges do not go into the review queue.
- **An UNOBSERVED asset is a recollection candidate only when an observation layer is missing on the same node** (issue #4). Library
  users have one change to make: the last argument of `reconcile.Engine.Reconcile` went from `[]string` to `reconcile.NodeGaps` (the
  missing layers per declared node ID), so callers that passed the combined list show up at compile time. `report.Result` gains
  `AssetGapsByNode`.

### What was built

- `pkg/inventory/merge`: absorbing, computing the merge, the effect of removals and their cancellation, a consistent upstream read and
  the merge version, with memory and Postgres stores.
- `pkg/inventory/review`: opening, rereviewing and checking the finalization of a merged session, and checking the evidence snapshots.
  The basis is computed in one place (`Session.Basis`), and old sessions keep the same basis hash.
- `pkg/inventory/decision`: the rule of the judgment ledger (`BasisRuleMergeV1`) and the rule check of `delta`.
- `pkg/inventory/upstream`: `MissingError`, which splits missing nodes into rolled back and not ingested, and the source result
  identifier `SourceOf`.
- The release gate: the version table writes the development tree's combination (the `main (unreleased)` row) apart from the latest
  release. A release with the unreleased row left is refused by `rc compat`.
- New cases IC-MG1 ~ IC-MG58 · IC-S31 · IC-R30 ~ IC-R33 · IC-RC4. IC-S26 · IC-S30 · IC-R4 · IC-E3 · IC-RC2 were revised.

### What was checked

- All tests and the Postgres tests (`make test-pg`, nothing skipped) passed. The merge and upstream lookup tests ran the upstream
  ledger on a real Postgres too, ten times over under the race detector.
- **The upgrade privilege steps were run for real.** With the three upstream accounts (schema, ingest, read) without default
  privileges and pqcaton's tables (the judgment ledger and the seven merge tables) in one database and schema, the order was v0.20.0
  ingest → v0.21.0 `-init-schema` → the SQL above → v0.21.0 ingest. The ingest made an observation with sources, and the reading
  account read the four new tables. The upstream accounts had no rights at all on the eight pqcaton tables. Granting
  `ON ALL TABLES IN SCHEMA` instead was confirmed to give the ingesting account UPDATE and DELETE on all eight.
- **The command demo ran to the end as the README says.** With the release candidate tree and the five upstream repositories
  (v0.21.0) side by side, the four commands of the demo guide's "Running it" section (`up.sh`, `demo.sh`, `extend.sh`, `down.sh`) ran in
  a dedicated Docker daemon (dind) apart from the shared demo. All four exited with 0 (about five minutes), and `extend.sh` went once
  through observe → reconcile → judge → approve → generate → apply → roll back. Before the tag, the README's
  `git clone --branch v0.35.0` was replaced by a checkout of the candidate tree. This demo is the evidence for the existing command
  path; the evidence for the new merge commands is the tests above (IC-MG1 ~ IC-MG58).
- The results are reported with the release gate (`make release-check`) summary when the release is approved.

---

## v0.34.0: The first version of the public core without the screen, with free production use on up to 3 managed nodes (2026-12-03)

**Apache-2.0 conversion: 2030-12-03** (four years from the release date)

**Goal**: move the review screen (`pqcaton-ui`) to the private screen repository, and release this repository as the public core: the
engine of reconciliation, judgment and finalization with its commands, and the executor that runs inside the customer's network. The
pqcota to use with it, the ruleset, the state format, the sessions and the plan format are the same as v0.33.0, so the workspace and the
history are used as they are. **v0.33.0 is the last release under the 5-node production terms, and v0.34.0 is the first under the
3-node terms.**

### What changes for the receiving side

- **pqcota: v0.20.0** ([version table](docs/compatibility.md)). The same as v0.33.0.
- **License: the license bundled with v0.34.0 allows free production use on up to 3 managed nodes within an organization.** Copies
  already published under the 5-node terms can keep being used under those terms (including v0.33.0 and the `main` copies published
  under the 5-node terms after it and before this version). Evaluation, development, testing and CI have no node limit. From this
  version `Licensed Work` in `LICENSE` names the version (`pqcaton Version 0.34.0.`)
  ([license guide](docs/licensing.md#versions-that-moved-from-5-nodes-to-3)).
- **The review screen is not in this repository.** The `pqcaton-ui` command and `pkg/inventory/ui`, the operator guide, the demo steps
  through the screen and their end-to-end check, and the install bundles (`packaging/`) moved to the private screen repository. Building
  this repository makes four commands (`pqcaton-decide`, `pqcaton-report`, `pqcaton-scope`, `pqcaton-collectors`). The screen and the
  operator guide up to v0.33.0 stay at the [v0.33.0 tag](https://github.com/sntsoftgit/pqcaton/tree/v0.33.0). Changes to the screen
  after v0.33.0 (such as the procedure going down to four steps) are covered by the screen repository's notes.
- **The public core depends on less.** `go.mod` no longer requires `pqcota-provisioning`, `templ` or `chi`. The demo uses upstream
  commands for approval and generation, so it keeps the five upstream repositories together at v0.20.0.
- **Communication expectations are declared per node.** A communication edge line in the declaration has an optional field `expect_at`
  (`src`, `dst`). One communication counts once, the declaration and observation of the opening side and of the accepting side are
  reconciled per side, and one communication shows both results. An old declaration without the field reads as "matches when observed
  on either side", and an unknown value stops the reading. The text report (`pqcaton-report`) writes the per-side results (`opens`,
  `accepts`) after the one-line state.
- **The observation executor is the public package `pkg/inventory/observerun`.** It connects to nodes inside the customer's network,
  runs the official collectors, checks the results and swaps them with `results/`. The run record keeps the shape of v0.33.0, so records
  already on disk are read as they are.
  - `StartNodes(window, nodes)`: observes only the chosen nodes and carries over the current results of the others into one
    generation. A node's origin is the run that actually observed it.
  - `ResultsSource().Files`, `ResultsDrift()`: return the recorded result files (name, node, SHA-256 of the bytes whose signature was
    checked) and compare, per node, whether the current `results/` matches that record.
- The messages of `pqcaton-decide activate-scope` point to "the asset scope screen" instead of the old screen number (02). The flags and
  the behavior are the same.

### What was built

- The public packages `pkg/inventory/observerun` (the observation executor) and `pkg/inventory/provrun` (judgments for an apply run:
  the playbook's tasks, per-node states, the apply grant). The screen repository pins this version and uses these packages.
- `pkg/inventory/upstream`: a lookup (`States`) that returns, per expected snapshot, whether its body is in the pqcota history and
  whether it is the latest reference, separately.
- Brand images and their source (`tools/brandgen`): logo, mark, favicon and social preview, used by the README and the documentation
  site.
- The release gate (`make release-check`) looks at the license files: the two license files must be the same bytes and `Licensed Work`
  must be exactly the wording of the version being released. The gate also measures the versions in the README, the version table and
  `go.mod`.
- The settings of the gate tools moved to per-repository files (the allow list for text in code, the prefixes a case table owns).
- New cases IC-US1 ~ IC-US19 · IC-RC1 ~ IC-RC3.

### What was checked

- The public core and the screen repository were built apart. The screen repository fetched this repository from the public module
  proxy and passed its build, tests and installed end-to-end check (split baseline commit `dbbd5c8`).
- The tests of partial observation and result comparison (IC-US1 ~ IC-US19) ran three times each under the race detector.
- **The command demo ran to the end as the README says.** With the release candidate tree and the five upstream repositories
  (v0.20.0) side by side, the four commands of the demo guide's "Running it" section (`up.sh`, `demo.sh`, `extend.sh`, `down.sh`) ran in
  a dedicated Docker daemon (dind) apart from the shared demo. All four exited with 0 (about five minutes), and `extend.sh` went once
  through observe → reconcile → judge → approve → generate → apply → roll back. The text report wrote the per-side results for each
  communication. Before the tag, the README's `git clone --branch v0.34.0` was replaced by a checkout of the candidate tree. The screen
  repository's installed end-to-end check is a separate piece of evidence.
- The results are reported with the release gate (`make release-check`) summary when the release is approved.

---

## v0.33.0: See app connections from the pqcota history on 04, with pictures drawn apart from the screen (2026-11-26)

**Apache-2.0 conversion: 2030-11-26** (four years from the release date)

**Goal**: open "App connections from the history" on 04 to see, from the observations loaded into the pqcota history of the judgment
organization, which app on each node talked to what. And keep a topology picture from holding the screen back. The pqcota to use with it,
the ruleset, the state format, the sessions and the plan format are the same as v0.32.0, so the workspace and the history are used as
they are.

### What changes for the receiving side

- **pqcota: v0.20.0** ([version table](docs/compatibility.md)). The same as v0.32.0.
- **"App connections from the history" is new under the topology on 04.** It reads the history of the judgment organization with the
  read privileges of the screen's account. The picture is drawn by the same function as upstream `pqcota-inventory -topology`. The
  reconciliation picture on 04 is unchanged.
  - The top names the organization queried and each node's history snapshot, and says by the snapshot digest of the same node whether
    it is the "same" as the results in the workspace, "different", or "cannot compare". Time is never used to decide.
  - The summary by node (apps, libraries observed with the same app key, stored connection records) and the DOT download work without
    `dot`. A record is stored per observing node, so the number is not the "negotiated connections" count of 04. Choosing a node
    narrows the table to that node.
  - A peer is tied to a node only through the endpoints registered for the judgment organization. An unregistered peer shows as an
    address. Names are not filled in from the IPs of the declaration or from another organization's registrations. How to register is
    in the operator guide, section 6, under 04: "When a peer shows only as an address".
- **The pictures on 04 and on the history screen are drawn after the screen appears.** 04 first shows the numbers of the
  reconciliation, the tables and the link to 05, and the picture arrives afterwards. With a slow `dot` you can still read the tables
  and move on. Both screens have "Download DOT" above the place of the picture, so without the picture the source can be downloaded
  and drawn elsewhere. In a browser with scripts turned off the picture does not arrive; the tables and the DOT download work.
- **Drawing has limits.** They are 10 seconds and 4 MiB. Beyond them the picture is not drawn and the reason shows. 04 keeps the DOT
  source and the history screen keeps the DOT download.
- **A picture is checked before it is embedded.** When the SVG that `dot` wrote holds anything other than the elements, attributes and
  value forms Graphviz draws with, the whole picture is left out and the reason shows. If another version of Graphviz writes something
  outside this list, the reason can show in place of the picture. The tables and the DOT work regardless.
- The order of the upgrade is in [operator guide, section 9, "v0.32.0 to v0.33.0"](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#v0320-to-v0330).

### What was built

- The history screen reads with upstream `inventory.LoadTopology` and draws with `inventory.RenderTopology`. The screen builds the
  summary table from the same input. The rules of the table (collecting app keys, assets with the same app key, tying a peer IP to the
  one registered endpoint) are carried over from the upstream renderer, and a test compares the table with the DOT of the same input.
- The picture check (`safeSVG`) reads the SVG as XML and accepts only the allowed elements and, per attribute, a set form of value
  (a colour, a number, coordinates, path data or a fixed word). It refuses the whole drawing instead of stripping it. An accepted
  drawing is rewritten without the declaration, the DOCTYPE and comments, with its text escaped again.
- The reason a picture is not drawn is told apart: no `dot`, a failure, a refusal by the check, the time limit, the size limit. The
  same picture is not drawn twice.
- The demo end-to-end run gained a path through the history screen: opened as the screen's account, it checks the judgment
  organization, the per-node digest match, the summary table and the DOT download.
- New cases IC-S29, IC-UI76 and IC-U227 to IC-U231.

### What was checked

- **The read-only account and the organization boundary.** The three roles of the operator guide were created in a separate
  PostgreSQL, and the query ran as the screen's account (read privileges only). With endpoints registered only for another
  organization, the picture of the judgment organization was byte-identical to the one before; once they were registered for the
  judgment organization, the three peers shown as addresses became nodes. The screen's account could not write endpoints.
- **The registration command of the guide.** The `pqcota-hosts` command was run exactly as the guide writes it, with the `hosts.csv`
  produced by saving the access information on 03 of a separate screen. It registered without converting columns or granting more
  privileges, the three peers on the screen changed to the right node names, and the result for another organization stayed
  byte-identical.
- **The boundary of the pictures.** Results carrying a script, an event attribute, an external image and a DOT quote break-out in the
  places of observed values (app key, peer address) were drawn with a real `dot` (Graphviz 2.42.4) and viewed on both screens. The
  strings stayed as text in the tables and the pictures, no script ran and no request went out. With a disallowed attribute inserted
  into the output of `dot`, both screens left the picture out and showed the reason. Graphviz was measured with this one version.
- **A slow `dot`.** With a `dot` that hangs for 60 seconds, 04 showed its tables before the picture and moved on to 05. On the
  history screen the table with a node chosen and the DOT download worked at once. On both screens the time limit showed in place of
  the picture after about 10 seconds.
- **A browser with scripts turned off.** Both screens were opened in Firefox with script execution disabled: the tables and "Download
  DOT" showed, and "The picture is being drawn" did not. With scripts on, the picture arrived apart from the screen.
- **A narrow screen.** At 375px a node was chosen and its apps, directions and peers were read without horizontal scrolling. The
  picture scrolls sideways only inside its box.
- Not measured: the query time and the length of the tables for an organization with many nodes (three nodes were used).
- The results are reported as the summary of the release gate (`make release-check`) when the release is approved.

---

## v0.32.0: Takes in upstream pqcota v0.20.0, and the screen tells you about unsaved input and the progress of an observation (2026-11-24)

**Apache-2.0 conversion: 2030-11-24** (four years from the release date)

**Goal**: two things. First, use upstream pqcota v0.20.0 (which includes v0.17.0, v0.18.0 and v0.19.0). The ruleset (`pqcota-enrich/v4`),
the contract and the database tables and columns are the same as v0.16.0, so the pqcota history and the sessions and plans of v0.31.x are
used as they are. Second, fix the places on the screen where input disappeared without notice and where progress could not be seen. The
state format, the sessions and the plan format are the same as v0.31.1, so the workspace opens as it is.

### What changes for the receiving side

- **pqcota: v0.20.0** ([version table](docs/compatibility.md)). Keep the five upstream repositories together at v0.20.0.
  No ruleset change round is needed.
- **With the v0.20.0 collectors on the nodes, accepted connections are observed too.** From upstream v0.18.0 `pqcota-netcap` records
  the connections a node accepts, not only the ones it opens. The first observation after replacing the collectors can add communication
  edges for nodes that only accept connections. The assets do not change.
- **04 reads the accepting node's record as "opener → acceptor" and merges it with the opener's record into one edge.** A connection
  recorded by both nodes is one line in the reconciliation table. When the sending node was not observed but the accepting node saw the
  connection, the edge is in the table and is marked "observed on the accepting node only". A connection accepted from an unlisted peer
  gets "needs enrollment decision" on the From side.
- **Connections whose direction was not confirmed are kept out of the reconciliation table and shown separately under it.** A record
  for which the collector could not confirm which side opened the connection (for example SSH whose start was not seen) has no port and
  no negotiated group. It is not reconciled with the declaration and is not counted in "negotiated connections". The topology draws it
  as a dotted line without an arrow. Observing again may confirm it.
- **"Negotiated connections" counts edges.** It used to count records. A connection recorded by both nodes is one.
- **The collector signing keys are as in v0.31.0.** 03 uses one key per collector ID. The screen of this version does not handle the
  per-node key file of upstream v0.17.0 (`PQCOTA_VERIFY_KEY_FILE`). `PQCOTA_VERIFY_KEY` in the collector-bound form works unchanged with
  upstream v0.20.0. The limitation that a key taken from one node can sign results for another node remains.
- **The four editing screens ask before you leave with unsaved input.** They are the 01 declaration, the 02 scope, the 03 access
  information and the 05 judgment. The row of save buttons stays at the bottom of the screen and shows "There are unsaved changes" when
  something was edited.
- **To delete a rule on 02, press "Remove".** The row turns into "To be removed" and is dropped at "Save rules"; "Undo" cancels it. A
  rule whose conditions are all empty is not read as a deleted row: saving is refused (422). Pressing "Save only" or "Finalize" with
  edited rules writes nothing and tells you to press "Save rules" first (422). In both cases the files are unchanged and what you typed
  stays on the screen.
- **While an observation runs, 03 shows the current step and the state of each node above the detailed log.** The 03 card reads
  "observing now", and the page shows which of the six steps is running, the start time with its time zone and the stop button. A node's
  state is written only when the run log has a line for that node. When the run ends the screen reloads itself: after a success it
  links to 04, and after a failure or a stop it shows the step it stopped at, the result of the cleanup and how to try again.
- **"Items to judge" on 04 counts only what goes to the review queue as required.** These are the same items as the required
  judgments on 05. Assets that the crypto asset scope policy excludes are reported as a separate number, and their rows in the table
  are marked "excluded by policy". The 05 card counts only the conclusions still empty and reads "N required judgments left".
- **The judgment form on 05 changed.** The four activation hooks are unfolded only for items whose delegation level is L3. Folded
  values are kept, and the form says so when there are any. The remediation kind is shown by a written-out name while the saved value
  stays the contract word. On a narrow screen each item folds into one card.
- **The six step cards and the inventory tab stand in one row in order.** The SSH key path field on 03 has a minimum width and widens
  when focused.
- The order of the upgrade is in [operator guide, section 9, "v0.31.1 to v0.32.0"](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#v0311-to-v0320).

### What was fixed

- **On 02, pressing "Save only" or "Finalize" with edited rules made the edits disappear without notice.** Those buttons wrote only
  the session and redrew the screen from the files. What was lost was the edit on the screen; the rules in the layer files were unchanged.
- **On 02, emptying every condition of a rule and pressing "Save rules" dropped that rule from the layer file without notice.** A
  rule whose conditions were being edited was read as a deleted row. Check the number of rules on 02 to see whether a rule was dropped.
- **"Items to judge" on 04 counted assets that are not in the review queue.** Assets that diverge from the declaration and that the
  scope policy excludes do not go to the review queue, yet 04 counted them: under the same observation and policy 04 showed 2 and 05
  showed 1. The review queue and the plan were computed correctly.
- The notice shown after saving rules on 02 had its numbers in the wrong order in the Korean sentence; that is fixed.
- The `pqcota-netcap` before upstream v0.18.0 could write the accepting role on a client record that missed its own ClientHello;
  upstream fixed that. When result files of that version are still in the workspace, 04 reads such a record as the opener's record (it
  is told apart by the port in the peer address).

### What was built

- The reconciliation engine (`pkg/inventory/reconcile`) reads the role of an observation record. It places the openers' records first
  and merges the acceptors' records into the same keys, so the result does not depend on the input order. Records whose role was not
  confirmed are collected separately, one line per (observing node, peer, protocol).
- The progress display on 03 reads the current step from the play and task lines of the run log. While a run is going, only the
  summary and the log are fetched again.
- Four remediation kind names were reworded (the saved values are unchanged): "Add and configure a provider", "Place a proxy in front",
  "Change app code or configuration" and "Decommission or accept the risk".
- `plan.json` in the demo's expected output keeps the snapshot digests of the evidence as a fixed value. In the upstream demo whether
  an accepting node sees a connection differs between runs, so that node's snapshot digest changes on every run. The plan of a real
  run carries the real digests.
- The last sentence of the failure message on 03 now reads "The detailed errors are in the run log below".
- New cases IC-E5, IC-E6, IC-UI65 to IC-UI75 and IC-U222 to IC-U226. IC-R8 also measures linking an IPv4 peer written with `::ffff:`
  to its node.

### What was checked

- The demo end-to-end run (IC-U152) passed with the five upstream repositories at v0.20.0 and the official v0.20.0 release collectors,
  inside a separate Docker daemon. It includes the step where the preparation tool downloads the release assets and verifies their
  provenance.
- The real observation results of that run held five records from the accepting side (`pay-app`, `pay-db`) and five from the opening
  side (`web-gw`). The report and 04 merged them into four edges, and no reversed edge appeared. In a browser, the 04 table and the
  topology point the same way and "negotiated connections" is 4.
- **An edge seen by the accepting node only and a connection whose direction was not confirmed were checked with test input.** Such
  records were added by hand to a copy of the real results, and the browser showed "observed on the accepting node only", "needs
  enrollment decision" for the unlisted sender, the list of unconfirmed directions and the dotted line without an arrow in the topology.
  They were not checked with records produced by a real collector. An IPv6 peer in an accepting-side record was measured by unit tests only.
- At 375px the From and To columns of the edge table are both visible without horizontal scrolling, in both languages.
- The leave warning for unsaved input, the refusals on 02, the 05 form, the card layout and the progress display on 03 (a normal end,
  a stop and a failure) were checked in a browser against a separate demo. The failure seen on 03 was `pay-db` failing at the first
  step (node access and privilege check). A failure in the middle of collection was not measured.
- The results are reported as the summary of the release gate (`make release-check`) when the release is approved.

---

## v0.31.1: Fixes the 01 declaration saving an input mistake as a deleted node (2026-11-23)

**Apache-2.0 conversion: 2030-11-23** (four years from the release date)

**Goal**: fix a defect in saving the 01 declaration. No feature is added. The state format, the session and plan formats, the ruleset
(`pqcota-enrich/v4`) and the pqcota used with it are the same as v0.31.0, so the workspace opens as it is.

### What changes for the receiving side

- **pqcota: v0.16.0** ([version table](docs/compatibility.md)). The same as v0.31.0.
- **01 does not save when a field is missing or a value is malformed.** The response is 422 and the declaration file is byte-for-byte
  unchanged. "Not saved" stands at the top of the screen with a link to each field, and what was typed stays on the screen. Fix the
  fields and save again from that screen. These are refused:
  - a node row whose name or IP is empty, whether it was emptied on an existing node or only one of the two was typed on a new row;
  - an asset row whose component is empty (a new row only when a runtime was picked);
  - an edge row whose sending or receiving side is empty;
  - an IP that is not an address (a hostname, an address with a port), and a port that is not a number from 0 to 65535.
- **A new row with nothing typed is still dropped.** To delete a node, an asset or an edge, use Remove (it asks first).
- **A node without an IP is refused instead of being left out.** Since v0.15.0 a row without an IP was left out of the save with a
  notice. If the declaration file already has a node without an IP (a hand-edited file), 01 shows that row, and saving needs its IP
  filled in or the row removed with Remove.
- **IPs are saved as typed.** IPv6 with an embedded IPv4 (`::ffff:10.0.0.1`) is accepted. A zone (`fe80::1%eth0`) is not.
- **An empty port and `0` behave as before.** They are saved as 0 and pointed at with "the port is 0". A shared IP, a shared observed
  name and a sending side that is not under management are saved and pointed at as before too.
- **The browser stops the same things first.** The `pattern` and `required` of the fields come from the same expressions as the
  server's check. A request that did not pass the browser's check is refused by the server.
- The upgrade order is in [section 9 of the operator guide, "v0.31.0 to v0.31.1"](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#v0310-to-v0311).

### What was fixed

- **Emptying a node's name on 01 and saving removed the node and its assets from the declaration. The defect had been there since
  v0.6.0.** The form read a row with an empty name as a deleted row, and the help on the screen said so. Saving with the name field
  emptied by mistake left out the node and its assets with no question and no notice; the result of the save showed only the smaller
  counts. Emptying an asset's component or one end of an edge left that row out the same way. The assets of a node left out this way
  came up as UNDECLARED in the next reconciliation.
- **A port that is not a number was saved as 0 on 01. The defect had been there since v0.6.0.** A value that cannot be read, such as
  `xyz`, was replaced with 0 and saved, and only "the port is 0" was shown. What was typed did not stay on the screen. An edge with
  port 0 does not match an observed edge.
- **Removing an existing node's last IP on 01 and saving left the node and its assets out of the declaration. This had been so since
  v0.15.0.** Leaving a row without an IP out of management, with a notice, was intended then. But an existing node whose IP was removed
  by mistake took the same path, and its assets went with it.
- In all three cases what was left out affected only the declaration file. The judgment ledger and finalized plans were not changed.
  Reconciliations and judgments after that were computed from the smaller declaration, so check on 01 that the node and asset counts
  are what you expect.

### What was built

- New cases IC-UI61 to IC-UI64 and IC-U219 to IC-U221: an empty name, an empty IP, an empty component, an edge with one end, and a
  malformed IP or port are refused and no declaration is built; the refused screen gives back what was typed and the node's assets, and
  saving after fixing succeeds; the browser's `pattern` is the server's expression and does not disagree with `net.ParseIP`. IC-U12
  and IC-UI27 measured the old behaviour, so their meaning was changed.

## v0.31.0: Takes in upstream pqcota v0.16.0 (2026-11-19)

**Apache-2.0 conversion: 2030-11-19** (four years from the release date)

**Goal**: use upstream pqcota v0.16.0 (which includes v0.15.0). The ruleset (`pqcota-enrich/v4`), the contract and the database tables
and columns are the same as v0.14.0, so the pqcota history and the sessions and plans of v0.30.0 are used as they are. This version
follows two upstream changes: collector results are signed with keys bound to the collector ID (v0.15.0), and the database schema is
created by a dedicated command while the query commands only read (v0.16.0).

### What changes for the receiving side

- **pqcota: v0.16.0** ([version table](docs/compatibility.md)). Keep the five upstream repositories together at v0.16.0. No ruleset
  change round is needed. Upgrade the upstream tools that load into, prune or record in the same history to v0.16.0 as well, and replace
  the collectors with the v0.16.0 release assets. 03 refuses the v0.14.0 collectors as "does not match".
- **03 does not start an observation without the collector signing keys.** For each collector ID (`openssl-collector` ·
  `network-collector`, and `jvm-collector` when there is a `collector.jar`), keep a private key made with `pqcota-keygen -collector <ID>`
  and the trusted public keys (`verify.pub`) in the same bound form you give the ingest, outside the workspace (folder 0700 · keys 0600).
  03 shows the missing IDs, why, and how to prepare them. Every node shares the key of an ID (upstream does not yet bind keys to nodes).
- **03 takes only results whose signatures check as the current results.** If any result has no signature, was signed with the key of
  another ID (shown so only when that key verifies it), or does not match the registered keys, the run's results are not taken and the
  current results stay. The run log records "signature checked" and the key fingerprint for each result.
- **03 observes Linux nodes only.** When the targets include a Windows node, the run is refused before it starts and the node is shown.
  03 in this version does not pass signing keys to Windows nodes.
- **03 checks every node before it makes the keys.** A node is reached as root, or its account can get a root shell through sudo without
  a password, with sudo I/O logging (`log_input` · `log_output`) off. A check "passes" only in the sense that no logging setting was found
  in the supported policy forms. If even one node is refused or cannot be confirmed, no key is made and the observation does not start;
  the run's node cleanup is recorded as "not needed".
- **03 does not read the operator's `ansible.cfg` or `ANSIBLE_*` environment variables.** Each run reads only the configuration the product
  makes (SSH for the connection, sudo for privilege escalation, pipelining on, plugin and collection paths cut, built-in modules only). The
  values to move and the settings no longer supported are in the table in section 9 of the operator guide. The versions measured are
  ansible-core 2.16.3 and 2.21.6.
- **03 makes temporary keys for each run and removes them.** After the checks pass, it makes the key files (0600) in a temporary folder
  (0700) outside the workspace and passes them to the nodes only through standard input. It removes them on a normal end, failure, stop
  and recovery at restart; when it cannot, the run is marked "needs reclaiming" and new observations are blocked. If the screen ends
  abnormally, the temporary keys can stay until the next recovery.
- **The pqcota re-ingest guidance of 05 has two steps.** Check without storing with `pqcota-ingest -verify-keys`, then ingest with the same
  `PQCOTA_VERIFY_KEY` (the value of `verify.pub`).
- **The pqcota history is split into three roles.** The schema role owns the tables and creates the schema with
  `pqcota-inventory -init-schema`, the ingest account runs with `PQCOTA_AUTO_DDL=0`, and the screen account may only read. From upstream
  v0.16.0 the query commands and the screen create no tables, so the screen tells "schema missing" from "no privilege" and does not start.
  For an existing history, move the tables' owner to the schema role, then run `-init-schema`.
- **06 does not take a collector signing key as the approval key.** A key made with `pqcota-keygen -collector` is refused in the approval
  key and verification key places with the state "collector".
- The upgrade steps are in [operator guide section 9, "v0.30.0 to v0.31.0"](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#v0300-to-v0310).

### What was fixed

- **After an observation stopped or failed, the run's collectors kept running on the nodes.** The cleanup playbook removed only the
  staging folder on the node and did not end the collectors started from it. Remote commands started through pipelining and sudo have no
  tty, so they get no signal when the controller ends Ansible and ssh, and the collectors stayed as root until the end of their window.
  The screen recorded the node cleanup as successful. In this version the signing key is in that process's environment, so this was fixed
  before release. Cleanup now ends the processes whose command line starts with this run's staging folder, and records a cleanup failure
  when they do not end (IC-U218). Collectors of another run on the same node are left alone. That the defect was there from v0.24.0 is an
  estimate from reading the code; it was not reproduced with the old versions.
- **On machines whose default umask is 002, 06 refused the verification key (`approval.pub`) made as the operator guide said.** From
  v0.27.0 the command in the guide made a file the group could change, and 06 refuses such a public key file. No plan was signed or
  verified wrongly. The public key file is now created under umask 077 too, and the final `chmod` opens it to others for reading only. The
  new `verify.pub` command does the same.

### What was built

- Collector signing in 03: the key places and the checks before start (a missing ID, an ID other than the file name, a key without an ID,
  wide permissions, a key not in `verify.pub`, one public key under two IDs, a key equal to the approval key; IC-U210), refusing Windows
  nodes (IC-U211), the node check and reading `sudo -n -l` (18 output variants, IC-U209), the supervisor's order (check → keys → the
  observation-started marker → observation → reclaiming, IC-U212), the temporary key files (IC-U213), verifying result signatures (upstream
  `sign.VerifyBound`, IC-U214), reclaiming the temporary keys and "needs reclaiming" (IC-U215 · IC-U216), the product's Ansible configuration
  and the environment allow list (IC-U217), and ending collectors left behind (IC-U218).
- The screen's start check tells upstream's schema missing from no privilege (IC-S27, and IC-S28 on a real Postgres). `make test-pg` checks
  that IC-S28 ran too. 06 refuses collector signing keys (IC-U208), and the re-ingest step of 05 has `-verify-keys` (IC-UI60).
- Demo: at its very start (0/8), `extend.sh` moves the upstream demo's history to three roles (with the SQL of operator guide section 9 as
  written); loads and generation records are written by the ingest role with `PQCOTA_AUTO_DDL=0`, and the screen and the command reconcile
  through the read role. The passwords are made anew on every run and kept only in `~/.pgpass`. `ui.sh` makes the collector signing keys
  and `verify.pub` for 03 and gives them to the screen, and `apply-scope` checks the results of 03 with `-verify-keys` before ingesting.
- Added to the demo end to end (IC-U152): the ownership and privileges of the three roles and the refusal of a load without
  `PQCOTA_AUTO_DDL=0`, that the screen which activates runs as the read role, the real path of 03 (check · temporary keys outside the
  workspace · signature check · replacement · reclaiming) and key exposure, and checking the results of 03 with `-verify-keys` and actually
  ingesting them.
- Both operator guides: in section 2, preparing pqcota (three roles · `-init-schema` · privileges), getting ready to run observations,
  preparing the collector signing keys, the Ansible configuration 03 uses and the node check; in section 6, the three re-ingest steps and
  the order of 03 and "needs reclaiming"; in section 9, "v0.30.0 to v0.31.0", "Moving an existing history to three roles" and the values to
  move from `ansible.cfg`. The environment variable document has `PQCOTA_VERIFY_KEY` · `PQCOTA_AUTO_DDL` and the environment 03 passes to
  Ansible.

### What was checked

- The demo end to end (IC-U152) passed, run alone with the five upstream repositories at v0.16.0. The upstream demo's history was moved to
  three roles. `pqcota-inventory -init-schema` created 4 of the 11 history tables and kept the existing 7. `pqcota-records -init-schema`
  kept the existing generation record table. All 12 tables the two tools cover are owned by the schema role, and the screen role was
  confirmed to read them. The screen role cannot write any table, and the ingest role cannot create tables and was refused without
  `PQCOTA_AUTO_DDL=0`. The default organization's approval and generation (the evidence resolved to real snapshots) and A → B → A in the
  judgment organization both passed, and the screen that activated ran as the read role. 03
  ended with node check → temporary keys outside the workspace → signatures of 7 results checked → replacement → keys reclaimed, and the
  results of 03 passed `-verify-keys` and were ingested into the judgment organization by the ingest role (no signature rejected). The demo
  nodes are reached as root.
- The sudo path was measured with the product `pqcaton-ui` in an isolated lab (ansible-core 2.16.3 · 2.21.6, an ordinary account then
  NOPASSWD sudo). A normal observation, refusing a node with I/O logging on, "cannot be confirmed" for a node whose sudo asks for a
  password, and a stop during observation all ended as expected. The two refused cases made no key and their node cleanup was "not needed".
- Key exposure: the collector signing keys were not found in any command line of the controller and the nodes collected during the
  observation, the nodes' temporary folders, Ansible places, sudo logs and I/O logs, the whole workspace, or the screen log. This is a
  statement about the places checked. The trust premise stays: during a run the key is in the collector process's environment and that
  node's root can read it. For signature failures, the checks before start stopped runs that would use a wrong key, and the official
  collectors' error output for a wrong key did not contain the key.
- The DB procedures and the key preparation commands of the operator guide were run as written on an isolated PostgreSQL 16 and an empty home
  folder. For a new install, `-init-schema` created 11 tables and the screen started with a screen account that may only read. For moving an
  existing install, `-init-schema` before moving the ownership failed with "must be owner" and changed nothing, and after the move
  initializing, loading and querying worked. An ingest account loading without `PQCOTA_AUTO_DDL=0` failed with "permission denied for schema
  public".
- The official v0.16.0 linux-amd64 bundle passed all eight checks of the preparation tool, and 03 showed the collectors and `collector.jar`
  as "verified".
- The Postgres contract tests (IC-S26 · IC-S28 included) passed without skipping in the PostgreSQL job of GitHub CI.
- The verification results are reported with the summary of the release gate (`make release-check`) at the release approval.

---

## v0.30.0: Takes in upstream pqcota v0.14.0 (2026-11-18)

**Apache-2.0 conversion: 2030-11-18** (four years from the release date)

**Goal**: use upstream pqcota v0.14.0. The ruleset (`pqcota-enrich/v4`), the contract and the database tables are the same as
v0.13.0, so the pqcota history and the sessions and plans of v0.29.x are used as they are. This version holds only what the two
upstream changes make possible: a node's latest snapshot is now the state loaded last (v0.13.1), and the released collectors now
carry their version and content hash (v0.14.0).

### What changes for the receiving side

- **pqcota: v0.14.0** ([version table](docs/compatibility.md)). Keep the five upstream repositories together at v0.14.0. No ruleset
  change round is needed.
- **Upgrade the upstream tools that load into and prune the same pqcota history together, to the same version.** From v0.13.1 a
  load and a prune take a per-node lock together.
- **The v0.14.0 release collectors are "verified" on 03.** Replace the three collectors on the nodes and `collector.jar` with the
  v0.14.0 release assets.
- **A collector is "verified" only when its content hash (h1) matches too, not just its version.** The main module h1 in the
  collector's build information must equal the value pinned in this version's `go.sum`. The same version with another h1
  "does not match", and `-allow-unverified-collectors` does not let it through. A collector built yourself from a tag checkout
  has no h1 and "cannot be verified".
- **The `collector.jar` check is stricter.** It is verified only when the release version, a well-formed commit and no
  modification all hold, and 03's collector.jar row shows its version and the first 12 characters of its commit (the full
  commit in the row's description). A JAR with no version, one built locally (`devel`, a `git describe` form), one from a
  modified tree (`X-Pqcota-Dirty: true`) and one without a commit "cannot be verified" and **do not start without
  `-allow-unverified-collectors`**. Up to v0.29.x a JAR with no version only got a warning. The usual fix is the upstream
  v0.14.0 release `collector.jar`. Another release version still "does not match", and without a JAR nothing changes.
  Manifest values are cut at 64 characters on the screen.
- **An activation that goes back to an earlier policy can be done after re-ingesting the results under that policy.** Before
  that it is still 409 (`upstream-revert`), and the screen says "Re-ingest the results under this policy, then activate it". The
  reconciliation rule (compare with the node's latest) is unchanged. It became possible because from upstream v0.13.1 the state
  loaded last is the node's latest.

### What was built

- New case IC-S26: on a real pqcota Postgres history loaded A → B → A, the latest of each node is A, B and then the first A;
  loading A again does not create a new snapshot body; then A's reconciliation passes and B is `ErrRevert`; another
  organization's history does not find it.
- New cases IC-CV11, IC-CV12, IC-CV13 and IC-U206: the h1 comparison of a release-shaped build (a module whose content changed
  under the same version does not match), the JAR's commit and modified flag, the generated pins equal to `go.mod` and
  `go.sum`, and 03's JAR row with a dirty JAR refused or allowed. IC-CV10 became "a tag checkout build has no h1 and cannot be
  verified".
- An `upstream-assets` step in the release gate (`make release-check`): with the same preparation tool as the demo it fetches the
  official upstream assets of the pinned version and checks the checksums, the release manifest and the attestations, writing the
  upstream tag and the target OS and architecture to the summary. A failure stops the gate. `gh` logged in is now a prerequisite.
- "Checking the collectors you download" in section 2 of the operator guide: the preparation and re-check commands, the `gh` and
  network conditions, the target architecture, and what the release check and the version check on 03 each look at.
- An official collector preparation tool (`inventory/cmd/pqcaton-collectors`, `go install github.com/sntsoftgit/pqcaton/inventory/cmd/pqcaton-collectors@v0.30.0`): it downloads the upstream release assets of the version go.mod pins,
  checks the attestations (pinned to the repository, the signing workflow and the tag), `SHA256SUMS`, a safe unpacking, each file's
  hash, version and commit against the release manifest, the attestations of the unpacked programs and that only the expected files
  are there, then moves the folder into place at once (`fetch`). An existing target is never overwritten. It checks again right
  before use (`verify`). The demo (`ui.sh`) uses only the official assets prepared with it and starts the screen without
  `-allow-unverified-collectors`; the way that used collectors built from upstream source is gone. The target (linux-amd64 or
  linux-arm64) is always given and written into the prepared folder, and the OS and architecture in the programs' build
  information must match it. `ui.sh` refuses a prepared folder whose target differs from the `pqcota-ctl` container before checking
  it. Putting it into the workspace is done by the same tool inside the container (`recover`, `install`): the copy in a temporary
  place on the same file system is checked against the hash list again and brought in with `rename`, the existing one is restored
  on failure, and what an interrupted run left is tidied by its state. It holds the same workspace run lock as the screen while putting them in, so nothing changes while the screen runs (the same
  collectors reuse the screen; others are refused, asking to stop the screen first) and two installs never overlap. New cases
  IC-CF1 to IC-CF14. `ui.sh` only puts the verified collectors in a temporary place outside the workspace in the container; the
  copy into the workspace, the check and the install are done by the tool in one go under the lock (that place is checked by its
  real path and device/inode before and inside the lock).
- The demo's `extend.sh` also loads the first policy into the pqcota history of the judgment organization (`demo-corp`). The
  upstream demo's `demo.sh` loads into the default organization, and the generation step still uses that load. The demo follows the
  operator guide's contract ("load pqcota under the judgment organization too") from the start.
- A → B → A in the demo end to end (IC-U152): after moving to policy B, going back to A before the re-ingest is 409
  (`upstream-revert`) and changes nothing. Re-ingesting A adds no snapshot bodies and puts each node's latest back on the first A,
  and activating A passes; B is then refused as a past result. All of it runs in the one judgment organization, on real Postgres
  with real collection results.
- The demo end to end (IC-U152): it fetches the official assets and checks that `ui.sh` refuses a prepared folder with one byte
  changed, that 03 shows every collector and the JAR as "verified" with no allowance or unverified warning, and that the screen's
  command line and log carry no override.
- A generator that makes the expected h1 from `go.mod` and `go.sum` (`tools/genpin`) and its generated code
  (`pkg/inventory/collectorver/pin_gen.go`). `make generate` makes it and `make verify-generated` refuses a stale one.
- A PostgreSQL 16 service and `make test-pg` in GitHub CI: the Postgres contract tests (IC-S26 included) run without skipping. A
  missing DSN, a skipped test or IC-S26 not running fails it. The release gate requires `ci` to succeed on the candidate commit, so
  these tests are part of the release gate too.

### What was checked

- IC-S26 failed on a copy with only `go.mod` and `go.sum` taken back to those of v0.29.1 (upstream v0.13.0) and passed with this
  version. After A → B → A the latest of the two nodes stayed at B, so the check of A was `ErrRevert`. It also passed, without
  skipping, in the PostgreSQL job of the GitHub CI.
- The demo end-to-end check (IC-U152) ran with the five upstream repositories at v0.14.0. It fetched the official assets
  (linux/amd64) and checked them again, 03 showed the collectors and `collector.jar` all as "verified", and the screen's command
  line and log had no override. A → B → A in the one judgment organization passed too.
- The demo expected output (`plan.json` and `report.txt` in `demo/expected-output`) was rewritten by the v0.14.0 default demo and
  was byte for byte the same as that of v0.29.1. That agrees with the ruleset and the contract being the same as v0.13.0.
- The full vet (`go vet ./...`) passed on Linux, and a cross vet for macOS and Windows confirmed that the tests compile for them too.
- The check results are reported with the summary of the release gate (`make release-check`) when asking to publish.

---

## v0.29.1: Fixes two defects in the reap and the finish after an observation (2026-11-13)

**Apache-2.0 conversion: 2030-11-13** (four years from the release date)

**Goal**: fix a defect in the cleanup after an observation. No feature is added. The state format, the session and plan formats, the
ruleset (`pqcota-enrich/v4`) and the pqcota used with it are the same as v0.29.0, so the workspace opens as it is.

### What changes for the receiving side

- **pqcota: v0.13.0** ([version table](docs/compatibility.md)). The same as v0.29.0.
- **The reap after an observation does not end on one empty search.** The screen ends the run's processes and then treats the
  cleanup as finished only when two searches in a row, a wait apart, are both empty. A process that appears late is ended and checked
  again, and one that is still there or keeps appearing after a fixed number of rounds is not counted as a success: the run closes as
  "Reclaim needed". The end of an observation can take about 0.3 seconds longer.
- **An observation ends only when its cleanup, reap and last record are done.** Meanwhile 03 shows "The observation has ended and the
  node cleanup and process reclaim are finishing" and hides the start form, and a new observation request is 409 (`run-busy`). When it
  is done, the result and the start form come back together. An unwritten last record does not count as finished: the run shows
  "Reclaim needed" with a class of reason (such as no space left on the disk), and a new observation is 409 (`run-not-ready`).
  Restarting the screen lets the start-up recovery finish it, and a recovery that cannot write either is blocked the same way.
- **The raw text of a failed record write (paths and such) is not shown on the screen, in the status or in the run log; only its class
  is.** This holds for the last record and also for the record written at the start, the record written just before the results swap
  and the record the supervisor writes about itself. When the supervisor cannot add the processes left behind to its record, that is no
  longer dropped either: it goes to the run log with its class. The error wording of work other than record writes (starting the node
  cleanup, removing the secret files, reading the results) is not changed in this version.

### What was fixed

- **The reap after an observation could miss a process that had just started. The defect had been there since v0.27.0.** When a
  cleanup command sent a child off in its own session and ended at once, the child's environment could read empty in the middle of
  `exec`, so its run marker did not show. The reap ended on that one search as "nothing left", and the process could stay on the
  controller. It came to light when IC-U135 failed now and then on GitHub CI (the v0.29.0 release commit too).
- **A new observation could be accepted on top of one that was still finishing. The defect had been there since v0.24.0.** When the
  observation process ended, the screen at once changed the state to "done" or "failed" and offered the start form again, while the
  node cleanup, the reap, the swap of the results and the last record came after that. A new observation sent in that gap was accepted,
  so two runs could overlap, and the run record still said "running" meanwhile. It came to light while building this version's demo end
  to end check.

### What was built

- New case IC-U203: holding the reap open makes the finishing gap; meanwhile there is no start form, a new observation is 409 and the
  record says running, and only after the record is written with its final state do the start form and new observations come back.
- New case IC-U204: an injected failure of the last record write (the raw error carries a path and a secret); the run ends but shows
  "Reclaim needed" with only a safe reason, there is no start form, a new observation is 409 and the record on disk stays running; a
  restart whose recovery cannot write is blocked the same way, and a restart after the disk is writable again finishes the run.
- New case IC-U205: an injected failure in each of the record written at the start, the record written just before the swap and the
  supervisor's record (the raw error carries a path and a fake secret); the screen, the status and the run log carry no raw text but
  the class, the run ends failed with the current results unchanged, and the next observation is accepted.
- New case IC-U202: injected search results measure, deterministically, empty → late → ended, nothing there, a process that appears
  again every time it is ended, and a search error.
- The demo end to end (IC-U152) runs two real observations from 03 (one failing with a node stopped, one succeeding with it back).
  After both, no process with the run marker may be left.
- A `github-checks` step in the release gate (`make release-check`): the required workflows (ci and site) of the candidate commit must
  all have succeeded. Missing, in progress or failed stops the gate. The site workflow runs on every push to main.
- Documentation site tools (`tools/site`, not deployed): main builds the site, checks its links and keeps only a preview
  ([site guide](docs/site.md)).

### What was checked

- IC-U202 failed in all four cases against the reap code of v0.29.0 and passed in all four with this version. IC-U203 failed against
  the old check (by the "running" state only) and passed with this version, also 20 times under race. IC-U135 passed 100 times
  in a row on Linux and 20 times under race.
- The full vet (`go vet ./...`) passed on Linux, and a cross vet for macOS and Windows confirmed that the tests compile for them too.
  Before, the tests did not compile for Windows (one observation process test called a Unix-only helper). That test moved to a
  Unix-only file; the product code is unchanged.
- The check results are reported with the summary of the release gate (`make release-check`) when asking to publish.

---

## v0.29.0: Takes in upstream pqcota v0.13.0 and normalizes with ruleset v4 (2026-11-12)

**Apache-2.0 conversion: 2030-11-12** (four years from the release date)

**Goal**: use upstream pqcota v0.13.0. Upstream v0.12.0 moved the ruleset to `pqcota-enrich/v4` (JCA deployment identity), so this
version cannot be mixed with v0.28.0. Judgments that rest on evidence whose meaning changed are made again in a new round, and earlier
conclusions stay only as reference values in the change report. No compatibility rule links old and new ids. The state format and the
session and plan formats are the same as v0.28.0.

### What changes for the receiving side

- **pqcota: v0.13.0** ([version table](docs/compatibility.md)). Keep the five upstream repositories together at v0.13.0. There is
  no need to pass through v0.12.0. Upgrade the upstream tools that read the same database first, and replace the three collectors on
  the nodes and `collector.jar` with v0.13.0 too.
- **The ruleset is `pqcota-enrich/v4`.** The ruleset is an input of the snapshot fingerprint, so with a pqcota history that v0.11.0 or
  earlier built under v3 the activation and baseline reconciliation on 05 do not pass. Re-ingest the results with v0.13.0. 06 does not
  sign or generate a v3 plan.
- **This upgrade carries no conclusions.** The ruleset goes from v3 to v4, so a v0.28.0 session moves on through a ruleset change
  round: the current conclusions are empty and earlier ones stay only as reference values. Judge each item again or press "Adopt again",
  then finalize and approve on the new evidence.
- **The JCA item keeps its id; its evidence changes.** pqcaton counts JCA as one item per node (`jca-provider-chain`). The new
  `pqcota-jvmscan` reports JVMs as per-deployment findings, so that item's evidence (finding ids and fingerprints) changes and it shows
  as "changed" in the change report.
- **Edge splitting and the change of `observed_count` do not directly affect pqcaton's judgment items.** Upstream v0.13.0 splits
  edges per application that opened the connection and counts distinct connections in `observed_count`. pqcaton counts an edge by
  source, destination, port and protocol, and edges do not enter the judgment queue, so reconciliation states and judgments stay the
  same. The "observed edges" count at the top of the report counts upstream edges as they are and can grow (4 → 5 in the demo), and
  `observed_count` is not compared across the upgrade.
- **If an asset scope rule has `user@<uid>.service` in its `app_key`, fix it.** The v0.13.0 collectors report a user service as
  `user@<uid>.service/<unit>`. Fix it on 02, finalize, and activate on 05 (operator guide, section 9).
- **Evidence that changes within the same ruleset works as before.** When the item id and the ruleset are the same, the conclusion
  moves over and the signature is cleared; finalize and approve again on the new evidence (IC-D20). A change of meaning within the same
  ruleset is announced by upstream raising the ruleset.

### What was built

- Tests fix the property that the ruleset is part of the snapshot fingerprint: the same ruleset gives the same fingerprint, v3 and v4
  give different ones, and a v3 history fails the v4 check and passes after a v4 re-ingest (IC-S25).
- New cases: IC-P51 (refusing v3 sessions and plans), IC-P52 (a ruleset change round that does not carry the conclusion of a JCA item
  whose evidence became per-deployment) and IC-P53 (a v4 round opened from a v3 session file).
- The demo's expected results (`demo/expected-output`) were made again from a run of the basic v0.13.0 demo.

### What was checked

- The demo end to end (`make e2e-demo`, upstream v0.13.0): policy activation ran to the end both on the screen and by the command,
  and 06 signed and generated. The collectors showed as "cannot be verified", like the release assets, so the screen started with
  `-allow-unverified-collectors`.
- Upstream v0.13.0 release assets: the downloaded files matched `SHA256SUMS`; the collectors are still replace builds
  (`pqcota-discovery v0.13.0 => ../pqcota-discovery (devel)`), so "cannot be verified", and `collector.jar` has no version. The three
  upstream issues (pqcota-inventory#1, pqcota-discovery#1, pqcota#8) are open.
- The check results are reported with the summary of the release gate (`make release-check`) when asking to publish.

---

## v0.28.0: Scope rounds always go through the pqcota history reconciliation, and the screen does not start without the pqcota history (2026-11-12)

**Apache-2.0 conversion: 2030-11-12** (four years from the release date)

**Goal**: pqcota is not treated as an optional dependency. pqcaton runs only where pqcota is installed, connected and working, and policy
activation and baseline adoption in 05 go ahead only after reconciling the pqcota history with pqcota results re-ingested under the new
policy. An operator statement does not replace that reconciliation. Moving the reconciliation into the screen removes the step of stopping
the screen and running a command to activate. The state format, the session and plan formats and the ruleset (`pqcota-enrich/v3`) are the
same as v0.27.1, so the workspace opens as it is.

### What changes for the receiving side

- **pqcota: v0.11.0** ([version table](docs/compatibility.md)). The upstream version is the same as v0.27.1.
- **The screen does not start without `PQCOTA_DSN`.** With the environment variable `PQCOTA_DSN` set it uses that; when it is empty it uses
  `pqcota.env` in the same user configuration folder as the approval key. If connecting and the required lookup (one read of the history
  to check the schema and read permission) do not pass within 10 seconds, it stops before opening the port or writing the address file.
  `pqcota.env` must be a regular file, not a link, owned by this user, 0600, with one hard link and outside the workspace, and its content
  is not evaluated by a shell: only one line `PQCOTA_DSN=<value>` is read as data. The connection is not left in the workspace, processing
  records, logs, error messages or the screen, and it is not passed to the observation processes the screen starts. **Operators who
  started it as a service or launcher must create `pqcota.env` before upgrading.**
- **The way to activate on an operator statement is gone.** The confirmation boxes in 05 ("I confirmed the re-ingest was done", "I
  confirmed it is the policy the upstream ingest used") are removed, and `-confirm-ingest` of `pqcaton-decide activate-scope` · `baseline`
  stops with an end-of-support error without writing anything. `-verify-upstream` is accepted but changes nothing (the reconciliation
  always runs).
- **The pqcota history's organization must be the organization of the judgments.** The screen and the command open only the pqcota
  history of the organization of the judgments. `-upstream-org` accepts only the same value; another organization stops before the history
  is opened. If the connected history, the organization of the judgments and the review session's organization differ, it refuses without
  looking anything up (409 `upstream-org`). **So ingest pqcota under the organization of the judgments too**
  (`PQCOTA_ORG=<organization> pqcota-ingest …`). If you ingested under another organization (such as the default one), ingest again under
  the organization of the judgments before activating.
- **Reconciling the pqcota re-ingest is required before activation and baseline adoption.** One activation request takes the input
  snapshot → reconciles outside the lock (10 seconds in all) → takes the lock right away → re-checks the local inputs inside the lock →
  writes in one transaction. For every node the latest pqcota ingest must match the results under the new policy; if any is missing,
  differs or cannot be looked up, nothing is written (`upstream-missing` · `upstream-empty` · 503 `upstream-unreachable`). **An
  activation that goes back to an earlier policy is blocked** (`upstream-revert`), because pqcota does not make a re-ingest of the same
  content the latest and it cannot be reconciled
  ([pqcota-inventory#1](https://github.com/randyinthedev-hash/pqcota-inventory/issues/1)). Changes to the pqcota history after the
  reconciliation and before the activation finishes are not detected, so the screen and the records say only that it matched the pqcota
  history at the time of checking.
- **The reconciliation is recorded in the processing record and the report.** The basis of new activation and baseline processing records
  is `upstream-verified` only, and the time of checking, the pqcota organization and the per-node fingerprints reconciled go into
  `upstream_check` of the change report (no secrets). The report format stays 1, and readers ignore unknown fields, so v0.27.x reads new
  reports. Rounds that v0.27.x or earlier opened on an operator statement are read as past records and show in 05 as "It was not
  reconciled with the pqcota history".
- **The demo's `ui.sh apply-scope` only re-ingests pqcota** (under the organization of the judgments). Activation is done in 05.
- **User documents and the screen call "영수증" a "processing record" (처리 기록).** `Receipt` in the code stays.

### What was built

- The reconciliation function `upstream.Reconcile` shared by the screen and the command (one 10-second limit for the whole
  reconciliation, error classification without connection details, telling a revert to an earlier policy apart).
- The three steps of the 05 activation box: re-ingest pqcota (a command with the organization of the judgments and the paths filled in) →
  reconcile the pqcota re-ingest → activate the policy. The confirmation page reconciles ahead and shows "At the time of checking, the
  pqcota history matched" with the number of nodes and the time of checking, and activation reconciles again from the start.
- Five new refusal kinds: `upstream-unreachable` (503) · `upstream-missing` · `upstream-empty` · `upstream-revert` · `upstream-org`.
- The screen start flag `-upstream-org` (only the same value as the organization of the judgments).
- New cases: IC-S22 (reconciliation verdicts) · IC-S23 (one time limit) · IC-S24 (no connection details in errors) · IC-P49 (scope rounds
  without a reconciliation record are refused) · IC-P50 (the compatibility contract of report format 1) · IC-D37 (input snapshot before
  the reconciliation) · IC-D38 (the command's organization match) · IC-U196 (does not start without pqcota) · IC-U197 (05 activation
  reconciles) · IC-U198 (reconciliation record and the re-check inside the lock) · IC-U199 (reverting to an earlier policy is blocked) ·
  IC-U200 (pqcota.env checks and the child environment) · IC-U201 (the screen's organization match). The demo end to end (IC-U152) runs
  both the screen path and the command path.

### What was fixed

- **The command's upstream check took the input snapshot after checking.** From v0.26.0, `pqcaton-decide activate-scope
  -verify-upstream` · `baseline -verify-upstream` took the snapshot of the workspace inputs **after** checking the upstream history. If
  the results folder or the policy file changed during the check, a `upstream-verified` record could be written for inputs that were not
  checked. The command ran the check and the write back to back, so the window was narrow, and no record actually written that way was
  found. This version takes the snapshot before the reconciliation and re-checks local input changes inside the lock (IC-D37 · IC-U198).
  Changes to the pqcota history after the reconciliation remain the limit above.

### What was checked

- The demo end to end (`make e2e-demo`, upstream v0.11.0): activation on the screen and by the command before the re-ingest, and
  `-confirm-ingest` · no `PQCOTA_DSN` · a hand-edited candidate were all refused, with the files and the number of pqcota snapshots
  unchanged. After the re-ingest, both the command path (on a copy of the workspace) and the screen path activated; the basis was
  `upstream-verified`, the report's organization was the organization of the judgments (demo-corp), and the DSN was not in the records.
  The Docker, temporary file and process state of the host was the same before and after the run.
- The results of the checks are reported as the release gate (`make release-check`) summary when the release is approved.

---

## Earlier versions

Sections of v0.27.1 and earlier are in the Korean edition, [RELEASE_NOTES.ko.md](RELEASE_NOTES.ko.md).
