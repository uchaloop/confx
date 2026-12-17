package integration_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confcli"
	"github.com/uchaloop/confmaker/v3/confexport"
	"github.com/uchaloop/confx"
	"github.com/uchaloop/secret/v2"
	"go.uber.org/fx"
	"go.uber.org/fx/fxevent"
)

const privateDefault = "private-default"

type sharedConfig struct {
	Token string `env:"TOKEN,shared"`
}

type markedConfig struct {
	Token string `env:"TOKEN,shared,secret"`
}

type typedConfig struct {
	Token secret.Secret `env:"TOKEN,shared"`
}

type collectionConfig struct {
	Items []credential `env:"ITEMS"`
}

type credential struct {
	Token int `json:"token" env:"TOKEN,secret"`
}

type config struct {
	Token secret.Secret `env:"TOKEN,required"`
}

func (c *sharedConfig) SetDefaults() { c.Token = privateDefault }

func (c *markedConfig) SetDefaults() { c.Token = privateDefault }

func (c *typedConfig) SetDefaults() { c.Token = secret.New(privateDefault) }

func (c *collectionConfig) SetDefaults() { c.Items = []credential{{Token: 123456789}} }

func (c *config) SetDefaults() { c.Token = secret.New(privateDefault) }

func TestSecretInBothRegistrationModes(t *testing.T) {
	tests := []struct {
		name       string
		isExternal bool
	}{
		{name: "module"},
		{name: "external", isExternal: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				got    config
				report confmaker.LoadReport
			)

			calls := 0
			opts := []confmaker.LoaderOption{
				confmaker.WithEnv(map[string]string{"APP_TOKEN": "private-input"}),
				confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) {
					calls++
					report = r
				}),
			}
			options := []fx.Option{
				fx.NopLogger,

				fx.Populate(
					&got,
				),
			}
			if tt.isExternal {
				loader := confmaker.MakeLoader(opts...)
				handle := loader.Register[config]("app")
				manifest, err := loader.Manifest(confmaker.IncludeDefaults())
				if err != nil {
					t.Fatal(err)
				}
				variable := manifest.Configs[0].Variables[0]
				if !variable.Secret || variable.Default.State != confmaker.DefaultRedacted {
					t.Fatal("secret default not redacted")
				}
				var out bytes.Buffer

				if err := confexport.WriteJSON(&out, manifest); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out.String(), "private-") {
					t.Fatal("manifest disclosed secret")
				}
				options = append(options, confx.FromLoader(loader), confx.FromHandle(handle))
			} else {
				options = append(
					options,
					confx.Module,
					confx.Options(opts...),
					confx.Provide[config]("app"),
				)
			}
			if err := fx.New(
				options...,
			).Err(); err != nil {
				t.Fatal(err)
			}
			if got.Token.Reveal() != "private-input" {
				t.Fatal("secret not loaded")
			}
			if calls != 1 || report.State != confmaker.LoadSucceeded {
				t.Fatalf("diagnostic calls=%d state=%v", calls, report.State)
			}
			if len(report.Configs) != 1 {
				t.Fatalf("expected one registration, got %d", len(report.Configs))
			}
			registration := report.Configs[0]
			if registration.InstanceName != "app" || len(registration.Variables) != 1 {
				t.Fatalf("registration=%q variables=%d", registration.InstanceName, len(registration.Variables))
			}
			field := registration.Variables[0]
			if field.FieldPath != "Token" || field.Name != "APP_TOKEN" {
				t.Fatalf("field=%q key=%q", field.FieldPath, field.Name)
			}
			encoded, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "private-") {
				t.Fatal("report disclosed secret")
			}
		})
	}
}

