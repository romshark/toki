package cli

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/environ"
	"github.com/romshark/toki/internal/log"
)

// Edit implements the command `toki edit`.
type Edit struct{}

// Run runs the command of osArgs, logging in the language of tr.
func (e *Edit) Run(
	osArgs, env []string, tr toki.Reader, stderr, stdout io.Writer,
) error {
	fs := newFlagSet("edit")
	// The usage of a flag.
	httpAddr := fs.String("http", "", tr.String(
		"serves the editor on this address instead of a free port of 127.0.0.1"))
	// The usage of a flag.
	browser := fs.Bool("browser", true, tr.String("opens the editor in the browser"))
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
		BuildBundle, RepairBundle, RegenerateBundle)
	if err != nil {
		return fmt.Errorf("setting up editor: %w", err)
	}

	host := *httpAddr
	if host == "" {
		host = "127.0.0.1:0" // A port that the OS picks.
	}
	os.Exit(editor.RunServer(a, s, host, func(addr string) {
		url := "http://" + addr
		// Log message of toki edit, followed by the URL of the editor.
		log.Info(tr.String("listening"), slog.String("url", url))
		if *browser {
			openBrowser(tr, env, url)
		}
	}))
	return nil
}

// openBrowser opens url with the command in BROWSER of env, else with the opener
// of the OS, and logs a warning in the language of tr if it fails.
// On Linux and BSD, it opens none without a display.
func openBrowser(tr toki.Reader, env []string, url string) {
	name := environ.Lookup(env, "BROWSER")
	var args []string
	switch {
	case name != "":
	case runtime.GOOS == "darwin":
		name = "open"
	case runtime.GOOS == "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler"}
	case environ.Lookup(env, "DISPLAY") != "" ||
		environ.Lookup(env, "WAYLAND_DISPLAY") != "":
		name = "xdg-open"
	default:
		return
	}
	cmd := exec.Command(name, append(args, url)...)
	cmd.Env = env
	// A browser that BROWSER names may run until it's closed.
	go func() {
		err := cmd.Run()
		if err != nil {
			// Log message of toki edit, followed by the error.
			log.Warn(tr.String("opening the browser"), slog.String("error", err.Error()))
		}
	}()
}
