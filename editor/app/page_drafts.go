package app

import (
	"net/http"

	"github.com/romshark/datapages"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/datapagesgen/href"
	"github.com/romshark/toki/editor/app/template"
)

// PageDrafts is /drafts
type PageDrafts struct {
	App *App
	PrefsSync
}

// StateDrafts is the per-tab state of PageDrafts.
type StateDrafts struct {
	Reader toki.Reader
}

func (p PageDrafts) GET(
	r *http.Request,
) (
	body datapages.Component,
	redirect datapages.Redirect,
	docAttrs datapages.DocumentAttrs,
	err error,
) {
	tr := p.App.readerFor(r)
	docAttrs = documentAttrs(tr)

	if p.App.IsLoading() {
		return template.PageLoading(tr), redirect, docAttrs, nil
	}

	p.App.lock.Lock()
	defer p.App.lock.Unlock()

	if p.App.mustRedirectToProjectDir() {
		return nil, datapages.Redirect{URL: href.PageProjectDir()}, nil, nil
	}
	return template.PageDrafts(tr, p.App.dataDraftsLocked()), redirect, docAttrs, nil
}

func (p PageDrafts) StreamOpen(
	r *http.Request, state datapages.State[StateDrafts],
) error {
	state.Values.Reader = p.App.readerFor(r)
	return nil
}

func (p PageDrafts) OnUpdated(
	event EventUpdated, sse datapages.SSE, state datapages.State[StateDrafts],
) error {
	p.App.lock.Lock()
	defer p.App.lock.Unlock()

	if p.App.mustRedirectToProjectDir() {
		return sse.Redirect(href.PageProjectDir())
	}
	return sse.PatchElement(
		template.PageDrafts(state.Values.Reader, p.App.dataDraftsLocked()))
}

func (a *App) dataDraftsLocked() template.DataDrafts {
	return template.DataDrafts{
		SaveStatus: a.saveStatusLocked(),
		Drafts:     a.draftsLocked(),
	}
}
