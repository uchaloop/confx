package confx

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confcli"
	"go.uber.org/fx"
)

var errDecode = errors.New("decoder failure")

var nextInstance atomic.Int32

type countedConfig struct{ Value int }

type outcomeText string

type outcomeConfig struct {
	Value outcomeText `env:"VALUE"`
}

func (c *countedConfig) SetDefaults() { c.Value = int(nextInstance.Add(1)) }

func (*outcomeText) UnmarshalText(raw []byte) error {
	switch string(raw) {
	case "error":
		return errDecode
	case "panic":
		panic(errDecode)
	}

	return nil
}

func TestDiagnosticsBeforeFxStartup(t *testing.T) {
	tests := []struct {
		name       string
		isExternal bool
		isValid    bool
	}{
		{name: "internal invalid"},
		{name: "internal valid", isValid: true},
		{name: "external invalid", isExternal: true},
		{name: "external valid", isExternal: true, isValid: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				captured confmaker.LoadReport
				loader   *confmaker.Loader
			)

			callbackCalls := 0
			env := make(map[string]string)
			if tt.isValid {
				env["APP_HOST"] = "localhost"
			}
			options := []confmaker.LoaderOption{
				confmaker.WithEnv(env),
				confmaker.WithDiagnosticHandler(func(report confmaker.LoadReport) {
					callbackCalls++
					captured = report
					if loader != nil {
						require.Equal(t, report, loader.Report())
					}
				}),
			}
			var registration, module fx.Option

			if tt.isExternal {
				loader = confmaker.MakeLoader(options...)
				handle := loader.Register[externalConfig]("app")
				module, registration = FromLoader(loader), FromHandle(handle)
			} else {
				module, registration = fx.Options(
					Module,
					Options(options...),
				), Provide[externalConfig]("app")
			}
			app := fx.New(
				fx.NopLogger,
				module,
				registration,
			)
			if (app.Err() == nil) != tt.isValid || callbackCalls != 1 {
				t.Fatal(
					tt.isExternal,
					tt.isValid,
					app.Err(),
					callbackCalls,
				)
			}
			expectedStatus := confmaker.LoadFailed
			if tt.isValid {
				expectedStatus = confmaker.LoadSucceeded
			}

			requireAppVariable(t, captured, expectedStatus, "Host", "APP_HOST")
		})
	}

}

func TestDiagnosticsWhenFxDoesNotLoad(t *testing.T) {
	calls := 0
	app := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithDiagnosticHandler(func(confmaker.LoadReport) { calls++ })),
		Provide[externalConfig]("app"),
		Provide[externalConfig]("duplicate"),
	)
	require.ErrorContains(t, app.Err(), "already provided")
	require.ErrorContains(t, app.Err(), "confx.externalConfig")
	require.Zero(t, calls)
}

func TestModuleReuseHasIndependentReports(t *testing.T) {
	var reports []confmaker.LoadReport

	loaderOptions := Options(
		confmaker.WithEnv(map[string]string{"APP_HOST": "local"}),
		confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) { reports = append(reports, r) }),
	)
	provide := Provide[externalConfig]("app")
	for i := range 2 {
		if err := fx.New(
			fx.NopLogger,
			Module,
			loaderOptions,
			provide,
		).Err(); err != nil {
			t.Fatal(err)
		}
		require.Len(t, reports, i+1)
		requireAppVariable(t, reports[i], confmaker.LoadSucceeded, "Host", "APP_HOST")
	}
	reports[0].Configs[0].Variables[0].Name = "changed"
	if reports[1].Configs[0].Variables[0].Name != "APP_HOST" {
		t.Fatal("shared reports")
	}
}

