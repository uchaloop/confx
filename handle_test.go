package confx

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

type externalConfig struct {
	Host string `env:"HOST,nonempty"`
}
type externalJob struct {
	Workers int `env:"WORKERS"`
}

func TestExternalLoaderRegistrations(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"PRIMARY_HOST": "primary", "READ_HOST": "replica", "JOB_WORKERS": "3"}))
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
		fx.Invoke(func(p params) { got = p }),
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

	for _, tc := range []struct {
		name   string
		option fx.Option
		want   string
	}{
		{"missing loader", FromHandle(handle), "requires a loader module"},
		{"duplicate module", fx.Options(Module(), FromLoader(loader)), "already provided"},
		{"duplicate loader", fx.Options(FromLoader(loader), FromLoader(loader)), "already provided"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fx.New(fx.NopLogger, tc.option).Err()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestExternalLoaderValidatesUnusedRegistration(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	loader.Register[externalConfig]("unused")

	err := fx.New(fx.NopLogger, FromLoader(loader)).Err()
	if err == nil || !strings.Contains(err.Error(), "UNUSED_HOST") {
		t.Fatalf("expected UNUSED_HOST error, got %v", err)
	}
}

func TestLoadedExternalLoaderRejectsProvide(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	if err := loader.Load(); err != nil {
		t.Fatal(err)
	}

	err := fx.New(fx.NopLogger, FromLoader(loader), Provide[externalConfig]("late")).Err()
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
	for _, tc := range []struct {
		name   string
		option fx.Option
		tag    string
	}{
		{"FromHandle", FromHandle(handle), ""},
		{"FromHandleNamed", FromHandleNamed(handle), `name:"app"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got externalConfig
			app := fx.New(fx.NopLogger, FromLoader(loader), tc.option, fx.Populate(fx.Annotate(&got, fx.ParamTags(tc.tag))))
			if err := app.Err(); err != nil || got.Host != "database" {
				t.Fatalf("host=%q error=%v", got.Host, err)
			}
		})
	}
}

func TestMixedModesDoNotChangeExternalLoader(t *testing.T) {
	for _, isReversed := range []bool{false, true} {
		loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
		handle := loader.Register[externalJob]("job")
		before, err := loader.Manifest()
		if err != nil {
			t.Fatal(err)
		}

		opts := []fx.Option{FromLoader(loader), Provide[externalConfig]("service"), FromHandle(handle)}
		if isReversed {
			opts[0], opts[2] = opts[2], opts[0]
		}
		app := fx.New(append([]fx.Option{fx.NopLogger}, opts...)...)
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
		retry := fx.New(fx.NopLogger, FromLoader(loader), FromHandle(handle))
		if err := retry.Err(); err != nil {
			t.Fatalf("retry: %v", err)
		}
	}
}

func TestModuleRejectsExternalHandles(t *testing.T) {
	loader := confmaker.MakeLoader(confmaker.WithEnv(nil))
	handle := loader.Register[externalJob]("job")
	app := fx.New(fx.NopLogger, Module(), FromHandle(handle))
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
	app := fx.New(fx.NopLogger, FromLoader(loader), FromHandleNamed(handle))
	if err := app.Err(); err == nil || !strings.Contains(err.Error(), "an instance name is required") {
		t.Fatalf("FromHandleNamed: expected a missing name error, got %v", err)
	}
	if _, err := handle.Value(); !errors.Is(err, confmaker.ErrNotLoaded) {
		t.Fatalf("handle after rejected named adapter: %v", err)
	}
	var got externalConfig
	app = fx.New(fx.NopLogger, FromLoader(loader), FromHandle(handle), fx.Populate(&got))
	if err := app.Err(); err != nil || got.Host != "database" {
		t.Fatalf("FromHandle: host=%q error=%v", got.Host, err)
	}
}

func TestExternalHandleOwnership(t *testing.T) {
	owner := confmaker.MakeLoader(confmaker.WithEnv(nil))
	unnamed := owner.Register[externalJob]("")
	named := owner.Register[externalJob]("job")

	for _, tc := range []struct {
		name   string
		option fx.Option
	}{
		{"zero", FromHandle(new(confmaker.Handle[externalJob]))},
		{"foreign unnamed", FromHandle(unnamed)},
		{"foreign named", FromHandleNamed(named)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fx.New(fx.NopLogger, FromLoader(confmaker.MakeLoader()), tc.option).Err()
			if err == nil || errors.Is(err, confmaker.ErrNotLoaded) || !strings.Contains(err.Error(), "not registered with the supplied loader") {
				t.Fatalf("ownership error: %v", err)
			}
		})
	}
	if err := owner.Load(); err != nil {
		t.Fatalf("load original owner: %v", err)
	}
}

func TestNilAdapterErrors(t *testing.T) {
	for _, test := range []struct {
		name   string
		option fx.Option
		want   error
	}{
		{name: "loader", option: FromLoader(nil), want: ErrLoaderIsNil},
		{name: "handle", option: FromHandle[externalJob](nil), want: ErrHandleIsNil},
		{name: "named handle", option: FromHandleNamed[externalJob](nil), want: ErrHandleIsNil},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := fx.New(fx.NopLogger, test.option).Err()
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

type cancelingText string

var cancelDecode context.CancelFunc

func (*cancelingText) UnmarshalText([]byte) error {
	cancelDecode()
	return nil
}

func TestExternalHandlePreservesCanceledLoad(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cancelDecode = cancel
	t.Cleanup(func() { cancelDecode = nil })

	type config struct {
		Value cancelingText `env:"VALUE"`
	}
	loader := confmaker.MakeLoader(confmaker.WithEnv(map[string]string{"JOB_VALUE": "start"}))
	handle := loader.Register[config]("job")
	if err := loader.LoadContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		option fx.Option
	}{
		{"FromHandle", FromHandle(handle)},
		{"FromHandleNamed", FromHandleNamed(handle)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fx.New(fx.NopLogger, FromLoader(loader), tc.option).Err()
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
	for _, test := range []struct {
		name  string
		adapt func(*confmaker.Handle[externalJob]) fx.Option
	}{
		{"FromHandle", FromHandle[externalJob]},
		{"FromHandleNamed", FromHandleNamed[externalJob]},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := fx.New(fx.NopLogger, FromLoader(loader), test.adapt(handle)).Err()
			if !errors.Is(err, confmaker.ErrRegisteredAfterLoad) {
				t.Fatalf("expected ErrRegisteredAfterLoad, got %v", err)
			}
		})
	}
}