func TestDescribeSecret(t *testing.T) {
	t.Setenv("APP_TOKEN", "private-input")
	module := confx.DeclareModule(
		"app",

		confx.Provide[config]("app"),

		fx.Invoke(
			func(config) { t.Fatal("description constructed Fx") },
		),
	)
	for _, format := range []string{"env", "markdown", "json"} {
		t.Run(format, func(t *testing.T) {
			var out bytes.Buffer

			isHandled, err := confcli.Describe(module, []string{"--describe=" + format}, &out)
			if err != nil || !isHandled || !strings.Contains(out.String(), "APP_TOKEN") ||
				strings.Contains(out.String(), "private-") {
				t.Fatalf("invalid %s description: handled=%v err=%v", format, isHandled, err)
			}
			if format == "json" {
				var document struct {
					Version int `json:"version"`
					Configs []struct {
						Variables []struct {
							Name     string `json:"name"`
							IsSecret bool   `json:"secret"`
						} `json:"variables"`
					} `json:"configs"`
				}

				if err := json.Unmarshal(out.Bytes(), &document); err != nil {
					t.Fatalf("decode description: %v", err)
				}
				if document.Version != 3 || len(document.Configs) != 1 || len(document.Configs[0].Variables) != 1 {
					t.Fatal("expected a v3 description with one config and one variable")
				}
				variable := document.Configs[0].Variables[0]
				if variable.Name != "APP_TOKEN" || !variable.IsSecret {
					t.Fatal("JSON description must mark APP_TOKEN as secret")
				}
			}
		})
	}
	result, err := confx.Declare(
		module,
	).Manifest(confmaker.IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	v := result.Configs[0].Variables[0]
	if !v.Secret || v.Default.State != confmaker.DefaultRedacted {
		t.Fatal("expected redacted default")
	}
}

func TestSharedSecretExports(t *testing.T) {
	shared := confmaker.WithSharedFields()
	sensitive := confx.ProvideWithOptions[markedConfig]("private", shared)
	plain := confx.ProvideWithOptions[sharedConfig]("", shared)
	typed := confx.ProvideWithOptions[typedConfig]("", shared)
	tests := []struct {
		name    string
		visible fx.Option
		other   fx.Option
		count   int
	}{
		{
			name:    "direct",
			visible: plain,
			other:   sensitive,
			count:   2,
		},
		{
			name:    "nested",
			visible: plain,
			other: confx.DeclareModule(
				"nested",

				sensitive,
			),
			count: 2,
		},
		{
			name:    "tagged",
			visible: sensitive,
			other: fx.Options(
				typed,
			),
			count: 1,
		},
		{
			name:    "typed",
			visible: typed,
			other: fx.Module(
				"private",

				sensitive,
			),
			count: 1,
		},
		{
			name:    "opaque parent",
			visible: typed,
			other: fx.Options(
				confx.Declare(
					sensitive,
				),
			),
			count: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := confx.Declare(
				tt.visible,
				tt.other,
			)
			manifest, err := app.Manifest(confmaker.IncludeDefaults())
			require.NoError(t, err)
			require.Len(t, manifest.Configs, tt.count)
			for _, registration := range manifest.Configs {
				require.Len(t, registration.Variables, 1)
				field := registration.Variables[0]
				require.Equal(t, "TOKEN", field.Name)
				require.True(t, field.Secret)
				require.Equal(t, confmaker.DefaultRedacted, field.Default.State)
			}
			for _, format := range []string{"env", "markdown", "json"} {
				var out bytes.Buffer

				args := []string{"--describe=" + format}
				isHandled, err := confcli.Describe(app, args, &out, confmaker.IncludeDefaults())
				require.NoError(t, err)
				require.True(t, isHandled)
				require.Contains(t, out.String(), "TOKEN")
				require.NotContains(t, out.String(), privateDefault)
			}
		})
	}
}

func TestSensitiveCollection(t *testing.T) {
	manifest, err := confx.Declare(
		confx.Provide[collectionConfig](),
	).Manifest(confmaker.IncludeDefaults())
	require.NoError(t, err)
	require.Len(t, manifest.Configs, 1)
	require.Len(t, manifest.Configs[0].Variables, 1)
	field := manifest.Configs[0].Variables[0]
	require.True(t, field.Secret)
	require.Equal(t, confmaker.DefaultRedacted, field.Default.State)

	tests := []struct {
		name       string
		isExternal bool
		isInvalid  bool
	}{
		{name: "module"},
		{name: "external", isExternal: true},
		{name: "module parse error", isInvalid: true},
		{name: "external parse error", isExternal: true, isInvalid: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				registration fx.Option
				got          collectionConfig
				report       confmaker.LoadReport
				logs         bytes.Buffer
			)

			input := `[{"token":987654321}]`
			if tt.isInvalid {
				input = `[{"token":"private-input"}]`
			}
			options := []confmaker.LoaderOption{
				confmaker.WithEnv(map[string]string{"ITEMS": input}),
				confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) { report = r }),
			}

			if tt.isExternal {
				loader := confmaker.MakeLoader(options...)
				registration = fx.Options(
					confx.FromLoader(loader),
					confx.FromHandle(loader.Register[collectionConfig]("")),
				)
			} else {
				registration = fx.Options(
					confx.Module,
					confx.Options(options...),
					confx.Provide[collectionConfig](),
				)
			}

			app := fx.New(
				registration,

				fx.WithLogger(
					func() fxevent.Logger { return &fxevent.ConsoleLogger{W: &logs} },
				),
				fx.Populate(
					&got,
				),
			)
			if tt.isInvalid {
				require.Error(t, app.Err())
				problems := confmaker.ConfigErrors(app.Err())
				require.Len(t, problems, 1)
				require.Equal(t, confmaker.ErrorParse, problems[0].Kind)
				require.NotContains(t, app.Err().Error(), "private-input")
			} else {
				require.NoError(t, app.Err())
				require.Equal(t, []credential{{Token: 987654321}}, got.Items)
			}
			require.Len(t, report.Configs, 1)
			data, err := json.Marshal(report)
			require.NoError(t, err)
			for _, value := range []string{"private-input", "987654321", "123456789"} {
				require.NotContains(t, string(data), value)
				require.NotContains(t, logs.String(), value)
			}
		})
	}
}
