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

// Scenario: The schema is available regardless of environment values or Fx startup
// Given a nested module declares an integer field for SERVER_PORT
// And SERVER_PORT has a nonnumeric value in the environment
// And the composition contains an Fx constructor and invocation marked as Runtime
// When the application requests Manifest
// Then the manifest includes the registration and SERVER_PORT without a decoding error
// And neither the Fx constructor nor the invocation runs
func TestNestedManifestRunsNoApplicationCode(t *testing.T) {
	t.Setenv("SERVER_PORT", "invalid")
	constructors, invokes, hooks, callbacks := 0, 0, 0, 0
	module := MakeModule(
		"parent",
		MakeModule("server", Provide[config]("server")),
		MakeModule("child",
			Provide[struct {
				Host string `env:"HOST,required"`
			}]("db"),
		),
		Runtime(fx.Provide(func() *privateValue {
			constructors++

			return &privateValue{}
		}),
			fx.Invoke(func(*privateValue) { invokes++ }),
			fx.Invoke(func(lc fx.Lifecycle) {
				lc.Append(fx.Hook{OnStart: func(context.Context) error {
					hooks++

					return nil
				}})
			})),
	)
	loader := Module(
		confmaker.WithEnv(map[string]string{
			"SERVER_PORT": "9090",
			"DB_HOST":     "localhost",
		}),
		confmaker.WithDiagnosticHandler(func(confmaker.LoadReport) { callbacks++ }),
	)

	manifest, err := Manifest([]fx.Option{module})
	require.NoError(t, err)
	require.Len(t, manifest.Configs, 2)
	assert.Zero(t, constructors+invokes+hooks+callbacks)
	server := manifest.Configs[1]
	assert.Equal(t, "server", server.InstanceName)
	require.Len(t, server.Variables, 1)
	assert.Equal(t, "SERVER_PORT", server.Variables[0].Name)

	var got config

	app := fx.New(fx.NopLogger, loader, module, fx.Populate(&got))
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
	module := MakeModule(
		"parent",
		fx.Provide(func() *privateValue { return &privateValue{} }, fx.Private),
		fx.Decorate(func(v scopeValue) scopeValue { return v + "/parent" }),
		fx.Invoke(func(v scopeValue, _ *privateValue) { inside = v }),
		MakeModule("child", fx.Invoke(func(v scopeValue, _ *privateValue) { child = v })),
	)

	app := fx.New(
		fx.NopLogger,
		fx.Supply(scopeValue("root")),
		module,
		fx.Invoke(func(v scopeValue) { outside = v }),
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
		fx.Supply(scopeValue("root")),
		module,
		fx.Invoke(func(*privateValue) {}),
	)
	require.ErrorContains(t, app.Err(), "missing type: *confx.privateValue")
}

func TestOpaqueFxWrapperHidesMetadata(t *testing.T) {
	module := fx.Module("opaque", Provide[config]("server"))

	manifest, err := Manifest([]fx.Option{module})
	if !errors.Is(err, ErrOpaqueOption) || len(manifest.Configs) != 0 {
		t.Fatalf("expected documented opaque boundary: %+v %v", manifest, err)
	}
}

type hostileOption struct{ fx.Option }

func (*hostileOption) String() string { panic("String must not run") }

// Scenario: An opaque option prevents a partial result
// Given an opaque Fx option follows a valid registration in the nested module child
// When the application requests Manifest with IncludeDefaults
// Then the error matches ErrOpaqueOption and identifies the path to the option in child
// And the manifest contains no registrations and SetDefaults never runs
func TestOpaqueOptionsRejectedBeforeDefaults(t *testing.T) {
	for _, opt := range []fx.Option{
		fx.Options(fx.Supply(1)),
		fx.Module("hidden", Provide[config]("hidden")),
		fx.Provide(func() int { return 1 }),
		&hostileOption{},
	} {
		defaultsCalls = 0
		module := MakeModule("parent", Provide[defaultConfig]("first"), MakeModule("child", opt))
		result, err := Manifest([]fx.Option{module}, confmaker.IncludeDefaults())
		require.ErrorIs(t, err, ErrOpaqueOption)
		assert.Contains(t, err.Error(), "child/options[0]")
		assert.Nil(t, result.Configs)
		assert.Zero(t, defaultsCalls)
	}
}

