package confx

import (
	"io"

	"github.com/uchaloop/confmaker/v3"
	"github.com/uchaloop/confmaker/v3/confcli"
	"go.uber.org/fx"
)

// Manifest describes the configuration registrations in modules without
// constructing Fx or loading ENV. Pass confmaker.IncludeDefaults to evaluate
// defaults; user defaults and renderers may perform I/O. Use [MakeModule] for
// nested declarations and [Runtime] for service-only options. Manifest checks
// the entire option tree before evaluating defaults. An opaque option outside
// Runtime returns [ErrOpaqueOption] with its path and no partial manifest.
// A successful description does not validate the Fx graph or load-only options.
func Manifest(modules []fx.Option, opts ...confmaker.ManifestOption) (confmaker.ManifestResult, error) {
	var declarations []func(*confmaker.Loader)

	if err := inspectOptions(
		modules,
		"root",
		true,
		&declarations,
	); err != nil {
		return confmaker.ManifestResult{}, err
	}

	loader := confmaker.MakeLoader()
	for _, register := range declarations {
		register(loader)
	}

	return loader.Manifest(opts...)
}

// HandleDescribe handles help and configuration descriptions before fx.New.
// It returns false, nil when startup should continue. A nil writer discards output.
func HandleDescribe(args []string, writer io.Writer, modules ...fx.Option) (bool, error) {
	if writer == nil {
		writer = io.Discard
	}

	return confcli.Describe(moduleList(modules), args, writer)
}

type moduleList []fx.Option

func (modules moduleList) Manifest(opts ...confmaker.ManifestOption) (confmaker.ManifestResult, error) {
	return Manifest(modules, opts...)
}
