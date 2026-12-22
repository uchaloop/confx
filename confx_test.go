package confx

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

var loaderDefaultCalls atomic.Int32

type loaderConfig struct {
	Host string `env:"HOST,nonempty"`
}

type loaderOtherConfig struct {
	Port int `env:"PORT,required"`
}

type unnamedConfig struct {
	Host string `env:"HOST"`
}

type namedConfig struct {
	Host string `env:"HOST,nonempty"`
}

func (*loaderConfig) SetDefaults() { loaderDefaultCalls.Add(1) }

func TestProvideWithoutModuleFailsAppConstruction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		option fx.Option
	}{
		{
			name:   "with options",
			option: ProvideWithOptions[loaderConfig]("confxloader", confmaker.WithPrefix("CUSTOM_")),
		},
		{name: "unused", option: Provide[loaderConfig]("confxloader")},
		{
			name: "consumed",
			option: fx.Options(
				Provide[loaderConfig]("confxloader"),

				fx.Invoke(
					func(loaderConfig) {},
				),
			),
		},
		{name: "named", option: ProvideNamed[loaderConfig]("confxloader")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,
				tt.option,
			).Err()
			if err == nil || !strings.Contains(err.Error(), `config confx.loaderConfig requires a loader module`) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestModuleChecksAnUnusedConfig(t *testing.T) {
	t.Parallel()

	err := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(nil)),
		Provide[loaderConfig]("confxloader"),
	).Err()
	if err == nil ||
		!strings.Contains(err.Error(), `config "confxloader": required variable "CONFXLOADER_HOST" is not set`) {
		t.Fatalf("an unused config went unchecked: %v", err)
	}
}

