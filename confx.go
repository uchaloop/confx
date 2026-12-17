package confx

import (
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

const registrarGroup = `group:"confx_registrars"`

type registrationMode uint8

const (
	providedConfigs registrationMode = iota
	externalHandles
)

var (
	// ErrLoaderIsNil means FromLoader was called without a loader.
	ErrLoaderIsNil = errors.New("loader is nil")
	// ErrHandleIsNil means a handle adapter was called without a handle.
	ErrHandleIsNil = errors.New("handle is nil")
)

// Module loads the configs registered by [Provide], [ProvideWithOptions] and [ProvideNamed] through
// one confmaker.Loader per application, configured by [Options]. Loading happens once
// during fx.New, when a constructor or invocation requests a config. Every
// registration is checked, including unused configs. Loading errors reach
// fx.App.Err and prevent startup, regardless of registration order.
//
// Include exactly one Module or FromLoader. Module also checks its options
// when no configs are registered.
var Module = makeModule(
	fx.Provide(
		makeRegistry,
	),
)

type registrar struct {
	mode     registrationMode
	register func(*registry) error
}

type registry struct {
	loader  *confmaker.Loader
	handles map[*handleKey]any
}

type handleKey struct{ _ byte }

type params struct {
	fx.In

	Options    []confmaker.LoaderOption `optional:"true"`
	Registrars []registrar              `group:"confx_registrars"`
}

type registryParams struct {
	fx.In

	Registry *registry `optional:"true"`
}

func makeRegistry(p params) (*registry, error) {
	return buildRegistry(confmaker.MakeLoader(p.Options...), p.Registrars, providedConfigs)
}

func makeModule(provider fx.Option) fx.Option {
	return fx.Module(
		"confx",

		provider,

		fx.Invoke(
			func(r *registry) error { return r.loader.Load() },
		),
	)
}

// Options supplies one ordered set of loader options for [Module]. It copies
// the slice. Callbacks may be shared by applications reusing the same option.
// Alternatively, supply or provide []confmaker.LoaderOption directly through Fx.
// Loader options must not depend on configs loaded by this module.
func Options(opts ...confmaker.LoaderOption) fx.Option {
	return fx.Supply(
		slices.Clone(opts),
	)
}

// FromLoader uses an existing loader instead of Module. A nil loader produces
// [ErrLoaderIsNil] in fx.App.Err. Use only FromHandle or
// FromHandleNamed with it; Provide registrations are rejected before loading.
// Load runs during fx.New, even without config consumers.
// A previously loaded loader retains its result and refuses new registrations.
// Include exactly one Module or FromLoader per app. Sharing an external loader
// across apps shares its values and one-shot load state.
func FromLoader(loader *confmaker.Loader) fx.Option {
	if loader == nil {
		return fx.Error(ErrLoaderIsNil)
	}

	return makeModule(
		fx.Provide(
			fx.Annotate(
				func(registrars []registrar) (*registry, error) {
					return buildRegistry(loader, registrars, externalHandles)
				},
				fx.ParamTags(registrarGroup),
			),
		),
	)
}

func buildRegistry(loader *confmaker.Loader, registrars []registrar, mode registrationMode) (*registry, error) {
	r := &registry{
		loader:  loader,
		handles: make(map[*handleKey]any, len(registrars)),
	}

	for _, registration := range registrars {
		if registration.mode != mode {
			return nil, errors.New("do not mix registration modes; use providers or handles consistently")
		}
	}

	var errs []error

	for _, registration := range registrars {
		if err := registration.register(r); err != nil {
			errs = append(errs, err)
		}
	}

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	return r, nil
}

// Provide registers a config and provides it without an Fx tag. Zero or one
// instance name is accepted. An omitted or empty name reads base ENV keys.
// Use [ProvideWithOptions] for registration options.
// See [Module] for loading semantics.
func Provide[T any](names ...string) fx.Option {
	if len(names) > 1 {
		return invalidDeclaration(errors.New("at most one instance name is allowed"))
	}

	var name string

	if len(names) == 1 {
		name = names[0]
	}

	return provide[T](name, nil, "")
}

// ProvideWithOptions registers an untagged config with typed confmaker options.
// An empty name registers the unnamed instance. WithPrefix overrides ENV lookup without changing identity.
func ProvideWithOptions[T any](name string, opts ...confmaker.ConfigOption) fx.Option {
	return provide[T](name, opts, "")
}

// ProvideNamed registers a config with a nonempty instance name and supplies it
// with the Fx tag name:"<name>". The name supplies the default ENV prefix.
// WithPrefix overrides that prefix while preserving the Fx tag.
// See [Module] for loading semantics.
func ProvideNamed[T any](name string, opts ...confmaker.ConfigOption) fx.Option {
	if len(name) == 0 {
		return invalidDeclaration(errors.New("an instance name is required"))
	}

	return provide[T](name, opts, fmt.Sprintf("name:%q", name))
}

func invalidDeclaration(err error) fx.Option {
	return declaredOption{optionBridge: fx.Error(err), err: err}
}

func provide[T any](name string, opts []confmaker.ConfigOption, tag string) fx.Option {
	opts = slices.Clone(opts)

	return declaredOption{
		optionBridge: provideHandleValue(
			tag,
			providedConfigs,
			func(loader *confmaker.Loader) (*confmaker.Handle[T], error) {
				handle := loader.Register[T](name, opts...)
				if !handle.BelongsTo(loader) {
					if _, err := handle.Value(); err != nil {
						return nil, err
					}
				}

				return handle, nil
			},
		),
		register: func(loader *confmaker.Loader) { loader.Register[T](name, opts...) },
	}
}

func ensureLoaded[T any](p registryParams) error {
	if p.Registry == nil {
		return fmt.Errorf("config %s requires a loader module", reflect.TypeFor[T]())
	}

	return p.Registry.loader.Load()
}

func provideHandleValue[T any](
	tag string,
	mode registrationMode,
	bind func(*confmaker.Loader) (*confmaker.Handle[T], error),
) fx.Option {
	key := new(handleKey)
	registration := registrar{
		mode: mode,
		register: func(r *registry) error {
			handle, err := bind(r.loader)
			if err != nil {
				return err
			}
			r.handles[key] = handle

			return nil
		},
	}

	return fx.Options(
		fx.Supply(
			fx.Annotate(
				registration,
				fx.ResultTags(registrarGroup),
			),
		),

		fx.Provide(
			fx.Annotate(
				func(p registryParams) (T, error) {
					if err := ensureLoaded[T](p); err != nil {
						var zero T

						return zero, err
					}

					return p.Registry.handles[key].(*confmaker.Handle[T]).Value()
				},
				fx.ResultTags(tag),
			),
		),

		fx.Invoke(
			ensureLoaded[T],
		),
	)
}

// FromHandle provides an existing registration as an untagged T. FromLoader
// must reference its owner. No second registration is made. Nil, zero and foreign
// handles fail app construction before loading the application's configs.
// A nil handle produces [ErrHandleIsNil] in fx.App.Err. A rejected late
// registration preserves [confmaker.ErrRegisteredAfterLoad].
func FromHandle[T any](handle *confmaker.Handle[T]) fx.Option {
	return fromHandle(handle, false)
}

// FromHandleNamed provides an existing registration with its nonempty registration name
// as the Fx name tag. WithPrefix does not affect this name.
// The ownership and error guarantees of [FromHandle] apply.
func FromHandleNamed[T any](handle *confmaker.Handle[T]) fx.Option {
	return fromHandle(handle, true)
}

func fromHandle[T any](handle *confmaker.Handle[T], isNamed bool) fx.Option {
	if handle == nil {
		return fx.Error(ErrHandleIsNil)
	}

	tag := ""
	if isNamed {
		name := handle.Name()
		if len(name) == 0 {
			err := errors.New("an instance name is required; use FromHandle for an unnamed registration")

			return fx.Error(handleAdapterError(handle, err))
		}
		tag = fmt.Sprintf("name:%q", name)
	}

	return provideHandleValue(tag, externalHandles, func(loader *confmaker.Loader) (*confmaker.Handle[T], error) {
		if !handle.BelongsTo(loader) {
			err := fmt.Errorf("config handle %q is not registered with the supplied loader", handle.Name())

			return nil, handleAdapterError(handle, err)
		}

		return handle, nil
	})
}

func handleAdapterError[T any](handle *confmaker.Handle[T], fallback error) error {
	if _, err := handle.Value(); err == confmaker.ErrRegisteredAfterLoad {
		return err
	}

	return fallback
}
