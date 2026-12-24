English · [한국어](build.ko.md)

# Building from source

[Overview](../README.md) · [Environment variables](environment-variables.md) · [Contributing](../CONTRIBUTING.md)

## What you need

- **Go**: the version in [`go.mod`](../go.mod). No other runtime is needed for building and testing.
- **Docker**: only for `make check-reuse` (license headers).
- The upstream pqcota modules come through the Go module proxy at the version `go.mod` pins; no sibling checkout or `replace` is needed.

## Build and test

```bash
make
```

`make` runs the gates first and stops at the first one that fails: licenses, text in code, document style, the two languages of the
site pages, documents (pairs and links), cases (numbers and tests), format, module zip and the release-check tool. Then it builds and runs
the tests. CI runs the same command.

To build only the commands:

```bash
go build -o bin/ ./inventory/cmd/...
```

## Generated files

Generated files are kept in the repository together with their sources, so a build needs no generator. There are two generators:
`tools/genpin` writes the versions and hashes of the upstream modules pinned by `go.mod` and `go.sum` into
`pkg/inventory/collectorver/pin_gen.go`, and `tools/brandgen` makes the brand images in `docs/images`. After raising the upstream
version or changing `tools/brandgen`, regenerate and check, and commit the generated files in the same commit.

```bash
make generate
make verify-generated
```

## Other checks

| Command | What it checks |
|---|---|
| `make check-reuse` | Every file has a license and copyright (REUSE, runs in Docker) |
| `make test-pg` | The Postgres contract tests (IC-S26, IC-D5 and the others that read `PQCOTA_TEST_DSN`). Unlike `make test`, it does not skip: it fails without `PQCOTA_TEST_DSN`, when any test skips, when IC-S26 or IC-S28 did not run, or when the DSN shows in the output. CI runs it against a PostgreSQL 16 service, so it is part of the GitHub `ci` that the release gate requires |
| `make release-check VERSION=vX.Y.Z` | Everything before tagging a release, including that the candidate commit's required GitHub workflows (ci, site) all succeeded and that the official upstream release assets of the pinned version pass the checksums, the release manifest and the attestations (`upstream-assets`, with the same `pqcaton-collectors` the demo uses; needs `gh` logged in), ending with a summary, the module `h1:` hash and the release body (`release-body.md`: the English section with tag-pinned links and a link to the same version in the Korean notes on top) |
| `make release-verify VERSION=vX.Y.Z COMMIT=… H1=…` | After publishing: the tag, the module proxy, the checksum database and installing from them, and that the release body equals the English section and its Korean link opens |

The end-to-end check that brings the demo up from scratch and goes through 01 to 04 on the review screen (`make e2e-demo` up to
v0.33.0) moved with the screen to the private screen repository `pqcaton-ui`. In this repository the demo runs with the commands
([demo](../demo/README.md)).
