// Editor runs the Toki editor as a desktop app. It needs cgo and, on Linux,
// the GTK 4 and WebKitGTK 6.0 development packages.
package main

/*
#cgo darwin CFLAGS: -x objective-c -Wno-unused-parameter
#cgo darwin LDFLAGS: -framework Cocoa -framework UniformTypeIdentifiers

#ifdef __APPLE__
#import <Cocoa/Cocoa.h>

// disableAutomaticWindowTabbing keeps macOS from opening a new window
// as a tab of a fullscreen one.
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
	"runtime"

	"github.com/romshark/datapages"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/romshark/toki/editor"
	"github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/log"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.
	"github.com/romshark/toki/internal/uilang"
)

const listen = "127.0.0.1:0"

// windowCascadeOffset offsets a new window from the current one, in pixels.
const windowCascadeOffset = 32

func main() {
	bundlePkg := flag.String("b", "tokibundle", "path to generated Go bundle package")
	flag.Parse()
	cli.UseBuildInfo()

	dir, _ := filepath.Abs(".")
	env := os.Environ()
	log.SetWriter(os.Stderr, env, false)

	a, s, err := editor.Setup(
		dir, *bundlePkg, cli.Build(), listen, env,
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

// run serves the editor on listen and shows it in a Wails window.
// It returns once the app quits.
func run(a *app.App, s datapages.Server) error {
	serverCtx, serverCancel := context.WithCancel(context.Background())
	defer serverCancel()

	addr, _, err := editor.Listen(serverCtx, s, listen)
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

	if runtime.GOOS == "darwin" {
		wailsApp.Menu.Set(macMenu(wailsApp))
	}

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
