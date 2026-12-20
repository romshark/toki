package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/arb"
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
	hello, saved := idOf(t, dir, "Hello, {var0}!"), idOf(t, dir, "Saved!")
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
}
