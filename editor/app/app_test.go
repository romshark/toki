package app_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cvilsmeier/sqinn-go/v2/prebuilt"
	"github.com/romshark/datapages"
	"github.com/romshark/icumsg"
	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/editor/app/template"
	"github.com/romshark/toki/editor/indexdb"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/internal/testmod"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.

	"github.com/stretchr/testify/require"
)

// TestTryInitIndexDB makes sure editor starts restore the full state from the
// index DB and rescan the source after it changed.
func TestTryInitIndexDB(t *testing.T) {
	p := newProject(t, "first")
	requireUnsavedEdit := func(a *app.App) {
		t.Helper()
		require.Len(t, a.Changed(), 1)
		require.Equal(t, "de", a.Changed()[0].Catalog.Locale)
		require.Equal(t, "Erste", a.Changed()[0].Message)
	}

	a := p.start()
	require.False(t, a.LoadedFromIndexDB())
	occurrences := findTIK(t, a, "first").Occurrences
	require.Len(t, occurrences, 1)
	require.Equal(t, "main.go", occurrences[0].DisplayFile)
	require.NoError(t, a.SetMessage(findTIK(t, a, "first").ID, "de", "Erste"))

	// Unchanged project.
	a = p.start()
	require.True(t, a.LoadedFromIndexDB())
	require.Equal(t, occurrences, findTIK(t, a, "first").Occurrences)
	requireUnsavedEdit(a)

	// A TIK added to the source without regenerating the bundle.
	p.writeMain("first", "second")
	a = p.start()
	require.False(t, a.LoadedFromIndexDB())
	require.Len(t, a.TIKs(), 2)
	require.Equal(t, 1, a.NumMissing())
	requireUnsavedEdit(a)

	a = p.start()
	require.True(t, a.LoadedFromIndexDB())
	require.Len(t, a.TIKs(), 2)
	require.Equal(t, 1, a.NumMissing())
	require.Len(t, findTIK(t, a, "second").Occurrences, 1)
	requireUnsavedEdit(a)
}

// TestSetLocaleOrder makes sure the order of the locales that the user sets
// orders the catalogs and the messages of every TIK, survives a restart and
// must list each locale once.
func TestSetLocaleOrder(t *testing.T) {
	p := newProject(t, "first", "second")
	requireOrder := func(a *app.App, want ...string) {
		t.Helper()
		var catalogs []string
		for _, c := range a.Catalogs() {
			catalogs = append(catalogs, c.Locale)
		}
		require.Equal(t, want, catalogs)
		for _, tk := range a.TIKs() {
			var messages []string
			for _, m := range tk.ICU {
				messages = append(messages, m.Catalog.Locale)
			}
			require.Equal(t, want, messages, tk.TIK)
		}
	}

	a := p.start()
	requireOrder(a, "en", "de") // The default locale first.

	changed, err := a.SetLocaleOrder([]string{"de", "en"})
	require.NoError(t, err)
	require.True(t, changed)
	requireOrder(a, "de", "en")

	changed, err = a.SetLocaleOrder([]string{"de", "en"})
	require.NoError(t, err)
	require.False(t, changed)

	for _, order := range [][]string{
		{"de"}, {"de", "de"}, {"de", "fr"}, {"de", "en", "fr"},
	} {
		_, err := a.SetLocaleOrder(order)
		require.ErrorIs(t, err, datapages.ErrBadRequest, order)
	}
	requireOrder(a, "de", "en")

	a = p.start()
	require.True(t, a.LoadedFromIndexDB())
	requireOrder(a, "de", "en")
}

// TestBuildBundlePanic makes sure a build that panics fails
// instead of ending the editor.
func TestBuildBundlePanic(t *testing.T) {
	a := app.NewApp(t.TempDir(), "tokibundle", env, nil)
	a.ApplyChangesAndBuild = func(
		[]string, string, string, []app.BundleEdit,
	) (*codeparse.Scan, error) {
		panic("broken")
	}
	state := a.BuildBundle()
	require.False(t, state.Building)
	require.Equal(t, "broken", state.Err)
}

// TestSetMessageReadOnly makes sure the server rejects edits of messages
// the TIK fully determines.
func TestSetMessageReadOnly(t *testing.T) {
	p := newProject(t, "first")
	a := p.start()
	tk := findTIK(t, a, "first")
	i := slices.IndexFunc(tk.ICU, func(m *template.ICUMessage) bool {
		return m.Catalog.Locale == "en"
	})
	require.True(t, tk.ICU[i].IsReadOnly, "native message of a plain TIK")

	err := a.SetMessage(tk.ID, "en", "changed")
	require.ErrorIs(t, err, datapages.ErrForbidden)
	require.Equal(t, "first", tk.ICU[i].Message)
	require.Empty(t, a.Changed())
}

