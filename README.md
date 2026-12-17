# confx

[![Go Reference](https://pkg.go.dev/badge/github.com/uchaloop/confx.svg)](https://pkg.go.dev/github.com/uchaloop/confx) [![CI](https://github.com/uchaloop/confx/actions/workflows/ci.yml/badge.svg)](https://github.com/uchaloop/confx/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/tag/uchaloop/confx?label=release)](https://github.com/uchaloop/confx/tags) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**confx injects typed confmaker configurations into Uber Fx.** confmaker applies defaults, decodes environment variables and validates each registration. Fx builds the dependency graph and manages the service lifecycle.

[Installation](#installation) · [Quick start](#quick-start) · [Loader modes](#loader-modes) · [Named instances](#named-instances) · [Manifest](#manifest-and-describe) · [Shutdown](#availability-based-shutdown) · [Reference](#reference)

Requires Go 1.27.0 or later. Use Go 1.27.5 or later for service builds.

## Installation

```sh
go get github.com/uchaloop/confx
```

## Quick start

These examples use the development version of confx. For a released version, read the README at its Git tag.

Save this as `main.go` in your application module.

```go
package main

import (
	"fmt"

	"github.com/uchaloop/confx"
	"go.uber.org/fx"
)

var application = confx.Declare(
	confx.Module,
	confx.Provide[ServerConfig]("server"),

	fx.Invoke(
		showServer,
	),
)

type ServerConfig struct {
	Port int `env:"PORT"`
}

func (c *ServerConfig) SetDefaults() { c.Port = 8080 }

func showServer(cfg ServerConfig) { fmt.Println("server port:", cfg.Port) }

func main() {
	fx.New(
		application,
	).Run()
}
```

```sh
go build -o service .
SERVER_PORT=9090 ./service
```

The consumer prints `server port: 9090`. With `SERVER_PORT` unset, it prints `server port: 8080`. Press Ctrl-C to stop the service.

## Loader modes

Choose one loader per application. During `fx.New`, confx loads every registration, including those without a consumer. Treat loaded values, including maps and slices, as read-only.

The fragments below use `ServerConfig` from the quick start and import `github.com/uchaloop/confmaker/v3`.

| Loader owner | Loader option | Untagged value | Named Fx value |
| --- | --- | --- | --- |
| Fx application | `Module` | `Provide[T]` or `ProvideWithOptions[T]` | `ProvideNamed[T]` |
| Caller | `FromLoader(loader)` | `FromHandle(handle)` | `FromHandleNamed(handle)` |

`Module` creates a fresh loader for each application. Configure it once at the application root. For example, to isolate test inputs:

```go
app := fx.New(
	confx.Module,
	confx.Options(confmaker.WithEnv(map[string]string{"SERVER_PORT": "9090"})),
	confx.Provide[ServerConfig]("server"),
)
if err := app.Err(); err != nil {
	panic(err)
}
```

Alternatively, supply or provide one untagged `[]confmaker.LoaderOption` through Fx. Its provider must be visible to the loader and independent of the configurations it loads.

For a caller-owned loader, use the following `main` with the same `showServer` function. Register configurations before loading and use handles from that loader only.

```go
func main() {
	loader := confmaker.MakeLoader()
	server := loader.Register[ServerConfig]("server")

	fx.New(
		confx.FromLoader(loader),
		confx.FromHandle(server),

		fx.Invoke(
			showServer,
		),
	).Run()
}
```

Reusing the loader shares its values and one-shot load result across applications. Pass the loader itself to `confcli.Describe`. Mixing loader modes or supplying an invalid handle fails construction before loading.

## Named instances

Import `github.com/uchaloop/confmaker/v3`. Replace the quick start's `application` declaration with the following block and add the consumer below. Keep `main` unchanged so the CLI and Fx use the same registrations.

```go
var application = confx.Declare(
	confx.Module,
	confx.Provide[ServerConfig]("server"),
	confx.ProvideNamed[ServerConfig]("replica", confmaker.WithPrefix("READ_")),

	fx.Invoke(
		showServers,
	),
)

type servers struct {
	fx.In

	Primary ServerConfig
	Replica ServerConfig `name:"replica"`
}

func showServers(p servers) {
	fmt.Println(p.Primary.Port, p.Replica.Port)
}
```

With `SERVER_PORT=9090 READ_PORT=8081`, the consumer prints `9090 8081`. The [CLI description](#cli-description) includes both keys.

| Registration for ServerConfig | ENV key | Fx name |
| --- | --- | --- |
| `Provide[ServerConfig]()` | `PORT` | Untagged |
| `Provide[ServerConfig]("server")` | `SERVER_PORT` | Untagged |
| `ProvideNamed[ServerConfig]("replica")` | `REPLICA_PORT` | `replica` |
| `ProvideNamed[ServerConfig]("replica", confmaker.WithPrefix("READ_"))` | `READ_PORT` | `replica` |

Two untagged providers of the same Go type conflict in Fx. Prefix overrides preserve the registration name. See [confmaker](https://github.com/uchaloop/confmaker#readme) for naming rules, shared fields and nested prefixes.

## Manifest and describe

### CLI description

Import `os` and `github.com/uchaloop/confmaker/v3/confcli` and insert this block immediately before `fx.New` in the same `main`:

```go
isHandled, err := confcli.Describe(application, os.Args[1:], os.Stdout)
if err != nil {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
if isHandled {
	return
}
```

Rebuild and run `./service --describe=env` for a template containing `SERVER_PORT`. The CLI also accepts `json` and `markdown` formats and `--help`. With no arguments, startup continues.

### Nested modules

To group the server registration and its consumer in one Fx scope, replace the
`application` declaration in the quick start with the following composition.

```go
var application = confx.Declare(
	confx.Module,

	confx.DeclareModule(
		"server",

		confx.Provide[ServerConfig]("server"),

		fx.Invoke(
			showServer,
		),
	),
)
```

### Declaration visibility

| Option | Runtime | Manifest |
| --- | --- | --- |
| `Provide`, `ProvideWithOptions`, `ProvideNamed` | Provides configuration | Includes registration |
| `Declare`, `DeclareModule` | Preserves Fx scopes | Includes visible nested registrations |
| `fx.Module`, `fx.Options` | Runs normally | Omits nested declarations |
| `confx.Options` | Configures the loader | Ignored |

Use `DeclareModule` at every enclosing module boundary that carries registrations for export. Native Fx wrappers can hide them at any depth. If composition detects a nil option or invalid declaration, both Fx and Manifest report the error and no partial manifest is returned.

### Sensitive defaults

`application.Manifest()` describes registrations without building Fx or loading ENV. Only pass `confmaker.IncludeDefaults()` for defaults safe to evaluate offline. User defaults and renderers can perform I/O.

Mark sensitive fields in every registration with the `secret` ENV option or use `secret.Secret`. Check nested fields in JSON collections too. A declaration hidden by a native Fx wrapper cannot protect a visible default that shares its key. See the [confmaker export guide](https://github.com/uchaloop/confmaker#manifest-and-exports).

## Availability-based shutdown

Install `confx.ShutdownModule` once at the root, after infrastructure and before consumers. This fragment uses `time` and a `*workerMonitor` supplied by the application. Use its Fx name or `""` for an untagged source.

```go
fx.New(
	fx.Provide(
		makeWorkerMonitor,
	),

	confx.ShutdownModule,
	confx.ShutdownOnUnavailable[*workerMonitor]("", 2*time.Minute),
).Run()
```

Implement `WatchAvailability(ctx context.Context, observe func(error))`. Report completed checks serially and return on cancellation. Rules run concurrently. The threshold must be positive even when the module is absent and the rule stays dormant.

| Observation | Effect |
| --- | --- |
| First failure | Starts the outage interval |
| Success | Resets the interval and clears this rule's pending failure |
| Failure before the threshold | Continues monitoring |
| Failure at or beyond the threshold | Requests shutdown with exit code 1 |
| Successful request | Cancels all watchers for this run |
| Failed request | Allows retry on the next qualifying failure |

Fx may deliver a signal to some subscribers even when delivery fails. A retry can signal them again. On stop, confx waits within the stop deadline and returns recorded causes, including pending failures from other rules. Report errors safe to log. See [ExampleShutdownOnUnavailable](example_test.go) for a complete example.

## Errors and diagnostics

`app.Run()` manages startup, shutdown and process exit. When managing the lifecycle explicitly, inspect errors at each stage.

| Failure | Inspection |
| --- | --- |
| Fx construction | `app.Err()` |
| Configuration declaration or loading | `confmaker.ConfigErrors(err)` |
| Nil loader | `errors.Is(err, confx.ErrLoaderIsNil)` |
| Nil handle | `errors.Is(err, confx.ErrHandleIsNil)` |
| Late registration | `errors.Is(err, confmaker.ErrRegisteredAfterLoad)` |
| Startup hook | `app.Start(ctx)` |
| Shutdown hook | `app.Stop(ctx)` |

Keep the original error when Fx rejects the graph. User validation errors can contain sensitive input.

## Reference

- [Adapter API](https://pkg.go.dev/github.com/uchaloop/confx) and [runnable examples](example_test.go)
- [confmaker configuration, validation and secrets](https://github.com/uchaloop/confmaker#readme)
- [Changelog](CHANGELOG.md) and [contributing guide](CONTRIBUTING.md)

## Acknowledgements

Thanks to the authors and maintainers of [Uber Fx](https://github.com/uber-go/fx)
for its dependency injection and lifecycle primitives.

## License

[MIT](LICENSE)
