English · [한국어](compatibility.ko.md)

# The pqcota version to use with pqcaton

<!-- SPDX-FileCopyrightText: 2026 SNT Soft Co., Ltd. -->
<!-- SPDX-License-Identifier: BUSL-1.1 -->

[Overview](../README.md) · [Release notes](../RELEASE_NOTES.md) · [Operator guide (v0.33.0)](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md)

For each pqcaton version, the version of upstream [pqcota](https://github.com/randyinthedev-hash/pqcota) to use with it. **The latest
upstream release is not automatically the right one.** pqcaton normalizes observation results with the ruleset of the upstream library
built into it, and carries the resulting snapshot fingerprints as the evidence of a plan. So upstream ingest (`pqcota-ingest`),
approval (`pqcota-approve`) and generation (`pqcota-provision`) must use the same ruleset, or the evidence of a plan is not found in the
upstream history.

## Version table

The newest version is on top. When the top row is `main (unreleased)`, it is the combination of the next version not yet released (the development tree's `go.mod`), and installation and the demo follow the first version row below it. That row becomes a version number at release. "Pinned" is the upstream version that version's `go.mod` requires. "Ruleset" is the normalization ruleset
of that upstream version (`normalize.RulesetVersion`); **when it differs, the same collection results give different asset IDs and
snapshot fingerprints**, so versions with different rulesets cannot be mixed. "End-to-end" is the upstream version the demo was run with
from start to finish (observe → reconcile → judge → approve → generate → apply → roll back). The sources are that version's section of
the [release notes](../RELEASE_NOTES.md) (v0.27.1 and earlier: the Korean edition [RELEASE_NOTES.ko.md](../RELEASE_NOTES.ko.md)) and the ruleset constant read from that upstream version's source.

**Each row uses the screen numbers of that version.** After v0.33.0 the screens (now in the screen repository pqcaton-ui) went
from six to four. The mapping:

| Screens up to v0.33.0 | Screens after it |
|---|---|
| 01 Declaration | 01 Observation → target nodes and expected state |
| 02 Scope | 02 Reconciliation → asset scope → edit rules |
| 03 Observation | 01 Observation |
| 04 Reconciliation | 02 Reconciliation |
| 05 Judgment | 03 Judgment |
| 06 Approval · generation | 04 Provisioning |

| pqcaton | Pinned pqcota | Ruleset | End-to-end | Conditions |
|---|---|---|---|---|
| v0.40.0 | v0.28.0 | `pqcota-enrich/v4` | not run | The ruleset, contract and fingerprint rules are the same as v0.39.0. Upstream v0.28.0 adds a way to restore the history from kept observations and builds the key of a return observation from the previous observation's key, so upgrade every upstream `pqcota-ingest` together and do not mix it with v0.27.0. After upgrading, run upstream `-init-schema` once whatever `PQCOTA_AUTO_DDL` is (two restore tables), and grant the upstream query and writing accounts the two new tables only (not `ON ALL TABLES IN SCHEMA`). pqcaton keeps the originals in the record store when it absorbs: with the absorbing commands, screens and scheduled jobs stopped, upgrade upstream, run **v0.40.0's** `pqcaton-decide prepare-store` with the table owner's connection (four new tables), then resume each after it is upgraded to a version that uses the v0.40.0 core. Where pruning has removed absorbed observations from the history, the upgrade alone changes the merge version and open sessions can go to rereview. Restore a lost history with `pqcaton-decide restore-history`. Do not upgrade to the upstream v0.29.0 controller programs and JVM collector until the next core version: v0.40.0 cannot read the snapshots with new fields they store, so absorbing, excluding and restoring are expected to stop ([release notes](../RELEASE_NOTES.md)) |
| v0.39.0 | v0.27.0 | `pqcota-enrich/v4` | not run | The ruleset, contract and fingerprint rules are the same as v0.38.0. v0.38.0 cannot absorb results loaded under the new identity, so before upgrading the first ingest stop the absorbing commands, screens and scheduled jobs of pqcaton, and resume each only after it is upgraded to a version that uses the v0.39.0 core (if not stopped, an absorption can fail partway, and the absorptions finished before it stay recorded). Upgrade every upstream `pqcota-ingest` first (with `PQCOTA_AUTO_DDL=0`, run upstream `-init-schema` first) and the collectors after it. Deploy a policy with a `node` column only after everything that reads the policy file is upgraded ([release notes](../RELEASE_NOTES.md)) |
| v0.38.0 | v0.21.0 | `pqcota-enrich/v4` | v0.21.0 | The upstream version, ruleset, contract, fingerprint rules and record store tables are the same as v0.37.0, so the workspace, sessions, plans and records are used as they are. If the pqcota history was replaced, the commands that use the merge stop; follow [the steps to restart](journey.md#restarting-an-organization-whose-history-was-replaced) |
| v0.37.0 | v0.21.0 | `pqcota-enrich/v4` | v0.21.0 | The upstream version, ruleset, contract and fingerprint rules are the same as v0.36.0, so the workspace, sessions, plans and history are used as they are. An installation that uses the merge creates one new table in the record store with `pqcaton-decide prepare-store` before upgrading (not with `absorb`). Do not use commands or screens of v0.36.0 and earlier on the same record store ([release notes](../RELEASE_NOTES.md)) |
| v0.36.0 | v0.21.0 | `pqcota-enrich/v4` | v0.21.0 | The upstream version, ruleset, contract, fingerprint rules and record store are the same as v0.35.0, so the workspace, sessions, plans and records are used as they are. `pqcaton-decide absorb -results` also links run sources. |
| v0.35.0 | v0.21.0 | `pqcota-enrich/v4` | v0.21.0 | The ruleset, contract and fingerprint rules are the same as v0.34.0, so the workspace, sessions and plans are used as they are. Upstream v0.21.0 adds four tables and four columns of the observation table to the database, so run upstream `-init-schema` first; an installation without default privileges then grants the reading and ingesting accounts rights only on the four tables and one sequence upstream created (not on the whole schema). pqcaton also adds the column `basis_rule` to the judgment ledger table (`pqcota_judgments`). Opened with the role that created the table, it is added by itself; if you use a connection without DDL rights, the table owner adds the column before upgrading ([release notes](../RELEASE_NOTES.md)). The demo takes the five upstream repositories at v0.21.0 |
| v0.34.0 | v0.20.0 | `pqcota-enrich/v4` | v0.20.0 | The upstream version, ruleset, state format, sessions and plan format are the same as v0.33.0, so the workspace and the history are used as they are. From this version the review screen is not in this repository and is distributed separately (the screen repository's version table). The public core no longer requires `pqcota-provisioning`. The demo keeps the five upstream repositories together at v0.20.0 |
| v0.33.0 | v0.20.0 | `pqcota-enrich/v4` | v0.20.0 | The conditions are those of v0.32.0. "App connections from the history", opened from 04, reads the history and the registered endpoints of the judgment organization with the read privileges of the screen's account, so nothing more is granted. To see peers as node names, register the endpoints for the judgment organization with upstream `pqcota-hosts` (operator guide, section 6) |
| v0.32.0 | v0.20.0 | `pqcota-enrich/v4` | v0.20.0 | Keep the five upstream repositories together at v0.20.0. The ruleset, the contract and the database tables and columns are the same as v0.16.0, so the pqcota history and the sessions and plans that v0.31.x built are used as they are (no ruleset change round is needed). Upgrade the upstream tools that load into, prune or record in the same history to v0.20.0 as well. Replace the collectors on the nodes and `collector.jar` with the v0.20.0 release assets. From v0.18.0 `pqcota-netcap` also records accepted connections, and 04 reconciles the two records of one connection as one edge. The signing keys of 03 and `PQCOTA_VERIFY_KEY` are in the collector-bound form as in v0.31.0; the screen does not handle the per-node key file (`PQCOTA_VERIFY_KEY_FILE`). The v0.20.0 release assets are "verified" in 03 |
| v0.31.0 ~ v0.31.1 | v0.16.0 | `pqcota-enrich/v4` | v0.16.0 | Keep the five upstream repositories together at v0.16.0. The ruleset, the contract and the database tables and columns are the same as v0.14.0, so the pqcota history and the sessions and plans that v0.30.0 built are used as they are (no ruleset change round is needed). Upgrade the upstream tools that load into, prune or record in the same history to v0.16.0 as well. From v0.16.0 the query commands create no tables, so the role that owns the tables runs `pqcota-inventory -init-schema` once. 03 needs a signing key for each collector ID, and the results of 03 are checked and ingested with a `PQCOTA_VERIFY_KEY` in the same ID-bound form. Replace the collectors on the nodes and `collector.jar` with the v0.16.0 release assets. The v0.16.0 release assets are "verified" in 03 |
| v0.30.0 | v0.14.0 | `pqcota-enrich/v4` | v0.14.0 | Keep the five upstream repositories together at v0.14.0. The ruleset, the contract and the database tables are the same as v0.13.0, so the pqcota history and the sessions and plans that v0.29.x built are used as they are (no ruleset change round is needed). Upgrade the upstream tools that load into and prune the same history together to the same version (from v0.13.1 they take a per-node lock together). Replace the three collectors on the nodes and `collector.jar` with the v0.14.0 release assets as well. The v0.14.0 release assets are "verified" on 03 |
| v0.29.0 ~ v0.29.1 | v0.13.0 | `pqcota-enrich/v4` | v0.13.0 | Keep the five upstream repositories together at v0.13.0 (there is no need to pass through v0.12.0). The ruleset is `pqcota-enrich/v4` and is part of the snapshot fingerprint, so with an upstream history that v0.11.0 or earlier built under v3 neither the activation and baseline reconciliation nor the evidence of plans passes. Re-ingest the results with v0.13.0. Move the sessions and plans of v0.28.0 on through a ruleset change round (operator guide, section 9). Replace the three collectors on the nodes and `collector.jar` with v0.13.0 too. The normalization code is the same as v0.12.0, but it was not measured with v0.12.0 |
| v0.28.0 | v0.11.0 | `pqcota-enrich/v3` | v0.11.0 | Keep the five upstream repositories at v0.11.0. The screen does not start without `PQCOTA_DSN` (or `pqcota.env`), and activating a policy or adopting a baseline goes through the pqcota history reconciliation. The pqcota history's organization must be the organization of the judgments, so ingest under that organization too (`PQCOTA_ORG`). Going back to an earlier policy is blocked ([pqcota-inventory#1](https://github.com/randyinthedev-hash/pqcota-inventory/issues/1)) |
| v0.27.1 | v0.11.0 | `pqcota-enrich/v3` | v0.11.0 | Keep the five upstream repositories at v0.11.0. The ruleset and snapshot fingerprints are the same as v0.10.7, so evidence is found in that history too. Upgrade `pqcota-records`, which reads records, before v0.11.0 writes new records. 06 does not sign or generate plans that carry source evidence or a guide, so handle those with `pqcota-approve` and `pqcota-provision`. The collectors in the release assets are "cannot be verified" too, so start with `-allow-unverified-collectors` |
| v0.27.0 | v0.10.7 | `pqcota-enrich/v3` | v0.10.7 | Keep the five upstream repositories at v0.10.7. 03 checks the collectors' version; the current upstream builds use sibling-folder replaces for their dependencies and are "cannot be verified", so start with `-allow-unverified-collectors` (version information requested upstream: [pqcota-discovery#1](https://github.com/randyinthedev-hash/pqcota-discovery/issues/1)) |
| v0.26.2 ~ v0.26.3 | v0.10.7 | `pqcota-enrich/v3` | v0.10.7 | v0.26.2 cannot be taken with `go install`, so use v0.26.3 (the code behaves the same). Keep the five upstream repositories at v0.10.7. The ruleset and snapshot fingerprints are the same as v0.10.6, so evidence is found in a history v0.10.6 built, but keep `pqcota-approve` and `pqcota-provision` at v0.10.7. A v0.10.6 approval signature could pass for another plan when the plan's strings contained a NUL character (upstream v0.10.7's security fix). Replace `pqcota-jvmscan` on the nodes with v0.10.7 too |
| v0.25.0 ~ v0.26.1 | v0.10.6 | `pqcota-enrich/v3` | v0.10.6 | Keep the five upstream repositories at v0.10.6. The ruleset is `pqcota-enrich/v3`, so mixing with an upstream history of v0.10.5 or earlier loses the evidence of plans (confirmed with the v0.10.5 demo). Carry v0.24.x sessions and plans over with a ruleset round (operator guide section 9) |
| v0.21.0 ~ v0.24.1 | v0.10.4 | `pqcota-enrich/v2` | v0.10.4(v0.21.0) | Keep the five upstream repositories at the same tag, v0.10.4 or v0.10.5. v0.10.5 was confirmed to have the same ruleset and snapshot fingerprints as v0.10.4, without an end-to-end run. **It cannot be used with v0.10.6** (the ruleset differs). `pqcota-provisioning` is required from v0.24.0 |
| v0.19.0 ~ v0.20.0 | v0.10.0 | `pqcota-enrich/v2` | v0.10.0 | The first version where upstream split into five repositories. Keep the five at the same tag, v0.10.0. Compatibility with later versions was not measured |
| v0.18.0 | v0.9.0 | `pqcota-enrich/v2` | v0.9.0 | The minimum is v0.9.0 too. Plans carry evidence per action (`evidence_sources`), so `pqcota-approve` and `pqcota-provision` v0.8.0 or earlier, which do not know that field, refuse the plan |
| v0.17.0 | v0.8.0 | `pqcota-enrich/v1` | not recorded | Plans are issued as `IN_REVIEW`, so `pqcota-approve` v0.8.0 or later is needed. Below that only the signature is added, the status does not change, and the generator refuses |
| v0.16.0 | v0.7.6 | `pqcota-enrich/v1` | not recorded | not recorded |
| v0.15.0 | v0.6.3 | no constant | not recorded | Windows CNG observations (upstream v0.6.0 and later) come in as assets |
| v0.1.0 ~ v0.14.0 | v0.5.0 | no constant | not recorded | not recorded |

Until v0.19.0 upstream was a single repository (`pqcota`). From v0.19.0 upstream split into several repositories, and pqcaton pins
`pqcota-common`, `pqcota-inventory` and `pqcota-discovery` at the same tag. The `pqcota-provisioning` module dependency ran from
v0.24.0 to v0.33.0; since the screen moved to its own repository, the screen repository carries it. The demo takes the five repositories, including `pqcota`, side by side at the same tag. "no constant" means that upstream version
had no ruleset constant yet (upstream has one from v0.7.3), and "not recorded" means that version's notes did not state the upstream
version of the end-to-end run or the conditions.

## When releasing

For a new version, add a row at the top of this table, or widen the pqcaton range of the top row if the upstream version stays the same.
The release notes of that version, in both languages, put the pqcota version used with it (`pqcota: vX` in English, `함께 쓰는 pqcota: vX`
in Korean) and a link to this table in the first item of "What changes for the receiving side" (`받는 쪽이 달라지는 것`), from the versions
after v0.25.0. A test checks that the top row's pqcaton
version is the version on top of the release notes, that the pinned pqcota version equals the version of every pqcota module in `go.mod`
(the modules must share one version), that the README (intro, prerequisites, matching versions) and the demo guide name that version,
and that the notes sections after v0.25.0 name the version used with it in the first item (IC-RC2).

When the upstream version goes up before a release, put a `main (unreleased)` row on top with the `go.mod` version. The README and the
demo guide keep the combination of the latest release, so users of the released version do not follow a combination not yet verified.
At release, turn that row into the version row and move the README and the demo guide up. Releasing with the unreleased row left is
refused by the release gate (IC-RC4).
