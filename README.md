English · [한국어](README.ko.md)

<div align="center" markdown>

![PqCATON](docs/images/logo.svg)

*Compare what was declared. Decide what changes. Approve the plan.*

</div>

# pqcaton

**Overview** · [Release notes](RELEASE_NOTES.md) · [Journey](docs/journey.md) · [Design](docs/developers.md) · [Acceptance criteria](docs/testcases.md) · [Demo](demo/README.md) · [Structure diagram](#how-it-fits-together)

**The place to decide what to change in a PQC migration.** [pqcota](https://github.com/randyinthedev-hash/pqcota) observes which
cryptography your systems use; pqcaton **reconciles those observations with what your organization declared, puts what needs a decision
in a review queue, and finalizes the decisions people make** into a plan pqcota can approve and carry out. This version is used with
pqcota **v0.29.0** ([version table](docs/compatibility.md)).

> **Source-available, not open source.** It is [BUSL-1.1](LICENSE): free up to 3 production managed nodes, a contract beyond that, and
> **each release converts to Apache-2.0 four years later** ([license guide](docs/licensing.md)).

## Who this page is for

- **Operators** who run a PQC migration inside an organization and must show who decided what, when and on which evidence.
- **Security teams** who want to see communication nobody declared before anything changes.
- **Approvers and auditors** who receive the plan and need to trace every action back to an observation and a human judgment.

This repository holds the engine of reconciliation, judgment and finalization, and the commands that call it. The review screen
(`pqcaton-ui`), which walks through the steps, was part of this repository up to v0.33.0 and is distributed separately after that.
The screen and the operator guide of v0.33.0 stay at [that tag](https://github.com/sntsoftgit/pqcaton/tree/v0.33.0).
The last public release with the screen is **v0.33.0**; the last commit that added screen features to this repository is **145c1a9**
(not a release). The first release of the public core without the screen is **v0.34.0**.

## What you receive

| You receive | What it is |
|---|---|
| **A three-state inventory** | Every asset and connection as CONFIRMED (declared and observed), UNDECLARED (observed only, the organization does not know about it) or UNOBSERVED (declared only, left for a person to judge). A connection is reconciled per side, the declaration and observation of the opening side and of the accepting side each on their own, and one connection shows both results. For example, when A declares a connection as its opening side and only B observes it, A's side is UNOBSERVED, B's side is UNDECLARED, and the connection's one-line state is UNDECLARED |
| **A review queue** | What needs a human decision, with batch decisions per policy and individual review where it matters |
| **A judged plan** (`plan.json`) | In pqcota's contract format, `IN_REVIEW`, each action carrying the snapshot evidence it came from. Approving execution stays a separate step |
| **An append-only judgment ledger** | Who judged what, when and why, re-checked only where the evidence changed |
| **An approved asset scope** (`asset-scope.csv`) | "What we do not look at", approved like any other decision. Once activated, the report, the sessions and finalizing apply it when they read (from v0.44.0). It is not given to the pqcota ingest |

## The three stages

1. **Declare and observe.** The organization writes down what it believes it runs (from a CMDB or by hand). pqcota observes the nodes and
   ingests the results.
2. **Reconcile and review.** pqcaton matches observation with declaration in three states and puts what needs a decision in the review
   queue. People judge per policy or per item.
3. **Finalize and hand over.** Finalizing passes a gate only with every mandatory judgment and a signature. The plan then goes to pqcota
   for approval and generation (`pqcota-approve`, `pqcota-provision`), or through the 04 screen when you use the screen.

### How it fits together

```mermaid
flowchart LR
  decl["declaration.json"] --> rec
  subgraph pqcota
    obs["collectors"] --> ing["pqcota-ingest"]
  end
  ing -- "results/" --> rec["reconcile<br/>CONFIRMED · UNDECLARED · UNOBSERVED"]
  rec --> rq["review queue"] --> fin["finalize<br/>plan.json (IN_REVIEW)"]
  fin --> appr["pqcota-approve · 04"] --> gen["pqcota-provision · 04<br/>provision.yml · rollback.yml"]
```

The dependency goes **one way**: pqcaton uses pqcota's public modules, and pqcota does not depend on pqcaton. pqcota is complete on its
own. A longer architecture page is [docs/index.html](docs/index.html).

## Quick start

If this is your first time, go round once on the demo below, or build this repository and use the commands. The commands that read
the pqcota history (PostgreSQL) take its connection from `PQCOTA_DSN` ([Environment variables](docs/environment-variables.md)).

| Path | When | At the end |
|---|---|---|
| [Try it on the demo](#try-it-on-the-demo) | You have no pqcota yet and want to go round once first | You go once from reconciliation to apply and roll back with the commands, on three nodes and a pqcota history brought up in Docker |
| [Build this repository](#build-this-repository) | You reconcile and judge the observations of your own nodes | The four commands are built into `bin/` |

<a id="써보기"></a>

### Try it on the demo

The demo brings up three nodes imitating a payment service in Docker (upstream pqcota's demo) and runs pqcaton on top of it. The demo
makes the pqcota history too.

**What you need.** **Linux x86-64** (where the demo was checked end to end; macOS was not checked), Git, **Go** (the version in
[`go.mod`](go.mod)), **Docker** and python3.

**Getting it.** Put this repository and the five repositories of upstream pqcota **v0.29.0** side by side in one folder:

```bash
mkdir pqcaton-demo && cd pqcaton-demo
git clone --branch v0.45.0 https://github.com/sntsoftgit/pqcaton
for r in pqcota pqcota-common pqcota-inventory pqcota-discovery pqcota-provisioning; do git clone --branch v0.29.0 https://github.com/randyinthedev-hash/$r; done
cd pqcaton/demo
```

**Next.** Follow [Running it](demo/README.md#running-it) in the demo guide from that folder (`pqcaton/demo`). At the end the
reconciliation and the governance topology are made. What it does is in
[What extend.sh does](demo/README.md#what-extendsh-does).

### Build this repository

You do not need to clone and build the pqcota repositories separately. The commands below clone and build pqcaton and show its help.

```bash
git clone --branch v0.45.0 https://github.com/sntsoftgit/pqcaton
cd pqcaton
go build -o bin/ ./inventory/cmd/...
./bin/pqcaton-report -h
```

When the last line shows the help, the build is done. It ends with exit code 2 after printing the help, which is normal (a script
that uses `set -e` stops at that line). The commands are built into `bin/`, so run them as `./bin/...` (or copy
them to a folder on your `PATH`).

**Installing the public CLI.** You can also install the four commands without cloning the repository. The commands below, pinned to
the version, fetch from the Go module proxy and install into `go env GOBIN` (or `$(go env GOPATH)/bin` when it is empty).

```bash
go install github.com/sntsoftgit/pqcaton/inventory/cmd/pqcaton-report@v0.45.0
go install github.com/sntsoftgit/pqcaton/inventory/cmd/pqcaton-decide@v0.45.0
go install github.com/sntsoftgit/pqcaton/inventory/cmd/pqcaton-scope@v0.45.0
go install github.com/sntsoftgit/pqcaton/inventory/cmd/pqcaton-collectors@v0.45.0
```

**The commands you built.** The review screen `pqcaton-ui` is not in this repository from v0.34.0. The screen up to v0.33.0 is in
the [operator guide of v0.33.0](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md).

| Command | What it does |
|---|---|
| `pqcaton-decide` | The same judgment steps as commands (`open`, `close`, `delta`). Activating the asset-scope policy (`activate-scope`) and the commands of the record store are here too |
| `pqcaton-report` | The reconciliation report and the governance topology from collected results |
| `pqcaton-scope` | The asset-scope policy (layers, finalize, re-review of exclusions) as commands |
| `pqcaton-collectors` | Fetching and checking the official upstream collectors |

Running the commands once is in [Running it once with commands](docs/journey.md#running-it-once-with-commands).
To change the code, use `make`: it runs the repository's gates and then builds and tests ([Build](docs/build.md)).

**Where the upstream modules go.** `go build` also downloads the three upstream pqcota modules listed in [`go.mod`](go.mod). They are
stored in the Go module cache, not in the cloned folder. The default location is `~/go/pkg/mod`, and `go env GOMODCACHE` shows where
it is. The cache is shared by every Go project on the machine and its files are read-only, so clear it with `go clean -modcache`
rather than `rm`. That removes the cache for all projects, and the next build downloads the modules again.

## Where to go next

| To | Read |
|---|---|
| Install and run the review screen (up to v0.33.0) | [Operator guide of v0.33.0](https://github.com/sntsoftgit/pqcaton/blob/v0.33.0/docs/operator-guide.md) |
| Follow the whole procedure with every command | [Journey](docs/journey.md) |
| See why it is built this way | [Design](docs/developers.md) · [Acceptance criteria](docs/testcases.md) |
| Try it on the pqcota demo | [Demo](demo/README.md) |
| Pick the pqcota version | [Version table](docs/compatibility.md) |
| Build from source, look up an environment variable | [Build](docs/build.md) · [Environment variables](docs/environment-variables.md) |
| See what leaves when hosted | [`saas/runner`](saas/runner/README.md) |
| Send a fix · report a vulnerability | [CONTRIBUTING](CONTRIBUTING.md) · [CLA](CLA.md) · [SECURITY](SECURITY.md) |

## Matching versions

This repository is built with pqcota **v0.29.0** (`pqcota-common`, `pqcota-inventory` and `pqcota-discovery` at the
same tag, pinned in `go.mod`). This version was checked end to end (running the demo through) with upstream v0.29.0. pqcaton normalizes observations with
the ruleset built into it (`pqcota-enrich/v5`) and carries those snapshot fingerprints as the evidence of plans, so upstream's
`pqcota-ingest` and `pqcota-provision` must use the same ruleset. The same ruleset alone does not make other versions work
together. To use another upstream version, pick the pqcaton version from the [version table](docs/compatibility.md), which gives for
each pqcaton version the upstream version it pins, the conditions for using them together, and whether it was checked end to end.

## What pqcaton does not do

| It does not | Instead |
|---|---|
| Collect | pqcota's collectors observe; the screen, when used, only runs them with your Ansible |
| Apply changes | The screen, when used, generates playbooks with pqcota's generator and applies them to the target nodes after a person has seen the test result and confirmed. For L3 actions it also runs the activation and restart commands written in the plan. A rollback is run after its own confirmation; a failed apply is not rolled back by itself |
| Judge for you | It structures what is to be judged; **people finalize** |
| Decide UNOBSERVED | Whether something exists but was not seen, or is gone, only people know |

## License

Copyright 2026 SNT Soft Co., Ltd. The copyright holders are listed in [AUTHORS](AUTHORS).

[**BUSL-1.1**](LICENSE) · **each release converts to Apache-2.0 four years after its publication.** The conversion date of each version
is in the [release notes](RELEASE_NOTES.md), for the versions before the English edition began in the Korean edition
[RELEASE_NOTES.ko.md](RELEASE_NOTES.ko.md) (v0.1.0 to v0.5.0: 2030-08-11).

- Evaluation, development and testing are free without a size limit
- Production is free up to 3 managed nodes (a copy already published under the 5-node terms keeps them, [the change](docs/licensing.md#versions-that-moved-from-5-nodes-to-3))
- Beyond that, a contract: **kty@sntsoft.co.kr**

Details are in the [license guide](docs/licensing.md). The base project pqcota is Apache-2.0, and the attribution notice is in
[NOTICE](NOTICE). Documents are in English by default with Korean pairs (`*.ko.md`); for the CLA, the Korean original
([CLA.ko.md](CLA.ko.md)) governs.

---

SNT Soft Co., Ltd.
