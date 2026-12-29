package app

import (
	"net/http"

	"github.com/romshark/datapages"

	"github.com/romshark/toki/editor/app/template"
)

// PageSettings is /settings
type PageSettings struct {
	App *App
	PrefsSync
}

func (p PageSettings) GET(
	r *http.Request,
) (
	body datapages.Component,
	redirect datapages.Redirect,
	docAttrs datapages.DocumentAttrs,
	err error,
) {
	thirdParty, err := thirdPartySoftware()
	if err != nil {
		return nil, redirect, nil, err
	}

	p.App.lock.Lock()
	saveStatus := p.App.saveStatusLocked()
	p.App.lock.Unlock()

	tr := p.App.readerFor(r)
	prefs := ReadUIPrefs(r)
	data := template.DataSettings{
		IsHybrid:      p.App.OpenNewWindow != nil,
		Build:         p.App.Build,
		NumThirdParty: len(thirdParty),
		Lang:          readLangPref(r),
		SystemLang:    p.App.systemReader(r).Locale(),
		Prefs: template.UIPrefs{
			Theme:          prefs.Theme,
			Motion:         prefs.Motion,
			Contrast:       prefs.Contrast,
			UIFont:         prefs.UIFont,
			EditorFont:     prefs.EditorFont,
			UIFontSize:     prefs.UIFontSize,
			EditorFontSize: prefs.EditorFontSize,
		},
		UIFonts: []template.FontOption{
			{
				Value:  "system",
				Family: fontFamilies["system"],
				Label:  tr.String("System Default"),
			},
			{Value: "georgia", Family: fontFamilies["georgia"], Label: "Georgia"},
			{Value: "helvetica", Family: fontFamilies["helvetica"], Label: "Helvetica"},
		},
		EditorFonts: []template.FontOption{
			{
				Value:  "mono-system",
				Family: fontFamilies["mono-system"],
				// The monospace font of the operating system.
				Label: tr.String("System Mono"),
			},
			{
				Value:  "mono-firacode",
				Family: fontFamilies["mono-firacode"],
				Label:  "Fira Code",
			},
			{Value: "mono-monaco", Family: fontFamilies["mono-monaco"], Label: "Monaco"},
			{
				Value:  "mono-courier",
				Family: fontFamilies["mono-courier"],
				Label:  "Courier New",
			},
		},
		FontSizes: fontSizeOptions(),
		// Sample text of the interface font. Write a pangram of your
		// language, a sentence that uses every letter of its alphabet.
		UISample:     tr.String("The quick brown fox jumps over the lazy dog"),
		EditorSample: "{count, plural, one {# item} other {# items}}",
	}
	if data.IsHybrid {
		data.ServerURL = serverURL(r)
	}
	return template.PageSettings(tr, saveStatus, data), redirect, documentAttrs(tr), nil
}

// fontSizeOptions returns the steps of the font size preferences.
func fontSizeOptions() []template.FontSizeOption {
	opts := make([]template.FontSizeOption, len(fontSizes))
	for i, s := range fontSizes {
		opts[i] = template.FontSizeOption{Value: s.name, Scale: s.rem}
	}
	return opts
}

// serverURL returns the absolute URL this server is reachable at, derived
// from the incoming request.
func serverURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// POSTSetPref is /settings/set-pref/{$}
func (p PageSettings) POSTSetPref(
	_ *http.Request,
	prefsChanged datapages.Dispatcher[EventPrefsChanged],
	signals datapages.Signals[PrefSignals],
) error {
	prefSignals := signals.Values.Normalized()
	if !prefSignals.Valid() {
		return datapages.ErrBadRequest
	}
	p2 := prefSignals.UIPrefs()
	return prefsChanged.Dispatch(EventPrefsChanged{
		Theme:          p2.Theme,
		ThemeResolved:  prefSignals.PrefThemeResolved,
		Motion:         p2.Motion,
		Contrast:       p2.Contrast,
		UIFont:         p2.UIFont,
		EditorFont:     p2.EditorFont,
		UIFontSize:     p2.UIFontSize,
		EditorFontSize: p2.EditorFontSize,
	})
}
