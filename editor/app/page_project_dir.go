package app

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/romshark/datapages"
	"golang.org/x/mod/modfile"

	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/datapagesgen/href"
	"github.com/romshark/toki/editor/app/template"
	"github.com/romshark/toki/internal/config"
)

// PageProjectDir is /project-dir
type PageProjectDir struct {
	App *App
	PrefsSync
}

// StateProjectDir is the per-tab state of the project page.
type StateProjectDir struct {
	// Reader renders the text of the tab. StreamOpen sets it.
	Reader toki.Reader
	Recent []string // See [readRecentProjects].
}

// FolderSignals holds the folder that the user typed or picked.
type FolderSignals struct {
	Folder string `json:"folder"`
}

func (p PageProjectDir) GET(r *http.Request) (
	body datapages.Component,
	redirect datapages.Redirect,
	docAttrs datapages.DocumentAttrs,
	enableBackgroundStreaming datapages.EnableBackgroundStreaming,
	disableRefreshAfterHidden datapages.DisableRefreshAfterHidden,
	err error,
) {
	enableBackgroundStreaming = true
	disableRefreshAfterHidden = true

	p.App.lock.Lock()
	defer p.App.lock.Unlock()

	tr := p.App.readerFor(r)
	body, docAttrs = p.pageLocked(tr, readRecentProjects(r)), documentAttrs(tr)
	return
}

func (p PageProjectDir) StreamOpen(
	r *http.Request, state datapages.State[StateProjectDir],
) error {
	state.Values.Reader = p.App.readerFor(r)
	state.Values.Recent = readRecentProjects(r)
	return nil
}

func (p PageProjectDir) OnUpdated(
	event EventUpdated, sse datapages.SSE, state datapages.State[StateProjectDir],
) error {
	p.App.lock.Lock()
	defer p.App.lock.Unlock()
	return sse.PatchElement(p.pageLocked(state.Values.Reader, state.Values.Recent))
}

// pageLocked renders the page from the current project state in the
// language of tr, with the projects in recent but the open one.
// Caller holds the App lock.
func (p PageProjectDir) pageLocked(tr toki.Reader, recent []string) datapages.Component {
	a := p.App
	data := template.DataProjectDir{
		Dir:          a.dir,
		ProjectErr:   a.initErr,
		RepairErr:    a.repairErr,
		NumCorrupt:   a.numCorrupt,
		NumMissing:   a.numMissing,
		SourceErrors: a.sourceErrors,
		IsHybrid:     a.PickDirectory != nil,
		Check:        a.checkProject(a.dir),
	}
	for _, dir := range recent {
		if dir != a.dir {
			data.Recent = append(data.Recent, a.checkProject(dir))
		}
	}
	return template.PageProjectDir(tr, data)
}

// POSTCheck is /project-dir/check/{$}
//
// Shows what the folder that the user types holds before they open it.
func (p PageProjectDir) POSTCheck(
	r *http.Request, sse datapages.SSE, signals datapages.Signals[FolderSignals],
) error {
	check := p.App.checkProject(signals.Values.Folder)
	return sse.PatchElement(template.ProjectCheckResult(p.App.readerFor(r), check))
}

// POSTPick is /project-dir/pick/{$}
//
// Only meaningful in hybrid (Wails) mode: opens the native OS directory
// picker and opens the selected project. No-op in web/server mode.
func (p PageProjectDir) POSTPick(
	r *http.Request, sse datapages.SSE, updated datapages.Dispatcher[EventUpdated],
) (redirect datapages.Redirect, err error) {
	if p.App.PickDirectory == nil {
		return redirect, nil
	}
	// Title of the dialog of the operating system that picks a folder.
	picked, err := p.App.PickDirectory(p.App.readerFor(r).String("Select Project Folder"))
	if err != nil || picked == "" {
		return redirect, nil
	}
	return p.open(r, sse, picked, updated)
}

// POSTOpen is /project-dir/open/{$}
//
// Opens the project from the folder path in the signal (populated either
// by the user typing in web mode, or by POSTPick's native dialog in
// hybrid mode).
func (p PageProjectDir) POSTOpen(
	r *http.Request,
	sse datapages.SSE,
	signals datapages.Signals[FolderSignals],
	updated datapages.Dispatcher[EventUpdated],
) (redirect datapages.Redirect, err error) {
	if signals.Values.Folder == "" {
		return datapages.Redirect{URL: href.PageProjectDir()}, nil
	}
	return p.open(r, sse, signals.Values.Folder, updated)
}

