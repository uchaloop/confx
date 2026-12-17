/*
Package confx injects typed confmaker configurations into Uber Fx.

Install [Module] once. Configure its loader with [Options] if needed.
Register values with [Provide], [ProvideWithOptions]
or [ProvideNamed]. Every registration loads during fx.New, including those
without consumers. Construction errors reach fx.App.Err and prevent startup.
Treat loaded configuration values as read-only.

For a caller-owned loader, install [FromLoader] and expose its registrations
with [FromHandle] or [FromHandleNamed]. Applications sharing that loader also
share its values and load result.

Pass options directly to fx.New when no description is needed.
For offline descriptions, use [Declare] to build one [Composition] for
confcli.Describe and fx.New. Use [DeclareModule] for nested declarations.
Native fx.Module and fx.Options hide their declarations from the manifest.

[ShutdownModule] and [ShutdownOnUnavailable] support shutdown on sustained outages.
*/
package confx
