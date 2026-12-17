package confx_test

import (
	"errors"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confx"
	"go.uber.org/fx"
)

func TestDeclareModuleOption(t *testing.T) {
	var (
		declareModule func(string, ...fx.Option) confx.Composition = confx.DeclareModule
		option        fx.Option                                    = declareModule(
			"server",

			confx.Provide[ServerConfig]("server"),
		)
	)

	manifest, err := confx.Declare(
		option,
	).Manifest()
	if err != nil || len(manifest.Configs) != 1 {
		t.Fatalf("unexpected manifest: %+v err=%v", manifest, err)
	}
}

func TestNamedConfigAdaptersPreserveNames(t *testing.T) {
	type config struct {
		Name string `env:"VALUE"`
	}

	tests := []struct {
		instance string
		isValid  bool
		tag      string
	}{
		{instance: "primary", isValid: true, tag: `name:"primary"`},
		{instance: `service\backend`, tag: `name:"service\\backend"`},
		{instance: `service"db`, tag: `name:"service\"db"`},
		{instance: "line\nfeed", tag: `name:"line\nfeed"`},
		{instance: `db" group:"other`, tag: `name:"db\" group:\"other"`},
	}

	adapters := []struct {
		name       string
		isExternal bool
	}{
		{name: "ProvideNamed"},
		{name: "FromHandleNamed", isExternal: true},
	}

	for _, tt := range tests {
		for _, adapter := range adapters {
			t.Run(adapter.name+"/"+tt.instance, func(t *testing.T) {
				env := confmaker.WithEnv(map[string]string{"VALUE": tt.instance})
				var options fx.Option

				if adapter.isExternal {
					loader := confmaker.MakeLoader(env)
					options = fx.Options(
						confx.FromLoader(loader),
						confx.FromHandleNamed(loader.Register[config](tt.instance, confmaker.WithPrefix(""))),
					)
				} else {
					options = fx.Options(
						confx.Module,
						confx.Options(env),
						confx.ProvideNamed[config](tt.instance, confmaker.WithPrefix("")),
					)
				}

				var got config

				app := fx.New(
					fx.NopLogger,
					options,

					fx.Invoke(
						fx.Annotate(
							func(c config) { got = c },
							fx.ParamTags(tt.tag),
						),
					),
				)

				if !tt.isValid {
					problem, isConfigError := errors.AsType[*confmaker.ConfigError](app.Err())
					if !isConfigError || problem.Kind != confmaker.ErrorDeclaration {
						t.Fatalf("want declaration error: %v", app.Err())
					}

					return
				}

				if err := app.Err(); err != nil {
					t.Fatal(err)
				}
				if got.Name != tt.instance {
					t.Fatalf("wrong config injected: got %q, want %q", got.Name, tt.instance)
				}
			})
		}
	}
}
