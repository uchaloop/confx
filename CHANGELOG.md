# Changelog

All notable changes to this module are documented in this file.

Entries are grouped by version and change type, with the newest version first.

## [Unreleased]

## [0.10.0] - 2026-12-17

### Changed

- **Breaking**. Build the application with `Declare` and replace `MakeModule` with
  `DeclareModule`. Pass runtime-only Fx options directly instead of wrapping them
  in `Runtime`. Native Fx wrappers hide nested declarations. Removed `ErrOpaqueOption`.

- **Breaking**. Replace `confx.Manifest` with `application.Manifest()` and
  `confx.HandleDescribe` with `confcli.Describe(application, args, writer)`.

- **Breaking**. Replace `confx.Module()` with `confx.Module`. Move loader options to
  `confx.Options(opts...)` or provide one untagged `[]confmaker.LoaderOption` via Fx.
  Each application still creates its own loader.

- **Breaking**. Register `ShutdownModule` as a value and replace `StopOnUnavailable`
  with `ShutdownOnUnavailable`. Sources report completed checks via `func(error)`.
  The coordinator tracks outages and cancels all watchers after a successful request.
  Remove `WithShutdownErrorHandler` and `ShutdownOption`. Fx receives the outage
  cause through `OnStop` and reports pending delivery failures on shutdown.

- Updated confmaker to v3.1.0. JSON collections can contain structs. Invalid
  input for newly supported types now produces `ErrorParse` during loading.

### Fixed

- Preserved pending outage and delivery errors from other rules when a
  shutdown request succeeds.

## [0.9.0] - 2026-12-09

### Added

- Added optional service shutdown rules with `ShutdownModule` and `StopOnUnavailable`. Failed requests retry on the next qualifying observation. Use `WithShutdownErrorHandler` to observe failed shutdown requests.
- Added package functions `Manifest` and `HandleDescribe` for offline configuration descriptions.

### Changed

- **Breaking:** Adapter options, external loaders and handles now use confmaker/v3.
- **Breaking:** Replaced type-derived ENV prefixes with base keys declared in field tags.
  Named registrations prepend their instance prefix by default.
- **Breaking:** Required a nonempty registration name for `FromHandleNamed`.
- **Breaking:** Restricted nonempty registration names to lowercase ASCII letters,
  digits and interior `_`, `-` or `.`.
- Added support for shared fields on named registrations. Ordinary collections now use JSON.
- Descriptions and field diagnostics use the v3 schema.
- Offline descriptions skip default evaluation unless `confmaker.IncludeDefaults()` is supplied.

### Removed

- **Breaking:** Removed `confx.App` and `confx.New`.
- **Breaking:** Removed support for `WithEngine`.

### Fixed

- `FromHandle` and `FromHandleNamed` now preserve `confmaker.ErrRegisteredAfterLoad`
  in `fx.App.Err()` when a handle comes from a registration attempted after loading
  started. Callers can detect it with `errors.Is`.

## [0.8.1] - 2026-12-02

### Changed

- Updated confmaker/v2 to v2.2.1 in the adapter, engine examples and secret
  integration, including its text and JSON codec fixes.

### Removed

- Removed the utilfx dependency; registration groups now use Fx annotations directly.

### Fixed

- Fixed name escaping in `ProvideNamed` and `FromHandleNamed` for custom-engine
  names containing quotes, backslashes or control characters.

## [0.8.0] - 2026-11-17

### Added

- Added default `Provide[T]()` registration for types declaring `EnvPrefix() string`
  with the built-in engine, including offline manifests and `App.FX`.
- Added `ProvideWithOptions[T](name, opts...)` for typed option forwarding.

### Changed

- Updated confmaker/v2 to v2.2.0 in the adapter, engine examples and secret integration.

- **Breaking:** `Provide` now accepts zero or one string name.
- The updated built-in engine composes explicit instance names with a type's
  optional prefix. Custom engines still require explicit names and keep their lookup behavior.
- Reject multiple `Provide` names and empty `ProvideNamed` names consistently
  during Fx construction and offline declaration inspection.

## [0.7.0] - 2026-11-09

### Added

- Added `App.HandleCLI` for caller-owned CLI output, errors and process lifecycle
  without constructing Fx or loading environment values.

## [0.6.2] - 2026-11-04

### Changed

- **Breaking:** Changed `MakeModule` to return `fx.Option` and made its concrete
  declaration type private.
- Unified composition in `App`, retaining lazy startup, diagnostics, nested Fx
  scopes and manual lifecycle support through `App.FX`.
- Simplified documentation and examples to show root config declarations with
  ordinary Fx service modules and the two supported startup styles.

### Removed

- **Breaking:** Removed `Modules`, `MakeModules` and the exported `ModuleSpec`
  type.

## [0.6.1] - 2026-11-04

### Changed

- Updated confmaker/v2 to v2.1.1 in the adapter, secret integration and engine
  examples. Configuration descriptions now mark non-reflexive map defaults as
  unrenderable, detect short help writes and use an ASCII Markdown placeholder.

## [0.6.0] - 2026-11-04

