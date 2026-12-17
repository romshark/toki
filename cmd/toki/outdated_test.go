package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/romshark/cldr/locale"
	"github.com/stretchr/testify/require"

	editorapp "github.com/romshark/toki/editor/app"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/codeparse"
)

// outdatedMain returns the main.go of [applyModule] with hello and saved
// in place of "Hello {name}!" and "Saved", plus "Quit".
func outdatedMain(hello, saved string) string {
	return fmt.Sprintf(`
package main

import (
	"fmt"
	"os"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/toki"
	_ "tstmod/tokibundle"
)

func main() {
	r, _ := toki.Match(locale.MustParse(os.Args[1]))
	ada := toki.String{Value: "Ada", Gender: toki.GenderFemale}
	fmt.Println(r.String(%q, ada))
	fmt.Println(r.String("{# files} copied.", 3))
	fmt.Println(r.String(%q))
	fmt.Println(r.String("Quit"))
}
`, hello, saved)
}

// runGenerate runs toki generate, or toki lint with lint, in dir
// and returns what it logged. toki lint fails on the new TIKs.
func runGenerate(
	tb testing.TB, dir string, lint bool, args ...string,
) (stderr string, result cli.Result) {
	tb.Helper()
	command := "generate"
	if lint {
		command = "lint"
	}
	var errOut bytes.Buffer
	runInDir(tb, dir, func() {
		var exitCode int
		result, exitCode = cli.Run(append([]string{"toki", command}, args...),
			append(osEnv(), "NO_COLOR=1"), english, nil, &errOut, io.Discard, TimeNow)
		if lint {
			require.ErrorIs(tb, result.Err, cli.ErrBundleOutdated)
			require.Equal(tb, 1, exitCode)
			return
		}
		require.NoError(tb, result.Err)
		require.Zero(tb, exitCode)
	})
	return errOut.String(), result
}

// idOf returns the ID of the en message icu in dir.
func idOf(tb testing.TB, dir, icu string) string {
	tb.Helper()
	for id, msg := range readCatalog(tb, dir, "en").Messages {
		if msg.ICUMessage == icu {
			return id
		}
	}
	tb.Fatalf("no en message %q", icu)
	return ""
}

// requirePrevious requires message id of locale loc in dir to be outdated
// with message, the previous translation of source.
func requirePrevious(tb testing.TB, dir, loc, id, source, message string) {
	tb.Helper()
	msg := readCatalog(tb, dir, loc).Messages[id]
	require.Empty(tb, msg.ICUMessage)
	require.Equal(tb, map[string]any{
		codeparse.AttrPreviousSource:  source,
		codeparse.AttrPreviousMessage: message,
	}, msg.CustomAttributes, "%s %s", loc, id)
}

