package app

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/datapages"
	"github.com/romshark/icumsg"
	"github.com/romshark/tik/tik-go"
	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app/datapagesgen/href"
	"github.com/romshark/toki/editor/app/template"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/buildinfo"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/icu"
	tikutil "github.com/romshark/toki/internal/tik"
)

const MainBundleFileGo = "bundle_gen.go"

// EventUpdated is "editor.updated"
type EventUpdated struct {
	// SourceStateID is the stateID of the tab that triggered the change.
	// Empty for non-editor events (e.g. file watcher, build).
	SourceStateID string `json:"source_state_id"`
	// ChangedEditor is the editor ID (see [template.EditorID]) that
	// was just changed. The source tab leaves its signal alone to avoid
	// overwriting in-progress typing.
	ChangedEditor string `json:"changed_editor"`
}

// EventReset is "editor.reset"
type EventReset struct {
	// ResetEditor is set after a reset to force-update the CodeMirror content.
	ResetEditor string `json:"reseteditor"`
	ResetValue  string `json:"resetvalue"`
	TIKID       string `json:"tikid"`
	Locale      string `json:"locale"`
}

// EventPrefsChanged is "editor.prefs_changed"
//
// Dispatched when a tab changes UI prefs so every open tab re-applies.
// ThemeResolved is the source's matchMedia result (the server can't
// resolve "system" itself).
type EventPrefsChanged struct {
	Theme          string `json:"theme"`
	ThemeResolved  string `json:"theme_resolved"`
	Motion         string `json:"motion"`
	Contrast       string `json:"contrast"`
	UIFont         string `json:"ui_font"`
	EditorFont     string `json:"editor_font"`
	UIFontSize     string `json:"ui_font_size"`
	EditorFontSize string `json:"editor_font_size"`
}

// domainStats aggregates per-domain TIK status counts.
type domainStats struct {
	numTIKs, complete, incomplete, untranslated, outdated, invalid, changed int
}

// add adds the counts of o to s.
func (s *domainStats) add(o domainStats) {
	s.numTIKs += o.numTIKs
	s.complete += o.complete
	s.incomplete += o.incomplete
	s.untranslated += o.untranslated
	s.outdated += o.outdated
	s.invalid += o.invalid
	s.changed += o.changed
}

type App struct {
	lock             sync.Mutex
	env              []string
	dir              string
	bundlePkgPath    string
	hasher           *xxhash.Digest
	icuTokenizer     *icumsg.Tokenizer
	icuTokBuffer     []icumsg.Token
	tikParser        *tik.Parser
	tikICUTranslator *tik.ICUTranslator

	scan     *codeparse.Scan
	domains  *codeparse.DomainTree
	tiks     []*template.TIK
	tiksByID map[string]*template.TIK
	// catalogs and locales start with the default locale.
	catalogs []*template.Catalog
	locales  []locale.Tag
	// catalogPaths maps locales to the paths of their .arb files.
	catalogPaths map[string]string
	// numCorrupt is the number of native-locale messages that
	// disagree with the TIK (needs `toki repair`)
	numCorrupt int
	// numMissing is the number of native-locale messages missing
	// from ARB (needs `toki generate`)
	numMissing int
	repairErr  string
	// initErr is why the project can't be loaded, if it can't.
	initErr template.ProjectError

	// sourceErrors are populated when initErr is a source-error summary
	sourceErrors []template.SourceError

	// loading is true while the module is scanned in the background.
	loading atomic.Bool

	// searchTexts holds the text that a search matches each TIK by, in lower case,
	// at the index of the TIK in tiks. Searches fill in the empty ones.
	searchTexts []string

	// unwritten maps edited messages not yet written
	// to whether their active message changed.
	unwritten  map[*template.ICUMessage]bool
	buildPause pause
	// notify is the dispatcher of the last edit, nil before the first.
	notify datapages.Dispatcher[EventUpdated]
	// writeErr and buildErr are the errors of the last write and build.
	writeErr, buildErr string
	closed             bool           // See [App.Close].
	builds             sync.WaitGroup // Running builds.
	// buildLock serializes builds of the bundle. Take it after lock, never before.
	buildLock sync.Mutex

	// PickDirectory opens a native directory picker dialog with title.
	// Set by the Wails runner; nil in server mode.
	PickDirectory func(title string) (string, error)

	// OpenNewWindow opens a new native editor window pointed at the same
	// local server. Set by the Wails runner; nil in server mode.
	OpenNewWindow func()

	// SystemReader, set by the desktop app, renders its text in the language
	// of the terminal that started it until the user picks one.
	// Nil in server mode, where the languages each browser accepts decide.
	SystemReader toki.Reader

	// Build is the build of Toki. Set by editor.Setup.
	Build buildinfo.Info

	// BuildBundle regenerates the Go bundle from the catalogs. Set by editor.Setup.
	BuildBundle func(env []string, modDir, bundlePkgPath string) error

	// RepairBundle fixes corrupt native-locale entries by regenerating them
	// from TIK source. Set by editor.Setup. Returns the number of messages
	// repaired (0 if nothing was corrupt).
	RepairBundle func(env []string, modDir, bundlePkgPath string) (int, error)

	// RegenerateBundle runs `toki generate`'s logic programmatically to
	// bring the bundle back in sync with source code (adds missing native
	// ARB entries and regenerates Go). Set by editor.Setup.
	RegenerateBundle func(env []string, modDir, bundlePkgPath string) error
}

func NewApp(dir, bundlePkgPath string, env []string) *App {
	return &App{
		dir:              dir,
		bundlePkgPath:    bundlePkgPath,
		env:              env,
		unwritten:        make(map[*template.ICUMessage]bool),
		buildPause:       pause{delay: 2 * time.Second},
		hasher:           xxhash.New(),
		icuTokenizer:     new(icumsg.Tokenizer),
		tikParser:        tik.NewParser(),
		tikICUTranslator: tik.NewICUTranslator(),
	}
}

