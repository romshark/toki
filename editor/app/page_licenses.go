package app

import (
	"net/http"
	"runtime"
	"sync"

	"github.com/romshark/datapages"

	"github.com/romshark/toki/editor/app/template"
	"github.com/romshark/toki/internal/licenses"
)

// PageLicenses is /settings/licenses
type PageLicenses struct {
	App *App
	PrefsSync
}

func (p PageLicenses) GET(
	r *http.Request,
) (
	body datapages.Component,
	docAttrs datapages.DocumentAttrs,
	err error,
) {
	thirdParty, err := thirdPartySoftware()
	if err != nil {
		return nil, nil, err
	}
	text, err := StaticFS.ReadFile("static/LICENSE.txt")
	if err != nil {
		return nil, nil, err
	}

	p.App.lock.Lock()
	saveStatus := p.App.saveStatusLocked()
	p.App.lock.Unlock()

	tr := p.App.readerFor(r)
	return template.PageLicenses(tr, saveStatus, template.DataLicenses{
		IsHybrid: p.App.OpenNewWindow != nil,
		Toki: licenses.Component{
			Name:    "Toki",
			Version: p.App.Build.Version,
			License: "MIT",
			Text:    string(text),
		},
		ThirdParty: thirdParty,
	}), documentAttrs(tr), nil
}

// thirdPartySoftware returns the third-party software in the binary.
// Callers must not modify it.
var thirdPartySoftware = sync.OnceValues(func() ([]licenses.Component, error) {
	file, err := StaticFS.ReadFile("static/THIRD_PARTY_LICENSES.txt")
	if err != nil {
		return nil, err
	}
	all, err := licenses.Parse(string(file))
	for i := range all {
		if all[i].Name == licenses.GoStandardLibrary {
			all[i].Version = runtime.Version()
		}
	}
	return all, err
})
