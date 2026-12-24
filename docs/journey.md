English · [한국어](journey.ko.md)

# Journey

> **This English page is a summary, not a full translation.** The journey is a historical record, and its original is the Korean
> [journey.ko.md](journey.ko.md), which keeps every step, command and table. This page gives its purpose and the main turning points.

[Overview](../README.md) · [Release notes](../RELEASE_NOTES.md) · **Journey** · [Design](developers.md) · [Acceptance criteria](testcases.md) · [Demo](../demo/README.md) · [Structure diagram](../README.md#how-it-fits-together)

## What the journey is for

The journey follows one installation **from observation to finalizing, from start to end**: in which order the commands run, what goes
in and what comes out. Why it was built that way is in the [design](developers.md). It follows installing it yourself: observation,
reconciliation and judgment all finish inside the customer's infrastructure, and nothing is sent out or received from outside. Hosted use
differs, and what leaves then is in [`saas/runner`](../saas/runner/README.md).

The numbers in its overview diagram are those of pqcota's own journey; pqcaton adds **one box**, reconciliation and review, between
pqcota's observation and pqcota's generation.

## The main steps and turning points

| Step | What happens | The turning point |
|---|---|---|
| 0. Before starting | Everything runs inside the customer's infrastructure. Free for production up to 3 managed nodes | Nothing stays on a target node after a normal run; what was not observed is written down as not observed |
| 1. Preparation | pqcota, Go and Ansible | **Reconciling several nodes needs pqcota's observations**; this repository alone goes as far as the trial that scans the one machine it runs on. The other way there is no such limit: pqcota alone can finish the whole process |
| 2. Declaration | The organization writes down "this is what we know" (from a CMDB or by hand) | Reconciliation needs two sides; the declaration is the one only the organization can write. "What to look at" has two layers: managed nodes and the cryptographic asset scope |
| 3. Observation and ingest | pqcota observes and ingests | There is a main path (pqcota's results) and a shortcut (scanning this machine, Linux only) |
| 4. Reconciliation | Three states: CONFIRMED, UNDECLARED, UNOBSERVED, with confidence and the governance topology | **UNDECLARED is the first use**; **UNOBSERVED is not decided by the machine** |
| 5. Review and finalize | Judgment, approval and finalize are three different things | The reconciliation engine does not give the answer; it structures what people judge |
| 6. Generate, apply, roll back | Back to pqcota with one `FinalizedPlan` | **Nothing is applied before finalizing**, and applying is the one step that must not run twice |
| 7. Continuing | Re-observation with delta review, listing the exclusions without a valid approval | An exclusion is not a permanent exemption. Only exclusion approvals expire (180 days by default); judgments of assets do not expire by themselves. The judgment history stays append-only |

## Running it once with commands

Without the screen and without pqcota, the shortcut scans **this machine itself** (`/proc`, Linux) and goes through open → judge →
finalize → delta with `pqcaton-decide`. It is for seeing the steps; real observation goes through pqcota's `results/`
(`pqcaton-decide open -results`). Run it in the repository after `go build -o bin/ ./inventory/cmd/...`.

```bash
umask 022
printf 'node,runtime,component\nlocal,openssl,libssl\nlocal,jca,jca-provider-chain\n' > decl.csv
./bin/pqcaton-decide open decl.csv local -org acme > session.json
```

`umask 022` is needed because `close` refuses a session file other users can write (Ubuntu's default umask 002 makes it 0664).
Between `open` and `close` a person fills in `session.json`: one conclusion per policy under `policy_decisions`, and `reviewer` and
`signature`. Both are required, and one with only spaces counts as empty. Until every mandatory item is judged, and while the
reviewer or the signature is empty, `close` refuses and lists what is left. For a trial run you can fill them like this:

```bash
python3 - <<'PY'
import json
s = json.load(open("session.json"))
s["reviewer"] = s["signature"] = "me"
for p in s["policy_decisions"]:
    s["policy_decisions"][p] = "trial run: keep as is"
json.dump(s, open("session.json", "w"), indent=2)
PY
./bin/pqcaton-decide close session.json -o plan.json -judgments judgments.jsonl -org acme
./bin/pqcaton-decide delta judgments.jsonl decl.csv local -org acme
```

`close` appends the judgments to `judgments.jsonl` and writes `plan.json` (`IN_REVIEW`). `delta` shows only what changed since then.
Approving and generating a plan need pqcota (`pqcota-approve`, `pqcota-provision`), which the demo goes through.

### Running it on the merge (from v0.35.0)

To judge nodes observed at different times in one session, absorb the observations in the pqcota history into the pqcaton record store
and use the **merge** of the latest results per node and collector (for JVM, per deployment key). A new OpenSSL observation does
not replace an earlier JVM observation. Put the two connections in `PQCOTA_DSN` (pqcota history) and `PQCATON_DSN`
(pqcaton record store) ([environment variables](environment-variables.md)). Filling in the judgments between `open` and `close` is the same as above.

```bash
./bin/pqcaton-decide activate-scope -adopt scope-assets.csv -operator kim -org acme   # once per organization; -adopt-none without a policy
./bin/pqcaton-decide absorb declaration.json -org acme
./bin/pqcaton-report -merged -org acme declaration.json
./bin/pqcaton-decide open declaration.json -merged -org acme > session.json
./bin/pqcaton-decide rereview session.json -decl declaration.json -org acme
./bin/pqcaton-decide close session.json -decl declaration.json -o plan.json -judgments judgments.jsonl -org acme
./bin/pqcaton-decide delta judgments.jsonl declaration.json -merged -org acme
```

- **`absorb`:** absorbs the observations of the nodes that link to the declaration. From v0.44.0 it records every asset without applying
  the asset-scope policy, so it needs no policy file. An observation of another ruleset is kept as a record only and makes no
  detections. An old observation ingested without a source (before upstream v0.21.0) keeps the assets and communications left
  in its snapshot as "unverifiable" evidence. Each node's line counts newly absorbed,
  already absorbed and not reproduced observations, with the reasons.
- **The asset-scope policy:** the report, sessions and finalizing apply the **active policy** recorded in the record store when they read
  the merge (from v0.44.0). `activate-scope -adopt` records the first one. Until then these commands stop; absorbing works. Changing the
  policy needs no loading or absorbing again (see [Changing the asset-scope policy](#changing-the-asset-scope-policy)).
- **`pqcaton-report -merged`:** only reads the merge; it does not absorb.
- **`open -merged`:** the session records the merge version, the declaration digest, the processing conditions and the nodes. It is
  refused together with `-results` or a label for this machine.
- A policy file given to these commands (`-scope-assets`, or `PQCATON_SCOPE_ASSETS` for the report) does not choose the policy. It is only
  checked against the active one, and a different policy stops the command.
- **`rereview`:** reconciles the same session again after the merge or the active policy changed. Only items whose basis is the same
  keep their conclusion, and any change removes the signature. When the policy changed, the signature is removed even if every item
  stayed the same. For a session opened from a results folder add `-results <results-dir>` (from v0.44.0).
- **`close`:** a merged session needs `-decl` and `-o`, and is finalized only when the merge, rebuilt, matches the session. Otherwise it says
  whether to `rereview` or `absorb` first. A plan item with no evidence, or whose evidence no pqcota snapshot holds with the same
  content, is refused as `no-snapshot`.
- **`delta -merged`:** judgments finalized from a merged session are compared with `-merged`. The judgment ledger records the rule each
  judgment's basis was counted with, so a mismatched input stops with the right one named.

#### Sessions from a results folder and the policy (from v0.44.0)

- With `PQCATON_DSN` set, sessions and reports from a results folder, and a scan of this machine, take the active policy too. Without
  it they take the `-scope-assets` file, and the report says so.
- A session finalized under the active policy needs `-o`: its record in the store belongs to a receipt. A session judged under the active
  policy is not finalized, reviewed again or moved to a new round without `PQCATON_DSN`, even if you give the same policy file.
- `close`, `rereview`, `scope-status` and `delta` use the organization the session was opened for, so `-org` can be left out. Naming
  another one is refused. Up to v0.43.0, closing without `-org` recorded the judgments under `local`; give `-judgments` a new file for
  later finalizations of another organization. To compare such an old ledger with `delta`, add `-legacy-local-ledger`. It cannot be told
  from a ledger that really is of `local`, so use it only when you are sure the ledger was written that way.
- Load the results into pqcota **without** `-scope-assets`. The plan points to the snapshot loaded that way, and with `PQCOTA_DSN` set
  `close` of a session opened from a results folder refuses a plan whose evidence is not in the history. If you used to load with `-scope-assets`, load the latest results once
  without it.

#### Changing the asset-scope policy

Finalize the change in an asset scope session (`pqcaton-scope`), then activate the finalized file:

```bash
./bin/pqcaton-decide activate-scope -candidate asset-scope.csv -scope-session scope-session.json -org acme
```

```bash
./bin/pqcaton-decide scope-status -org acme
```

- It adds one line to the record store: the policy file, its number, who approved it (the reviewer of the asset scope session) and when.
  Nothing is loaded, reconciled or opened again. `-dry-run` checks the same and writes nothing. If a save to these files has not
  finished, it does not recover it and stops.
- The first policy is recorded with `-adopt` or `-adopt-none`. Before that a finalized policy is not activated either.
- A file or session changed by hand after finalizing is refused.
- The merge applies the new policy to every record from then on. A session judged under another policy is not finalized until it is
  reviewed again (`rereview`). One already finalized stays finalized.
- Finalizing keeps the policy, whether each judged item was managed, and its evidence in the record store, and the receipt records the
  activation number. Changing the policy later does not change them. Finalizations made with v0.43.0 or earlier, or without
  `PQCATON_DSN`, have no such record.
- A file that differs only in notes or layout is recorded as a new activation, but the merge and the sessions stay as they were.
- A past merge can be replayed under an earlier policy with its digest, printed by the report:
  `pqcaton-report -merged -at <commit> -policy <digest>`.

#### Looking at exclusion approvals again

For each asset the policy dropped, `pqcaton-scope review` finds **the rule that dropped it** and looks up the last record of that rule in
the judgment ledger the scope finalization wrote (from v0.44.1).

```bash
./bin/pqcaton-scope review asset-scope.csv results/ -judgments scope-judgments.jsonl -org acme
```

| The last record of the rule | Result |
|---|---|
| An exclusion approval within its lifetime (`-ttl`, 180 days by default) | Not listed |
| An exclusion approval past its lifetime | Expired approval (`approval_stale`) |
| A withdrawal | No valid approval (`approval_withdrawn`) |
| None, also when only the asset itself was judged | No approval (`never_judged`) |
| A record of v0.44.0 or earlier | Cannot be told (`approval_unverifiable`): it does not say whether adding or withdrawing was approved. For a rule with a `/` in the runtime or library cell it does not tell which rule it is about either |

Renewing approvals and changing rules open the session differently.

**To renew approvals and keep the rules**, open the same layer files **without** `-base`. Every rule comes up for approval again. With
`-base` no rule has changed, so nothing comes up. The policy equals the active one, so it need not be activated again.

```bash
./bin/pqcaton-scope open org.csv prod.csv -org acme > scope-renewal.json
```

**To add or withdraw rules**, always give the policy in use with `-base`. Without it the missing rule is not noticed and the withdrawal is
not recorded in the ledger. After finalizing, activate it with `activate-scope` as above.

```bash
./bin/pqcaton-scope open org.csv prod.csv -base asset-scope.csv -org acme > scope-change.json
```

In both cases fill in the conclusions, the reviewer and the signature, and finalize into the same ledger.

```bash
./bin/pqcaton-scope close scope-renewal.json -o asset-scope.csv -judgments scope-judgments.jsonl -org acme
```

- Approvals written by v0.44.0 or earlier all come up once as "cannot be told". One renewal as above clears them.
- A session opened by v0.44.0 or earlier and not finalized is refused by `close` when one of its rules without a `node`
  condition has a `/` in the runtime, the library or the app key. Open the same layer files again. Sessions already finalized are not affected.
- An approval belongs to the rule. If an approved rule later drops a newly observed asset, that is not announced separately. This command
  names every dropped asset, so check them there.

A session already opened from a results folder changes its input to the merge only in a new round, opened by a person (from v0.37.0).
Absorb first, then:

```bash
./bin/pqcaton-decide new-round session.json -decl declaration.json -merged -o merged.json -org acme
```

- The upstream ruleset, the asset-scope policy and the organization must be the same as the old session's, and no observation may be
  left unabsorbed. If the ruleset or the policy changed, open that round first.
- Earlier conclusions are carried only as reference values, also where the evidence looks the same, because the merge counts its basis
  by another rule. Items the merge does not have are only in the report beside the new session.
- A session opened by scanning this machine cannot be handed over. It records the label given to the machine, not an organization;
  open a new session with `open -merged`.
- `delta -merged` can compare after the new session is finalized into the ledger.

An observation that cannot be reproduced, because it was ingested under another ruleset, keeps blocking finalizing. When a person decides that the merge will not use it, exclude it from absorbing, **before running `absorb`** (from v0.37.0).
`pqcaton-report -merged` lists the observation numbers.

```bash
./bin/pqcaton-decide exclude-observation 12 -dry-run -org acme
```

```bash
./bin/pqcaton-decide exclude-observation 12 -confirm <fingerprint> -operator <name> -reason <text> -org acme
```

```bash
./bin/pqcaton-decide cancel-exclusion <exclusion> -operator <name> -reason <text> -org acme
```

- `-dry-run` writes nothing. For each result of the observation it shows whether a result already absorbed covers it, and a fingerprint.
  `-confirm` records the exclusion only while the fingerprint is the same; if the judgment changed in between, preview it again.
- **Exclude first, then run `absorb`.** `absorb` also records an observation it cannot reproduce, as not reproduced. Such an observation
  can no longer be excluded.
- An observation that can be absorbed now cannot be excluded. One excluded up to v0.43.0 because its policy file was lost can be absorbed
  from v0.44.0. The exclusion stays in effect and the report says it can be absorbed; to use it, cancel the exclusion and run `absorb`.
- A later result of the same node and unit does not settle it: whether the collector could access everything is not on record, so it is
  shown as a range you accept.
- Items of a unit that nothing covers are not "detected" but "not confirmed" (`newer-result-excluded`). Observing and absorbing again
  usually clears it. For a unit with a weak deployment key, or a result that does not say what it covered, observing again does not;
  only cancelling the exclusion does.
- An undeclared item that becomes "not confirmed" moves to the past list and is no longer a required judgment.

A merged item can also be removed, and a removal cancelled, without the screen (from v0.41.0). An edge is named by its key as
`pqcaton-report -merged` prints it (a JSON array), an asset by node, runtime and component:

```bash
./bin/pqcaton-decide remove-item edge '<key>' -decl declaration.json -operator <name> -reason <text> -org acme
```

```bash
./bin/pqcaton-decide remove-item asset <node> <runtime> <component> -decl declaration.json -operator <name> -reason <text> -org acme
```

```bash
./bin/pqcaton-decide cancel-removal <removal> -operator <name> -reason <text> -org acme
```

- The removal covers every evidence of the item that is visible now and prints the command that undoes it. An item that is not in the
  merge, or already removed, is refused.
- Removing and cancelling change the merge version, so open merged sessions need a `rereview`.
- Excluding and cancelling change the merge version, so open merged sessions need a `rereview`. The exclusion and its reason stay in the
  reports and in the output of `close`. It is not counted as absorbed.
- A cancellation keeps the record. If the observation is still in the pqcota history, it blocks finalizing again until it is absorbed.

**When upgrading to v0.37.0**, one table (`pqcaton_merge_absorb_exclusions`) must be created first, even if you exclude nothing.
Put the table owner's connection in `PQCATON_DSN` and run this once. It only creates the missing tables and absorbs nothing. Do not use
`absorb` instead: it would also absorb the observations you want to exclude.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

If you cannot run commands as the owner, run the same command as the writing role: it prints the SQL for the owner to run and stops. A
role that is not the owner needs these rights:

```sql
GRANT SELECT, INSERT ON pqcaton_merge_absorb_exclusions TO pqcaton_app;
GRANT USAGE ON SEQUENCE pqcaton_merge_absorb_exclusions_seq_seq TO pqcaton_app;
-- a read-only role needs SELECT only
```

Commands of v0.36.0 and earlier do not know exclusions. Upgrade every installation that shares the record store together.

**When upgrading to v0.40.0**, run `prepare-store` again in the same way, **with the v0.40.0 command**: commands of v0.39.0 and earlier do not create the new tables. It creates the tables in which absorbing keeps the originals
(`pqcaton_merge_observations`, `pqcaton_merge_source_originals`, `pqcaton_merge_snapshot_originals`) and the one that keeps the number
pairs of a restore (`pqcaton_merge_epoch_pairs`). A role that is not the owner needs these rights:

```sql
GRANT SELECT, INSERT ON pqcaton_merge_observations, pqcaton_merge_source_originals,
  pqcaton_merge_snapshot_originals, pqcaton_merge_epoch_pairs TO pqcaton_app;
-- a read-only role needs SELECT only
```

Observations absorbed before v0.40.0 have no original in the record store, and the report lists them as needing the history. Run `absorb`
again while the history still has them: it fills in their originals and keeps the absorption and its time.

Up to v0.39.0 the merge version counted only the absorbed observations still in the upstream history; v0.40.0 counts every absorption. If
pruning has removed absorbed observations from the history, the upgrade alone changes the version, and open merged sessions can go to
rereview.

**When upgrading to v0.41.0** (upstream pqcota v0.29.0, ruleset `pqcota-enrich/v5`), go in this order:

1. Stop the absorbing commands, screens and scheduled jobs of pqcaton.
2. Install the v0.41.0 commands and run **v0.41.0's** `prepare-store` with the table owner's connection. It creates the tables that keep
   the v2 fingerprint the history stored for each absorbed snapshot (`pqcaton_merge_observation_fingerprints`) and the snapshots kept
   under it (`pqcaton_merge_snapshot_originals_v2`).
3. Upgrade the screen and scheduled jobs to a version that uses the v0.41.0 core. Do not resume them yet.
4. Upgrade every upstream controller program together to v0.29.0 and run upstream `-init-schema` as the schema owner. It adds one
   column, so the upstream rights stay as they are.
5. Check that every other reader of the same history (pqcaton screens, tools that read upstream v0.29.0 snapshots) is upgraded.
6. Resume what you stopped in step 1.
7. Upgrade the JVM collector (`pqcota-jvmscan` · `collector.jar`) as well. The new JCA fields appear in results loaded after that.

A role that is not the owner needs these rights:

```sql
GRANT SELECT, INSERT ON pqcaton_merge_observation_fingerprints, pqcaton_merge_snapshot_originals_v2 TO pqcaton_app;
-- a read-only role needs SELECT only
```

- The ruleset is part of the processing conditions, so observations loaded under v4 drop out of the merge. Load and absorb again, and
  open the ruleset change round for open sessions: they stop at the close check.
- The first load after upgrading upstream makes a new snapshot even when the content is the same.
- Edge keys changed from values joined with `|` to a JSON array. v0.41.0 moves the detections and removals that v0.40.0 wrote to the new
  key by reading the original result again. When it cannot (the old key matches two edges, or neither the kept original nor the history
  has the result), the detection stays out of the merge and the removal holds the items it might have covered, so the session cannot be
  finalized. `pqcaton-report -merged` lists them. Cancel that removal with `cancel-removal`, then remove what still has to go with
  `remove-item edge` and its new key.
- A plan refers to a snapshot by its v2 fingerprint when the history stored one. Snapshots written before upstream v0.29.0 have none
  and are still referred to by v1.

**When upgrading to v0.42.0** (the upstream version and ruleset stay as in v0.41.0), the record store gets a commit ledger, and the
records already there move into its first slot once. Go in this order:

1. Stop the absorbing commands, screens and scheduled jobs of **every organization** that uses the same record store. The transition
   runs once for the whole database, and after it commands of v0.41.0 or earlier cannot write to the record store.
2. Install the v0.42.0 commands and run **v0.42.0's** `prepare-store` with a superuser's connection, or with a role that owns the
   merge tables and has `BYPASSRLS`. If you use `PQCATON_REQUIRE_RLS=1`, such a connection is refused, so run this one command without it.
3. If the commands, screen or scheduled jobs use a role that is not the owner, grant that role the rights on the ledger table
   (`SELECT, INSERT` for the reading and writing account, `SELECT` only for a read-only one).
4. Upgrade the screen and scheduled jobs to a version that uses the v0.42.0 core, and only then resume them.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

```sql
GRANT SELECT, INSERT ON pqcaton_merge_commits TO pqcaton_app;
-- a read-only role needs SELECT only
```

- Row level security is forced on the merge tables, so a plain owner cannot see other organizations' records and cannot convert; it
  stops without changing anything. Do not give `BYPASSRLS` to the operating roles; use it for the transition only.
- The transition is one transaction: it locks the tables, takes a fingerprint of each organization's records, adds the `merge_seq`
  column, and writes ledger line 1 (`transition`) for each organization with records. If the records read back at line 1 differ from
  the fingerprint, everything is rolled back. An already converted store is left alone.
- The order of the records kept before the transition was never recorded and is not guessed. They all belong to line 1, and no earlier
  state is replayed.

**When upgrading to v0.44.0** (the upstream version and ruleset stay as in v0.43.0), the tables change and the observations already
absorbed are reprocessed once. Go in this order:

1. Stop the commands, screens and scheduled jobs of **every organization** that uses the same record store. Once the tables have
   changed, commands of v0.43.0 or earlier can neither read nor write the record store.
2. Install the v0.44.0 commands and run **v0.44.0's** `prepare-store` with the connection of the owner of the merge tables. Coming
   straight from v0.41.0 or earlier it also does the transition of v0.42.0, which needs a superuser's connection, or an owner with
   `BYPASSRLS`. If you use `PQCATON_REQUIRE_RLS=1`, such a connection is refused, so run this one command without it in that case. Up to
   v0.44.0 the refusal came **after** the tables were changed: the conversion may be done even though the command failed, so run
   `prepare-store` again without the value to check. Coming from v0.42.0 or v0.43.0, use the owner without `BYPASSRLS` and leave the
   value as it is.
3. A role that is not the owner needs the rights on the new tables. **Coming straight from v0.41.0 or earlier, it also needs the rights on
   the tables of the versions in between**: run every line of the second SQL below that applies to your version.
4. Run `reprocess` for each organization. Look at what it will process with `-dry-run` first.
5. If it reports observations whose originals are only in the pqcota history, run `absorb` for that organization: it fills in the
   originals and reprocesses them.
6. Record the asset-scope policy in use as the active policy, once for each organization. If none is used, give `-adopt-none` in place of
   `-adopt <file>`. Until then the report and the sessions on the merge stop.
7. Take `-scope-assets` out of the pqcota ingest commands and scheduled jobs. To finalize a plan in a session opened from a results
   folder, load the latest results once without a policy.
8. Upgrade the screen and scheduled jobs to a version that uses the v0.44.0 core, and only then resume them. Open merged sessions need
   a `rereview`. The account that runs `close` needs the writing rights below: finalizing writes to the record store.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

```sql
GRANT SELECT, INSERT ON pqcaton_merge_processed_observations, pqcaton_merge_policy_originals,
  pqcaton_merge_policy_activations, pqcaton_merge_finalizations TO pqcaton_app;
-- a read-only role needs SELECT only
```

Only when coming straight from v0.41.0 or earlier, run these too: each statement whose version at the end is the one you use now or a newer
one. Granting a right again changes nothing.

```sql
GRANT SELECT, INSERT ON pqcaton_merge_commits TO pqcaton_app;                      -- from v0.41.0 or earlier
GRANT SELECT, INSERT ON pqcaton_merge_observation_fingerprints,
  pqcaton_merge_snapshot_originals_v2 TO pqcaton_app;                             -- from v0.40.0 or earlier
GRANT SELECT, INSERT ON pqcaton_merge_observations, pqcaton_merge_source_originals,
  pqcaton_merge_snapshot_originals, pqcaton_merge_epoch_pairs TO pqcaton_app;     -- from v0.39.0 or earlier
GRANT SELECT, INSERT ON pqcaton_merge_absorb_exclusions TO pqcaton_app;           -- from v0.36.0 or earlier
GRANT USAGE ON SEQUENCE pqcaton_merge_absorb_exclusions_seq_seq TO pqcaton_app;   -- from v0.36.0 or earlier
-- a read-only role needs only SELECT on each table and no right on the sequence
```

```bash
./bin/pqcaton-decide reprocess -dry-run -org acme
```

```bash
./bin/pqcaton-decide reprocess -org acme
```

```bash
./bin/pqcaton-decide activate-scope -adopt scope-assets.csv -operator kim -org acme
```

- `reprocess` processes the observations again without a policy, from the originals kept in the record store. It adds records and
  changes none, and one organization is one ledger line. If it stops midway nothing is left; run again, it processes what remains.
- While an observation that can be reprocessed is not, the report still works but a merged session cannot be finalized.
- An observation with no original anywhere is read from the detection records of the earlier version. An asset whose management the
  current policy cannot tell becomes "unknown": it must be judged by a person and cannot go into a plan. It can be told when no rule
  applies to the node, or when the policy is the one it was absorbed under.
- An asset the policy left out when the observation was loaded is not in the pqcota snapshot. If it becomes managed, a plan item for it is
  refused as `no-snapshot`. Loading the same result once without a policy and absorbing it clears that.
- Sessions finalized up to v0.43.0 and their evidence are looked up as before.

### Looking at a past merge

From v0.42.0 the record store numbers every write that adds merge records in the ledger: absorbing, filling in preserved data, reprocessing, removals
and their cancellations, absorb exclusions and their cancellations, run source links, and restore number pairs. That number shows the
merge as it was.

```bash
./bin/pqcaton-report -merged -timeline -org acme declaration.json
```

```bash
./bin/pqcaton-report -merged -at <commit> -org acme declaration.json
```

- The timeline shows each run of commits with the same merge version as one slot. Lines that left the version unchanged, such as
  absorbing a node outside the targets, fold into the slot before. A page has 20 slots; read older ones with the `-before` it prints.
- Both commands work from the record store alone: `PQCATON_DSN` (a read-only account is enough) is all they need. The replay itself
  never reads the pqcota history. Only when `-at` replays the latest commit and `PQCOTA_DSN` is set does the report also read the
  history, to build the latest merge and compare; the timeline never reads it.
- For each slot the timeline shows the identity of its replay and, for each ledger line in it, the number, kind, rows added, time
  recorded and targets (nodes, observations, items).
- A replay uses what the record store held up to that commit. **Later records come in at two places**: the policy that decides managed and
  excluded, and the reprocessing of observations absorbed up to v0.43.0 (the two items below). It does not read the pqcota history, so it does not look for
  observations not absorbed, and its targets come from the declaration and the records up to that commit. The replay of the latest
  slot can therefore differ from the latest merge, which widens the targets and moves old edge keys with the history. When the latest
  commit is replayed with `PQCOTA_DSN` set, the report compares it with the latest merge and shows the difference; without it, the
  report says it did not compare. If another write commits after the replay and the ledger moves, the report does not compare and
  names both commits; replay the new latest commit again. It does not compare either when `-policy` chose a policy that is not the
  active one, or when `-transition` fixed the reprocessing.
- Managed and excluded follow the policy active now. If the policy changed since, the replay shows the merge under another policy than
  then. To read it under a policy activated before, give `-policy <digest>` with the digest the report prints.
- Observations absorbed up to v0.43.0 are read as the last reprocessing left them, and the report names its commit. To get the same
  replay after a later reprocessing, add `-transition <commit>`; `0` uses none (from v0.44.0).
- A replayed report is read-only: it cannot open a session or serve as the basis of a rereview, a finalization or a removal.

From v0.43.0 a start commit given with `-from` replays only the records committed from that commit to the `-at` commit.

```bash
./bin/pqcaton-report -merged -from <start commit> -at <end commit> -org acme declaration.json
```

- It uses the observations absorbed in the range and the results, processing and detections they brought. A source first absorbed
  before the range keeps its results, and its run links up to the end commit are included. Processing and detections are only those
  made under the processing conditions of the absorbs in the range.
- Removals and absorb exclusions apply as they stood at the end commit, so an item removed before the range does not come back.
- Target nodes with nothing absorbed in the range are listed apart as "no observation absorbed in this range", which is not the same
  as a node never observed.
- A range replay is not compared with the latest merge and does not read the history. `-from 1` is the same as leaving `-from` out.
  Commit 1 holds every record from before the transition, so those records cannot be split into ranges.

### When the record store and the pqcota history do not belong together

`the pqcaton record store and the pqcota history do not belong together` means that a number the record store points to is another
observation in the current history (from v0.38.0). Absorbing and excluding stop without writing anything. From v0.40.0 the report,
sessions and finalizing go on from the record store alone and say that the observations not absorbed could not be checked
(`history-mismatch`); the receipt of a finalized session records it.

1. Check that `PQCOTA_DSN` and `PQCATON_DSN` are the two databases that were used together before. If a connection was wrong, correct it and
   run the same command again.
2. If the history should have been restored from a backup but was created anew, restore the backup. A restored copy of the same history is
   used as it is, also at another address.
3. If the history was really replaced, do not continue with that record store. Follow "Restarting an organization whose history was
   replaced" below. Do not delete or edit its rows to make them fit. If the history was lost and nothing was loaded into the new one yet,
   restore it from the record store instead ("When the pqcota history was lost" below).

**A replacement whose numbers do not overlap is not detected.** If the new history has no observation with that number, it looks the same as
one that was pruned. The same holds if another organization used the number. So if you replaced the
history, follow the steps below even when this error does not appear.

### When the pqcota history was lost

From v0.40.0 absorbing keeps the originals in the record store, so a lost pqcota history can be filled again from it. Restore into an empty
history before loading anything new, with a `PQCOTA_DSN` account that can load into the history.

```bash
./bin/pqcaton-decide restore-history -org acme -dry-run
```

```bash
./bin/pqcaton-decide restore-history -org acme
```

- `-dry-run` lists what would be restored and what is left out, and writes nothing.
- Each node's observations are restored in their order with their observation keys. pqcota numbers them again; the record store keeps the
  pairs, so sessions, plans and the judgment ledger keep the numbers they have.
- Left out, each with its reason: observations loaded without sources, absorbed before v0.40.0, whose key basis was not kept, with a part of
  the original missing, and excluded ones. The merge keeps their items from the record store.
- If it stops, run it again: it continues where it stopped.
- Once restored, only the history restored last can be used. The history from before the restore, and an earlier restore if the history
  was lost again, stop absorbing and excluding with `superseded-restore`, and their reports say the check was not done (`history-mismatch`).
  Point `PQCOTA_DSN` at the restored history.
- At the end it checks that every restored observation is in the history with its key and snapshot, in order, and that nothing of those nodes
  is left unabsorbed. If the check fails, it says what does not match; do not load new results until that is resolved.
- `-allow-before-retention` also restores observations older than a retention cut of the history.

### Restarting an organization whose history was replaced

Close the old records as one set and keep them, then start again with an empty database and a new work folder. The set is the merge tables,
the judgment ledger, the session and plan files, and the state directory (`.pqcaton`). **Do not empty only the merge tables.** If the old
ledger stays and is compared with the new merge, `delta` may not stop and may answer that nothing changed.

1. Stop the screen, commands and scheduled runs **of the organization whose history was replaced**. Leave the other organizations alone.
2. Back up the record database and the work folder, restore them into another database and check that they can be read. Run `pg_dump` as a
   superuser or a `BYPASSRLS` role; as the table owner it fails because of row-level security. Keep a backup of the old pqcota history with
   them if there is one. Seeing the old merge again with `pqcaton-report -merged` needs that history too.
3. Stop that organization from writing to the old records (see "Closing the old records" below).
4. Create a new database and an account for that organization, and change only that organization's `PQCATON_DSN`. Copy **only the declaration
   and the asset-scope policy file in use** into a new work folder. Do not copy `.pqcaton`, `.pqcaton.lock`, sessions, plans or the judgment
   ledger.
5. In the new folder, run `prepare-store` with the table owner's connection and grant the rights. Then absorb and open a session with the
   organization's account. Exclude an observation, if needed, before absorbing.

```bash
./bin/pqcaton-decide prepare-store -org acme
```

```sql
GRANT USAGE ON SCHEMA public TO pqcaton_acme;
GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO pqcaton_acme;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO pqcaton_acme;
```

```bash
./bin/pqcaton-decide activate-scope -adopt scope-assets.csv -operator kim -org acme
./bin/pqcaton-decide absorb declaration.json -org acme
./bin/pqcaton-decide open declaration.json -merged -org acme > session.json
```

Every item is judged again. Earlier conclusions are not carried over; use the kept copy for reference. The new database has no active policy,
so the policy in use is recorded once with `-adopt` (or `-adopt-none`).

#### Closing the old records

| Deployment | How to close |
|---|---|
| Only that organization uses the database | Revoke `INSERT` from the writing account. The database may be renamed |
| The database is shared, the accounts are separate | Revoke `INSERT` only from that organization's writing account. Leave the database name and the other accounts as they are |
| Both the database and the account are shared | Rights cannot stop only that organization. Cut its use as described below |

```sql
REVOKE INSERT ON pqcaton_merge_absorb_exclusions, pqcaton_merge_absorbed_sources,
  pqcaton_merge_absorptions, pqcaton_merge_commits, pqcaton_merge_detections,
  pqcaton_merge_epoch_pairs, pqcaton_merge_finalizations, pqcaton_merge_observation_fingerprints,
  pqcaton_merge_observations, pqcaton_merge_policy_activations, pqcaton_merge_policy_originals,
  pqcaton_merge_processed_observations, pqcaton_merge_processing, pqcaton_merge_removals,
  pqcaton_merge_results, pqcaton_merge_run_sources, pqcaton_merge_snapshot_originals,
  pqcaton_merge_snapshot_originals_v2, pqcaton_merge_source_originals
  FROM pqcaton_acme_old;
REVOKE INSERT ON pqcota_judgments FROM pqcaton_acme_old;  -- only if this table is in use
```

With a shared account, row-level security does not stop it either, because that account can connect as any organization. Replace the old
`PQCATON_DSN` everywhere in that organization's screen, commands and scheduled runs, and use a separate account in the new database. Note the
row counts of the old records and count them again later. If they grew, something still uses the old connection. To stop it with rights, first
give each organization its own account.

```sql
SELECT set_config('pqcaton.org', 'acme', false);
SELECT 'absorb_exclusions' AS merge_table, count(*) FROM pqcaton_merge_absorb_exclusions WHERE org = 'acme'
UNION ALL SELECT 'absorbed_sources', count(*) FROM pqcaton_merge_absorbed_sources WHERE org = 'acme'
UNION ALL SELECT 'absorptions', count(*) FROM pqcaton_merge_absorptions WHERE org = 'acme'
UNION ALL SELECT 'commits', count(*) FROM pqcaton_merge_commits WHERE org = 'acme'
UNION ALL SELECT 'detections', count(*) FROM pqcaton_merge_detections WHERE org = 'acme'
UNION ALL SELECT 'epoch_pairs', count(*) FROM pqcaton_merge_epoch_pairs WHERE org = 'acme'
UNION ALL SELECT 'finalizations', count(*) FROM pqcaton_merge_finalizations WHERE org = 'acme'
UNION ALL SELECT 'observation_fingerprints', count(*) FROM pqcaton_merge_observation_fingerprints WHERE org = 'acme'
UNION ALL SELECT 'observations', count(*) FROM pqcaton_merge_observations WHERE org = 'acme'
UNION ALL SELECT 'policy_activations', count(*) FROM pqcaton_merge_policy_activations WHERE org = 'acme'
UNION ALL SELECT 'policy_originals', count(*) FROM pqcaton_merge_policy_originals WHERE org = 'acme'
UNION ALL SELECT 'processed_observations', count(*) FROM pqcaton_merge_processed_observations WHERE org = 'acme'
UNION ALL SELECT 'processing', count(*) FROM pqcaton_merge_processing WHERE org = 'acme'
UNION ALL SELECT 'removals', count(*) FROM pqcaton_merge_removals WHERE org = 'acme'
UNION ALL SELECT 'results', count(*) FROM pqcaton_merge_results WHERE org = 'acme'
UNION ALL SELECT 'run_sources', count(*) FROM pqcaton_merge_run_sources WHERE org = 'acme'
UNION ALL SELECT 'snapshot_originals', count(*) FROM pqcaton_merge_snapshot_originals WHERE org = 'acme'
UNION ALL SELECT 'snapshot_originals_v2', count(*) FROM pqcaton_merge_snapshot_originals_v2 WHERE org = 'acme'
UNION ALL SELECT 'source_originals', count(*) FROM pqcaton_merge_source_originals WHERE org = 'acme';
SELECT count(*) FROM pqcota_judgments WHERE org = 'acme';  -- only if this table is in use
```

## Where it stands

The engine and the screen both work: reconciliation, the review–finalize state machine and persisted judgments, asset-scope governance,
the commands (`pqcaton-report`, `pqcaton-decide`, `pqcaton-scope`, `pqcaton-collectors`) and, up to v0.33.0 in this repository, the screens. Observation and applying changes stay in
pqcota. The [demo](../demo/README.md) runs on top of pqcota's discovery demo.

## What it does not decide

What to change and in which order is **not decided by this tool**. It structures what is to be judged, and people finalize. The screen's
structure and texts are in the [design](developers.md) and the release notes; the inside of observation is in pqcota's
[discovery design](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/discovery/design.md).

For the full record of every step, command and decision, read [journey.ko.md](journey.ko.md).
