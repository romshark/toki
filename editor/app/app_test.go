package app_test

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/romshark/datapages"
	"github.com/romshark/icumsg"
	"github.com/romshark/toki"
	"github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/editor/app/template"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/buildinfo"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/icu"
	"github.com/romshark/toki/internal/licenses"
	"github.com/romshark/toki/internal/testmod"
	_ "github.com/romshark/toki/internal/tokibundle" // Registers the catalogs of toki.

	"github.com/stretchr/testify/require"
)

// TestDrafts makes sure edits are saved and loaded as drafts,
// and that only valid ones apply.
func TestDrafts(t *testing.T) {
	p := newProject(t, "first")
	catalogPath := filepath.Join(p.dir, "tokibundle", "catalog_de.arb")
	require.NoError(t, os.Chmod(catalogPath, 0o600))
	requireCatalog := func(id, message, draft string) {
		t.Helper()
		msg := p.catalog("de").Messages[id]
		require.Equal(t, message, msg.ICUMessage)
		d, ok := codeparse.Draft(msg)
		require.Equal(t, draft != "", ok)
		require.Equal(t, draft, d)
	}

	a := p.start()
	id := findTIK(t, a, "first").ID
	require.NoError(t, a.SetMessage(id, "de", "Erste"))
	requireCatalog(id, "", "Erste")
	info, err := os.Stat(catalogPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	a = p.start()
	msg := findMessage(t, findTIK(t, a, "first"), "de")
	require.Equal(t, "Erste", msg.Message)
	require.Empty(t, msg.Active)
	require.Equal(t, template.SaveStatus{NumDrafts: 1}, a.SaveStatus())
	require.Equal(t, []template.TIKDrafts{{
		ID: id, TIK: "first",
		Drafts: []template.MessageDraft{{Locale: "de", Draft: "Erste"}},
	}}, a.Drafts())

	require.NoError(t, a.ApplyDraft(id, "de"))
	require.False(t, msg.Draft())
	requireCatalog(id, "Erste", "")
	require.ErrorIs(t, a.ApplyDraft(id, "de"), datapages.ErrBadRequest)

	require.NoError(t, a.SetMessage(id, "de", "Erste {var0}"))
	require.True(t, msg.Invalid())
	require.Equal(t, template.SaveStatus{NumInvalidDrafts: 1}, a.SaveStatus())
	require.ErrorIs(t, a.ApplyDraft(id, "de"), datapages.ErrBadRequest)
	a.ApplyDrafts()
	requireCatalog(id, "Erste", "Erste {var0}")

	a = p.start()
	msg = findMessage(t, findTIK(t, a, "first"), "de")
	require.Equal(t, "Erste {var0}", msg.Message)
	require.Equal(t, "Erste", msg.Active)
	require.Equal(t, []icu.ArgProblem{{Arg: icu.Arg{Name: "var0"}}}, msg.ArgProblems)

	require.NoError(t, a.SetMessage(id, "de", "Zweite"))
	a.ApplyDrafts()
	requireCatalog(id, "Zweite", "")

	// toki apply keeps the draft unless its translation equals it.
	require.NoError(t, a.SetMessage(id, "de", "Dritte?"))
	requireCatalog(id, "Zweite", "Dritte?")
	p.toki(fmt.Sprintf(`{%q: {"de": "Dritte"}}`, id), "apply")
	requireCatalog(id, "Dritte", "Dritte?")
}

// TestDiscardDrafts makes sure discarding the drafts restores their messages
// and keeps invalid drafts.
func TestDiscardDrafts(t *testing.T) {
	p := newProject(t, "first", "second")
	a := p.start()
	first := findTIK(t, a, "first").ID
	second := findTIK(t, a, "second").ID
	require.NoError(t, a.SetMessage(first, "de", "Erste"))
	a.ApplyDrafts()
	require.NoError(t, a.SetMessage(first, "de", "Erste!"))
	require.NoError(t, a.SetMessage(second, "de", "Zweite {var0}"))

	a.DiscardDrafts()
	require.Equal(t, template.SaveStatus{NumInvalidDrafts: 1}, a.SaveStatus())
	require.Empty(t, a.Drafts())

	a = p.start()
	require.Equal(t, "Erste", findMessage(t, findTIK(t, a, "first"), "de").Message)
	msg := findMessage(t, findTIK(t, a, "second"), "de")
	require.Equal(t, "Zweite {var0}", msg.Message)
}

// TestBuildAfterApply makes sure the bundle builds at startup and on apply,
// not on edit.
func TestBuildAfterApply(t *testing.T) {
	p := newProject(t, "first")
	a := app.NewApp(p.dir, "tokibundle", env)
	a.SetBuildPause(time.Millisecond)
	builds := make(chan string, 2)
	a.BuildBundle = func(_ []string, dir, _ string) error {
		builds <- dir
		return nil
	}
	t.Cleanup(func() { require.NoError(t, a.Close()) })
	requireBuild := func() {
		t.Helper()
		select {
		case dir := <-builds:
			require.Equal(t, p.dir, dir)
		case <-time.After(10 * time.Second):
			t.Fatal("no build")
		}
	}

	require.NoError(t, a.TryInit())
	requireBuild()

	id := findTIK(t, a, "first").ID
	require.NoError(t, a.SetMessage(id, "de", "Erste"))
	select {
	case <-builds:
		t.Fatal("build after an edit")
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, a.ApplyDraft(id, "de"))
	requireBuild()
}

// TestLocaleOrder makes sure the cookie's order sorts the catalogs and
// messages, and that an order must list each locale once.
func TestLocaleOrder(t *testing.T) {
	p := newProject(t, "first", "second")
	a := p.start()
	locales := func(catalogs []*template.Catalog) (l []string) {
		for _, c := range catalogs {
			l = append(l, c.Locale)
		}
		return l
	}
	messageLocales := func(tk *template.TIK) (l []string) {
		for _, m := range tk.ICU {
			l = append(l, m.Catalog.Locale)
		}
		return l
	}

	// The default locale first, and the locales the order lacks last.
	require.Equal(t, []string{"en", "de"}, locales(a.OrderedCatalogs(nil)))
	require.Equal(t, []string{"de", "en"}, locales(a.OrderedCatalogs([]string{"de"})))

	order := []string{"de", "en"}
	require.True(t, a.IsLocaleOrder(order))
	tk := findTIK(t, a, "first")
	require.Equal(t, order, messageLocales(app.CopyTIK(tk, order)))
	require.Equal(t, []string{"en", "de"}, messageLocales(tk))
	data := a.BuildFilteredDataIndex(nil, nil, nil, nil, 0, 10, "", order)
	require.Equal(t, order, locales(data.Catalogs))
	for _, tk := range data.TIKs {
		require.Equal(t, order, messageLocales(&tk), tk.TIK)
	}
	var stats []string
	for _, ls := range a.BuildDashboardStats(order).Locales {
		stats = append(stats, ls.Locale)
	}
	require.Equal(t, order, stats)

	for _, order := range [][]string{
		{"de"}, {"de", "de"}, {"de", "fr"}, {"de", "en", "fr"},
	} {
		require.False(t, a.IsLocaleOrder(order), order)
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	require.Nil(t, app.ReadLocaleOrder(r))
	r.AddCookie(&http.Cookie{Name: "toki-locale-order", Value: "de.en"})
	require.Equal(t, order, app.ReadLocaleOrder(r))
}

// TestCheckProject makes sure the project page finds the first thing
// that keeps a folder from opening.
func TestCheckProject(t *testing.T) {
	dir := t.TempDir()
	a := app.NewApp("", "internal/tokibundle", env)
	require.Equal(t, template.ProjectCheck{}, a.CheckProject(""))

	missing := filepath.Join(dir, "missing")
	require.Equal(t, template.ProjectCheck{
		Dir: missing, Problem: template.CheckNoFolder, Bundle: "internal/tokibundle",
	}, a.CheckProject(missing))
	require.Equal(t, template.ProjectCheck{
		Dir: dir, Problem: template.CheckNoModule, Bundle: "internal/tokibundle",
	}, a.CheckProject(dir))

	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	write("go.mod", "module example.com/shop\n")
	require.Equal(t, template.ProjectCheck{
		Dir:         dir,
		Problem:     template.CheckNoBundle,
		Module:      "example.com/shop",
		Bundle:      "internal/tokibundle",
		InitCommand: "toki init -b internal/tokibundle",
	}, a.CheckProject(dir))
	require.Equal(t, "toki init",
		app.NewApp("", "tokibundle", env).CheckProject(dir).InitCommand)

	write("internal/tokibundle/"+app.MainBundleFileGo, "package tokibundle\n")
	write("internal/tokibundle/catalog_en.arb", "{}")
	write("internal/tokibundle/catalog_de.arb", "{}")
	require.Equal(t, template.ProjectCheck{
		Dir:        dir,
		Module:     "example.com/shop",
		Bundle:     "internal/tokibundle",
		NumLocales: 2,
	}, a.CheckProject(dir))
}

// TestRecentProjects makes sure the cookie keeps any path,
// each once and at most 5.
func TestRecentProjects(t *testing.T) {
	recent := app.RecentProjects([]string{
		"/a b/c&d", "/e", "/a b/c&d", "/f;g", "/h", "/i", "/j",
	})
	require.Equal(t, []string{"/a b/c&d", "/e", "/f;g", "/h", "/i"}, recent)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	require.Nil(t, app.ReadRecentProjects(r))
	r.AddCookie(&http.Cookie{
		Name: "toki-recent-projects", Value: app.RecentProjectsCookieValue(recent),
	})
	require.Equal(t, recent, app.ReadRecentProjects(r))
}

// TestReadUIPrefs makes sure the editor takes only valid preferences
// from the cookies, which any page on localhost can set.
func TestReadUIPrefs(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: "toki-theme", Value: "x'+alert(1)+'"})
	r.AddCookie(&http.Cookie{Name: "toki-motion", Value: "reduced"})
	p := app.ReadUIPrefs(r)
	require.Equal(t, "system", p.Theme)
	require.Equal(t, "reduced", p.Motion)
}

