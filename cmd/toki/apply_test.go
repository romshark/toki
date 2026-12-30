package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/testmod"
)

// applyModule returns a module with blank catalogs for de and ru,
// and the IDs of its messages by their en message.
func applyModule(tb testing.TB) (dir string, ids map[string]string) {
	tb.Helper()
	dir = tb.TempDir()
	testmod.Init(tb, dir, ModName)
	writeFiles(tb, dir, map[string]string{
		"main.go": `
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
	fmt.Println(r.String("Hello {name}!", ada))
	fmt.Println(r.String("{# files} copied.", 3))
	fmt.Println(r.String("Saved"))
}
`,
	})
	runOK(tb, dir, "init", "-l=en")
	runOK(tb, dir, "add", "de", "ru")
	en := readCatalog(tb, dir, "en")
	ids = make(map[string]string, len(en.Messages))
	for id, msg := range en.Messages {
		ids[msg.ICUMessage] = id
	}
	return dir, ids
}

// The en messages of [applyModule].
const (
	enHello = "Hello {var0_gender, select, other {{var0}}}!"
	enFiles = "{var0, plural, other {# files}} copied."
	enSaved = "Saved"
)

// readCatalog reads the catalog of loc of the module in dir.
func readCatalog(tb testing.TB, dir, loc string) *arb.File {
	tb.Helper()
	f, err := os.Open(filepath.Join(dir, "tokibundle", "catalog_"+loc+".arb"))
	require.NoError(tb, err)
	defer func() { _ = f.Close() }()
	catalog, err := arb.NewDecoder().Decode(f)
	require.NoError(tb, err)
	return catalog
}

// runApply runs toki apply with args in dir, with input on stdin,
// and returns what it wrote to stdout and stderr.
func runApply(
	tb testing.TB, dir, input string, args ...string,
) (stdout, stderr string, result cli.Result, exitCode int) {
	tb.Helper()
	return runInput(tb, dir, input, append([]string{"apply"}, args...)...)
}

// runInput runs toki with args in dir, with input on stdin,
// and returns what it wrote to stdout and stderr.
func runInput(
	tb testing.TB, dir, input string, args ...string,
) (stdout, stderr string, result cli.Result, exitCode int) {
	tb.Helper()
	env := append(osEnv(), "NO_COLOR=", "FORCE_COLOR=")
	var out, errOut bytes.Buffer
	runInDir(tb, dir, func() {
		result, exitCode = cli.Run(append([]string{"toki"}, args...),
			env, english, strings.NewReader(input), &errOut, &out, TimeNow)
	})
	return out.String(), errOut.String(), result, exitCode
}

// applyInput returns the toki apply input for messages, each as locale, ID and message.
func applyInput(tb testing.TB, messages ...[3]string) string {
	tb.Helper()
	in := make(map[string]map[string]string)
	for _, m := range messages {
		if in[m[1]] == nil {
			in[m[1]] = make(map[string]string)
		}
		in[m[1]][m[0]] = m[2]
	}
	b, err := json.Marshal(in)
	require.NoError(tb, err)
	return string(b)
}

// listInput is applyInput as toki list -json prints it, with a TIK per message.
func listInput(tb testing.TB, messages ...[3]string) string {
	tb.Helper()
	type message struct {
		Message string `json:"message"`
	}
	type tik struct {
		ID       string             `json:"id"`
		Messages map[string]message `json:"messages"`
	}
	var in struct {
		TIKs []tik `json:"tiks"`
	}
	for _, m := range messages {
		in.TIKs = append(in.TIKs, tik{m[1], map[string]message{m[0]: {m[2]}}})
	}
	b, err := json.Marshal(in)
	require.NoError(tb, err)
	return string(b)
}