// IsLoading reports whether the module is being scanned.
func (a *App) IsLoading() bool {
	return a.loading.Load()
}

// SetLoading sets the loading state.
func (a *App) SetLoading(v bool) {
	a.loading.Store(v)
}

func (a *App) Dir() string {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.dir
}

// TryInit loads the bundle for the configured project directory into the
// App's in-memory state. Takes the App lock, then delegates to
// [App.tryInitLocked]. On success the editor is ready to serve pages; on
// failure the reason is stored in initErr (plus optionally sourceErrors /
// numCorrupt / numMissing) so the project-dir page can surface it.
func (a *App) TryInit() error {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.tryInitLocked()
}

// mustRedirectToProjectDir reports whether the editor should redirect the user
// to the project-dir page instead of letting them edit translations.
// True when the bundle is missing, out-of-sync with source, or corrupt.
func (a *App) mustRedirectToProjectDir() bool {
	return a.dir == "" || a.initErr.Kind != template.ProjectErrorNone ||
		a.numCorrupt > 0 || a.numMissing > 0
}

// tryInitLocked writes pending edits and reloads the project.
// On success it schedules a build, in case the last session ended before one.
func (a *App) tryInitLocked() error {
	_, _ = a.writeEditsLocked() // Failures show in the navbar.
	clear(a.unwritten)
	a.buildErr = ""
	a.initErr = template.ProjectError{}
	a.sourceErrors = nil
	a.numCorrupt = 0
	a.numMissing = 0
	a.tiks = nil
	a.catalogs = nil
	a.locales = nil
	a.catalogPaths = nil
	a.scan = nil
	a.domains = nil

	if a.dir == "" {
		return a.failInitLocked(template.ProjectError{Kind: template.ProjectErrorNoDir})
	}

	mainBundleFile := filepath.Join(a.dir, a.bundlePkgPath, MainBundleFileGo)
	switch _, err := os.Stat(mainBundleFile); {
	case errors.Is(err, os.ErrNotExist):
		return a.failInitLocked(template.ProjectError{
			Kind: template.ProjectErrorBundleMissing, Path: mainBundleFile,
		})
	case err != nil:
		return a.failInitLocked(template.ProjectError{
			Kind: template.ProjectErrorBundleCheck,
			Path: mainBundleFile,
			Err:  err.Error(),
		})
	}

	if err := a.loadLocked(); err != nil {
		return err
	}
	a.discoverDomainsLocked()
	if !a.closed {
		a.scheduleBuildLocked()
	}
	return nil
}

// failInitLocked keeps e for the project page to show and returns it.
// Caller holds a.lock.
func (a *App) failInitLocked(e template.ProjectError) error {
	a.initErr = e
	return e
}

// discoverDomainsLocked discovers .tokidomain.yml files in the project directory.
func (a *App) discoverDomainsLocked() {
	if a.dir == "" {
		return
	}
	domains, err := codeparse.DiscoverDomains(a.dir)
	if err != nil {
		return // Non-fatal: domains page will just be empty.
	}
	a.domains = domains
}

// loadLocked scans the module and loads its TIKs and catalogs.
func (a *App) loadLocked() error {
	parser := codeparse.NewParser(a.hasher, a.tikParser, a.tikICUTranslator)
	scan, err := parser.Parse(a.env, a.dir, "./...", a.bundlePkgPath)
	if err != nil {
		return a.failInitLocked(template.ProjectError{
			Kind: template.ProjectErrorAnalyze, Err: err.Error(),
		})
	}
	if scan.SourceErrors.Len() > 0 {
		_ = scan.SourceErrors.Access(func(s []codeparse.SourceError) error {
			a.sourceErrors = make([]template.SourceError, len(s))
			for i, se := range s {
				a.sourceErrors[i] = template.SourceError{
					File: se.Filename,
					Line: se.Line,
					Col:  se.Column,
					Err:  se.Err.Error(),
				}
			}
			return nil
		})
		return a.failInitLocked(template.ProjectError{Kind: template.ProjectErrorSource})
	}

	a.scan = scan
	a.ensureNativeCatalogExists(scan)
	if err := a.buildTemplateDataFromScanLocked(); err != nil {
		return a.failInitLocked(template.ProjectError{
			Kind: template.ProjectErrorAnalyze, Err: err.Error(),
		})
	}
	a.numCorrupt, a.numMissing = a.nativeCatalogStatusCounts()
	return nil
}

