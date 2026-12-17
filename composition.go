package confx

import (
	"fmt"
	"slices"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confcli"
	"go.uber.org/fx"
)

// Composition supplies Fx options and describes their explicit configuration
// declarations offline. Pass it to fx.New or confcli.Describe.
//
// Manifest creates a fresh loader on each call without running Fx or loading ENV.
// It ignores [Options]. confmaker.IncludeDefaults may run user code.
// A composition can be reused concurrently. Shared callbacks and any state
// they capture must support concurrent use.
//
// Mark sensitive fields in each registration. Declarations hidden by native
// Fx wrappers cannot contribute to redaction of shared defaults.
type Composition interface {
	fx.Option
	confcli.ManifestSource
}

type optionBridge interface{ fx.Option }

type declaredOption struct {
	optionBridge
	register func(*confmaker.Loader)
	err      error
}

type composition struct {
	optionBridge
	registrations []func(*confmaker.Loader)
	err           error
}

// Declare groups options like fx.Options. Manifest sees direct [Provide],
// [ProvideWithOptions] and [ProvideNamed] registrations and nested compositions.
// Native fx.Options and fx.Module hide their contents from Manifest.
// A nil option or declaration error detected during composition discards all
// registrations. Both Manifest and fx.New report the error.
func Declare(opts ...fx.Option) Composition {
	return compose("", false, opts)
}

// DeclareModule preserves the scope of fx.Module and collects declarations
// using the same rules as Declare. Use it at each enclosing module boundary.
// Composition errors retain the enclosing module names and their original cause.
func DeclareModule(name string, opts ...fx.Option) Composition {
	return compose(name, true, opts)
}

func compose(name string, isScoped bool, opts []fx.Option) Composition {
	var registrations []func(*confmaker.Loader)

	for i, opt := range opts {
		var err error

		switch o := opt.(type) {
		case nil:
			err = fmt.Errorf("nil option at index %d", i)
		case declaredOption:
			err = o.err
			if err == nil {
				registrations = append(registrations, o.register)
			}
		case *composition:
			err = o.err
			if err == nil {
				registrations = append(registrations, o.registrations...)
			}
		}
		if err != nil {
			if isScoped {
				err = fmt.Errorf("module %q: %w", name, err)
			}

			return &composition{optionBridge: fx.Error(err), err: err}
		}
	}

	result := &composition{registrations: registrations}
	opts = slices.Clone(opts)
	if isScoped {
		result.optionBridge = fx.Module(
			name,

			opts...,
		)
	} else {
		result.optionBridge = fx.Options(
			opts...,
		)
	}

	return result
}

func (c *composition) Manifest(opts ...confmaker.ManifestOption) (confmaker.ManifestResult, error) {
	if c.err != nil {
		return confmaker.ManifestResult{}, c.err
	}
	loader := confmaker.MakeLoader()
	for _, register := range c.registrations {
		register(loader)
	}

	return loader.Manifest(opts...)
}
