English · [한국어](developers.ko.md)

# Design: inventory governance

[Overview](../README.md) · [Release notes](../RELEASE_NOTES.md) · [Journey](journey.md) · **Design** · [Acceptance criteria](testcases.md) · [Demo](../demo/README.md) · [Structure diagram](../README.md#how-it-fits-together)

pqcota **observes**, and this repository **carries those observations through to judgments.**

pqcota reports only the facts it observed. It does not judge what is dangerous or what to change first.
[What that repository explicitly leaves out](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/docs/architecture.md) is
declaration (CMDB) reconciliation, confidence scoring, the review queue and finalize governance, and this document covers them.

> **§ notation**: unless stated otherwise, section numbers of the pqcota
> [regulation (v0.9.1)](https://github.com/randyinthedev-hash/pqcota/blob/v0.9.1/docs/regulation.md).

> **In which order to run the commands, and what goes in and comes out, is in the [journey](journey.md).** This document answers only
> **why it was built that way**.

---

## 0. Why the screen does this work

### Sessions come from input files: from commands and from the screen alike

Review sessions and scope sessions **are derived from input files**. If the input files exist, both the commands and the screen can
build them. Having to run a command once before the screen opens, when the input files already exist, contradicts the reason for having a
screen (v0.12.0). **Which tab comes from what is in the table in the [journey](journey.md).**

**The session file holds what people wrote**: judgments, approvals and signatures. When the input files change, the session is built
again, and the judgments written follow along by identity (`RuleID` for rules, `ID` for items).

> **But what was not seen is not covered by an approval.** When **an unseen change appears in a layer or policy, that batch conclusion
> is cleared.** A batch judgment is "a conclusion drawn from what was seen", and nobody has seen the new change. Left as it is, an
> UNDECLARED that just appeared or an `exclude` just added would pass finalizing **carrying evidence nobody approved**. When the policy or
> the queue changes, **the signature is cleared too** (the approver's name stays; that is a person, not a confirmation).

Sessions can also be built with commands (`pqcaton-scope open` · `pqcaton-decide open`). The building code lives in one shared package
(`review.FromResults` · `scope.NewSession`), so the commands and the screen see the same queue. Computing it separately would make the
UNDECLARED seen on the screen differ from what is judged.

Once finalized, what remains is the output (`asset-scope.csv`, `plan.json`) and the judgment ledger.

### Asset-scope rules are edited on the screen

The five columns of a layer CSV (`action,runtime,lib,app_key,note`), and the sixth column `node` that limits a rule to one node, are **pqcota's format as it is**. Asking people to write it by hand
means teaching the columns' meaning, glob and layer precedence in a document, and making that document costs more than making an editing
screen. **So the explanation is folded into the "How to write rules" help, and the table is edited on the screen.**

- **It edits the layer files, not the merged result.** Writing to the merged result loses whether a rule came from the organization or a
  node group, and at the next review nobody knows whom to ask.
- **`action` is a choice.** A typo cannot bend a rule.
- **A row with all three columns empty does not become a rule.** pqcota reads an empty column as `*`, so making it would give
  `exclude,*,*,*` and **empty the whole inventory.** To mean "everything", write `*`.

The layer **composition** (which files stack in which order) is organization structure, so it is set on the command line. The order of
`-layers` is the inheritance order.


---

## 1. The inventory engine: reconciliation, judgment, governance

pqcota gathers observations up to a **read-only view** and the `plan` and `decision` schemas. The engine that decides what to finalize on
top of that is here.

### 1.1 The reconciliation engine: three-state reconciliation (regulation §3.3①)
Each communication edge is classified by declared ∩ observed. The deterministic part is AUTO, and the ambiguous part is demoted to MANUAL.

| State | Definition | Grade | Meaning |
|---|---|---|---|
| **CONFIRMED** | declared ∩ observed | AUTO | Highest confidence |
| **UNDECLARED** | observed only | AUTO | **Communication the organization does not know about.** Security looks here first |
| **UNOBSERVED** | declared only | **MANUAL** | It must be told whether it exists but was not seen (something that runs now and then, such as disaster recovery or batches), is already gone, or cannot be seen in principle. The machine cannot decide |

- The key to UNOBSERVED: pqcota's **completeness map** (not observed ≠ absent) is decisive. It separates "not observed" meaning "really
  absent" from "cannot be seen in principle (a gap)". A gap means collect again; otherwise a person judges.
- Input: observed edges (network-collector TLS grades + CBOM) and declared edges (declaration-importer). evidence_strength propagates
  into confidence.
- An edge points from the side that opened the connection to the side that accepted it. An observation record is always written under
  the node that observed it, so the accepting node's record (from upstream v0.18.0, `role = SERVER`) is turned around and merged with the
  opening node's record into one edge. A record whose role the collector could not confirm has no known direction or port, so it is not
  reconciled and is shown separately.
- An observed node is linked to a declared node in this order, the same for a results folder and a merge. An observed id that equals a declared
  name or an `observed_as` is that node. Otherwise the names from every result of the node are used (FQDN, short host name, machine-id). If they
  lead to one node, it is that node. **If they lead to different nodes, none is picked and the conflict is reported**
  (`Result.NameConflicts`); write the observed id in `observed_as` of the right node.
- **Every group negotiated on an edge is kept** (`Groups`). The grade of the edge (`Posture`) is the weakest of them: classical when PQC and
  classical were both seen, unknown for PQC and unknown, classical for classical and unknown. `Mix` tells that grades were mixed. The PQC
  total counts only edges where nothing but PQC was seen.
- Counts are kept per side. The two sides count the same connections, so they are never added. In a merge the counts of the latest results
  and the accumulated counts are separate, and **the grade comes from the latest results only.** A negotiation found only in earlier results
  stays in `Earlier` with the time it was last seen.
- **Seeing only PQC does not mean the migration is complete.** A classical client that did not connect during the observation is not seen.

**Reconciliation is bound to an organization.** The engine opens for one organization (`reconcile.For`), and if even one asset or edge of
another organization is mixed into the input, it **stops without reconciling.** Neither pqcota snapshots nor the contract's `Envelope`
have an organization field, so the engine cannot find it out itself; the caller asserts the organization, and the engine catches the
moment that assertion goes wrong.

The reason this check is needed is that mixed input left as it is gives **not an error but a plausible result**. The organization is part
of identity, so identifiers do not match, the same asset splits into an UNDECLARED and UNOBSERVED pair, and it shows up in the review
queue as a newly appeared UNDECLARED. The subject id in the judgment ledger does not carry the organization: the ledger is already split per
organization, so it would be redundant, and adding it would misalign the subjects of every judgment stored before.

### 1.2 Confidence scoring (§3.5)
**As implemented**: two things decide it, the reconciliation state and `evidence_strength`.
```
confidence = base of the state × factor of the evidence
  state:    CONFIRMED 0.9 · UNDECLARED 0.6 · UNOBSERVED 0.3
  evidence: confirmed 1 · inferred-high 0.9 · inferred-low 0.6 · anything else 0.8
```
AUTO and deterministic (a derived view); it selects the auto-pass candidates. It is not evaluated for UNOBSERVED, which has no
observation, or for assets that are not managed.

**Future design**: adding observation frequency, observation period, declaration freshness and source agreement. Setting them needs
measured data (IC-C3).

### 1.3 The review queue (§3.3②): PROPOSE
The reconciliation engine structures what to judge, not the answer.

**As implemented**
- **Auto-pass candidates**: CONFIRMED with a confidence of 0.8 or more → a batch approval bundle (people approve).
- **Mandatory judgment**: UNDECLARED, every UNOBSERVED (whatever its confidence), and CONFIRMED whose management cannot be told.
- **Optional judgment**: CONFIRMED with a confidence below 0.8. It is in the queue, but finalizing does not wait for it.
- **Priority is a fixed value per state**: UNDECLARED 3, UNOBSERVED and CONFIRMED whose management cannot be told 2, low-confidence CONFIRMED 1.
- Only **cryptographic assets** enter the queue. The reconciliation of connections (edges) is in the report and the topology.

**Future design**: priority = risk × blast radius × data sensitivity (IC-Q4), telling low risk and legacy apart, and judging per edge the
connections whose change would break the other side.

### 1.4 Review-finalize state machine (§3.3③): MANUAL
```
draft ──▶ in-review ──▶ finalized
                         └ every mandatory item judged + the judge's signature (precondition)
```
- **No plan is made before finalized** (§5, a gate that must be passed). Partial finalizing per ring or domain is allowed.
- **This repository's `finalized` is not the contract's `FINALIZED`.** Here finalized means **the judgment session is closed**. The
  contract's `FINALIZED` means **execution approval is done too**, which happens only when an upstream approver signs with their key
  (`pqcota-approve`). Judging and approving execution are different steps, so this repository issues the judged plan as the contract's
  **`IN_REVIEW`** and **leaves the approval field (`approval_signatures`) and the finalize time (`finalized_at`) empty.** Both belong to
  approving execution.
- **The judge's signature is not verified.** It is a free string the reviewer writes by hand, so it means only **"who is recorded as having
  judged"**, not "who judged". The weight of that record comes from the judgment ledger being append-only. Earlier this string was put in
  the contract's approval field, which made a value that proves nothing **look like it satisfies the upstream structural gate's "an approval
  exists"**. It is no longer put there.

| | What it answers | What it rests on |
|---|---|---|
| This repository's judge signature | Who is recorded as having judged | Not verified. The ledger being append-only is the basis |
| The upstream approval signature | Who approved execution | The approver's public key registered with the controller |

- **The session id joins the plan and the ledger.** A UUID is made when a session opens and saved in the session file; reopening keeps it
  (a new session differs even with the same contents). The id of the plan going out in the contract is `pqcaton:<scope>:<session id>`,
  and judgment ledger rows carry the same value, traced back with `BySessionID`. It answers "which plan event", so it is not a content
  hash: the same contents can be approved and run twice, and their audit records must not collide then. A session without a session id
  (opened by an old build) is not finalized and is asked to be reopened; minting one here would make the plan point to a session the
  ledger does not have.
- **Review unit (§3.4, hybrid)**: per policy by default (assets of a kind grouped under one policy are seen in batches). An asset that is an
  exception gets its own conclusion. Seeing policy exceptions or high-risk connections per edge is future design.

### 1.5 Persisting judgments (§3.6)
- A judgment is "a person's conclusion", not a reconciliation state, so it stays attached across re-collection (evidence is tracked with
  `Decision.BasisHash`).
- **Invalidation trigger**: when the underlying evidence really changes, only that judgment gets a re-review flag. That is the **delta
  review** (not a full re-review).
- **Only the exclusion approvals of the asset scope expire** (`pqcaton-scope review`, 180 days by default). Judgments of assets do not expire
  by themselves. The calculation that lowers the confidence of old judgments and asks to confirm them (`decision.ExpireStale`) exists, but
  no command calls it; periodic confirmation is future design.
- This judgment history is **the human branch** of the provenance chain (§1.3).

> The schemas (`Decision`, `FinalizedPlan`, `ReconState`) have their SSOT in
> [pqcota-common's contracts](https://github.com/randyinthedev-hash/pqcota-common/tree/v0.30.0/contracts).
> This repository uses that vocabulary as it is and builds only the engine above.

---

### 1.6 Asset-scope governance

pqcota has the **mechanism**: `scope.AssetPolicy` (CSV rules, glob). Even with a node registered, the user declares **what inside it to keep
managing**. When pqcota is used alone, `pqcota-ingest -scope-assets` enforces it before ingest, and the excluded part is counted in
`Snapshot.ExcludedByScope` and reported together (excluded ≠ absent, §2.6). If noise cannot be filtered, the inventory itself becomes useless, so the observation tool
must have this itself. **pqcota alone can finish the whole process.**

What this repository adds on top is **governance and scale**:

| Axis | What this repository adds | Why only an organization needs it |
|---|---|---|
| **Review-finalize** | Puts scope changes (an exclude added, above all) through [the review-finalize state machine of §1.4 in this document](#14-review-finalize-state-machine-33-manual): propose → review → approve | The decision "we do not look at this asset" **is audited**. Alone it is your own responsibility, but an organization must leave the evidence and the approver |
| **Audit trail** | Records who excluded what, when and why, and what fell out then, in [persisting judgments of §1.5 in this document](#15-persisting-judgments-36) | After an incident one must answer "why was this not in the inventory" |
| **Policy inheritance and batches** | Layered policies organization → environment (prod/dev) → node group, applied to thousands of machines at once, finding what is off | One CSV works up to 20 machines, but at 5000 it cannot be managed |
| **Re-review of exclusions** | Names the excluded assets with the rule that dropped them, and lists the ones whose rule has no valid approval (none, stale, withdrawn or cannot be told) | An exclusion is not a permanent exemption. It only lists and puts nothing in the review queue. Whether something became dangerous while left out is not judged by the tool |

**With this repository, no policy is given to the ingest (from v0.44.0).** Every observed asset is loaded into pqcota, and the report,
the sessions and finalizing apply the one active policy of the record store **when they read**. So changing the policy needs no new load,
and an excluded asset keeps its name and evidence. Which asset is managed is still decided by pqcota's `AssetPolicy.Managed`. In return,
what pqcota issues by itself, such as `pqcota-inventory` queries and CBOMs, also shows the excluded assets.

**Boundary in short**: **defining the rules and the code that decides by them** is pqcota; **approving, auditing and operating rule changes at scale** is here. This
repository does not reimplement pqcota's `AssetPolicy`; it **generates and distributes** it. A policy governance finalized is
a CSV in pqcota's own format, and once activated the same code decides by its rules.

**Implementation status**: in [`pkg/inventory/scope`](../pkg/inventory/scope) and [`pqcaton-scope`](../inventory/cmd/pqcaton-scope),
and the asset scope section in 02 Reconciliation of the screen (a separate repository) uses the same.

Inheritance is **appending rules**. pqcota already decided that "the last matching rule decides", so putting the upper layers first and
the lower ones after gives lower-layer precedence as it is. **The judging rule lives in one place only.** If we added locks of our own,
what pqcota's code reads from the same CSV would differ from our screen. It also means a lower layer can turn an upper exclusion
back with `include`; the place that stops that is not the inheritance rule but **the review-finalize gate**. Lower policy changes go
through approval too.

**Only adding an `exclude` requires a reason.** Withdrawing an exclusion widens the inventory, so it weighs differently. And pqcota counts
the excluded part **as a number** (`ExcludedByScope`). That is enough to filter noise, but answering "why was this not in the inventory"
after an incident needs **names**. So `review` calls pqcota's `Managed` as it is and reports by name what fell out and by which rule.

**The approval of an exclusion belongs to the rule, not to the asset** (from v0.44.1), because the rule is what a person approved. So
`review` finds the rule that actually dropped the asset (the last one that matches) and looks at the last record of that rule in the
ledger. A ledger row says whether it approved adding or withdrawing: both have the same rule as their subject, and without it an approved
withdrawal reads as an approved exclusion. A withdrawal asks for no conclusion, so it is recorded without one too.

---

## 2. Organization isolation

The inventory is **a map of one organization's cryptographic assets**. Another organization's assets mixed in is an incident in itself.
Whether splitting affiliates or handling several customers together, the boundary **must be explicit in the data, not in the memory of the
person writing queries.**

### 2.1 Making isolation impossible to turn off

**The organization type is pqcota-common's `pkg/org` as it is.** The rule stays the same: **a store cannot be opened with an empty
organization.**

This repository used to have its own package of the same name, but when pqcota v0.2.0 added an organization axis to the inventory there
were **two different types of the same name**. The control plane holds both stores (judgments here, the inventory in pqcota), so every
boundary needed a conversion and left places where it was unclear which validation rule applied. pqcota's was the superset, so we moved
to it.

**But `Resolve` is not used.** pqcota's `Resolve` turns an empty value into the default organization, and in this repository an empty
organization is not a situation to accept but a bug. Only `Parse` is used.

With the types the same, the stores satisfy pqcota's `org.Scoped` as they are. When the control plane starts it can check by **reading the
organization from the handle itself**. Environment variables differ per process, so reading it from the real handle is safer. A test keeps
that property at compile time.

The store handle is bound to an organization. Every query of the handle `NewPgJudgmentStore(ctx, dsn, org)` returns already has
`WHERE org = $1`, and **there is no way to drop it.** There is nothing to remember per query, so nothing to forget.

| | |
|---|---|
| Index | `(org, subject, seq)`. org leads, so every lookup filters by organization first |
| In-memory store | **The same rules** as the Pg one. If tests took a path without isolation, they would differ from reality |
| Identifier shape | Lowercase letters, digits and hyphens. Mixing case would make `Acme` and `acme` different organizations and split the data in two without an error |

### 2.2 Row-level security: one layer the DB enforces

Adding `org` to every query rests on **the premise that we make no mistakes**. In a deployment where several organizations share one
database, everything cannot hang on that one premise; one day a query missing the condition comes in. So the judgment ledger has
Postgres RLS.

```sql
ALTER TABLE pqcota_judgments ENABLE ROW LEVEL SECURITY;
ALTER TABLE pqcota_judgments FORCE ROW LEVEL SECURITY;
CREATE POLICY pqcaton_org_isolation ON pqcota_judgments
    USING      (org = current_setting('pqcaton.org', true))
    WITH CHECK (org = current_setting('pqcaton.org', true));
```

The organization is set **as a session variable per connection**. One handle is one organization, so per session is enough, and there is
nothing to remember per query.

There are three traps, recorded here.

| Trap | How it was handled |
|---|---|
| **Without `FORCE`, the table owner is exempt** | Applications usually connect as the owner, so without that one line the policy is in place and nothing happens |
| **Superusers and `BYPASSRLS` roles skip the policy entirely** | Measured once on open and kept in `RLSActive()`. With `PQCATON_REQUIRE_RLS=1` it refuses before touching the schema and **does not open.** The store of the merge tables does the same. The same shape as pqcota's `PQCOTA_REQUIRE_SIGNATURE` |
| **Without `WITH CHECK`, only reads are blocked** | Rows written under another organization's name get in, and those rows are invisible to us. It is the hardest form to deal with, so writes are blocked too |

**The application does not connect as the table owner; that is the premise.** Then that connection normally has no DDL rights, so the
store moves on if the schema is already in place, and otherwise **says what to run as the owner and stops.** In a deployment, run the
following once with owner rights.

```sql
CREATE ROLE pqcaton_app LOGIN PASSWORD '...' NOSUPERUSER NOBYPASSRLS;
GRANT USAGE ON SCHEMA public TO pqcaton_app;
GRANT SELECT, INSERT ON pqcota_judgments TO pqcaton_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO pqcaton_app;
```

### 2.3 What is not done yet

- **Authentication and permissions**: this layer does not decide who belongs to which organization. It receives an organization the
  caller has already checked.
- **Authorization (who may approve what)**: this layer does not decide who within an organization is entitled to finalize what. It takes
  and keeps the signature but does not ask whether that person is entitled.

---

## 3. Handing the plan to pqcota

This section used to be in the README; it explains what the finalized plan carries and where execution approval happens.

**Judging per policy.** Writing one conclusion per policy in the session file's `policy_decisions` judges all items of that policy at
once. A review that looks at thousands of machines one by one never ends. An individual `conclusion` is the place for exceptions.

**Finalizing is the gate this repository must pass.** If anything is empty it does not finalize and **tells you what is left.**

```
❌ cannot finalize: mandatory items are still unjudged — every mandatory item must be judged
   · the signature is not filled in
   · no record of why this was decided: local/openssl/libssl-e2f2d68a (UNDECLARED)
```

> **Command output is in English.** Choose Korean or English for the screen. See
> [CONTRIBUTING.md, "Which language to use"](../CONTRIBUTING.md#which-language-to-use).

The `plan.json` that comes out is **in the contract format as it is.** We have no format of our own, so pqcota reads it as it is.

**The plan carries its evidence.** Each action states in `evidenceSources` which finding came from which snapshot state. The reference
holds the snapshot's **content fingerprint** (`pqcota-snapshot-content/v2` when the history stored one, `v1` for snapshots written before) and the **source node** written in the envelope, and the
source node may differ from the declared name. With `--dsn`, upstream really looks it up in the history and records it, and if it is not
found the exit status is 3. **For that, this repository must build the same snapshots as the upstream ingest.** It gathers the results per
source node and normalizes them with the same function as upstream, **without a policy** (from v0.44.0). So `pqcota-ingest` is not given
`-scope-assets` either: a history loaded through a policy does not hold those fingerprints and the trace fails. With `PQCOTA_DSN` set,
`pqcaton-decide close` of a session opened from a results folder first looks up the evidence of the items chosen for the plan and does not finalize if it is not there.

**Judging and approving execution are different steps.** What this repository issues is **a plan whose judging is done**, and in the
contract's status it is `IN_REVIEW`. The approval field (`approvalSignatures`) and the finalize time go out empty. Both belong to
approving execution, and upstream's `pqcota-approve` fills them when it signs with the approver's key and raises the plan to
`FINALIZED`. The signature the reviewer writes here records **"who is recorded as having judged"**; it is not execution approval. So one
approval step sits in between. That is not a gap left unjoined but **the boundary between the person who judges and the person who
approves execution**. Joining them would not remove the step: upstream always verifies with the key it registered, so only who holds the
private key moves.

**Approving on the 04 screen makes this screen hold that private key.** The screen reads the approval key file (`pqcaton/approval.key` in
the user configuration folder, or the file given with `-approval-key`) and signs with the same upstream function as the commands above, so
judging and approval happen on one machine by one user. An organization that must separate the person who judges from the person who
approves does not use 04 and runs the commands below on the approver's machine.

```bash
# all three below are commands of the pqcota repository.
eval "$(pqcota-keygen | grep '^PQCOTA_')"
PQCOTA_APPROVAL_KEY="$PQCOTA_SIGN_KEY" \
  pqcota-approve --approver reviewer-1 plan.json > plan.signed.json
PQCOTA_APPROVAL_KEYS="reviewer-1=$PQCOTA_VERIFY_KEY" \
  pqcota-provision --level l2 plan.signed.json > provision.yml
```

If a plan does not fill every execution field, pqcota still issues the output but **does not end in success** (exit status 3), and the
warning names what is empty. The delegation level and action kind, the target algorithm and the L3
activation hook are **chosen on our screen, and finalizing is blocked while they are empty.** Stopping it here, before the approval
signature is added, is better than passing empty values upstream to be caught there.

#### When the generator exits with status 3

**A finalized plan can still end in exit status 3.** The playbook is issued, but placing it as it is does not reach the goal. Upstream v0.30.0
reads the content of the fragment it places and reports the cases below. pqcaton does not judge the groups of an OpenSSL fragment itself.

| Case | What to do |
|---|---|
| A JCA config-only action (`REMEDIATION_KIND_CONFIG_ONLY`) at L2 or above | The setting alone turns on no hybrid group: the JDK's TLS does not read `jdk.tls.namedGroups` from `java.security`. First see what the application's TLS negotiates now, and if needed change the plan to a JDK upgrade or a proxy. `pqcaton-decide close` reports this too when finalizing, and does not refuse it |
| The `Groups` of an OpenSSL fragment you wrote differs from the target, is commented out, or is missing | Write the target group in the fragment's `Groups` |
| The fragment you wrote for a JCA provider injection (`REMEDIATION_KIND_PROVIDER_INJECT`) has no registration line, or its class is empty or a placeholder | Fix the registration line. At L3 pqcaton refuses to finalize it |

To correct a fragment or change an action, open a new session and finalize again. `--allow-incomplete` passes over everything, including evidence that
was not found, so use it only after checking each warning.

**A hybrid connection on a node does not mean the JVM on that node is hybrid.** Another program on the same node may have made it.

#### What one judgment covers

**One judgment goes to every installation under its asset key.** The asset key is `node/runtime/component`, so the same OpenSSL seen at
another path becomes two installations under one item. The judgment screen shows all paths and asks to confirm "this action applies to
every installation below" before finalizing. Different actions per installation cannot be expressed in this version.

**The plans this version issues carry evidence per action (`evidenceSources`), so `pqcota-approve` and `pqcota-provision` v0.8.0 or
earlier, which do not know that field, cannot read the plan and refuse it.** The `IN_REVIEW` status is accepted from v0.8.0; below that
only the signature is added, the plan stays `IN_REVIEW`, and the generator refuses it as "not finalized". Besides, approval verification
closed by default and exit status 3 come from v0.7.0, the controller CLI attached to releases from v0.7.2, and the hardening ruleset as a
constant from v0.7.3 (end to end through receiving external CBOM from v0.7.4).

### Registering a JCA provider at L3

L3 places the fragment and also runs the activation command and the restart. A wrong number makes an existing provider disappear, so do it in
this order.

1. **Find a free number in the settings that actually apply.** Look at both the node's own `java.security` and any settings the app adds with
   `-Djava.security.properties`. The added ones may already use a number the original file does not have.

   ```bash
   grep '^security.provider' "$JAVA_HOME/conf/security/java.security"
   ```

   ```bash
   jcmd <PID> VM.system_properties | grep java.security.properties
   ```

   Run the second command as the account of the JVM. If it prints a path, look at the `security.provider` lines of that file too. If the value starts
   with `\=` (it was given with `==`), the original file is not read and only that file applies. Pick **the one after the highest number that
   applies**. A number already in use displaces its provider, and with a number skipped the JDK stops reading at the gap. If there are added
   settings, also check that the activation command does not drop them: only one value of this property applies.

2. **Write the fragment in that item of the session file**, as `config_artifact`. If the highest number in step 1 is 12:

   ```
   security.provider.13=org.bouncycastle.jce.provider.BouncyCastleProvider
   ```

   For a BouncyCastle JAR older than 1.80, or another provider, also write the class to register in `provider_class`.
3. **Confirm it.** `pqcaton-decide close` shows the registration lines, the provider that was at that position in the observed list, and the value to
   confirm with. Compare them with all the settings from step 1; if they replace no existing provider, write that value in `jca_place_confirmed` and finalize again. A change of the
   fragment or the observed list needs a new confirmation.
4. **Approve the plan and generate the playbook.** Check that the lines from step 2 are in the playbook as written. Upstream `pqcota-provision`
   v0.30.0 reports that the fragment takes over its slot (`takes over slot 13`) even when that number is free, because it cannot see the node's
   settings. The message alone does not tell whether yours is right. Compare the numbers of the
   `security.provider` lines in the playbook with the settings from step 1 again, and go on only when none is the number of an existing provider.
5. **Observe again after the restart to check the registration.** A successful apply means the files were placed and the commands ended, not that
   the provider is registered.

The provider shown is **an estimate.** An observation reads the running order, not the numbers in the file, and an app may have added a provider in
front.

**Plans made by an earlier version are found like this.** If a line comes out, do not run the playbook made from that plan.

```bash
jq -r '.actions[] | select(.cryptoRuntime == "CRYPTO_RUNTIME_JCA" and .kind == "REMEDIATION_KIND_PROVIDER_INJECT" and .automationLevel != "DEPLOY_AUTOMATION_LEVEL_L1_STAGE_ONLY" and .automationLevel != "DEPLOY_AUTOMATION_LEVEL_L2_STAGE_INSTALL" and .providerClass == null) | .targetNodeId + " " + .id' plan.json
```

Open a new session with `pqcaton-decide open`, finalize it in the order above, approve it and generate the
playbook again.

**If it was already applied, first see whether it can be rolled back.** A rollback playbook deletes the files at the paths that plan used; it
does not restore a file that was there before. At L3 it also runs the command that undoes the activation.

1. **Check that nothing was deployed to the same paths afterwards.** Look at the records of applies, and compare the fragment
   (`/etc/pqcota/java.security.pqcota`) and the module (`/opt/pqcota/`) on the node with what was placed then. The paths are in the rollback playbook.
2. **If something was deployed later, or you cannot tell, do not run the old rollback playbook as it is.** It would delete the files in use now. Look
   at the current settings of the node and decide separately how to correct them.
3. If not, run the rollback playbook of that time. One made by an earlier version still works. **An L3 rollback may contain the restart command**
   (the `④ restart` task). If it does, do not restart the app again; restart it yourself only when it does not.
4. Observe again, then open the new session.
