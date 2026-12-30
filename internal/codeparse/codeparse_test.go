package codeparse_test

import (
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

func TestStubOverlay(t *testing.T) {
	dir := t.TempDir()
	const imports = "import (\n\t\"io\"\n\n" +
		"\ttokiruntime \"github.com/romshark/toki/runtime\"\n)\n"
	for name, content := range map[string]string{
		"catalog_de_gen.go": "// Code generated.\n// Header.\n\npackage bundle\n\n" +
			imports + "var catalog_de = 1 + \"not an int\"\n",
		"catalog_pt_br_gen.go": "package bundle\n\n" + imports,
		// Without the import of package runtime.
		"catalog_fr_gen.go": "package bundle\n\nimport (\n\t\"io\"\n)\n\n" +
			"type catalog_fr struct{}\n",
		"catalog_xx_gen.go": "// No package clause.\n",
		"bundle_gen.go":     "package bundle\n",
		"catalog_de.arb":    "{}",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	stub := func(catalog string) []byte {
		return []byte("package bundle\n\n" +
			"import tokiruntime \"github.com/romshark/toki/runtime\"\n\n" +
			"var " + catalog + " tokiruntime.Catalog\n")
	}
	require.Equal(t, map[string][]byte{
		filepath.Join(dir, "catalog_de_gen.go"):    stub("catalog_de"),
		filepath.Join(dir, "catalog_pt_br_gen.go"): stub("catalog_pt_br"),
	}, codeparse.StubOverlay(dir))
	require.Nil(t, codeparse.StubOverlay(filepath.Join(dir, "missing")))
}
