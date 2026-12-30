package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/codeparse"
)

// setDraft gives message id of the catalog of loc in dir the draft of toki edit.
func setDraft(tb testing.TB, dir, loc, id, draft string) {
	tb.Helper()
	catalog := readCatalog(tb, dir, loc)
	msg := catalog.Messages[id]
	codeparse.SetDraft(&msg, draft)
	catalog.Messages[id] = msg
	var buf bytes.Buffer
	require.NoError(tb, arb.Encode(&buf, catalog, "\t"))
	path := filepath.Join(dir, "tokibundle", "catalog_"+loc+".arb")
	require.NoError(tb, os.WriteFile(path, buf.Bytes(), 0o644))
}

// TestApplyDraft makes sure toki apply keeps a draft for its author unless
// the translation equals it.
func TestApplyDraft(t *testing.T) {
	dir, ids := applyModule(t)
	saved := ids[enSaved]
	setDraft(t, dir, "de", saved, "Gespeichert")
	setDraft(t, dir, "ru", saved, "Сохранено")

	stdout, _, r, _ := runApply(t, dir, applyInput(t,
		[3]string{"de", saved, "Gesichert"}, [3]string{"ru", saved, "Сохранено"}))
	require.NoError(t, r.Err)
	require.Equal(t, "applied 2 messages\n", stdout)
	de := readCatalog(t, dir, "de").Messages[saved]
	require.Equal(t, "Gesichert", de.ICUMessage)
	require.Equal(t, map[string]any{codeparse.AttrDraft: "Gespeichert"},
		de.CustomAttributes)
	ru := readCatalog(t, dir, "ru").Messages[saved]
	require.Equal(t, "Сохранено", ru.ICUMessage)
	require.Empty(t, ru.CustomAttributes)

	// Applying the message again deletes a draft equal to it.
	setDraft(t, dir, "de", saved, "Gesichert")
	_, _, r, _ = runApply(t, dir, applyInput(t, [3]string{"de", saved, "Gesichert"}))
	require.NoError(t, r.Err)
	require.Empty(t, readCatalog(t, dir, "de").Messages[saved].CustomAttributes)
}

// readGenerated returns the generated Go files of the bundle of the module in dir.
func readGenerated(tb testing.TB, dir string) map[string]string {
	tb.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "tokibundle", "*_gen.go"))
	require.NoError(tb, err)
	require.NotEmpty(tb, paths)
	files := make(map[string]string, len(paths))
	for _, p := range paths {
		content, err := os.ReadFile(p)
		require.NoError(tb, err)
		files[filepath.Base(p)] = string(content)
	}
	return files
}

// TestDraft makes sure toki draft checks translations like toki apply and writes
// those that pass as drafts, without changing the messages or the bundle.
func TestDraft(t *testing.T) {
	dir, ids := applyModule(t)
	hello, saved := ids[enHello], ids[enSaved]
	setMessages(t, dir, "ru", map[string]string{enSaved: "Сохранено"})
	generated := readGenerated(t, dir)

	stdout, stderr, r, exitCode := runInput(t, dir, applyInput(t,
		[3]string{"de", hello, "Hallo {var0}!"},
		[3]string{"de", saved, "Gespeichert"},
		[3]string{"ru", hello, "Привет, {name}!"},
		// Equal to the message: nothing to review.
		[3]string{"ru", saved, "Сохранено"},
	), "draft")
	require.Equal(t, 1, exitCode)
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.Empty(t, stderr)
	require.Equal(t, fmt.Sprintf(`REJECTED ru %s
  "Привет, {name}!"
  unknown argument {name}, use {var0}, {var0, select, ...}, {var0_gender, select, ...}
  missing argument {var0}
drafted 3 messages
`, hello), stdout)
	de := readCatalog(t, dir, "de")
	require.Empty(t, de.Messages[hello].ICUMessage)
	require.Equal(t, map[string]any{codeparse.AttrDraft: "Hallo {var0}!"},
		de.Messages[hello].CustomAttributes)
	require.Equal(t, map[string]any{codeparse.AttrDraft: "Gespeichert"},
		de.Messages[saved].CustomAttributes)
	ru := readCatalog(t, dir, "ru")
	require.Empty(t, ru.Messages[hello].CustomAttributes)
	require.Equal(t, "Сохранено", ru.Messages[saved].ICUMessage)
	require.Empty(t, ru.Messages[saved].CustomAttributes)
	require.Equal(t, generated, readGenerated(t, dir))

	// It keeps a different draft and accepts an equal one.
	ss := snapshotFiles(t, dir)
	stdout, _, r, exitCode = runInput(t, dir, applyInput(t,
		[3]string{"de", hello, "Hallo, {var0}!"},
		[3]string{"de", saved, "Gespeichert"},
	), "draft", "-json")
	require.Equal(t, 1, exitCode)
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.JSONEq(t, fmt.Sprintf(`{"drafted": 1, "rejected": [
		{"locale": "de", "id": %q, "message": "Hallo, {var0}!",
			"errors": ["the message has another draft"]}
	]}`, hello), stdout)
	ss.RequireUnchanged(t, dir)

	// toki list -drafts lists them, and toki apply -drafts applies them.
	stdout, r, _ = runList(t, dir, "-drafts", "-format", "{locale} {id} {draft}")
	require.NoError(t, r.Err)
	require.ElementsMatch(t, []string{
		"de " + hello + " Hallo {var0}!", "de " + saved + " Gespeichert",
	}, strings.Split(strings.TrimSuffix(stdout, "\n"), "\n"))
	stdout, _, r, exitCode = runApply(t, dir, "", "-drafts")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, "applied 2 messages\n", stdout)
	de = readCatalog(t, dir, "de")
	require.Equal(t, "Hallo {var0}!", de.Messages[hello].ICUMessage)
	require.Empty(t, de.Messages[hello].CustomAttributes)
	require.Equal(t, "Gespeichert", de.Messages[saved].ICUMessage)
	require.NotEqual(t, generated, readGenerated(t, dir))
}