// TestArgProblems makes sure a message with an argument that its TIK doesn't
// have is invalid, after a start from the index DB too,
// and keeps the changes from being applied.
func TestArgProblems(t *testing.T) {
	p := newProject(t, "first")
	a := p.start()
	id := findTIK(t, a, "first").ID
	require.NoError(t, a.SetMessage(id, "de", "Erste {var0}"))

	for _, a := range []*app.App{a, p.start()} {
		require.Len(t, a.Changed(), 1)
		msg := a.Changed()[0]
		require.True(t, msg.Invalid())
		require.Equal(t, []icu.ArgProblem{{Arg: icu.Arg{Name: "var0"}}}, msg.ArgProblems)
		require.False(t, a.CanApplyChanges())
	}

	a = p.start()
	require.True(t, a.LoadedFromIndexDB())
	require.NoError(t, a.SetMessage(id, "de", "Erste"))
	require.False(t, a.Changed()[0].Invalid())
	require.True(t, a.CanApplyChanges())
}

// TestBrokenCatalogMessages makes sure the editor opens catalogs with options
// that aren't allowed and flags those messages.
func TestBrokenCatalogMessages(t *testing.T) {
	p := newProject(t, "first")
	require.NoError(t, os.WriteFile(filepath.Join(p.dir, "main.go"), []byte(`package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		import "github.com/romshark/cldr/locale"
		func main() {
			r, _ := toki.Match(locale.MustParse("en"))
			fmt.Println(r.String("{# files}", 3))
			fmt.Println(r.String("Hello {name}!", toki.String{Value: "Ada"}))
			fmt.Println(r.String("Goodbye"))
		}
	`), 0o644))
	p.toki("", "generate")
	p.setMessages("de", map[string]string{
		"{var0, plural, other {# files}}": "{var0, plural, " +
			"one {# Datei} few {# Dateien} other {# Dateien}}",
		"Hello {var0}!": "{var0_gender, select, female {Hallo {var0}!} " +
			"male {Hallo {var0}!} neutral {Hallo!} other {Hallo!}}",
		"Goodbye": "{Tschüss",
	})

	a := p.start()
	files := findMessage(t, findTIK(t, a, "{# files}"), "de")
	require.NotNil(t, files.Error)
	require.ErrorIs(t, files.Error.Err, icumsg.ErrUnsupportedPluralRule)
	require.True(t, files.Invalid())
	hello := findMessage(t, findTIK(t, a, "Hello {name}!"), "de")
	require.Nil(t, hello.Error)
	require.Equal(t,
		[]icu.Problem{{Arg: "var0_gender", Invalid: "neutral"}}, hello.Problems)
	goodbye := findMessage(t, findTIK(t, a, "Goodbye"), "de")
	require.NotNil(t, goodbye.Error)
	require.ErrorIs(t, goodbye.Error.Err, icumsg.ErrUnexpectedEOF)
	require.True(t, goodbye.Invalid())
}

// setMessages writes messages, keyed by their en message, into the catalog of loc.
func (p *project) setMessages(loc string, messages map[string]string) {
	p.t.Helper()
	read := func(loc string) *arb.File {
		f, err := os.Open(filepath.Join(p.dir, "tokibundle", "catalog_"+loc+".arb"))
		require.NoError(p.t, err)
		defer func() { _ = f.Close() }()
		catalog, err := arb.NewDecoder().Decode(f)
		require.NoError(p.t, err)
		return catalog
	}
	en, catalog := read("en"), read(loc)
	for id, msg := range en.Messages {
		if value, ok := messages[msg.ICUMessage]; ok {
			delete(messages, msg.ICUMessage)
			m := catalog.Messages[id]
			m.ICUMessage, m.ICUMessageTokens = value, nil
			catalog.Messages[id] = m
		}
	}
	require.Empty(p.t, messages, "messages not in catalog_en.arb")
	var buf bytes.Buffer
	require.NoError(p.t, arb.Encode(&buf, catalog, "\t"))
	require.NoError(p.t, os.WriteFile(
		filepath.Join(p.dir, "tokibundle", "catalog_"+loc+".arb"), buf.Bytes(), 0o644))
}

// searchTIKs returns the TIKs of the first page that a search of query lists.
func searchTIKs(t *testing.T, a *app.App, query string) (tiks []string) {
	t.Helper()
	for _, tk := range a.BuildFilteredDataIndex("", nil, nil, 0, 10, query).TIKs {
		tiks = append(tiks, tk.TIK)
	}
	return tiks
}

