English · [한국어](README.ko.md)

# Demo: governance on top of pqcota

[Overview](../README.md) · [Release notes](../RELEASE_NOTES.md) · [Journey](../docs/journey.md) · [Design](../docs/developers.md) · [Acceptance criteria](../docs/testcases.md) · **Demo** · [Structure diagram](../README.md#how-it-fits-together)

📊 **The expected results before you run it** are in [`expected-output/`](expected-output/): a sample of the extension report and the
governance topology, with an explanation of what may differ.

## The environment this demo builds

Written for someone seeing the pqcota demo for the first time. **Three nodes imitating a payment service** come up in Docker, and
observation happens on them.

| Node | What runs | Why it is set up that way |
|---|---|---|
| `web-gw` | Recent OpenSSL 3 · client | The side that sends traffic. The client decides the SSH grade |
| `pay-app` | JVM (JCA providers registered at run time) | **Not visible to a static scan**; caught only by attaching |
| `pay-db` | Legacy OpenSSL 1.1.1 · server · two applications share one libssl | How far quantum vulnerability spreads (blast radius) |

The network is split in two: `corp` (where web, application and DB meet) and `db` (an isolated tier). So some communication is
observed and some is invisible in principle. **That difference separates "absent" from "not seen."**

The environment itself is defined by one file, pqcota's `demo/topology/topology.yaml`. Changing it changes the nodes and the network,
and **the declaration is made from it, so there is nothing to change on our side** (below).

## What it adds

This demo is **an extension, not a separate stack**. It starts [pqcota's discovery demo](https://github.com/randyinthedev-hash/pqcota/tree/v0.30.0/demo)
as it is, and on top of it adds this repository's features: **three-state reconciliation against the declaration
(CONFIRMED/UNDECLARED/UNOBSERVED) + the review queue + the governance topology**.

```
Observation grades (pqcota)      →   + reconciliation against the declaration (pqcaton)
🟢 web-gw→pay-app MLKEM                🟢 web-gw→pay-app  TLS  CONFIRMED
🔴 web-gw→pay-db  classical            🔴 web-gw→pay-db   TLS  CONFIRMED
🟢 web-gw→pay-app SSH sntrup761        🟢 web-gw→pay-app  SSH  UNDECLARED ← undeclared communication!
🔴 web-gw→pay-db  SSH curve25519       🔴 web-gw→pay-db   SSH  UNDECLARED
                                       ⚪ pay-app→web-gw  TLS  UNOBSERVED (declared but not observed ≠ absent)
```

## Running it

When this section is done, the declaration has been reconciled with the upstream demo's observations into the three-state inventory and
the governance topology (`demo/topology-governance.svg`), and judging, approval, generation, apply and roll back have run once with
the commands ([What extend.sh does](#what-extendsh-does)).

**Where to run it.** Put this repository and the five upstream pqcota repositories side by side in one folder, and run the
commands below from `pqcaton/demo` ([Quick start](../README.md#try-it-on-the-demo) shows how to get them). You need Docker, Go and
python3 ([Requirements](#requirements)). The demo was checked end to end on Linux x86-64; macOS was not checked.

```bash
# 1) start the OSS discovery demo first (environment + collection)
../../pqcota/demo/scripts/up.sh
../../pqcota/demo/scripts/demo.sh

# 2) extend it with pqcaton's reconciliation and topology
./scripts/extend.sh          # output: demo/topology-governance.svg

# 3) clean up (the core demo owns the environment)
../../pqcota/demo/scripts/down.sh
```

- **The first run takes a while**: `up.sh` builds the node images. When `extend.sh` ends with "Done", the demo is ready.
### Seeing it on the screen

Going through 01 to 04 of the same demo on the review screen (`pqcaton-ui`), and its end-to-end check, moved with the screen to the
screen repository. The screen was part of this repository up to v0.33.0; the steps of that version are in
[this document at the v0.33.0 tag](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/demo/README.md#going-through-the-screens).

### What extend.sh does

`extend.sh` creates no new container. It injects this repository's `pqcaton-report` into the running `pqcota-ctl`, reconciles the
**declaration (declaration.json)** against the `/work/results` core already collected to make the three-state inventory and the
governance topology, **judges the result to make a plan, and then really runs upstream approval → generation → apply → roll back.**

**It does not stop at reconciliation.** Observe → reconcile → judge → approve → generate → apply → roll back runs as one loop. If
anything between them were broken, the demo should show it. It did, twice. Before v0.9.0 the demo stopped at reconciliation and nobody
noticed, and in v0.16.0 an item without a chosen action kind came to block finalizing, the demo chose none, and the release went out
broken at `close`. Only by running that broken demo again did it turn out that this repository was not reading the JVM collector's result
files (`*.jsonl`).

**The person who judges and the person who approves execution are different.** The `/work/plan.json` that `pqcaton-decide close` issues is
`IN_REVIEW` with an empty approval field. The demo shows a governance approver (`governance-1`) creating and registering their own key
and raising it to `FINALIZED` with `pqcota-approve`. The judge's mark ("demo judge") stays in the judgment ledger, and upstream verifies
the execution approval signature with the registered key. The plan id carries the session id, so the session's judgments can be traced
back in `/work/judgments.jsonl`.

**The JVM of `pay-app` is observed and judged, but not planned.** A JCA setting alone turns on no hybrid group, and this observation does not show
which action the JVM needs. The X25519MLKEM768 of `web-gw→pay-app` was negotiated not by the JVM but by the upstream demo's Go program (`pqc-echo`)
on the same node. The script leaves this reason in the conclusion field of the session. **Not being in the plan does not mean the migration is done.** The evidence
check, placement and rollback are shown with the OpenSSL action of `pay-db`, and the script checks that the config fragment was placed and is gone after the rollback.

**The demo fails if the plan has no action.** With the policy the demo adopts, it also checks that the OpenSSL action of `pay-db` is there. Only when
you activated another policy and nothing managed is left does it say so and end normally. `PQCATON_E2E_TRACE=1` needs an action under any policy.

On a host without Go, give prebuilt `pqcaton-report` and `pqcaton-decide` with `PQCATON_BIN_DIR=<dir>`.

There is **a dedicated fixture that measures the trace chain**. Giving `PQCATON_E2E_TRACE=1` removes all assets from the declaration, so
every observation the policy keeps managed becomes UNDECLARED. Only then does the chain go around once **with a plan this repository
made**: approval → generation → record → the real snapshot id. **It is for verification, not the demo story.** Instead of inventing
assets it only empties the declaration, a state that really occurs in an organization that has not written its declaration yet. The
default run keeps the realistic declaration and shows that no action is made for assets the policy excluded from management.

### The asset-scope policy and the record store

The policy is applied **when reading**, not when loading (from v0.44.0). `extend.sh` makes the pqcaton record store (database `pqcaton`)
in the same Postgres and records the policy file the upstream demo used as the active policy, once. The report, the session and
finalizing after that are given no policy file.

| Role | What it does in the demo |
|---|---|
| `pqcaton_owner` | Owns the database and makes the tables with `pqcaton-decide prepare-store` |
| `pqcaton_app` | Runs `activate-scope`, `pqcaton-report`, `open` and `close`. It may only read and add to the merge tables |

### The three roles of the history

**The history is split into three roles.** The upstream demo loads as the administrator account (`postgres`), so that account owns the
tables. At its very start (0/8), `extend.sh` treats this history as an existing install and follows "Moving an existing history to
three roles" in section 9 of the operator guide as written.

| Role | What it does in the demo |
|---|---|
| `pqcota_schema` | Owns the tables and runs `pqcota-inventory -init-schema` · `pqcota-records -init-schema` |
| `pqcota_ingest` | Loads into the judgment organization and writes the generation records of `extend.sh` (`pqcota-provision --dsn`), with `PQCOTA_AUTO_DDL=0` |
| `pqcaton_ui` | `pqcaton-decide close` reads the history with this role to check the evidence of the plan (the screen, when used, reads with it too). It may only read the tables |

`extend.sh` checks that every table belongs to `pqcota_schema`, that `pqcota_ingest` cannot create tables and that `pqcaton_ui` cannot
write any table. It also checks that `pqcota_ingest` is refused when it loads without `PQCOTA_AUTO_DDL=0`. The passwords are made anew
on every run and kept only in `~/.pgpass` (0600) of `pqcota-ctl`, so the connection strings carry no secret.

**The judgment organization gets its own load, without a policy.** To show asset scope, the upstream demo's `demo.sh` loads into the
default organization through a policy. The evidence of a plan points to a snapshot loaded without a policy, so `extend.sh` loads the same
results into the judgment organization (`demo-corp`) without `-scope-assets`. Both the evidence check at finalizing and generation
(`pqcota-provision`) use the history of the judgment organization.

## Requirements
- **A pqcota repository checkout**: the declaration is made from its `topology.yaml`. Put it in a sibling directory (`../pqcota`) or
  give it with `PQCOTA_DIR=/path`.
- **Take pqcota at v0.30.0.** The upstream demo takes the five repositories side by side and bundles them in one image, so take all five
  at the same tag next to this repository. With another version upstream builds its history with a different ruleset, and the evidence
  of the plans this repository makes may not be found in the upstream history. The version to use with each pqcaton version is in the
  [version table](../docs/compatibility.md).

  ```bash
  for r in pqcota pqcota-common pqcota-inventory pqcota-discovery pqcota-provisioning; do git clone --branch v0.30.0 https://github.com/randyinthedev-hash/$r; done
  ```
- The pqcota discovery demo running (step 1 above).
- **Docker** on this machine: the upstream demo runs the nodes, the control container and the database in Docker.
- The build machine needs only **Go** and **python3**. From pqcota v0.5.0 the module paths equal the repository addresses, so
  `go build` fetches the contracts itself. No sibling checkout or `replace` is needed.
- **Graphviz (`dot`) is not needed on this machine.** The topology SVG is drawn inside the `pqcota-ctl` container. Without it only the
  DOT source is retrieved and everything else works ([Try it on the demo](../README.md#try-it-on-the-demo)).

## Trying changes

| What to change | Where to change it |
|---|---|
| **Environment**: nodes, network, versions, providers | pqcota's `demo/topology/topology.yaml`. After changing it, start again from `up.sh` |
| **Declaration rules**: what to declare and what to leave out | `ASSETS` and `DECLARED_PROTOS` in [`scripts/declare.py`](scripts/declare.py) |

For example, adding `ssh` to `DECLARED_PROTOS` makes UNDECLARED disappear and everything CONFIRMED. That is what **an organization with
a perfect declaration** looks like.
