package confx_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confcli"
	"github.com/uchaloop/confx"
	"go.uber.org/fx"
)

// ServerConfig configures the example server.
type ServerConfig struct {
	Port int `env:"PORT"`
}

// StoreConfig is the kind of config a library declares: plain fields, env tags,
// and no knowledge of where the values come from.
type StoreConfig struct {
	Host string `env:"HOST"`
}

type workerMonitor struct{ failure error }

// SetDefaults supplies the default server port.
func (c *ServerConfig) SetDefaults() { c.Port = 8080 }

// SetDefaults supplies the default store address.
func (c *StoreConfig) SetDefaults() { c.Host = "localhost:5432" }

func (m *workerMonitor) WatchAvailability(ctx context.Context, observe func(error)) {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			observe(m.failure)
		}
	}
}

func ExampleDeclare() {
	var out bytes.Buffer

	application := confx.Declare(
		confx.Provide[ServerConfig]("server"),
	)
	isHandled, err := confcli.Describe(application, []string{"--describe=env"}, &out)
	if err != nil {
		fmt.Println(err)

		return
	}
	fmt.Println(isHandled, strings.Contains(out.String(), "SERVER_PORT"))
	// Output: true true
}

func ExampleComposition() {
	manifest, err := confx.Declare(
		confx.Provide[ServerConfig]("server"),
		confx.Provide[StoreConfig]("store"),
	).Manifest(confmaker.IncludeDefaults())
	if err != nil {
		fmt.Println(err)

		return
	}

	variable := manifest.Configs[0].Variables[0]
	fmt.Println(variable.Name, variable.Default.Text)
	// Output: SERVER_PORT 8080
}

// Provide makes the config available to constructors. WithEnv stands in for the
// process environment here. Omit confx.Options to read the process environment.
func Example() {
	server := fx.Module(
		"server",

		fx.Invoke(
			func(cfg ServerConfig) {
				fmt.Println("server port:", cfg.Port)
			},
		),
	)
	store := fx.Module(
		"store",

		fx.Invoke(
			func(cfg StoreConfig) {
				fmt.Println("store host:", cfg.Host)
			},
		),
	)

	fxApp := fx.New(
		fx.NopLogger,

		confx.Module,
		confx.Options(confmaker.WithEnv(map[string]string{"STORE_HOST": "db:5432"})),
		confx.Provide[ServerConfig]("server"),
		confx.Provide[StoreConfig]("store"),

		server,
		store,
	)
	if err := fxApp.Err(); err != nil {
		fmt.Println(err)
	}

	// Output:
	// server port: 8080
	// store host: db:5432
}

func ExampleFromLoader() {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"SERVER_PORT": "9090"}))
	server := loader.Register[ServerConfig]("server")

	app := fx.New(
		fx.NopLogger,

		confx.FromLoader(loader),
		confx.FromHandle(server),

		fx.Invoke(
			func(cfg ServerConfig) {
				fmt.Println("server port:", cfg.Port)
			},
		),
	)
	if err := app.Err(); err != nil {
		fmt.Println(err)
	}

	// Output: server port: 9090
}

func ExampleProvideNamed() {
	application := confx.Declare(
		confx.Module,
		confx.Options(confmaker.WithEnv(map[string]string{
			"SERVER_PORT": "9090",
			"READ_PORT":   "8081",
		})),
		confx.Provide[ServerConfig]("server"),
		confx.ProvideNamed[ServerConfig]("replica", confmaker.WithPrefix("READ_")),

		fx.Invoke(
			func(p struct {
				fx.In

				Primary ServerConfig
				Replica ServerConfig `name:"replica"`
			}) {
				fmt.Println("ports:", p.Primary.Port, p.Replica.Port)
			},
		),
	)

	manifest, err := application.Manifest()
	if err != nil {
		fmt.Println(err)

		return
	}

	for _, cfg := range manifest.Configs {
		for _, variable := range cfg.Variables {
			fmt.Println(cfg.InstanceName, variable.Name)
		}
	}

	app := fx.New(
		fx.NopLogger,

		application,
	)
	if err := app.Err(); err != nil {
		fmt.Println(err)
	}

	// Unordered output:
	// server SERVER_PORT
	// replica READ_PORT
	// ports: 9090 8081
}

func ExampleDeclareModule() {
	orders := confx.DeclareModule(
		"orders",

		confx.Provide[StoreConfig]("store"),

		fx.Invoke(
			func(cfg StoreConfig) {
				fmt.Println("loaded:", cfg.Host)
			},
		),
	)

	manifest, err := confx.Declare(
		orders,
	).Manifest()
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println("described:", manifest.Configs[0].InstanceName)

	app := fx.New(
		fx.NopLogger,

		confx.Module,
		confx.Options(confmaker.WithEnv(map[string]string{"STORE_HOST": "db:5432"})),
		orders,
	)
	if err := app.Err(); err != nil {
		fmt.Println(err)
	}

	// Output:
	// described: store
	// loaded: db:5432
}

// A config without a default can require an explicit nonempty value.
func ExampleProvide() {
	type requiredConfig struct {
		Host string `env:"HOST,nonempty"`
	}

	fxApp := fx.New(
		fx.NopLogger,

		confx.Module,
		confx.Options(confmaker.WithEnv(map[string]string{})),
		confx.Provide[requiredConfig]("store"),
	)
	fmt.Println("missing host:", fxApp.Err() != nil)
	// Output: missing host: true
}

func ExampleShutdownOnUnavailable() {
	failure := errors.New("worker unavailable")
	app := fx.New(
		fx.NopLogger,

		fx.Supply(
			&workerMonitor{failure: failure},
		),

		confx.ShutdownModule,
		confx.ShutdownOnUnavailable[*workerMonitor]("", 10*time.Millisecond),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	signals := app.Wait()
	if err := app.Start(ctx); err != nil {
		panic(err)
	}

	select {
	case signal := <-signals:
		fmt.Println("exit code:", signal.ExitCode)
	case <-ctx.Done():
		fmt.Println(ctx.Err())
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), time.Second)
	defer stopCancel()

	err := app.Stop(stopCtx)
	fmt.Println("outage reported:", errors.Is(err, failure))
	// Output:
	// exit code: 1
	// outage reported: true
}
