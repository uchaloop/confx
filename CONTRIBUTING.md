# Contributing

Keep changes focused on the thin Fx adapter. Configuration loading rules and
ENV schema contracts belong in confmaker. Update examples and GoDoc when public
behavior changes, and describe the change and its verification in the pull request.

## Source map

The root package groups related responsibilities in these source files:

| File | Responsibility |
| --- | --- |
| [doc.go](doc.go) | Package overview, usage and public contracts. |
| [confx.go](confx.go) | Loader modules, registrations, external handles and typed Fx injection. |
| [composition.go](composition.go) | MakeModule, Runtime, option metadata and composition checks. |
| [manifest.go](manifest.go) | Offline manifests and optional CLI handling. |
| [shutdown.go](shutdown.go) | Optional Fx shutdown rules for observable dependencies. |

Start with `doc.go`, then read `confx.go` for direct Fx integration.
Continue with `composition.go` and `manifest.go` for declarative applications and
configuration descriptions.

Tests follow the same responsibilities:

- `confx_test.go` and `handle_test.go` cover registration and external loader ownership.
- `prefix_test.go` checks instance prefixes and shared ENV fields for named
  registrations through both providers and external handles.
- `env_test.go` covers load diagnostics and reuse of modules across Fx applications.
- `composition_test.go` covers option inspection, Fx scopes and concurrent reuse.
- `manifest_test.go` covers manifests and default evaluation.
- `describe_test.go` checks CLI outcomes and output errors.
- `adapter_integration_test.go` checks public module declarations and verifies
  named adapters, including rejection of invalid names.
- `example_test.go` contains runnable public examples.

Keep internal tests in `package confx` and public API tests in `package confx_test`.
See [Secret integration tests](#secret-integration-tests) for coverage with real secret types.

## Branches and commits

Use focused branches such as `feat/shared-fields`, `fix/registration`, `docs/examples` or `ci/library-checks`. Start commit subjects with the full source branch name, a colon and a short English description.

Prepare a regular release in `chore/prepare-vX.Y.Z` through a PR into `main`. Sign the tag on the verified commit after merge and successful push CI. Reserve `release/X.Y.Z` for fixes to older lines. Create it from the previous published tag on that line and merge a fix PR into it. Version confx independently of confmaker.

## Verification

A local workspace may supply unpublished dependencies during development. Keep local paths out of version control. From the repository root, check published dependencies with the Staticcheck version pinned in [CI](.github/workflows/ci.yml).

```sh
export GOWORK=off
go mod tidy -diff
go build ./...
go vet ./...
staticcheck ./...
go test -count=1 -race -cover -timeout=3m ./...
```

The root test command includes examples and secret integration tests. CI also checks minimum Go version changes and toolchain directives against the base revision.

## Changelog

- Add user-visible changes under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md). Write in English and start entries with past-tense verbs.
- Use Added, Changed, Deprecated, Removed, Fixed and Security in that order. Omit empty categories.
- Mark incompatible changes with **Breaking** and explain how to migrate.
- In the release PR, move entries to a dated `## [X.Y.Z] - YYYY-MM-DD` section before tagging. Keep the newest releases first.
- Keep the Unreleased comparison first in the footer, from the highest release tag to HEAD. List versions below it in descending SemVer order. Compare each tag with its predecessor and link the first release to its release page.

## Secret integration tests

The [integration tests](integration/secret/secret_test.go) exercise `secret.Secret` through
providers and external handles. They cover diagnostic reports, manifest redaction
and CLI output in ENV, Markdown and JSON. The root `go test -race ./...` command
includes these tests.

Run the [adapter startup benchmark](integration/secret/bench_test.go) from the root:

```sh
go test ./integration/secret -run '^$' -bench BenchmarkModuleStart
```

## Code style

Use `Make…` / `make…` for other constructors, blank lines between logical steps and
explicit multiline error checks. Use anonymous structs for one-use shapes;
keep named types when reused or when they have methods. Format Go examples too.

## Process entry point

Use fx.New with Module and explicit registrations. Call HandleDescribe before
constructing Fx when the binary supports configuration descriptions. The caller
owns CLI output, errors and process exit decisions.

## Composition contracts

Keep the original Fx module tree intact when adding composition features. Tests
must cover private visibility, decorators, concurrent option reuse and strict
manifest preflight. Never inspect Fx internal option types or call Option.String
to discover declarations. Runtime is an explicit caller assertion, not a scanner.