// TestSearchFollowsEdits makes sure search matches the current messages
// after edits and after a rescan.
func TestSearchFollowsEdits(t *testing.T) {
	p := newProject(t, "first")
	a := p.start()
	id := findTIK(t, a, "first").ID
	require.Empty(t, searchTIKs(t, a, "Erste"))

	require.NoError(t, a.SetMessage(id, "de", "Erste"))
	require.Equal(t, []string{"first"}, searchTIKs(t, a, "Erste"))

	_, err := a.ResetMessage(id, "de")
	require.NoError(t, err)
	require.Empty(t, searchTIKs(t, a, "Erste"))

	p.setMessages("de", map[string]string{"first": "Erstens"})
	require.NoError(t, a.TryInit())
	require.False(t, a.LoadedFromIndexDB())
	require.Equal(t, []string{"first"}, searchTIKs(t, a, "Erstens"))
}

// TestSearchWithoutIndexDB makes sure search works without the index DB,
// which needs a sqinn binary that sqinn-go lacks for some platforms.
// A search ignores case and lists the TIKs that contain all of its words
// in the order of the list.
func TestSearchWithoutIndexDB(t *testing.T) {
	p := newProject(t, "Apple pie", "apple tart", "Banana")
	a := app.NewApp(p.dir, "tokibundle", env, nil)
	require.NoError(t, a.TryInit())

	var apples []string
	for _, tk := range a.TIKs() {
		if tk.TIK != "Banana" {
			apples = append(apples, tk.TIK)
		}
	}
	require.Equal(t, apples, searchTIKs(t, a, "APPLE"))
	require.Equal(t, []string{"apple tart"}, searchTIKs(t, a, "tart app"))
	require.Len(t, searchTIKs(t, a, " "), 3)
}

// TestSearchFiltersAndPages makes sure search results go through the domain
// and status filters and the page index is clamped before the page is built.
func TestSearchFiltersAndPages(t *testing.T) {
	p := newProject(t, "apple one", "apple two", "banana")
	a := p.start()
	require.NoError(t, a.SetMessage(findTIK(t, a, "apple one").ID, "de", "Apfel eins"))
	search := func(
		filterType string, showDomains map[string]bool, pageIdx int,
	) (pageIdxShown int, tiks []string) {
		t.Helper()
		data := a.BuildFilteredDataIndex(
			filterType, nil, showDomains, pageIdx, 10, "apple",
		)
		for _, tk := range data.TIKs {
			tiks = append(tiks, tk.TIK)
		}
		return data.PageIdx, tiks
	}

	_, tiks := search("changed", nil, 0)
	require.Equal(t, []string{"apple one"}, tiks)

	_, tiks = search("", map[string]bool{"other": true}, 0)
	require.Empty(t, tiks)

	pageIdx, tiks := search("", nil, 5)
	require.Zero(t, pageIdx)
	require.ElementsMatch(t, []string{"apple one", "apple two"}, tiks)
}

// TestOutdatedMessage makes sure the editor counts, filters and shows outdated
// messages, also from the index DB, and restores their previous translation.
func TestOutdatedMessage(t *testing.T) {
	p := newProject(t, "Hello world")
	oldID := findTIK(t, p.start(), "Hello world").ID
	p.toki(fmt.Sprintf(`{%q: {"de": "Hallo Welt"}}`, oldID), "apply")
	p.writeMain("Hello world!")
	p.toki("", "generate")

	a := p.start()
	require.False(t, a.LoadedFromIndexDB())
	for _, a := range []*app.App{a, p.start()} {
		tk := findTIK(t, a, "Hello world!")
		msg := findMessage(t, tk, "de")
		require.True(t, msg.Outdated())
		require.False(t, msg.Untranslated())
		require.Equal(t, "Hello world", msg.PreviousSource)
		require.Equal(t, "Hallo Welt", msg.PreviousMessage)

		data := a.BuildFilteredDataIndex("outdated", nil, nil, 0, 10, "")
		require.Equal(t, 1, data.NumOutdated)
		require.Zero(t, data.NumUntranslated)
		require.Zero(t, data.NumComplete)
		require.Len(t, data.TIKs, 1)
		require.True(t, data.TIKs[0].IsOutdated)
		require.False(t, data.TIKs[0].IsComplete)

		stats := a.BuildDashboardStats()
		require.Equal(t, 1, stats.NumOutdated)
		require.Zero(t, stats.NumComplete)
		i := slices.IndexFunc(stats.Locales, func(ls template.LocaleStats) bool {
			return ls.Locale == "de"
		})
		require.Equal(t, 1, stats.Locales[i].Outdated)
		require.Zero(t, stats.Locales[i].Untranslated)

		var page strings.Builder
		require.NoError(t, template.PageTIK(toki.Default(), tk, false, nil).
			Render(t.Context(), &page))
		require.Contains(t, page.String(), "Hallo Welt")
		require.Contains(t, page.String(),
			"/use-previous-translation/?t="+tk.ID+"&amp;l=de")
	}

	a = p.start()
	require.True(t, a.LoadedFromIndexDB())
	id := findTIK(t, a, "Hello world!").ID
	require.ErrorIs(t, a.UsePreviousTranslation(id, "en"), datapages.ErrBadRequest)
	require.ErrorIs(t, a.UsePreviousTranslation(oldID, "de"), datapages.ErrBadRequest)

	require.NoError(t, a.UsePreviousTranslation(id, "de"))
	msg := findMessage(t, findTIK(t, a, "Hello world!"), "de")
	require.Equal(t, "Hallo Welt", msg.Message)
	require.True(t, msg.Changed)
	require.False(t, msg.Outdated())
	data := a.BuildFilteredDataIndex("complete", nil, nil, 0, 10, "")
	require.Equal(t, 1, data.NumComplete)

	_, err := a.ResetMessage(id, "de")
	require.NoError(t, err)
	require.True(t, msg.Outdated())
	require.Empty(t, a.Changed())
}

