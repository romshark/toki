package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"go/format"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/gengo"
	"github.com/romshark/toki/internal/log"
	"github.com/romshark/toki/internal/testmod"
	"github.com/romshark/toki/internal/uilang"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/tik/tik-go"
	"github.com/stretchr/testify/require"
)

func TestVersion(t *testing.T) {
	for _, tt := range []struct {
		args []string
		full bool // Lists the dependencies.
	}{
		{[]string{"version"}, false},
		{[]string{"version", "-full"}, true},
		{[]string{"-version"}, false},
		{[]string{"--version"}, false},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var stderr, stdout bytes.Buffer
			res, exitCode := cli.Run(append([]string{"toki"}, tt.args...),
				osEnv(), english, nil, &stderr, &stdout, TimeNow)
			require.Equal(t, 0, exitCode)
			require.Zero(t, res)
			require.Empty(t, stderr.String())
			require.Contains(t, stdout.String(), "Toki "+cli.Version)
			require.Contains(t, stdout.String(), runtime.Version())
			if tt.full {
				require.Contains(t, stdout.String(), "\ndep\tgithub.com/stretchr/testify")
			} else {
				require.NotContains(t, stdout.String(), "\ndep\t")
			}
		})
	}
}

func TestHelp(t *testing.T) {
	commands := []string{
		"init", "add", "generate", "lint", "list", "apply", "draft", "edit", "repair",
		"version", "help",
	}

	t.Run("no command", func(t *testing.T) {
		var stderr, stdout bytes.Buffer
		res, exitCode := cli.Run([]string{"toki"}, osEnv(), english, nil,
			&stderr, &stdout, TimeNow)
		require.Equal(t, 2, exitCode)
		require.Zero(t, res)
		require.Empty(t, stdout.String())
		require.Contains(t, stderr.String(), "Usage:")
	})

	for _, args := range [][]string{
		{"help"}, {"-h"}, {"-help"}, {"--help"}, {"help", "help"}, {"help", "-h"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stderr, stdout bytes.Buffer
			res, exitCode := cli.Run(append([]string{"toki"}, args...),
				osEnv(), english, nil, &stderr, &stdout, TimeNow)
			require.Equal(t, 0, exitCode)
			require.Zero(t, res)
			require.Empty(t, stderr.String())
			require.Contains(t, stdout.String(), "Usage:")
			for _, c := range commands {
				require.Contains(t, stdout.String(), "\t"+c+" ")
			}
		})
	}

	for _, c := range commands[:len(commands)-1] {
		for _, args := range [][]string{
			{"help", c}, {c, "-h"}, {c, "-help"}, {c, "--help"},
		} {
			t.Run(strings.Join(args, " "), func(t *testing.T) {
				var stderr, stdout bytes.Buffer
				res, exitCode := cli.Run(append([]string{"toki"}, args...),
					osEnv(), english, nil, &stderr, &stdout, TimeNow)
				require.Equal(t, 0, exitCode)
				require.Zero(t, res)
				require.Empty(t, stderr.String())
				require.True(t, strings.HasPrefix(stdout.String(), "Usage: toki "+c),
					"unexpected usage: %q", stdout.String())
			})
		}
	}

	// The usage follows the reader of Run.
	t.Run("in German", func(t *testing.T) {
		var stderr, stdout bytes.Buffer
		res, exitCode := cli.Run(
			[]string{"toki", "help", "generate"}, osEnv(),
			uilang.Reader(locale.MustParse("de")), nil, &stderr, &stdout, TimeNow,
		)
		require.NoError(t, res.Err)
		require.Zero(t, exitCode)
		require.Empty(t, stderr.String())
		require.True(t, strings.HasPrefix(stdout.String(), "Verwendung: toki generate"),
			"unexpected usage: %q", stdout.String())
		require.NotContains(t, stdout.String(), "(default ")
	})
}

func TestRenderTIK(t *testing.T) {
	f := func(t *testing.T, expect, tik string, args ...any) {
		t.Helper()
		require.Equal(t, expect, renderTIK(tik, args))
	}

	f(t, "finished", "finished")
	f(t, "Complete", "[TIKs] Complete")
	f(t, `unknown command "x", run 'toki help'`,
		`unknown command "{text}", run 'toki help'`, "x")
	f(t, "3 files in docs copied", "{# files in {text}} copied", 3, "docs")
	f(t, "Ada joined", "{name} joined",
		toki.String{Value: "Ada", Gender: toki.GenderFemale})
	f(t, "{n} stays", `\{n\} stays`)
	f(t, "missing: ", "missing: {text}")
}

func TestCLIArgsErr(t *testing.T) {
	tests := []struct {
		args      []string
		expectErr error
	}{
		{[]string{"unknown"}, cli.ErrUnknownCommand},
		{[]string{"help", "unknown"}, cli.ErrUnknownCommand},
		{[]string{"generate", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"lint", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"list", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"edit", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"repair", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"apply", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"apply", "a.json", "b.json"}, cli.ErrInvalidCLIArgs},
		{[]string{"apply", "-drafts", "a.json"}, cli.ErrInvalidCLIArgs},
		{[]string{"apply", "-locale", "de"}, cli.ErrInvalidCLIArgs},
		{[]string{"apply", "-drafts=false", "-id", "msg0"}, cli.ErrInvalidCLIArgs},
		{[]string{"draft", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"draft", "a.json", "b.json"}, cli.ErrInvalidCLIArgs},
		{[]string{"version", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"init", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"add", "-unknown"}, cli.ErrInvalidCLIArgs},
		{[]string{"add"}, cli.ErrNoLocales},
		{[]string{"add", "de", "invalid"}, cli.ErrInvalidCLIArgs},
		{[]string{"add", "und"}, cli.ErrInvalidCLIArgs},
		{[]string{"init", "-l=invalid"}, cli.ErrInvalidCLIArgs},
		{[]string{"init", "-l=und"}, cli.ErrInvalidCLIArgs},
		// Only toki init creates the bundle, and only toki add adds catalogs.
		{[]string{"generate", "-l=en"}, cli.ErrInvalidCLIArgs},
		{[]string{"generate", "-ai-skills=false"}, cli.ErrInvalidCLIArgs},
		// An argument stops the parsing of flags, which would ignore those after it.
		{[]string{"generate", "./..."}, cli.ErrInvalidCLIArgs},
		{[]string{"lint", "./...", "-require-complete"}, cli.ErrInvalidCLIArgs},
		{[]string{"list", "-summary", "domain", "x"}, cli.ErrInvalidCLIArgs},
		{[]string{"edit", "x"}, cli.ErrInvalidCLIArgs},
		{[]string{"repair", "x"}, cli.ErrInvalidCLIArgs},
		{[]string{"version", "x"}, cli.ErrInvalidCLIArgs},
		{[]string{"init", "x"}, cli.ErrInvalidCLIArgs},
		{[]string{"generate", "-q", "-v"}, cli.ErrInvalidCLIArgs},
		{[]string{"lint", "-q", "-stat"}, cli.ErrInvalidCLIArgs},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			var stderr, stdout bytes.Buffer
			res, exitCode := cli.Run(append([]string{"toki"}, tt.args...),
				osEnv(), english, nil, &stderr, &stdout, TimeNow)
			require.Equal(t, 2, exitCode)
			require.ErrorIs(t, res.Err, tt.expectErr)
			require.Empty(t, stderr.String())
			require.Empty(t, stdout.String())
		})
	}
}

// TestNoBundle makes sure the commands that need a bundle fail without one.
func TestNoBundle(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n",
	})
	for _, command := range [][]string{
		{"add", "de"}, {"generate"}, {"lint"}, {"list"}, {"apply"}, {"repair"},
	} {
		t.Run(command[0], func(t *testing.T) {
			stdin := strings.NewReader(`{"msg0": {"de": "Hallo"}}`)
			runInDir(t, dir, func() {
				res, exitCode := cli.Run(append([]string{"toki"}, command...),
					osEnv(), english, stdin, io.Discard, io.Discard, TimeNow)
				require.ErrorIs(t, res.Err, cli.ErrNoBundle)
				require.Equal(t, 1, exitCode)
			})
		})
	}
}

// TestAnalyzingSourceErr makes sure the commands that scan the source code
// fail with [cli.ErrAnalyzingSource] when it doesn't load.
func TestAnalyzingSourceErr(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	runOK(t, dir, "init", "-l=en")
	writeFiles(t, dir, map[string]string{"main.go": "this file is broken"})
	for _, command := range [][]string{
		{"generate"}, {"lint"}, {"list"}, {"apply"}, {"repair"},
	} {
		t.Run(command[0], func(t *testing.T) {
			stdin := strings.NewReader(`{"msg0": {"en": "Hello"}}`)
			runInDir(t, dir, func() {
				res, exitCode := cli.Run(append([]string{"toki"}, command...),
					osEnv(), english, stdin, io.Discard, io.Discard, TimeNow)
				require.ErrorIs(t, res.Err, cli.ErrAnalyzingSource)
				require.Equal(t, 1, exitCode)
			})
		})
	}
}

func TestNoModule(t *testing.T) {
	dir := t.TempDir()
	commands := [][]string{
		{"init", "-l=en"},
		{"add", "de"},
		{"generate"},
		{"lint"},
		{"list"},
		{"apply"},
		{"edit"},
		{"repair"},
	}
	for _, command := range commands {
		t.Run(command[0], func(t *testing.T) {
			stdin := strings.NewReader(`{"msg0": {"de": "Hallo"}}`)
			runInDir(t, dir, func() {
				res, exitCode := cli.Run(append([]string{"toki"}, command...),
					osEnv(), english, stdin, io.Discard, io.Discard, TimeNow)
				require.ErrorIs(t, res.Err, cli.ErrNoModule)
				require.Equal(t, 1, exitCode)
			})
		})
	}
}

