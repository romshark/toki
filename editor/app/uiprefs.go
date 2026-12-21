package app

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/romshark/datapages"
)

// PrefsSync is embedded by every page so each open tab re-applies the UI
// preferences whenever any tab changes them.
type PrefsSync struct{ App *App }

// OnPrefsChanged patches the pref signals and runs the cookie and root-CSS
// apply script.
func (PrefsSync) OnPrefsChanged(e EventPrefsChanged, sse datapages.SSE) error {
	prefs := UIPrefs{
		Theme:          e.Theme,
		Motion:         e.Motion,
		Contrast:       e.Contrast,
		UIFont:         e.UIFont,
		EditorFont:     e.EditorFont,
		UIFontSize:     e.UIFontSize,
		EditorFontSize: e.EditorFontSize,
	}
	sigs := prefs.Signals()
	sigs.PrefThemeResolved = e.ThemeResolved
	if err := sse.PatchSignals(sigs); err != nil {
		return err
	}
	return sse.ExecuteScript(applyUIPrefsScript(prefs))
}

// UIPrefs holds user interface preferences stored in cookies.
type UIPrefs struct {
	Theme          string `json:"theme"`            // "light", "dark", "system"
	Motion         string `json:"motion"`           // "animated", "reduced", "system"
	Contrast       string `json:"contrast"`         // "standard", "more", "system"
	UIFont         string `json:"ui_font"`          // "system", "georgia", "helvetica"
	EditorFont     string `json:"editor_font"`      // "mono-system", "mono-monaco", etc.
	UIFontSize     string `json:"ui_font_size"`     // "default", "small", "big", etc.
	EditorFontSize string `json:"editor_font_size"` // "default", "small", "big", etc.
	// SidebarWidth is the width in pixels the user dragged the sidebar to,
	// 0 for the default.
	SidebarWidth int `json:"sidebar_width"`
}

// PrefSignals are the pref_* signals of the settings page. POSTSetPref
// reads them, hence exported: the generated server decodes into it.
type PrefSignals struct {
	PrefTheme          string `json:"pref_theme"`
	PrefThemeResolved  string `json:"pref_theme_resolved"`
	PrefMotion         string `json:"pref_motion"`
	PrefContrast       string `json:"pref_contrast"`
	PrefUIFont         string `json:"pref_ui_font"`
	PrefEditorFont     string `json:"pref_editor_font"`
	PrefUIFontSize     string `json:"pref_ui_font_size"`
	PrefEditorFontSize string `json:"pref_editor_font_size"`
}

var uiPrefsDefaults = UIPrefs{
	Theme:          "system",
	Motion:         "system",
	Contrast:       "system",
	UIFont:         "system",
	EditorFont:     "mono-system",
	UIFontSize:     "default",
	EditorFontSize: "default",
}

var fontFamilies = map[string]string{
	"system":        "system-ui, -apple-system, BlinkMacSystemFont, Segoe UI, sans-serif",
	"georgia":       "Georgia, Times New Roman, serif",
	"helvetica":     "Helvetica Neue, Helvetica, Arial, sans-serif",
	"mono-system":   "ui-monospace, SF Mono, Cascadia Code, Segoe UI Mono, monospace",
	"mono-firacode": "Fira Code, monospace",
	"mono-monaco":   "Monaco, Consolas, monospace",
	"mono-courier":  "Courier New, Courier, monospace",
}

// fontSizes are the steps of the font size preferences, from the smallest.
var fontSizes = []struct {
	name string
	rem  float64
}{
	{"very-small", 0.8},
	{"small", 0.9},
	{"default", 1},
	{"big", 1.1},
	{"bigger", 1.25},
}

// fontSizeCSS returns the CSS font-size of the step name, or "" for none.
func fontSizeCSS(name string) string {
	for _, s := range fontSizes {
		if s.name == name {
			return strconv.FormatFloat(s.rem, 'g', -1, 64) + "rem"
		}
	}
	return ""
}

// IsDark returns true if the dark class should be applied.
// For "system", the caller must handle it client-side.
func (p UIPrefs) IsDark() string {
	switch p.Theme {
	case "dark":
		return "true"
	case "light":
		return "false"
	default:
		return "matchMedia('(prefers-color-scheme:dark)').matches"
	}
}

// UIFontFamily returns the CSS font-family for the UI font.
func (p UIPrefs) UIFontFamily() string { return fontFamilies[p.UIFont] }

// EditorFontFamily returns the CSS font-family for the editor font.
func (p UIPrefs) EditorFontFamily() string { return fontFamilies[p.EditorFont] }