func TestInvalidCompositionOptions(t *testing.T) {
	var typedNil *moduleSpec
	loader := confmaker.MakeLoader()
	handle := loader.Register[config]("server")
	const standalone = "standalone loader or handle option"
	const insideRuntime = "configuration option inside Runtime at index 0"

	for _, tc := range []struct {
		name   string
		option fx.Option
		cause  string
	}{
		{"nil", nil, "nil option"}, {"typed nil", typedNil, "nil option"},
		{"zero module", &moduleSpec{}, "invalid module"},
		{"module", Module(), standalone}, {"external loader", FromLoader(loader), standalone},
		{"handle", FromHandle(handle), standalone}, {"named handle", FromHandleNamed(handle), standalone},
		{"runtime nil", Runtime(fx.Supply(1), nil), "nil Runtime option at index 1"},
		{"runtime typed nil", Runtime(typedNil), "nil Runtime option at index 0"},
		{"runtime zero module", Runtime(&moduleSpec{}), insideRuntime},
		{"runtime provide", Runtime(Provide[config]("server")), insideRuntime},
		{"runtime named", Runtime(ProvideNamed[config]("server")), insideRuntime},
		{"runtime child", Runtime(MakeModule("inner")), insideRuntime},
		{"runtime loader", Runtime(Module()), insideRuntime},
		{"runtime external loader", Runtime(FromLoader(loader)), insideRuntime},
		{"runtime nil loader", Runtime(FromLoader(nil)), insideRuntime},
		{"runtime handle", Runtime(FromHandle(handle)), insideRuntime},
		{"runtime named handle", Runtime(FromHandleNamed(handle)), insideRuntime},
		{"nested runtime", Runtime(Runtime(fx.Supply(1), nil)), "nil Runtime option at index 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module := MakeModule("child", Runtime(), tc.option)
			_, manifestErr := Manifest([]fx.Option{module})
			appErr := fx.New(fx.NopLogger, Module(), module).Err()

			for _, err := range []error{manifestErr, appErr} {
				require.ErrorContains(t, err, tc.cause)
				require.ErrorContains(t, err, "child/options[1]")
			}
		})
	}
}

func TestMakeModuleAppliesOpaqueInvoke(t *testing.T) {
	calls := 0
	module := MakeModule("service", fx.Invoke(func() { calls++ }))

	_, err := Manifest([]fx.Option{module})
	require.ErrorIs(t, err, ErrOpaqueOption)
	require.Zero(t, calls)

	require.NoError(t, fx.New(fx.NopLogger, module).Err())
	require.Equal(t, 1, calls)
}

func TestCompositionCopiesOptions(t *testing.T) {
	var original, replacement int
	invokes := []fx.Option{fx.Invoke(func() { original++ })}
	options := []fx.Option{Provide[config]("server"), Runtime(invokes...)}
	module := MakeModule("service", options...)

	invokes[0] = fx.Invoke(func() { replacement++ })
	options[0] = Provide[config]("other")

	manifest, err := Manifest([]fx.Option{module})
	require.NoError(t, err)
	require.Len(t, manifest.Configs, 1)
	require.Equal(t, "server", manifest.Configs[0].InstanceName)

	var got config
	app := fx.New(fx.NopLogger, Module(confmaker.WithEnv(map[string]string{"SERVER_PORT": "42"})), module, fx.Populate(&got))
	require.NoError(t, app.Err())
	assert.Equal(t, 42, got.Port)
	assert.Equal(t, 1, original)
	assert.Zero(t, replacement)
}

func TestNamedCompositionInjectsBothInstances(t *testing.T) {
	module := MakeModule("server",
		ProvideNamed[config]("primary"),
		MakeModule("replica",
			ProvideNamed[config]("replica", confmaker.WithPrefix("READ_")),
		),
	)
	loader := Module(confmaker.WithEnv(map[string]string{"PRIMARY_PORT": "1", "READ_PORT": "2"}))

	isConsumed := false

	app := fx.New(fx.NopLogger, loader, module, fx.Invoke(func(p struct {
		fx.In

		Primary config `name:"primary"`
		Replica config `name:"replica"`
	}) {
		isConsumed = true
		if p.Primary.Port != 1 || p.Replica.Port != 2 {
			t.Fatal(p)
		}
	}))
	if app.Err() != nil || !isConsumed {
		t.Fatal(app.Err())
	}
}

func TestConcurrentCompositionReuse(t *testing.T) {
	var reports []confmaker.LoadReport
	var mu sync.Mutex
	loader := Module(
		confmaker.WithEnv(map[string]string{"SERVER_PORT": "1"}),
		confmaker.WithDiagnosticHandler(func(report confmaker.LoadReport) {
			mu.Lock()
			defer mu.Unlock()
			reports = append(reports, report)
		}),
	)
	option := fx.Options(loader, MakeModule("server", Provide[config]("server")))
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { errs <- fx.New(fx.NopLogger, option).Err() })
	}
	wg.Wait()
	for range 2 {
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

func TestEmptyCompositionAndRuntimeScope(t *testing.T) {

	if app := fx.New(fx.NopLogger, Module()); app.Err() != nil {
		t.Fatal(app.Err())
	}
	var child, sibling string
	scoped := []fx.Option{MakeModule("parent",
		Runtime(fx.Decorate(func(v string) string { return v + "/parent" })),
		MakeModule("child", Runtime(fx.Invoke(func(v string) { child = v }))),
	), MakeModule("sibling", Runtime(fx.Invoke(func(v string) { sibling = v })))}
	manifest, err := Manifest(scoped)
	require.NoError(t, err)
	require.Empty(t, manifest.Configs)
	require.Empty(t, child)
	require.Empty(t, sibling)

	app := fx.New(fx.NopLogger, fx.Supply("root"), fx.Options(scoped...))
	if app.Err() != nil || child != "root/parent" || sibling != "root" {
		t.Fatalf(
			"%v %s %s",
			app.Err(),
			child,
			sibling,
		)
	}
}
