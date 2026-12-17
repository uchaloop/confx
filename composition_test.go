package confx

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

type config struct {
	Port int `env:"PORT,required"`
}

type privateValue struct{}

type scopeValue string

func TestNestedManifestRunsNoApplicationCode(t *testing.T) {
	t.Setenv("SERVER_PORT", "invalid")
	constructors, invokes, hooks, callbacks := 0, 0, 0, 0
	module := DeclareModule(
		"parent",

		DeclareModule(
			"server",

			Provide[config]("server"),
		),
		DeclareModule(
			"child",

			Provide[struct {
				Host string `env:"HOST,required"`
			}]("db"),
		),

		fx.Provide(
			func() *privateValue {
				constructors++

				return &privateValue{}
			},
		),

		fx.Invoke(
			func(*privateValue) { invokes++ },
			func(lc fx.Lifecycle) {
				lc.Append(fx.Hook{OnStart: func(context.Context) error {
					hooks++

					return nil
				}})
			},
		),
	)
	loaderOptions := Options(
		confmaker.WithEnv(map[string]string{
			"SERVER_PORT": "9090",
			"DB_HOST":     "localhost",
		}),
		confmaker.WithDiagnosticHandler(func(confmaker.LoadReport) { callbacks++ }),
	)

	manifest, err := Declare(
		module,
	).Manifest()
	require.NoError(t, err)
	require.Len(t, manifest.Configs, 2)
	assert.Zero(t, constructors+invokes+hooks+callbacks)
	server := manifest.Configs[1]
	assert.Equal(t, "server", server.InstanceName)
	require.Len(t, server.Variables, 1)
	assert.Equal(t, "SERVER_PORT", server.Variables[0].Name)

	var got config

	app := fx.New(
		fx.NopLogger,
		Module,
		loaderOptions,
		module,

		fx.Populate(
			&got,
		),
	)
	if app.Err() != nil || got.Port != 9090 || constructors != 1 || invokes != 1 || callbacks != 1 || hooks != 0 {
		t.Fatalf(
			"app=%v got=%+v counts=%d/%d/%d/%d",
			app.Err(),
			got,
			constructors,
			invokes,
			hooks,
			callbacks,
		)
	}
}

func TestPrivateVisibilityAndDecorate(t *testing.T) {
	var inside, child, outside scopeValue

	module := DeclareModule(
		"parent",

		fx.Provide(
			fx.Private,

			func() *privateValue { return &privateValue{} },
		),

		fx.Decorate(
			func(v scopeValue) scopeValue { return v + "/parent" },
		),

		fx.Invoke(
			func(v scopeValue, _ *privateValue) { inside = v },
		),
		DeclareModule(
			"child",

			fx.Invoke(
				func(v scopeValue, _ *privateValue) { child = v },
			),
		),
	)

	app := fx.New(
		fx.NopLogger,

		fx.Supply(
			scopeValue("root"),
		),
		module,

		fx.Invoke(
			func(v scopeValue) { outside = v },
		),
	)
	if app.Err() != nil || inside != "root/parent" || child != inside || outside != "root" {
		t.Fatalf(
			"%v scopes=%q/%q/%q",
			app.Err(),
			inside,
			child,
			outside,
		)
	}
	app = fx.New(
		fx.NopLogger,

		fx.Supply(
			scopeValue("root"),
		),
		module,

		fx.Invoke(
			func(*privateValue) {},
		),
	)
	require.ErrorContains(t, app.Err(), "missing type: *confx.privateValue")
}

func TestOpaqueFxWrapperHidesMetadata(t *testing.T) {
	t.Setenv("SERVER_PORT", "42")
	for _, opt := range []fx.Option{
		fx.Module(
			"opaque",

			Provide[config]("server"),
		),
		fx.Options(
			Provide[config]("server"),
		),
	} {
		var got config

		app := Declare(
			Module,
			opt,

			fx.Populate(
				&got,
			),
		)
		result, err := app.Manifest()
		require.NoError(t, err)
		require.Empty(t, result.Configs)
		require.NoError(t, fx.New(
			fx.NopLogger,
			app,
		).Err())
		require.Equal(t, 42, got.Port)
	}
}

