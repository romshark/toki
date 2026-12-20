package main

import (
	"bytes"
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
