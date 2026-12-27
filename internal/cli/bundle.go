package cli

import (
	"bytes"
	"fmt"
	"os"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/tik/tik-go"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
)

// scanBundle scans the module in modDir with the bundle package bundlePkg and also
// returns the catalog of the default locale. It fails on the errors of [checkBundle]
// and on source errors, which it logs in the language of tr.
func scanBundle(
	tr toki.Reader, env []string, modDir, bundlePkg string,
) (*codeparse.Scan, *codeparse.Catalog, error) {
	parser := codeparse.NewParser(xxhash.New(),
		tik.NewParser(tik.DefaultConfig), tik.NewICUTranslator(tik.DefaultConfig))
	scan, err := parser.Parse(env, modDir, ".", bundlePkg)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrAnalyzingSource, err)
	}
	if scan.SourceErrors.Len() > 0 {
		logSourceErrors(tr, modDir, scan)
		return nil, nil, ErrSourceErrors
	}
	native, err := checkBundle(scan)
	if err != nil {
		return nil, nil, err
	}
	return scan, native, nil
}

// checkBundle returns the catalog of the default locale of scan.
// It fails without a bundle, with a corrupt one, or when a catalog
// lacks a TIK of the source code.
func checkBundle(scan *codeparse.Scan) (native *codeparse.Catalog, err error) {
	if scan.DefaultLocale == locale.Root {
		return nil, ErrNoBundle
	}
	var corrupt int64
	for c := range scan.Catalogs.SeqRead() {
		corrupt += c.MessagesCorrupt.Load()
		if c.ARB.Locale == scan.DefaultLocale {
			native = c
		}
	}
	if corrupt > 0 {
		return nil, &BundleCorruptError{Corrupt: corrupt}
	}
	if native == nil || native.MessagesMissing.Load() > 0 {
		return nil, ErrBundleOutdated
	}
	for id := range scan.TextIndexByID.SeqRead() {
		for c := range scan.Catalogs.SeqRead() {
			if _, ok := c.ARB.Messages[id]; !ok {
				return nil, ErrBundleOutdated
			}
		}
	}
	return native, nil
}

// buildBundle regenerates the bundle in bundleDir from the catalogs of scan.
// It fails without changing the bundle on the errors of [checkCatalogs],
// which it logs in the language of tr.
func buildBundle(tr toki.Reader, bundleDir string, scan *codeparse.Scan) error {
	err := checkCatalogs(tr, scan, tik.NewICUTranslator(tik.DefaultConfig))
	if err != nil {
		return err
	}
	return GenerateBundle(bundleDir, scan)
}

// writeCatalogs writes the .arb files of catalogs.
func writeCatalogs(catalogs []*codeparse.Catalog) error {
	var buf bytes.Buffer
	for _, c := range catalogs {
		buf.Reset()
		if err := arb.Encode(&buf, c.ARB, "\t"); err != nil {
			return fmt.Errorf("encoding .arb catalog (%q): %w",
				c.ARB.Locale.String(), err)
		}
		if err := os.WriteFile(c.ARBFilePath, buf.Bytes(), 0o644); err != nil {
			return fmt.Errorf("writing .arb catalog: %w", err)
		}
	}
	return nil
}
