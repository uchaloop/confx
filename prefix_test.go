package confx

import (
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

type prefixConfig struct {
	Host string `env:"SERVICE_HOST,required"`
}

type backendConfig struct {
	Value  int    `env:"VALUE"`
	Shared string `env:"COMMON,shared"`
}

func TestDefaultPrefixProviders(t *testing.T) {
	env := map[string]string{
		"SERVICE_HOST": "base", "CUSTOM_SERVICE_HOST": "override",
		"SERVICE_SERVICE_HOST": "explicit", "REPLICA_SERVICE_HOST": "replica",
	}
	const replicaTag = `name:"replica"`
	tests := []struct {
		name               string
		option             fx.Option
		instance, key, tag string
	}{
		{name: "default", option: Provide[prefixConfig](), key: "SERVICE_HOST"},
		{name: "empty", option: Provide[prefixConfig](""), key: "SERVICE_HOST"},
		{name: "explicit", option: Provide[prefixConfig]("service"), instance: "service", key: "SERVICE_SERVICE_HOST"},
		{
			name:   "unnamed override",
			option: ProvideWithOptions[prefixConfig]("", confmaker.WithPrefix("CUSTOM_")),
			key:    "CUSTOM_SERVICE_HOST",
		},
		{
			name:     "untagged empty prefix",
			option:   ProvideWithOptions[prefixConfig]("replica", confmaker.WithPrefix("")),
			instance: "replica",
			key:      "SERVICE_HOST",
		},
		{
			name:     "named",
			option:   ProvideNamed[prefixConfig]("replica"),
			instance: "replica",
			key:      "REPLICA_SERVICE_HOST",
			tag:      replicaTag,
		},
		{
			name:     "named override",
			option:   ProvideNamed[prefixConfig]("replica", confmaker.WithPrefix("CUSTOM_")),
			instance: "replica",
			key:      "CUSTOM_SERVICE_HOST",
			tag:      replicaTag,
		},
		{
			name:     "named empty prefix",
			option:   ProvideNamed[prefixConfig]("replica", confmaker.WithPrefix("")),
			instance: "replica",
			key:      "SERVICE_HOST",
			tag:      replicaTag,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest, err := Declare(
				tt.option,
			).Manifest()
			if err != nil || len(manifest.Configs) != 1 {
				t.Fatalf("manifest=%+v err=%v", manifest, err)
			}
			cfg := manifest.Configs[0]
			if cfg.InstanceName != tt.instance || len(cfg.Variables) != 1 || cfg.Variables[0].Name != tt.key {
				t.Fatalf("registration=%+v, want instance %q and key %q", cfg, tt.instance, tt.key)
			}

			var got prefixConfig

			app := fx.New(
				fx.NopLogger,
				Module,
				Options(confmaker.WithEnv(env)),
				tt.option,

				fx.Populate(
					fx.Annotate(
						&got,
						fx.ParamTags(tt.tag),
					),
				),
			)
			if err := app.Err(); err != nil || got.Host != env[tt.key] {
				t.Fatalf("host=%q want %q err=%v", got.Host, env[tt.key], err)
			}
		})
	}
}

func TestProviderDeclarationErrors(t *testing.T) {
	tests := []struct {
		name   string
		option fx.Option
		want   string
	}{
		{name: "invalid provide", option: Provide[prefixConfig]("UPPER"), want: "may hold only lowercase"},
		{name: "invalid options", option: ProvideWithOptions[prefixConfig]("UPPER"), want: "may hold only lowercase"},
		{name: "invalid named",
			option: ProvideNamed[prefixConfig]("UPPER", confmaker.WithPrefix("")),
			want:   "may hold only lowercase",
		},
		{name: "multiple", option: Provide[prefixConfig]("one", "two"), want: "at most one instance name"},
		{name: "named empty", option: ProvideNamed[prefixConfig](""), want: "an instance name is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			module := DeclareModule(
				"configs",

				tt.option,
			)
			_, err := Declare(
				module,
			).Manifest()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("manifest error: %v", err)
			}
			for _, option := range []fx.Option{fx.Options(
				Module,
				module,
			), fx.Options(
				Module,
				tt.option,
			)} {
				err := fx.New(
					fx.NopLogger,
					option,
				).Err()
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("Fx error: %v", err)
				}
			}
		})
	}
}

func TestDefaultPrefixUnusedConfigLoads(t *testing.T) {
	err := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(nil)),
		Provide[prefixConfig](),
	).Err()
	if err == nil || !strings.Contains(err.Error(), "SERVICE_HOST") {
		t.Fatalf("error: %v", err)
	}
}

func TestNamedENVRegistrations(t *testing.T) {
	tests := []struct {
		name             string
		isExternal       bool
		opts             []confmaker.ConfigOption
		primary, replica string
	}{
		{name: "instance fields", primary: "local-primary", replica: "local-replica"},
		{
			name:    "shared fields",
			opts:    []confmaker.ConfigOption{confmaker.WithSharedFields()},
			primary: "shared",
			replica: "shared",
		},
		{
			name:       "external shared fields",
			isExternal: true,
			opts:       []confmaker.ConfigOption{confmaker.WithSharedFields()},
			primary:    "shared",
			replica:    "shared",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := confmaker.WithEnv(map[string]string{
				"PRIMARY_VALUE":  "11",
				"REPLICA_VALUE":  "22",
				"COMMON":         "shared",
				"PRIMARY_COMMON": "local-primary",
				"REPLICA_COMMON": "local-replica",
			})
			options := fx.Options(
				Module,
				Options(env),
				ProvideNamed[backendConfig]("primary", tt.opts...),
				ProvideNamed[backendConfig]("replica", tt.opts...),
			)
			if tt.isExternal {
				loader := confmaker.MakeLoader(env)
				primary := loader.Register[backendConfig]("primary", tt.opts...)
				replica := loader.Register[backendConfig]("replica", tt.opts...)
				options = fx.Options(
					FromLoader(loader),
					FromHandleNamed(primary),
					FromHandleNamed(replica),
				)
			}

			isConsumed := false
			app := fx.New(
				fx.NopLogger,
				options,

				fx.Invoke(
					func(p struct {
						fx.In

						Primary backendConfig `name:"primary"`
						Replica backendConfig `name:"replica"`
					}) {
						isConsumed = true
						if p.Primary.Value != 11 || p.Replica.Value != 22 ||
							p.Primary.Shared != tt.primary || p.Replica.Shared != tt.replica {
							t.Fatalf("incorrect named values: %+v", p)
						}
					},
				),
			)
			if app.Err() != nil || !isConsumed {
				t.Fatalf("consumer=%v error=%v", isConsumed, app.Err())
			}
		})
	}
}
