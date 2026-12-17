package confx

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

var cancelDecode context.CancelFunc

type externalConfig struct {
	Host string `env:"HOST,nonempty"`
}

type externalJob struct {
	Workers int `env:"WORKERS"`
}

type wrappedRegistrationConfig struct{}

type cancelText string

func (*cancelText) UnmarshalText([]byte) error {
	cancelDecode()

	return nil
}

func (wrappedRegistrationConfig) Validate() error {
	return fmt.Errorf("validation: %w", confmaker.ErrRegisteredAfterLoad)
}

func TestExternalLoaderRegistrations(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{
		"PRIMARY_HOST": "primary",
		"READ_HOST":    "replica",
		"JOB_WORKERS":  "3",
	}))
	primary := loader.Register[externalConfig]("primary")
	replica := loader.Register[externalConfig]("replica", confmaker.WithPrefix("READ_"))
	job := loader.Register[externalJob]("job")
	before, err := loader.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if len(before.Configs) != 3 {
		t.Fatalf("initial registrations: %v", before.Configs)
	}
	if _, err := primary.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
		t.Fatal(err)
	}
	type params struct {
		fx.In
		Primary externalConfig
		Replica externalConfig `name:"replica"`
		Job     externalJob
	}
	var got params

	app := fx.New(
		fx.NopLogger,
		FromHandleNamed(replica),
		FromHandle(job),
		FromLoader(loader),
		FromHandle(primary),

		fx.Invoke(
			func(p params) { got = p },
		),
	)
	if err := app.Err(); err != nil {
		t.Fatal(err)
	}
	if got.Primary.Host != "primary" || got.Replica.Host != "replica" || got.Job.Workers != 3 {
		t.Fatalf("values: %+v", got)
	}
	manifest, err := loader.Manifest()
	if err != nil || !reflect.DeepEqual(manifest, before) {
		t.Fatalf("manifest: %v, %v", manifest, err)
	}
}

func TestExternalLoaderFailures(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	handle := loader.Register[externalJob]("job")

	tests := []struct {
		name   string
		option fx.Option
		want   string
	}{
		{name: "missing loader", option: FromHandle(handle), want: "requires a loader module"},
		{
			name: "duplicate module",
			option: fx.Options(
				Module,
				FromLoader(loader),
			),
			want: "already provided",
		},
		{
			name: "duplicate loader",
			option: fx.Options(
				FromLoader(loader),
				FromLoader(loader),
			),
			want: "already provided",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,
				tt.option,
			).Err()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected %q, got %v", tt.want, err)
			}
		})
	}
}

func TestExternalLoaderValidatesUnusedRegistration(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	loader.Register[externalConfig]("unused")

	err := fx.New(
		fx.NopLogger,
		FromLoader(loader),
	).Err()
	if err == nil || !strings.Contains(err.Error(), "UNUSED_HOST") {
		t.Fatalf("expected UNUSED_HOST error, got %v", err)
	}
}

func TestLoadedExternalLoaderRejectsProvide(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	err := fx.New(
		fx.NopLogger,
		FromLoader(loader),
		Provide[externalConfig]("late"),
	).Err()
	if err == nil || !strings.Contains(err.Error(), "do not mix registration modes") {
		t.Fatalf("mode error: %v", err)
	}
}

