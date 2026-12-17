package confx

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uchaloop/confmaker/v3/confcli"
	"go.uber.org/fx"
)

type appFailWriter struct{ err error }

func (w appFailWriter) Write([]byte) (int, error) { return 0, w.err }

func TestDescribeContinuesWithoutArgs(t *testing.T) {
	var out bytes.Buffer

	isHandled, err := confcli.Describe(Declare(
		nil,
	), nil, &out)

	require.NoError(t, err)
	assert.False(t, isHandled)
	assert.Empty(t, out.String())
}

func TestDescribeHelpSkipsManifest(t *testing.T) {
	var out bytes.Buffer

	isHandled, err := confcli.Describe(Declare(
		nil,
	), []string{"--help"}, &out)

	require.NoError(t, err)
	assert.True(t, isHandled)
	assert.Contains(t, out.String(), "describe")
}

func TestDescribeFormats(t *testing.T) {
	for _, format := range []string{"env", "markdown", "json"} {
		t.Run(format, func(t *testing.T) {
			defaultsCalls = 0
			module := DeclareModule(
				"server",

				Provide[defaultConfig]("server"),

				fx.Invoke(
					func() { t.Fatal("description constructed Fx") },
				),
			)
			var out bytes.Buffer

			isHandled, err := confcli.Describe(module, []string{"--describe=" + format}, &out)

			require.NoError(t, err)
			assert.True(t, isHandled)
			assert.Zero(t, defaultsCalls)
			switch format {
			case "env":
				assert.Contains(t, out.String(), "\n# SERVER_PORT=\n")
			case "markdown":
				assert.Contains(t, out.String(), "\n| `SERVER_PORT` | `Port` | `int` |")
			case "json":
				var doc struct {
					Configs []struct {
						Variables []struct {
							Name string `json:"name"`
						} `json:"variables"`
					} `json:"configs"`
				}

				require.NoError(t, json.Unmarshal(out.Bytes(), &doc))
				require.Len(t, doc.Configs, 1)
				require.Len(t, doc.Configs[0].Variables, 1)
				assert.Equal(t, "SERVER_PORT", doc.Configs[0].Variables[0].Name)
			}
		})
	}
}

func TestDescribeRejectsInvalidArgs(t *testing.T) {
	for _, arg := range []string{"--describe=invalid", "--unknown", "unexpected"} {
		t.Run(arg, func(t *testing.T) {
			defaultsCalls = 0
			var out bytes.Buffer

			module := DeclareModule(
				"server",

				Provide[defaultConfig]("server"),

				fx.Invoke(
					func() { t.Fatal("invalid request constructed Fx") },
				),
			)

			isHandled, err := confcli.Describe(module, []string{arg}, &out)

			require.Error(t, err)
			assert.False(t, isHandled)
			assert.Empty(t, out.String())
			assert.Zero(t, defaultsCalls)
		})
	}
}

func TestDescribeWriterError(t *testing.T) {
	for _, arg := range []string{"-help", "-describe=json"} {
		t.Run(arg, func(t *testing.T) {
			errOutput := errors.New("output unavailable")
			isHandled, err := confcli.Describe(Declare(), []string{arg}, appFailWriter{err: errOutput})

			require.ErrorIs(t, err, errOutput)
			assert.False(t, isHandled)
		})
	}
}

func TestDescribeDiscardWriter(t *testing.T) {
	for _, arg := range []string{"--help", "--describe=json"} {
		t.Run(arg, func(t *testing.T) {
			isHandled, err := confcli.Describe(Declare(
				Provide[config]("server"),
			), []string{arg}, io.Discard)

			require.NoError(t, err)
			assert.True(t, isHandled)
		})
	}
}

func TestDescribePropagatesManifestError(t *testing.T) {
	var out bytes.Buffer

	isHandled, err := confcli.Describe(Declare(
		nil,
	), []string{"--describe=json"}, &out)
	require.ErrorContains(t, err, "nil option")
	assert.False(t, isHandled)
	assert.Empty(t, out.String())
}
