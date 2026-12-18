package app

import (
	"cmp"
	"context"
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
	"github.com/romshark/toki/editor/indexdb"
	"github.com/romshark/toki/internal/arb"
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

// BundleEdit describes a pending in-memory edit to an ARB message.
// The editor collects these from user input and hands them to the
// bundle-build orchestrator, which persists them and regenerates Go code.
type BundleEdit struct {
	Locale  string // BCP 47 locale tag (matches ARB locale).
	TIKID   string // TIK message ID.
	Message string // Updated ICU message.
}

// domainStats aggregates per-domain TIK status counts.
type domainStats struct {
	numTIKs, complete, incomplete, untranslated, outdated, invalid, changed int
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
	catalogs []*template.Catalog
	locales  []locale.Tag
	// localeOrder is the order of the locales that the user set, kept in
	// the index DB. See [App.sortLocalesLocked].
	localeOrder []string
	changed     []*template.ICUMessage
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

	// loading is true while the index DB is being rebuilt in the background.
	loading atomic.Bool

	// indexDB is the SQLite index database. Nil if not configured.
	indexDB *indexdb.DB

	// searchTexts holds the text that a search matches each TIK by, in lower case,
	// at the index of the TIK in tiks. Searches fill in the empty ones.
	searchTexts []string

	// Build bundle state (protected by lock).
	building      bool
	buildErr      string
	buildDuration time.Duration

	// PickDirectory opens a native directory picker dialog with title.
	// Set by the Wails runner; nil in server mode.
	PickDirectory func(title string) (string, error)

	// OpenNewWindow opens a new native editor window pointed at the same
	// local server. Set by the Wails runner; nil in server mode.
	OpenNewWindow func()

	// SystemReader renders the text of the desktop app in the language of
	// the terminal that started it, unless the user picks another language.
	// Set by `toki edit` before it serves. Nil in server mode, where the
	// languages each browser accepts decide.
	SystemReader toki.Reader

	// Version is the Toki version string. Set by editor.Setup.
	Version string

	// ApplyChangesAndBuild persists the supplied ARB edits and regenerates
	// the Go bundle. Set by editor.Setup. Returns the post-build scan so
	// the editor can refresh its in-memory state. See internal/app for
	// the actual implementation.
	ApplyChangesAndBuild func(
		env []string, modDir, bundlePkgPath string, edits []BundleEdit,
	) (*codeparse.Scan, error)

	// GenerateGoBundle regenerates the Go bundle from a scan produced by
	// a prior parse. Set by editor.Setup. Used by the repair flow only.
	GenerateGoBundle func(bundlePkgPath string, scan *codeparse.Scan) error

	// RepairBundle fixes corrupt native-locale entries by regenerating them
	// from TIK source. Set by editor.Setup. Returns the number of messages
	// repaired (0 if nothing was corrupt).
	RepairBundle func(env []string, modDir, bundlePkgPath string) (int, error)

	// RegenerateBundle runs `toki generate`'s logic programmatically to
	// bring the bundle back in sync with source code (adds missing native
	// ARB entries and regenerates Go). Set by editor.Setup.
	RegenerateBundle func(env []string, modDir, bundlePkgPath string) error
}

func NewApp(dir, bundlePkgPath string, env []string, db *indexdb.DB) *App {
	return &App{
		dir:              dir,
		bundlePkgPath:    bundlePkgPath,
		env:              env,
		indexDB:          db,
		localeOrder:      storedLocaleOrder(db),
		hasher:           xxhash.New(),
		icuTokenizer:     new(icumsg.Tokenizer),
		tikParser:        tik.NewParser(tik.DefaultConfig),
		tikICUTranslator: tik.NewICUTranslator(tik.DefaultConfig),
	}
}

// IsLoading returns true while the index DB is being rebuilt.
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

// tryInitLocked resets all derived state and then tries to load the bundle:
// the fast path restores catalogs/TIKs/messages from the index DB when the
// project checksum + schema + toki version all match; otherwise it falls back
// to a full codeparse-driven rebuild. Domain discovery runs in both paths.
// Must be called with a.lock held.
func (a *App) tryInitLocked() error {
	a.initErr = template.ProjectError{}
	a.sourceErrors = nil
	a.changed = nil
	a.numCorrupt = 0
	a.numMissing = 0
	a.tiks = nil
	a.catalogs = nil
	a.locales = nil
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

	// Check if we can use the index DB (fast path).
	if a.indexDB != nil {
		currentChecksum, err := indexdb.ComputeChecksum(a.dir)
		if err == nil && currentChecksum != "" {
			storedChecksum, dbErr := a.indexDB.GetChecksum()
			checksumOK := dbErr == nil && storedChecksum == currentChecksum
			schemaOK := a.indexDB.GetSchemaVersion() == indexdb.SchemaVersion
			storedVersion := a.indexDB.GetTokiVersion()
			versionOK := storedVersion == a.Version && storedVersion != "dev"
			if checksumOK && schemaOK && versionOK {
				// Fast path: checksums and schema version match, load from DB.
				if err := a.loadFromDBLocked(); err == nil {
					a.discoverDomainsLocked()
					return nil
				}
				// Fall through to full rebuild if DB load fails.
			}
		}
	}

	// Slow path: full source code parse + rebuild.
	if err := a.fullRebuildLocked(); err != nil {
		return err
	}
	a.discoverDomainsLocked()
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

// fullRebuildLocked runs full codeparse and rebuilds the index DB.
func (a *App) fullRebuildLocked() error {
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

	// Populate the index DB from the scan results,
	// carrying over the unsaved edits it holds.
	if a.indexDB != nil {
		unsaved, err := a.indexDB.ChangedMessages()
		if err != nil {
			return a.failInitLocked(template.ProjectError{
				Kind: template.ProjectErrorLoadEdits, Err: err.Error(),
			})
		}
		if err := a.populateDBFromScanLocked(); err != nil {
			return a.failInitLocked(template.ProjectError{
				Kind: template.ProjectErrorIndex, Err: err.Error(),
			})
		}
		for _, m := range unsaved {
			// Edits that no longer apply, to TIKs gone from the source or
			// to messages that became read-only, are dropped.
			_ = a.setMessageLocked(m.TIKID, m.Locale, m.ICUMessage)
		}
	}

	return nil
}

// buildTemplateDataFromScanLocked builds template data structures from a.scan.
func (a *App) buildTemplateDataFromScanLocked() error {
	scan := a.scan

	a.locales = make([]locale.Tag, 0, scan.Catalogs.Len())
	a.catalogs = make([]*template.Catalog, 0, scan.Catalogs.Len())
	a.tiks = make([]*template.TIK, 0, scan.TextIndexByID.Len())
	a.searchTexts = nil

	for cat := range scan.Catalogs.SeqRead() {
		c := &template.Catalog{
			Locale:  cat.ARB.Locale.String(),
			Default: cat.ARB.Locale == scan.DefaultLocale,
		}
		a.catalogs = append(a.catalogs, c)
		a.locales = append(a.locales, cat.ARB.Locale)
	}
	defaultLocale := scan.DefaultLocale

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
			ICU:         make([]*template.ICUMessage, 0, len(a.catalogs)),
			Occurrences: occurrences,
		}
		for c := range scan.Catalogs.SeqRead() {
			iCatalog := slices.Index(a.locales, c.ARB.Locale)
			m := c.ARB.Messages[t.IDHash]
			isReadOnly := false
			if c.ARB.Locale == scan.DefaultLocale {
				isReadOnly = tikutil.ProducesCompleteICU(defaultLocale, t.TIK)
			}
			previousSource, previousMessage, _ := codeparse.Previous(m)
			tmplMsg := &template.ICUMessage{
				ID:              t.IDHash,
				Catalog:         a.catalogs[iCatalog],
				Message:         m.ICUMessage,
				IsReadOnly:      isReadOnly,
				PreviousSource:  previousSource,
				PreviousMessage: previousMessage,
			}
			a.validateLocked(tmplMsg, a.locales[iCatalog], sig)
			tmplTIK.ICU = append(tmplTIK.ICU, tmplMsg)
		}
		a.tiks = append(a.tiks, tmplTIK)
	}
	sort.Slice(a.tiks, func(i, j int) bool {
		return a.tiks[i].ID < a.tiks[j].ID
	})
	a.sortLocalesLocked()
	a.tiksByID = make(map[string]*template.TIK, len(a.tiks))
	for _, tk := range a.tiks {
		a.tiksByID[tk.ID] = tk
	}
	return nil
}