// TestBuildBundlePanic makes sure a build that panics fails
// instead of ending the editor.
func TestBuildBundlePanic(t *testing.T) {
	a := app.NewApp(t.TempDir(), "tokibundle", env)
	a.BuildBundle = func([]string, string, string) error { panic("broken") }
	a.RunBuild()
	require.Equal(t, "panic: broken", a.SaveStatus().BuildErr)

	a.BuildBundle = func([]string, string, string) error { return nil }
	a.RunBuild()
	require.Empty(t, a.SaveStatus().BuildErr)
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
	require.False(t, tk.ICU[i].Draft())
}

// TestClearDefaultMessage makes sure the draft of a cleared message of the default
// locale, which has no fallback, can't be applied.
func TestClearDefaultMessage(t *testing.T) {
	p := newProject(t, "first")
	require.NoError(t, os.WriteFile(filepath.Join(p.dir, "main.go"), []byte(`package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		func main() { fmt.Println(toki.Default().String("{# files}", 3)) }
	`), 0o644))
	p.toki("", "generate")
	const active = "{var0, plural, other {# files}}"
	p.setMessages("de", map[string]string{
		active: "{var0, plural, one {# Datei} other {# Dateien}}",
	})

	a := p.start()
	tk := findTIK(t, a, "{# files}")
	require.NoError(t, a.SetMessage(tk.ID, "en", ""))
	require.NoError(t, a.SetMessage(tk.ID, "de", ""))
	en := findMessage(t, tk, "en")
	require.True(t, en.Invalid())
	require.Equal(t,
		template.SaveStatus{NumDrafts: 1, NumInvalidDrafts: 1}, a.SaveStatus())
	require.ErrorIs(t, a.ApplyDraft(tk.ID, "en"), datapages.ErrBadRequest)
	a.ApplyDrafts()
	require.Equal(t, active, p.catalog("en").Messages[tk.ID].ICUMessage)
	require.Empty(t, p.catalog("de").Messages[tk.ID].ICUMessage)
	require.Equal(t, template.SaveStatus{NumInvalidDrafts: 1}, a.SaveStatus())
}