// TestApplyDrafts makes sure toki apply -drafts applies only the drafts
// that its flags select, and keeps those it rejects.
func TestApplyDrafts(t *testing.T) {
	dir, ids := applyModule(t)
	hello, saved := ids[enHello], ids[enSaved]
	setDraft(t, dir, "de", hello, "Hallo {name}!")
	setDraft(t, dir, "de", saved, "Gespeichert")
	setDraft(t, dir, "ru", saved, "Сохранено")

	_, _, r, _ := runApply(t, dir, "", "-drafts", "-locale", "ru")
	require.NoError(t, r.Err)
	require.Equal(t, "Сохранено", readCatalog(t, dir, "ru").Messages[saved].ICUMessage)
	require.Empty(t, readCatalog(t, dir, "de").Messages[saved].ICUMessage)

	stdout, _, r, exitCode := runApply(t, dir, "", "-drafts", "-id", hello, "-json")
	require.Equal(t, 1, exitCode)
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.JSONEq(t, fmt.Sprintf(`{"applied": 0, "rejected": [
		{"locale": "de", "id": %q, "message": "Hallo {name}!", "errors": [%q,
			"missing argument {var0}"]}
	]}`, hello, "unknown argument {name}, use {var0}, {var0, select, ...}, "+
		"{var0_gender, select, ...}"), stdout)
	de := readCatalog(t, dir, "de")
	require.Equal(t, map[string]any{codeparse.AttrDraft: "Hallo {name}!"},
		de.Messages[hello].CustomAttributes)
	require.Empty(t, de.Messages[saved].ICUMessage)

	// Without drafts there is nothing to do.
	ss := snapshotFiles(t, dir)
	stdout, _, r, exitCode = runApply(t, dir, "", "-drafts", "-locale", "ru")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, "applied 0 messages\n", stdout)
	ss.RequireUnchanged(t, dir)

	for _, args := range [][]string{
		{"-drafts", "-locale", "fr"},
		{"-drafts", "-domain", "app"},
		{"-drafts", "-id", "msg0"},
	} {
		_, _, r, exitCode = runApply(t, dir, "", args...)
		require.Error(t, r.Err)
		require.Equal(t, 1, exitCode)
	}
	ss.RequireUnchanged(t, dir)
}

// TestAddDraft makes sure toki add leaves the drafts of the default locale out
// of the catalogs it adds.
func TestAddDraft(t *testing.T) {
	dir, ids := applyModule(t)
	setDraft(t, dir, "en", ids[enFiles],
		"{var0, plural, one {# file} other {# files}} copied.")
	runOK(t, dir, "add", "fr")
	require.Empty(t, readCatalog(t, dir, "fr").Messages[ids[enFiles]].CustomAttributes)
}

// TestGenerateDrafts makes sure a changed TIK keeps the drafts of the TIK
// it replaces, and that toki generate warns about the drafts of a removed TIK.
func TestGenerateDrafts(t *testing.T) {
	dir, ids := applyModule(t)
	setMessages(t, dir, "de", map[string]string{enHello: "Hallo {var0}!"})
	setDraft(t, dir, "de", ids[enHello], "Hallo, {var0}!")
	setDraft(t, dir, "ru", ids[enSaved], "Сохранено")

	writeFiles(t, dir, map[string]string{
		"main.go": outdatedMain("Hello, {name}!", "Saved!"),
	})
	stderr, r := runGenerate(t, dir, false)
	require.Equal(t, 2, r.ChangedTIKs)
	require.Contains(t, stderr, `locales: "ru"`+"\n"+`position: "main.go:17:14"`)
	hello, saved := idOf(t, dir, enHelloComma), idOf(t, dir, "Saved!")
	require.Equal(t, map[string]any{
		codeparse.AttrPreviousSource:  enHello,
		codeparse.AttrPreviousMessage: "Hallo {var0}!",
		codeparse.AttrDraft:           "Hallo, {var0}!",
	}, readCatalog(t, dir, "de").Messages[hello].CustomAttributes)
	require.Equal(t, map[string]any{codeparse.AttrDraft: "Сохранено"},
		readCatalog(t, dir, "ru").Messages[saved].CustomAttributes)

	// Quit is too unlike Saved! to keep its draft.
	writeFiles(t, dir, map[string]string{
		"main.go": outdatedMain("Hello, {name}!", "Quit"),
	})
	stderr, _ = runGenerate(t, dir, false)
	require.Contains(t, stderr, "[WARN] removed TIK: its translations are deleted\n"+
		fmt.Sprintf("id: %q\n", saved)+`locales: "ru"`)
}

