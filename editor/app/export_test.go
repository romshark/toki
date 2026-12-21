package app

import (
	"net/http"
	"time"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/template"
)

// Accessors for the tests in package app_test.

var (
	DomainSignalKey        = domainSignalKey
	NormalizeDomainsSignal = normalizeDomainsSignal
	ReadLocaleOrder        = readLocaleOrder
	CopyTIK                = copyTIK

	ReadRecentProjects        = readRecentProjects
	RecentProjects            = recentProjects
	RecentProjectsCookieValue = recentProjectsCookieValue
)

func (a *App) CheckProject(dir string) template.ProjectCheck {
	return a.checkProject(dir)
}

func (a *App) ReaderFor(r *http.Request) toki.Reader { return a.readerFor(r) }

func (a *App) TIKs() []*template.TIK { return a.tiks }

func (a *App) NumMissing() int { return a.numMissing }

// These save like the handlers but notify no tabs.

func (a *App) SetMessage(id, locale, message string) error {
	if err := a.setMessage(id, locale, message); err != nil {
		return err
	}
	a.save(nil)
	return nil
}

func (a *App) ResetMessage(id, locale string) (string, error) {
	resetValue, err := a.resetMessage(id, locale)
	if err != nil {
		return "", err
	}
	a.save(nil)
	return resetValue, nil
}

func (a *App) UsePreviousTranslation(id, locale string) error {
	if err := a.usePreviousTranslation(id, locale); err != nil {
		return err
	}
	a.save(nil)
	return nil
}

func (a *App) ApplyDraft(id, locale string) error {
	if err := a.applyDraft(id, locale); err != nil {
		return err
	}
	a.save(nil)
	return nil
}

func (a *App) ApplyDrafts() {
	a.applyDrafts()
	a.save(nil)
}

func (a *App) DiscardDrafts() {
	a.discardDrafts()
	a.save(nil)
}

func (a *App) Drafts() []template.TIKDrafts {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.draftsLocked()
}

func (a *App) SetBuildPause(d time.Duration) { a.buildPause.delay = d }

// RunBuild builds the bundle now.
func (a *App) RunBuild() { a.buildBundle() }

func (a *App) SaveStatus() template.SaveStatus {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.saveStatusLocked()
}

func (a *App) IsLocaleOrder(order []string) bool { return a.isLocaleOrder(order) }

func (a *App) OrderedCatalogs(order []string) []*template.Catalog {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.orderedCatalogsLocked(order)
}

func (a *App) BuildDashboardStats(localeOrder []string) template.DashboardStats {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.buildDashboardStatsLocked(localeOrder)
}

func (a *App) BuildFilteredDataIndex(
	showStatuses, showKinds, showLocales, showDomains map[string]bool,
	pageIdx, pageSize int, searchQuery string, localeOrder []string,
) template.DataIndex {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.buildFilteredDataIndex(showStatuses, showKinds, showLocales, showDomains,
		pageIdx, pageSize, searchQuery, localeOrder)
}
