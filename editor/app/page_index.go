package app

import (
	"net/http"

	"github.com/romshark/datapages"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/datapagesgen/href"
	"github.com/romshark/toki/editor/app/template"
)

// PageIndex is /
type PageIndex struct {
	App *App
	PrefsSync
}

// StateIndex is the per-tab state of PageIndex.
type StateIndex struct {
	Reader      toki.Reader
	LocaleOrder []string // See [readLocaleOrder].
}

func (p PageIndex) GET(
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

	stats := p.App.buildDashboardStatsLocked(readLocaleOrder(r))
	return template.PageDashboard(tr, stats), redirect, docAttrs, nil
}

func (p PageIndex) StreamOpen(r *http.Request, state datapages.State[StateIndex]) error {
	*state.Values = StateIndex{
		Reader:      p.App.readerFor(r),
		LocaleOrder: readLocaleOrder(r),
	}
	return nil
}

func (p PageIndex) OnUpdated(
	event EventUpdated, sse datapages.SSE, state datapages.State[StateIndex],
) error {
	return p.render(sse, state.Values)
}

func (p PageIndex) OnLocaleOrderChanged(
	event EventLocaleOrderChanged, sse datapages.SSE, state datapages.State[StateIndex],
) error {
	state.Values.LocaleOrder = event.Order
	if err := setLocaleOrderCookie(sse, event.Order); err != nil {
		return err
	}
	return p.render(sse, state.Values)
}

// render patches the dashboard.
func (p PageIndex) render(sse datapages.SSE, s *StateIndex) error {
	p.App.lock.Lock()
	defer p.App.lock.Unlock()

	if p.App.mustRedirectToProjectDir() {
		return sse.Redirect(href.PageProjectDir())
	}
	return sse.PatchElement(
		template.PageDashboard(s.Reader, p.App.buildDashboardStatsLocked(s.LocaleOrder)),
	)
}