// TestApplyMatchesCLI makes sure the editor applies a draft
// if and only if toki apply -drafts does.
func TestApplyMatchesCLI(t *testing.T) {
	p := newProject(t, "first")
	require.NoError(t, os.WriteFile(filepath.Join(p.dir, "main.go"), []byte(`package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		func main() {
			r := toki.Default()
			fmt.Println(r.String("{# files}", 3))
			fmt.Println(r.String("Hello {name}!", toki.String{Value: "Ada"}))
		}
	`), 0o644))
	p.toki("", "generate")
	p.toki("", "add", "ru")
	a := p.start()
	for _, tt := range []struct {
		name, tik, locale, draft string
		expect                   bool
	}{
		{
			"every plural option", "{# files}", "ru",
			"{var0, plural, one {# файл} few {# файла} many {# файлов} other {# файла}}",
			true,
		},
		{
			"missing plural options", "{# files}", "ru",
			"{var0, plural, one {# файл} other {# файлов}}", false,
		},
		{
			"missing plural option of the default locale", "{# files}", "en",
			"{var0, plural, other {# files!}}", false,
		},
		{
			"plural option of another language", "{# files}", "de",
			"{var0, plural, one {# Datei} few {# Dateien} other {# Dateien}}", false,
		},
		{"missing argument", "{# files}", "de", "Dateien", false},
		{"syntax error", "{# files}", "de", "{var0, plural", false},
		{"name", "Hello {name}!", "de", "Hallo {var0}!", true},
		{
			"every gender", "Hello {name}!", "ru",
			"{var0_gender, select, male {Уважаемый {var0}} female {Уважаемая {var0}} " +
				"other {Здравствуйте, {var0}}}!",
			true,
		},
		{
			"missing gender", "Hello {name}!", "ru",
			"{var0_gender, select, male {Уважаемый {var0}} other {Привет, {var0}}}!",
			false,
		},
		{
			"unknown gender", "Hello {name}!", "de",
			"{var0_gender, select, male {Herr {var0}} female {Frau {var0}} " +
				"neutral {{var0}} other {{var0}}}!",
			false,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tk := findTIK(t, a, tt.tik)
			require.NoError(t, a.SetMessage(tk.ID, tt.locale, tt.draft))
			msg := findMessage(t, tk, tt.locale)
			require.Equal(t, tt.expect, msg.CanApply())
			status := a.SaveStatus()
			if tt.expect {
				require.Equal(t, 1, status.NumDrafts)
			} else {
				require.Equal(t, 1, status.NumInvalidDrafts)
				require.ErrorIs(t,
					a.ApplyDraft(tk.ID, tt.locale), datapages.ErrBadRequest)
			}

			res, _ := cli.Run(
				[]string{"toki", "apply", "-drafts", "-id", tk.ID, "-locale", tt.locale},
				env, toki.Default(), nil, io.Discard, io.Discard, time.Now(),
			)
			if tt.expect {
				require.NoError(t, res.Err)
			} else {
				require.Equal(t, &cli.RejectedError{Rejected: 1}, res.Err)
			}
			_, err := a.ResetMessage(tk.ID, tt.locale)
			require.NoError(t, err)
		})
	}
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
		"Hello {var0_gender, select, other {{var0}}}!": "{var0_gender, select, " +
			"female {Hallo {var0}!} male {Hallo {var0}!} " +
			"neutral {Hallo!} other {Hallo!}}",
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

