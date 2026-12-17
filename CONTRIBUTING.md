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
| [composition.go](composition.go) | Declare, DeclareModule and offline manifests. |
| [shutdown.go](shutdown.go) | Optional Fx shutdown rules for observable dependencies. |

## Tests and examples

Keep internal tests in `package confx` and consumer tests at the root in `package confx_test`.

| Area | Coverage |
| --- | --- |
| Registration and loading | Providers, external handles, prefixes, diagnostics and reuse across applications |
| Composition and descriptions | Fx scopes, decorators, manifest visibility and CLI output |
| [Shutdown](shutdown_test.go) | Concurrent requests, retries, restart, cancellation and preservation of failure causes |
| [Secret integration](integration/secret/secret_test.go) | Real secret types, shared keys, JSON collections and redaction in reports and exports |
| [Executable examples](example_test.go) | Public API usage and expected output |
| Benchmarks | Composition, Fx graph construction and [secret configurations](integration/secret/bench_test.go) |

### Test scenarios

Keep behavioral descriptions in [tests](tests/) and reference the corresponding Go test functions. Check links in both directions. Match Given, When and Then to actual setup, calls and assertions. Check every Examples row against the tested inputs and outcomes. Describe independent guarantees separately and update scenarios alongside behavior changes.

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

Run all benchmarks or select the secret configuration benchmark. It measures Fx graph construction without starting lifecycle hooks.

```sh
go test -run '^$' -bench . -benchmem ./...
go test ./integration/secret -run '^$' -bench '^BenchmarkModuleGraphWithSecrets$' -benchmem
```

## Changelog

- Add user-visible changes under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md). Write in English and start entries with past-tense verbs.
- Use Added, Changed, Deprecated, Removed, Fixed and Security in that order. Omit empty categories.
- Mark incompatible changes with **Breaking** and explain how to migrate.
- In the release PR, move entries to a dated `## [X.Y.Z] - YYYY-MM-DD` section before tagging. Keep the newest releases first.
- Keep the Unreleased comparison first in the footer, from the highest release tag to HEAD. List versions below it in descending SemVer order. Compare each tag with its predecessor and link the first release to its release page.

## Code style

Follow nearby code. Use `Make…` or `make…` for constructors. Place interface checks, interfaces, constants and package variables before other types, constructors and related methods. In tests, keep fixture methods together before tests and examples. Put benchmarks last.

Keep Go lines within 120 columns where practical. Group multiline Fx registrations by responsibility. Separate logical steps with blank lines. Check errors explicitly and use `errors.Is` or `errors.AsType` for wrapped errors.

Document exported contracts with GoDoc. Keep explanations out of function bodies and scenario descriptions in the scenario files. Preserve tool directives and executable example output. Format examples as Go code.

## Implementation contracts

- Preserve native Fx module scopes, private visibility and decorators. Never inspect internal Fx option types or use `Option.String` to discover registrations.
- Keep manifest boundaries explicit. Verify isolation when declarations are reused concurrently.
- Test redaction with shared keys and nested sensitive fields. Hidden declarations cannot protect visible defaults.
- Return shutdown causes through `OnStop`, including pending failures from other rules. Let Fx log lifecycle errors once they reach the hooks.