// buildTemplateDataFromScanLocked builds template data structures from a.scan.
func (a *App) buildTemplateDataFromScanLocked() error {
	scan := a.scan
	defaultLocale := scan.DefaultLocale

	// The default locale first, the rest in file order.
	scanCatalogs := slices.Collect(scan.Catalogs.SeqRead())
	if i := slices.IndexFunc(scanCatalogs, func(c *codeparse.Catalog) bool {
		return c.ARB.Locale == defaultLocale
	}); i > 0 {
		c := scanCatalogs[i]
		copy(scanCatalogs[1:i+1], scanCatalogs[:i])
		scanCatalogs[0] = c
	}
	a.locales = make([]locale.Tag, len(scanCatalogs))
	a.catalogs = make([]*template.Catalog, len(scanCatalogs))
	a.catalogPaths = make(map[string]string, len(scanCatalogs))
	for i, c := range scanCatalogs {
		a.locales[i] = c.ARB.Locale
		a.catalogs[i] = &template.Catalog{
			Locale:  c.ARB.Locale.String(),
			Default: c.ARB.Locale == defaultLocale,
		}
		a.catalogPaths[a.catalogs[i].Locale] = c.ARBFilePath
	}
	a.tiks = make([]*template.TIK, 0, scan.TextIndexByID.Len())
	a.searchTexts = nil

	dirPrefix := a.dir + string(filepath.Separator)
	for _, i := range scan.TextIndexByID.SeqRead() {
		t := scan.Texts.At(i)
		occurrences := make([]template.SourceOccurrence, len(t.Positions))
		for j, pos := range t.Positions {
			displayFile := pos.Filename
			if rel, ok := strings.CutPrefix(displayFile, dirPrefix); ok {
				displayFile = rel
			}
			occurrences[j] = template.SourceOccurrence{
				File:        pos.Filename,
				DisplayFile: displayFile,
				Line:        pos.Line,
				Column:      pos.Column,
			}
		}
		var domainFullName string
		if t.Domain != nil {
			domainFullName = t.Domain.FullName()
		}
		sig, err := icu.TIKSignature(a.tikICUTranslator, t.TIK)
		if err != nil {
			return err
		}
		tmplTIK := &template.TIK{
			ID:          t.IDHash,
			TIK:         t.TIK.Raw,
			Signature:   sig,
			Description: t.Description(),
			Domain:      domainFullName,
			Kinds:       tikKinds(t.TIK),
			ICU:         make([]*template.ICUMessage, 0, len(a.catalogs)),
			Occurrences: occurrences,
		}
		for i, c := range scanCatalogs {
			m := c.ARB.Messages[t.IDHash]
			isReadOnly := false
			if c.ARB.Locale == defaultLocale {
				isReadOnly = tikutil.ProducesCompleteICU(defaultLocale, t.TIK)
			}
			previousSource, previousMessage, _ := codeparse.Previous(m)
			tmplMsg := &template.ICUMessage{
				ID:              t.IDHash,
				Catalog:         a.catalogs[i],
				Message:         m.ICUMessage,
				Active:          m.ICUMessage,
				IsReadOnly:      isReadOnly,
				PreviousSource:  previousSource,
				PreviousMessage: previousMessage,
			}
			if draft, ok := codeparse.Draft(m); ok {
				tmplMsg.Message = draft
			}
			a.validateLocked(tmplMsg, a.locales[i], sig)
			tmplTIK.ICU = append(tmplTIK.ICU, tmplMsg)
		}
		a.tiks = append(a.tiks, tmplTIK)
	}
	sort.Slice(a.tiks, func(i, j int) bool {
		return a.tiks[i].ID < a.tiks[j].ID
	})
	a.tiksByID = make(map[string]*template.TIK, len(a.tiks))
	for _, tk := range a.tiks {
		a.tiksByID[tk.ID] = tk
	}
	return nil
}

// SetDir opens the project in dir.
func (a *App) SetDir(dir string) error {
	a.lock.Lock()
	defer a.lock.Unlock()
	a.dir = dir
	return a.tryInitLocked()
}

// editorSignals patches $editor.<tikID>.<locale> on each client.
type editorSignals struct {
	Editor map[string]map[string]string `json:"editor"`
}

// editorSignalsFor builds the $editor patch for tiks, omitting excludeEditor
// (see [template.EditorID]) so the source tab's in-progress typing
// isn't raced by its own echo.
func editorSignalsFor(
	tiks []template.TIK, excludeEditor string,
) map[string]map[string]string {
	m := make(map[string]map[string]string, len(tiks))
	for i := range tiks {
		var inner map[string]string
		for _, msg := range tiks[i].ICU {
			if template.EditorID(tiks[i].ID, msg.Catalog.Locale) == excludeEditor {
				continue
			}
			if inner == nil {
				inner = make(map[string]string, len(tiks[i].ICU))
			}
			inner[msg.Catalog.Locale] = msg.Message
		}
		if inner != nil {
			m[tiks[i].ID] = inner
		}
	}
	return m
}

func (*App) Head(r *http.Request) datapages.Head {
	p := ReadUIPrefs(r)
	return template.Head(template.UIPrefs{
		Theme:             p.Theme,
		Motion:            p.Motion,
		Contrast:          p.Contrast,
		UIFont:            p.UIFont,
		EditorFont:        p.EditorFont,
		UIFontSize:        p.UIFontSize,
		EditorFontSize:    p.EditorFontSize,
		UIFontCSS:         p.UIFontFamily(),
		EditorFontCSS:     p.EditorFontFamily(),
		UIFontSizeCSS:     p.UIFontSizeCSS(),
		EditorFontSizeCSS: p.EditorFontSizeCSS(),
		SidebarWidthCSS:   p.SidebarWidthCSS(),
	})
}

// setMessageFromTab applies an editor change made in the tab identified by
// stateID and notifies every tab. The pages' POSTSet actions share it.
func (a *App) setMessageFromTab(
	id, locale, newMessage, stateID string,
	updated datapages.Dispatcher[EventUpdated],
) error {
	if err := a.setMessage(id, locale, newMessage); err != nil {
		return err
	}
	a.save(updated)
	return updated.Dispatch(EventUpdated{
		SourceStateID: stateID,
		ChangedEditor: template.EditorID(id, locale),
	})
}

// setMessage sets the draft of TIK id in locale.
func (a *App) setMessage(id, locale, newMessage string) error {
	a.lock.Lock()
	defer a.lock.Unlock()
	return a.setMessageLocked(id, locale, newMessage)
}

// setMessageLocked is [App.setMessage] for callers holding a.lock.
func (a *App) setMessageLocked(id, locale, newMessage string) error {
	if id == "" || locale == "" {
		return datapages.ErrBadRequest
	}

	iCatalog := slices.IndexFunc(a.catalogs, func(c *template.Catalog) bool {
		return c.Locale == locale
	})
	if iCatalog == -1 {
		return datapages.ErrBadRequest
	}
	iTIK := slices.IndexFunc(a.tiks, func(t *template.TIK) bool {
		return t.ID == id
	})
	if iTIK == -1 {
		return datapages.ErrBadRequest
	}
	tk := a.tiks[iTIK]

	iICUMsg := slices.IndexFunc(tk.ICU, func(m *template.ICUMessage) bool {
		return m.Catalog == a.catalogs[iCatalog]
	})
	icuMsg := tk.ICU[iICUMsg]

	if icuMsg.Message == newMessage {
		return nil
	}
	if icuMsg.IsReadOnly {
		return datapages.ErrForbidden // The TIK fully determines the message.
	}

	icuMsg.Message = newMessage
	a.messageChangedLocked(iTIK, icuMsg, a.locales[iCatalog])
	return nil
}

