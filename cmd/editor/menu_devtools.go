//go:build darwin && private_mac_apis

package main

/*
#import <Cocoa/Cocoa.h>

// enableInspector sets the preference without which the web inspector
// doesn't open. Wails sets it only before macOS 13.3.
static void enableInspector(void *window) {
	[(NSWindow *)window setValue:@YES
		forKeyPath:@"webView.configuration.preferences.developerExtrasEnabled"];
}
*/
import "C"

import "github.com/wailsapp/wails/v3/pkg/application"

// macMenu returns the menu of the app on macOS.
func macMenu(app *application.App) *application.Menu {
	menu := application.DefaultApplicationMenu()
	if item := menu.FindByRole(application.OpenDevTools); item != nil {
		item.OnClick(func(*application.Context) {
			if w := app.Window.Current(); w != nil {
				openDevTools(w)
			}
		})
	}
	return menu
}

func openDevTools(w application.Window) {
	application.InvokeSync(func() { C.enableInspector(w.NativeWindow()) })
	w.OpenDevTools()
}
