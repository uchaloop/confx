package confx

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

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

func TestDiagnosticsBeforeFxStartup(t *testing.T) {
	for _, isExternal := range []bool{false, true} {
		for _, isValid := range []bool{false, true} {
			t.Run(fmt.Sprintf("external=%v/valid=%v", isExternal, isValid), func(t *testing.T) {
				var captured confmaker.LoadReport
				var loader *confmaker.Loader
				callbackCalls := 0
				env := make(map[string]string)
				if isValid {
					env["APP_HOST"] = "localhost"
				}
				options := []confmaker.LoaderOption{confmaker.WithEnv(env), confmaker.WithDiagnosticHandler(func(report confmaker.LoadReport) {
					callbackCalls++
					captured = report
					if loader != nil {
						require.Equal(t, report, loader.Report())
					}
				})}
				var registration, module fx.Option
				if isExternal {
					loader = confmaker.MakeLoader(options...)
					handle := loader.Register[externalConfig]("app")
					module, registration = FromLoader(loader), FromHandle(handle)
				} else {
					module, registration = Module(options...), Provide[externalConfig]("app")
				}
				app := fx.New(fx.NopLogger, module, registration)
				if (app.Err() == nil) != isValid || callbackCalls != 1 {
					t.Fatal(
						isExternal,
						isValid,
						app.Err(),
						callbackCalls,
					)
				}
				expectedStatus := confmaker.LoadFailed
				if isValid {
					expectedStatus = confmaker.LoadSucceeded
				}

				requireAppVariable(t, captured, expectedStatus, "Host", "APP_HOST")
			})
		}
	}
}

func TestDiagnosticsWhenFxDoesNotLoad(t *testing.T) {
	calls := 0
	app := fx.New(
		fx.NopLogger,
		Module(confmaker.WithDiagnosticHandler(func(confmaker.LoadReport) { calls++ })),
		Provide[externalConfig]("app"),
		Provide[externalConfig]("duplicate"),
	)
	require.ErrorContains(t, app.Err(), "already provided")
	require.ErrorContains(t, app.Err(), "confx.externalConfig")
	require.Zero(t, calls)
}

func TestModuleReuseHasIndependentReports(t *testing.T) {
	var reports []confmaker.LoadReport
	module := Module(confmaker.WithEnv(map[string]string{"APP_HOST": "local"}), confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) { reports = append(reports, r) }))
	provide := Provide[externalConfig]("app")
	for i := range 2 {
		if err := fx.New(fx.NopLogger, module, provide).Err(); err != nil {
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

var nextInstance atomic.Int32

type countedConfig struct{ Value int }

func (c *countedConfig) SetDefaults() { c.Value = int(nextInstance.Add(1)) }

func TestConcurrentModuleReuse(t *testing.T) {
	nextInstance.Store(0)
	opts := fx.Options(Module(), Provide[countedConfig]("x"))
	var wg sync.WaitGroup
	var values [2]int
	var errs [2]error
	for i := range values {
		wg.Go(func() {
			var got countedConfig
			app := fx.New(fx.NopLogger, opts, fx.Populate(&got))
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

var errDecode = errors.New("decoder failure")

type outcomeText string

func (*outcomeText) UnmarshalText(raw []byte) error {
	switch string(raw) {
	case "error":
		return errDecode
	case "panic":
		panic(errDecode)
	}
	return nil
}

type outcomeConfig struct {
	Value outcomeText `env:"VALUE"`
}

func TestDecoderDiagnosticCallback(t *testing.T) {
	for _, isExternal := range []bool{false, true} {
		for _, outcome := range []string{"success", "error", "panic"} {
			t.Run(fmt.Sprintf("external=%v/%s", isExternal, outcome), func(t *testing.T) {
				calls := 0
				var report confmaker.LoadReport
				opts := []confmaker.LoaderOption{
					confmaker.WithEnv(map[string]string{"APP_VALUE": outcome}),
					confmaker.WithDiagnosticHandler(func(value confmaker.LoadReport) {
						calls++
						report = value
					}),
				}
				options := fx.Options(Module(opts...), Provide[outcomeConfig]("app"))
				if isExternal {
					loader := confmaker.MakeLoader(opts...)
					options = fx.Options(FromLoader(loader), FromHandle(loader.Register[outcomeConfig]("app")))
				}

				var app *fx.App
				var recovered any
				func() {
					defer func() { recovered = recover() }()
					app = fx.New(fx.NopLogger, options)
				}()

				if outcome == "panic" {
					if recovered != errDecode || calls != 0 {
						t.Fatalf("panic=%v callbacks=%d", recovered, calls)
					}

					return
				}

				if recovered != nil || app == nil {
					t.Fatalf("unexpected panic: %v", recovered)
				}
				state := confmaker.LoadSucceeded
				if outcome == "error" {
					state = confmaker.LoadFailed
					if !errors.Is(app.Err(), errDecode) {
						t.Fatalf("lost backend error: %v", app.Err())
					}
				} else if app.Err() != nil {
					t.Fatal(app.Err())
				}

				require.Equal(t, 1, calls)
				requireAppVariable(t, report, state, "Value", "APP_VALUE")
				if outcome == "error" {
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
