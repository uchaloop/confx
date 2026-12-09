package confx_test

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confx"
	"go.uber.org/fx"
)

type ServerConfig struct {
	Port int `env:"PORT"`
}

func (c *ServerConfig) SetDefaults() { c.Port = 8080 }

func ExampleHandleDescribe() {
	var out bytes.Buffer
	handled, err := confx.HandleDescribe([]string{"--describe=env"}, &out,
		confx.Provide[ServerConfig]("server"))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(handled, strings.Contains(out.String(), "SERVER_PORT"))
	// Output: true true
}

func ExampleManifest() {
	modules := []fx.Option{
		confx.Provide[ServerConfig]("server"),
		confx.Provide[StoreConfig]("store"),
	}
	manifest, err := confx.Manifest(modules, confmaker.IncludeDefaults())
	if err != nil {
		fmt.Println(err)

		return
	}

	variable := manifest.Configs[0].Variables[0]
	fmt.Println(variable.Name, variable.Default.Text)
	// Output: SERVER_PORT 8080
}

// StoreConfig is the kind of config a library declares: plain fields, env tags,
// and no knowledge of where the values come from.
type StoreConfig struct {
	Host string `env:"HOST"`
}

func (c *StoreConfig) SetDefaults() { c.Host = "localhost:5432" }

// Provide makes the config available to constructors. WithEnv stands in for the
// process environment here; an application calls confx.Module() without it.
func Example() {
	env := confmaker.WithEnv(map[string]string{"STORE_HOST": "db:5432"})

	server := fx.Module("server",
		fx.Invoke(func(cfg ServerConfig) {
			fmt.Println("server port:", cfg.Port)
		}),
	)
	store := fx.Module("store",
		fx.Invoke(func(cfg StoreConfig) {
			fmt.Println("store host:", cfg.Host)
		}),
	)

	fxApp := fx.New(
		fx.NopLogger,
		confx.Module(env),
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

// ProvideNamed provides a second instance of the same type under an Fx tag, with
// its own prefix.
func ExampleProvideNamed() {
	env := confmaker.WithEnv(map[string]string{
		"STORE_HOST":         "db:5432",
		"REPLICA_STORE_HOST": "replica:5432",
	})

	app := fx.New(
		fx.NopLogger,
		confx.Module(env),
		confx.Provide[StoreConfig]("store"),
		confx.ProvideNamed[StoreConfig]("replica", confmaker.WithPrefix("REPLICA_STORE_")),
		fx.Invoke(func(p struct {
			fx.In

			Primary StoreConfig
			Replica StoreConfig `name:"replica"`
		}) {
			fmt.Println(p.Primary.Host, p.Replica.Host)
		}),
	)
	if err := app.Err(); err != nil {
		fmt.Println(err)
	}

	// Output:
	// db:5432 replica:5432
}

func ExampleMakeModule() {
	orders := confx.MakeModule("orders",
		confx.Provide[StoreConfig]("store"),
		confx.Runtime(
			fx.Invoke(func(cfg StoreConfig) {
				fmt.Println("loaded:", cfg.Host)
			}),
		),
	)

	manifest, err := confx.Manifest([]fx.Option{orders})
	if err != nil {
		fmt.Println(err)

		return
	}

	fmt.Println("described:", manifest.Configs[0].InstanceName)

	app := fx.New(fx.NopLogger, confx.Module(confmaker.WithEnv(map[string]string{"STORE_HOST": "db:5432"})), orders)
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
		confx.Module(confmaker.WithEnv(map[string]string{})),
		confx.Provide[requiredConfig]("store"),
	)
	fmt.Println("missing host:", fxApp.Err() != nil)
	// Output: missing host: true
}