// TestInit makes sure `toki init` requires -l to create the bundle and leaves an
// existing bundle and domain file as they are.
func TestInit(t *testing.T) {
	run := func(t *testing.T, dir string, args ...string) (cli.Result, int) {
		t.Helper()
		var r cli.Result
		var exitCode int
		runInDir(t, dir, func() {
			r, exitCode = cli.Run(append([]string{"toki", "init"}, args...),
				osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
		})
		return r, exitCode
	}

	t.Run("no locale", func(t *testing.T) {
		dir := t.TempDir()
		testmod.Init(t, dir, ModName)
		r, exitCode := run(t, dir)
		require.ErrorIs(t, r.Err, cli.ErrInvalidCLIArgs)
		require.ErrorIs(t, r.Err, cli.ErrMissingLocaleParam)
		require.Equal(t, 2, exitCode)
		require.NoDirExists(t, filepath.Join(dir, "tokibundle"))
	})

	t.Run("existing bundle", func(t *testing.T) {
		dir := t.TempDir()
		testmod.Init(t, dir, ModName)
		writeFiles(t, dir, map[string]string{
			"main.go": "package main\n\nfunc main() {}\n",
		})
		runOK(t, dir, "init", "-l=en")
		ss := snapshotFiles(t, dir)
		runOK(t, dir, "init")
		runOK(t, dir, "init", "-l=en")
		ss.RequireUnchanged(t, dir)

		r, exitCode := run(t, dir, "-l=de")
		var mismatch *cli.LocaleMismatchError
		require.ErrorAs(t, r.Err, &mismatch)
		require.Equal(t, 1, exitCode)
		ss.RequireUnchanged(t, dir)
	})

	t.Run("existing domain file", func(t *testing.T) {
		dir := t.TempDir()
		testmod.Init(t, dir, ModName)
		const domain = "name: custom\ndescription: my custom domain"
		writeFiles(t, dir, map[string]string{".tokidomain.yml": domain})
		runOK(t, dir, "init", "-l=en")
		content, err := os.ReadFile(filepath.Join(dir, ".tokidomain.yml"))
		require.NoError(t, err)
		require.Equal(t, domain, string(content))
	})
}

// TestAdd makes sure `toki add` adds the catalogs that don't exist,
// and fails without a bundle.
func TestAdd(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	run := func(t *testing.T, args ...string) (stderr string, r cli.Result) {
		t.Helper()
		var errOut bytes.Buffer
		runInDir(t, dir, func() {
			r, _ = cli.Run(append([]string{"toki", "add"}, args...),
				append(osEnv(), "NO_COLOR=1"), english, nil, &errOut, io.Discard, TimeNow)
		})
		return errOut.String(), r
	}

	_, r := run(t, "de")
	require.ErrorIs(t, r.Err, cli.ErrNoBundle)

	runOK(t, dir, "init", "-l=en")
	stderr, r := run(t, "de", "en", "de")
	require.NoError(t, r.Err)
	require.Equal(t, 1, strings.Count(stderr, "added catalog"), stderr)
	require.Contains(t, stderr, "[INFO] catalog exists\nlocale: \"en\"", stderr)
	require.FileExists(t, filepath.Join(dir, "tokibundle", "catalog_de.arb"))

	stderr, r = run(t, "de")
	require.NoError(t, r.Err)
	require.Contains(t, stderr, "[INFO] catalog exists\nlocale: \"de\"", stderr)
}

// TestGenerateRemoveCatalog makes sure `toki generate` deletes the generated file
// of a deleted catalog and keeps the other files.
func TestGenerateRemoveCatalog(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de", "fr")
	bundle := filepath.Join(dir, "tokibundle")
	writeFiles(t, bundle, map[string]string{
		"own.go":                "package tokibundle",
		"sub/catalog_de_gen.go": gengo.Header + "\n\npackage sub",
	})

	require.NoError(t, os.Remove(filepath.Join(bundle, "catalog_de.arb")))
	runOK(t, dir, "generate")
	require.NoFileExists(t, filepath.Join(bundle, "catalog_de_gen.go"))
	require.FileExists(t, filepath.Join(bundle, "catalog_fr_gen.go"))
	require.FileExists(t, filepath.Join(bundle, "own.go"))
	require.FileExists(t, filepath.Join(bundle, "sub", "catalog_de_gen.go"))
}

func TestGenerateAndRun(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import (
				"fmt"
				"os"
				"time"
				"github.com/romshark/toki"
				_ "tstmod/tokibundle"

				"github.com/romshark/cldr/currency"
				"github.com/romshark/cldr/locale"
			)
			type count int
			type ratio float64
			type moment = time.Time
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("just text"))
				fmt.Println(r.String("It's okay!")) // Escaping single quote.
				fmt.Println(r.String("Run \x60toki generate\x60 first"))
				fmt.Println(r.String("first line\nsecond line"))
				_, _ = r.Write(os.Stdout, "write to stdout writer")

				fmt.Println(r.String("text: {text}", "something"))
				fmt.Println(r.String(
					"texts: ` + strings.Repeat("{text}|", 10) + `{text}",
					"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10",
				))

				fmt.Println(r.String("number: {number}", 3.1415912))
				fmt.Println(r.String("number: {number}", float64(10.1000)))
				fmt.Println(r.String("number: {number}", float32(123)))
				fmt.Println(r.String("{number} items", 2.5))
				fmt.Println(r.String("number and text: {number}{text}", 2.5, "!"))
				fmt.Println(r.String("{# files weigh {number}}", 2, 2.5))

				fmt.Println(r.String("integer: {integer}", 1024))
				fmt.Println(r.String("integer: {integer}", byte(42)))
				fmt.Println(r.String("integer: {integer}", int8(42)))
				fmt.Println(r.String("integer: {integer}", uint8(42)))
				fmt.Println(r.String("integer: {integer}", int16(42)))
				fmt.Println(r.String("integer: {integer}", uint16(42)))
				fmt.Println(r.String("integer: {integer}", int32(42)))
				fmt.Println(r.String("integer: {integer}", uint32(42)))
				fmt.Println(r.String("integer: {integer}", int64(42)))
				fmt.Println(r.String("integer: {integer}", uint64(42)))
				fmt.Println(r.String("integer: {integer}", int(42)))
				fmt.Println(r.String("integer: {integer}", uint(42)))
				fmt.Println(r.String("integer: {integer}", count(1234567)))
				fmt.Println(r.String("number: {number}", ratio(0.25)))
				fmt.Println(r.String("{# files weigh {number}}", count(1234), 1234.5))

				tm := time.Date(2025, 7, 14, 10, 11, 12, 0, time.UTC)
				fmt.Println(r.String("date-full: {date-full}", tm))
				fmt.Println(r.String("date-long: {date-long}", tm))
				fmt.Println(r.String("date-medium: {date-medium}", tm))
				fmt.Println(r.String("date-short: {date-short}", tm))
				fmt.Println(r.String("time-full: {time-full}", tm))
				fmt.Println(r.String("time-long: {time-long}", tm))
				fmt.Println(r.String("time-medium: {time-medium}", tm))
				fmt.Println(r.String("time-short: {time-short}", tm))
				fmt.Println(r.String("alias: {date-short}", moment(tm)))

				fmt.Println(r.String("currency: {currency}",
					toki.Currency{Amount: 3.99, Type: currency.USD}))
				fmt.Println(r.String("currency: {currency}",
					toki.Currency{Amount: 1234, Type: currency.JPY}))
			}
		`,
	})

	runOK(t, dir, "init", "-l=en")

	// A TIK with a line break stays a raw string literal.
	bundle, err := os.ReadFile(filepath.Join(dir, "tokibundle", "bundle_gen.go"))
	require.NoError(t, err)
	require.Contains(t, string(bundle), "= `first line\nsecond line`\n")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	// CLDR puts a narrow no-break space before AM and PM in English.
	expect := strings.ReplaceAll(stripLeadingSpaces(strings.TrimSpace(`
		just text
		It's okay!
		Run `+"`toki generate`"+` first
		first line
		second line
		write to stdout writertext: something
		texts: 0|1|2|3|4|5|6|7|8|9|10
		number: 3.142
		number: 10.1
		number: 123
		2.5 items
		number and text: 2.5!
		2 files weigh 2.5
		integer: 1,024
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 42
		integer: 1,234,567
		number: 0.25
		1,234 files weigh 1,234.5
		date-full: Monday, July 14, 2025
		date-long: July 14, 2025
		date-medium: Jul 14, 2025
		date-short: 7/14/25
		time-full: 10:11:12 AM Coordinated Universal Time
		time-long: 10:11:12 AM UTC
		time-medium: 10:11:12 AM
		time-short: 10:11 AM
		alias: 7/14/25
		currency: $3.99
		currency: ¥1,234
	`)), " AM", "\u202fAM")
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunFallback tests fallback to available catalogs when no catalog
// matches a particular locale.
func TestGenerateAndRunFallback(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				rEN, _ := toki.Match(locale.MustParse("en"))
				rDE, _ := toki.Match(locale.MustParse("de"))
				rES, _ := toki.Match(locale.MustParse("es")) // Fall back to English.
				rZU, _ := toki.Match(locale.MustParse("zu")) // Fall back to English.
				fmt.Println("EN:", rEN.String("translated")) // translated
				fmt.Println("DE:", rDE.String("translated")) // übersetzt
				fmt.Println("ES:", rES.String("translated")) // fallback to EN
				fmt.Println("ZU:", rZU.String("translated")) // fallback to EN
			}
		`,
		"tokibundle/catalog_de.arb": `{
			"@@locale": "de",
			"@@last_modified": "2025-01-01T01:01:01Z",
			"@@x-generator": "github.com/romshark/toki",
			"@@x-generator-version": "0.8.2",
			"msg9d21e6c2519b8be9": "übersetzt",
			"@msg9d21e6c2519b8be9": {
					"description": "übersetzt",
					"type": "text"
			}
		}`,
	})

	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")

	runInDir(t, dir, func() {
		args := []string{"toki", "generate"}
		result, exitCode := cli.Run(args, osEnv(), english, nil,
			io.Discard, io.Discard, TimeNow)
		require.NoError(t, result.Err)
		require.Zero(t, exitCode)
	})

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		EN: translated
		DE: übersetzt
		ES: translated
		ZU: translated
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunNoTranslationFallback tests falling back to default language
// when no translation is available for a particular TIK.
func TestGenerateAndRunNoTranslationFallback(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				rEN, _ := toki.Match(locale.MustParse("en"))
				rDE, _ := toki.Match(locale.MustParse("de"))
				rES, _ := toki.Match(locale.MustParse("es")) // Fall back to English.
				rZU, _ := toki.Match(locale.MustParse("zu")) // Fall back to English.
				fmt.Println("EN:", rEN.String("translated")) // translated
				fmt.Println("DE:", rDE.String("translated")) // übersetzt
				fmt.Println("ES:", rES.String("translated")) // fallback to EN
				fmt.Println("ZU:", rZU.String("translated")) // fallback to EN
			}
		`,
	})

	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")

	runInDir(t, dir, func() {
		args := []string{"toki", "generate"}
		result, exitCode := cli.Run(args, osEnv(), english, nil,
			io.Discard, io.Discard, TimeNow)
		require.NoError(t, result.Err)
		require.Zero(t, exitCode)
	})

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		EN: translated
		DE: translated
		ES: translated
		ZU: translated
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateHeadTxt makes sure the lines of head.txt start the generated files
// as gofmt-formatted comments, and that lines Go doesn't allow in comments fail.
func TestGenerateHeadTxt(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("hello"))
			}
		`,
	})
	head := filepath.Join(dir, "tokibundle", "head.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(head), 0o755))
	headTxt := "Copyright  \r\n\r\nLicense\t\n"
	require.NoError(t, os.WriteFile(head, []byte(headTxt), 0o644))
	_ = initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)

	requireGofmt(t, dir)
	start := gengo.Header + "\n// Copyright\n//\n// License\n\npackage tokibundle\n"
	for _, name := range []string{"bundle_gen.go", "catalog_en_gen.go"} {
		src, err := os.ReadFile(filepath.Join(dir, "tokibundle", name))
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(string(src), start), "%s:\n%s", name, src)
	}

	// Regenerating the bundle from the editor changes nothing.
	ss := snapshotFiles(t, dir)
	require.NoError(t, cli.BuildBundle(osEnv(), dir, "tokibundle"))
	ss.RequireUnchanged(t, dir)

	require.NoError(t, os.WriteFile(head, []byte("Copyright\n\x00"), 0o644))
	runInDir(t, dir, func() {
		res, _ := cli.Run([]string{"toki", "generate"},
			osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
		require.EqualError(t, res.Err, "head.txt line 2: invalid character")
	})
	require.EqualError(t, cli.BuildBundle(osEnv(), dir, "tokibundle"),
		"head.txt line 2: invalid character")
}