// UIFontSizeCSS returns the CSS font-size for the UI.
func (p UIPrefs) UIFontSizeCSS() string { return fontSizeCSS(p.UIFontSize) }

// EditorFontSizeCSS returns the CSS font-size for the editor.
func (p UIPrefs) EditorFontSizeCSS() string { return fontSizeCSS(p.EditorFontSize) }

// SidebarWidthCSS returns the CSS width of the sidebar, "" for the default.
func (p UIPrefs) SidebarWidthCSS() string {
	if p.SidebarWidth == 0 {
		return ""
	}
	return strconv.Itoa(p.SidebarWidth) + "px"
}

// ReadUIPrefs returns the preferences in the cookies of r, with the default
// for each that is missing or invalid. Any page on localhost, whatever its port,
// can set these cookies.
func ReadUIPrefs(r *http.Request) UIPrefs {
	p := uiPrefsDefaults
	for _, pref := range []struct {
		cookie string
		value  *string
	}{
		{"toki-theme", &p.Theme},
		{"toki-motion", &p.Motion},
		{"toki-contrast", &p.Contrast},
		{"toki-ui-font", &p.UIFont},
		{"toki-editor-font", &p.EditorFont},
		{"toki-ui-font-size", &p.UIFontSize},
		{"toki-editor-font-size", &p.EditorFontSize},
	} {
		c, err := r.Cookie(pref.cookie)
		if err == nil && isValidUIPref(pref.cookie, c.Value) {
			*pref.value = c.Value
		}
	}
	if c, err := r.Cookie(sidebarWidthCookie); err == nil {
		w, err := strconv.Atoi(c.Value)
		if err == nil && isValidSidebarWidth(float64(w)) {
			p.SidebarWidth = w
		}
	}
	return p
}

func isValidUIPref(name, value string) bool {
	switch name {
	case "toki-theme":
		switch value {
		case "light", "dark", "system":
			return true
		}
	case "toki-motion":
		switch value {
		case "animated", "reduced", "system":
			return true
		}
	case "toki-contrast":
		switch value {
		case "standard", "more", "system":
			return true
		}
	case "toki-ui-font", "toki-editor-font":
		_, ok := fontFamilies[value]
		return ok
	case "toki-ui-font-size", "toki-editor-font-size":
		return fontSizeCSS(value) != ""
	}
	return false
}

func (p UIPrefs) Signals() PrefSignals {
	return PrefSignals{
		PrefTheme:          p.Theme,
		PrefMotion:         p.Motion,
		PrefContrast:       p.Contrast,
		PrefUIFont:         p.UIFont,
		PrefEditorFont:     p.EditorFont,
		PrefUIFontSize:     p.UIFontSize,
		PrefEditorFontSize: p.EditorFontSize,
	}
}

func (s PrefSignals) Valid() bool {
	return isValidUIPref("toki-theme", s.PrefTheme) &&
		(s.PrefThemeResolved == "light" || s.PrefThemeResolved == "dark") &&
		isValidUIPref("toki-motion", s.PrefMotion) &&
		isValidUIPref("toki-contrast", s.PrefContrast) &&
		isValidUIPref("toki-ui-font", s.PrefUIFont) &&
		isValidUIPref("toki-editor-font", s.PrefEditorFont) &&
		isValidUIPref("toki-ui-font-size", s.PrefUIFontSize) &&
		isValidUIPref("toki-editor-font-size", s.PrefEditorFontSize)
}

func (s PrefSignals) UIPrefs() UIPrefs {
	return UIPrefs{
		Theme:          s.PrefTheme,
		Motion:         s.PrefMotion,
		Contrast:       s.PrefContrast,
		UIFont:         s.PrefUIFont,
		EditorFont:     s.PrefEditorFont,
		UIFontSize:     s.PrefUIFontSize,
		EditorFontSize: s.PrefEditorFontSize,
	}
}

func (s PrefSignals) Normalized() PrefSignals {
	switch s.PrefTheme {
	case "dark":
		s.PrefThemeResolved = "dark"
	case "light":
		s.PrefThemeResolved = "light"
	}
	return s
}

// sidebarWidthCookie names the cookie that keeps the width in pixels the
// user dragged the sidebar to.
const sidebarWidthCookie = "toki-sidebar-width"

// isValidSidebarWidth reports whether w is a width in pixels the cookie may
// keep. The CSS bounds the width by [template.SidebarMinWidth] and
// [template.SidebarMaxWidth], which depend on the font size: this only
// keeps the value sane.
func isValidSidebarWidth(w float64) bool { return w > 0 && w <= 4096 }

