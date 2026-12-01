package detect_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/detect"
)

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{
		"go.mod", "main.go", "web/src/app.ts", "web/.eslintrc.js",
		".git/config", "_old/a.go", "testdata/a.py", "vendor/a.go",
		"web/node_modules/lib/index.js", "nested/go.mod", "nested/a.py",
		"gen/a.py", "gen.py", "general/a.py",
	} {
		p = filepath.Join(dir, filepath.FromSlash(p))
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, nil, 0o644))
	}
	files, err := detect.Files(dir, []string{"gen", "gen.py"})
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		"go.mod", "main.go", "web/src/app.ts", "general/a.py",
	}, files)
}

func TestLanguageOf(t *testing.T) {
	l, ok := detect.LanguageOf("web/src/app.tsx")
	require.True(t, ok)
	require.Equal(t, "TypeScript", l.Name)
	require.False(t, l.Builtin)

	l, ok = detect.LanguageOf("view.templ")
	require.True(t, ok)
	require.True(t, l.Builtin)

	_, ok = detect.LanguageOf("README.md")
	require.False(t, ok)
}
