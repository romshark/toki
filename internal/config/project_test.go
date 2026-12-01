package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/config"
)

func readProject(t *testing.T, content string) (*config.Project, error) {
	t.Helper()
	dir := t.TempDir()
	if content != "" {
		require.NoError(t, os.WriteFile(
			filepath.Join(dir, config.ProjectFileName), []byte(content), 0o644))
	}
	return config.ReadProject(dir)
}

func TestReadProjectDefault(t *testing.T) {
	p, err := readProject(t, "")
	require.NoError(t, err)
	require.Equal(t, config.StandardPlugins, p.Plugins)
	require.Empty(t, p.Ignore)
}

func TestReadProject(t *testing.T) {
	p, err := readProject(t, `
plugins:
  - name: typescript
    command: [go, tool, toki-plugin-typescript]
  - name: mylang
    extensions: [.ml]
ignore:
  - scripts/
  - tools/gen.py
`)
	require.NoError(t, err)
	typescript := config.StandardPlugins[0]
	typescript.Command = []string{"go", "tool", "toki-plugin-typescript"}
	require.Equal(t, []config.Plugin{
		typescript,
		{Name: "mylang", Extensions: []string{".ml"}},
	}, p.Plugins)
	require.Equal(t, []string{"scripts", "tools/gen.py"}, p.Ignore)
	require.Equal(t, []string{"toki-plugin-mylang"}, p.Plugins[1].Executable())
}

func TestReadProjectErr(t *testing.T) {
	const typescript = "plugins:\n  - name: typescript\n"
	for content, expect := range map[string]error{
		"plugins:\n  - extensions: [.x]":    config.ErrPluginNameEmpty,
		"plugins:\n  - name: x":             config.ErrPluginNoExtensions,
		typescript + "    source: web":      config.ErrPluginSourceBundle,
		typescript + "  - name: typescript": config.ErrPluginNameTaken,
	} {
		_, err := readProject(t, content)
		require.ErrorIs(t, err, expect, content)
	}
	_, err := readProject(t, "plugin: []")
	require.Error(t, err, "unknown field")
}