// validateLocked sets the syntax error and the problems of msg,
// a message in locale with signature sig. Caller holds a.lock.
func (a *App) validateLocked(
	msg *template.ICUMessage, locale locale.Tag, sig icu.Signature,
) {
	msg.Error, msg.Problems, msg.ArgProblems = nil, nil, nil
	if msg.Message == "" && !msg.Catalog.Default {
		return // The bundle falls back to the message of another locale.
	}
	var err error
	a.icuTokBuffer, err = a.icuTokenizer.Tokenize(locale, a.icuTokBuffer[:0], msg.Message)
	if err != nil {
		msg.Error = &template.ICUError{Index: a.icuTokenizer.Pos(), Err: err}
		return
	}
	msg.Problems = icu.Analyze(
		locale, msg.Message, a.icuTokBuffer, codeparse.ICUSelectOptions,
	)
	msg.ArgProblems = sig.Check(icu.Args(msg.Message, a.icuTokBuffer))
}

// messageChangedLocked revalidates msg, the message in locale of a.tiks[iTIK],
// and queues it for writing.
func (a *App) messageChangedLocked(
	iTIK int, msg *template.ICUMessage, locale locale.Tag,
) {
	a.validateLocked(msg, locale, a.tiks[iTIK].Signature)
	if a.searchTexts != nil {
		a.searchTexts[iTIK] = ""
	}
	if _, ok := a.unwritten[msg]; !ok {
		a.unwritten[msg] = false // Only the draft changed.
	}
}

// applyDraftLocked makes the draft of msg its active message
// and reports whether it could.
func (a *App) applyDraftLocked(msg *template.ICUMessage) bool {
	if !msg.CanApply() {
		return false
	}
	msg.Active = msg.Message
	a.unwritten[msg] = true
	return true
}

// searchLocked returns the TIKs of a.tiks, in their order, whose ID, TIK,
// description or current messages contain all words, ignoring case.
// The words are in lower case. It scans a chunk of the TIKs on each processor.
func (a *App) searchLocked(words []string) []*template.TIK {
	if a.searchTexts == nil {
		a.searchTexts = make([]string, len(a.tiks))
	}
	matched := make([]bool, len(a.tiks))
	n := runtime.GOMAXPROCS(0)
	chunk := (len(a.tiks) + n - 1) / n
	var wg sync.WaitGroup
	for start := 0; start < len(a.tiks); start += chunk {
		end := min(start+chunk, len(a.tiks))
		wg.Go(func() {
			for i := start; i < end; i++ {
				text := a.searchTexts[i]
				if text == "" {
					text = searchText(a.tiks[i])
					a.searchTexts[i] = text
				}
				matched[i] = containsAll(text, words)
			}
		})
	}
	wg.Wait()

	var found []*template.TIK
	for i, ok := range matched {
		if ok {
			found = append(found, a.tiks[i])
		}
	}
	return found
}

// searchText returns the ID, TIK, description and current messages of tk in lower case.
// Spaces, which no search word holds, separate them.
func searchText(tk *template.TIK) string {
	var sb strings.Builder
	sb.WriteString(tk.ID)
	sb.WriteByte(' ')
	sb.WriteString(tk.TIK)
	sb.WriteByte(' ')
	sb.WriteString(tk.Description)
	for _, msg := range tk.ICU {
		sb.WriteByte(' ')
		sb.WriteString(msg.Message)
	}
	return strings.ToLower(sb.String())
}