// catalog reads the catalog of loc.
func (p *project) catalog(loc string) *arb.File {
	p.t.Helper()
	f, err := os.Open(filepath.Join(p.dir, "tokibundle", "catalog_"+loc+".arb"))
	require.NoError(p.t, err)
	defer func() { _ = f.Close() }()
	catalog, err := arb.NewDecoder().Decode(f)
	require.NoError(p.t, err)
	return catalog
}

// setMessages writes messages, keyed by their en message, into the catalog of loc.
func (p *project) setMessages(loc string, messages map[string]string) {
	p.t.Helper()
	en, catalog := p.catalog("en"), p.catalog(loc)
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
	data := a.BuildFilteredDataIndex(nil, nil, nil, nil, 0, 10, query, nil)
	for _, tk := range data.TIKs {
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
	require.Equal(t, []string{"first"}, searchTIKs(t, a, "Erstens"))
}

// TestSearch makes sure a search ignores case and lists, in order,
// the TIKs that contain all of its words.
func TestSearch(t *testing.T) {
	p := newProject(t, "Apple pie", "apple tart", "Banana")
	a := p.start()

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
		showStatuses, showDomains map[string]bool, pageIdx int,
	) (pageIdxShown int, tiks []string) {
		t.Helper()
		data := a.BuildFilteredDataIndex(
			showStatuses, nil, nil, showDomains, pageIdx, 10, "apple", nil,
		)
		for _, tk := range data.TIKs {
			tiks = append(tiks, tk.TIK)
		}
		return data.PageIdx, tiks
	}

	_, tiks := search(map[string]bool{template.StatusChanged: true}, nil, 0)
	require.Equal(t, []string{"apple one"}, tiks)

	// A TIK shows when it has any of the statuses.
	_, tiks = search(map[string]bool{
		template.StatusChanged:      true,
		template.StatusUntranslated: true,
	}, nil, 0)
	require.ElementsMatch(t, []string{"apple one", "apple two"}, tiks)

	_, tiks = search(map[string]bool{}, nil, 0)
	require.Empty(t, tiks)

	_, tiks = search(nil, map[string]bool{"other": true}, 0)
	require.Empty(t, tiks)

	pageIdx, tiks := search(nil, nil, 5)
	require.Zero(t, pageIdx)
	require.ElementsMatch(t, []string{"apple one", "apple two"}, tiks)
}