// EventSidebarResized is "editor.sidebar_resized"
//
// Dispatched when the user drags the sidebar to another width, which every
// open tab keeps.
type EventSidebarResized struct {
	Width int `json:"width"` // In pixels.
}

// POSTSetSidebarWidth is /set-sidebar-width/{$}
//
// The sidebar sends the width the user dragged it to.
func (*App) POSTSetSidebarWidth(
	_ *http.Request,
	signals datapages.Signals[struct {
		Width float64 `json:"width"`
	}],
	resized datapages.Dispatcher[EventSidebarResized],
) error {
	if !isValidSidebarWidth(signals.Values.Width) {
		return datapages.ErrBadRequest
	}
	return resized.Dispatch(EventSidebarResized{
		Width: int(math.Round(signals.Values.Width)),
	})
}

// OnSidebarResized keeps the width in the cookie for the next page load and
// in --sidebar-width, which sizes a sidebar the tab hasn't dragged itself.
func (PrefsSync) OnSidebarResized(e EventSidebarResized, sse datapages.SSE) error {
	p := UIPrefs{SidebarWidth: e.Width}
	var script strings.Builder
	writeUIPrefCookieScript(&script, sidebarWidthCookie, strconv.Itoa(e.Width))
	writeRootStyleScript(&script, "--sidebar-width", p.SidebarWidthCSS())
	return sse.ExecuteScript(script.String())
}

// uiPrefCookieMaxAge is how long a UI pref cookie lasts.
const uiPrefCookieMaxAge = 365 * 24 * time.Hour

func writeUIPrefCookieScript(script *strings.Builder, name, value string) {
	fmt.Fprintf(script,
		"document.cookie=%q;",
		fmt.Sprintf("%s=%s; Path=/; Max-Age=%d; SameSite=Lax",
			name, value, int(uiPrefCookieMaxAge.Seconds())))
}

func writeRootStyleScript(script *strings.Builder, name, value string) {
	fmt.Fprintf(script,
		"document.documentElement.style.setProperty(%q,%q);",
		name, value)
}

func applyUIPrefsScript(p UIPrefs) string {
	var script strings.Builder
	writeUIPrefCookieScript(&script, "toki-theme", p.Theme)
	writeUIPrefCookieScript(&script, "toki-motion", p.Motion)
	writeUIPrefCookieScript(&script, "toki-contrast", p.Contrast)
	writeUIPrefCookieScript(&script, "toki-ui-font", p.UIFont)
	writeUIPrefCookieScript(&script, "toki-editor-font", p.EditorFont)
	writeUIPrefCookieScript(&script, "toki-ui-font-size", p.UIFontSize)
	writeUIPrefCookieScript(&script, "toki-editor-font-size", p.EditorFontSize)

	script.WriteString("document.documentElement.classList.toggle('dark',")
	script.WriteString(p.IsDark())
	script.WriteString(");")
	// theme-default.css applies the OS dark preference to a root without either class.
	// An explicit light theme sets "light", as the head script does on page load.
	fmt.Fprintf(&script, "document.documentElement.classList.toggle('light',%t);",
		p.Theme == "light")
	// Morpheus and the app's CSS reduce motion under data-pref-reduced-motion,
	// and under the OS preference unless data-pref-full-motion overrides it.
	fmt.Fprintf(&script,
		"document.documentElement.toggleAttribute('data-pref-reduced-motion',%t);",
		p.Motion == "reduced")
	fmt.Fprintf(&script,
		"document.documentElement.toggleAttribute('data-pref-full-motion',%t);",
		p.Motion == "animated")
	// Morpheus and the app's CSS raise the contrast under
	// data-pref-contrast-more, and under the OS preference unless
	// data-pref-contrast-standard overrides it.
	fmt.Fprintf(&script,
		"document.documentElement.toggleAttribute('data-pref-contrast-more',%t);",
		p.Contrast == "more")
	fmt.Fprintf(&script,
		"document.documentElement.toggleAttribute('data-pref-contrast-standard',%t);",
		p.Contrast == "standard")
	writeRootStyleScript(&script, "--font-ui", p.UIFontFamily())
	writeRootStyleScript(&script, "--font-editor", p.EditorFontFamily())
	writeRootStyleScript(&script, "--font-size-ui", p.UIFontSizeCSS())
	writeRootStyleScript(&script, "--font-size-editor", p.EditorFontSizeCSS())

	return script.String()
}
