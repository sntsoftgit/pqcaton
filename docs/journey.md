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
| 1. Preparation | pqcota, Go and Ansible | **This repository alone can do nothing**, because without observation there is nothing to reconcile. The reverse holds: pqcota alone can finish the whole process |
| 2. Declaration | The organization writes down "this is what we know" (from a CMDB or by hand) | Reconciliation needs two sides; the declaration is the one only the organization can write. "What to look at" has two layers: managed nodes and the cryptographic asset scope |
| 3. Observation and ingest | pqcota observes and ingests | There is a main path (pqcota's results) and a shortcut (scanning this machine, Linux only) |
| 4. Reconciliation | Three states: CONFIRMED, UNDECLARED, UNOBSERVED, with confidence and the governance topology | **UNDECLARED is the first use**; **UNOBSERVED is not decided by the machine** |
| 5. Review and finalize | Judgment, approval and finalize are three different things | The reconciliation engine does not give the answer; it structures what people judge |
| 6. Generate, apply, roll back | Back to pqcota with one `FinalizedPlan` | **Nothing is applied before finalizing**, and applying is the one step that must not run twice |
| 7. Continuing | Re-observation with delta review, expiring old judgments, re-reviewing exclusions | An exclusion is not a permanent exemption; the judgment history stays append-only |

## Running it once with commands

Without the screen and without pqcota, the shortcut scans **this machine itself** (`/proc`, Linux) and goes through open → judge →
finalize → delta with `pqcaton-decide`. It is for seeing the steps; real observation goes through pqcota's `results/`
(`pqcaton-decide open -results`). Run it in the repository after `go build -o bin/ ./inventory/cmd/...`.

```bash
umask 022
printf 'node,runtime,component\nlocal,openssl,libssl\nlocal,jca,jca-provider-chain\n' > decl.csv
./bin/pqcaton-decide open decl.csv local > session.json
```

`umask 022` is needed because `close` refuses a session file other users can write (Ubuntu's default umask 002 makes it 0664).
Between `open` and `close` a person fills in `session.json`: one conclusion per policy under `policy_decisions`, and `reviewer` and
`signature`. Until every mandatory item is judged, `close` refuses and lists what is left. For a trial run you can fill them like this:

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
./bin/pqcaton-decide absorb declaration.json scope-assets.csv -org acme
PQCATON_SCOPE_ASSETS=scope-assets.csv ./bin/pqcaton-report -merged -org acme declaration.json
./bin/pqcaton-decide open declaration.json -merged -scope-assets scope-assets.csv -org acme > session.json
./bin/pqcaton-decide rereview session.json -decl declaration.json -scope-assets scope-assets.csv -org acme
./bin/pqcaton-decide close session.json -decl declaration.json -scope-assets scope-assets.csv -o plan.json -judgments judgments.jsonl -org acme
./bin/pqcaton-decide delta judgments.jsonl declaration.json -merged -scope-assets scope-assets.csv -org acme
```

- **`absorb`:** absorbs the observations of the nodes that link to the declaration. Processing conditions are reproduced only with the
  policy files given here. An observation with source results that is not reproduced is kept as a record only and makes no
  detections. An old observation ingested without a source (before upstream v0.21.0) keeps the managed assets and communications left
  in its snapshot as "unverifiable" evidence. Each node's line counts newly absorbed,
  already absorbed and not reproduced observations, with the reasons.
- **`pqcaton-report -merged`:** only reads the merge; it does not absorb.
- **`open -merged`:** the session records the merge version, the declaration digest, the processing conditions and the nodes. It is
  refused together with `-results` or a label for this machine.
- **`rereview`:** reconciles the same session again after the merge changed. Only items whose basis is the same keep their
  conclusion, and any change removes the signature.
- **`close`:** a merged session needs `-decl`, and is finalized only when the merge, rebuilt, matches the session. Otherwise it says
  whether to `rereview` or `absorb` first. A plan item with no evidence, or whose evidence no pqcota snapshot holds with the same
  content, is refused as `no-snapshot`.
- **`delta -merged`:** judgments finalized from a merged session are compared with `-merged`. The judgment ledger records the rule each
  judgment's basis was counted with, so a mismatched input stops with the right one named.

A session already opened from a results folder changes its input to the merge only in a new round, opened by a person (from v0.37.0).
Absorb first, then:

```bash
./bin/pqcaton-decide new-round session.json -decl declaration.json -merged -scope-assets scope-assets.csv -o merged.json -org acme
```

- The upstream ruleset, the asset-scope policy and the organization must be the same as the old session's, and no observation may be
  left unabsorbed. If the ruleset or the policy changed, open that round first.
- Earlier conclusions are carried only as reference values, also where the evidence looks the same, because the merge counts its basis
  by another rule. Items the merge does not have are only in the report beside the new session.
- A session opened by scanning this machine cannot be handed over. It records the label given to the machine, not an organization;
  open a new session with `open -merged`.
- `delta -merged` can compare after the new session is finalized into the ledger.

An observation that cannot be reproduced, because it was ingested under an older ruleset or its policy file is lost, keeps blocking
finalizing. When a person decides that the merge will not use it, exclude it from absorbing, **before running `absorb`** (from v0.37.0).
`pqcaton-report -merged` lists the observation numbers.

```bash
./bin/pqcaton-decide exclude-observation 12 -dry-run -scope-assets scope-assets.csv -org acme
```

```bash
./bin/pqcaton-decide exclude-observation 12 -confirm <fingerprint> -operator <name> -reason <text> -scope-assets scope-assets.csv -org acme
```

```bash
./bin/pqcaton-decide cancel-exclusion <exclusion> -operator <name> -reason <text> -org acme
```

- `-dry-run` writes nothing. For each result of the observation it shows whether a result already absorbed covers it, and a fingerprint.
  `-confirm` records the exclusion only while the fingerprint is the same; if the judgment changed in between, preview it again.
- **Exclude first, then run `absorb`.** `absorb` also records an observation it cannot reproduce, as not reproduced. Such an observation
  can no longer be excluded, and is not processed again when its policy file turns up.
- An observation that can be absorbed now cannot be excluded. Policy files you found go after the observation number; if one matches its
  processing conditions, the command says to absorb instead.
- A later result of the same node and unit does not settle it: whether the collector could access everything is not on record, so it is
  shown as a range you accept.
- Items of a unit that nothing covers are not "detected" but "not confirmed" (`newer-result-excluded`). Observing and absorbing again
  usually clears it. For a unit with a weak deployment key, or a result that does not say what it covered, observing again does not;
  only cancelling the exclusion does.
- An undeclared item that becomes "not confirmed" moves to the past list and is no longer a required judgment.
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

### When the record store and the pqcota history do not belong together

`the pqcaton record store and the pqcota history do not belong together` means that a number the record store points to is another
observation in the current history (after v0.37.0). The report, sessions, finalizing, absorbing and excluding stop without writing anything.

1. Check that `PQCOTA_DSN` and `PQCATON_DSN` are the two databases that were used together before. If a connection was wrong, correct it and
   run the same command again.
2. If the history should have been restored from a backup but was created anew, restore the backup. A restored copy of the same history is
   used as it is, also at another address.
3. If the history was really replaced, do not continue with that record store, and do not delete or edit its rows to make them fit. How to
   continue is not decided yet ([issue #8](https://github.com/sntsoftgit/pqcaton/issues/8)).

**A replacement whose numbers do not overlap is not detected.** If the new history has no observation with that number, it looks the same as
one that was pruned. The same holds if another organization used the number. When you replace the history database, do not rely on this
check; look at the record store as well.

## Where it stands

The engine and the screen both work: reconciliation, the review–finalize state machine and persisted judgments, asset-scope governance,
the commands (`pqcaton-report`, `pqcaton-decide`, `pqcaton-scope`, `pqcaton-ui`) and the screens. Observation and applying changes stay in
pqcota. The [demo](../demo/README.md) runs on top of pqcota's discovery demo.

## What it does not decide

What to change and in which order is **not decided by this tool**. It structures what is to be judged, and people finalize. The screen's
structure and texts are in the [design](developers.md) and the release notes; the inside of observation is in pqcota's
[discovery design](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/discovery/design.md).

For the full record of every step, command and decision, read [journey.ko.md](journey.ko.md).