// populateDBFromScanLocked saves the current scan data into the index DB.
func (a *App) populateDBFromScanLocked() error {
	db := a.indexDB

	if err := db.BeginTx(); err != nil {
		return err
	}
	defer func() { _ = db.Rollback() }()

	if err := db.Clear(); err != nil {
		return err
	}

	// Save catalogs.
	for i, c := range a.catalogs {
		var messagesCorrupt, messagesMissing int
		if a.scan != nil {
			for sc := range a.scan.Catalogs.SeqRead() {
				if sc.ARB.Locale == a.locales[i] {
					messagesCorrupt = int(sc.MessagesCorrupt.Load())
					messagesMissing = int(sc.MessagesMissing.Load())
					break
				}
			}
		}
		if err := db.InsertCatalog(indexdb.Catalog{
			Locale:          c.Locale,
			IsDefault:       c.Default,
			MessagesCorrupt: messagesCorrupt,
			MessagesMissing: messagesMissing,
		}); err != nil {
			return fmt.Errorf("inserting catalog %s: %w", c.Locale, err)
		}
	}

	// Save TIKs and messages.
	for _, tk := range a.tiks {
		if err := db.InsertTIK(indexdb.TIK{
			ID:          tk.ID,
			Raw:         tk.TIK,
			Description: tk.Description,
			Domain:      tk.Domain,
		}); err != nil {
			return fmt.Errorf("inserting TIK %s: %w", tk.ID, err)
		}
		for _, o := range tk.Occurrences {
			if err := db.InsertOccurrence(indexdb.Occurrence{
				TIKID:  tk.ID,
				File:   o.DisplayFile,
				Line:   o.Line,
				Column: o.Column,
			}); err != nil {
				return fmt.Errorf("inserting occurrence of TIK %s: %w", tk.ID, err)
			}
		}
		for _, msg := range tk.ICU {
			if err := db.InsertMessage(indexdb.Message{
				TIKID:              tk.ID,
				Locale:             msg.Catalog.Locale,
				ICUMessage:         msg.Message,
				OriginalICUMessage: msg.Message,
				IsReadOnly:         msg.IsReadOnly,
				PreviousSource:     msg.PreviousSource,
				PreviousMessage:    msg.PreviousMessage,
			}); err != nil {
				return fmt.Errorf("inserting message %s/%s: %w",
					tk.ID, msg.Catalog.Locale, err)
			}
		}
	}

	// Store checksum.
	checksum, err := indexdb.ComputeChecksum(a.dir)
	if err != nil {
		return fmt.Errorf("computing checksum: %w", err)
	}
	if err := db.SetChecksum(checksum); err != nil {
		return err
	}
	if err := db.SetSchemaVersion(indexdb.SchemaVersion); err != nil {
		return err
	}
	if err := db.SetTokiVersion(a.Version); err != nil {
		return err
	}

	return db.Commit()
}