func TestInvalidCompositionOptions(t *testing.T) {
	var empty Composition

	for _, opt := range []fx.Option{nil, empty, Declare(
		nil,
	), DeclareModule(
		"child",

		nil,
	), Provide[config]("a", "b")} {
		defaultsCalls = 0
		app := Declare(
			Module,
			Provide[defaultConfig]("first"),
			opt,
		)
		result, err := app.Manifest(confmaker.IncludeDefaults())
		require.Error(t, err)
		require.Empty(t, result.Configs)
		require.Zero(t, defaultsCalls)
		require.ErrorIs(t, fx.New(
			fx.NopLogger,
			app,
		).Err(), err)
	}
}

func TestEmptyDeclarations(t *testing.T) {
	for _, app := range []Composition{Declare(), Declare(
		fx.Options(),
	), DeclareModule(
		"empty",
	)} {
		result, err := app.Manifest()
		require.NoError(t, err)
		require.Empty(t, result.Configs)
		require.NoError(t, fx.New(
			fx.NopLogger,
			app,
		).Err())
	}
}

func TestDeclareModuleAppliesOpaqueInvoke(t *testing.T) {
	calls := 0
	module := DeclareModule(
		"service",

		fx.Invoke(
			func() { calls++ },
		),
	)

	_, err := Declare(
		module,
	).Manifest()
	require.NoError(t, err)
	require.Zero(t, calls)

	require.NoError(t, fx.New(
		fx.NopLogger,
		module,
	).Err())
	require.Equal(t, 1, calls)
}

func TestCompositionCopiesOptions(t *testing.T) {
	var original, replacement int

	invokes := []fx.Option{fx.Invoke(
		func() { original++ },
	)}
	options := []fx.Option{Provide[config]("server"), Declare(
		invokes...,
	)}
	module := DeclareModule(
		"service",

		options...,
	)

	invokes[0] = fx.Invoke(
		func() { replacement++ },
	)
	options[0] = Provide[config]("other")

	manifest, err := Declare(
		module,
	).Manifest()
	require.NoError(t, err)
	require.Len(t, manifest.Configs, 1)
	require.Equal(t, "server", manifest.Configs[0].InstanceName)

	var got config

	app := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(map[string]string{"SERVER_PORT": "42"})),
		module,

		fx.Populate(
			&got,
		),
	)
	require.NoError(t, app.Err())
	assert.Equal(t, 42, got.Port)
	assert.Equal(t, 1, original)
	assert.Zero(t, replacement)
}

func TestNamedCompositionInjectsBothInstances(t *testing.T) {
	module := DeclareModule(
		"server",

		ProvideNamed[config]("primary"),
		DeclareModule(
			"replica",

			ProvideNamed[config]("replica", confmaker.WithPrefix("READ_")),
		),
	)
	loaderOptions := Options(confmaker.WithEnv(map[string]string{"PRIMARY_PORT": "1", "READ_PORT": "2"}))

	isConsumed := false

	app := fx.New(
		fx.NopLogger,
		Module,
		loaderOptions,
		module,

		fx.Invoke(
			func(p struct {
				fx.In

				Primary config `name:"primary"`
				Replica config `name:"replica"`
			}) {
				isConsumed = true
				if p.Primary.Port != 1 || p.Replica.Port != 2 {
					t.Fatal(p)
				}
			},
		),
	)
	if app.Err() != nil || !isConsumed {
		t.Fatal(app.Err())
	}
}

func TestConcurrentCompositionReuse(t *testing.T) {
	var (
		reports []confmaker.LoadReport
		mu      sync.Mutex
	)

	loaderOptions := Options(
		confmaker.WithEnv(map[string]string{"SERVER_PORT": "1"}),
		confmaker.WithDiagnosticHandler(func(report confmaker.LoadReport) {
			mu.Lock()
			defer mu.Unlock()
			reports = append(reports, report)
		}),
	)
	option := Declare(
		Module,
		loaderOptions,
		DeclareModule(
			"server",

			Provide[config]("server"),
		),
	)
	var wg sync.WaitGroup

	errs := make(chan error, 4)
	for range 2 {
		wg.Go(func() {
			errs <- fx.New(
				fx.NopLogger,
				option,
			).Err()
		})
		wg.Go(func() {
			manifest, err := option.Manifest()
			if err == nil && len(manifest.Configs) != 1 {
				err = errors.New("expected one server declaration")
			}
			errs <- err
		})
	}
	wg.Wait()
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	require.Len(t, reports, 2)
	for _, report := range reports {
		require.Len(t, report.Configs, 1)
		require.Len(t, report.Configs[0].Variables, 1)
		require.Equal(t, "SERVER_PORT", report.Configs[0].Variables[0].Name)
	}
	first, second := reports[0], reports[1]
	first.Configs[0].Variables[0].Name = "changed"
	if second.Configs[0].Variables[0].Name == "changed" {
		t.Fatal("shared report")
	}
}