func TestExternalLoaderAlreadyLoaded(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"APP_HOST": "database"}))
	handle := loader.Register[externalConfig]("app")
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		option fx.Option
		tag    string
	}{
		{name: "FromHandle", option: FromHandle(handle)},
		{name: "FromHandleNamed", option: FromHandleNamed(handle), tag: `name:"app"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got externalConfig

			app := fx.New(
				fx.NopLogger,
				FromLoader(loader),
				tt.option,

				fx.Populate(
					fx.Annotate(
						&got,
						fx.ParamTags(tt.tag),
					),
				),
			)
			if err := app.Err(); err != nil || got.Host != "database" {
				t.Fatalf("host=%q error=%v", got.Host, err)
			}
		})
	}
}

func TestMixedModesDoNotChangeExternalLoader(t *testing.T) {
	tests := []struct {
		name       string
		isReversed bool
	}{
		{name: "loader first"},
		{name: "handle first", isReversed: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
			handle := loader.Register[externalJob]("job")
			before, err := loader.Manifest()
			if err != nil {
				t.Fatal(err)
			}

			opts := []fx.Option{FromLoader(loader), Provide[externalConfig]("service"), FromHandle(handle)}
			if tt.isReversed {
				opts[0], opts[2] = opts[2], opts[0]
			}
			app := fx.New(
				append([]fx.Option{fx.NopLogger}, opts...)...,
			)
			if app.Err() == nil || !strings.Contains(app.Err().Error(), "do not mix registration modes") {
				t.Fatalf("mode error: %v", app.Err())
			}
			manifest, err := loader.Manifest()
			if err != nil || !reflect.DeepEqual(manifest, before) {
				t.Fatalf("loader mutated: %v %v", manifest, err)
			}
			if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
				t.Fatalf("loader ran: %v", err)
			}
			retry := fx.New(
				fx.NopLogger,
				FromLoader(loader),
				FromHandle(handle),
			)
			if err := retry.Err(); err != nil {
				t.Fatalf("retry: %v", err)
			}
		})
	}
}

func TestModuleRejectsExternalHandles(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	handle := loader.Register[externalJob]("job")
	app := fx.New(
		fx.NopLogger,
		Module,
		FromHandle(handle),
	)
	if app.Err() == nil || !strings.Contains(app.Err().Error(), "do not mix registration modes") {
		t.Fatalf("mode error: %v", app.Err())
	}
	if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
		t.Fatal(err)
	}
}

func TestUnnamedHandleAdapters(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"HOST": "database"}))
	handle := loader.Register[externalConfig]("")
	app := fx.New(
		fx.NopLogger,
		FromLoader(loader),
		FromHandleNamed(handle),
	)
	if err := app.Err(); err == nil || !strings.Contains(err.Error(), "an instance name is required") {
		t.Fatalf("FromHandleNamed: expected a missing name error, got %v", err)
	}
	if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
		t.Fatalf("handle after rejected named adapter: %v", err)
	}
	var got externalConfig

	app = fx.New(
		fx.NopLogger,
		FromLoader(loader),
		FromHandle(handle),

		fx.Populate(
			&got,
		),
	)
	if err := app.Err(); err != nil || got.Host != "database" {
		t.Fatalf("FromHandle: host=%q error=%v", got.Host, err)
	}
}

func TestExternalHandleOwnership(t *testing.T) {
	owner := confmaker.MakeLoader(confmaker.WithEnv(nil))
	unnamed := owner.Register[externalJob]("")
	named := owner.Register[externalJob]("job")

	tests := []struct {
		name   string
		option fx.Option
	}{
		{name: "zero", option: FromHandle(new(confmaker.Handle[externalJob]))},
		{name: "foreign unnamed", option: FromHandle(unnamed)},
		{name: "foreign named", option: FromHandleNamed(named)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,
				FromLoader(confmaker.MakeLoader()),
				tt.option,
			).Err()
			if err == nil || errors.Is(err, confmaker.ErrNotLoaded) ||
				!strings.Contains(err.Error(), "not registered with the supplied loader") {
				t.Fatalf("ownership error: %v", err)
			}
		})
	}
	if err := owner.Load(); err != nil {
		t.Fatalf("load original owner: %v", err)
	}
}

func TestNilAdapterErrors(t *testing.T) {
	tests := []struct {
		name   string
		option fx.Option
		want   error
	}{
		{name: "loader", option: FromLoader(nil), want: ErrLoaderIsNil},
		{name: "handle", option: FromHandle[externalJob](nil), want: ErrHandleIsNil},
		{name: "named handle", option: FromHandleNamed[externalJob](nil), want: ErrHandleIsNil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,
				tt.option,
			).Err()
			if !errors.Is(err, tt.want) {
				t.Fatalf("expected %v, got %v", tt.want, err)
			}
		})
	}
}

func TestExternalHandlePreservesCanceledLoad(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancelDecode = cancel
	t.Cleanup(func() { cancelDecode = nil })

	type config struct {
		Value cancelText `env:"VALUE"`
	}
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"JOB_VALUE": "start"}))
	handle := loader.Register[config]("job")
	if err := loader.LoadContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		option fx.Option
	}{
		{name: "FromHandle", option: FromHandle(handle)},
		{name: "FromHandleNamed", option: FromHandleNamed(handle)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,
				FromLoader(loader),
				tt.option,
			).Err()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Fx lost the external load error: %v", err)
			}
		})
	}
}

func TestHandleAdaptersPreserveLateRegistrationError(t *testing.T) {
	loader := confmaker.MakeLoader()
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}
	handle := loader.Register[externalJob]("job")
	tests := []struct {
		name  string
		adapt func(*confmaker.Handle[externalJob]) fx.Option
	}{
		{name: "FromHandle", adapt: FromHandle[externalJob]},
		{name: "FromHandleNamed", adapt: FromHandleNamed[externalJob]},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,
				FromLoader(loader),
				tt.adapt(handle),
			).Err()
			if !errors.Is(err, confmaker.ErrRegisteredAfterLoad) {
				t.Fatalf("expected ErrRegisteredAfterLoad, got %v", err)
			}
		})
	}
}

func TestForeignHandleWithWrappedRegistrationError(t *testing.T) {
	owner := confmaker.MakeLoader(confmaker.WithEnv(nil))
	handle := owner.Register[wrappedRegistrationConfig]("app")
	if err := owner.Load(); !errors.Is(err, confmaker.ErrRegisteredAfterLoad) {
		t.Fatalf("expected a wrapped validation error, got %v", err)
	}

	tests := []struct {
		name  string
		adapt func(*confmaker.Handle[wrappedRegistrationConfig]) fx.Option
	}{
		{name: "untagged", adapt: FromHandle[wrappedRegistrationConfig]},
		{name: "named", adapt: FromHandleNamed[wrappedRegistrationConfig]},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := fx.New(
				fx.NopLogger,

				FromLoader(confmaker.MakeLoader()),
				tt.adapt(handle),
			).Err()
			if err == nil || errors.Is(err, confmaker.ErrRegisteredAfterLoad) ||
				!strings.Contains(err.Error(), "not registered with the supplied loader") {
				t.Fatalf("expected handle ownership error, got %v", err)
			}
		})
	}
}

func TestConcurrentExternalRegistrations(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{
		"PRIMARY_HOST": "primary",
		"REPLICA_HOST": "replica",
	}))
	shared := fx.Options(
		fx.NopLogger,

		FromLoader(loader),
		FromHandle(loader.Register[externalConfig]("primary")),
		FromHandleNamed(loader.Register[externalConfig]("replica")),
	)
	for i := range 12 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()

			var primary, replica externalConfig

			app := fx.New(
				shared,

				fx.Populate(
					&primary,

					fx.Annotate(
						&replica,
						fx.ParamTags(`name:"replica"`),
					),
				),
			)
			if err := app.Err(); err != nil {
				t.Fatal(err)
			}
			if primary.Host != "primary" || replica.Host != "replica" {
				t.Fatalf("unexpected hosts: %q, %q", primary.Host, replica.Host)
			}
		})
	}
}
