package cli

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/icumsg"
	"github.com/romshark/tik/tik-go"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/bundlerepair"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/log"
)

// Repair implements the command `toki repair`, which runs [RepairBundle].
type Repair struct{}

// Run runs the command of osArgs, logging in the language of tr.
func (e *Repair) Run(
	osArgs, env []string, tr toki.Reader, stderr, stdout io.Writer,
) error {
	fs := newFlagSet("repair")
	// The usage of a flag.
	bundlePkg := fs.String("b", config.DefaultBundlePkgPath, tr.String(
		"path to generated Go bundle package"))
	if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:]), 0); err != nil {
		return err
	}

	log.SetWriter(stderr, env, false)

	modDir, err := filepath.Abs(".")
	if err != nil {
		return fmt.Errorf("resolving working directory: %w", err)
	}

	n, err := RepairBundle(env, modDir, *bundlePkg)
	if err != nil {
		return err
	}
	if n == 0 {
		// Log message of toki repair.
		log.Info(tr.String("bundle is consistent, nothing to repair"))
		return nil
	}
	// Log message of toki repair, followed by the number of repaired messages.
	log.Info(tr.String("repair complete"), slog.Int("repaired", n))
	return nil
}

// RepairBundle regenerates the messages of the default locale that disagree
// with their TIK, writes the catalog and the bundle and returns how many it regenerated.
// It doesn't add missing messages, which [GenerateBundle] does.
//
// modDir is the absolute path of the module,
// and bundlePkgPath the path of the bundle package relative to it.
func RepairBundle(env []string, modDir, bundlePkgPath string) (int, error) {
	absBundlePkg := filepath.Join(modDir, bundlePkgPath)

	parser := codeparse.NewParser(
		xxhash.New(),
		tik.NewParser(tik.DefaultConfig),
		tik.NewICUTranslator(tik.DefaultConfig),
	)
	scan, err := parser.Parse(env, modDir, "./...", bundlePkgPath, false)
	if err != nil {
		return 0, fmt.Errorf("analyzing source: %w", err)
	}

	icuTokenizer := new(icumsg.Tokenizer)
	tikICUTranslator := tik.NewICUTranslator(tik.DefaultConfig)
	repaired := bundlerepair.Repair(scan, tikICUTranslator, icuTokenizer)
	if len(repaired) == 0 {
		return 0, nil
	}

	for c := range scan.Catalogs.SeqRead() {
		if c.ARB.Locale == scan.DefaultLocale {
			err := saveCatalogs(absBundlePkg, scan, []*codeparse.Catalog{c})
			if err != nil {
				return 0, err
			}
			break
		}
	}
	return len(repaired), nil
}

// ErrBundleCorrupt is the error of a bundle with messages of the default locale
// that disagree with their TIK, which toki repair regenerates.
var ErrBundleCorrupt = errors.New(
	"bundle contains corrupt native-locale messages: run `toki repair`",
)
