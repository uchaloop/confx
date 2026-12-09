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

// Scenario: Manifest skips default evaluation by default
// Given the server registration sets Port through SetDefaults
// When the application requests Manifest without options
// Then the schema is built successfully without calling SetDefaults
func TestManifestSkipsDefaults(t *testing.T) {
	defaultsCalls = 0
	result, err := Manifest([]fx.Option{Provide[defaultConfig]("server")})

	require.NoError(t, err)
	require.Len(t, result.Configs, 1)
	assert.Zero(t, defaultsCalls)
}

// Scenario: IncludeDefaults includes the computed value
// Given SetDefaults sets Port to 8080 for the only registration, server
// When the application requests Manifest with IncludeDefaults
// Then SetDefaults runs once
// And the description of SERVER_PORT shows the default as the text 8080
func TestManifestIncludesExplicitDefaults(t *testing.T) {
	defaultsCalls = 0
	result, err := Manifest([]fx.Option{Provide[defaultConfig]("server")}, confmaker.IncludeDefaults())

	require.NoError(t, err)
	assert.Equal(t, 1, defaultsCalls)
	require.Len(t, result.Configs, 1)
	vars := result.Configs[0].Variables
	require.Len(t, vars, 1)
	assert.Equal(t, "SERVER_PORT", vars[0].Name)
	assert.Equal(t, "8080", vars[0].Default.Text)
}

// Scenario: An empty composition produces an empty manifest
// Given the module list is empty
// When the application requests Manifest
// Then the call succeeds with zero registrations
func TestManifestEmptyComposition(t *testing.T) {
	result, err := Manifest(nil)

	require.NoError(t, err)
	assert.Empty(t, result.Configs)
}

// Scenario: Named instances retain their effective environment keys
// Given primary and replica each declare a PORT field
// And replica uses the prefix READ_
// When the application requests Manifest
// Then the manifest lists primary with PRIMARY_PORT and replica with READ_PORT
func TestManifestNamedRegistrations(t *testing.T) {
	modules := []fx.Option{MakeModule("server", ProvideNamed[config]("primary"), MakeModule("child", ProvideNamed[config]("replica", confmaker.WithPrefix("READ_"))))}
	result, err := Manifest(modules)

	require.NoError(t, err)
	require.Len(t, result.Configs, 2)
	keys := make(map[string]string)
	for _, cfg := range result.Configs {
		require.Len(t, cfg.Variables, 1)
		keys[cfg.InstanceName] = cfg.Variables[0].Name
	}
	assert.Equal(t, map[string]string{"primary": "PRIMARY_PORT", "replica": "READ_PORT"}, keys)
}

// Scenario: Declaring a registration twice returns an error
// Given the caller supplies the same module twice, registering the same type and name
// When the application requests Manifest
// Then the call returns a duplicate registration error
func TestManifestDuplicateRegistration(t *testing.T) {
	module := MakeModule("server", ProvideNamed[config]("primary"))
	_, err := Manifest([]fx.Option{module, module})

	problem, ok := errors.AsType[*confmaker.ConfigError](err)
	require.True(t, ok, "expected a configuration error, got %v", err)
	assert.Equal(t, confmaker.ErrorConflict, problem.Kind)
	assert.Equal(t, "primary", problem.InstanceName)
}

// Scenario: A declaration can be described independently of the application's loader options
// Given the server module contains a valid configuration declaration
// When the application requests Manifest for that module
// Then the description is built successfully
// And a separate Fx build with the same module and an invalid nil loader option returns an error
func TestManifestDoesNotValidateLoadOnlyOptions(t *testing.T) {
	modules := []fx.Option{MakeModule("server", Provide[config]("server"))}
	_, err := Manifest(modules)
	require.NoError(t, err)

	app := fx.New(fx.NopLogger, Module(nil), fx.Options(modules...))
	require.Error(t, app.Err())
}