### Added

- Added `ErrLoaderIsNil` and `ErrHandleIsNil` for recognizing invalid adapter
  arguments with `errors.Is`, including through Fx errors.

- Added `App` and lazy `New(...).Run()` with built-in help and configuration
  description before Fx construction.
- Added immutable `App.WithOptions` and `App.WithManifestOptions` configuration.
  App descriptions include defaults by default; an empty `WithManifestOptions()`
  disables their evaluation without changing runtime loading.
- Added `App.Manifest` and `App.FX` for custom CLI handling, programmatic
  description and manual Fx lifecycle control.

### Changed

- Simplified adapter error messages; callers should use error identities where
  available rather than match complete message text.

- Updated confmaker/v2 to v2.1.0 in the adapter, secret integration and engine
  examples to use the published configuration-description helper.
- Clarified documentation and examples for direct Fx registration without
  description commands and application startup through `App`, using multiple
  domain modules in both paths.

## [0.5.1]

### Added

- Added isolated env/v11 and koanf + TOML application examples with tests and CI.

- Added module composition with `MakeModule`, `MakeModules`, shared loader options
  and offline manifests from the same declaration tree. Added `Runtime` and strict
  opaque-option checks to prevent implicitly incomplete manifests.

- Added a runnable JSON engine example and coverage for named engine registrations
  and diagnostic callbacks in both Fx registration modes.

- Added support for application-supplied engines through core options in both
  registration modes, without new dependencies or an adapter-specific engine API.

### Changed

- Removed the secret dependency from the main module. Moved its benchmark and
  added compatibility tests in a separate integration module using secret/v2 v2.2.0.
- **Breaking:** Renamed the Module option type from `confmaker.EnvOption` to
  `confmaker.LoaderOption`.
- **Breaking:** Adopted `github.com/uchaloop/confmaker/v2`; core options, loaders and
  handles from v1 are no longer compatible. Fx registration function names remain
  unchanged, and confx retains independent versioning.
- Updated examples to use loader-owned reports with external loaders and diagnostic
  callbacks with internally owned loaders. Each Fx application retains its own loader.
- Updated offline documentation examples to use explicit manifest defaults and the
  separate `confcli` and `confexport` packages.

## [0.5.0]

### Changed

- Published this version accidentally from `main` based on v0.4.1, without the
  planned changes listed in v0.5.1. Use v0.5.1 instead.

## [0.4.1] - 2026-10-03

### Changed

- Updated confmaker to v1.0.1 and secret/v2 to v2.1.0; adapter APIs are unchanged.
- **Breaking:** Adopted a non-comparable `Secret`; JSON `null` now clears it.
- Set the minimum Go version to 1.27.0 and updated documentation.

## [0.4.0] - 2026-10-03

### Changed

- Updated confmaker to v1.0.0; confx remains on the independent v0.x release line.
- **Breaking:** Changed core JSON fields to accept collections and scalar text types,
  rejecting ordinary structs at every depth. Text methods take precedence over JSON
  methods; defaults without `MarshalText` fail manifest rendering.
- Updated usage and manifest examples for the v1 core. Fx registration APIs remain
  unchanged.

### Removed

- **Breaking:** Removed the core `WithDump` API. Use manifest for declarations and
  diagnostics for value-free load reports.

## [0.3.0] - 2026-10-01

### Added

- Added `FromLoader`, `FromHandle` and `FromHandleNamed` for external registrations and
  manifest workflows; rejected mixing with ordinary `Provide` registrations.

### Changed

- Documented and tested core diagnostics in both modes, including handlers for
  `fx.New(...).Run()`.

## [0.2.0] - 2026-10-01

### Changed

- **Breaking:** Required an explicit instance name in `Provide[T](name, opts...)`,
  matching `ProvideNamed` and the confmaker v0.8.0 API. Only `ProvideNamed` adds an Fx
  name tag.
- Updated the confmaker dependency to v0.8.0.
- Changed registration to use `Loader.Register` and delegated names and loading to
  confmaker. Updated examples and documented loading during `fx.New`.

## [0.1.0] - 2026-09-20

### Added

- Published the initial standalone release of the confx Uber Fx adapter.
- Established an independent module, dependencies, tests and release workflow.

[Unreleased]: https://github.com/uchaloop/confx/compare/v0.10.0...HEAD
[0.10.0]: https://github.com/uchaloop/confx/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/uchaloop/confx/compare/v0.8.1...v0.9.0
[0.8.1]: https://github.com/uchaloop/confx/compare/v0.8.0...v0.8.1
[0.8.0]: https://github.com/uchaloop/confx/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/uchaloop/confx/compare/v0.6.2...v0.7.0
[0.6.2]: https://github.com/uchaloop/confx/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/uchaloop/confx/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/uchaloop/confx/compare/v0.5.1...v0.6.0
[0.5.1]: https://github.com/uchaloop/confx/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/uchaloop/confx/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/uchaloop/confx/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/uchaloop/confx/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/uchaloop/confx/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/uchaloop/confx/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/uchaloop/confx/releases/tag/v0.1.0