// TestGenerateAndRunSelectOrdinal makes sure selectordinal messages
// pick their option by the locale's ordinal plural rules.
func TestGenerateAndRunSelectOrdinal(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				for _, n := range []int{1, 2, 3, 4, 11, 12, 13, 21, 22, 23} {
					fmt.Println(r.String("You finished {ordinal}!", n))
				}
			}
		`,
	})

	_ = initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)

	// Add the English ordinal options the TIK can't produce.
	setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_en.arb"),
		"{var0, selectordinal, "+
			"one {You finished #st!} two {You finished #nd!} "+
			"few {You finished #rd!} other {You finished #th!}}")
	runOK(t, dir, "generate")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		You finished 1st!
		You finished 2nd!
		You finished 3rd!
		You finished 4th!
		You finished 11th!
		You finished 12th!
		You finished 13th!
		You finished 21st!
		You finished 22nd!
		You finished 23rd!
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunOrdinal makes sure an {ordinal} is written by the rules of
// the locale, and that a message can write it out for another gender or case.
func TestGenerateAndRunOrdinal(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			type Place uint8
			func main() {
				for _, l := range []string{"de", "en", "fr", "ja"} {
					r, _ := toki.Match(locale.MustParse(l))
					fmt.Print(r.String("Platz {ordinal}", 1), "|")
					fmt.Print(r.String("Platz {ordinal}", int64(-2)), "|")
					fmt.Print(r.String("Platz {ordinal}", Place(3)), "|")
					fmt.Print(r.String("Platz {ordinal}", 22), "|")
					fmt.Print(r.String("Platz {ordinal}", 1000), "|")
					fmt.Print(r.String("Platz {ordinal}", 2.5), "|")
					fmt.Println(r.String("Platz {ordinal}", float32(3.5)))
				}
			}
		`,
	})
	runOK(t, dir, "init", "-l=de")
	const message = "Platz {var0, ordinal}"
	catalog := filepath.Join(dir, "tokibundle", "catalog_de.arb")
	var id string
	for _, msg := range readCatalog(t, dir, "de").Messages {
		id = msg.ID
		require.Equal(t, message, msg.ICUMessage)
	}

	// Toki used to give the ordinals of every locale the English suffix.
	setOnlyMessage(t, catalog, "Platz {var0, selectordinal, other {#th}}")
	runOK(t, dir, "generate")
	require.Equal(t, message, readCatalog(t, dir, "de").Messages[id].ICUMessage)

	runOK(t, dir, "add", "en", "fr", "ja")
	_, _, r, exitCode := runApply(t, dir, applyInput(t,
		[3]string{"en", id, "{var0, ordinal} place"},
		[3]string{"fr", id, "{var0, selectordinal, one {#re} other {#e}} place"},
		[3]string{"ja", id, "{var0, ordinal}位"},
	))
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	runOK(t, dir, "lint", "-require-complete")

	requireGofmt(t, dir)
	run := func() string {
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "output: %q", string(out))
		return string(out)
	}
	const translated = "1st place|−2nd place|3rd place|22nd place|1,000th place|" +
		"2nd place|4th place\n" +
		"1re place|-2e place|3e place|22e place|1\u202f000e place|" +
		"2,5e place|3,5e place\n" +
		"第1位|第−2位|第3位|第22位|第1,000位|第2位|第4位\n"
	require.Equal(t, "Platz 1.|Platz −2.|Platz 3.|Platz 22.|Platz 1.000.|"+
		"Platz 2.|Platz 4.\n"+translated, run())

	// The message of the default locale can write the ordinal out too.
	const inflected = "Platz {var0, selectordinal, other {#te}}"
	_, _, r, _ = runApply(t, dir, applyInput(t, [3]string{"de", id, inflected}))
	require.NoError(t, r.Err)
	runOK(t, dir, "repair")
	runOK(t, dir, "generate")
	require.Equal(t, inflected, readCatalog(t, dir, "de").Messages[id].ICUMessage)
	require.Equal(t, "Platz 1te|Platz -2te|Platz 3te|Platz 22te|Platz 1.000te|"+
		"Platz 2,5te|Platz 3,5te\n"+translated, run())
}

// TestGenerateAndRunSelectOnName makes sure a translation can select on
// a {name} argument, which is a toki.String, and on its gender.
func TestGenerateAndRunSelectOnName(t *testing.T) {
	for _, tt := range []struct {
		name   string
		icu    string
		expect string
	}{
		{
			name: "gender",
			icu: "{var0_gender, select, male {Herr {var0} ist bereit} " +
				"female {Frau {var0} ist bereit} other {{var0} ist bereit}}",
			expect: "Herr Alex ist bereit\nFrau Alex ist bereit\nKim ist bereit",
		},
		{
			name:   "value",
			icu:    "{var0, select, Alex {Alex ist da} other {{var0} ist bereit}}",
			expect: "Alex ist da\nAlex ist da\nKim ist bereit",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			testmod.Init(t, dir, "tstmod")
			writeFiles(t, dir, map[string]string{
				"main.go": `
					package main
					import "fmt"
					import "github.com/romshark/toki"
					import _ "tstmod/tokibundle"
					import "github.com/romshark/cldr/locale"
					func main() {
						r, _ := toki.Match(locale.MustParse("de"))
						for _, s := range []toki.String{
							{Value: "Alex", Gender: toki.GenderMale},
							{Value: "Alex", Gender: toki.GenderFemale},
							{Value: "Kim", Gender: toki.GenderNeutral},
						} {
							fmt.Println(r.String("{name} is ready", s))
						}
					}
				`,
			})

			generate := func(args ...string) {
				t.Helper()
				runInDir(t, dir, func() {
					result, exitCode := cli.Run(
						append([]string{"toki", "generate"}, args...),
						osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
					require.NoError(t, result.Err)
					require.Zero(t, exitCode)
				})
			}
			runOK(t, dir, "init", "-l=en")
			runOK(t, dir, "add", "de")
			setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_de.arb"), tt.icu)
			generate()

			requireGofmt(t, dir)
			cmd := exec.Command("go", "run", ".")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "output: %q", string(out))
			require.Equal(t, tt.expect, strings.TrimSpace(string(out)))
		})
	}
}

// TestGenerateAndRunGenderInDefaultLocale makes sure the message of the default
// locale can select on the gender of a {name} too.
func TestGenerateAndRunGenderInDefaultLocale(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			func main() {
				r := toki.Default()
				for _, s := range []toki.String{
					{Value: "Иван", Gender: toki.GenderMale},
					{Value: "Анна", Gender: toki.GenderFemale},
					{Value: "Саша", Gender: toki.GenderNeutral},
				} {
					fmt.Println(r.String("{name} получил(а) письмо", s))
				}
			}
		`,
	})
	runOK(t, dir, "init", "-l=ru")
	var id string
	for _, msg := range readCatalog(t, dir, "ru").Messages {
		id = msg.ID
		require.Equal(t, "{var0_gender, select, other {{var0}}} получил(а) письмо",
			msg.ICUMessage)
	}

	stdout, _, r, _ := runApply(t, dir, applyInput(t,
		[3]string{"ru", id, "{var0_gender, select, male {{var0} получил} " +
			"other {{var0} получил(а)}} письмо"}))
	require.Equal(t, &cli.RejectedError{Rejected: 1}, r.Err)
	require.Contains(t, stdout, `argument var0_gender: missing option "female"`)

	const gendered = "{var0_gender, select, male {{var0} получил} " +
		"female {{var0} получила} other {{var0} получил(а)}} письмо"
	_, _, r, exitCode := runApply(t, dir, applyInput(t, [3]string{"ru", id, gendered}))
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	runOK(t, dir, "repair")
	runOK(t, dir, "generate")
	runOK(t, dir, "lint", "-require-complete")
	require.Equal(t, gendered, readCatalog(t, dir, "ru").Messages[id].ICUMessage)

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	require.Equal(t, "Иван получил письмо\nАнна получила письмо\n"+
		"Саша получил(а) письмо\n", string(out))
}

// TestGenerateAndRunApostrophes makes sure apostrophes in catalogs
// edited by translators are unescaped like ICU does.
func TestGenerateAndRunApostrophes(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("de"))
				fmt.Println(r.String("apostrophe"))
				fmt.Println(r.String("doubled apostrophe"))
				fmt.Println(r.String("quoted braces"))
				fmt.Println(r.String("number sign"))
				fmt.Println(r.String("plural {# files}", 2))
				fmt.Println(r.String("select {text}", "a"))
			}
		`,
	})

	generate := func() { runOK(t, dir, "generate") }
	runOK(t, dir, "init", "-l=en")

	// Native messages the TIK fully determines are locked.
	// Translate them in a German catalog derived from the native one.
	catalog := filepath.Join(dir, "tokibundle", "catalog_en.arb")
	contents, err := os.ReadFile(catalog)
	require.NoError(t, err)
	patched := strings.Replace(string(contents),
		`"@@locale": "en"`, `"@@locale": "de"`, 1)
	for _, r := range [...]struct{ old, new string }{
		{"apostrophe", "He's here"},
		{"doubled apostrophe", "It''s fine"},
		{"quoted braces", "'{'braces'}'"},
		{"number sign", "Use '#' here"},
		{
			"plural {var0, plural, other {# files}}",
			"{var0, plural, other {# files, '#'1, it's ok}}",
		},
		{"select {var0}", "{var0, select, a {He''s} other {They''re}}"},
	} {
		before := patched
		patched = strings.Replace(patched, `"`+r.old+`"`, `"`+r.new+`"`, 1)
		require.NotEqual(t, before, patched, "%q not found in %s", r.old, catalog)
	}
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "tokibundle", "catalog_de.arb"), []byte(patched), 0o644,
	))
	generate()

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		He's here
		It's fine
		{braces}
		Use '#' here
		2 files, #1, it's ok
		He's
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunEscapes makes sure the escaped braces of TIKs,
// and the # in their pluralizations, render as written.
func TestGenerateAndRunEscapes(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("Use \\{curly\\} braces"))
				fmt.Println(r.String("Close with \\}"))
				fmt.Println(r.String("\\{\\{double\\}\\}"))
				fmt.Println(r.String("'\\{quoted\\}'"))
				fmt.Println(r.String("{# issues tagged #bug}", 3))
				fmt.Println(r.String("{# \\{tags\\}}", 2))
			}
		`,
	})
	runOK(t, dir, "init", "-l=en")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		Use {curly} braces
		Close with }
		{{double}}
		'{quoted}'
		3 issues tagged #bug
		2 {tags}
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunPluralExactAndOffset makes sure plurals match =n options
// against the argument and pick the plural rule for the argument minus the offset.
func TestGenerateAndRunPluralExactAndOffset(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				for _, n := range []int{0, 1, 2, 3} {
					fmt.Println(r.String("{# people} liked this", n))
				}
				// Below the offset, an unsigned argument gives a negative number too.
				fmt.Println(r.String("{# more}", 0), r.String("{# more}", uint(0)))
			}
		`,
	})

	_ = initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)
	setMessages(t, dir, "en", map[string]string{
		"{var0, plural, other {# people}} liked this": "{var0, plural, offset:1 " +
			"=0 {Nobody liked this} =1 {You liked this} " +
			"one {You and # other liked this} other {You and # others liked this}}",
		"{var0, plural, other {# more}}": "{var0, plural, offset:1 other {# more}}",
	})
	runOK(t, dir, "generate")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		Nobody liked this
		You liked this
		You and 1 other liked this
		You and 2 others liked this
		-1 more -1 more
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunPluralFraction makes sure plurals pick their option
// by the digits of their number as it is written, as 1.5 is other in English.
func TestGenerateAndRunPluralFraction(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("{# files}", 1))
				fmt.Println(r.String("{# files}", -1))
				fmt.Println(r.String("{# files}", 1.0))
				fmt.Println(r.String("{# files}", 1.5))
				fmt.Println(r.String("{# files}", float32(1.5)))
				fmt.Println(r.String("{# files}", uint64(1<<63)))
			}
		`,
	})

	_ = initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)
	setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_en.arb"),
		"{var0, plural, one {# file} other {# files}}")
	runOK(t, dir, "generate")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		1 file
		-1 file
		1 file
		1.5 files
		1.5 files
		9,223,372,036,854,775,808 files
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunNestedInPlural makes sure the text that follows a select
// nested in a plural option renders once, with # as the number.
func TestGenerateAndRunNestedInPlural(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				ada := toki.String{Value: "Ada", Gender: toki.GenderFemale}
				for _, n := range []int{1, 2} {
					fmt.Println(r.String("{# files} of {name}", n, ada))
				}
			}
		`,
	})

	_ = initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)
	setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_en.arb"),
		"{var0, plural, "+
			"one {{var1_gender, select, male {his} female {her} other {their}} "+
			"file} other {{var1_gender, select, male {his} female {her} "+
			"other {their}} # files, '#'1}}")
	runOK(t, dir, "generate")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	require.Equal(t, "her file\nher 2 files, #1", strings.TrimSpace(string(out)))
}