// TestKindFilter makes sure a TIK shows when it has any of the kinds of
// placeholders shown, and each of the filters of kinds and statuses counts
// the TIKs that the other one shows.
func TestKindFilter(t *testing.T) {
	p := newProject(t, "first")
	require.NoError(t, os.WriteFile(filepath.Join(p.dir, "main.go"), []byte(`package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		import "github.com/romshark/cldr/locale"
		func main() {
			r, _ := toki.Match(locale.MustParse("en"))
			fmt.Println(r.String("{# files}", 3))
			fmt.Println(r.String("{text} holds {# files} of {text}", "a", 3, "b"))
			fmt.Println(r.String("Hello {name}!", toki.String{Value: "Ada"}))
			fmt.Println(r.String("Goodbye"))
		}
	`), 0o644))
	p.toki("", "generate")
	a := p.start()
	require.Equal(t, []string{template.KindText, template.KindPlural},
		findTIK(t, a, "{text} holds {# files} of {text}").Kinds)
	require.NoError(t, a.SetMessage(findTIK(t, a, "Goodbye").ID, "de", "Tschüss"))

	filter := func(showStatuses, showKinds map[string]bool) template.DataIndex {
		t.Helper()
		return a.BuildFilteredDataIndex(
			showStatuses, showKinds, nil, nil, 0, 10, "", nil)
	}
	tiks := func(data template.DataIndex) (tiks []string) {
		for _, tk := range data.TIKs {
			tiks = append(tiks, tk.TIK)
		}
		return tiks
	}

	data := filter(nil, map[string]bool{template.KindPlural: true})
	require.ElementsMatch(t,
		[]string{"{# files}", "{text} holds {# files} of {text}"}, tiks(data))
	require.Equal(t, map[string]int{
		template.KindPlural: 2, template.KindText: 1,
		template.KindName: 1, template.KindPlain: 1,
	}, data.NumKinds)
	require.Equal(t, 2, data.NumUntranslated)
	require.Zero(t, data.NumChanged)

	data = filter(nil, map[string]bool{template.KindPlain: true, template.KindName: true})
	require.ElementsMatch(t, []string{"Hello {name}!", "Goodbye"}, tiks(data))

	data = filter(map[string]bool{template.StatusChanged: true}, nil)
	require.Equal(t, []string{"Goodbye"}, tiks(data))
	require.Equal(t, map[string]int{template.KindPlain: 1}, data.NumKinds)
	require.Equal(t, 1, data.NumChanged)

	require.Empty(t, tiks(filter(nil, map[string]bool{})))
}

