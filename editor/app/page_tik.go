package app

import (
	"net/http"

	"github.com/romshark/datapages"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/datapagesgen/href"
	"github.com/romshark/toki/editor/app/template"
)

// PageTIK is /tik/{id}
type PageTIK struct {
	App *App
	PrefsSync
	ResetSync
}

// StateTIK is the per-tab view state of PageTIK.
type StateTIK struct {
	// TIKID is the TIK the tab shows, taken from the page URL.
	TIKID string
	// Reader renders the text of the tab.
	Reader      toki.Reader
	LocaleOrder []string // See [readLocaleOrder].
}

func (p PageTIK) GET(
	r *http.Request,
	path datapages.Path[struct {
		ID string `path:"id"`
	}],
) (
	body datapages.Component,
	redirect datapages.Redirect,
	docAttrs datapages.DocumentAttrs,
	enableBackgroundStreaming datapages.EnableBackgroundStreaming,
	disableRefreshAfterHidden datapages.DisableRefreshAfterHidden,
	err error,
) {
	enableBackgroundStreaming = true
	disableRefreshAfterHidden = true
	tr := p.App.readerFor(r)
	docAttrs = documentAttrs(tr)

	if p.App.IsLoading() {
		body = template.PageLoading(tr)
		return
	}

	p.App.lock.Lock()
	defer p.App.lock.Unlock()

	if p.App.mustRedirectToProjectDir() {
		redirect.URL = href.PageProjectDir()
		return
	}

	tk := p.App.tikCopyLocked(path.Values.ID, readLocaleOrder(r))
	if tk == nil {
		err = datapages.ErrNotFound
		return
	}
	body = template.PageTIK(tr, tk, p.App.saveStatusLocked(),
		p.App.OpenNewWindow != nil, readClosedSections(r))
	return
}

func (p PageTIK) StreamOpen(r *http.Request, state datapages.State[StateTIK]) error {
	*state.Values = StateTIK{
		TIKID:       r.PathValue("id"),
		Reader:      p.App.readerFor(r),
		LocaleOrder: readLocaleOrder(r),
	}
	return nil
}

func (p PageTIK) OnUpdated(
	event EventUpdated,
	sse datapages.SSE,
	state datapages.State[StateTIK],
	stateID string,
) error {
	var exclude string
	if event.SourceStateID == stateID {
		exclude = event.ChangedEditor
	}
	return p.render(sse, state.Values, exclude)
}

func (p PageTIK) OnLocaleOrderChanged(
	event EventLocaleOrderChanged, sse datapages.SSE, state datapages.State[StateTIK],
) error {
	state.Values.LocaleOrder = event.Order
	if err := setLocaleOrderCookie(sse, event.Order); err != nil {
		return err
	}
	return p.render(sse, state.Values, "")
}

// render patches the page, leaving the signal of excludeEditor alone.
func (p PageTIK) render(sse datapages.SSE, s *StateTIK, excludeEditor string) error {
	p.App.lock.Lock()
	defer p.App.lock.Unlock()

	if p.App.mustRedirectToProjectDir() {
		return sse.Redirect(href.PageProjectDir())
	}

	tk := p.App.tikCopyLocked(s.TIKID, s.LocaleOrder)
	if tk == nil {
		return nil
	}

	// Signals first: the morph's data-attr:value bindings read them.
	if err := sse.PatchSignals(editorSignals{
		Editor: editorSignalsFor([]template.TIK{*tk}, excludeEditor),
	}); err != nil {
		return err
	}
	// nil closed sections leave each section as the user set it.
	return sse.PatchElement(template.PageTIK(
		s.Reader, tk, p.App.saveStatusLocked(), p.App.OpenNewWindow != nil, nil))
}

// POSTSet is /tik/{id}/set/{$}
func (p PageTIK) POSTSet(
	r *http.Request,
	path datapages.Path[struct {
		ID string `path:"id"`
	}],
	query datapages.Query[struct {
		Locale string `query:"l"`
	}],
	signals datapages.Signals[struct {
		ICUMsg string `json:"icumsg"`
	}],
	_ datapages.State[StateTIK],
	stateID string,
	updated datapages.Dispatcher[EventUpdated],
) error {
	return p.App.setMessageFromTab(
		path.Values.ID, query.Values.Locale, signals.Values.ICUMsg,
		stateID, updated,
	)
}

// POSTSetSectionOpen is /tik/{id}/set-section-open/{$}
//
// A collapsible section of the sidebar sends whether the user opened or
// closed it. Its cookie keeps that for the next page load.
func (PageTIK) POSTSetSectionOpen(
	r *http.Request,
	_ datapages.Path[struct {
		ID string `path:"id"`
	}],
	sse datapages.SSE,
	signals datapages.Signals[struct {
		Section string `json:"section"`
		Open    bool   `json:"open"`
	}],
) error {
	return setSectionOpen(sse, signals.Values.Section, signals.Values.Open)
}

// tikCopyLocked returns a [copyTIK] of TIK id, or nil if there is none.
func (a *App) tikCopyLocked(id string, localeOrder []string) *template.TIK {
	tk := a.tiksByID[id]
	if tk == nil {
		return nil
	}
	return copyTIK(tk, localeOrder)
}
