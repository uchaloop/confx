package confx_test

import (
	"errors"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confx"
	"go.uber.org/fx"
)

func TestMakeModuleOption(t *testing.T) {
	var makeModule func(string, ...fx.Option) fx.Option = confx.MakeModule
	var option fx.Option = makeModule("server", confx.Provide[ServerConfig]("server"))
	manifest, err := confx.Manifest([]fx.Option{option})
	if err != nil || len(manifest.Configs) != 1 {
		t.Fatalf("unexpected manifest: %+v err=%v", manifest, err)
	}
}

func TestNamedConfigAdaptersPreserveNames(t *testing.T) {
	type config struct {
		Name string `env:"VALUE"`
	}

	for _, test := range []struct {
		name string
		tag  string
	}{
		{name: "primary", tag: `name:"primary"`},
		{name: `service\backend`, tag: `name:"service\\backend"`},
		{name: `service"db`, tag: `name:"service\"db"`},
		{name: "line\nfeed", tag: `name:"line\nfeed"`},
		{name: `db" group:"other`, tag: `name:"db\" group:\"other"`},
	} {
		for _, adapter := range []string{"ProvideNamed", "FromHandleNamed"} {
			t.Run(adapter+"/"+test.name, func(t *testing.T) {
				env := confmaker.WithEnv(map[string]string{"VALUE": test.name})
				options := fx.Options(confx.Module(env), confx.ProvideNamed[config](test.name, confmaker.WithPrefix("")))
				if adapter == "FromHandleNamed" {
					loader := confmaker.MakeLoader(env)
					options = fx.Options(confx.FromLoader(loader), confx.FromHandleNamed(loader.Register[config](test.name, confmaker.WithPrefix(""))))
				}

				var got config
				app := fx.New(
					fx.NopLogger,
					options,
					fx.Invoke(fx.Annotate(func(c config) { got = c }, fx.ParamTags(test.tag))),
				)

				if test.name != "primary" {
					problem, isConfigError := errors.AsType[*confmaker.ConfigError](app.Err())
					if !isConfigError || problem.Kind != confmaker.ErrorDeclaration {
						t.Fatalf("want declaration error: %v", app.Err())
					}
					return
				}

				if err := app.Err(); err != nil {
					t.Fatal(err)
				}
				if got.Name != test.name {
					t.Fatalf("wrong config injected: got %q, want %q", got.Name, test.name)
				}
			})
		}
	}
}