func TestConcurrentModuleReuse(t *testing.T) {
	nextInstance.Store(0)
	opts := fx.Options(
		Module,
		Provide[countedConfig]("x"),
	)
	var (
		wg     sync.WaitGroup
		values [2]int
		errs   [2]error
	)

	for i := range values {
		wg.Go(func() {
			var got countedConfig

			app := fx.New(
				fx.NopLogger,
				opts,

				fx.Populate(
					&got,
				),
			)
			errs[i] = app.Err()
			values[i] = got.Value
		})
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
	require.Equal(t, int32(2), nextInstance.Load())
	require.ElementsMatch(t, []int{1, 2}, values[:])
}

func TestDecoderDiagnosticCallback(t *testing.T) {
	tests := []struct {
		name       string
		isExternal bool
	}{
		{name: "internal"},
		{name: "external", isExternal: true},
	}
	inputs := []struct {
		value     string
		isPanic   bool
		isInvalid bool
	}{
		{value: "success"},
		{value: "error", isInvalid: true},
		{value: "panic", isPanic: true},
	}

	for _, tt := range tests {
		for _, input := range inputs {
			t.Run(tt.name+"/"+input.value, func(t *testing.T) {
				calls := 0
				var report confmaker.LoadReport

				opts := []confmaker.LoaderOption{
					confmaker.WithEnv(map[string]string{"APP_VALUE": input.value}),
					confmaker.WithDiagnosticHandler(func(value confmaker.LoadReport) {
						calls++
						report = value
					}),
				}
				options := fx.Options(
					Module,
					Options(opts...),
					Provide[outcomeConfig]("app"),
				)
				if tt.isExternal {
					loader := confmaker.MakeLoader(opts...)
					options = fx.Options(
						FromLoader(loader),
						FromHandle(loader.Register[outcomeConfig]("app")),
					)
				}

				var (
					app       *fx.App
					recovered any
				)

				func() {
					defer func() { recovered = recover() }()
					app = fx.New(
						fx.NopLogger,
						options,
					)
				}()

				if input.isPanic {
					if recovered != errDecode || calls != 0 {
						t.Fatalf("panic=%v callbacks=%d", recovered, calls)
					}

					return
				}

				if recovered != nil || app == nil {
					t.Fatalf("unexpected panic: %v", recovered)
				}
				state := confmaker.LoadSucceeded
				if input.isInvalid {
					state = confmaker.LoadFailed
					if !errors.Is(app.Err(), errDecode) {
						t.Fatalf("lost backend error: %v", app.Err())
					}
				} else if app.Err() != nil {
					t.Fatal(app.Err())
				}

				require.Equal(t, 1, calls)
				requireAppVariable(t, report, state, "Value", "APP_VALUE")
				if input.isInvalid {
					require.Len(t, report.Problems, 1)
					problem := report.Problems[0]
					require.Equal(t, "app", problem.InstanceName)
					require.Equal(t, "Value", problem.FieldPath)
					require.Equal(t, "APP_VALUE", problem.VariableName)
				} else {
					require.Empty(t, report.Problems)
				}
			})
		}
	}
}

func requireAppVariable(t *testing.T, report confmaker.LoadReport, state confmaker.LoadState, field, key string) {
	t.Helper()
	require.Equal(t, state, report.State)
	require.Len(t, report.Configs, 1)
	cfg := report.Configs[0]
	require.Equal(t, "app", cfg.InstanceName)
	require.Len(t, cfg.Variables, 1)
	require.Equal(t, field, cfg.Variables[0].FieldPath)
	require.Equal(t, key, cfg.Variables[0].Name)
}

func TestLoaderOptionsIsolation(t *testing.T) {
	shared := fx.Options(
		fx.NopLogger,

		Module,
		Provide[externalConfig]("app"),
	)

	for i := range 12 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			want := fmt.Sprintf("host-%d", i)
			opts := []confmaker.LoaderOption{confmaker.WithEnv(map[string]string{"APP_HOST": want})}

			var source fx.Option

			switch i % 3 {
			case 0:
				source = Options(opts...)
				opts[0] = nil
			case 1:
				source = fx.Supply(
					opts,
				)
			case 2:
				source = fx.Provide(
					func() []confmaker.LoaderOption { return opts },
				)
			}

			var got externalConfig

			app := fx.New(
				shared,
				source,

				fx.Populate(
					&got,
				),
			)
			require.NoError(t, app.Err())
			require.Equal(t, want, got.Host)
		})
	}
}

func TestLoaderOptionsGraph(t *testing.T) {
	tests := []struct {
		name    string
		options fx.Option
		want    string
	}{
		{
			name: "duplicate",
			options: fx.Options(
				Options(),
				Options(),
			),
			want: "already provided",
		},
		{
			name: "duplicate native slice",
			options: fx.Options(
				Options(),

				fx.Supply(
					[]confmaker.LoaderOption{},
				),
			),
			want: "already provided",
		},
		{
			name: "configuration cycle",
			options: fx.Provide(
				func(externalConfig) []confmaker.LoaderOption { return nil },
			),
			want: "cycle",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fx.New(
				fx.NopLogger,

				Module,
				tt.options,
				Provide[externalConfig]("app"),
			)
			require.ErrorContains(t, app.Err(), tt.want)
		})
	}
}

func TestLoaderOptionsDescription(t *testing.T) {
	calls := 0
	opts := Options(confmaker.WithDiagnosticHandler(func(confmaker.LoadReport) { calls++ }))
	declaration := Provide[externalConfig]("app")

	manifest, err := Declare(
		opts,
		declaration,
	).Manifest()
	require.NoError(t, err)
	require.Len(t, manifest.Configs, 1)
	isHandled, err := confcli.Describe(Declare(
		opts,
		declaration,
	), []string{"--describe=json"}, io.Discard)
	require.NoError(t, err)
	require.True(t, isHandled)
	require.Zero(t, calls)

	app := fx.New(
		fx.NopLogger,

		Module,
		opts,
	)
	require.NoError(t, app.Err())
	require.Equal(t, 1, calls)
}
