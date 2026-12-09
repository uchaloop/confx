package confx

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

type loaderConfig struct {
	Host string `env:"HOST,nonempty"`
}

var loaderDefaultCalls atomic.Int32

func (*loaderConfig) SetDefaults() { loaderDefaultCalls.Add(1) }

type loaderOtherConfig struct {
	Port int `env:"PORT,required"`
}

type unnamedConfig struct {
	Host string `env:"HOST"`
}

type namedConfig struct {
	Host string `env:"HOST,nonempty"`
}

func TestProvideWithoutModuleFailsTheStart(t *testing.T) {
	t.Parallel()

	cases := map[string]fx.Option{
		"with options": ProvideWithOptions[loaderConfig]("confxloader", confmaker.WithPrefix("CUSTOM_")),
		"unused":       Provide[loaderConfig]("confxloader"),
		"consumed":     fx.Options(Provide[loaderConfig]("confxloader"), fx.Invoke(func(loaderConfig) {})),
		"named":        ProvideNamed[loaderConfig]("confxloader"),
	}

	for name, option := range cases {
		t.Run(name, func(t *testing.T) {
			err := fx.New(fx.NopLogger, option).Err()
			if err == nil || !strings.Contains(err.Error(), `config confx.loaderConfig requires a loader module`) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestModuleChecksAnUnusedConfig(t *testing.T) {
	t.Parallel()

	err := fx.New(fx.NopLogger, Module(confmaker.WithEnv(nil)), Provide[loaderConfig]("confxloader")).Err()
	if err == nil || !strings.Contains(err.Error(), `config "confxloader": required variable "CONFXLOADER_HOST" is not set`) {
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
		Module(confmaker.WithEnv(env)),
		Provide[loaderConfig]("confxloader"),
		Provide[loaderOtherConfig]("confxother"),
		Provide[unnamedConfig](""),
		fx.Invoke(func(loaderConfig) {}),
	).Err()
	if err == nil {
		t.Fatal("expected the start to fail")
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

	var reports []string
	for _, options := range [][]fx.Option{
		{Module(confmaker.WithEnv(env)), Provide[loaderConfig]("confxloader"), Provide[loaderOtherConfig]("confxother")},
		{
			fx.Invoke(func(loaderOtherConfig) {}),
			Provide[loaderOtherConfig]("confxother"),
			Provide[loaderConfig]("confxloader"),
			Module(confmaker.WithEnv(env)),
		},
	} {
		err := fx.New(append([]fx.Option{fx.NopLogger}, options...)...).Err()
		if err == nil {
			t.Fatal("expected the start to fail")
		}

		// Fx may wrap the report in context of its own; the report is the tail.
		msg := err.Error()
		_, report, found := strings.Cut(msg, `config "confxloader"`)
		if !found || !strings.Contains(report, "CONFXLOADER_HOST") || !strings.Contains(report, "CONFXOTHER_PORT") {
			t.Fatalf("incomplete configuration report: %s", msg)
		}
		reports = append(reports, report)
	}

	if reports[0] != reports[1] {
		t.Fatalf("reports differ:\n%s\n---\n%s", reports[0], reports[1])
	}
}

// Not parallel: it counts SetDefaults calls in a shared counter.
// Scenario: One registration is loaded once for two consumers
// Given Module receives HOST through WithEnv and the config implements SetDefaults
// When two consumers request the same registration
// Then both receive the supplied value and SetDefaults runs exactly once
func TestModuleLoadsOnceForEveryConsumer(t *testing.T) {
	loaderDefaultCalls.Store(0)

	var first, second loaderConfig
	err := fx.New(
		fx.NopLogger,
		fx.Invoke(func(cfg loaderConfig) { first = cfg }),
		Provide[loaderConfig]("confxloader"),
		Module(confmaker.WithEnv(map[string]string{"CONFXLOADER_HOST": "db"})),
		fx.Invoke(func(cfg loaderConfig) { second = cfg }),
	).Err()
	require.NoError(t, err)
	assert.Equal(t, "db", first.Host)
	assert.Equal(t, "db", second.Host)
	assert.EqualValues(t, 1, loaderDefaultCalls.Load())
}

func TestModuleRegisteredTwiceFailsTheStart(t *testing.T) {
	t.Parallel()

	env := map[string]string{
		"CONFXLOADER_HOST": "db",
	}

	err := fx.New(
		fx.NopLogger,
		Module(confmaker.WithEnv(env)),
		Module(confmaker.WithEnv(env)),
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
		Module(confmaker.WithEnv(env)),
		Provide[namedConfig]("confxdefault"),
		ProvideNamed[namedConfig]("replica", confmaker.WithPrefix("CONFXREPLICA_SERVICE_")),
		ProvideNamed[namedConfig]("custom", confmaker.WithPrefix("CONFXCUSTOM_")),
		fx.Invoke(func(c configs) { got = c }),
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

	var got namedConfig
	var report confmaker.LoadReport
	err := fx.New(
		fx.NopLogger,
		Module(confmaker.WithEnv(map[string]string{"CUSTOM_HOST": "db"}), confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) { report = r })),
		ProvideWithOptions[namedConfig]("primary", confmaker.WithPrefix("CUSTOM_")),
		fx.Populate(&got),
	).Err()
	if err != nil || got.Host != "db" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if len(report.Configs) != 1 || report.Configs[0].InstanceName != "primary" || report.Configs[0].Variables[0].Name != "CUSTOM_HOST" {
		t.Fatalf("instance name or prefix lost: %+v", report)
	}
}

func TestProvideReusedAcrossAppsDoesNotShareValues(t *testing.T) {
	t.Parallel()

	option := Provide[loaderConfig]("confxloader")

	var first loaderConfig
	firstEnv := confmaker.WithEnv(map[string]string{"CONFXLOADER_HOST": "first"})
	if err := fx.New(
		fx.NopLogger,
		Module(firstEnv),
		option,
		fx.Populate(&first),
	).Err(); err != nil {
		t.Fatal(err)
	}

	var second loaderConfig
	secondEnv := confmaker.WithEnv(map[string]string{"CONFXLOADER_HOST": "second"})
	if err := fx.New(
		fx.NopLogger,
		Module(secondEnv),
		option,
		fx.Populate(&second),
	).Err(); err != nil {
		t.Fatal(err)
	}

	if first.Host != "first" || second.Host != "second" {
		t.Fatalf("apps shared a value: %+v, %+v", first, second)
	}
}