func TestApply(t *testing.T) {
	dir, ids := applyModule(t)

	stdout, r, exitCode := runList(t, dir, "-json=id,source", "-locale", "de")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	var list struct {
		TIKs []struct {
			ID     string `json:"id"`
			Source string `json:"source"`
		} `json:"tiks"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &list))
	require.Len(t, list.TIKs, 3)
	german := map[string]string{
		enHello: "Hallo {var0}!",
		enFiles: "{var0, plural, one {# Datei} other {# Dateien}} kopiert.",
		enSaved: "Gespeichert",
	}
	var input [][3]string
	for _, tk := range list.TIKs {
		input = append(input, [3]string{"de", tk.ID, german[tk.Source]})
	}
	stdout, stderr, r, exitCode := runApply(t, dir, applyInput(t, input...))
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, "applied 3 messages\n", stdout)
	require.Empty(t, stderr)

	// It reads the file it names, completes the en message and selects on gender.
	path := filepath.Join(t.TempDir(), "ru.json")
	require.NoError(t, os.WriteFile(path, []byte(applyInput(t,
		[3]string{
			"en", ids[enFiles],
			"{var0, plural, one {# file} other {# files}} copied.",
		},
		[3]string{"ru", ids[enHello], "{var0_gender, select, " +
			"male {Уважаемый {var0}!} female {Уважаемая {var0}!} " +
			"other {Привет, {var0}!}}"},
		[3]string{"ru", ids[enFiles], "{var0, plural, one {# файл скопирован} " +
			"few {# файла скопировано} many {# файлов скопировано} " +
			"other {# файла скопировано}}."},
		// Unchanged.
		[3]string{"de", ids[enSaved], "Gespeichert"},
	)), 0o644))
	stdout, _, r, exitCode = runApply(t, dir, "", "-json", path)
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.JSONEq(t, `{"applied": 4, "rejected": []}`, stdout)

	require.Equal(t, "Gespeichert",
		readCatalog(t, dir, "de").Messages[ids[enSaved]].ICUMessage)
	require.Equal(t, "{var0, plural, one {# file} other {# files}} copied.",
		readCatalog(t, dir, "en").Messages[ids[enFiles]].ICUMessage)

	// toki apply regenerated the bundle.
	run := func(loc string) string {
		requireGofmt(t, dir)
		cmd := exec.Command("go", "run", ".", loc)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "output: %q", string(out))
		return string(out)
	}
	require.Equal(t, "Hallo Ada!\n3 Dateien kopiert.\nGespeichert\n", run("de"))
	require.Equal(t, "Уважаемая Ada!\n3 файла скопировано.\nSaved\n", run("ru"))
}

func TestApplyRejects(t *testing.T) {
	dir, ids := applyModule(t)
	hello, files, saved := ids[enHello], ids[enFiles], ids[enSaved]
	ss := snapshotFiles(t, dir)
	for _, tt := range []struct {
		name         string
		input        [][3]string
		expectErrors []string // Of the last message.
	}{
		{
			"no catalog",
			[][3]string{{"fr", saved, "Enregistré"}},
			[]string{`no catalog for locale "fr"`},
		},
		{
			"no message",
			[][3]string{{"de", "msg0", "Hallo"}},
			[]string{`no message "msg0"`},
		},
		{"empty", [][3]string{{"de", hello, ""}}, []string{"empty message"}},
		{"determined", [][3]string{{"en", saved, "Stored"}}, []string{
			"the TIK fully determines this message, change the TIK in the source code",
		}},
		{
			"syntax",
			[][3]string{{"de", hello, "Hallo {var0!"}},
			[]string{"invalid ICU message at index 11: unexpected token"},
		},
		{
			"plural option of another language",
			[][3]string{{
				"de", files,
				"{var0, plural, one {# Datei} few {# Dateien} other {# Dateien}}" +
					" kopiert.",
			}},
			[]string{`argument var0: invalid option "few"`},
		},
		{
			"no arguments",
			[][3]string{{"de", saved, "Gespeichert {var0, number}"}},
			[]string{"unknown argument {var0, number}, the message takes none"},
		},
		{
			"argument type",
			[][3]string{{"de", files, "{var0} Dateien kopiert."}},
			[]string{"unknown argument {var0}, use {var0, plural, ...}"},
		},
		{"argument name", [][3]string{{"de", hello, "Hallo {name}!"}}, []string{
			"unknown argument {name}, use {var0}, {var0, select, ...}, " +
				"{var0_gender, select, ...}",
			"missing argument {var0}",
		}},
		{
			"missing argument",
			[][3]string{{"de", files, "Dateien kopiert."}},
			[]string{"missing argument {var0, plural, ...}"},
		},
		{
			"missing options",
			[][3]string{{
				"ru", files,
				"{var0, plural, one {# файл} other {# файла}} скопировано.",
			}},
			[]string{`argument var0: missing options "few", "many"`},
		},
		{
			"gender",
			[][3]string{{"ru", hello, "{var0_gender, select, " +
				"male {Привет, {var0}!} neutral {Привет!} other {Привет, {var0}!}}"}},
			[]string{
				`argument var0_gender: invalid option "neutral"`,
				`argument var0_gender: missing option "female"`,
			},
		},
		{
			"gender of a text",
			[][3]string{{"ru", saved, "{var0_gender, select, " +
				"male {Сохранил} female {Сохранила} other {Сохранено}}"}},
			[]string{
				"unknown argument {var0_gender, select, ...}, the message takes none",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, r, exitCode := runApply(t, dir,
				applyInput(t, tt.input...), "-json")
			require.Equal(t, 1, exitCode)
			require.Equal(t, &cli.RejectedError{Rejected: len(tt.input)}, r.Err)
			require.Empty(t, stderr) // Result.Print logs the error.
			var report struct {
				Applied  int `json:"applied"`
				Rejected []struct {
					Locale  string   `json:"locale"`
					ID      string   `json:"id"`
					Message string   `json:"message"`
					Errors  []string `json:"errors"`
				} `json:"rejected"`
			}
			require.NoError(t, json.Unmarshal([]byte(stdout), &report))
			require.Zero(t, report.Applied)
			require.Len(t, report.Rejected, len(tt.input))
			last, in := report.Rejected[len(tt.input)-1], tt.input[len(tt.input)-1]
			got := [3]string{last.Locale, last.ID, last.Message}
			require.Equal(t, in, got)
			require.Equal(t, tt.expectErrors, last.Errors)
		})
	}

	// A message given twice: in 2 TIKs of a list, under an ID given twice
	// and under a locale given twice.
	for _, input := range []string{
		listInput(t,
			[3]string{"ru", hello, "Привет, {var0}!"},
			[3]string{"ru", hello, "Здравствуйте, {var0}!"},
		),
		fmt.Sprintf(`{%[1]q: {"ru": "Привет, {var0}!"},
			%[1]q: {"ru": "Здравствуйте, {var0}!"}}`, hello),
		fmt.Sprintf(`{%q: {"ru": "Привет, {var0}!", "ru": "Здравствуйте, {var0}!"}}`,
			hello),
	} {
		stdout, _, r, exitCode := runApply(t, dir, input, "-json")
		require.Equal(t, 1, exitCode)
		require.Equal(t, &cli.RejectedError{Rejected: 2}, r.Err)
		require.JSONEq(t, fmt.Sprintf(`{"applied": 0, "rejected": [
			{"locale": "ru", "id": %[1]q, "message": "Привет, {var0}!",
				"errors": ["message given more than once"]},
			{"locale": "ru", "id": %[1]q, "message": "Здравствуйте, {var0}!",
				"errors": ["message given more than once"]}
		]}`, hello), stdout)
	}
	ss.RequireUnchanged(t, dir)

	// The other messages of the input go into the catalogs.
	_, _, r, exitCode := runApply(t, dir, applyInput(t,
		[3]string{"de", hello, "Hallo {var5}!"},
		[3]string{"de", saved, "Gespeichert"},
	))
	require.Equal(t, 1, exitCode)
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	de := readCatalog(t, dir, "de")
	require.Empty(t, de.Messages[hello].ICUMessage)
	require.Equal(t, "Gespeichert", de.Messages[saved].ICUMessage)

	// An ID given twice with a locale each applies both.
	_, _, r, exitCode = runApply(t, dir, fmt.Sprintf(
		`{%[1]q: {"de": "Hallo {var0}!"}, %[1]q: {"ru": "Привет, {var0}!"}}`, hello))
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, "Hallo {var0}!",
		readCatalog(t, dir, "de").Messages[hello].ICUMessage)
	require.Equal(t, "Привет, {var0}!",
		readCatalog(t, dir, "ru").Messages[hello].ICUMessage)
}

func TestApplyText(t *testing.T) {
	dir, ids := applyModule(t)
	stdout, stderr, r, exitCode := runApply(t, dir, applyInput(t,
		[3]string{"de", ids[enHello], "Hallo {name}!"},
		[3]string{"de", ids[enSaved], "Gespeichert"},
	))
	require.Equal(t, 1, exitCode)
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.Empty(t, stderr)
	require.Equal(t, fmt.Sprintf(`REJECTED de %s
  "Hallo {name}!"
  unknown argument {name}, use {var0}, {var0, select, ...}, {var0_gender, select, ...}
  missing argument {var0}
applied 1 message
`, ids[enHello]), stdout)
}

func TestApplyErr(t *testing.T) {
	dir, ids := applyModule(t)
	ss := snapshotFiles(t, dir)
	for _, tt := range []struct {
		name, input string
		args        []string
		expectErr   error
		expectCode  int
	}{
		{"malformed", `{"msg0": {`, nil, cli.ErrReadingMessages, 1},
		{"empty", "", nil, cli.ErrNoMessages, 1},
		{"no messages", `{}`, nil, cli.ErrNoMessages, 1},
		{"no locales", `{"msg0": {}}`, nil, cli.ErrNoMessages, 1},
		{"no TIKs", `{"total": 0, "tiks": []}`, nil, cli.ErrNoMessages, 1},
		{"message without locale", `{"msg0": "Hallo"}`, nil, cli.ErrReadingMessages, 1},
		{"unterminated", `{"msg0": {"de": "Hallo"}`, nil, cli.ErrReadingMessages, 1},
		{
			"trailing input", `{"msg0": {"de": "Hallo"}} {"msg1": {"de": "Hallo"}}`,
			nil, cli.ErrTrailingInput, 1,
		},
		{"no file", "", []string{"missing.json"}, os.ErrNotExist, 1},
		{"too many files", "", []string{"a.json", "b.json"}, cli.ErrInvalidCLIArgs, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, r, exitCode := runApply(t, dir, tt.input, tt.args...)
			require.ErrorIs(t, r.Err, tt.expectErr)
			require.Equal(t, tt.expectCode, exitCode)
			require.Empty(t, stdout)
		})
	}

	// A TIK that toki generate hasn't added yet.
	writeFiles(t, dir, map[string]string{"new.go": `
package main

import "github.com/romshark/toki"

func greet(r toki.Reader) string { return r.String("Bye") }
`})
	_, _, r, exitCode := runApply(t, dir,
		applyInput(t, [3]string{"de", ids[enSaved], "Gespeichert"}))
	require.ErrorIs(t, r.Err, cli.ErrBundleOutdated)
	require.Equal(t, 1, exitCode)
	require.NoError(t, os.Remove(filepath.Join(dir, "new.go")))
	ss.RequireUnchanged(t, dir)
}

// toki lint and toki generate reject what toki apply rejects.
func TestLintInvalid(t *testing.T) {
	dir, ids := applyModule(t)
	setMessages(t, dir, "de", map[string]string{
		enHello: "Hallo {var1}!",
		enFiles: "{var0, plural, one {# Datei} few {# Dateien} other {# Dateien}}" +
			" kopiert.",
		enSaved: "Gespeichert",
	})
	setMessages(t, dir, "ru", map[string]string{
		enHello: "{var0_gender, select, female {Привет, {var0}!} " +
			"male {Привет, {var0}!} neutral {Привет!} other {Привет, {var0}!}}",
		enSaved: "{Сохранено",
	})
	for _, command := range []string{"lint", "generate"} {
		t.Run(command, func(t *testing.T) {
			var stderr bytes.Buffer
			ss := snapshotFiles(t, dir)
			runInDir(t, dir, func() {
				result, exitCode := cli.Run([]string{"toki", command},
					append(osEnv(), "NO_COLOR=1"), english, nil,
					&stderr, io.Discard, TimeNow)
				require.ErrorIs(t, result.Err, cli.ErrInvalidMessages)
				require.Equal(t, 1, exitCode)
			})
			ss.RequireUnchanged(t, dir)
			require.Contains(t, stderr.String(),
				"unknown argument {var1}, use {var0}, {var0, select, ...}, "+
					"{var0_gender, select, ...}")
			require.Contains(t, stderr.String(), "missing argument {var0}")
			require.Contains(t, stderr.String(), fmt.Sprintf(
				"[ERROR] argument var0: invalid option \"few\"\nid: %q\nlocale: \"de\"\n",
				ids[enFiles]))
			require.Contains(t, stderr.String(), fmt.Sprintf(
				"[ERROR] argument var0_gender: invalid option \"neutral\"\n"+
					"id: %q\nlocale: \"ru\"\n", ids[enHello]))
			require.Contains(t, stderr.String(), fmt.Sprintf(
				"[ERROR] invalid ICU message at index 19: unexpected EOF\n"+
					"id: %q\nlocale: \"ru\"\n", ids[enSaved]))
		})
	}
}

// TestGenerateAddsTIKsDespiteInvalidMessages makes sure toki generate adds new TIKs
// to catalogs with invalid messages, without which toki apply couldn't fix them.
func TestGenerateAddsTIKsDespiteInvalidMessages(t *testing.T) {
	dir, ids := applyModule(t)
	setMessages(t, dir, "de", map[string]string{enHello: "Hallo {var1}!"})
	// Toki up to v0.8.5 wrote ::currency/auto, which toki generate replaces.
	setMessages(t, dir, "ru", map[string]string{
		enSaved: "{var0, number, ::currency/auto} {",
	})
	writeFiles(t, dir, map[string]string{"new.go": `
package main

import "github.com/romshark/toki"

func greet(r toki.Reader) string { return r.String("Bye") }
`})
	generated := readGenerated(t, dir)

	ss := snapshotFiles(t, dir)
	_, _, r, _ := runInput(t, dir, "", "lint")
	require.ErrorIs(t, r.Err, cli.ErrInvalidMessages)
	ss.RequireUnchanged(t, dir)

	// A locale to add waits for the fix too.
	for _, args := range [][]string{{"generate"}, {"add", "fr"}} {
		_, stderr, r, exitCode := runInput(t, dir, "", args...)
		require.ErrorIs(t, r.Err, cli.ErrInvalidMessages)
		require.Equal(t, 1, exitCode)
		require.Contains(t, stderr, "unknown argument {var1}")
		require.Contains(t, stderr, "invalid ICU message")
		require.Equal(t, generated, readGenerated(t, dir))
		require.NoFileExists(t, filepath.Join(dir, "tokibundle", "catalog_fr.arb"))
	}
	bye := idOf(t, dir, "Bye")
	for _, loc := range []string{"de", "ru"} {
		require.Contains(t, readCatalog(t, dir, loc).Messages, bye, loc)
	}

	stdout, r, _ := runList(t, dir, "-status", "invalid")
	require.NoError(t, r.Err)
	require.Contains(t, stdout, ids[enHello])
	require.Contains(t, stdout, ids[enSaved])
	stdout, _, r, _ = runApply(t, dir, applyInput(t,
		[3]string{"de", ids[enHello], "Hallo {var0}!"},
		[3]string{"ru", ids[enSaved], "Сохранено"},
		[3]string{"de", bye, "Tschüss"},
	))
	require.NoError(t, r.Err, stdout)
	require.NotEqual(t, generated, readGenerated(t, dir))
	runOK(t, dir, "generate")
	runOK(t, dir, "lint")
}

// TestBuildInvalid makes sure the commands that rebuild the bundle refuse
// a catalog with an invalid message, which would make the bundle panic.
// They still write the messages they change.
func TestBuildInvalid(t *testing.T) {
	dir, ids := applyModule(t)
	saved := ids[enSaved]
	setMessages(t, dir, "de", map[string]string{enHello: "Hallo {var2}!"})
	generated := readGenerated(t, dir)
	const unknown = "unknown argument {var2}"

	stdout, stderr, r, exitCode := runApply(t, dir,
		applyInput(t, [3]string{"ru", saved, "Сохранено"}))
	require.ErrorIs(t, r.Err, cli.ErrInvalidMessages)
	require.Equal(t, 1, exitCode)
	require.Equal(t, "applied 1 message\n", stdout)
	require.Contains(t, stderr, unknown)
	require.Equal(t, "Сохранено", readCatalog(t, dir, "ru").Messages[saved].ICUMessage)
	require.Equal(t, generated, readGenerated(t, dir))

	setDraft(t, dir, "de", saved, "Gespeichert")
	_, stderr, r, _ = runApply(t, dir, "", "-drafts")
	require.ErrorIs(t, r.Err, cli.ErrInvalidMessages)
	require.Contains(t, stderr, unknown)
	require.Equal(t, "Gespeichert", readCatalog(t, dir, "de").Messages[saved].ICUMessage)
	require.Equal(t, generated, readGenerated(t, dir))

	err := cli.BuildBundle(osEnv(), dir, "tokibundle")
	require.ErrorIs(t, err, cli.ErrInvalidMessages)
	require.Equal(t, generated, readGenerated(t, dir))

	setMessages(t, dir, "en", map[string]string{enSaved: "Saved!"})
	_, stderr, r, _ = runInput(t, dir, "", "repair")
	require.ErrorIs(t, r.Err, cli.ErrInvalidMessages)
	require.Contains(t, stderr, "repair complete")
	require.Contains(t, stderr, unknown)
	require.Equal(t, enSaved, readCatalog(t, dir, "en").Messages[saved].ICUMessage)
	require.Equal(t, generated, readGenerated(t, dir))

	_, _, r, _ = runApply(t, dir,
		applyInput(t, [3]string{"de", ids[enHello], "Hallo {var0}!"}))
	require.NoError(t, r.Err)
	require.NotEqual(t, generated, readGenerated(t, dir))
}