// TestOutdatedMessage makes sure the editor counts, filters and shows outdated
// messages and restores their previous translation, on disk too.
func TestOutdatedMessage(t *testing.T) {
	p := newProject(t, "Hello world")
	oldID := findTIK(t, p.start(), "Hello world").ID
	p.toki(fmt.Sprintf(`{%q: {"de": "Hallo Welt"}}`, oldID), "apply")
	p.writeMain("Hello world!")
	p.toki("", "generate")

	a := p.start()
	tk := findTIK(t, a, "Hello world!")
	msg := findMessage(t, tk, "de")
	require.True(t, msg.Outdated())
	require.False(t, msg.Untranslated())
	require.Equal(t, "Hello world", msg.PreviousSource)
	require.Equal(t, "Hallo Welt", msg.PreviousMessage)

	data := a.BuildFilteredDataIndex(
		map[string]bool{template.StatusOutdated: true}, nil, nil, nil, 0, 10, "", nil)
	require.Equal(t, 1, data.NumOutdated)
	require.Zero(t, data.NumUntranslated)
	require.Zero(t, data.NumComplete)
	require.Len(t, data.TIKs, 1)
	require.True(t, data.TIKs[0].IsOutdated)
	require.False(t, data.TIKs[0].IsComplete)

	stats := a.BuildDashboardStats(nil)
	require.Equal(t, 1, stats.NumOutdated)
	require.Zero(t, stats.NumComplete)
	i := slices.IndexFunc(stats.Locales, func(ls template.LocaleStats) bool {
		return ls.Locale == "de"
	})
	require.Equal(t, 1, stats.Locales[i].Outdated)
	require.Zero(t, stats.Locales[i].Untranslated)

	var page strings.Builder
	require.NoError(t,
		template.PageTIK(toki.Default(), tk, template.SaveStatus{}, false, nil).
			Render(t.Context(), &page))
	require.Contains(t, page.String(), "Hallo Welt")
	require.Contains(t, page.String(),
		"/use-previous-translation/?t="+tk.ID+"&amp;l=de")

	id := tk.ID
	require.ErrorIs(t, a.UsePreviousTranslation(id, "en"), datapages.ErrBadRequest)
	require.ErrorIs(t, a.UsePreviousTranslation(oldID, "de"), datapages.ErrBadRequest)

	require.NoError(t, a.UsePreviousTranslation(id, "de"))
	require.Equal(t, "Hallo Welt", msg.Message)
	require.True(t, msg.Draft())
	require.False(t, msg.Outdated())
	data = a.BuildFilteredDataIndex(
		map[string]bool{template.StatusComplete: true}, nil, nil, nil, 0, 10, "", nil)
	require.Equal(t, 1, data.NumComplete)
	reset, err := a.ResetMessage(id, "de")
	require.NoError(t, err)
	require.Empty(t, reset)
	require.True(t, msg.Outdated())
	require.False(t, msg.Draft())

	require.NoError(t, a.UsePreviousTranslation(id, "de"))
	require.NoError(t, a.ApplyDraft(id, "de"))
	de := p.catalog("de").Messages[id]
	require.Equal(t, "Hallo Welt", de.ICUMessage)
	_, _, ok := codeparse.Previous(de)
	require.False(t, ok)

	// Applying an empty message brings the previous translation back.
	require.NoError(t, a.SetMessage(id, "de", ""))
	require.True(t, msg.Outdated())
	require.NoError(t, a.ApplyDraft(id, "de"))
	de = p.catalog("de").Messages[id]
	require.Empty(t, de.ICUMessage)
	source, previous, _ := codeparse.Previous(de)
	require.Equal(t, "Hello world", source)
	require.Equal(t, "Hallo Welt", previous)
}

// TestDomainTree makes sure a domain counts and links the TIKs of its sub-domains
// with its own, and its checkbox is mixed when only some of them show.
func TestDomainTree(t *testing.T) {
	p := newProject(t, "In root")
	sub := filepath.Join(p.dir, "sub")
	require.NoError(t, os.Mkdir(sub, 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(sub, codeparse.DomainFileName), []byte("name: sub\n"), 0o644,
	))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "sub.go"), []byte(`package sub
		import "github.com/romshark/toki"
		func Text(r toki.Reader) string { return r.String("In sub") }
	`), 0o644))
	p.toki("", "generate")
	a := p.start()

	stats := a.BuildDashboardStats(nil)
	require.Len(t, stats.Domains, 1)
	root := stats.Domains[0]
	subName := root.FullName + ".sub"
	require.Equal(t, 2, root.NumTIKs)
	require.Len(t, root.SubDomains, 1)
	require.Equal(t, subName, root.SubDomains[0].FullName)
	require.Equal(t, 1, root.SubDomains[0].NumTIKs)
	var page strings.Builder
	require.NoError(t,
		template.PageDashboard(toki.Default(), stats).Render(t.Context(), &page))
	require.Contains(t, page.String(),
		"/tiks/?d="+url.QueryEscape(root.FullName+","+subName))

	data := a.BuildFilteredDataIndex(
		nil, nil, nil, map[string]bool{subName: true}, 0, 10, "", nil)
	require.Len(t, data.TIKs, 1)
	require.Equal(t, "In sub", data.TIKs[0].TIK)
	page.Reset()
	require.NoError(t,
		template.PageTIKs(toki.Default(), data).Render(t.Context(), &page))
	require.Contains(t, page.String(), `aria-checked="mixed" tabindex="0" aria-label="`+
		root.Name+`"`)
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
}

