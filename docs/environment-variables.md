English · [한국어](environment-variables.ko.md)

# Environment variables

[Overview](../README.md) · [Operator guide (v0.33.0)](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md) · [Build](build.md)

The environment variables pqcaton reads. The links to the operator guide go to the last version with the screen in this repository
(v0.33.0), whose screen numbers differ from today's (01 Observation is that version's 03 Observation; the mapping is in the
[compatibility table](compatibility.md)). Secrets are read only from the environment (or from the file named below) and are not written to
the workspace, processing records, logs, error messages or the screen.

## Running

| Variable | Read by | Meaning |
|---|---|---|
| `PQCOTA_DSN` | `pqcaton-decide restore-history` (writes to the history: it needs an account that can load), `baseline`, `absorb`, `exclude-observation`, `remove-item`, `reprocess` (only when set), `pqcaton-decide` on the merge (`open -merged` · `new-round -merged` · `rereview` · `close` of a merged session · `delta -merged`), `pqcaton-report -merged`, `close` of a results-folder session | The connection of the pqcota history. `close` of a results-folder session checks that the evidence of the plan is in the history only when this is set. The review screen (`pqcaton-ui`) reads it too (see the screen repository). It is not passed to the observation processes the executor starts |
| `PQCOTA_ORG` | `pqcota-ingest` (upstream) | The organization pqcota ingests under. It must be the organization of the judgments, or the reconciliation in 03 does not find the ingest |
| `PQCOTA_VERIFY_KEY` | `pqcota-ingest` (upstream) | The public keys that check collector results: `<collector-id>:<public key>` entries, comma-separated, the same value as `verify.pub`, which 01 trusts. Check with `-verify-keys` first, then ingest with the same value ([operator guide section 6](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#6-a-days-procedure)). pqcaton does not read this variable; it reads the `verify.pub` file |
| `PQCOTA_AUTO_DDL` | upstream writing commands | Set it to `0` for the loading account. An account that does not own the tables fails without it, trying to run schema statements. The schema is created with `pqcota-inventory -init-schema` ([operator guide section 2](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#preparing-pqcota)) |
| `PQCATON_DSN` | `pqcaton-decide` `prepare-store`, `activate-scope`, `absorb`, `reprocess`, `exclude-observation -confirm`, `cancel-exclusion`, `remove-item`, `cancel-removal`, `restore-history` and `close` under the active policy (write; read only with `-dry-run` where the command has it), the other `pqcaton-decide` commands and `pqcaton-report` (read only) | The connection of the pqcaton record store (the merge tables `pqcaton_merge_*`). When it is set, sessions and reports from a results folder also use the active policy recorded there. With DDL rights the commands that write create the tables; without them they name the statements for the table owner to run and stop. `prepare-store` only creates the tables. Commands that open it read only do not create them |
| `PQCATON_SCOPE_ASSETS` | `pqcaton-report` | The asset-scope policy file. With `PQCATON_DSN` set it does not choose the policy: it is only checked against the active policy (`pqcaton-decide activate-scope`, from v0.44.0). Without it, the report of a results folder takes this file's policy and says so |
| `PQCATON_REQUIRE_RLS` | the pqcaton record store (every command that reads `PQCATON_DSN`, read-only ones too) and the judgment ledger on Postgres | With `1`, a connection for which row-level security is not in force (a superuser or `BYPASSRLS` role) is refused, from v0.44.1 before any table is created or changed ([design §2.2](developers.md#22-row-level-security-one-layer-the-db-enforces)). **The `prepare-store` that converts a record store of v0.41.0 or earlier needs such a role, so run that one command without this value** (see "When upgrading to v0.42.0" and "When upgrading to v0.44.0" in the [journey](journey.md)) |
| `PQCATON_RUN` | set by the observation executor (`pkg/inventory/observerun`) | The marker the executor puts on the observation processes it starts, so it ends only processes proven to be its own. Not set by hand |
| `XDG_RUNTIME_DIR` | the observation executor (`pkg/inventory/observerun`, 01 observation) | When it is a folder only this user can open, the temporary signing keys of each observation (`pqcaton-keys-<run ID>`) go under it; otherwise under the system temporary folder (`TMPDIR`) |

**A 01 observation does not pass `ANSIBLE_*` environment variables on.** Ansible gets the configuration file made for the run (`ANSIBLE_CONFIG`)
and the allowed variables only (`PATH` · `HOME` · `USER` · `LOGNAME` · `LANG` · `LANGUAGE` · `LC_*` · `TZ` · `TMPDIR` · `SSH_AUTH_SOCK`, and
`OBJC_DISABLE_INITIALIZE_FORK_SAFETY` on macOS) ([operator guide section 2](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md#the-ansible-configuration-03-uses)). The
signing keys are not passed as environment variables.

The collector signing keys of 01 are files too, not environment variables (`collector-keys/<ID>.key` · `verify.pub`; the caller of the executor
chooses where). Their content is the output of `pqcota-keygen -collector <ID>`. The collectors read `PQCOTA_SIGN_KEY`, but 01
passes that value on the standard input of the collector on the node and keeps it out of the caller's environment.

## Demo and checks

| Variable | Read by | Meaning |
|---|---|---|
| `PQCOTA_DIR` | demo scripts | The upstream `pqcota` checkout (the five repositories side by side at the version `go.mod` pins) |
| `PQCATON_BIN_DIR` | demo scripts | Prebuilt Linux binaries to use instead of building with Go |
| `PQCATON_E2E_TRACE` | `demo/scripts/extend.sh` | With `1`, runs the dedicated fixture that measures the trace chain |
| `PQCOTA_TEST_DSN` | tests | A Postgres for the tests that need one; without it those tests are skipped |