// open switches the editor to the project in dir, adds it to the recent
// projects and notifies every tab. The client lands on the dashboard,
// or back on this page when the project can't be loaded.
func (p PageProjectDir) open(
	r *http.Request,
	sse datapages.SSE,
	dir string,
	updated datapages.Dispatcher[EventUpdated],
) (datapages.Redirect, error) {
	dir = filepath.Clean(dir)
	recent := readRecentProjects(r)
	// The project open before, which the editor may have started with.
	if prev := p.App.loadedDir(); prev != "" {
		recent = slices.Insert(recent, 0, prev)
	}
	target := href.PageIndex()
	if err := p.App.SetDir(dir); err != nil {
		target = href.PageProjectDir()
	} else {
		recent = slices.Insert(recent, 0, dir)
	}
	if err := setRecentProjectsCookie(sse, recentProjects(recent)); err != nil {
		return datapages.Redirect{}, err
	}
	if err := updated.Dispatch(EventUpdated{}); err != nil {
		return datapages.Redirect{}, err
	}
	return datapages.Redirect{URL: target}, nil
}

// loadedDir returns the folder of the open project, "" for none
// or one that failed to load.
func (a *App) loadedDir() string {
	a.lock.Lock()
	defer a.lock.Unlock()
	if a.initErr.Kind != template.ProjectErrorNone {
		return ""
	}
	return a.dir
}

// checkProject finds what dir holds of a project, up to the first thing
// that keeps it from opening. It reads only bundlePkgPath of a,
// which never changes, and needs no lock.
func (a *App) checkProject(dir string) template.ProjectCheck {
	if dir == "" {
		return template.ProjectCheck{}
	}
	c := template.ProjectCheck{Dir: dir, Bundle: filepath.ToSlash(a.bundlePkgPath)}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		c.Problem = template.CheckNoFolder
		return c
	}
	gomod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	c.Module = modfile.ModulePath(gomod)
	if err != nil || c.Module == "" {
		c.Problem = template.CheckNoModule
		return c
	}
	bundleDir := filepath.Join(dir, a.bundlePkgPath)
	if _, err := os.Stat(filepath.Join(bundleDir, MainBundleFileGo)); err != nil {
		c.Problem = template.CheckNoBundle
		c.InitCommand = "toki init"
		if a.bundlePkgPath != config.DefaultBundlePkgPath {
			c.InitCommand += " -b " + c.Bundle
		}
		return c
	}
	catalogs, _ := filepath.Glob(filepath.Join(bundleDir, "catalog_*.arb"))
	c.NumLocales = len(catalogs)
	return c
}

// The cookie keeps the folders of the recent projects, the last one first,
// each query-escaped and joined by recentProjectsSep.
const (
	recentProjectsCookie = "toki-recent-projects"
	recentProjectsSep    = "&"
	maxRecentProjects    = 5
)

// readRecentProjects returns the recent projects from the cookie of r.
func readRecentProjects(r *http.Request) []string {
	c, err := r.Cookie(recentProjectsCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	var dirs []string
	for s := range strings.SplitSeq(c.Value, recentProjectsSep) {
		if dir, err := url.QueryUnescape(s); err == nil && dir != "" {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// recentProjects returns the first maxRecentProjects of dirs, each once.
func recentProjects(dirs []string) []string {
	var recent []string
	for _, dir := range dirs {
		if len(recent) == maxRecentProjects {
			break
		}
		if !slices.Contains(recent, dir) {
			recent = append(recent, dir)
		}
	}
	return recent
}

// setRecentProjectsCookie stores dirs in the cookie.
func setRecentProjectsCookie(sse datapages.SSE, dirs []string) error {
	var script strings.Builder
	writeUIPrefCookieScript(&script,
		recentProjectsCookie, recentProjectsCookieValue(dirs))
	return sse.ExecuteScript(script.String())
}

// recentProjectsCookieValue encodes dirs for the cookie.
func recentProjectsCookieValue(dirs []string) string {
	var value strings.Builder
	for i, dir := range dirs {
		if i > 0 {
			value.WriteString(recentProjectsSep)
		}
		value.WriteString(url.QueryEscape(dir))
	}
	return value.String()
}
