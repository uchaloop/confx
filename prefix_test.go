package confx

import (
	"errors"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

type prefixConfig struct {
	Host string `env:"SERVICE_HOST,required"`
}

func TestDefaultPrefixProviders(t *testing.T) {
	env := map[string]string{
		"SERVICE_HOST": "base", "CUSTOM_SERVICE_HOST": "override",
		"SERVICE_SERVICE_HOST": "explicit", "REPLICA_SERVICE_HOST": "replica",
	}
	const replicaTag = `name:"replica"`
	for _, tc := range []struct {
		name               string
		option             fx.Option
		instance, key, tag string
	}{
		{"default", Provide[prefixConfig](), "", "SERVICE_HOST", ""},
		{"empty", Provide[prefixConfig](""), "", "SERVICE_HOST", ""},
		{"explicit", Provide[prefixConfig]("service"), "service", "SERVICE_SERVICE_HOST", ""},
		{"unnamed override", ProvideWithOptions[prefixConfig]("", confmaker.WithPrefix("CUSTOM_")), "", "CUSTOM_SERVICE_HOST", ""},
		{"untagged empty prefix", ProvideWithOptions[prefixConfig]("replica", confmaker.WithPrefix("")), "replica", "SERVICE_HOST", ""},
		{"named", ProvideNamed[prefixConfig]("replica"), "replica", "REPLICA_SERVICE_HOST", replicaTag},
		{"named override", ProvideNamed[prefixConfig]("replica", confmaker.WithPrefix("CUSTOM_")), "replica", "CUSTOM_SERVICE_HOST", replicaTag},
		{"named empty prefix", ProvideNamed[prefixConfig]("replica", confmaker.WithPrefix("")), "replica", "SERVICE_HOST", replicaTag},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest, err := Manifest([]fx.Option{tc.option})
			if err != nil || len(manifest.Configs) != 1 {
				t.Fatalf("manifest=%+v err=%v", manifest, err)
			}
			cfg := manifest.Configs[0]
			if cfg.InstanceName != tc.instance || len(cfg.Variables) != 1 || cfg.Variables[0].Name != tc.key {
				t.Fatalf("registration=%+v, want instance %q and key %q", cfg, tc.instance, tc.key)
			}

			var got prefixConfig
			app := fx.New(fx.NopLogger, Module(confmaker.WithEnv(env)), tc.option, fx.Populate(fx.Annotate(&got, fx.ParamTags(tc.tag))))
			if err := app.Err(); err != nil || got.Host != env[tc.key] {
				t.Fatalf("host=%q want %q err=%v", got.Host, env[tc.key], err)
			}
		})
	}
}

func TestProviderDeclarationErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		option fx.Option
		want   string
	}{
		"invalid provide": {option: Provide[prefixConfig]("UPPER"), want: "may hold only lowercase"},
		"invalid options": {option: ProvideWithOptions[prefixConfig]("UPPER"), want: "may hold only lowercase"},
		"invalid named":   {option: ProvideNamed[prefixConfig]("UPPER", confmaker.WithPrefix("")), want: "may hold only lowercase"},
		"multiple":        {option: Provide[prefixConfig]("one", "two"), want: "at most one instance name"},
		"named empty":     {option: ProvideNamed[prefixConfig](""), want: "an instance name is required"},
	} {
		t.Run(name, func(t *testing.T) {
			module := MakeModule("configs", tc.option)
			_, err := Manifest([]fx.Option{module})
			if err == nil || errors.Is(err, ErrOpaqueOption) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("manifest error: %v", err)
			}
			for _, option := range []fx.Option{fx.Options(Module(), module), fx.Options(Module(), tc.option)} {
				err := fx.New(fx.NopLogger, option).Err()
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Fx error: %v", err)
				}
			}
		})
	}
}

func TestDefaultPrefixUnusedConfigLoads(t *testing.T) {
	err := fx.New(fx.NopLogger, Module(confmaker.WithEnv(nil)), Provide[prefixConfig]()).Err()
	if err == nil || !strings.Contains(err.Error(), "SERVICE_HOST") {
		t.Fatalf("error: %v", err)
	}
}

type backendConfig struct {
	Value  int    `env:"VALUE"`
	Shared string `env:"COMMON,shared"`
}

func TestNamedENVRegistrations(t *testing.T) {
	for _, tc := range []struct {
		name             string
		isExternal       bool
		opts             []confmaker.ConfigOption
		primary, replica string
	}{
		{name: "instance fields", primary: "local-primary", replica: "local-replica"},
		{name: "shared fields", opts: []confmaker.ConfigOption{confmaker.WithSharedFields()}, primary: "shared", replica: "shared"},
		{name: "external shared fields", isExternal: true, opts: []confmaker.ConfigOption{confmaker.WithSharedFields()}, primary: "shared", replica: "shared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := confmaker.WithEnv(map[string]string{"PRIMARY_VALUE": "11", "REPLICA_VALUE": "22", "COMMON": "shared", "PRIMARY_COMMON": "local-primary", "REPLICA_COMMON": "local-replica"})
			options := fx.Options(
				Module(env),
				ProvideNamed[backendConfig]("primary", tc.opts...),
				ProvideNamed[backendConfig]("replica", tc.opts...),
			)
			if tc.isExternal {
				loader := confmaker.MakeLoader(env)
				primary := loader.Register[backendConfig]("primary", tc.opts...)
				replica := loader.Register[backendConfig]("replica", tc.opts...)
				options = fx.Options(FromLoader(loader), FromHandleNamed(primary), FromHandleNamed(replica))
			}

			isConsumed := false
			app := fx.New(fx.NopLogger, options, fx.Invoke(func(p struct {
				fx.In

				Primary backendConfig `name:"primary"`
				Replica backendConfig `name:"replica"`
			}) {
				isConsumed = true
				if p.Primary.Value != 11 || p.Replica.Value != 22 || p.Primary.Shared != tc.primary || p.Replica.Shared != tc.replica {
					t.Fatalf("incorrect named values: %+v", p)
				}
			}))
			if app.Err() != nil || !isConsumed {
				t.Fatalf("consumer=%v error=%v", isConsumed, app.Err())
			}
		})
	}
}