// TestGenerateAndRunNumberLocale makes sure numbers are written in the
// format of the locale of the catalog, which picks the plural option.
func TestGenerateAndRunNumberLocale(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				for _, l := range []string{"en", "de"} {
					r, _ := toki.Match(locale.MustParse(l))
					fmt.Println(r.String("{number} for {# files}", 1234.5, 1234))
					fmt.Println(r.String("{number} for {# files}", 0.5, 1))
				}
			}
		`,
	})

	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")
	setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_en.arb"),
		"{var0, number} for {var1, plural, one {# file} other {# files}}")
	setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_de.arb"),
		"{var0, number} für {var1, plural, one {# Datei} other {# Dateien}}")
	runOK(t, dir, "generate")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	expect := stripLeadingSpaces(strings.TrimSpace(`
		1,234.5 for 1,234 files
		0.5 for 1 file
		1.234,5 für 1.234 Dateien
		0,5 für 1 Datei
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestGenerateAndRunParentLocale makes sure a blank message takes the message
// of the nearest parent locale, written by the rules of its own locale.
func TestGenerateAndRunParentLocale(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				for _, l := range []string{"de", "de-CH", "pt", "pt-PT", "es-MX"} {
					r, _ := toki.Match(locale.MustParse(l))
					fmt.Println(r.String("{number} for {# files}", 1234.5, 0))
				}
			}
		`,
	})

	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de", "de-CH", "pt", "pt-PT", "es", "es-MX")
	bundle := filepath.Join(dir, "tokibundle")
	setOnlyMessage(t, filepath.Join(bundle, "catalog_de.arb"),
		"{var0, number} für {var1, plural, one {# Datei} other {# Dateien}}")
	setOnlyMessage(t, filepath.Join(bundle, "catalog_pt.arb"),
		"{var0, number} para {var1, plural, one {# arquivo} other {# arquivos}}")
	setOnlyMessage(t, filepath.Join(bundle, "catalog_es.arb"),
		"{var0, number} para {var1, plural, one {# archivo} other {# archivos}}")
	runOK(t, dir, "generate")

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	// pt-PT takes the plural option other for 0, which pt writes as one.
	// es-MX inherits from es through es-419, which has no catalog.
	expect := stripLeadingSpaces(strings.TrimSpace(`
		1.234,5 für 0 Dateien
		1'234.5 für 0 Dateien
		1.234,5 para 0 arquivo
		1234,5 para 0 arquivos
		1,234.5 para 0 archivos
	`))
	actual := stripLeadingSpaces(strings.TrimSpace(string(out)))
	require.Equal(t, expect, actual)
}

// TestBuildBundle makes sure editor builds render the catalogs and delete
// the generated files of deleted ones, and that a failed build changes no files.
func TestBuildBundle(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("de"))
				fmt.Println(r.String("Hello {text}!", "Welt"))
			}
		`,
	})

	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de", "fr")
	setMessages(t, dir, "de", map[string]string{"Hello {var0}!": "Hallo {var0}!"})

	build := func() error {
		return cli.BuildBundle(osEnv(), dir, "tokibundle")
	}

	// The source code doesn't compile, as while it's being edited.
	writeFiles(t, dir, map[string]string{"edit.go": "package main\nfunc edit() {"})
	ss := snapshotFiles(t, dir)
	require.Error(t, build())
	ss.RequireUnchanged(t, dir)

	writeFiles(t, dir, map[string]string{"edit.go": `
		package main
		import "github.com/romshark/toki"
		func edit() string { return toki.Default().String("{text}", 42) }
	`})
	ss = snapshotFiles(t, dir)
	require.ErrorIs(t, build(), cli.ErrSourceErrors)
	ss.RequireUnchanged(t, dir)
	require.NoError(t, os.Remove(filepath.Join(dir, "edit.go")))

	require.NoError(t, os.Remove(filepath.Join(dir, "tokibundle", "catalog_fr.arb")))
	require.NoError(t, build())
	require.NoFileExists(t, filepath.Join(dir, "tokibundle", "catalog_fr_gen.go"))

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	require.Equal(t, "Hallo Welt!", strings.TrimSpace(string(out)))
}

// TestRegenerateBundleLog makes sure the log of the editor
// works as before after [cli.RegenerateBundle], which runs quietly.
func TestRegenerateBundleLog(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	runOK(t, dir, "init", "-l=en")

	t.Cleanup(log.Save())
	var b bytes.Buffer
	log.SetWriter(&b, nil, false)
	require.NoError(t, cli.RegenerateBundle(osEnv(), dir, "tokibundle"))
	log.Info("after regenerate")
	require.Contains(t, b.String(), "after regenerate")
}

// TestGenerateCrossCompile makes sure the generated bundle
// compiles for targets where int and uint are 32 bits wide.
func TestGenerateCrossCompile(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("integer: {integer}", int(1)))
				fmt.Println(r.String("integer: {integer}", uint(1)))
				fmt.Println(r.String("integer: {integer}", int64(1)))
				fmt.Println(r.String("integer: {integer}", uint64(1)))
				fmt.Println(r.String("searched {# files}", 2))
			}
		`,
	})

	generate := func() { runOK(t, dir, "generate") }
	runOK(t, dir, "init", "-l=en")

	// Give the plural an offset greater than the maximum uint on 32 bit targets.
	// Offsets come from the catalogs which are edited by translators.
	catalog := filepath.Join(dir, "tokibundle", "catalog_en.arb")
	contents, err := os.ReadFile(catalog)
	require.NoError(t, err)
	patched := strings.Replace(string(contents),
		"{var0, plural, other", "{var0, plural, offset:5000000000 other", 1)
	require.NotEqual(t, string(contents), patched, "plural not found in %s", catalog)
	require.NoError(t, os.WriteFile(catalog, []byte(patched), 0o644))
	generate()

	// Build for the host first to add the bundle imports to go.mod.
	requireCompiles(t, dir, "", "")

	for _, target := range []struct{ goos, goarch string }{
		{"linux", "386"},   // 32-bit int, little endian.
		{"linux", "mips"},  // 32-bit int, big endian.
		{"wasip1", "wasm"}, // 64-bit int, 32-bit pointers.
	} {
		t.Run(target.goos+"_"+target.goarch, func(t *testing.T) {
			requireCompiles(t, dir, target.goos, target.goarch)
		})
	}
}

// requireCompiles builds the main package in dir for the given target.
// Empty goos and goarch build for the host.
func requireCompiles(tb testing.TB, dir, goos, goarch string) {
	tb.Helper()

	requireGofmt(tb, dir)
	cmd := exec.Command("go", "build", "-o", os.DevNull, ".")
	cmd.Dir, cmd.Env = dir, osEnv()
	if goos != "" {
		cmd.Env = append(cmd.Env, "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
	}
	out, err := cmd.CombinedOutput()
	require.NoError(tb, err, "GOOS=%s GOARCH=%s; output: %s", goos, goarch, out)
}

// TestGenerate tests success for `toki generate` and `toki lint`.
func TestGenerate(t *testing.T) {
	tests := []struct {
		name        string
		setup       Setup
		args        []string
		expectFiles map[string]string // expected files (path -> contents)
	}{
		{
			name: "generate minimal bundle",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "fmt"
						func main() { fmt.Println("This text isn't localized yet") }
					`,
				},
			},
			expectFiles: map[string]string{
				"tokibundle/head.txt": ``,
				"tokibundle/catalog_en.arb": fmt.Sprintf(`{
					"@@locale": "en",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q
				}`,
					TimeNow.Format(time.RFC3339), cli.Version,
				),
				".tokidomain.yml": rootDomainFile,
			},
		},
		{
			name: "provide bundle package path parameter",
			setup: Setup{
				InitGoMod: true, InitBundle: true, BundlePkg: "pkg/i18n/toki",
			},
			args: []string{"-b=pkg/i18n/toki"},
			expectFiles: map[string]string{
				"pkg/i18n/toki/head.txt": ``,
				"pkg/i18n/toki/catalog_en.arb": fmt.Sprintf(`{
					"@@locale": "en",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
			},
		},
		{
			name: "add locales",
			setup: Setup{
				InitGoMod: true, InitBundle: true, BundlePkg: "pkg/i18n/toki",
				Add: []string{"de", "en-US", "de"}, // Intentional duplicate.
			},
			args: []string{"-b=pkg/i18n/toki"},
			// TODO: make sure the .go files exist too.
			expectFiles: map[string]string{
				"pkg/i18n/toki/head.txt": ``,
				"pkg/i18n/toki/catalog_en.arb": fmt.Sprintf(`{
					"@@locale": "en",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
				"pkg/i18n/toki/catalog_de.arb": fmt.Sprintf(`{
					"@@locale": "de",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
				"pkg/i18n/toki/catalog_en_us.arb": fmt.Sprintf(`{
					"@@locale": "en-US",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
			},
		},
		{
			name: "remove last TIK",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "fmt"
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						import "github.com/romshark/cldr/locale"
						func main() {
							r, _ := toki.Match(locale.MustParse("en"))
							fmt.Println(r.String("removed later"))
						}
					`,
				},
				FilesAfterInit: map[string]string{
					"main.go": `
						package main
						func main() {}
					`,
				},
			},
			expectFiles: map[string]string{
				"tokibundle/catalog_en.arb": fmt.Sprintf(`{
					"@@locale": "en",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
			},
		},
		{
			// Tests needn't import the bundle, unlike the programs that use TIKs.
			name: "TIKs only in the tests of package main",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
						package main
						func main() {}
					`,
					"main_test.go": `
						package main
						import "testing"
						import "github.com/romshark/toki"
						func TestText(t *testing.T) {
							_ = toki.Default().String("translated")
						}
					`,
				},
			},
			expectFiles: map[string]string{
				"tokibundle/catalog_en.arb": fmt.Sprintf(`{
					"@@locale": "en",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q,
					"msg9d21e6c2519b8be9": "translated",
					"@msg9d21e6c2519b8be9": {
						"type": "text"
					}
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
			},
		},
		{
			name: "bundle imported through a package that main imports",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
						package main
						import "tstmod/i18n"
						func main() { print(i18n.Reader().String("translated")) }
					`,
					"i18n/i18n.go": `
						package i18n
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						func Reader() toki.Reader { return toki.Default() }
					`,
				},
			},
			expectFiles: map[string]string{
				"tokibundle/catalog_en.arb": fmt.Sprintf(`{
					"@@locale": "en",
					"@@last_modified": %q,
					"@@x-generator": "github.com/romshark/toki",
					"@@x-generator-version": %q,
					"msg9d21e6c2519b8be9": "translated",
					"@msg9d21e6c2519b8be9": {
						"type": "text"
					}
				}`,
					TimeNow.Format(time.RFC3339), cli.Version),
			},
		},
		{
			name: "same TIK at multiple call sites",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "fmt"
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						import "github.com/romshark/cldr/locale"
						func main() {
							r, _ := toki.Match(locale.MustParse("en"))
							fmt.Println(r.String("duplicated"))
							fmt.Println(r.String("duplicated"))
						}
					`,
				},
			},
		},
		{
			// Without cgo, go list leaves out native.go.
			name: "same TIK in a cgo file and another file of its domain",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"ui/.tokidomain.yml": "name: ui",
					"ui/menu.go": `
						package ui
						import "github.com/romshark/toki"
						func MenuOpen(r toki.Reader) string { return r.String("Open") }
					`,
					"ui/native.go": `
						package ui
						import "C"
						import "github.com/romshark/toki"
						func NativeOpen(r toki.Reader) string { return r.String("Open") }
					`,
				},
			},
		},
		{
			name: "same TIK at multiple call sites with ignored spaces",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "fmt"
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						import "github.com/romshark/cldr/locale"
						func main() {
							r, _ := toki.Match(locale.MustParse("en"))
							fmt.Println(r.String(" duplicated "))
							fmt.Println(r.String("duplicated"))
						}
					`,
				},
			},
		},
		{
			name: "require completeness with empty messages of removed TIK",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						func main() { print(toki.Default().String("translated")) }
					`,
				},
				FilesAfterInit: map[string]string{
					"tokibundle/catalog_en.arb": `{
						"@@locale": "en",
						"msg9d21e6c2519b8be9": "translated",
						"msg0123456789abcdef": ""
					}`,
					"tokibundle/catalog_de.arb": `{
						"@@locale": "de",
						"msg9d21e6c2519b8be9": "übersetzt",
						"msg0123456789abcdef": ""
					}`,
				},
			},
			args: []string{"-require-complete"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp, resLint, resGenerate := tt.setup.generate(t, TimeNow, tt.args...)
			check := func(t *testing.T, res RunResult) {
				t.Helper()
				require.NoError(t, res.Err)
				require.Equal(t, 0, res.ExitCode)
				if res.Scan.SourceErrors.Len() > 0 {
					for err := range res.Scan.SourceErrors.SeqRead() {
						t.Errorf("unexpected source error: %v", err)
					}
				}
				require.Zero(t, res.Scan.SourceErrors.Len())
			}
			check(t, resLint)
			check(t, resGenerate)
			checkFiles(t, tmp, tt.expectFiles)
			// TODO: make sure the program is compilable.
		})
	}
}

