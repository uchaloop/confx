package integration_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confexport"
	"github.com/uchaloop/confx"
	"github.com/uchaloop/secret/v2"
	"go.uber.org/fx"
)

type config struct {
	Token secret.Secret `env:"TOKEN,required"`
}

func (c *config) SetDefaults() { c.Token = secret.New("private-default") }

func TestSecretInBothRegistrationModes(t *testing.T) {
	for _, isExternal := range []bool{false, true} {
		name := "module"
		if isExternal {
			name = "external"
		}
		t.Run(name, func(t *testing.T) {
			var got config
			var report confmaker.LoadReport
			calls := 0
			opts := []confmaker.LoaderOption{
				confmaker.WithEnv(map[string]string{"APP_TOKEN": "private-input"}),
				confmaker.WithDiagnosticHandler(func(r confmaker.LoadReport) {
					calls++
					report = r
				}),
			}
			options := []fx.Option{fx.NopLogger, fx.Populate(&got)}
			if isExternal {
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
				options = append(options, confx.Module(opts...), confx.Provide[config]("app"))
			}
			if err := fx.New(options...).Err(); err != nil {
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

func TestHandleDescribeSecret(t *testing.T) {
	t.Setenv("APP_TOKEN", "private-input")
	module := confx.MakeModule("app", confx.Provide[config]("app"),
		confx.Runtime(fx.Invoke(func(config) { t.Fatal("description constructed Fx") })))
	for _, format := range []string{"env", "markdown", "json"} {
		t.Run(format, func(t *testing.T) {
			var out bytes.Buffer
			handled, err := confx.HandleDescribe([]string{"--describe=" + format}, &out, module)
			if err != nil || !handled || !strings.Contains(out.String(), "APP_TOKEN") || strings.Contains(out.String(), "private-") {
				t.Fatalf("invalid %s description: handled=%v err=%v", format, handled, err)
			}
			if format == "json" {
				var document struct {
					Version int `json:"version"`
					Configs []struct {
						Variables []struct {
							Name   string `json:"name"`
							Secret bool   `json:"secret"`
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
				if variable.Name != "APP_TOKEN" || !variable.Secret {
					t.Fatal("JSON description must mark APP_TOKEN as secret")
				}
			}
		})
	}
	result, err := confx.Manifest([]fx.Option{module}, confmaker.IncludeDefaults())
	if err != nil {
		t.Fatal(err)
	}
	v := result.Configs[0].Variables[0]
	if !v.Secret || v.Default.State != confmaker.DefaultRedacted {
		t.Fatal("expected redacted default")
	}
}
