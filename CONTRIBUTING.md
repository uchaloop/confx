# Contributing

Keep changes focused on the thin Fx adapter. Configuration loading rules and
engine contracts belong in confmaker. Update examples and GoDoc when public
behavior changes, and describe the change and its verification in the pull request.

## Source map

The root package groups related responsibilities in four source files:

| File | Responsibility |
| --- | --- |
| [doc.go](doc.go) | Package overview, usage and public contracts. |
| [confx.go](confx.go) | Loader modules, registrations, external handles and typed Fx injection. |
| [composition.go](composition.go) | MakeModule, Runtime, option metadata and composition checks. |
| [app.go](app.go) | App options, manifests, CLI handling and process startup. |

Start with `doc.go`, then read `confx.go` for direct Fx integration.
Continue with `composition.go` and `app.go` for declarative applications and
configuration descriptions.

Tests follow the same responsibilities:

- `confx_test.go`, `handle_test.go` and `prefix_test.go` cover registration,
  external loader ownership, names and ENV prefixes.
- `engine_test.go` covers custom engines and diagnostic forwarding.
- `composition_test.go` covers option inspection, Fx scopes and concurrent reuse.
- `app_test.go` covers App settings, manifests and default evaluation.
- `app_run_test.go` keeps CLI and subprocess checks together.
- `app_integration_test.go` checks the public API against ordinary Fx and verifies
  named adapters, including escaped names.
- `example_test.go` contains runnable public examples.

Keep internal tests in `package confx` and public API tests in `package confx_test`.
The `integration/secret` and `examples/engines` directories remain separate
modules with their own dependencies; root `go test ./...` does not include them.

## Branches and commits

Use descriptive branches such as `feat/custom-engine`, `fix/registration` or
`docs/examples`. Start commit subjects with the full source branch name, a colon
and a short English description. Use `release/x.y.z` only for release preparation.
Confx has independent v0.x versioning; core versions do not determine its tag.

## Verification

Run `go test -race ./...` and `go vet ./...`. A local workspace may connect
unpublished sibling libraries; do not commit workspace files or local replacements.
Before release, verify with `GOWORK=off` against the published dependencies.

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
## [2.0.0] - Unreleased

### Added

- Added support for application-provided configuration engines.

### Changed

- **Breaking:** Renamed `EnvOption` to `LoaderOption`; update option declarations.

[2.0.0]: https://github.com/uchaloop/confmaker/compare/v1.0.1...HEAD
```

## Secret integration tests

The main module does not depend on secret. Real secret compatibility tests and
its benchmark live in [integration/secret](integration/secret/README.md), a separate
Go module. Run it explicitly; the root `go test ./...` does not include it.
The integration module intentionally replaces confx with this checkout.

## Code style

The process entry point `confx.New` is an explicitly agreed naming exception.
Use `Make…` / `make…` for other constructors, blank lines between logical steps and
explicit multiline error checks. Use anonymous structs for one-use shapes;
keep named types when reused or when they have methods. Format Go examples too.

CI checks module files with `go mod tidy -diff`, builds, vets and runs race tests
in both the root and `integration/secret` modules with `GOWORK=off`. Final release
verification requires published dependencies and committed checksums for both modules.

## Process entry exception

`App.Run` is an explicitly agreed exception to Go convention 18 (libraries do
not exit the process). Preserve `confx.New(...).Run()`: CLI errors exit with code
1 and normal startup delegates signal handling, lifecycle and exit codes to
`fx.App.Run`. Successful help/description returns without constructing Fx.
Process exits skip caller defers. Applications that need to control cleanup and
exit decisions must use `App.HandleCLI` and `App.FX` with a manual Fx lifecycle.
This exception applies only to the process entry point, not other adapter APIs.

## Composition contracts

Keep the original Fx module tree intact when adding composition features. Tests
must cover private visibility, decorators, concurrent option reuse and strict
manifest preflight. Never inspect Fx internal option types or call Option.String
to discover declarations. Runtime is an explicit caller assertion, not a scanner.

## Engine examples

The separate examples/engines module contains runnable env/v11 and koanf + TOML
applications. Check it explicitly with GOWORK=off using build, vet, race tests and
go mod tidy -diff. Keep dependencies there; the root adapter must not depend on
these decoders. Demonstrate Fx integration and native backend behavior, not a
second implementation of confmaker's parsing contract.