// TestGenerateRequireCompleteAfterSync makes sure -require-complete judges the
// catalogs after synchronizing them with the source, not as they were loaded.
func TestGenerateRequireCompleteAfterSync(t *testing.T) {
	const mainHeader = `
		package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		import "github.com/romshark/cldr/locale"
		func main() {
			r, _ := toki.Match(locale.MustParse("en"))
	`
	generate := func(t *testing.T, dir string, args ...string) error {
		t.Helper()
		var err error
		runInDir(t, dir, func() {
			res, _ := cli.Run(
				append([]string{"toki", "generate"}, args...),
				osEnv(), english, nil, io.Discard, io.Discard, TimeNow,
			)
			err = res.Err
		})
		return err
	}

	t.Run("new blank translation", func(t *testing.T) {
		dir := t.TempDir()
		testmod.Init(t, dir, ModName)
		writeFiles(t, dir, map[string]string{
			"main.go": mainHeader + `fmt.Println(r.String("first")) }`,
		})
		runOK(t, dir, "init", "-l=en")
		runOK(t, dir, "add", "de")
		setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_de.arb"), "erste")
		require.NoError(t, generate(t, dir, "-require-complete"))

		writeFiles(t, dir, map[string]string{
			"main.go": mainHeader + `
				fmt.Println(r.String("first"))
				fmt.Println(r.String("second"))
			}`,
		})
		require.ErrorIs(t, generate(t, dir, "-require-complete"), cli.ErrBundleIncomplete)
	})

	t.Run("obsolete incomplete translation", func(t *testing.T) {
		dir := t.TempDir()
		testmod.Init(t, dir, ModName)
		writeFiles(t, dir, map[string]string{
			"main.go": mainHeader + `fmt.Println(r.String("{# apples}", 2)) }`,
		})
		runOK(t, dir, "init", "-l=en")
		runOK(t, dir, "add", "de")
		setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_en.arb"),
			"{var0, plural, one {# apple} other {# apples}}")
		// German requires the "one" option too.
		setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_de.arb"),
			"{var0, plural, other {# Äpfel}}")
		require.ErrorIs(t, generate(t, dir, "-require-complete"), cli.ErrBundleIncomplete)

		writeFiles(t, dir, map[string]string{
			"main.go": "package main\nfunc main() {}",
		})
		require.NoError(t, generate(t, dir, "-require-complete"))
	})
}

// TestLintNewTIK makes sure toki lint fails on a TIK that toki generate
// hasn't added to the bundle, which panics on it at runtime.
func TestLintNewTIK(t *testing.T) {
	const mainHeader = `
		package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		func main() {
			r := toki.Default()
	`
	run := func(t *testing.T, dir, command string) (cli.Result, int) {
		t.Helper()
		var r cli.Result
		var exitCode int
		runInDir(t, dir, func() {
			r, exitCode = cli.Run([]string{"toki", command},
				osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
		})
		return r, exitCode
	}

	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": mainHeader + `fmt.Println(r.String("first")) }`,
	})
	initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)
	r, exitCode := run(t, dir, "lint")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)

	writeFiles(t, dir, map[string]string{
		"main.go": mainHeader + `
			fmt.Println(r.String("first"))
			fmt.Println(r.String("second"))
		}`,
	})
	ss := snapshotFiles(t, dir)
	r, exitCode = run(t, dir, "lint")
	ss.RequireUnchanged(t, dir)
	require.ErrorIs(t, r.Err, cli.ErrBundleOutdated)
	require.Equal(t, 1, exitCode)

	r, exitCode = run(t, dir, "generate")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	r, exitCode = run(t, dir, "lint")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
}

// TestLintBlankDefaultMessage makes sure toki lint fails on a blank message of the
// default locale, on which the bundle would panic, until toki generate fills it.
func TestLintBlankDefaultMessage(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{"main.go": `
		package main
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		func main() { print(toki.Default().String("translated")) }
	`})
	runOK(t, dir, "init", "-l=en")
	setOnlyMessage(t, filepath.Join(dir, "tokibundle", "catalog_en.arb"), "")

	ss := snapshotFiles(t, dir)
	_, _, r, exitCode := runInput(t, dir, "", "lint")
	require.ErrorIs(t, r.Err, cli.ErrBundleOutdated)
	require.Equal(t, 1, exitCode)
	ss.RequireUnchanged(t, dir)

	runOK(t, dir, "generate", "-require-complete")
	for _, msg := range readCatalog(t, dir, "en").Messages {
		require.Equal(t, "translated", msg.ICUMessage)
	}
	runOK(t, dir, "lint", "-require-complete")
}

// TestStat makes sure toki generate and toki lint print nothing when they find no errors
// and change nothing, and the summary with -stat or when -require-complete fails.
func TestStat(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			func main() {
				r := toki.Default()
				fmt.Println(r.String("{# files}", 2), r.String("{# files}", 3))
			}
		`,
	})
	initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)
	for _, command := range []string{"generate", "lint"} {
		t.Run(command, func(t *testing.T) {
			run := func(t *testing.T, args ...string) (string, error) {
				t.Helper()
				var stderr bytes.Buffer
				var r cli.Result
				runInDir(t, dir, func() {
					r, _ = cli.Run(append([]string{"toki", command}, args...),
						append(osEnv(), "NO_COLOR=1"), english, nil,
						&stderr, io.Discard, TimeNow)
					r.Print(english, io.Discard)
				})
				return stderr.String(), r.Err
			}

			stderr, err := run(t)
			require.NoError(t, err)
			require.Empty(t, stderr)

			stderr, err = run(t, "-stat")
			require.NoError(t, err)
			require.Contains(t, stderr, "[INFO] finished\n")
			require.Contains(t, stderr, "tiks.total: 2\ntiks.unique: 1\n")
			require.Contains(t, stderr, "catalog_en.arb: [completeness=0.00%]\n")

			// English lacks the "one" option of the plural.
			stderr, err = run(t, "-require-complete")
			require.ErrorIs(t, err, cli.ErrBundleIncomplete)
			require.Contains(t, stderr, "catalog_en.arb: [completeness=0.00%]\n")
		})
	}
}

// TestGenerateWritesOnlyChanges makes sure toki generate writes only the files
// that change, including generated files changed by hand.
func TestGenerateWritesOnlyChanges(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("first"))
			}`,
	})
	generate := func(args ...string) {
		t.Helper()
		runInDir(t, dir, func() {
			res, _ := cli.Run(
				append([]string{"toki", "generate"}, args...),
				osEnv(), english, nil, io.Discard, io.Discard, TimeNow,
			)
			require.NoError(t, res.Err)
		})
	}
	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")

	bundle := filepath.Join(dir, "tokibundle")
	past := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	// generateChanged runs toki generate on files modified in the past
	// and returns the names of those it writes.
	generateChanged := func() (written []string) {
		t.Helper()
		entries, err := os.ReadDir(bundle)
		require.NoError(t, err)
		for _, e := range entries {
			require.NoError(t, os.Chtimes(filepath.Join(bundle, e.Name()), past, past))
		}
		generate()
		for _, e := range entries {
			info, err := os.Stat(filepath.Join(bundle, e.Name()))
			require.NoError(t, err)
			if !info.ModTime().Equal(past) {
				written = append(written, e.Name())
			}
		}
		return written
	}

	require.Empty(t, generateChanged())

	setOnlyMessage(t, filepath.Join(bundle, "catalog_de.arb"), "erste")
	require.Equal(t, []string{"catalog_de_gen.go"}, generateChanged())

	path := filepath.Join(bundle, "catalog_en_gen.go")
	generated, err := os.ReadFile(path)
	require.NoError(t, err)
	// The scan compiles stubs in place of the catalog files,
	// which keeps an edit that doesn't compile from failing it.
	edited := append(slices.Clip(generated), "var _ int = \"not an int\"\n"...)
	require.NoError(t, os.WriteFile(path, edited, 0o644))
	require.Equal(t, []string{"catalog_en_gen.go"}, generateChanged())
	restored, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, string(generated), string(restored))
}

