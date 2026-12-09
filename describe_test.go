package confx

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
)

type appFailWriter struct{ err error }

func (w appFailWriter) Write([]byte) (int, error) { return 0, w.err }

// Scenario: The application can continue startup when no arguments are supplied
// Given the caller supplies an Fx option that cannot be represented in a manifest
// When the caller invokes HandleDescribe without arguments
// Then it returns false with no error and produces no output
func TestHandleDescribeContinuesWithoutArgs(t *testing.T) {
	var out bytes.Buffer
	handled, err := HandleDescribe(nil, &out, fx.Module("opaque"))

	require.NoError(t, err)
	assert.False(t, handled)
	assert.Empty(t, out.String())
}

// Scenario: Help is available even when the modules cannot be described
// Given the caller supplies an Fx option that cannot be represented in a manifest
// When the caller requests --help
// Then it returns true with no error
// And the help text describes the describe flag
func TestHandleDescribeHelpSkipsManifest(t *testing.T) {
	var out bytes.Buffer
	handled, err := HandleDescribe([]string{"--help"}, &out, fx.Module("opaque"))

	require.NoError(t, err)
	assert.True(t, handled)
	assert.Contains(t, out.String(), "describe")
}

// Scenario Outline: Describe the schema in the selected format
// Given the server registration has a Port field with key SERVER_PORT and a default supplied by SetDefaults
// When the caller requests --describe=<format>
// Then it returns true with no error
// And the output contains <representation>
// And neither SetDefaults nor the application's runtime components run
func TestHandleDescribeFormats(t *testing.T) {
	for _, format := range []string{"env", "markdown", "json"} {
		t.Run(format, func(t *testing.T) {
			defaultsCalls = 0
			module := MakeModule("server", Provide[defaultConfig]("server"), Runtime(fx.Invoke(func() { t.Fatal("description constructed Fx") })))
			var out bytes.Buffer

			handled, err := HandleDescribe([]string{"--describe=" + format}, &out, module)

			require.NoError(t, err)
			assert.True(t, handled)
			assert.Zero(t, defaultsCalls)
			switch format {
			case "env":
				assert.Contains(t, out.String(), "\n# SERVER_PORT=\n")
			case "markdown":
				assert.Contains(t, out.String(), "\n| `SERVER_PORT` | `Port` | `int` |")
			case "json":
				var doc struct {
					Configs []struct{ Variables []struct{ Name string } }
				}
				require.NoError(t, json.Unmarshal(out.Bytes(), &doc))
				require.Len(t, doc.Configs, 1)
				require.Len(t, doc.Configs[0].Variables, 1)
				assert.Equal(t, "SERVER_PORT", doc.Configs[0].Variables[0].Name)
			}
		})
	}
}

// Scenario Outline: An invalid argument produces an error before any output
// Given the application declares a configuration
// When the caller supplies <argument>
// Then it returns false with an error and produces no output
func TestHandleDescribeRejectsInvalidArgs(t *testing.T) {
	for _, arg := range []string{"--describe=invalid", "--unknown", "unexpected"} {
		t.Run(arg, func(t *testing.T) {
			defaultsCalls = 0
			var out bytes.Buffer
			module := MakeModule("server", Provide[defaultConfig]("server"), Runtime(fx.Invoke(func() { t.Fatal("invalid request constructed Fx") })))

			handled, err := HandleDescribe([]string{arg}, &out, module)

			require.Error(t, err)
			assert.False(t, handled)
			assert.Empty(t, out.String())
			assert.Zero(t, defaultsCalls)
		})
	}
}

// Scenario Outline: The caller can identify a write error
// Given the output writer returns a known write error
// When the caller requests <mode>
// Then it returns false and errors.Is matches the write error
func TestHandleDescribeWriterError(t *testing.T) {
	for _, arg := range []string{"-help", "-describe=json"} {
		t.Run(arg, func(t *testing.T) {
			cause := errors.New("output unavailable")
			handled, err := HandleDescribe([]string{arg}, appFailWriter{err: cause})

			require.ErrorIs(t, err, cause)
			assert.False(t, handled)
		})
	}
}

// Scenario Outline: A request can be handled without an output writer
// Given the output writer is nil and the composition is valid
// When the caller requests <mode>
// Then it returns true with no error
func TestHandleDescribeNilWriter(t *testing.T) {
	for _, arg := range []string{"--help", "--describe=json"} {
		t.Run(arg, func(t *testing.T) {
			handled, err := HandleDescribe([]string{arg}, nil, Provide[config]("server"))

			require.NoError(t, err)
			assert.True(t, handled)
		})
	}
}

// Scenario: The CLI receives composition errors
// Given an opaque fx.Module hides a registration
// When the caller requests --describe=json
// Then it returns false and the error matches ErrOpaqueOption
// And the output is empty
func TestHandleDescribePropagatesManifestError(t *testing.T) {
	module := fx.Module("opaque", Provide[config]("server"))
	var out bytes.Buffer

	handled, err := HandleDescribe([]string{"--describe=json"}, &out, module)

	require.ErrorIs(t, err, ErrOpaqueOption)
	assert.False(t, handled)
	assert.Empty(t, out.String())
}