// loadFromDBLocked loads catalogs, TIKs and messages from the index DB
// into in-memory template structures. This is the fast path that avoids
// the expensive codeparse step.
func (a *App) loadFromDBLocked() error {
	db := a.indexDB

	dbCatalogs, err := db.LoadCatalogs()
	if err != nil {
		return err
	}
	if len(dbCatalogs) == 0 {
		return errors.New("no catalogs in index DB")
	}

	dbTIKs, err := db.LoadTIKs()
	if err != nil {
		return err
	}

	dbMessages, err := db.LoadMessages()
	if err != nil {
		return err
	}

	dbOccurrences, err := db.LoadOccurrences()
	if err != nil {
		return err
	}

	// Build catalog map for quick lookup.
	a.catalogs = make([]*template.Catalog, 0, len(dbCatalogs))
	a.locales = make([]locale.Tag, 0, len(dbCatalogs))
	catalogMap := make(map[string]*template.Catalog, len(dbCatalogs))
	for _, dc := range dbCatalogs {
		tag := locale.MustParse(dc.Locale)
		c := &template.Catalog{
			Locale:  dc.Locale,
			Default: dc.IsDefault,
		}
		if dc.IsDefault {
			a.numCorrupt = dc.MessagesCorrupt
			a.numMissing = dc.MessagesMissing
		}
		a.catalogs = append(a.catalogs, c)
		a.locales = append(a.locales, tag)
		catalogMap[dc.Locale] = c
	}

	// Group messages by TIK ID.
	msgsByTIK := make(map[string][]indexdb.Message, len(dbTIKs))
	for _, m := range dbMessages {
		msgsByTIK[m.TIKID] = append(msgsByTIK[m.TIKID], m)
	}

	// Group occurrences by TIK ID.
	occurrencesByTIK := make(map[string][]template.SourceOccurrence, len(dbTIKs))
	for _, o := range dbOccurrences {
		file := o.File
		if !filepath.IsAbs(file) {
			file = filepath.Join(a.dir, file)
		}
		occurrencesByTIK[o.TIKID] = append(occurrencesByTIK[o.TIKID],
			template.SourceOccurrence{
				File:        file,
				DisplayFile: o.File,
				Line:        o.Line,
				Column:      o.Column,
			})
	}

	// Build TIKs.
	a.tiks = make([]*template.TIK, 0, len(dbTIKs))
	a.searchTexts = nil
	for _, dt := range dbTIKs {
		parsed, err := a.tikParser.Parse(dt.Raw)
		if err != nil {
			return fmt.Errorf("parsing TIK %q: %w", dt.Raw, err)
		}
		sig, err := icu.TIKSignature(a.tikICUTranslator, parsed)
		if err != nil {
			return err
		}
		tmplTIK := &template.TIK{
			ID:          dt.ID,
			TIK:         dt.Raw,
			Signature:   sig,
			Description: dt.Description,
			Domain:      dt.Domain,
			ICU:         make([]*template.ICUMessage, 0, len(a.catalogs)),
			Occurrences: occurrencesByTIK[dt.ID],
		}
		for _, dm := range msgsByTIK[dt.ID] {
			cat := catalogMap[dm.Locale]
			if cat == nil {
				continue
			}
			changed := dm.ICUMessage != dm.OriginalICUMessage
			tmplMsg := &template.ICUMessage{
				ID:              dt.ID,
				Catalog:         cat,
				Message:         dm.ICUMessage,
				IsReadOnly:      dm.IsReadOnly,
				Changed:         changed,
				PreviousSource:  dm.PreviousSource,
				PreviousMessage: dm.PreviousMessage,
			}
			if changed {
				tmplMsg.MessageOriginal = dm.OriginalICUMessage
				a.changed = append(a.changed, tmplMsg)
			}
			a.validateLocked(tmplMsg, a.icuLocaleByLocale(dm.Locale), sig)
			tmplTIK.ICU = append(tmplTIK.ICU, tmplMsg)
		}
		a.tiks = append(a.tiks, tmplTIK)
	}

	// TIKs are already sorted by ID from the DB query.
	a.sortLocalesLocked()
	a.tiksByID = make(map[string]*template.TIK, len(a.tiks))
	for _, tk := range a.tiks {
		a.tiksByID[tk.ID] = tk
	}
	return nil
}