// TestGenerateDescriptions makes sure the comments above the calls with a TIK
// become its description in every catalog, and that it follows their changes.
func TestGenerateDescriptions(t *testing.T) {
	const mainHeader = `
		package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		func main() {
			r := toki.Default()
	`
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	generate := func(args ...string) {
		t.Helper()
		runInDir(t, dir, func() {
			r, exitCode := cli.Run(append([]string{"toki", "generate"}, args...),
				osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
			require.NoError(t, r.Err)
			require.Zero(t, exitCode)
		})
	}
	// catalog returns the catalog of loc.
	catalog := func(loc string) *arb.File {
		t.Helper()
		f, err := os.Open(filepath.Join(dir, "tokibundle", "catalog_"+loc+".arb"))
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		c, err := arb.NewDecoder().Decode(f)
		require.NoError(t, err)
		return c
	}
	// descriptions maps the en messages to their descriptions in the catalog of loc.
	descriptions := func(loc string) map[string]string {
		t.Helper()
		en, c := catalog("en"), catalog(loc)
		d := make(map[string]string)
		for id, msg := range en.Messages {
			d[msg.ICUMessage] = c.Messages[id].Description
		}
		return d
	}

	writeFiles(t, dir, map[string]string{"main.go": mainHeader + `
			// Greeting on the start page.
			fmt.Println(r.String("Hello"))
			fmt.Println(r.String("Bye"))
		}`})
	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")
	want := map[string]string{"Hello": "Greeting on the start page.", "Bye": ""}
	require.Equal(t, want, descriptions("en"))
	require.Equal(t, want, descriptions("de"))

	de := catalog("de")
	for id, msg := range catalog("en").Messages {
		if msg.ICUMessage == "Hello" {
			m := de.Messages[id]
			m.ICUMessage = "Hallo"
			de.Messages[id] = m
		}
	}
	var buf bytes.Buffer
	require.NoError(t, arb.Encode(&buf, de, "\t"))
	require.NoError(t, os.WriteFile(
		filepath.Join(dir, "tokibundle", "catalog_de.arb"), buf.Bytes(), 0o644))

	writeFiles(t, dir, map[string]string{"main.go": mainHeader + `
			fmt.Println(r.String("Hello"))
			// Greeting in the header.
			fmt.Println(r.String("Hello"))
			// Farewell in the footer.
			fmt.Println(r.String("Bye"))
			// Farewell in the footer.
			fmt.Println(r.String("Bye"))
			// Farewell after sign-out.
			fmt.Println(r.String("Bye"))
		}`})
	generate()
	want = map[string]string{
		"Hello": "Greeting in the header.",
		"Bye":   "Farewell in the footer. Farewell after sign-out.",
	}
	require.Equal(t, want, descriptions("en"))
	require.Equal(t, want, descriptions("de"))
	for _, msg := range catalog("de").Messages {
		if msg.Description == want["Hello"] {
			require.Equal(t, "Hallo", msg.ICUMessage, "the translation stays")
		}
	}
}

// TestGeneratePlaceholders makes sure every catalog describes
// the placeholders of its messages.
func TestGeneratePlaceholders(t *testing.T) {
	const mainHeader = `
		package main
		import "fmt"
		import "github.com/romshark/toki"
		import _ "tstmod/tokibundle"
		func main() {
			r := toki.Default()
	`
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	generate := func(args ...string) {
		t.Helper()
		runInDir(t, dir, func() {
			r, exitCode := cli.Run(append([]string{"toki", "generate"}, args...),
				osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
			require.NoError(t, r.Err)
			require.Zero(t, exitCode)
		})
	}
	path := func(loc string) string {
		return filepath.Join(dir, "tokibundle", "catalog_"+loc+".arb")
	}
	catalog := func(loc string) *arb.File {
		t.Helper()
		f, err := os.Open(path(loc))
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		c, err := arb.NewDecoder().Decode(f)
		require.NoError(t, err)
		return c
	}
	// placeholders maps the en messages to their placeholders in the catalog of loc.
	placeholders := func(loc string) map[string]map[string]arb.Placeholder {
		t.Helper()
		en, c := catalog("en"), catalog(loc)
		p := make(map[string]map[string]arb.Placeholder)
		for id, msg := range en.Messages {
			p[msg.ICUMessage] = c.Messages[id].Placeholders
		}
		return p
	}

	writeFiles(t, dir, map[string]string{"main.go": mainHeader + `
			fmt.Println(r.String("{integer} files", 3))
		}`})
	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")

	// Drop the placeholders of de, which older versions of toki left out.
	de := catalog("de")
	for id, msg := range de.Messages {
		msg.Placeholders = nil
		de.Messages[id] = msg
	}
	var buf bytes.Buffer
	require.NoError(t, arb.Encode(&buf, de, "\t"))
	require.NoError(t, os.WriteFile(path("de"), buf.Bytes(), 0o644))

	writeFiles(t, dir, map[string]string{"main.go": mainHeader + `
			fmt.Println(r.String("{integer} files", 3))
			fmt.Println(r.String("{number} {text}", 2.5, "kg"))
		}`})
	generate()
	want := map[string]map[string]arb.Placeholder{
		"{var0, number, integer} files": {
			"var0": {Type: arb.PlaceholderInt, Description: "integer", Example: "42"},
		},
		"{var0, number} {var1}": {
			"var0": {Type: arb.PlaceholderNum, Description: "number", Example: "3.14"},
			"var1": {Type: arb.PlaceholderString, Description: "arbitrary string"},
		},
	}
	require.Equal(t, want, placeholders("en"))
	require.Equal(t, want, placeholders("de"))
}

// TestGenerateSubdir makes sure toki generate in a subdirectory
// of a module generates the module, as in a //go:generate directive.
func TestGenerateSubdir(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("hello"))
			}
		`,
		"sub/sub.go": "package sub",
	})
	sub := filepath.Join(dir, "sub")

	var result cli.Result
	runInDir(t, sub, func() {
		var exitCode int
		result, exitCode = cli.Run([]string{"toki", "init", "-l=en"},
			osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
		require.NoError(t, result.Err)
		require.Zero(t, exitCode)
	})
	require.Equal(t, 1, result.Scan.Texts.Len())
	require.FileExists(t, filepath.Join(dir, ".tokidomain.yml"))
	require.NoDirExists(t, filepath.Join(sub, "tokibundle"))

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	require.Equal(t, "hello", strings.TrimSpace(string(out)))
}

// TestGenerateJSONPackageError makes sure that with -json, an error that stops
// the source scan goes to stderr and leaves stdout empty.
func TestGenerateJSONPackageError(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	runOK(t, dir, "init", "-l=en")
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			func main() {
		`,
	})

	var result cli.Result
	var stderr bytes.Buffer
	runInDir(t, dir, func() {
		var exitCode int
		result, exitCode = cli.Run(
			[]string{"toki", "generate", "-json"},
			osEnv(), english, nil, &stderr, io.Discard, TimeNow,
		)
		require.NotZero(t, exitCode)
	})
	require.ErrorIs(t, result.Err, cli.ErrAnalyzingSource)
	require.Nil(t, result.Scan)

	// JSON stays English, whatever the language of the terminal.
	var stdout bytes.Buffer
	result.Print(uilang.Reader(locale.MustParse("de")), &stdout)
	require.Empty(t, stdout.String())
	lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	last := []byte(lines[len(lines)-1])
	var entry struct{ Msg string }
	require.NoError(t, json.Unmarshal(last, &entry), stderr.String())
	require.Equal(t, result.Err.Error(), entry.Msg)
}

// TestGenerateSourceErrorPosition makes sure source errors give their file
// relative to the module, in the log and in JSON.
func TestGenerateSourceErrorPosition(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	runOK(t, dir, "init", "-l=en")
	writeFiles(t, dir, map[string]string{
		"cmd/app/main.go": `
			package main
			import "github.com/romshark/toki"
			func main() { print(toki.Default().String("{text}", 42)) }
		`,
	})
	run := func(t *testing.T, args ...string) (stdout, stderr string) {
		t.Helper()
		var out, errOut bytes.Buffer
		runInDir(t, dir, func() {
			result, exitCode := cli.Run(append([]string{"toki", "generate"}, args...),
				append(osEnv(), "NO_COLOR=1"), english, nil, &errOut, &out, TimeNow)
			require.ErrorIs(t, result.Err, cli.ErrSourceErrors)
			require.Equal(t, 1, exitCode)
			result.Print(english, &out)
		})
		return out.String(), errOut.String()
	}

	_, stderr := run(t)
	require.Contains(t, stderr, `pos: "cmd/app/main.go:`)

	stdout, _ := run(t, "-json")
	var out cli.ResultJSON
	require.NoError(t, json.Unmarshal([]byte(stdout), &out), stdout)
	require.NotEmpty(t, out.SourceErrors)
	for _, e := range out.SourceErrors {
		require.Equal(t, "cmd/app/main.go", e.File)
		require.NotZero(t, e.Column)
	}
}

// TestInitAISkills makes sure `toki init` writes the skills for AI coding agents
// into the module unless run with -ai-skills=false, also when the bundle exists,
// and no other command writes them.
func TestInitAISkills(t *testing.T) {
	skills := []string{
		".claude/skills/toki/SKILL.md",
		".claude/skills/toki-translate/SKILL.md",
		".agents/skills/toki/SKILL.md",
		".agents/skills/toki-translate/SKILL.md",
	}
	// run runs the commands in a subdirectory of the module.
	run := func(t *testing.T, commands ...[]string) (dir string) {
		t.Helper()
		dir = t.TempDir()
		testmod.Init(t, dir, ModName)
		sub := filepath.Join(dir, "sub")
		require.NoError(t, os.Mkdir(sub, 0o755))
		runInDir(t, sub, func() {
			for _, c := range commands {
				result, exitCode := cli.Run(append([]string{"toki"}, c...),
					osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
				require.NoError(t, result.Err)
				require.Zero(t, exitCode)
			}
		})
		require.NoDirExists(t, filepath.Join(sub, ".claude"))
		require.NoDirExists(t, filepath.Join(sub, ".agents"))
		return dir
	}

	t.Run("init", func(t *testing.T) {
		dir := run(t, []string{"init", "-l=en", "-b=internal/i18n"})
		for _, f := range skills {
			content, err := os.ReadFile(filepath.Join(dir, f))
			require.NoError(t, err)
			require.Contains(t, string(content), "toki generate -b internal/i18n #")
			require.Contains(t, string(content), "`catalog_en.arb`")
		}
		content, err := os.ReadFile(filepath.Join(dir, skills[0]))
		require.NoError(t, err)
		require.Contains(t, string(content), "`tstmod/internal/i18n`")
	})

	t.Run("opt out", func(t *testing.T) {
		dir := run(t,
			[]string{"init", "-l=en", "-ai-skills=false"},
			[]string{"add", "de"},
			[]string{"generate"},
			[]string{"lint"},
		)
		require.NoDirExists(t, filepath.Join(dir, ".claude"))
		require.NoDirExists(t, filepath.Join(dir, ".agents"))
	})

	t.Run("existing bundle", func(t *testing.T) {
		dir := run(t, []string{"init", "-l=en", "-ai-skills=false"}, []string{"init"})
		for _, f := range skills {
			require.FileExists(t, filepath.Join(dir, f))
		}
	})
}

// TestGenerateSameTextDifferentDomains verifies that TIKs in different domains
// (including parent vs. sub-domain) can share a text when their contexts differ.
func TestGenerateSameTextDifferentDomains(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, "tstmod")
	writeFiles(t, dir, map[string]string{
		".tokidomain.yml": "name: root\ndescription: \"\"",
		"main.go": `
			package main
			import "fmt"
			import "tstmod/sub"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(r.String("hello world"), sub.Hello())
			}
		`,
		"sub/.tokidomain.yml": "name: sub\ndescription: \"\"",
		"sub/sub.go": `
			package sub
			import "github.com/romshark/toki"
			import "github.com/romshark/cldr/locale"
			func Hello() string {
				r, _ := toki.Match(locale.MustParse("en"))
				return r.String("[sub] hello world")
			}
		`,
	})

	runOK(t, dir, "init", "-l=en")

	requireRunOutput(t, dir, ".", "hello world hello world")
}

