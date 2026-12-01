package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/pluginhost"
	"github.com/romshark/toki/internal/testmod"
	"github.com/romshark/toki/plugin"
)

// buildPluginTypeScript builds toki-plugin-typescript and returns its path.
func buildPluginTypeScript(tb testing.TB) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "toki-plugin-typescript")
	cmd := exec.Command("go", "build", "-o", path,
		"github.com/romshark/toki/cmd/toki-plugin-typescript")
	out, err := cmd.CombinedOutput()
	require.NoError(tb, err, "%s", out)
	return path
}

// TestGeneratePluginTypeScript runs toki generate and toki lint on a module whose
// TypeScript source code the plugin of TypeScript analyzes. Toki finds the projects
// of the plugin by the extensions of their files.
func TestGeneratePluginTypeScript(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the plugin of TypeScript")
	}
	command, err := json.Marshal([]string{buildPluginTypeScript(t)})
	require.NoError(t, err)

	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"toki.yml": `
plugins:
  - name: typescript
    command: ` + string(command),
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			func main() {
				r := toki.Default()
				fmt.Println(r.String("Shared text"), r.String("Only in Go"))
			}
		`,
		"web/tsconfig.json": `{
			"compilerOptions": {"target": "es2022", "module": "es2022", "strict": true},
			"include": ["src"]
		}`,
		// A project that doesn't use Toki gets no bundle.
		"tools/tsconfig.json": `{"include": ["*.ts"]}`,
		"tools/build.ts":      `export const out = "dist";`,
		// No plugin supports Python.
		"scripts/release.py": `print("release")`,
		"web/src/app.ts": `import type { Reader } from "./tokibundle/bundle_gen.js";

export function render(tr: Reader, n: number): string[] {
	return [
		tr.t("Shared text"),
		// Counts the files of a folder.
		tr.t("{# files} in {text}", n, "docs"),
	];
}
`,
	})

	run := func(command string) cli.Result {
		var result cli.Result
		runInDir(t, dir, func() {
			result, _ = cli.Run([]string{"toki", command, "-l=en", "-t=de"},
				osEnv(), english, io.Discard, io.Discard, TimeNow)
		})
		return result
	}

	// Lint reports the bundle that the source code imports and that doesn't exist.
	require.ErrorIs(t, run("lint").Err, pluginhost.ErrBundleMissing)

	result := run("generate")
	require.NoError(t, result.Err)
	require.Equal(t, 3, result.Scan.TextIndexByID.Len())
	require.NoDirExists(t, filepath.Join(dir, "tools", "tokibundle"))
	require.Equal(t, []pluginhost.Unsupported{
		{Language: "Python", Files: []string{"scripts/release.py"}},
	}, result.Scan.Unsupported)
	requireRunOutput(t, dir, ".", "Shared text Only in Go")

	bundle := filepath.Join(dir, "web", "src", "tokibundle")
	for _, f := range []string{
		"toki_gen.ts", "bundle_gen.ts", "catalog_en_gen.ts", "catalog_de_gen.ts",
	} {
		require.FileExists(t, filepath.Join(bundle, f))
	}
	// The bundle of the plugin holds the texts of its source code only.
	catalogEN, err := os.ReadFile(filepath.Join(bundle, "catalog_en_gen.ts"))
	require.NoError(t, err)
	require.Contains(t, string(catalogEN), `"Shared text": () => "Shared text"`)
	require.Contains(t, string(catalogEN), `"{# files} in {text}": (a, f) =>`)
	require.NotContains(t, string(catalogEN), "Only in Go")

	arbEN, err := os.ReadFile(filepath.Join(dir, "tokibundle", "catalog_en.arb"))
	require.NoError(t, err)
	require.Contains(t, string(arbEN), `"description": "Counts the files of a folder."`)

	// Generation replaces the generated files that the bundle no longer holds
	// and leaves the others alone.
	stale := filepath.Join(bundle, "catalog_fr_gen.ts")
	own := filepath.Join(bundle, "own.ts")
	writeFiles(t, bundle, map[string]string{
		"catalog_fr_gen.ts": "// " + plugin.GeneratedMarker + "\nexport {};",
		"own.ts":            "export {};",
	})
	require.NoError(t, run("generate").Err)
	require.NoFileExists(t, stale)
	require.FileExists(t, own)

	require.NoError(t, run("lint").Err)

	// The plugin reports the errors in how the source code uses TIKs.
	writeFiles(t, dir, map[string]string{
		"web/src/errors.ts": `import type { Reader } from "./tokibundle/bundle_gen.js";

export const f = (tr: Reader, s: string) => tr.t(s);
`,
	})
	result = run("lint")
	require.ErrorIs(t, result.Err, cli.ErrSourceErrors)
	require.Equal(t, 1, result.Scan.SourceErrors.Len())
	srcErr := result.Scan.SourceErrors.At(0)
	require.Equal(t, filepath.FromSlash("/web/src/errors.ts"), srcErr.Filename)
	require.Equal(t, 3, srcErr.Line)
	require.Equal(t, 50, srcErr.Column)
	require.EqualError(t, srcErr.Err, "TIK: not a string constant: string")
}

// TestGeneratePluginBundleInGoBundle makes sure that the bundle of a plugin
// can't be in the Go bundle, whose generated files would replace each other's.
func TestGeneratePluginBundleInGoBundle(t *testing.T) {
	for _, bundle := range []string{"tokibundle", "tokibundle/ts"} {
		t.Run(bundle, func(t *testing.T) {
			dir := t.TempDir()
			testmod.Init(t, dir, ModName)
			writeFiles(t, dir, map[string]string{
				"toki.yml": "plugins:\n  - name: typescript\n" +
					"    source: .\n    bundle: " + bundle,
				"main.go": "package main\n\nfunc main() {}\n",
			})
			runInDir(t, dir, func() {
				result, exitCode := cli.Run([]string{"toki", "generate", "-l=en"},
					osEnv(), english, io.Discard, io.Discard, TimeNow)
				require.ErrorIs(t, result.Err, pluginhost.ErrBundleInGoBundle)
				require.Equal(t, 1, exitCode)
			})
		})
	}
}

// TestGeneratePluginNotInstalled makes sure that toki generate fails for the files
// of a standard plugin that isn't installed instead of removing the messages
// of their texts.
func TestGeneratePluginNotInstalled(t *testing.T) {
	// Leave only the go command in the PATH.
	goCmd, err := exec.LookPath("go")
	require.NoError(t, err)
	t.Setenv("PATH", filepath.Dir(goCmd))
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go":            "package main\n\nfunc main() {}\n",
		"web/tsconfig.json":  "{}",
		"web/src/app.ts":     "export {};",
		"web/src/server.mjs": "export {};",
	})
	runInDir(t, dir, func() {
		result, exitCode := cli.Run([]string{"toki", "generate", "-l=en"},
			osEnv(), english, io.Discard, io.Discard, TimeNow)
		require.ErrorIs(t, result.Err, pluginhost.ErrNotInstalled)
		require.ErrorContains(t, result.Err, filepath.FromSlash("web/src/app.ts"))
		require.Equal(t, 1, exitCode)
	})
}