func (a *App) SetDir(dir string) error {
	a.lock.Lock()
	defer a.lock.Unlock()

	// Close the old DB and open a new one for the new directory.
	if a.indexDB != nil {
		_ = a.indexDB.Close()
		a.indexDB = nil
	}
	a.dir = dir
	if dir != "" {
		dbPath := filepath.Join(dir, ".toki", "index.db")
		db, err := indexdb.Open(dbPath)
		if err == nil {
			a.indexDB = db
		}
	}
	a.localeOrder = storedLocaleOrder(a.indexDB)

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
	return updated.Dispatch(EventUpdated{
		SourceStateID: stateID,
		ChangedEditor: template.EditorID(id, locale),
	})
}

// setMessage replaces the ICU message of TIK id in locale, revalidates it
// and tracks it as a pending change until it matches the original again.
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

	if icuMsg.Changed {
		if newMessage == icuMsg.MessageOriginal {
			icuMsg.Message = newMessage
			icuMsg.Changed = false
			icuMsg.MessageOriginal = ""
			a.changed = slices.DeleteFunc(
				a.changed, func(m *template.ICUMessage) bool {
					return m == icuMsg
				})
		} else {
			icuMsg.Message = newMessage
		}
	} else {
		icuMsg.Changed = true
		icuMsg.MessageOriginal = icuMsg.Message
		icuMsg.Message = newMessage
		a.changed = append(a.changed, icuMsg)
	}
	a.validateLocked(icuMsg, a.locales[iCatalog], tk.Signature)

	a.messageChangedLocked(iTIK, icuMsg)
	return nil
}

