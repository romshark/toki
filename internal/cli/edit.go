package cli

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/log"
)

// ErrDesktopUnavailable is the error of `toki edit` without -http in a
// build without cgo, which the desktop app needs.
var ErrDesktopUnavailable = errors.New(
	"this build of toki was compiled without cgo; " +
		"the native desktop app is unavailable: " +
		"run `toki edit -http <addr>` instead",
)

// Edit implements the command `toki edit`.
type Edit struct{}

// Run runs the command of osArgs, logging in the language of tr. The desktop
// app speaks it too, unless the user picks another language.
func (e *Edit) Run(
	osArgs, env []string, tr toki.Reader, stderr, stdout io.Writer,
) error {
	fs := newFlagSet("edit")
	// The usage of a flag.
	httpAddr := fs.String("http", "", tr.String(
		"serves the editor over HTTP on this address instead of opening the desktop app"))
	bundlePkg := config.BundlePkgFlag(tr, fs)
	if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:]), 0); err != nil {
		return err
	}

	log.SetWriter(stderr, env, false)

	dir, err := findModule(".")
	if err != nil {
		return err
	}

	a, s, err := editor.Setup(dir, *bundlePkg, Version, env,
		CleanGenerated, GenerateBundle, ApplyChangesAndBuild, RepairBundle,
		RegenerateBundle)
	if err != nil {
		return fmt.Errorf("setting up editor: %w", err)
	}

	if *httpAddr != "" {
		// Log message of toki edit -http, followed by the address it serves on.
		log.Info(tr.String("listening"), slog.String("host", *httpAddr))
		os.Exit(editor.RunServer(s, *httpAddr))
		return nil
	}

	a.SystemReader = tr
	return RunHybridApp(a, s)
}