func TestGenerateOutdated(t *testing.T) {
	dir, _ := applyModule(t)
	setMessages(t, dir, "de", map[string]string{
		enHello: "Hallo {var0}!",
		enSaved: "Gespeichert",
	})
	setMessages(t, dir, "ru", map[string]string{enSaved: "Сохранено"})
	run := func(loc string) string {
		requireGofmt(t, dir)
		cmd := exec.Command("go", "run", ".", loc)
		cmd.Dir, cmd.Env = dir, osEnv()
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "output: %q", string(out))
		return string(out)
	}

	writeFiles(t, dir, map[string]string{
		"main.go": outdatedMain("Hello, {name}!", "Saved!"),
	})
	logged := []string{
		"[INFO] changed TIK: its translations are outdated\n" +
			`locales: "de"` + "\n" +
			`position: "main.go:15:14"` + "\n" +
			`previous-source: "Hello {var0}!"` + "\n" +
			`source: "Hello, {var0}!"`,
		"[INFO] changed TIK: its translations are outdated\n" +
			`locales: "de, ru"` + "\n" +
			`position: "main.go:17:14"` + "\n" +
			`previous-source: "Saved"` + "\n" +
			`source: "Saved!"`,
	}

	// toki lint reports the changed TIKs without writing.
	ss := snapshotFiles(t, dir)
	stderr, r := runGenerate(t, dir, true)
	ss.RequireUnchanged(t, dir)
	require.Equal(t, 2, r.ChangedTIKs)
	for _, s := range logged {
		require.Contains(t, stderr, s)
	}

	stderr, r = runGenerate(t, dir, false)
	require.Equal(t, 2, r.ChangedTIKs)
	for _, s := range logged {
		require.Contains(t, stderr, s)
	}
	hello, saved := idOf(t, dir, "Hello, {var0}!"), idOf(t, dir, "Saved!")
	requirePrevious(t, dir, "de", hello, enHello, "Hallo {var0}!")
	requirePrevious(t, dir, "de", saved, enSaved, "Gespeichert")
	requirePrevious(t, dir, "ru", saved, enSaved, "Сохранено")
	require.Empty(t, readCatalog(t, dir, "ru").Messages[hello].CustomAttributes,
		"no translation to keep")
	require.Empty(t, readCatalog(t, dir, "de").Messages[idOf(t, dir, "Quit")].
		CustomAttributes, "nothing like Quit was removed")

	// The bundle falls back to the default locale.
	require.Equal(t, "Hello, Ada!\n3 files copied.\nSaved!\nQuit\n", run("de"))

	stdout, r, exitCode := runList(t, dir, "-locale", "ru", "-status", "outdated")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, fmt.Sprintf(`OUTDATED ru %s main.go:17:14:
  "Сохранено"
  source changed: "Saved" → "Saved!"
1 message to translate
`, saved), stdout)

	stdout, _, _ = runList(t, dir, "-summary", "-json")
	require.JSONEq(t, `{
		"blank": 5, "outdated": 3, "invalid": 0, "incomplete": 1, "complete": 3,
		"locales": [
			{"locale": "de",
				"blank": 2, "outdated": 2, "invalid": 0, "incomplete": 0, "complete": 0},
			{"locale": "en",
				"blank": 0, "outdated": 0, "invalid": 0, "incomplete": 1, "complete": 3},
			{"locale": "ru",
				"blank": 3, "outdated": 1, "invalid": 0, "incomplete": 0, "complete": 0}
		]
	}`, stdout)

	// A TIK that changes again keeps the translation of the first.
	writeFiles(t, dir, map[string]string{
		"main.go": outdatedMain("Hello, {name}!", "Saved!!"),
	})
	stderr, _ = runGenerate(t, dir, false)
	require.Contains(t, stderr, `previous-source: "Saved!"`+"\n"+`source: "Saved!!"`)
	saved = idOf(t, dir, "Saved!!")
	requirePrevious(t, dir, "ru", saved, enSaved, "Сохранено")

	// A translation written by hand replaces the previous one.
	setMessages(t, dir, "ru", map[string]string{"Saved!!": "Сохранено!"})
	_, _ = runGenerate(t, dir, false)
	ru := readCatalog(t, dir, "ru").Messages[saved]
	require.Equal(t, "Сохранено!", ru.ICUMessage)
	require.Empty(t, ru.CustomAttributes)

	// toki apply confirms what toki list lists.
	stdout, _, _ = runList(t, dir, "-status", "outdated", "-json")
	stdout, _, r, exitCode = runApply(t, dir, stdout)
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, "applied 2 messages\n", stdout)
	de := readCatalog(t, dir, "de")
	require.Equal(t, "Hallo {var0}!", de.Messages[hello].ICUMessage)
	require.Empty(t, de.Messages[hello].CustomAttributes)
	require.Equal(t, "Hallo Ada!\n3 files copied.\nGespeichert\nQuit\n", run("de"))

	// An edit in the editor replaces the previous translation.
	writeFiles(t, dir, map[string]string{
		"main.go": outdatedMain("Hello, {name}!!", "Saved!!"),
	})
	_, _ = runGenerate(t, dir, false)
	hello = idOf(t, dir, "Hello, {var0}!!")
	requirePrevious(t, dir, "de", hello, "Hello, {var0}!", "Hallo {var0}!")
	_, err := cli.ApplyChangesAndBuild(osEnv(), dir, "tokibundle",
		locale.MustParse("en"),
		[]editorapp.BundleEdit{{Locale: "de", TIKID: hello, Message: "Hallo {var0}!!"}})
	require.NoError(t, err)
	de = readCatalog(t, dir, "de")
	require.Equal(t, "Hallo {var0}!!", de.Messages[hello].ICUMessage)
	require.Empty(t, de.Messages[hello].CustomAttributes)
}

