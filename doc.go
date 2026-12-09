/*
Package confx injects typed confmaker configurations into Uber Fx.

Install [Module] once and register values with [Provide], [ProvideWithOptions]
or [ProvideNamed]. Every registration loads during fx.New, including those
without consumers. Construction errors reach fx.App.Err and prevent startup.
Treat loaded configuration values as read-only.

For a caller-owned loader, install [FromLoader] and expose its registrations
with [FromHandle] or [FromHandleNamed]. Applications sharing that loader also
share its values and load result.

[Manifest] and [HandleDescribe] inspect declarations before building Fx.
Use [MakeModule] to group declarations and [Runtime] for service-only options.
[ShutdownModule] and [StopOnUnavailable] support shutdown on sustained outages.
*/
package confx
