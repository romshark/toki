// Editor is the translation editor of Toki as a desktop app. Wails needs cgo,
// and `import "C"` leaves the package out of builds without it.
// On Linux, it also needs the development packages of GTK 4 and WebKitGTK 6.0.
package main

/*
#cgo darwin CFLAGS: -x objective-c -Wno-unused-parameter
#cgo darwin LDFLAGS: -framework Cocoa -framework UniformTypeIdentifiers

#ifdef __APPLE__
#import <Cocoa/Cocoa.h>

// disableAutomaticWindowTabbing keeps macOS from merging a new window
// into a tab of the window in fullscreen.
static void disableAutomaticWindowTabbing() {
	[NSWindow setAllowsAutomaticWindowTabbing:NO];
}
#else
static void disableAutomaticWindowTabbing() {}
#endif
*/
import "C"

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/romshark/datapages"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/romshark/toki/editor"
	"github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/log"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.
	"github.com/romshark/toki/internal/uilang"
)

// windowCascadeOffset is the pixel offset of a new window from the current one,
// like the cascade placement of the OS.
const windowCascadeOffset = 32

func main() {
	bundlePkg := flag.String("b", "tokibundle", "path to generated Go bundle package")
	flag.Parse()

	dir, _ := filepath.Abs(".")
	env := os.Environ()
	log.SetWriter(os.Stderr, env, false)

	a, s, err := editor.Setup(
		dir, *bundlePkg, cli.Version, env,
		cli.BuildBundle, cli.RepairBundle, cli.RegenerateBundle)
	if err != nil {
		fmt.Fprintf(os.Stderr, "setting up editor: %v\n", err)
		os.Exit(1)
	}
	// Speak the language of the terminal.
	a.SystemReader = uilang.Reader(uilang.FromEnv(env)...)

	if err := run(a, s); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run launches the editor as a native Wails desktop app backed by
// a local HTTP server on an ephemeral 127.0.0.1 port. Returns when the
// webview window closes or the server fails to start.
func run(a *app.App, s datapages.Server) error {
	serverCtx, serverCancel := context.WithCancel(context.Background())
	defer serverCancel()

	addr, _, err := editor.Listen(serverCtx, s, "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("server failed to start: %w", err)
	}

	C.disableAutomaticWindowTabbing()

	wailsApp := application.New(application.Options{
		Name: "Toki Editor",
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		OnShutdown: func() {
			serverCancel()
			if err := a.Close(); err != nil {
				log.Error("writing edits", err)
			}
		},
	})

	a.PickDirectory = func(title string) (string, error) {
		return wailsApp.Dialog.OpenFile().
			CanChooseDirectories(true).
			CanChooseFiles(false).
			SetTitle(title).
			PromptForSingleSelection()
	}

	a.OpenNewWindow = func() {
		opts := application.WebviewWindowOptions{
			Title:     "Toki Editor",
			Width:     1200,
			Height:    800,
			MinWidth:  600,
			MinHeight: 400,
			URL:       "http://" + addr,
		}
		if cur := wailsApp.Window.Current(); cur != nil {
			x, y := cur.Position()
			opts.InitialPosition = application.WindowXY
			opts.X = x + windowCascadeOffset
			opts.Y = y + windowCascadeOffset
		}
		wailsApp.Window.NewWithOptions(opts)
	}

	wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Toki Editor",
		Width:     1200,
		Height:    800,
		MinWidth:  600,
		MinHeight: 400,
		URL:       "http://" + addr,
	})

	if err := wailsApp.Run(); err != nil {
		return fmt.Errorf("wails: %w", err)
	}
	return nil
}