// TestGenerateRemoved makes sure toki lint and toki generate report removed TIKs
// and the translations they take along.
func TestGenerateRemoved(t *testing.T) {
	dir, ids := applyModule(t)
	setMessages(t, dir, "de", map[string]string{
		enHello: "Hallo {var0}!",
		enSaved: "Gespeichert",
	})
	setMessages(t, dir, "ru", map[string]string{enSaved: "Сохранено"})
	// Saved goes, and Quit is too unlike it to keep its translations.
	writeFiles(t, dir, map[string]string{
		"main.go": outdatedMain("Hello, {name}!", "Quit"),
	})
	logged := "[WARN] removed TIK: its translations are deleted\n" +
		fmt.Sprintf("id: %q\n", ids[enSaved]) +
		`locales: "de, ru"` + "\n" +
		`source: "Saved"`

	ss := snapshotFiles(t, dir)
	stderr, _ := runGenerate(t, dir, true)
	ss.RequireUnchanged(t, dir)
	require.Contains(t, stderr, logged)
	require.NotContains(t, stderr, "Hello {var0}!\n", "its changed TIK keeps de")

	var stdout bytes.Buffer
	runInDir(t, dir, func() {
		r, exitCode := cli.Run([]string{"toki", "lint", "-json"}, osEnv(), english, nil,
			io.Discard, io.Discard, TimeNow)
		require.ErrorIs(t, r.Err, cli.ErrBundleOutdated)
		require.Equal(t, 1, exitCode)
		r.Print(english, &stdout)
	})
	var result struct {
		TIKsRemoved int              `json:"tiks-removed"`
		Removed     []cli.RemovedTIK `json:"removed"`
	}
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &result))
	require.Equal(t, 2, result.TIKsRemoved)
	require.ElementsMatch(t, []cli.RemovedTIK{
		{ID: ids[enHello], Source: enHello},
		{ID: ids[enSaved], Source: enSaved, Locales: []string{"de", "ru"}},
	}, result.Removed)

	stderr, r := runGenerate(t, dir, false)
	require.Contains(t, stderr, logged)
	require.Equal(t, result.Removed, r.Removed)
	_, ok := readCatalog(t, dir, "de").Messages[ids[enSaved]]
	require.False(t, ok)
}

// TestMessagesWithoutTIK makes sure the bundle leaves out messages whose TIK is gone,
// which toki apply keeps, and that toki generate deletes them from every catalog.
func TestMessagesWithoutTIK(t *testing.T) {
	dir, ids := applyModule(t)
	setMessages(t, dir, "de", map[string]string{enSaved: "Gespeichert"})
	// A merge can leave a message that only the catalog of another locale holds.
	const stray = "msg0000000000000001"
	de := readCatalog(t, dir, "de")
	de.Messages[stray] = arb.Message{ID: stray, ICUMessage: "Verwaist"}
	var buf bytes.Buffer
	require.NoError(t, arb.Encode(&buf, de, "\t"))
	path := filepath.Join(dir, "tokibundle", "catalog_de.arb")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
	// Saved is gone from the source code.
	writeFiles(t, dir, map[string]string{"main.go": `
package main

import (
	"fmt"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/toki"
	_ "tstmod/tokibundle"
)

func main() {
	r, _ := toki.Match(locale.MustParse("de"))
	ada := toki.String{Value: "Ada", Gender: toki.GenderFemale}
	fmt.Println(r.String("Hello {name}!", ada))
	fmt.Println(r.String("{# files} copied.", 3))
}
`})

	_, _, r, exitCode := runApply(t, dir,
		applyInput(t, [3]string{"de", ids[enHello], "Hallo {var0}!"}))
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	requireRunOutput(t, dir, ".", "Hallo Ada!\n3 files copied.")

	removed := []cli.RemovedTIK{
		{ID: stray, Locales: []string{"de"}},
		{ID: ids[enSaved], Source: enSaved, Locales: []string{"de"}},
	}
	ss := snapshotFiles(t, dir)
	runInDir(t, dir, func() {
		r, exitCode = cli.Run([]string{"toki", "lint"}, osEnv(), english, nil,
			io.Discard, io.Discard, TimeNow)
	})
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.ElementsMatch(t, removed, r.Removed)
	ss.RequireUnchanged(t, dir)

	_, r = runGenerate(t, dir, false)
	require.ElementsMatch(t, removed, r.Removed)
	de = readCatalog(t, dir, "de")
	require.NotContains(t, de.Messages, stray)
	require.NotContains(t, de.Messages, ids[enSaved])
	requireRunOutput(t, dir, ".", "Hallo Ada!\n3 files copied.")
}