// TestDomainSignalKey makes sure domain signal keys are identifiers
// that decode back to the domain names they encode.
func TestDomainSignalKey(t *testing.T) {
	shown := map[string]bool{
		"app.web":   true,
		"app_web":   false,
		"my-domain": true,
		"ünï cödé":  false,
	}
	keys := make(map[string]bool, len(shown))
	for name, v := range shown {
		keys[app.DomainSignalKey(name)] = v
	}
	require.Equal(t, shown, app.NormalizeDomainsSignal(keys))
	for key := range keys {
		require.Regexp(t, `^[A-Za-z_][A-Za-z0-9_]*$`, key)
	}
}

// project is a generated Toki project to start the editor on.
type project struct {
	t   *testing.T
	dir string
	db  *indexdb.DB // Index DB of the last start.
}

// "-mod=mod" lets the scan add the bundle's imports to go.mod.
var env = append(os.Environ(), "GOFLAGS=-mod=mod")

// newProject creates a module whose main.go uses tiks and generates
// its bundle with catalogs for en and de.
func newProject(t *testing.T, tiks ...string) *project {
	t.Helper()
	p := &project{t: t, dir: t.TempDir()}
	t.Cleanup(func() {
		if p.db != nil {
			_ = p.db.Close()
		}
	})

	testmod.Init(t, p.dir, "tstmod")
	p.writeMain(tiks...)
	t.Chdir(p.dir)
	p.toki("", "init", "-l=en")
	p.toki("", "add", "de")
	return p
}

// writeMain writes a main.go that uses tiks.
func (p *project) writeMain(tiks ...string) {
	p.t.Helper()
	var b strings.Builder
	b.WriteString(`package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		import "github.com/romshark/cldr/locale"
		func main() {
			r, _ := toki.Match(locale.MustParse("en"))
	`)
	for _, s := range tiks {
		fmt.Fprintf(&b, "fmt.Println(r.String(%q))\n", s)
	}
	b.WriteString("}\n")
	require.NoError(p.t, os.WriteFile(
		filepath.Join(p.dir, "main.go"), []byte(b.String()), 0o644,
	))
}

// toki runs toki with args and stdin in the project.
func (p *project) toki(stdin string, args ...string) {
	p.t.Helper()
	res, exitCode := cli.Run(
		append([]string{"toki"}, args...),
		env, toki.Default(), strings.NewReader(stdin), io.Discard, io.Discard, time.Now(),
	)
	require.NoError(p.t, res.Err)
	require.Zero(p.t, exitCode)
}

// start simulates an editor start, closing the index DB of the previous one.
// It skips the test where sqinn-go has no sqinn binary for the index DB.
func (p *project) start() *app.App {
	p.t.Helper()
	if p.db != nil {
		require.NoError(p.t, p.db.Close())
	}
	sqinnDir, _, err := prebuilt.Extract()
	if err != nil {
		p.t.Skipf("no sqinn binary for this platform: %v", err)
	}
	require.NoError(p.t, os.RemoveAll(sqinnDir))
	p.db, err = indexdb.Open(filepath.Join(p.dir, ".toki", "index.db"))
	require.NoError(p.t, err)
	a := app.NewApp(p.dir, "tokibundle", env, p.db)
	a.Version = "test" // The index DB is ignored for "dev".
	require.NoError(p.t, a.TryInit())
	return a
}

func findTIK(t *testing.T, a *app.App, raw string) *template.TIK {
	t.Helper()
	for _, tk := range a.TIKs() {
		if tk.TIK == raw {
			return tk
		}
	}
	t.Fatalf("TIK %q not found", raw)
	return nil
}

func findMessage(t *testing.T, tk *template.TIK, locale string) *template.ICUMessage {
	t.Helper()
	i := slices.IndexFunc(tk.ICU, func(m *template.ICUMessage) bool {
		return m.Catalog.Locale == locale
	})
	require.NotEqual(t, -1, i, "no %s message", locale)
	return tk.ICU[i]
}