func TestNestedCompositionError(t *testing.T) {
	invalid := DeclareModule(
		"product",

		Provide[config]("server"),
		nil,
	)
	_, cause := invalid.Manifest()
	require.EqualError(t, cause, `module "product": nil option at index 1`)

	app := Declare(
		Module,
		DeclareModule(
			"api",

			Provide[defaultConfig]("first"),
			invalid,
		),
	)
	result, err := app.Manifest()
	require.ErrorIs(t, err, cause)
	require.EqualError(t, err, `module "api": module "product": nil option at index 1`)
	require.Empty(t, result.Configs)
	require.Empty(t, app.(*composition).registrations)

	require.ErrorIs(t, fx.New(
		fx.NopLogger,
		app,
	).Err(), cause)
}

func TestCompositionDecoratorScope(t *testing.T) {
	var child, sibling string

	scoped := Declare(
		DeclareModule(
			"parent",

			fx.Decorate(
				func(v string) string { return v + "/parent" },
			),
			DeclareModule(
				"child",

				fx.Invoke(
					func(v string) { child = v },
				),
			),
		),
		DeclareModule(
			"sibling",

			fx.Invoke(
				func(v string) { sibling = v },
			),
		),
	)
	manifest, err := scoped.Manifest()
	require.NoError(t, err)
	require.Empty(t, manifest.Configs)
	require.Empty(t, child)
	require.Empty(t, sibling)

	app := fx.New(
		fx.NopLogger,

		fx.Supply(
			"root",
		),
		scoped,
	)
	if app.Err() != nil || child != "root/parent" || sibling != "root" {
		t.Fatalf(
			"%v %s %s",
			app.Err(),
			child,
			sibling,
		)
	}
}

func TestCompositionLifecycle(t *testing.T) {
	tests := []struct {
		name          string
		isStartFailed bool
	}{
		{name: "success"},
		{name: "http start failure", isStartFailed: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var events []string

			hook := func(name string, isFailed bool) fx.Option {
				return fx.Invoke(
					func(lc fx.Lifecycle) {
						events = append(events, "invoke "+name)
						lc.Append(fx.Hook{
							OnStart: func(context.Context) error {
								events = append(events, "start "+name)
								if isFailed {
									return errors.New("http failed")
								}

								return nil
							},
							OnStop: func(context.Context) error {
								events = append(events, "stop "+name)

								return nil
							},
						})
					},
				)
			}
			app := fx.New(
				fx.NopLogger,
				Declare(
					fx.Module(
						"db",

						hook("db", false),
					),
					DeclareModule(
						"product",

						hook("product", false),
					),

					fx.Module(
						"http",

						hook("http", tt.isStartFailed),
					),
				),
			)
			require.NoError(t, app.Err())
			expected := []string{
				"invoke db", "invoke product", "invoke http",
				"start db", "start product", "start http",
			}
			err := app.Start(t.Context())
			if tt.isStartFailed {
				require.ErrorContains(t, err, "http failed")
			} else {
				require.NoError(t, err)
				require.NoError(t, app.Stop(t.Context()))
				expected = append(expected, "stop http")
			}
			require.Equal(t, append(expected, "stop product", "stop db"), events)
		})
	}
}

func BenchmarkComposition(b *testing.B) {
	registration := Provide[config]("server")
	options := Options(confmaker.WithEnv(map[string]string{"SERVER_PORT": "42"}))

	tests := []struct {
		name  string
		build func() fx.Option
	}{
		{
			name: "Native",
			build: func() fx.Option {
				return fx.Options(
					Module,
					options,

					fx.Module(
						"server",

						registration,
					),
				)
			},
		},
		{
			name: "Declare",
			build: func() fx.Option {
				return Declare(
					Module,
					options,

					DeclareModule(
						"server",

						registration,
					),
				)
			},
		},
	}

	for _, tt := range tests {
		b.Run("Compose/"+tt.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = tt.build()
			}
		})
		app := tt.build()
		b.Run("New/"+tt.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := fx.New(
					fx.NopLogger,
					app,
				).Err(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	app := Declare(
		DeclareModule(
			"server",

			registration,
		),
	)
	b.Run("Manifest", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := app.Manifest(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
