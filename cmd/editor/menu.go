//go:build cgo && (!darwin || !private_mac_apis)

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// macMenu returns the menu of the app on macOS, without the item that opens the
// developer tools: Wails opens them only in a build with the tag private_mac_apis.
func macMenu(*application.App) *application.Menu {
	menu := application.DefaultApplicationMenu()
	menu.RemoveMenuItem(menu.FindByRole(application.OpenDevTools))
	return menu
}
