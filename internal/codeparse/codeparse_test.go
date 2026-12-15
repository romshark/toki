package codeparse_test

import (
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"testing"

	"github.com/romshark/toki/internal/codeparse"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/tik/tik-go"
	"github.com/stretchr/testify/require"
)

// TestCollectARBFilesClosesFiles makes sure repeated scans,
// like the editor's builds, don't leak open catalog files.
func TestCollectARBFilesClosesFiles(t *testing.T) {
	openFiles := func() int {
		t.Helper()
		entries, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Skipf("can't count open files: %v", err)
		}
		return len(entries)
	}

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog_en.arb"),
		[]byte(`{"@@locale": "en", "msg": "Hello"}`), 0o644))
	p := codeparse.NewParser(xxhash.New(),
		tik.NewParser(tik.DefaultConfig), tik.NewICUTranslator(tik.DefaultConfig))

	before := openFiles()
	for range 10 {
		scan := codeparse.NewScan(locale.MustParse("en"), "")
		require.NoError(t, p.CollectARBFiles(dir, scan))
		require.Equal(t, 1, scan.Catalogs.Len())
	}
	require.Equal(t, before, openFiles())
}

func TestFileParserDropsWriters(t *testing.T) {
	const src = `package tokibundle

var catalog_de = map[string]func() int{
	"msg": func() int { return "not an int" },
}
`
	dir := t.TempDir()
	bundleDir := filepath.Join(dir, "tokibundle")
	check := func(filename string) error {
		fset := token.NewFileSet()
		f, err := codeparse.FileParser(bundleDir)(fset, filename, []byte(src))
		require.NoError(t, err)
		_, err = new(types.Config).Check("tokibundle", fset, []*ast.File{f}, nil)
		return err
	}
	require.NoError(t, check(filepath.Join(bundleDir, "catalog_de_gen.go")))
	require.Error(t, check(filepath.Join(bundleDir, "bundle_gen.go")))
	require.Error(t, check(filepath.Join(dir, "catalog_de_gen.go")))
}