// validateLocked sets the syntax error and the problems of msg, a message
// in locale with signature sig. Caller holds a.lock.
func (a *App) validateLocked(
	msg *template.ICUMessage, locale locale.Tag, sig icu.Signature,
) {
	msg.Error, msg.Problems, msg.ArgProblems = nil, nil, nil
	if msg.Message == "" {
		return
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

// messageChangedLocked drops the search text of the TIK at index iTIK of a.tiks
// after its message msg changed, and stores msg in the index DB, best-effort.
func (a *App) messageChangedLocked(iTIK int, msg *template.ICUMessage) {
	if a.searchTexts != nil {
		a.searchTexts[iTIK] = ""
	}
	if a.indexDB != nil {
		_ = a.indexDB.UpdateMessage(a.tiks[iTIK].ID, msg.Catalog.Locale, msg.Message)
	}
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

// resetMessage discards the pending change of TIK id in locale and
// returns the original message it restored.
func (a *App) resetMessage(id, locale string) (string, error) {
	a.lock.Lock()
	defer a.lock.Unlock()

	if id == "" || locale == "" {
		return "", datapages.ErrBadRequest
	}

	iCatalog := slices.IndexFunc(a.catalogs, func(c *template.Catalog) bool {
		return c.Locale == locale
	})
	if iCatalog == -1 {
		return "", datapages.ErrBadRequest
	}
	iTIK := slices.IndexFunc(a.tiks, func(t *template.TIK) bool {
		return t.ID == id
	})
	if iTIK == -1 {
		return "", datapages.ErrBadRequest
	}
	tk := a.tiks[iTIK]

	iICUMsg := slices.IndexFunc(tk.ICU, func(m *template.ICUMessage) bool {
		return m.Catalog == a.catalogs[iCatalog]
	})
	icuMsg := tk.ICU[iICUMsg]

	resetValue := icuMsg.MessageOriginal

	if icuMsg.Changed {
		icuMsg.Message = icuMsg.MessageOriginal
		icuMsg.Changed = false
		icuMsg.MessageOriginal = ""
		a.validateLocked(icuMsg, a.locales[iCatalog], tk.Signature)
		a.changed = slices.DeleteFunc(a.changed, func(m *template.ICUMessage) bool {
			return m == icuMsg
		})
		a.messageChangedLocked(iTIK, icuMsg)
	}
	return resetValue, nil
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
// It sets an outdated message to its previous translation, as an unsaved change.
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
	// No SourceStateID: the editor of the acting tab updates too.
	return updated.Dispatch(EventUpdated{})
}

// usePreviousTranslation sets the message of TIK id in locale
// to its [template.ICUMessage.PreviousMessage].
func (a *App) usePreviousTranslation(id, locale string) error {
	a.lock.Lock()
	defer a.lock.Unlock()

	tk := a.tiksByID[id]
	if tk == nil {
		return datapages.ErrBadRequest
	}
	i := slices.IndexFunc(tk.ICU, func(m *template.ICUMessage) bool {
		return m.Catalog.Locale == locale
	})
	if i == -1 || tk.ICU[i].PreviousMessage == "" {
		return datapages.ErrBadRequest
	}
	return a.setMessageLocked(id, locale, tk.ICU[i].PreviousMessage)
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

// POSTSetLocaleOrder is /set-locale-order/{$}
//
// The sortable locale lists of the sidebars send the IDs of their items
// in their new order.
func (a *App) POSTSetLocaleOrder(
	r *http.Request,
	updated datapages.Dispatcher[EventUpdated],
	signals datapages.Signals[struct {
		LocaleOrder []string `json:"localeorder"`
	}],
) error {
	order := make([]string, len(signals.Values.LocaleOrder))
	for i, id := range signals.Values.LocaleOrder {
		locale, ok := template.LocaleOfOrderItemID(id)
		if !ok {
			return datapages.ErrBadRequest
		}
		order[i] = locale
	}
	changed, err := a.setLocaleOrder(order)
	if err != nil || !changed {
		return err
	}
	return updated.Dispatch(EventUpdated{})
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

// clearBuildResultLocked clears stale build results so the build-bundle
// page doesn't show an old result when revisited later.
func (a *App) clearBuildResultLocked() {
	if !a.building {
		a.buildDuration = 0
		a.buildErr = ""
	}
}

func (a *App) buildDashboardStats() template.DashboardStats {
	s := template.DashboardStats{
		IsHybrid:        a.OpenNewWindow != nil,
		Dir:             a.dir,
		NumTIKs:         len(a.tiks),
		NumLocales:      len(a.catalogs),
		TotalChanges:    len(a.changed),
		CanApplyChanges: a.canApplyChangesLocked(),
	}

	// Build per-locale stats.
	localeStats := make([]template.LocaleStats, len(a.catalogs))
	for i, c := range a.catalogs {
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
				if m.Changed {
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
	}
	// Record the native (default) locale separately for the Overview card,
	// but include every locale (native included) in the full Locales grid.
	for _, ls := range localeStats {
		if ls.Default {
			s.NativeLocale = ls
		}
		s.Locales = append(s.Locales, ls)
	}

	if s.NumTIKs > 0 {
		s.Completeness = float64(s.NumComplete) / float64(s.NumTIKs)
	}

	// Build domain info.
	if a.domains != nil {
		s.NumDomains = a.domains.Len()
		domainData := a.buildDomainData()
		s.Domains = domainData.Domains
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

// startBuildBundleLocked kicks off the bundle build in a background goroutine.
// Must be called with lock held. The goroutine acquires lock itself for the heavy work.
// updated is captured from StreamOpen and notifies SSE streams when the build
// starts and completes. The build goroutine outlives the triggering request,
// hence it publishes through ctx, which must not be canceled with the request.
func (a *App) startBuildBundleLocked(
	ctx context.Context, updated datapages.Dispatcher[EventUpdated],
) {
	a.building = true
	a.buildErr = ""
	a.buildDuration = 0

	// Snapshot what we need before releasing the lock.
	changed := make([]*template.ICUMessage, len(a.changed))
	copy(changed, a.changed)

	// Notify all SSE streams so clients on other pages redirect
	// to the build-bundle page.
	_ = updated.DispatchCtx(ctx, EventUpdated{})

	go a.runBuildBundle(ctx, changed, updated)
}

func (a *App) runBuildBundle(
	ctx context.Context,
	changed []*template.ICUMessage,
	updated datapages.Dispatcher[EventUpdated],
) {
	start := time.Now()

	a.lock.Lock()
	defer a.lock.Unlock()
	defer func() {
		// Outside of a request, a panic would end the editor.
		if r := recover(); r != nil {
			a.buildErr = fmt.Sprint(r)
		}
		a.building = false
		a.buildDuration = time.Since(start)
		// Notify SSE streams so the build-bundle page updates.
		_ = updated.DispatchCtx(ctx, EventUpdated{})
	}()

	if err := a.doBuildBundleLocked(changed); err != nil {
		a.buildErr = err.Error()
	}
}

// doBuildBundleLocked persists pending edits and rebuilds the bundle
// via the ApplyChangesAndBuild callback, then refreshes the editor's
// in-memory state from the returned scan. Caller holds lock.
func (a *App) doBuildBundleLocked(changed []*template.ICUMessage) error {
	edits := make([]BundleEdit, len(changed))
	for i, c := range changed {
		edits[i] = BundleEdit{
			Locale:  c.Catalog.Locale,
			TIKID:   c.ID,
			Message: c.Message,
		}
	}
	scan, err := a.ApplyChangesAndBuild(a.env, a.dir, a.bundlePkgPath, edits)
	if err != nil {
		return err
	}

	a.initErr = template.ProjectError{}
	a.changed = nil
	a.scan = scan
	if err := a.buildTemplateDataFromScanLocked(); err != nil {
		return err
	}
	a.numCorrupt, a.numMissing = a.nativeCatalogStatusCounts()

	if a.indexDB != nil {
		if err := a.populateDBFromScanLocked(); err != nil {
			return fmt.Errorf("populating index DB: %w", err)
		}
	}
	return nil
}

// Helper methods on App (must be called with lock held).

// storedLocaleOrder returns the order of the locales kept in db. Without
// a db or a readable order, it returns nil, which keeps the default order.
func storedLocaleOrder(db *indexdb.DB) []string {
	if db == nil {
		return nil
	}
	order, err := db.GetLocaleOrder()
	if err != nil {
		return nil
	}
	return order
}

// copyTIK returns a copy of tk with its own list of messages, which a page
// renders after it releases the App lock.
func copyTIK(tk *template.TIK) *template.TIK {
	c := *tk
	c.ICU = slices.Clone(tk.ICU)
	return &c
}

// sortLocalesLocked orders the catalogs and the messages of every TIK by
// a.localeOrder. The locales it doesn't list follow it, the default locale
// first and the others in their current order.
func (a *App) sortLocalesLocked() {
	rank := func(c *template.Catalog) int {
		if i := slices.Index(a.localeOrder, c.Locale); i != -1 {
			return i
		}
		if c.Default {
			return len(a.localeOrder)
		}
		return len(a.localeOrder) + 1
	}
	perm := make([]int, len(a.catalogs))
	for i := range perm {
		perm[i] = i
	}
	slices.SortStableFunc(perm, func(i, j int) int {
		return cmp.Compare(rank(a.catalogs[i]), rank(a.catalogs[j]))
	})

	// New slices, as a page may still render the old ones.
	catalogs := make([]*template.Catalog, len(perm))
	locales := make([]locale.Tag, len(perm))
	position := make(map[*template.Catalog]int, len(perm))
	for to, from := range perm {
		catalogs[to], locales[to] = a.catalogs[from], a.locales[from]
		position[catalogs[to]] = to
	}
	a.catalogs, a.locales = catalogs, locales
	for _, tk := range a.tiks {
		slices.SortStableFunc(tk.ICU, func(x, y *template.ICUMessage) int {
			return cmp.Compare(position[x.Catalog], position[y.Catalog])
		})
	}
}

// setLocaleOrder sets the order of the locales, which must list each
// locale once, and reports whether the order changed.
func (a *App) setLocaleOrder(order []string) (changed bool, err error) {
	a.lock.Lock()
	defer a.lock.Unlock()

	if len(order) != len(a.catalogs) {
		return false, datapages.ErrBadRequest
	}
	for i, locale := range order {
		known := slices.ContainsFunc(a.catalogs, func(c *template.Catalog) bool {
			return c.Locale == locale
		})
		if !known || slices.Contains(order[:i], locale) {
			return false, datapages.ErrBadRequest
		}
	}
	if slices.EqualFunc(order, a.catalogs, func(l string, c *template.Catalog) bool {
		return l == c.Locale
	}) {
		return false, nil
	}

	if a.indexDB != nil {
		if err := a.indexDB.SetLocaleOrder(order); err != nil {
			return false, fmt.Errorf("saving locale order: %w", err)
		}
	}
	a.localeOrder = order
	a.sortLocalesLocked()
	return true, nil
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

// parseLocalesParam parses a comma-separated list of shown locales
// into the map format expected by buildFilteredDataIndex.
// Empty string means show all (nil map).
// "none" means show none (empty non-nil map).
// serializeShownSignal converts a shown map back to the string format
// used by the shownlocales/showndomains URL signals.
// nil = "" (show all), empty = "-" (show none), otherwise comma-separated keys.
func parseLocalesParam(s string) map[string]bool {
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

// parseDomainsParam uses the same format as parseLocalesParam:
// "" = show all, "-" = show none, "a,b" = show listed.
func parseDomainsParam(s string) map[string]bool {
	return parseLocalesParam(s) // Same parsing logic.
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

func normalizeFilterType(filterType string) string {
	if filterType == "" {
		return "all"
	}
	return filterType
}

func (a *App) regenerateLocked() error {
	if a.RegenerateBundle == nil {
		return errors.New(
			"regenerate is not available: no RegenerateBundle callback configured")
	}
	if err := a.RegenerateBundle(a.env, a.dir, a.bundlePkgPath); err != nil {
		return err
	}

	// Re-parse to rebuild in-memory state from the regenerated bundle.
	parser := codeparse.NewParser(a.hasher, a.tikParser, a.tikICUTranslator)
	scan, err := parser.Parse(a.env, a.dir, "./...", a.bundlePkgPath)
	if err != nil {
		return fmt.Errorf("re-parsing after regenerate: %w", err)
	}
	a.scan = scan
	a.changed = nil
	if err := a.buildTemplateDataFromScanLocked(); err != nil {
		return err
	}
	a.numCorrupt, a.numMissing = a.nativeCatalogStatusCounts()

	if a.indexDB != nil {
		if err := a.populateDBFromScanLocked(); err != nil {
			return fmt.Errorf("populating index DB: %w", err)
		}
	}
	return nil
}

func (a *App) repairCorruptLocked() error {
	// Snapshot existing user changes before repair rebuilds state.
	type savedChange struct {
		tikID, locale, message string
	}
	var userChanges []savedChange
	for _, c := range a.changed {
		userChanges = append(userChanges, savedChange{
			tikID:   c.ID,
			locale:  c.Catalog.Locale,
			message: c.Message,
		})
	}

	if a.RepairBundle == nil {
		return errors.New("repair is not available: no RepairBundle callback configured")
	}
	if _, err := a.RepairBundle(a.env, a.dir, a.bundlePkgPath); err != nil {
		return err
	}

	// Re-parse to rebuild in-memory state from the on-disk bundle.
	parser := codeparse.NewParser(a.hasher, a.tikParser, a.tikICUTranslator)
	scan, err := parser.Parse(a.env, a.dir, "./...", a.bundlePkgPath)
	if err != nil {
		return fmt.Errorf("re-parsing after repair: %w", err)
	}
	a.scan = scan
	a.changed = nil
	if err := a.buildTemplateDataFromScanLocked(); err != nil {
		return err
	}
	a.numCorrupt, a.numMissing = a.nativeCatalogStatusCounts()

	if a.indexDB != nil {
		if err := a.populateDBFromScanLocked(); err != nil {
			return fmt.Errorf("populating index DB: %w", err)
		}
	}

	// Restore user changes that were not part of the repair.
	for _, sc := range userChanges {
		// Edits that no longer apply, to TIKs gone from the source or
		// to messages that became read-only, are dropped.
		_ = a.setMessageLocked(sc.tikID, sc.locale, sc.message)
	}

	return nil
}

func (a *App) canApplyChangesLocked() bool {
	for _, c := range a.changed {
		if c.Invalid() {
			return false
		}
	}
	return true
}

// buildTIKForDisplay builds a TIK for display, filtering by shown locales.
// Reads cached validation results from the ICUMessage (set at load/edit time).
func (a *App) buildTIKForDisplay(
	tk *template.TIK, showLocales map[string]bool,
) template.TIK {
	tmplTIK := template.TIK{
		ID:          tk.ID,
		TIK:         tk.TIK,
		Description: tk.Description,
		Domain:      tk.Domain,
		ICU:         make([]*template.ICUMessage, 0, len(a.catalogs)),
	}
	for _, c := range a.catalogs {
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
			}
			if len(msg.Problems) > 0 {
				tmplTIK.IsIncomplete = true
			}
			if msg.Untranslated() {
				tmplTIK.IsUntranslated = true
			}
			if msg.Outdated() {
				tmplTIK.IsOutdated = true
			}
			if msg.Changed {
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

// buildFilteredDataIndex builds a DataIndex with server-side filtering
// and pagination. Only TIKs within the current page get full ICU
// validation; the rest are just counted for filter stats.
//
// When searchQuery has words, only the TIKs that contain all of them are filtered.
func (a *App) buildFilteredDataIndex(
	filterType string, showLocales, showDomains map[string]bool,
	pageIdx, pageSize int, searchQuery string,
) template.DataIndex {
	data := template.DataIndex{
		IsHybrid:        a.OpenNewWindow != nil,
		Dir:             a.dir,
		ShownLocales:    showLocales,
		ShownDomains:    showDomains,
		FilterType:      filterType,
		CanApplyChanges: a.canApplyChangesLocked(),
		TotalChanges:    len(a.changed),
		PageSize:        template.NormalizePageSize(pageSize),
		SearchQuery:     searchQuery,
	}

	// A copy, as the page renders after the App lock is released.
	data.Catalogs = slices.Clone(a.catalogs)

	// Populate domain filters.
	if a.domains != nil {
		for d := range a.domains.All() {
			fullName := d.FullName()
			data.Domains = append(data.Domains, template.DomainFilter{
				FullName:  fullName,
				SignalKey: domainSignalKey(fullName),
				Name:      d.Name,
			})
		}
		sort.Slice(data.Domains, func(i, j int) bool {
			return data.Domains[i].FullName < data.Domains[j].FullName
		})
	}

	candidates := a.tiks
	if words := strings.Fields(strings.ToLower(searchQuery)); len(words) > 0 {
		candidates = a.searchLocked(words)
	}
	return a.buildFilterDataIndex(data, candidates, showLocales, pageIdx, filterType)
}

// buildFilterDataIndex filters candidates, counting them for filter stats,
// and builds the requested page of the result.
func (a *App) buildFilterDataIndex(
	data template.DataIndex, candidates []*template.TIK,
	showLocales map[string]bool, pageIdx int, filterType string,
) template.DataIndex {
	filtered := make([]int, 0, len(candidates))
	for i, tk := range candidates {
		// Domain filter: skip TIKs not in any shown domain.
		if data.ShownDomains != nil && !data.ShownDomains[tk.Domain] {
			continue
		}
		st := a.tikStatusFlags(tk, showLocales)
		isComplete := st.complete()

		data.NumAll++
		if isComplete {
			data.NumComplete++
		}
		if st.incomplete {
			data.NumIncomplete++
		}
		if st.untranslated {
			data.NumUntranslated++
		}
		if st.outdated {
			data.NumOutdated++
		}
		if st.invalid {
			data.NumInvalid++
		}
		if st.changed {
			data.NumChanged++
		}

		switch filterType {
		case "changed":
			if !st.changed {
				continue
			}
		case "untranslated":
			if !st.untranslated {
				continue
			}
		case "outdated":
			if !st.outdated {
				continue
			}
		case "complete":
			if !isComplete {
				continue
			}
		case "incomplete":
			if !st.incomplete {
				continue
			}
		case "invalid":
			if !st.invalid {
				continue
			}
		}
		filtered = append(filtered, i)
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
		tk := a.buildTIKForDisplay(candidates[idx], showLocales)
		data.TIKs = append(data.TIKs, tk)
	}

	return data
}

// tikStatus holds the states of the messages of a TIK.
type tikStatus struct {
	changed, untranslated, outdated, incomplete, invalid bool
}

// complete reports whether no message needs translating or fixing.
func (s tikStatus) complete() bool {
	return !s.untranslated && !s.outdated && !s.incomplete && !s.invalid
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
		if m.Changed {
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

func (a *App) icuLocaleByLocale(name string) locale.Tag {
	for i, c := range a.catalogs {
		if c.Locale == name {
			return a.locales[i]
		}
	}
	return locale.Root
}

func (a *App) buildDomainData() template.DataDomains {
	data := template.DataDomains{
		Dir:             a.dir,
		TotalChanges:    len(a.changed),
		CanApplyChanges: a.canApplyChangesLocked(),
	}

	if a.domains == nil {
		return data
	}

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

	// Find root domains (no parent).
	for d := range a.domains.All() {
		if d.Parent == nil {
			data.Domains = append(data.Domains, a.buildDomainInfo(d, statsByName))
		}
	}

	data.TotalDomains = a.domains.Len()
	return data
}

// buildDomainInfo recursively builds a DomainInfo tree for d, pulling
// counts from stats keyed by each domain's fully-qualified name.
func (a *App) buildDomainInfo(
	d *codeparse.Domain, stats map[string]*domainStats,
) template.DomainInfo {
	fullName := d.FullName()
	info := template.DomainInfo{
		Name:        d.Name,
		Description: d.Description,
		Dir:         d.Dir,
		FullName:    fullName,
	}
	if d.Parent != nil {
		info.ParentName = d.Parent.Name
		info.ParentFullName = d.Parent.FullName()
	}
	if ds := stats[fullName]; ds != nil {
		info.NumTIKs = ds.numTIKs
		info.NumComplete = ds.complete
		info.NumIncomplete = ds.incomplete
		info.NumUntranslated = ds.untranslated
		info.NumOutdated = ds.outdated
		info.NumInvalid = ds.invalid
		info.NumChanged = ds.changed
		if ds.numTIKs > 0 {
			info.Completeness = float64(ds.complete) / float64(ds.numTIKs)
		}
	}
	for _, sub := range d.SubDomains {
		info.SubDomains = append(info.SubDomains, a.buildDomainInfo(sub, stats))
	}
	return info
}