// TestGenerateSimilarlyNamedPackage verifies that a package whose path ends
// in the bundle package name is scanned and isn't mistaken for the bundle.
func TestGenerateSimilarlyNamedPackage(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	_ = initBundle(t, dir, locale.MustParse("en"), "tokibundle", io.Discard, io.Discard)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "tstmod/internal/mytokibundle"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			import "github.com/romshark/cldr/locale"
			func main() {
				r, _ := toki.Match(locale.MustParse("en"))
				fmt.Println(mytokibundle.Greet(r))
			}
		`,
		"internal/mytokibundle/mytokibundle.go": `
			package mytokibundle
			import "github.com/romshark/toki"
			func Greet(r toki.Reader) string { return r.String("hello") }
		`,
	})

	runInDir(t, dir, func() {
		args := []string{"toki", "generate"}
		result, exitCode := cli.Run(args, osEnv(), english, nil,
			io.Discard, io.Discard, TimeNow)
		require.NoError(t, result.Err)
		require.Zero(t, exitCode)
	})

	requireRunOutput(t, dir, ".", "hello")
}

// TestGenerateImportsBundle verifies that creating the bundle adds its import
// to the file that declares func main in each main package without it.
func TestGenerateImportsBundle(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	unchanged := map[string]string{
		"cmd/app/flags.go": "package main\n\nvar verbose bool\n",
		"cmd/done/main.go": "package main\n\nimport _ \"tstmod/tokibundle\"\n\n" +
			"func main() {}\n",
		"lib/lib.go": "package lib\n\nfunc F() {}\n",
	}
	writeFiles(t, dir, unchanged)
	writeFiles(t, dir, map[string]string{
		"main.go": "package main\n\nimport \"fmt\"\n\n" +
			"func main() { fmt.Println(\"hi\") }\n",
		"cmd/app/main.go": "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\n" +
			"func main() { fmt.Fprintln(os.Stdout, verbose) }\n",
	})

	runOK(t, dir, "init", "-l=en")

	checkFiles(t, dir, map[string]string{
		"main.go": "package main\n\nimport \"fmt\"\n\n" +
			"import _ \"tstmod/tokibundle\"\n\n" +
			"func main() { fmt.Println(\"hi\") }\n",
		"cmd/app/main.go": "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\n" +
			"\t_ \"tstmod/tokibundle\"\n)\n\n" +
			"func main() { fmt.Fprintln(os.Stdout, verbose) }\n",
	})
	for path, content := range unchanged {
		c, err := os.ReadFile(filepath.Join(dir, path))
		require.NoError(t, err)
		require.Equal(t, strings.TrimSpace(content), string(c), path)
	}
	requireRunOutput(t, dir, ".", "hi")
}

// requireRunOutput runs the main package pkg in dir and requires it to print expect.
func requireRunOutput(tb testing.TB, dir, pkg, expect string) {
	tb.Helper()

	requireGofmt(tb, dir)
	cmd := exec.Command("go", "run", pkg)
	cmd.Dir, cmd.Env = dir, osEnv()
	out, err := cmd.CombinedOutput()
	require.NoError(tb, err, "go run %s; output: %s", pkg, out)
	require.Equal(tb, expect, strings.TrimSpace(string(out)))
}

// requireGofmt requires the Go files generated in dir to be gofmt-formatted.
// toki generate writes them without running gofmt.
func requireGofmt(tb testing.TB, dir string) {
	tb.Helper()

	var checked int
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, "_gen.go") {
			return err
		}
		src, err := os.ReadFile(path)
		require.NoError(tb, err)
		formatted, err := format.Source(src)
		require.NoError(tb, err, path)
		require.Equal(tb, string(formatted), string(src), path)
		checked++
		return nil
	})
	require.NoError(tb, err)
	require.NotZero(tb, checked, "no generated Go files in %s", dir)
}

type SourceError struct {
	ExpectPosition string
	ExpectErr      require.ErrorAssertionFunc
}

// TestGenerateErr tests errors for `toki generate` and `toki lint`.
func TestGenerateErr(t *testing.T) {
	tests := []struct {
		name           string
		setup          Setup
		args           []string
		expectExitCode int
		expectErr      require.ErrorAssertionFunc
		validate       func(t *testing.T, tmp string)
	}{
		{
			name: "lint empty arb file",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"tokibundle/catalog_en.arb": "{}",
				},
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, arb.ErrMissingRequiredLocale)
				require.Equal(t, "analyzing sources: searching .arb files: "+
					"parsing .arb file: missing required @@locale", err.Error())
			},
		},
		{
			name: "bundle_gen.go file is broken",
			setup: Setup{
				InitGoMod: true,
				FilesAfterInit: map[string]string{
					"main.go":                            "this file is broken",
					"tokibundle/" + cli.MainBundleFileGo: "this file is broken",
				},
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrAnalyzingSource)
				require.ErrorContains(t, err, "analyzing sources: errors in package")
				require.ErrorContains(t, err, "expected 'package'")
			},
		},
		{
			name: "main.go file broken",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					// A closing " is missing before `, "something"`.
					"main.go": `
						package main
						import (
							"fmt"
							"github.com/romshark/toki"
						)
						func main() {
							reader := toki.Default()
							fmt.Println(reader.String("with {text}, "something"))
						}
					`,
				},
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrAnalyzingSource)
				require.ErrorContains(t, err,
					`analyzing sources: errors in package "main"`)
			},
		},
		{
			name: "type error reported once",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
						package main
						var x int = "text"
						func main() { print(x) }
					`,
				},
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrAnalyzingSource)
				require.ErrorContains(tt, err,
					`analyzing sources: errors in package "main"`)
				require.Equal(tt, 1, strings.Count(err.Error(), "cannot use"))
			},
		},
		{
			name: "no bundle",
			setup: Setup{
				InitGoMod: true,
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrNoBundle)
				require.Equal(t, "bundle not found: run `toki init -l <locale>`",
					err.Error())
			},
		},
		{
			name: "catalog has wrong locale metafield",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
						package main
						import "fmt"
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						import "github.com/romshark/cldr/locale"
						func main() {
							r, _ := toki.Match(locale.MustParse("en"))
							fmt.Println(r.String("localized string"))
						}
					`,
					// The @@locale field must be "de", not "en".
					"tokibundle/catalog_de.arb": fmt.Sprintf(`
						{
							"@@locale": "en",
							"@@last_modified": "2025-06-06T01:29:56+02:00",
							"@@x-generator": "github.com/romshark/toki",
							"@@x-generator-version": %q,
							"msg9d21e6c2519b8be9": "übersetzt",
							"@msg9d21e6c2519b8be9": {
								"type": "text"
							}
						}
					`, cli.Version),
				},
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrAnalyzingSource)
				require.Equal(t, "analyzing sources: searching .arb files: "+
					"locale in ARB file (en) differs from file name (de): "+
					"catalog_de.arb", err.Error())
			},
		},
		{
			// Toki writes the catalog to catalog_pt_br.arb, which would leave two.
			name: "catalog file name not canonical",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
						package main
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						func main() { print(toki.Default().String("translated")) }
					`,
					"tokibundle/catalog_pt-BR.arb": `{"@@locale": "pt-BR"}`,
				},
			},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrAnalyzingSource)
				require.Equal(t, "analyzing sources: searching .arb files: "+
					"catalog of pt-BR must be named catalog_pt_br.arb: "+
					"catalog_pt-BR.arb", err.Error())
			},
		},
		{
			name: "require completeness",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						func main() {
							r := toki.Default()
							print(r.String("There are {# errors}", 0))
						}
					`,
				},
			},
			args:           []string{"-require-complete"},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrBundleIncomplete)
				require.Equal(t, "bundle contains incomplete catalogs", err.Error())
			},
		},
		{
			name: "require completeness with empty translation",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						func main() { print(toki.Default().String("translated")) }
					`,
				},
				FilesAfterInit: map[string]string{
					"tokibundle/catalog_de.arb": `{
						"@@locale": "de",
						"msg9d21e6c2519b8be9": ""
					}`,
				},
			},
			args:           []string{"-require-complete"},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrBundleIncomplete)
			},
		},
		{
			name: "require completeness with message missing in catalog",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				Files: map[string]string{
					"main.go": `
						package main
						import "github.com/romshark/toki"
						import _ "tstmod/tokibundle"
						func main() { print(toki.Default().String("translated")) }
					`,
				},
				FilesAfterInit: map[string]string{
					"tokibundle/catalog_de.arb": `{"@@locale": "de"}`,
				},
			},
			args:           []string{"-require-complete"},
			expectExitCode: 1,
			expectErr: func(tt require.TestingT, err error, i ...any) {
				require.ErrorIs(tt, err, cli.ErrBundleIncomplete)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NotEqual(t, 0, tt.expectExitCode,
				"expected exit code must not be 0 OK")

			tmp, resLint, resGenerate := tt.setup.generate(t, TimeNow, tt.args...)
			check := func(t *testing.T, res RunResult) {
				t.Helper()
				tt.expectErr(t, res.Err)
				require.Equal(t, tt.expectExitCode, res.ExitCode)
			}
			check(t, resLint)
			check(t, resGenerate)
			if tt.validate != nil {
				tt.validate(t, tmp)
			}
		})
	}
}