func TestModuleReportsDeclaredFields(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXLOADER_HSOT": "typo",
		"CONFXOTHER_PORT":  "eighty",
	}

	err := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(env)),
		Provide[loaderConfig]("confxloader"),
		Provide[loaderOtherConfig]("confxother"),
		Provide[unnamedConfig](""),

		fx.Invoke(
			func(loaderConfig) {},
		),
	).Err()
	if err == nil {
		t.Fatal("expected app construction to fail")
	}

	for _, want := range []string{
		`config "confxloader": required variable "CONFXLOADER_HOST" is not set`,
		`config "confxother": variable "CONFXOTHER_PORT"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("report misses %q:\n%v", want, err)
		}
	}
}

func TestModuleReportDoesNotDependOnRegistrationOrder(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXOTHER_PORT": "eighty",
	}

	tests := [][]fx.Option{
		{
			Module,
			Options(confmaker.WithEnv(env)),
			Provide[loaderConfig]("confxloader"),
			Provide[loaderOtherConfig]("confxother"),
		},
		{
			fx.Invoke(
				func(loaderOtherConfig) {},
			),
			Provide[loaderOtherConfig]("confxother"),
			Provide[loaderConfig]("confxloader"),
			Module,
			Options(confmaker.WithEnv(env)),
		},
	}

	var reports []string

	for _, tt := range tests {
		err := fx.New(
			append([]fx.Option{fx.NopLogger}, tt...)...,
		).Err()
		if err == nil {
			t.Fatal("expected app construction to fail")
		}

		msg := err.Error()
		_, report, ok := strings.Cut(msg, `config "confxloader"`)
		if !ok || !strings.Contains(report, "CONFXLOADER_HOST") || !strings.Contains(report, "CONFXOTHER_PORT") {
			t.Fatalf("incomplete configuration report: %s", msg)
		}
		reports = append(reports, report)
	}

	if reports[0] != reports[1] {
		t.Fatalf("reports differ:\n%s\n---\n%s", reports[0], reports[1])
	}
}

func TestModuleLoadsOnceForEveryConsumer(t *testing.T) {
	loaderDefaultCalls.Store(0)

	var first, second loaderConfig

	err := fx.New(
		fx.NopLogger,

		fx.Invoke(
			func(cfg loaderConfig) { first = cfg },
		),
		Provide[loaderConfig]("confxloader"),
		Module,
		Options(confmaker.WithEnv(map[string]string{"CONFXLOADER_HOST": "db"})),

		fx.Invoke(
			func(cfg loaderConfig) { second = cfg },
		),
	).Err()
	require.NoError(t, err)
	assert.Equal(t, "db", first.Host)
	assert.Equal(t, "db", second.Host)
	assert.EqualValues(t, 1, loaderDefaultCalls.Load())
}

func TestDuplicateModuleFailsAppConstruction(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXLOADER_HOST": "db",
	}

	err := fx.New(
		fx.NopLogger,
		Module,
		Module,
		Options(confmaker.WithEnv(env)),
		Provide[loaderConfig]("confxloader"),
	).Err()
	if err == nil || !strings.Contains(err.Error(), "already provided") {
		t.Fatalf("expected duplicate provider error, got %v", err)
	}
}

func TestProvideNamedTagsInstance(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXDEFAULT_HOST":         "primary",
		"CONFXREPLICA_SERVICE_HOST": "replica",
		"CONFXCUSTOM_HOST":          "custom",
	}

	type configs struct {
		fx.In

		Primary namedConfig
		Replica namedConfig `name:"replica"`
		Custom  namedConfig `name:"custom"`
	}

	var got configs

	err := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(env)),
		Provide[namedConfig]("confxdefault"),
		ProvideNamed[namedConfig]("replica", confmaker.WithPrefix("CONFXREPLICA_SERVICE_")),
		ProvideNamed[namedConfig]("custom", confmaker.WithPrefix("CONFXCUSTOM_")),

		fx.Invoke(
			func(c configs) { got = c },
		),
	).Err()
	if err != nil {
		t.Fatal(err)
	}

	if got.Primary.Host != "primary" || got.Replica.Host != "replica" || got.Custom.Host != "custom" {
		t.Fatalf("instances crossed: %+v", got)
	}
}

func TestProvidePrefixOverridePreservesInstanceName(t *testing.T) {
	t.Parallel()

	var (
		got    namedConfig
		report confmaker.LoadReport
	)

	err := fx.New(
		fx.NopLogger,
		Module,
		Options(
			confmaker.WithEnv(map[string]string{"CUSTOM_HOST": "db"}),
			confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) { report = r }),
		),
		ProvideWithOptions[namedConfig]("primary", confmaker.WithPrefix("CUSTOM_")),

		fx.Populate(
			&got,
		),
	).Err()
	if err != nil || got.Host != "db" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if len(report.Configs) != 1 || report.Configs[0].InstanceName != "primary" ||
		len(report.Configs[0].Variables) != 1 || report.Configs[0].Variables[0].Name != "CUSTOM_HOST" {
		t.Fatalf("instance name or prefix lost: %+v", report)
	}
}

func TestProvideReusedAcrossAppsDoesNotShareValues(t *testing.T) {
	t.Parallel()

	option := Provide[loaderConfig]("confxloader")

	var first loaderConfig

	if err := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(map[string]string{"CONFXLOADER_HOST": "first"})),
		option,

		fx.Populate(
			&first,
		),
	).Err(); err != nil {
		t.Fatal(err)
	}

	var second loaderConfig

	if err := fx.New(
		fx.NopLogger,
		Module,
		Options(confmaker.WithEnv(map[string]string{"CONFXLOADER_HOST": "second"})),
		option,

		fx.Populate(
			&second,
		),
	).Err(); err != nil {
		t.Fatal(err)
	}

	if first.Host != "first" || second.Host != "second" {
		t.Fatalf("apps shared a value: %+v, %+v", first, second)
	}
}

func TestRegistrationLoadsBeforeDomainInvoke(t *testing.T) {
	t.Parallel()
	isInvoked := false
	app := fx.New(
		fx.NopLogger,

		fx.Module(
			"domain",

			Provide[namedConfig]("missing"),

			fx.Invoke(
				func() { isInvoked = true },
			),
		),

		Module,
		Options(confmaker.WithEnv(nil)),
	)
	require.ErrorContains(t, app.Err(), "MISSING_HOST")
	require.False(t, isInvoked)
}

func TestEarlyConsumerRequiresModule(t *testing.T) {
	t.Parallel()
	app := fx.New(
		fx.NopLogger,

		fx.Module(
			"consumer",

			fx.Invoke(
				func(namedConfig) { t.Error("unexpected configuration") },
			),
		),

		Provide[namedConfig](),
	)
	require.ErrorContains(t, app.Err(), "config confx.namedConfig requires a loader module")
}

func TestConcurrentNamedRegistrations(t *testing.T) {
	type configs struct {
		fx.In

		Primary namedConfig
		Replica namedConfig `name:"replica"`
	}
	shared := fx.Options(
		fx.NopLogger,

		Module,

		fx.Module(
			"primary",

			Provide[namedConfig]("primary"),
		),

		fx.Module(
			"replica",

			ProvideNamed[namedConfig]("replica"),
		),
	)
	for i := range 12 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			primary, replica := fmt.Sprintf("primary-%d", i), fmt.Sprintf("replica-%d", i)

			var got configs

			app := fx.New(
				shared,
				Options(confmaker.WithEnv(map[string]string{
					"PRIMARY_HOST": primary,
					"REPLICA_HOST": replica,
				})),

				fx.Invoke(
					func(c configs) { got = c },
				),
			)
			require.NoError(t, app.Err())
			require.Equal(t, primary, got.Primary.Host)
			require.Equal(t, replica, got.Replica.Host)
		})
	}
}

// BenchmarkModuleGraph measures fx.New with reusable registrations and optional consumers.
func BenchmarkModuleGraph(b *testing.B) {
	type config struct {
		Host string `env:"HOST,required"`
		Port int    `env:"PORT,required"`
	}

	tests := []struct {
		name       string
		isConsumed bool
	}{
		{name: "registered"},
		{name: "consumed", isConsumed: true},
	}

	for _, tt := range tests {
		for _, count := range []int{1, 10, 30, 100} {
			b.Run(fmt.Sprintf("%s/%d", tt.name, count), func(b *testing.B) {
				env := make(map[string]string, 2*count)
				opts := []fx.Option{fx.NopLogger, Module}
				for i := range count {
					name := fmt.Sprintf("db%d", i)
					env[fmt.Sprintf("DB%d_HOST", i)] = "localhost"
					env[fmt.Sprintf("DB%d_PORT", i)] = "5432"
					opts = append(opts, ProvideNamed[config](name))
					if tt.isConsumed {
						opts = append(opts, fx.Invoke(
							fx.Annotate(
								func(cfg config) {
									if cfg.Port != 5432 {
										b.Fatal("unexpected port")
									}
								},
								fx.ParamTags(fmt.Sprintf("name:%q", name)),
							),
						))
					}
				}
				opts = append(opts, Options(confmaker.WithEnv(env)))

				b.ReportAllocs()
				for b.Loop() {
					if err := fx.New(
						opts...,
					).Err(); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
