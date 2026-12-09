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

Use descriptive branches such as `feat/shared-fields`, `fix/registration` or
`docs/examples`. Start commit subjects with the full source branch name, a colon
and a short English description. Use `release/x.y.z` only for release preparation.
Confx has independent v0.x versioning; core versions do not determine its tag.

## Verification

During development, a local workspace can supply unpublished sibling libraries.
Keep developer-specific paths out of version control.

Before release, run the CI checks against published dependencies from the repository root:

```sh
GOWORK=off go mod tidy -diff
GOWORK=off go build ./...
GOWORK=off go vet ./...
GOWORK=off go test -race ./...
```

Keep the module checksums in `go.sum` up to date.

## Changelog style

Use the same format in confmaker, confx and secret:

- Keep newest versions first. Use `## [x.y.z] - Unreleased` once the target version
  is known, or `## [Unreleased]` before choosing it. Do not add a separate target
  release paragraph. Version headings omit `v`; Git tags include it.
- At publication, replace `Unreleased` with the actual release date in
  `YYYY-MM-DD` format. Do not infer publication dates from commit dates. Preserve
  undated historical entries when the release date cannot be verified.
- Group entries under `Added`, `Changed`, `Deprecated`, `Removed`, `Fixed`,
  `Security`, in that order. Omit empty categories, even for small releases.
- Write in English, using past-tense opening verbs such as `Added`, `Changed`,
  `Removed` and `Fixed`. Each bullet describes one user-visible change, normally
  in one or two sentences. Include internal work only when it explains a useful
  result. Preserve necessary historical compatibility and retraction notes.
- Prefix incompatible changes with `**Breaking:**` in their normal category and
  explain the replacement or required action when applicable. Do not duplicate
  them in a separate breaking-changes section.
- Define heading links at the bottom of the file. An unreleased target compares
  the last released tag with `HEAD`; a released version compares its predecessor
  with its tag. Link the first release to its release page. Preserve explicit
  historical exceptions for retracted or incorrectly tagged versions.
- Separate headings, paragraphs and lists with one blank line. Wrap continuation
  lines consistently and format API names as inline code.

Example before publication:

```markdown
## [Unreleased]

### Added

- Added support for shared ENV fields in named Fx registrations.

### Changed

- **Breaking:** Changed manifest descriptions to skip default evaluation.
  Use `confmaker.IncludeDefaults()` to include defaults.

[Unreleased]: https://github.com/uchaloop/confx/compare/v0.8.1...HEAD
```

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

## Cross-module ping test

Keep the confx and pgfx checkouts in sibling directories. The separate
`integration/pgfx` module uses both local checkouts through its own
`go.mod`. From the confx root, run:

```sh
cd integration/pgfx
GOWORK=off go mod tidy -diff
GOWORK=off go test -race ./...
```

The test connects the named primary ping monitor to the confx shutdown rule.
A pgx hook fails connection attempts before dialing, so PostgreSQL is optional.
CI checks out pgfx alongside confx. Its default ref is `main`; set the
repository variable `PGFX_REF` to a compatible tag or commit to test a
specific version. The pgfx checkout must include `PingModuleFor`.
