package confx

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3"
	"go.uber.org/fx"
)

var defaultsCalls int

type defaultConfig struct {
	Port int `env:"PORT"`
}

func (c *defaultConfig) SetDefaults() {
	defaultsCalls++
	c.Port = 8080
}

func TestManifestSkipsDefaults(t *testing.T) {
	defaultsCalls = 0
	result, err := Declare(
		Provide[defaultConfig]("server"),
	).Manifest()

	require.NoError(t, err)
	require.Len(t, result.Configs, 1)
	assert.Zero(t, defaultsCalls)
}

func TestManifestIncludesExplicitDefaults(t *testing.T) {
	defaultsCalls = 0
	result, err := Declare(
		Provide[defaultConfig]("server"),
	).Manifest(confmaker.IncludeDefaults())

	require.NoError(t, err)
	assert.Equal(t, 1, defaultsCalls)
	require.Len(t, result.Configs, 1)
	vars := result.Configs[0].Variables
	require.Len(t, vars, 1)
	assert.Equal(t, "SERVER_PORT", vars[0].Name)
	assert.Equal(t, "8080", vars[0].Default.Text)
}

func TestManifestEmptyComposition(t *testing.T) {
	result, err := Declare().Manifest()

	require.NoError(t, err)
	assert.Empty(t, result.Configs)
}

func TestManifestNamedRegistrations(t *testing.T) {
	result, err := Declare(
		DeclareModule(
			"server",

			ProvideNamed[config]("primary"),
			DeclareModule(
				"child",

				ProvideNamed[config]("replica", confmaker.WithPrefix("READ_")),
			),
		),
	).Manifest()

	require.NoError(t, err)
	require.Len(t, result.Configs, 2)
	keys := make(map[string]string)
	for _, cfg := range result.Configs {
		require.Len(t, cfg.Variables, 1)
		keys[cfg.InstanceName] = cfg.Variables[0].Name
	}
	assert.Equal(t, map[string]string{"primary": "PRIMARY_PORT", "replica": "READ_PORT"}, keys)
}

func TestManifestDuplicateRegistration(t *testing.T) {
	module := DeclareModule(
		"server",

		ProvideNamed[config]("primary"),
	)
	_, err := Declare(
		module,
		module,
	).Manifest()

	problem, ok := errors.AsType[*confmaker.ConfigError](err)
	require.True(t, ok, "expected a configuration error, got %v", err)
	assert.Equal(t, confmaker.ErrorConflict, problem.Kind)
	assert.Equal(t, "primary", problem.InstanceName)
}

func TestManifestDoesNotValidateLoadOnlyOptions(t *testing.T) {
	modules := []fx.Option{DeclareModule(
		"server",

		Provide[config]("server"),
	)}
	_, err := Declare(
		modules...,
	).Manifest()
	require.NoError(t, err)

	app := fx.New(
		fx.NopLogger,
		Module,
		Options(nil),

		fx.Options(
			modules...,
		),
	)
	require.Error(t, app.Err())
}