// "-mod=mod" lets the scan add the bundle's imports to go.mod.
var env = append(os.Environ(), "GOFLAGS=-mod=mod")

// newProject creates a module whose main.go uses tiks and generates
// its bundle with catalogs for en and de.
func newProject(t *testing.T, tiks ...string) *project {
	t.Helper()
	p := &project{t: t, dir: t.TempDir()}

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

// start starts an editor, which the test closes at its end.
func (p *project) start() *app.App {
	p.t.Helper()
	a := app.NewApp(p.dir, "tokibundle", env)
	p.t.Cleanup(func() { require.NoError(p.t, a.Close()) })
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

// TestSettingsAbout makes sure the settings describe the build
// and show the address only in the desktop app.
func TestSettingsAbout(t *testing.T) {
	a := app.NewApp("", "tokibundle", env)
	settings := func() string {
		t.Helper()
		body, _, _, err := app.PageSettings{App: a}.GET(
			httptest.NewRequest(http.MethodGet, "http://127.0.0.1:62561/settings/", nil))
		require.NoError(t, err)
		return render(t, body)
	}

	a.Build = buildinfo.Info{Version: buildinfo.Devel}
	page := settings()
	require.Contains(t, page, "Development build · Go ")
	require.NotContains(t, page, ">Toki Editor (devel)<")
	require.NotContains(t, page, "http://127.0.0.1:62561")

	a.Build = buildinfo.Info{
		Version: "v0.9.0",
		Commit:  "1c5d854f00c0ffee",
		Date:    "2026-12-29T16:23:25Z",
	}
	a.OpenNewWindow = func() {}
	page = settings()
	require.Contains(t, page, ">Toki Editor v0.9.0<")
	require.Contains(t, page, "Commit 1c5d854 · December 29, 2026 · Go ")
	require.Contains(t, page, `value="Toki v0.9.0`+"\n"+`commit: 1c5d854f00c0ffee`)
	require.Contains(t, page, "http://127.0.0.1:62561")
}

// TestLicenses makes sure the page of the licenses lists every component.
func TestLicenses(t *testing.T) {
	a := app.NewApp("", "tokibundle", env)
	a.Build.Version = "v0.9.0"
	body, _, err := app.PageLicenses{App: a}.GET(
		httptest.NewRequest(http.MethodGet, "/settings/licenses/", nil))
	require.NoError(t, err)
	page := render(t, body)

	file, err := app.StaticFS.ReadFile("static/THIRD_PARTY_LICENSES.txt")
	require.NoError(t, err)
	all, err := licenses.Parse(string(file))
	require.NoError(t, err)
	require.NotEmpty(t, all)
	require.Contains(t, page,
		fmt.Sprintf("includes %d open-source components.", len(all)))
	require.Equal(t, 1+len(all), strings.Count(page, "<pre"))
	for _, c := range append(all, licenses.Component{
		Name: "Toki", License: "MIT", Text: "Copyright (c) 2025 Roman Sharkov",
	}) {
		require.Contains(t, page, "<span>"+c.Name+"</span>")
		require.Contains(t, page, "<span>"+c.License+"</span>")
		require.Contains(t, page, html.EscapeString(c.Text))
	}
	require.Contains(t, page, "<span>"+runtime.Version()+"</span>")
}

func render(t *testing.T, c datapages.Component) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, c.Render(t.Context(), &b))
	return b.String()
}
