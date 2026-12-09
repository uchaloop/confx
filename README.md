# confx

[![Go Reference](https://pkg.go.dev/badge/github.com/uchaloop/confx.svg)](https://pkg.go.dev/github.com/uchaloop/confx) [![CI](https://github.com/uchaloop/confx/actions/workflows/ci.yml/badge.svg)](https://github.com/uchaloop/confx/actions/workflows/ci.yml) [![Release](https://img.shields.io/github/v/tag/uchaloop/confx?label=release)](https://github.com/uchaloop/confx/tags) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**confx injects typed confmaker configurations into Uber Fx.** confmaker applies defaults, decodes environment variables and validates each registration. Fx builds the dependency graph and manages the service lifecycle.

[Installation](#installation) · [Quick start](#quick-start) · [Loader modes](#loader-modes) · [Named instances](#named-instances) · [Shutdown](#availability-based-shutdown) · [Reference](#reference)

## Installation

For a published release, run this command in your application module and use the documentation for the selected tag:

```sh
go get github.com/uchaloop/confx@latest
```

confx v0.9.0 requires Go 1.27.0 or later and uses confmaker v3.

## Quick start

Save this as `main.go` in your application module:

```go
package main

import (
	"fmt"

	"github.com/uchaloop/confx"
	"go.uber.org/fx"
)

type ServerConfig struct {
	Port int `env:"PORT"`
}

func (c *ServerConfig) SetDefaults() { c.Port = 8080 }

func showServer(cfg ServerConfig) { fmt.Println("server port:", cfg.Port) }

func main() {
	server := confx.Provide[ServerConfig]("server")

	fx.New(confx.Module(), server, fx.Invoke(showServer)).Run()
}
```

```sh
go build -o service .
SERVER_PORT=9090 ./service
```

The consumer prints `server port: 9090`. With `SERVER_PORT` unset, it prints `server port: 8080`. Press Ctrl-C to stop the service.

### Optional CLI description

Add the `os` import and insert this block immediately before `fx.New` in the same `main`:

```go
handled, err := confx.HandleDescribe(os.Args[1:], os.Stdout, server)
if err != nil {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
if handled {
	return
}
```

Rebuild and run `./service --describe=env` for a template containing `SERVER_PORT`. The CLI also accepts `json` and `markdown` formats and `--help`. With no arguments, startup continues.

## Loader modes

Install exactly one loader option per application. Both modes load every registration during `fx.New`, including configurations with no consumer.

| Loader owner | Loader option | Untagged value | Named Fx value |
| --- | --- | --- | --- |
| Fx application | `Module(opts...)` | `Provide[T]` or `ProvideWithOptions[T]` | `ProvideNamed[T]` |
| Caller | `FromLoader(loader)` | `FromHandle(handle)` | `FromHandleNamed(handle)` |

`Module` creates a fresh loader for each application. For isolated test inputs, pass `confmaker.WithEnv` to `Module`. With `FromLoader`, register configurations on the external loader first and pass handles owned by that loader. Reusing it shares its values and one-shot load result across applications. Mixing modes or supplying an invalid handle fails construction before loading. Treat loaded values, including maps and slices, as read-only.

## Named instances

The registration name controls the default ENV prefix. Only `ProvideNamed` and `FromHandleNamed` also use that name as an Fx tag. To add a second `ServerConfig` in the quick start, import `github.com/uchaloop/confmaker/v3` and replace the `fx.New` call with:

```go
fx.New(
	confx.Module(),
	server,
	confx.ProvideNamed[ServerConfig]("replica", confmaker.WithPrefix("READ_")),
	fx.Invoke(func(p struct {
		fx.In

		Primary ServerConfig
		Replica ServerConfig `name:"replica"`
	}) {
		fmt.Println(p.Primary.Port, p.Replica.Port)
	}),
).Run()
```

The first value reads `SERVER_PORT` and the replica reads `READ_PORT`. Without the override, the replica reads `REPLICA_PORT`. An unnamed registration has no instance prefix by default. Use `WithPrefix("READ_")` to set one explicitly. `WithPrefix("")` clears the prefix while preserving the registration identity. `WithSharedFields()` omits the instance prefix for shared fields and preserves nested prefixes. Two untagged providers of the same Go type conflict in Fx.

A nonempty registration name must start and end with a lowercase ASCII letter or digit. Interior characters may also include `_`, `-` and `.`. This rule also applies with `WithPrefix("")`.

## Manifest and describe

`confx.Manifest(modules)` and `HandleDescribe` inspect declarations without building Fx or reading ENV. To include computed defaults, pass `confmaker.IncludeDefaults()` to `Manifest`. User defaults and renderers may perform I/O.

Group declarations with `MakeModule` to preserve Fx module scope. Wrap service-only options in `Runtime`. The manifest checks the tree before evaluating defaults and returns `ErrOpaqueOption` with the path and option index for an opaque option outside `Runtime`. Inside `Runtime`, the caller is responsible for keeping opaque wrappers free of configuration declarations. See the [manifest and export guide](https://github.com/uchaloop/confmaker#manifest-and-exports).

## Availability-based shutdown

An application monitor can publish its completed checks through `confx.AvailabilitySource`.
For example, if `newWorkerMonitor` returns a monitor that implements
`WatchAvailability(ctx context.Context, observe func(unavailableSince, checkedAt time.Time))`,
register it under the same Fx name as the shutdown rule:

```go
fx.New(
	confx.ShutdownModule(),
	fx.Provide(fx.Annotate(
		newWorkerMonitor,
		fx.As(new(confx.AvailabilitySource)),
		fx.ResultTags(`name:"worker"`),
	)),
	confx.StopOnUnavailable[confx.AvailabilitySource]("worker", 2*time.Minute),
).Run()
```

The monitor reports the start of the current outage and the time of each completed check.
A zero outage start indicates recovery. When a check confirms at least two minutes of
continuous unavailability, the rule requests exit code 1. Install `ShutdownModule` once
at the Fx root so all rules share one successful shutdown request per lifecycle start.

Fx can deliver the signal to some subscribers and still return an error if another subscriber's channel is full. The service may already be stopping. If monitoring continues, the next qualifying observation can retry, and a subscriber can receive the signal again.

Pass a `func(error)` to `confx.WithShutdownErrorHandler` and add the returned option to the rule to receive the original error from each failed attempt. The handler runs synchronously and should return promptly. A handler shared by several rules must support concurrent calls. Without a handler, qualifying observations still trigger retries and confx does not log failures.

## Errors

Check `app.Err()` after `fx.New`. Construction errors prevent startup, and `app.Start(ctx)` also returns errors from startup hooks. Use `confmaker.ConfigErrors(err)` for structured configuration errors and `errors.Is` for adapter errors such as `confx.ErrLoaderIsNil` and `confx.ErrHandleIsNil`. Handle the original error when Fx rejects the graph. User validation errors may contain values supplied by the validator.

## Reference

- [Adapter API](https://pkg.go.dev/github.com/uchaloop/confx) and [runnable examples](example_test.go)
- [confmaker configuration, validation and secrets](https://github.com/uchaloop/confmaker#readme)
- [Changelog](CHANGELOG.md) and [contributing guide](CONTRIBUTING.md)

## Acknowledgements

Thanks to the authors and maintainers of [Uber Fx](https://github.com/uber-go/fx)
for its dependency injection and lifecycle primitives.

## License

[MIT](LICENSE)
