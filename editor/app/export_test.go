package app

import (
	"context"
	"net/http"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/template"
)

// Accessors for the tests in package app_test.

var (
	DomainSignalKey        = domainSignalKey
	NormalizeDomainsSignal = normalizeDomainsSignal
)

func (a *App) ReaderFor(r *http.Request) toki.Reader { return a.readerFor(r) }

func (a *App) TIKs() []*template.TIK { return a.tiks }

func (a *App) Catalogs() []*template.Catalog { return a.catalogs }

func (a *App) SetLocaleOrder(order []string) (changed bool, err error) {
	return a.setLocaleOrder(order)
}

func (a *App) NumMissing() int { return a.numMissing }

func (a *App) Changed() []*template.ICUMessage { return a.changed }

func (a *App) CanApplyChanges() bool { return a.canApplyChangesLocked() }

// BuildBundle builds the unsaved edits and returns the state of the build.
func (a *App) BuildBundle() template.BuildBundleState {
	a.runBuildBundle(context.Background(), a.changed, noDispatcher{})
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.buildBundleStateLocked()
}

// noDispatcher drops the events.
type noDispatcher struct{}

func (noDispatcher) Dispatch(EventUpdated) error { return nil }

func (noDispatcher) DispatchCtx(context.Context, EventUpdated) error { return nil }

// LoadedFromIndexDB reports whether the last init took the fast path,
// which restores state without scanning the source.
func (a *App) LoadedFromIndexDB() bool { return a.scan == nil }

func (a *App) SetMessage(id, locale, message string) error {
	return a.setMessage(id, locale, message)
}

func (a *App) ResetMessage(id, locale string) (string, error) {
	return a.resetMessage(id, locale)
}

func (a *App) UsePreviousTranslation(id, locale string) error {
	return a.usePreviousTranslation(id, locale)
}

func (a *App) BuildDashboardStats() template.DashboardStats {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.buildDashboardStats()
}

func (a *App) BuildFilteredDataIndex(
	filterType string, showLocales, showDomains map[string]bool,
	pageIdx, pageSize int, searchQuery string,
) template.DataIndex {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.buildFilteredDataIndex(
		filterType, showLocales, showDomains, pageIdx, pageSize, searchQuery,
	)
}