// TestGenerateErrSource tests source errors for
// `toki generate` and `toki lint`.
func TestGenerateErrSource(t *testing.T) {
	errHasMsg := func(expectMsg string) require.ErrorAssertionFunc {
		return func(tt require.TestingT, err error, i ...any) {
			require.EqualError(t, err, expectMsg)
		}
	}

	tests := []struct {
		name          string
		setup         Setup
		args          []string
		expectSrcErrs []SourceError
	}{
		{
			name: "ERR lint argument unexpected",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
					package main
					import "fmt"
					import "time"
					import "github.com/romshark/toki"
					import _ "tstmod/tokibundle"
					import "github.com/romshark/cldr/locale"
					func main() {
						r, _ := toki.Match(locale.MustParse("en"))
						fmt.Println(r.String("Expect {text}", int(42)))
						fmt.Println(r.String("Expect {integer}", "a string"))
						fmt.Println(r.String("Expect {integer}", 2.5))
						fmt.Println(r.String("Expect {number}", int(42)))
						fmt.Println(r.String("Expect {time-short}", "2025-06-08"))
						fmt.Println(r.String("Broken TIK: {time-verylong}", time.Now()))
					}
					`,
				},
			},
			expectSrcErrs: []SourceError{
				{
					"main.go:9:28",
					errHasMsg("TIK: arg 0 must be a string but received: int"),
				},
				{
					"main.go:10:28",
					errHasMsg("TIK: arg 0 must be an integer but received: string"),
				},
				{
					"main.go:11:28",
					errHasMsg("TIK: arg 0 must be an integer but received: float64"),
				},
				{
					"main.go:12:28",
					errHasMsg("TIK: arg 0 must be a float but received: int"),
				},
				{
					"main.go:13:28",
					errHasMsg("TIK: arg 0 must be time.Time but received: string"),
				},
				{"main.go:14:28", func(tt require.TestingT, err error, i ...any) {
					require.ErrorAs(t, err, &tik.ParseError{})
					require.Equal(t, "TIK: at index 12: unknown placeholder", err.Error())
				}},
			},
		},
		{
			name: "ERR lint extra argument unexpected",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
					package main
					import "fmt"
					import "github.com/romshark/toki"
					import _ "tstmod/tokibundle"
					func main() {
						fmt.Println(toki.Default().String(
							"There are no placeholders here",
							int(42),
						))
					}
					`,
				},
			},
			expectSrcErrs: []SourceError{
				{
					"main.go:7:8",
					errHasMsg("TIK: arg int(42) doesn't match any TIK placeholder"),
				},
			},
		},
		{
			name: "ERR same TIK in different domains",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
					package main
					import "github.com/romshark/toki"
					import _ "tstmod/tokibundle"
					func main() { print(toki.Default().String("hello world")) }
					`,
					"sub/.tokidomain.yml": "name: sub",
					"sub/sub.go": `
					package sub
					import "github.com/romshark/toki"
					func Hello() string { return toki.Default().String("hello world") }
					`,
				},
			},
			expectSrcErrs: []SourceError{
				{"sub.go:3:35", func(tt require.TestingT, err error, i ...any) {
					require.ErrorIs(tt, err, codeparse.ErrTIKInMultipleDomains)
					require.ErrorContains(tt, err, `"hello world" (also at `)
					require.ErrorContains(tt, err, "main.go:4:26)")
				}},
			},
		},
		{
			// A key may reorder or skip arguments.
			name: "ERR keyed composite literal",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
					package main
					import "github.com/romshark/toki"
					import _ "tstmod/tokibundle"
					func main() {
						print(toki.Default().String("{# items}", []any{0: 3}...))
					}
					`,
				},
			},
			expectSrcErrs: []SourceError{
				{"main.go:5:35", func(tt require.TestingT, err error, i ...any) {
					require.ErrorIs(tt, err, codeparse.ErrCantUnpackCompositeLiteral)
				}},
			},
		},
		{
			name: "ERR main package uses TIKs without importing the bundle",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"main.go": `
					package main
					import "github.com/romshark/toki"
					func main() { print(toki.Default().String("hello")) }
					`,
				},
			},
			expectSrcErrs: []SourceError{
				{"main.go:1:1", func(tt require.TestingT, err error, i ...any) {
					require.ErrorIs(tt, err, codeparse.ErrBundleNotImported)
					require.EqualError(tt, err, "package main uses TIKs but doesn't "+
						`import the bundle package: add import _ "tstmod/tokibundle"`)
				}},
			},
		},
		{
			name: "ERR main package imports TIKs without importing the bundle",
			setup: Setup{
				InitGoMod: true, InitBundle: true,
				FilesAfterInit: map[string]string{
					"cmd/app/flags.go": `
					package main
					var verbose bool
					`,
					"cmd/app/main.go": `
					package main
					import "tstmod/greet"
					func main() { print(greet.Hello()) }
					`,
					"greet/greet.go": `
					package greet
					import "github.com/romshark/toki"
					func Hello() string { return toki.Default().String("hello") }
					`,
				},
			},
			expectSrcErrs: []SourceError{
				{"main.go:1:1", func(tt require.TestingT, err error, i ...any) {
					require.ErrorIs(tt, err, codeparse.ErrBundleNotImported)
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, resLint, resGenerate := tt.setup.generate(t, TimeNow, tt.args...)
			check := func(t *testing.T, res RunResult) {
				t.Helper()
				require.ErrorIs(t, res.Err, cli.ErrSourceErrors)
				require.Equal(t, 1, res.ExitCode)
				index := 0
				for err := range res.Scan.SourceErrors.SeqRead() {
					if index >= len(tt.expectSrcErrs) {
						t.Errorf("expect source error at index %d", index)
						continue
					}
					expectPosStr := tt.expectSrcErrs[index].ExpectPosition
					pos := err.Position
					base := filepath.Base(pos.String())
					require.Equal(t, expectPosStr, base)
					tt.expectSrcErrs[index].ExpectErr(t, err.Err)
					index++
				}
			}
			check(t, resLint)
			check(t, resGenerate)
		})
	}
}

// BenchmarkOKGenerate benchmarks running `toki generate` after Go module
// and Toki bundle initialization.
func BenchmarkOKGenerate(b *testing.B) {
	s := Setup{InitGoMod: true, InitBundle: true}
	tmp, _, res := s.generate(b, TimeNow)
	require.Zero(b, res.ExitCode)
	require.NoError(b, res.Err)

	require.NoError(b, os.Chdir(tmp))

	args := []string{"toki", "generate", "-q"}
	for b.Loop() {
		res, exitCode := cli.Run(args, osEnv(), english, nil,
			os.Stderr, os.Stdout, TimeNow)
		if res.Err != nil {
			b.Fatalf("unexpected error: %v", res.Err)
		}
		if exitCode != 0 {
			b.Fatalf("unexpected exit code: %v", exitCode)
		}
	}
}

var TimeNow = time.Date(2025, 1, 1, 1, 1, 1, 0, time.UTC)

const ModName = "tstmod"

// rootDomainFile is the .tokidomain.yml that toki generate writes
// in the root of module [ModName].
const rootDomainFile = `# The TIK domain for this directory tree.
# The description provides context for translators working on this domain.
# Also see: https://github.com/romshark/tik/blob/main/SPECIFICATION.md#domains

# This defines the name of the domain.
name: ` + ModName + `

# The description provides translators with additional context and instructions on
# how to translate within a directory tree, such as the expected tone, style,
# target audience, or terminology conventions.
description: ""
`

func runInDir(tb testing.TB, dir string, fn func()) {
	tb.Helper()
	wd, err := os.Getwd()
	require.NoError(tb, err)
	defer func() { _ = os.Chdir(wd) }()
	require.NoError(tb, os.Chdir(dir))
	fn()
}

func initBundle(
	tb testing.TB, dir string, locale locale.Tag, bundlePkg string,
	stderr, stdout io.Writer,
) (result cli.Result) {
	tb.Helper()

	runInDir(tb, dir, func() {
		var exitCode int
		result, exitCode = cli.Run([]string{
			"toki", "init", "-l", locale.String(), "-b", bundlePkg,
		}, osEnv(), english, nil, stderr, stdout, TimeNow)
		require.Zero(tb, exitCode)
	})
	return result
}

// runOK runs toki with args in dir and requires it to succeed.
func runOK(tb testing.TB, dir string, args ...string) {
	tb.Helper()
	runInDir(tb, dir, func() {
		r, exitCode := cli.Run(append([]string{"toki"}, args...),
			osEnv(), english, nil, io.Discard, io.Discard, TimeNow)
		require.NoError(tb, r.Err)
		require.Zero(tb, exitCode)
	})
}

func writeFiles(tb testing.TB, dir string, files map[string]string) {
	tb.Helper()

	for name, content := range files {
		path := filepath.Join(dir, name)
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		require.NoError(tb, err)
		contents := []byte(strings.TrimSpace(content))
		err = os.WriteFile(path, contents, 0o644)
		require.NoError(tb, err)
	}
}

// setOnlyMessage sets the ICU message of the only message in the catalog file at path.
func setOnlyMessage(tb testing.TB, path, icuMessage string) {
	tb.Helper()
	f, err := os.Open(path)
	require.NoError(tb, err)
	catalog, err := arb.NewDecoder().Decode(f)
	require.NoError(tb, f.Close())
	require.NoError(tb, err)
	require.Len(tb, catalog.Messages, 1)
	for id, msg := range catalog.Messages {
		msg.ICUMessage = icuMessage
		catalog.Messages[id] = msg
	}
	var buf bytes.Buffer
	require.NoError(tb, arb.Encode(&buf, catalog, "\t"))
	require.NoError(tb, os.WriteFile(path, buf.Bytes(), 0o644))
}

type Setup struct {
	Stderr, Stdout io.Writer
	InitGoMod      bool
	InitBundle     bool     // Whether to run toki init -l en after writing Files.
	BundlePkg      string   // The bundle package of InitBundle, by default tokibundle.
	Add            []string // The locales of the catalogs that toki add adds.
	Files          map[string]string
	FilesAfterInit map[string]string
}

type RunResult struct {
	cli.Result
	ExitCode int
}

func (s Setup) generate(
	tb testing.TB, now time.Time, args ...string,
) (dir string, lintResult, generateResult RunResult) {
	tb.Helper()
	dir = tb.TempDir()
	tb.Logf("dir: %s", dir)

	stderr := io.Writer(os.Stderr)
	stdout := io.Writer(os.Stdout)
	if s.Stderr != nil {
		stderr = s.Stderr
	}
	if s.Stdout != nil {
		stdout = s.Stdout
	}

	if s.InitGoMod {
		testmod.Init(tb, dir, ModName)
	}
	writeFiles(tb, dir, s.Files)
	if s.InitBundle {
		bundlePkg := cmp.Or(s.BundlePkg, "tokibundle")
		_ = initBundle(tb, dir, locale.MustParse("en"), bundlePkg, stderr, stdout)
		if len(s.Add) > 0 {
			runOK(tb, dir, append([]string{"add", "-b", bundlePkg}, s.Add...)...)
		}
	}
	writeFiles(tb, dir, s.FilesAfterInit)

	runInDir(tb, dir, func() {
		a := append([]string{"toki", "generate"}, args...)
		generateResult.Result, generateResult.ExitCode = cli.Run(
			a, osEnv(), english, nil, stderr, stdout, now,
		)

		ss := snapshotFiles(tb, dir)
		a = append([]string{"toki", "lint"}, args...)
		lintResult.Result, lintResult.ExitCode = cli.Run(
			a, osEnv(), english, nil, stderr, stdout, now,
		)
		ss.RequireUnchanged(tb, dir)
	})
	return dir, lintResult, generateResult
}

func checkFiles(tb testing.TB, dir string, files map[string]string) {
	tb.Helper()
	for path, content := range files {
		full := filepath.Join(dir, path)
		require.FileExists(tb, full)
		c, err := os.ReadFile(full)
		require.NoError(tb, err)
		require.Equal(tb, stripLeadingSpaces(content), stripLeadingSpaces(string(c)))
	}
}

func snapshotFiles(tb testing.TB, root string) FileSnapshot {
	tb.Helper()
	files := make(map[string][]byte)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		require.NoError(tb, err)
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		require.NoError(tb, err)
		content, err := os.ReadFile(path)
		require.NoError(tb, err)
		files[rel] = content
		return nil
	})
	require.NoError(tb, err)
	return FileSnapshot{m: files}
}

type FileSnapshot struct{ m map[string][]byte }

func (s FileSnapshot) RequireUnchanged(tb testing.TB, root string) {
	tb.Helper()
	after := snapshotFiles(tb, root)

	// Check all originally present files
	for path, old := range s.m {
		current, ok := after.m[path]
		if !ok {
			tb.Errorf("file unexpectedly deleted: %s", path)
			continue
		}
		if !bytes.Equal(old, current) {
			tb.Errorf("unexpected file change: %s", path)
		}
	}

	// Check for unexpected new files
	for path := range after.m {
		if _, ok := s.m[path]; !ok {
			tb.Errorf("unexpected new file: %s", path)
		}
	}
}

func stripLeadingSpaces(s string) string {
	s = strings.TrimSpace(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimLeft(line, " \t")
	}
	return strings.Join(lines, "\n")
}

// english renders the output of the commands that the tests run, which
// they check in English.
var english = toki.Default()

func osEnv() []string {
	// go test sets GOFLAGS to "-mod=readonly" which stops nested go commands
	// from adding the imports of the generated files to go.mod.
	// "-mod=mod" lets them add those imports.
	return append(os.Environ(), "GOFLAGS=-mod=mod")
}