// containsAll reports whether text contains all words.
func containsAll(text string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// POSTReset is /reset/{$}
func (a *App) POSTReset(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
	reset datapages.Dispatcher[EventReset],
	signals datapages.Signals[struct {
		ResetTIKID  string `json:"resettikid"`
		ResetLocale string `json:"resetlocale"`
	}],
) error {
	id := signals.Values.ResetTIKID
	locale := signals.Values.ResetLocale
	resetValue, err := a.resetMessage(id, locale)
	if err != nil {
		return err
	}
	a.save(updated)
	return errors.Join(
		updated.Dispatch(EventUpdated{}),
		reset.Dispatch(EventReset{
			ResetEditor: template.EditorID(id, locale),
			ResetValue:  resetValue,
			TIKID:       id,
			Locale:      locale,
		}),
	)
}

// resetMessage discards the draft of TIK id in locale and returns the original.
func (a *App) resetMessage(id, locale string) (string, error) {
	a.lock.Lock()
	defer a.lock.Unlock()
	msg := a.messageLocked(id, locale)
	if msg == nil {
		return "", datapages.ErrBadRequest
	}
	if err := a.setMessageLocked(id, locale, msg.Active); err != nil {
		return "", err
	}
	return msg.Active, nil
}

// ResetSync is embedded by the pages that show ICU editors so a reset in
// any tab puts the original message back into every editor showing it.
type ResetSync struct{ App *App }

func (ResetSync) OnReset(event EventReset, sse datapages.SSE) error {
	if event.ResetEditor == "" {
		return nil
	}
	return sse.PatchSignals(struct {
		ResetDoneTIKID  string                       `json:"resetdonetikid"`
		ResetDoneLocale string                       `json:"resetdonelocale"`
		Editor          map[string]map[string]string `json:"editor"`
	}{
		ResetDoneTIKID:  event.TIKID,
		ResetDoneLocale: event.Locale,
		Editor: map[string]map[string]string{
			event.TIKID: {event.Locale: event.ResetValue},
		},
	})
}

// POSTUsePreviousTranslation is /use-previous-translation/{$}
//
// It sets an outdated message to its previous translation.
func (a *App) POSTUsePreviousTranslation(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
	query datapages.Query[struct {
		TIKID  string `query:"t"`
		Locale string `query:"l"`
	}],
) error {
	err := a.usePreviousTranslation(query.Values.TIKID, query.Values.Locale)
	if err != nil {
		return err
	}
	a.save(updated)
	// No SourceStateID: the editor of the acting tab updates too.
	return updated.Dispatch(EventUpdated{})
}

// usePreviousTranslation sets the message of TIK id in locale
// to its [template.ICUMessage.PreviousMessage].
func (a *App) usePreviousTranslation(id, locale string) error {
	a.lock.Lock()
	defer a.lock.Unlock()

	msg := a.messageLocked(id, locale)
	if msg == nil || msg.PreviousMessage == "" {
		return datapages.ErrBadRequest
	}
	return a.setMessageLocked(id, locale, msg.PreviousMessage)
}

// messageLocked returns the message of TIK id in locale, or nil.
func (a *App) messageLocked(id, locale string) *template.ICUMessage {
	tk := a.tiksByID[id]
	if tk == nil {
		return nil
	}
	i := slices.IndexFunc(tk.ICU, func(m *template.ICUMessage) bool {
		return m.Catalog.Locale == locale
	})
	if i == -1 {
		return nil
	}
	return tk.ICU[i]
}

// POSTApplyDraft is /apply-draft/{$}
func (a *App) POSTApplyDraft(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
	query datapages.Query[struct {
		TIKID  string `query:"t"`
		Locale string `query:"l"`
	}],
) error {
	if err := a.applyDraft(query.Values.TIKID, query.Values.Locale); err != nil {
		return err
	}
	a.save(updated)
	return updated.Dispatch(EventUpdated{})
}

// applyDraft applies the draft of TIK id in locale.
func (a *App) applyDraft(id, locale string) error {
	a.lock.Lock()
	defer a.lock.Unlock()
	msg := a.messageLocked(id, locale)
	if msg == nil || !a.applyDraftLocked(msg) {
		return datapages.ErrBadRequest
	}
	return nil
}

// POSTApplyDrafts is /apply-drafts/{$}
func (a *App) POSTApplyDrafts(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
) error {
	a.applyDrafts()
	a.save(updated)
	return updated.Dispatch(EventUpdated{})
}

func (a *App) applyDrafts() {
	a.lock.Lock()
	defer a.lock.Unlock()
	for _, tk := range a.tiks {
		for _, m := range tk.ICU {
			a.applyDraftLocked(m)
		}
	}
}

// POSTDiscardDrafts is /discard-drafts/{$}
func (a *App) POSTDiscardDrafts(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
) error {
	a.discardDrafts()
	a.save(updated)
	// No SourceStateID: the editors of the acting tab update too.
	return updated.Dispatch(EventUpdated{})
}

// discardDrafts sets the messages with drafts that can be applied
// back to their active messages.
func (a *App) discardDrafts() {
	a.lock.Lock()
	defer a.lock.Unlock()
	for iTIK, tk := range a.tiks {
		for i, m := range tk.ICU {
			if m.CanApply() {
				m.Message = m.Active
				a.messageChangedLocked(iTIK, m, a.locales[i])
			}
		}
	}
}

// POSTRepair is /repair/{$}
func (a *App) POSTRepair(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
) (redirect datapages.Redirect, err error) {
	a.lock.Lock()
	a.repairErr = ""
	if a.numCorrupt > 0 {
		if err := a.repairCorruptLocked(); err != nil {
			a.repairErr = err.Error()
		}
	}
	a.lock.Unlock()
	return toDashboard(updated)
}

// POSTRegenerate is /regenerate/{$}
func (a *App) POSTRegenerate(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
) (redirect datapages.Redirect, err error) {
	a.lock.Lock()
	a.repairErr = ""
	if a.numMissing > 0 {
		if err := a.regenerateLocked(); err != nil {
			a.repairErr = err.Error()
		}
	}
	a.lock.Unlock()
	return toDashboard(updated)
}

// toDashboard notifies every tab that the bundle changed and sends the
// client to the dashboard, which forwards it to the project-dir page
// while the bundle still needs attention.
func toDashboard(
	updated datapages.Dispatcher[EventUpdated],
) (datapages.Redirect, error) {
	if err := updated.Dispatch(EventUpdated{}); err != nil {
		return datapages.Redirect{}, err
	}
	return datapages.Redirect{URL: href.PageIndex()}, nil
}

// POSTOpenNewWindow is /open-new-window/{$}
//
// Only meaningful in hybrid (Wails) mode: opens a second native editor
// window pointed at the same local server. No-op in web/server mode.
func (a *App) POSTOpenNewWindow(r *http.Request) error {
	if a.OpenNewWindow == nil {
		return nil
	}
	a.OpenNewWindow()
	return nil
}

// buildDashboardStatsLocked returns the dashboard statistics,
// with the locales sorted by localeOrder.
func (a *App) buildDashboardStatsLocked(localeOrder []string) template.DashboardStats {
	s := template.DashboardStats{
		IsHybrid:   a.OpenNewWindow != nil,
		Dir:        a.dir,
		NumTIKs:    len(a.tiks),
		NumLocales: len(a.catalogs),
		SaveStatus: a.saveStatusLocked(),
	}

	// Build per-locale stats.
	catalogs := a.orderedCatalogsLocked(localeOrder)
	localeStats := make([]template.LocaleStats, len(catalogs))
	for i, c := range catalogs {
		localeStats[i] = template.LocaleStats{
			Locale:  c.Locale,
			Default: c.Default,
		}
	}

	for _, tk := range a.tiks {
		st := a.tikStatusFlags(tk, nil)

		for _, m := range tk.ICU {
			for li := range localeStats {
				if localeStats[li].Locale != m.Catalog.Locale {
					continue
				}
				if m.Draft() {
					localeStats[li].Changed++
				}
				switch {
				case m.Outdated():
					localeStats[li].Outdated++
				case m.Message == "":
					localeStats[li].Untranslated++
				case m.Invalid():
					localeStats[li].Invalid++
				case len(m.Problems) > 0:
					localeStats[li].Incomplete++
				default:
					localeStats[li].Complete++
				}
				break
			}
		}
		if st.untranslated {
			s.NumUntranslated++
		}
		if st.outdated {
			s.NumOutdated++
		}
		if st.incomplete {
			s.NumIncomplete++
		}
		if st.invalid {
			s.NumInvalid++
		}
		if st.complete() {
			s.NumComplete++
		}
	}

	for i := range localeStats {
		ls := &localeStats[i]
		total := ls.Complete + ls.Incomplete + ls.Untranslated + ls.Outdated + ls.Invalid
		if total > 0 {
			ls.Completeness = float64(ls.Complete) / float64(total)
		}
		if ls.Default {
			s.DefaultLocale = ls.Locale
		}
	}
	s.Locales = localeStats

	if s.NumTIKs > 0 {
		s.Completeness = float64(s.NumComplete) / float64(s.NumTIKs)
	}

	if a.domains != nil {
		s.NumDomains = a.domains.Len()
		s.Domains = a.buildDomainInfos()
	}

	return s
}

// nativeCatalogStatusCounts returns (corrupt, missing) counts from the
// scan's native catalog. Zero for both when scan is nil or no native
// catalog exists. "Corrupt" means ARB entries disagree with the TIK;
// "missing" means TIKs exist in source but have no ARB entry.
func (a *App) nativeCatalogStatusCounts() (corrupt, missing int) {
	if a.scan == nil {
		return 0, 0
	}
	for c := range a.scan.Catalogs.SeqRead() {
		if c.ARB.Locale == a.scan.DefaultLocale {
			return int(c.MessagesCorrupt.Load()), int(c.MessagesMissing.Load())
		}
	}
	return 0, 0
}

// ensureNativeCatalogExists creates an empty native catalog in the scan
// if the ARB file is missing. This allows detectCorruptMessages to flag
// every message as corrupt so the repair flow can regenerate the file.
func (a *App) ensureNativeCatalogExists(scan *codeparse.Scan) {
	for c := range scan.Catalogs.SeqRead() {
		if c.ARB.Locale == scan.DefaultLocale {
			return
		}
	}
	scan.Catalogs.Append(&codeparse.Catalog{
		ARB: &arb.File{
			Locale:   scan.DefaultLocale,
			Messages: make(map[string]arb.Message),
		},
		ARBFilePath: filepath.Join(
			a.dir, a.bundlePkgPath,
			fmt.Sprintf("catalog_%s.arb", scan.DefaultLocale),
		),
	})
}

// PageError404 is /error404/
type PageError404 struct{ App *App }

func (p PageError404) GET(r *http.Request) (
	body datapages.Component, docAttrs datapages.DocumentAttrs, err error,
) {
	tr := p.App.readerFor(r)
	return template.PageNotFound(tr), documentAttrs(tr), nil
}

func serializeShownSignal(m map[string]bool) string {
	if m == nil {
		return ""
	}
	var keys []string
	for k, v := range m {
		if v {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return "-"
	}
	return strings.Join(keys, ",")
}

// parseShownParam parses the shown locales or domains of a URL
// into the map format expected by buildFilteredDataIndex:
// "" shows all (nil map), "-" none (empty map) and "a,b" those listed.
// See [serializeShownSignal].
func parseShownParam(s string) map[string]bool {
	if s == "" {
		return nil
	}
	if s == "-" {
		return map[string]bool{}
	}
	m := make(map[string]bool)
	for l := range strings.SplitSeq(s, ",") {
		l = strings.TrimSpace(l)
		if l != "" {
			m[l] = true
		}
	}
	return m
}

// parseChoicesParam parses the shown statuses or kinds of a URL
// like [parseShownParam], but none shows all: the filter can't hide every TIK.
func parseChoicesParam(s string) map[string]bool {
	m := parseShownParam(s)
	if len(m) == 0 {
		return nil
	}
	return m
}

// domainSignalKey encodes a domain's full name as a Datastar signal key.
// Domain names may contain any character. Hex keeps the key an identifier
// that decodes back to the name without collisions.
func domainSignalKey(fullName string) string {
	return "d" + hex.EncodeToString([]byte(fullName))
}

// normalizeDomainsSignal converts Datastar signal keys back to the full
// domain names used internally, dropping keys that don't decode. See [domainSignalKey].
func normalizeDomainsSignal(m map[string]bool) map[string]bool {
	if m == nil {
		return nil
	}
	out := make(map[string]bool, len(m))
	for k, v := range m {
		h, ok := strings.CutPrefix(k, "d")
		if !ok {
			continue
		}
		name, err := hex.DecodeString(h)
		if err != nil {
			continue
		}
		out[string(name)] = v
	}
	return out
}

func (a *App) regenerateLocked() error {
	if a.RegenerateBundle == nil {
		return errors.New(
			"regenerate is not available: no RegenerateBundle callback configured")
	}
	return a.rebuildLocked(func() error {
		return a.RegenerateBundle(a.env, a.dir, a.bundlePkgPath)
	})
}

func (a *App) repairCorruptLocked() error {
	if a.RepairBundle == nil {
		return errors.New("repair is not available: no RepairBundle callback configured")
	}
	return a.rebuildLocked(func() error {
		_, err := a.RepairBundle(a.env, a.dir, a.bundlePkgPath)
		return err
	})
}

// rebuildLocked writes pending edits, runs fix and rescans the module.
func (a *App) rebuildLocked(fix func() error) error {
	if _, err := a.writeEditsLocked(); err != nil {
		return err
	}
	a.buildLock.Lock()
	err := fix()
	a.buildLock.Unlock()
	if err != nil {
		return err
	}

	// Re-parse to rebuild in-memory state from the on-disk bundle.
	parser := codeparse.NewParser(a.hasher, a.tikParser, a.tikICUTranslator)
	scan, err := parser.Parse(a.env, a.dir, "./...", a.bundlePkgPath)
	if err != nil {
		return fmt.Errorf("re-parsing: %w", err)
	}
	a.scan = scan
	if err := a.buildTemplateDataFromScanLocked(); err != nil {
		return err
	}
	a.numCorrupt, a.numMissing = a.nativeCatalogStatusCounts()
	return nil
}

// buildTIKForDisplay returns tk with the messages of the shown locales,
// in the order of catalogs.
func buildTIKForDisplay(
	tk *template.TIK, catalogs []*template.Catalog, showLocales map[string]bool,
) template.TIK {
	tmplTIK := template.TIK{
		ID:          tk.ID,
		TIK:         tk.TIK,
		Description: tk.Description,
		Domain:      tk.Domain,
		ICU:         make([]*template.ICUMessage, 0, len(catalogs)),
	}
	for _, c := range catalogs {
		if showLocales != nil {
			if shown, ok := showLocales[c.Locale]; !ok || !shown {
				continue
			}
		}
		for _, msg := range tk.ICU {
			if msg.Catalog != c {
				continue
			}
			if msg.Invalid() {
				tmplTIK.IsInvalid = true
			} else if len(msg.Problems) > 0 {
				tmplTIK.IsIncomplete = true
			}
			if msg.Untranslated() {
				tmplTIK.IsUntranslated = true
			}
			if msg.Outdated() {
				tmplTIK.IsOutdated = true
			}
			if msg.Draft() {
				tmplTIK.IsChanged = true
			}
			tmplTIK.ICU = append(tmplTIK.ICU, msg)
			break
		}
	}
	tmplTIK.IsComplete = !tmplTIK.IsIncomplete &&
		!tmplTIK.IsUntranslated &&
		!tmplTIK.IsOutdated &&
		!tmplTIK.IsInvalid
	return tmplTIK
}

// buildFilteredDataIndex builds a DataIndex with server-side filtering and pagination.
// Only TIKs within the current page get full ICU validation;
// the rest are just counted for filter stats.
//
// When searchQuery has words, only the TIKs that contain all of them are filtered.
// The locales are sorted by localeOrder.
func (a *App) buildFilteredDataIndex(
	showStatuses, showKinds, showLocales, showDomains map[string]bool,
	pageIdx, pageSize int, searchQuery string, localeOrder []string,
) template.DataIndex {
	data := template.DataIndex{
		IsHybrid:      a.OpenNewWindow != nil,
		Dir:           a.dir,
		Catalogs:      a.orderedCatalogsLocked(localeOrder),
		ShownLocales:  showLocales,
		ShownDomains:  showDomains,
		ShownStatuses: showStatuses,
		ShownKinds:    showKinds,
		SaveStatus:    a.saveStatusLocked(),
		PageSize:      template.NormalizePageSize(pageSize),
		SearchQuery:   searchQuery,
	}

	if a.domains != nil {
		numTIKs := make(map[string]int, a.domains.Len())
		for _, tk := range a.tiks {
			numTIKs[tk.Domain]++
		}
		for _, d := range domainRoots(a.domains) {
			data.Domains = append(data.Domains, domainFilter(d, numTIKs))
		}
	}

	candidates := a.tiks
	if words := strings.Fields(strings.ToLower(searchQuery)); len(words) > 0 {
		candidates = a.searchLocked(words)
	}
	return a.buildFilterDataIndex(data, candidates, showLocales, pageIdx)
}

// buildFilterDataIndex filters candidates, counting them for filter stats,
// and builds the requested page of the result.
func (a *App) buildFilterDataIndex(
	data template.DataIndex, candidates []*template.TIK,
	showLocales map[string]bool, pageIdx int,
) template.DataIndex {
	filtered := make([]int, 0, len(candidates))
	data.NumKinds = make(map[string]int)
	for i, tk := range candidates {
		// Domain filter: skip TIKs not in any shown domain.
		if data.ShownDomains != nil && !data.ShownDomains[tk.Domain] {
			continue
		}
		st := a.tikStatusFlags(tk, showLocales)
		statusShown := data.ShownStatuses == nil || st.matches(data.ShownStatuses)
		kindShown := data.ShownKinds == nil || anyShown(tk.Kinds, data.ShownKinds)

		// Each filter counts the TIKs that the other filter shows.
		if kindShown {
			st.count(&data)
		}
		if statusShown {
			for _, k := range tk.Kinds {
				data.NumKinds[k]++
			}
		}

		if statusShown && kindShown {
			filtered = append(filtered, i)
		}
	}

	data.TotalFiltered = len(filtered)

	// Clamp page index.
	if pageIdx < 0 {
		pageIdx = 0
	}
	// An empty result still has its one (empty) first page.
	pageIdx = min(pageIdx, max(data.TotalPages()-1, 0))
	data.PageIdx = pageIdx

	start := pageIdx * data.PageSize
	end := min(start+data.PageSize, len(filtered))

	// Build full TIKs only for the current page.
	for _, idx := range filtered[start:end] {
		tk := buildTIKForDisplay(candidates[idx], data.Catalogs, showLocales)
		data.TIKs = append(data.TIKs, tk)
	}

	return data
}

// anyShown reports whether shown has any of kinds.
func anyShown(kinds []string, shown map[string]bool) bool {
	for _, k := range kinds {
		if shown[k] {
			return true
		}
	}
	return false
}

// tikKinds returns the kinds of the placeholders of t in order of first use,
// or [template.KindPlain] if it has none.
func tikKinds(t tik.TIK) []string {
	var kinds []string
	for _, tok := range t.Placeholders() {
		var k string
		switch tok.Type {
		case tik.TokenTypeText:
			k = template.KindText
		case tik.TokenTypeTextWithGender:
			k = template.KindName
		case tik.TokenTypeInteger:
			k = template.KindInteger
		case tik.TokenTypeNumber:
			k = template.KindNumber
		case tik.TokenTypeCardinalPluralStart:
			k = template.KindPlural
		case tik.TokenTypeOrdinal:
			k = template.KindOrdinal
		case tik.TokenTypeDateFull, tik.TokenTypeDateLong,
			tik.TokenTypeDateMedium, tik.TokenTypeDateShort:
			k = template.KindDate
		case tik.TokenTypeTimeFull, tik.TokenTypeTimeLong,
			tik.TokenTypeTimeMedium, tik.TokenTypeTimeShort:
			k = template.KindTime
		case tik.TokenTypeCurrency:
			k = template.KindCurrency
		default:
			continue
		}
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	if kinds == nil {
		return []string{template.KindPlain}
	}
	return kinds
}

// tikStatus holds the states of the messages of a TIK.
type tikStatus struct {
	changed, untranslated, outdated, incomplete, invalid bool
}

// complete reports whether no message needs translating or fixing.
func (s tikStatus) complete() bool {
	return !s.untranslated && !s.outdated && !s.incomplete && !s.invalid
}

// count counts a TIK of status s in the numbers of the statuses of data.
func (s tikStatus) count(data *template.DataIndex) {
	if s.complete() {
		data.NumComplete++
	}
	if s.incomplete {
		data.NumIncomplete++
	}
	if s.untranslated {
		data.NumUntranslated++
	}
	if s.outdated {
		data.NumOutdated++
	}
	if s.invalid {
		data.NumInvalid++
	}
	if s.changed {
		data.NumChanged++
	}
}

// matches reports whether s has any of the statuses in shown,
// as [template.StatusChanged].
func (s tikStatus) matches(shown map[string]bool) bool {
	return s.changed && shown[template.StatusChanged] ||
		s.complete() && shown[template.StatusComplete] ||
		s.incomplete && shown[template.StatusIncomplete] ||
		s.untranslated && shown[template.StatusUntranslated] ||
		s.outdated && shown[template.StatusOutdated] ||
		s.invalid && shown[template.StatusInvalid]
}

// tikStatusFlags computes status flags for a TIK without building the
// full display data. Used for fast counting in the first pass.
func (a *App) tikStatusFlags(tk *template.TIK, showLocales map[string]bool) tikStatus {
	var s tikStatus
	for _, m := range tk.ICU {
		if showLocales != nil {
			if shown, ok := showLocales[m.Catalog.Locale]; !ok || !shown {
				continue
			}
		}
		if m.Untranslated() {
			s.untranslated = true
		}
		if m.Outdated() {
			s.outdated = true
		}
		if m.Draft() {
			s.changed = true
		}
		if m.Invalid() {
			s.invalid = true
		} else if len(m.Problems) > 0 {
			s.incomplete = true
		}
	}
	return s
}

// buildDomainInfos returns the trees of the domains, with their counts.
// a.domains must not be nil.
func (a *App) buildDomainInfos() []template.DomainInfo {
	statsByName := make(map[string]*domainStats)

	for _, tk := range a.tiks {
		if tk.Domain == "" {
			continue
		}
		ds := statsByName[tk.Domain]
		if ds == nil {
			ds = &domainStats{}
			statsByName[tk.Domain] = ds
		}
		ds.numTIKs++
		st := a.tikStatusFlags(tk, nil)
		if st.changed {
			ds.changed++
		}
		if st.complete() {
			ds.complete++
		}
		if st.incomplete {
			ds.incomplete++
		}
		if st.untranslated {
			ds.untranslated++
		}
		if st.outdated {
			ds.outdated++
		}
		if st.invalid {
			ds.invalid++
		}
	}

	var infos []template.DomainInfo
	for _, d := range domainRoots(a.domains) {
		info, _ := buildDomainInfo(d, statsByName)
		infos = append(infos, info)
	}
	return infos
}

// buildDomainInfo recursively builds a DomainInfo tree for d, pulling
// counts from stats keyed by each domain's fully-qualified name.
// It returns the counts of d and its sub-domains, which the info holds too.
func buildDomainInfo(
	d *codeparse.Domain, stats map[string]*domainStats,
) (template.DomainInfo, domainStats) {
	fullName := d.FullName()
	info := template.DomainInfo{
		Name:        d.Name,
		Description: d.Description,
		Dir:         d.Dir,
		FullName:    fullName,
	}
	var ds domainStats
	if own := stats[fullName]; own != nil {
		ds = *own
	}
	for _, sub := range sortedDomains(d.SubDomains) {
		subInfo, subStats := buildDomainInfo(sub, stats)
		info.SubDomains = append(info.SubDomains, subInfo)
		ds.add(subStats)
	}
	info.NumTIKs = ds.numTIKs
	info.Complete = ds.complete
	info.Incomplete = ds.incomplete
	info.Untranslated = ds.untranslated
	info.Outdated = ds.outdated
	info.Invalid = ds.invalid
	info.Changed = ds.changed
	if ds.numTIKs > 0 {
		info.Completeness = float64(ds.complete) / float64(ds.numTIKs)
	}
	return info, ds
}

// domainFilter returns the filter of the sidebar for d and its sub-domains.
// numTIKs holds the number of TIKs directly in each domain by full name.
func domainFilter(d *codeparse.Domain, numTIKs map[string]int) template.DomainFilter {
	fullName := d.FullName()
	f := template.DomainFilter{
		FullName:  fullName,
		SignalKey: domainSignalKey(fullName),
		Name:      d.Name,
		NumTIKs:   numTIKs[fullName],
	}
	for _, sub := range sortedDomains(d.SubDomains) {
		f.SubDomains = append(f.SubDomains, domainFilter(sub, numTIKs))
	}
	return f
}

// domainRoots returns the domains of tree without a parent, sorted by name.
func domainRoots(tree *codeparse.DomainTree) []*codeparse.Domain {
	var roots []*codeparse.Domain
	for d := range tree.All() {
		if d.Parent == nil {
			roots = append(roots, d)
		}
	}
	return sortedDomains(roots)
}

// sortedDomains returns ds sorted by name.
func sortedDomains(ds []*codeparse.Domain) []*codeparse.Domain {
	return slices.SortedFunc(slices.Values(ds), func(a, b *codeparse.Domain) int {
		return strings.Compare(a.Name, b.Name)
	})
}