// TestListDraft makes sure toki list shows drafts and matches them.
func TestListDraft(t *testing.T) {
	dir, ids := applyModule(t)
	setMessages(t, dir, "de", map[string]string{enHello: "Hallo {var0}!"})
	setDraft(t, dir, "de", ids[enHello], "Hallo, {var0}!")
	setDraft(t, dir, "de", ids[enSaved], "Gespeichert")

	stdout, r, _ := runList(t, dir, "-locale", "de", "-id", ids[enSaved])
	require.NoError(t, r.Err)
	require.Contains(t, stdout, "\n  \"Saved\"\n  draft: \"Gespeichert\"\n")

	stdout, _, _ = runList(t, dir, "-locale", "de", "-json=id,draft",
		"-status", "complete", "-match", "Hallo, ")
	require.JSONEq(t, fmt.Sprintf(`{"total": 1, "tiks": [{"id": %q,
		"messages": {"de": {"draft": "Hallo, {var0}!"}}}]}`, ids[enHello]), stdout)

	stdout, _, _ = runList(t, dir, "-locale", "de", "-format", "{id} {draft}",
		"-match", "^Gespeichert$")
	require.Equal(t, ids[enSaved]+" Gespeichert\n", stdout)

	// -drafts lists the messages with drafts of every status, unless -status is set.
	stdout, _, _ = runList(t, dir, "-drafts", "-format", "{id} {status}",
		"-sort", "id")
	require.ElementsMatch(t, []string{
		ids[enHello] + " complete", ids[enSaved] + " blank",
	}, strings.Split(strings.TrimSuffix(stdout, "\n"), "\n"))
	stdout, _, _ = runList(t, dir, "-drafts", "-status", "blank", "-format", "{id}")
	require.Equal(t, ids[enSaved]+"\n", stdout)

	// An empty draft, of a cleared translation, is a draft too.
	setDraft(t, dir, "de", ids[enHello], "")
	stdout, _, _ = runList(t, dir, "-drafts", "-status", "complete")
	require.Contains(t, stdout, "\n  \"Hallo {var0}!\"\n  draft: \"\"\n")
	stdout, _, _ = runList(t, dir, "-drafts", "-status", "complete", "-json=id,draft")
	require.JSONEq(t, fmt.Sprintf(`{"total": 1, "tiks": [{"id": %q,
		"messages": {"de": {"draft": ""}}}]}`, ids[enHello]), stdout)
}

// TestEmptyDraft makes sure toki apply -drafts blanks a message with an empty draft,
// except one of the default locale, which has no fallback, and that toki apply
// and toki draft accept an empty message only for one.
func TestEmptyDraft(t *testing.T) {
	dir, ids := applyModule(t)
	hello, saved := ids[enHello], ids[enSaved]
	setMessages(t, dir, "de", map[string]string{
		enHello: "Hallo {var0}!", enSaved: "Gespeichert",
	})
	setDraft(t, dir, "de", hello, "")

	stdout, _, r, _ := runInput(t, dir, applyInput(t,
		[3]string{"de", hello, ""}, [3]string{"de", saved, ""}), "draft")
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.Equal(t, fmt.Sprintf("REJECTED de %s\n  \"\"\n  empty message\n"+
		"drafted 1 message\n", saved), stdout)
	stdout, _, r, _ = runInput(t, dir, applyInput(t,
		[3]string{"de", hello, "Hallo, {var0}!"}), "draft")
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.Contains(t, stdout, "the message has another draft")

	stdout, _, r, _ = runApply(t, dir, "", "-drafts")
	require.NoError(t, r.Err)
	require.Equal(t, "applied 1 message\n", stdout)
	de := readCatalog(t, dir, "de")
	require.Empty(t, de.Messages[hello].ICUMessage)
	require.Empty(t, de.Messages[hello].CustomAttributes)
	require.Equal(t, "Gespeichert", de.Messages[saved].ICUMessage)

	const completed = "{var0, plural, one {# file} other {# files}} copied."
	setMessages(t, dir, "en", map[string]string{enFiles: completed})
	setDraft(t, dir, "en", ids[enFiles], "")
	ss := snapshotFiles(t, dir)
	stdout, _, r, _ = runApply(t, dir, "", "-drafts")
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.Equal(t, fmt.Sprintf("REJECTED en %s\n  \"\"\n  empty message\n"+
		"applied 0 messages\n", ids[enFiles]), stdout)
	ss.RequireUnchanged(t, dir)
}
