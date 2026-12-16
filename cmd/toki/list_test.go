package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/cli"
	"github.com/romshark/toki/internal/testmod"
)

// listModule returns the directory of a module with TIKs in 2 domains,
// catalogs for en, de and ru, and some of their messages translated.
func listModule(tb testing.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	testmod.Init(tb, dir, ModName)
	writeFiles(tb, dir, map[string]string{
		"main.go": `
package main

import (
	"fmt"

	"github.com/romshark/toki"
	"tstmod/admin"
	_ "tstmod/tokibundle"
)

func main() {
	r := toki.Default()
	// Status line after a copy finishes.
	fmt.Println(r.String("{# files} copied.", 2))
	fmt.Println(r.String("Hello"), r.String("You're {ordinal} in line.", 3))
	fmt.Println(r.String("Hello"), admin.Title(r))
}
`,
		"admin/.tokidomain.yml": "name: admin\ndescription: The admin panel.",
		"admin/admin.go": `
package admin

import "github.com/romshark/toki"

func Title(r toki.Reader) string { return r.String("[page title] Users") }
`,
	})
	runOK(tb, dir, "init", "-l=en")
	runOK(tb, dir, "add", "de", "ru")
	setMessages(tb, dir, "de", map[string]string{
		"Hello": "Hallo",
	})
	setMessages(tb, dir, "ru", map[string]string{
		"{var0, plural, other {# files}} copied.": "{var0, plural, " +
			"one {# файл} other {# файла}} скопировано.",
		"You''re {var0, selectordinal, other {#th}} in line.": "Вы {var0, " +
			"selectordinal, other {#-й}} в очереди.",
	})
	return dir
}

// setMessages sets messages in the catalog of loc of the module in dir,
// keyed by their en message.
func setMessages(tb testing.TB, dir, loc string, messages map[string]string) {
	tb.Helper()
	en, catalog := readCatalog(tb, dir, "en"), readCatalog(tb, dir, loc)
	var enMessages []string
	for id, msg := range en.Messages {
		enMessages = append(enMessages, msg.ICUMessage)
		value, ok := messages[msg.ICUMessage]
		if !ok {
			continue
		}
		delete(messages, msg.ICUMessage)
		m := catalog.Messages[id]
		m.ICUMessage, m.ICUMessageTokens = value, nil
		catalog.Messages[id] = m
	}
	require.Empty(tb, messages, "messages not in catalog_en.arb, which holds %q",
		enMessages)
	var buf bytes.Buffer
	require.NoError(tb, arb.Encode(&buf, catalog, "\t"))
	path := filepath.Join(dir, "tokibundle", "catalog_"+loc+".arb")
	require.NoError(tb, os.WriteFile(path, buf.Bytes(), 0o644))
}

// runList runs toki list with args in dir and returns what it wrote to stdout.
func runList(
	tb testing.TB, dir string, args ...string,
) (stdout string, result cli.Result, exitCode int) {
	tb.Helper()
	return runListEnv(tb, dir, nil, args...)
}

// runListEnv is [runList] with env added to the environment, after clearing
// NO_COLOR and FORCE_COLOR, which the environment of the test may set.
func runListEnv(
	tb testing.TB, dir string, env []string, args ...string,
) (stdout string, result cli.Result, exitCode int) {
	tb.Helper()
	env = append(append(osEnv(), "NO_COLOR=", "FORCE_COLOR="), env...)
	var out bytes.Buffer
	runInDir(tb, dir, func() {
		result, exitCode = cli.Run(append([]string{"toki", "list"}, args...),
			env, english, nil, io.Discard, &out, TimeNow)
	})
	return out.String(), result, exitCode
}

func TestListJSON(t *testing.T) {
	dir := listModule(t)
	stdout, r, exitCode := runList(t, dir, "-json")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.JSONEq(t, `{
		"total": 4,
		"domains": {"tstmod.admin": "The admin panel."},
		"tiks": [
			{
				"id": "msg7557f99a9b87579e",
				"source": "Users",
				"context": "[page title]",
				"domain": "tstmod.admin",
				"positions": ["admin/admin.go:5:43"],
				"messages": {"de": {"status": "blank"}, "ru": {"status": "blank"}}
			},
			{
				"id": "msg9275690cfb4995db",
				"source": "{var0, plural, other {# files}} copied.",
				"description": "Status line after a copy finishes.",
				"domain": "tstmod",
				"positions": ["main.go:14:14"],
				"messages": {
					"de": {"status": "blank", "plural-options": ["one", "other"]},
					"en": {
						"status": "incomplete",
						"message": "{var0, plural, other {# files}} copied.",
						"missing": ["one"]
					},
					"ru": {
						"status": "incomplete",
						"message":
							"{var0, plural, one {# файл} other {# файла}} скопировано.",
						"missing": ["few", "many"]
					}
				}
			},
			{
				"id": "msgac94a9aad2b4b43",
				"source": "You''re {var0, selectordinal, other {#th}} in line.",
				"domain": "tstmod",
				"positions": ["main.go:15:33"],
				"messages": {
					"de": {"status": "blank", "selectordinal-options": ["other"]},
					"en": {
						"status": "incomplete",
						"message": "You''re {var0, selectordinal, other {#th}} in line.",
						"missing": ["one", "two", "few"]
					}
				}
			},
			{
				"id": "msg137ae28933f39130",
				"source": "Hello",
				"domain": "tstmod",
				"positions": ["main.go:15:14", "main.go:16:14"],
				"messages": {"ru": {"status": "blank"}}
			}
		]
	}`, stdout)
	require.Equal(t, 1, strings.Count(stdout, "\n"), "compact unless in a terminal")
}

func TestListJSONFields(t *testing.T) {
	dir := listModule(t)
	stdout, r, exitCode := runList(t, dir,
		"-json=id, missing", "-locale", "ru", "-limit", "2")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.JSONEq(t, `{
		"total": 3,
		"tiks": [
			{"id": "msg7557f99a9b87579e", "messages": {"ru": {}}},
			{"id": "msg9275690cfb4995db",
				"messages": {"ru": {"missing": ["few", "many"]}}}
		]
	}`, stdout)

	stdout, _, _ = runList(t, dir, "-json=id,source", "-locale", "ru", "-limit", "1")
	require.JSONEq(t, `{
		"total": 3,
		"tiks": [{"id": "msg7557f99a9b87579e", "source": "Users"}]
	}`, stdout, "without fields of messages, no messages")
	spaced, _, _ := runList(t, dir, "-json", "id,source", "-locale", "ru", "-limit", "1")
	require.Equal(t, stdout, spaced, "-json id,source")

	stdout, _, _ = runList(t, dir, "-json=domain", "-locale", "ru", "-limit", "1")
	require.JSONEq(t, `{
		"total": 3,
		"domains": {"tstmod.admin": "The admin panel."},
		"tiks": [{"domain": "tstmod.admin"}]
	}`, stdout)

	all, _, _ := runList(t, dir, "-json")
	for _, value := range []string{"true", ""} {
		stdout, _, _ = runList(t, dir, "-json="+value)
		require.Equal(t, all, stdout, "-json=%s", value)
	}
}

// TestListJSONTIKs makes sure -json orders TIKs by their first message,
// pages by TIK and describes only the listed domains.
func TestListJSONTIKs(t *testing.T) {
	dir := listModule(t)
	// list returns the total, the TIK IDs with their locales, and the domains.
	list := func(t *testing.T, args ...string) (total int, tiks, domains []string) {
		t.Helper()
		stdout, r, exitCode := runList(t, dir, append(args, "-json=id,domain,status")...)
		require.NoError(t, r.Err)
		require.Zero(t, exitCode)
		var l struct {
			Total   int               `json:"total"`
			Domains map[string]string `json:"domains"`
			TIKs    []struct {
				ID       string         `json:"id"`
				Messages map[string]any `json:"messages"`
			} `json:"tiks"`
		}
		require.NoError(t, json.Unmarshal([]byte(stdout), &l))
		for _, tk := range l.TIKs {
			locales := slices.Sorted(maps.Keys(tk.Messages))
			tiks = append(tiks, tk.ID+" "+strings.Join(locales, ","))
		}
		for d := range l.Domains {
			domains = append(domains, d)
		}
		return l.Total, tiks, domains
	}
	const (
		users   = "msg7557f99a9b87579e"
		files   = "msg9275690cfb4995db"
		ordinal = "msgac94a9aad2b4b43"
		hello   = "msg137ae28933f39130"
	)

	total, tiks, domains := list(t, "-limit", "2", "-offset", "1")
	require.Equal(t, 4, total)
	require.Equal(t, []string{files + " de,en,ru", ordinal + " de,en"}, tiks)
	require.Empty(t, domains, "domain tstmod has no description")

	total, tiks, domains = list(t, "-sort", "-status")
	require.Equal(t, 4, total)
	require.Equal(t, []string{
		files + " de,en,ru", ordinal + " de,en", users + " de,ru", hello + " ru",
	}, tiks, "first the TIKs with incomplete messages")
	require.Equal(t, []string{"tstmod.admin"}, domains)

	total, tiks, _ = list(t, "-status", "", "-locale", "de", "-sort", "-position")
	require.Equal(t, 4, total)
	require.Equal(t, []string{
		ordinal + " de", hello + " de", files + " de", users + " de",
	}, tiks)
}

// runListStderr is runList that must succeed and also returns stderr.
func runListStderr(tb testing.TB, dir string, args ...string) (stdout, stderr string) {
	tb.Helper()
	var out, errOut bytes.Buffer
	runInDir(tb, dir, func() {
		r, exitCode := cli.Run(append([]string{"toki", "list"}, args...),
			append(osEnv(), "NO_COLOR=", "FORCE_COLOR="), english, nil, &errOut, &out,
			TimeNow)
		require.NoError(tb, r.Err)
		require.Zero(tb, exitCode)
	})
	return out.String(), errOut.String()
}

// listCount matches the total in the footer of toki list,
// as 8 in "2 of 8 messages to translate".
var listCount = regexp.MustCompile(`(\d+) messages?\b`)

func TestListFilters(t *testing.T) {
	dir := listModule(t)
	// list returns the total and the locale and source of each message.
	list := func(t *testing.T, args ...string) (total int, messages []string) {
		t.Helper()
		stdout, stderr := runListStderr(t, dir,
			append(args, "-format", "{locale} {source}")...)
		if stdout != "" {
			messages = strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
		}
		count := listCount.FindStringSubmatch(stderr)
		require.NotNil(t, count, "footer %q", stderr)
		total, err := strconv.Atoi(count[1])
		require.NoError(t, err)
		return total, messages
	}

	const (
		files   = "{var0, plural, other {# files}} copied."
		ordinal = "You''re {var0, selectordinal, other {#th}} in line."
	)
	t.Run("locale", func(t *testing.T) {
		total, messages := list(t, "-locale", "ru")
		require.Equal(t, 3, total)
		require.Equal(t, []string{"ru Users", "ru " + files, "ru Hello"}, messages)
	})
	t.Run("locales", func(t *testing.T) {
		total, _ := list(t, "-locale", "de, ru")
		require.Equal(t, 6, total)
	})
	t.Run("domain", func(t *testing.T) {
		total, messages := list(t, "-domain", "tstmod")
		require.Equal(t, 6, total)
		require.NotContains(t, messages, "de Users")
	})
	t.Run("domains", func(t *testing.T) {
		total, _ := list(t, "-domain", "tstmod,tstmod.admin")
		require.Equal(t, 8, total)
	})
	t.Run("domain and subdomains", func(t *testing.T) {
		total, _ := list(t, "-domain", "tstmod.*")
		require.Equal(t, 8, total)
		total, messages := list(t, "-domain", "tstmod.admin.*")
		require.Equal(t, 2, total)
		require.Equal(t, []string{"de Users", "ru Users"}, messages)
	})
	t.Run("path", func(t *testing.T) {
		total, messages := list(t, "-path", "admin")
		require.Equal(t, 2, total)
		require.Equal(t, []string{"de Users", "ru Users"}, messages)
		total, _ = list(t, "-path", "./admin/admin.go")
		require.Equal(t, 2, total)
		total, _ = list(t, "-path", "main.go")
		require.Equal(t, 6, total)
		total, _ = list(t, "-path", "admin, main.go")
		require.Equal(t, 8, total)
		total, _ = list(t, "-path", ".")
		require.Equal(t, 8, total)
		total, _ = list(t, "-path", filepath.Join(dir, "admin"))
		require.Equal(t, 2, total, "an absolute path")

		// In a subdirectory, -path is relative to it.
		stdout, _ := runListStderr(t, filepath.Join(dir, "admin"),
			"-path", ".", "-format", "{locale} {source}")
		require.Equal(t, "de Users\nru Users\n", stdout)
	})
	t.Run("id", func(t *testing.T) {
		total, messages := list(t, "-id", "msg137ae28933f39130", "-status", "")
		require.Equal(t, 3, total)
		require.Equal(t, []string{"de Hello", "en Hello", "ru Hello"}, messages)
		total, messages = list(t, "-id", "msg137ae28933f39130, msg7557f99a9b87579e")
		require.Equal(t, 3, total)
		require.Equal(t, []string{"de Users", "ru Users", "ru Hello"}, messages)
	})
	t.Run("limit", func(t *testing.T) {
		total, messages := list(t, "-limit", "2", "-domain", "tstmod")
		require.Equal(t, 6, total)
		require.Equal(t, []string{"de " + files, "de " + ordinal}, messages)
	})
	t.Run("offset", func(t *testing.T) {
		total, messages := list(t, "-offset", "6")
		require.Equal(t, 8, total)
		require.Equal(t, []string{"ru " + files, "ru Hello"}, messages)
		total, messages = list(t, "-offset", "2", "-limit", "2")
		require.Equal(t, 8, total)
		require.Equal(t, []string{"de " + ordinal, "en " + files}, messages)
		total, messages = list(t, "-offset", "9")
		require.Equal(t, 8, total)
		require.Empty(t, messages)
	})
	t.Run("nothing", func(t *testing.T) {
		total, messages := list(t, "-locale", "en", "-domain", "tstmod.admin")
		require.Zero(t, total)
		require.Empty(t, messages)
	})
	t.Run("status", func(t *testing.T) {
		total, messages := list(t, "-status", "complete")
		require.Equal(t, 4, total)
		require.Equal(t, []string{
			"de Hello", "en Users", "en Hello", "ru " + ordinal,
		}, messages)
	})
	t.Run("all statuses", func(t *testing.T) {
		total, _ := list(t, "-status", "blank,incomplete,complete")
		require.Equal(t, 12, total, "3 catalogs of 4 messages")
		total, _ = list(t, "-status", "")
		require.Equal(t, 12, total)
	})
	t.Run("match source", func(t *testing.T) {
		total, messages := list(t, "-match", "^Hel", "-status", "")
		require.Equal(t, 3, total)
		require.Equal(t, []string{"de Hello", "en Hello", "ru Hello"}, messages)
	})
	t.Run("match translation", func(t *testing.T) {
		total, messages := list(t, "-match", "файл")
		require.Equal(t, 1, total)
		require.Equal(t, []string{"ru " + files}, messages)
	})
	t.Run("sort", func(t *testing.T) {
		_, messages := list(t, "-sort", "status,position", "-locale", "ru")
		require.Equal(t, []string{"ru Users", "ru Hello", "ru " + files}, messages)
	})
	t.Run("sort reverse", func(t *testing.T) {
		_, messages := list(t, "-sort", "-status,position", "-locale", "ru")
		require.Equal(t, []string{"ru " + files, "ru Users", "ru Hello"}, messages)
		_, messages = list(t, "-sort=-position", "-locale", "ru")
		require.Equal(t, []string{"ru Hello", "ru " + files, "ru Users"}, messages)
	})
	t.Run("sort ties", func(t *testing.T) {
		total, messages := list(t, "-sort", "position", "-limit", "5")
		require.Equal(t, 8, total)
		require.Equal(t, []string{
			"de Users", "ru Users", "de " + files, "en " + files, "ru " + files,
		}, messages)
	})
}

// listTextRU is the output of toki list -locale ru for the module of [listModule].
const listTextRU = `BLANK ru msg7557f99a9b87579e admin/admin.go:5:43:
  "Users"
INCOMPLETE ru msg9275690cfb4995db main.go:14:14:
  "{var0, plural, one {# файл} other {# файла}} скопировано."
  missing options "few", "many"
BLANK ru msg137ae28933f39130 main.go:15:14:
  "Hello"
3 messages to translate
`

// listTextDE is the output of toki list -locale de -status complete
// for the module of [listModule].
const listTextDE = `COMPLETE de msg137ae28933f39130 main.go:15:14:
  "Hallo"
1 message
`

func TestListText(t *testing.T) {
	dir := listModule(t)
	for _, test := range []struct {
		args []string
		want string
	}{
		{[]string{"-locale", "ru"}, listTextRU},
		{[]string{"-locale", "de", "-status", "complete"}, listTextDE},
		{[]string{"-locale", "ru", "-limit", "2"}, `BLANK ru msg7557f99a9b87579e ` +
			`admin/admin.go:5:43:
  "Users"
INCOMPLETE ru msg9275690cfb4995db main.go:14:14:
  "{var0, plural, one {# файл} other {# файла}} скопировано."
  missing options "few", "many"
2 of 3 messages to translate
-offset 2 lists the next messages
`},
		{[]string{"-locale", "en"}, `INCOMPLETE en msg9275690cfb4995db main.go:14:14:
  "{var0, plural, other {# files}} copied."
  missing option "one"
INCOMPLETE en msgac94a9aad2b4b43 main.go:15:33:
  "You''re {var0, selectordinal, other {#th}} in line."
  missing options "one", "two", "few"
2 messages to translate
`},
		{[]string{"-locale", "ru", "-offset", "2"}, `BLANK ru msg137ae28933f39130 ` +
			`main.go:15:14:
  "Hello"
1 of 3 messages to translate
`},
		{[]string{"-locale", "de", "-status", "", "-limit", "1"}, `BLANK de ` +
			`msg7557f99a9b87579e admin/admin.go:5:43:
  "Users"
1 of 4 messages
-offset 1 lists the next messages
`},
	} {
		stdout, r, exitCode := runList(t, dir, test.args...)
		require.NoError(t, r.Err)
		require.Zero(t, exitCode)
		require.Equal(t, test.want, stdout, "toki list %q", test.args)
	}
}

// TestListInvalid makes sure toki list lists messages with wrong arguments,
// which toki apply then replaces.
func TestListInvalid(t *testing.T) {
	dir, ids := applyModule(t)
	hello, files := ids[enHello], ids[enFiles]
	const (
		deHello = "Hallo {var1}!"
		ruFiles = "{var0} файлов скопировано."
	)
	setMessages(t, dir, "de", map[string]string{enHello: deHello, enSaved: "Gespeichert"})
	setMessages(t, dir, "ru", map[string]string{enFiles: ruFiles})
	const (
		unknownArg = "unknown argument {var1}, use {var0}, {var0, select, ...}, " +
			"{var0_gender, select, ...}"
		missingArg = "missing argument {var0}"
		pluralArg  = "unknown argument {var0}, use {var0, plural, ...}"
	)

	stdout, r, exitCode := runList(t, dir, "-status", "invalid")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, fmt.Sprintf(`INVALID de %s main.go:15:14:
  %q
  %s
  %s
INVALID ru %s main.go:16:14:
  %q
  %s
2 messages to translate
`, hello, deHello, unknownArg, missingArg, files, ruFiles, pluralArg), stdout)

	stdout, _, _ = runList(t, dir, "-json=id,status,message,errors")
	var list struct {
		TIKs []struct {
			ID       string `json:"id"`
			Messages map[string]struct {
				Status  string   `json:"status"`
				Message string   `json:"message"`
				Errors  []string `json:"errors"`
			} `json:"messages"`
		} `json:"tiks"`
	}
	require.NoError(t, json.Unmarshal([]byte(stdout), &list))
	require.Len(t, list.TIKs, 3, "Hello, the files and Saved in ru")
	require.Equal(t, hello, list.TIKs[0].ID)
	de := list.TIKs[0].Messages["de"]
	require.Equal(t, "invalid", de.Status)
	require.Equal(t, deHello, de.Message)
	require.Equal(t, []string{unknownArg, missingArg}, de.Errors)
	require.Equal(t, files, list.TIKs[1].ID)
	ru := list.TIKs[1].Messages["ru"]
	require.Equal(t, "invalid", ru.Status)
	require.Equal(t, []string{pluralArg}, ru.Errors)

	stdout, _, _ = runList(t, dir, "-summary", "-locale", "de,ru")
	require.Equal(t, `LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
de          1         0        1           0         1       33%
ru          2         0        1           0         0        0%
Total       3         0        2           0         1       16%
`, stdout)

	_, _, r, _ = runApply(t, dir, applyInput(t,
		[3]string{"de", hello, "Hallo {var0}!"},
		[3]string{"ru", files, "{var0, plural, one {# файл скопирован} " +
			"few {# файла скопировано} many {# файлов скопировано} " +
			"other {# файла скопировано}}."},
	))
	require.NoError(t, r.Err)
	stdout, _, _ = runList(t, dir, "-status", "invalid")
	require.Equal(t, "0 messages to translate\n", stdout)
}

// TestListBrokenCatalogMessages makes sure toki list lists messages with options
// that aren't allowed or syntax errors, which toki apply then replaces.
func TestListBrokenCatalogMessages(t *testing.T) {
	dir, ids := applyModule(t)
	hello, files, saved := ids[enHello], ids[enFiles], ids[enSaved]
	const (
		deFiles = "{var0, plural, one {# Datei} few {# Dateien} other {# Dateien}}" +
			" kopiert."
		ruHello = "{var0_gender, select, female {Привет, {var0}!} " +
			"male {Привет, {var0}!} neutral {Привет!} other {Привет, {var0}!}}"
		ruSaved = "{Сохранено"
	)
	setMessages(t, dir, "de", map[string]string{enFiles: deFiles})
	setMessages(t, dir, "ru", map[string]string{enHello: ruHello, enSaved: ruSaved})

	stdout, r, exitCode := runList(t, dir, "-status", "invalid")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, fmt.Sprintf(`INVALID de %s main.go:16:14:
  %q
  argument var0: invalid option "few"
INVALID ru %s main.go:15:14:
  %q
  argument var0_gender: invalid option "neutral"
INVALID ru %s main.go:17:14:
  %q
  invalid ICU message at index 19: unexpected EOF
3 messages to translate
`, files, deFiles, hello, ruHello, saved, ruSaved), stdout)

	_, _, r, _ = runApply(t, dir, applyInput(t,
		[3]string{
			"de", files, "{var0, plural, one {# Datei} other {# Dateien}} kopiert.",
		},
		[3]string{"ru", hello, "{var0_gender, select, female {Привет, {var0}!} " +
			"male {Привет, {var0}!} other {Привет, {var0}!}}"},
		[3]string{"ru", saved, "Сохранено"},
	))
	require.NoError(t, r.Err)
	stdout, _, _ = runList(t, dir, "-status", "invalid")
	require.Equal(t, "0 messages to translate\n", stdout)
}

// TestListDefaultLimit makes sure toki list lists 50 messages
// unless -limit sets another number.
func TestListDefaultLimit(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	var main strings.Builder
	main.WriteString("package main\n\nimport (\n\t\"github.com/romshark/toki\"\n" +
		"\t_ \"tstmod/tokibundle\"\n)\n\nfunc main() {\n\tr := toki.Default()\n")
	for i := range 51 {
		fmt.Fprintf(&main, "\t_ = r.String(\"Text %d\")\n", i)
	}
	main.WriteString("}\n")
	writeFiles(t, dir, map[string]string{"main.go": main.String()})
	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")

	stdout, r, _ := runList(t, dir)
	require.NoError(t, r.Err)
	require.Equal(t, 102, strings.Count(stdout, "\n"),
		"50 messages of 2 lines, total and -offset")
	require.True(t, strings.HasSuffix(stdout,
		"\n50 of 51 messages to translate\n-offset 50 lists the next messages\n"))

	stdout, r, _ = runList(t, dir, "-limit", "0")
	require.NoError(t, r.Err)
	require.True(t, strings.HasSuffix(stdout, "\n51 messages to translate\n"))
}

// TestListTextColor makes sure FORCE_COLOR colors the output of toki list,
// which isn't written to a terminal, and NO_COLOR keeps it plain.
func TestListTextColor(t *testing.T) {
	dir := listModule(t)
	stdout, r, exitCode := runListEnv(t, dir, []string{"FORCE_COLOR=1"},
		"-locale", "ru")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, listTextRU, ansiEscape.ReplaceAllString(stdout, ""))
	for _, colored := range []string{
		"\x1b[1madmin/admin.go:5:43:\x1b[",
		"\x1b[36mru\x1b[",
		"\x1b[2mmsg7557f99a9b87579e\x1b[",
		"\x1b[31mBLANK\x1b[",
		"\x1b[33mINCOMPLETE\x1b[",
		"\x1b[33mmissing options \x1b[",
		"\x1b[35m\"few\"\x1b[",
		"\x1b[33m, \x1b[",
		"\x1b[35m\"many\"\x1b[",
		"\x1b[1m3 messages to translate\x1b[",
	} {
		require.Contains(t, stdout, colored)
	}

	stdout, _, _ = runListEnv(t, dir, []string{"FORCE_COLOR=1"},
		"-locale", "de", "-status", "complete")
	require.Equal(t, listTextDE, ansiEscape.ReplaceAllString(stdout, ""))
	require.Contains(t, stdout, "\x1b[32mCOMPLETE\x1b[")

	stdout, _, _ = runListEnv(t, dir, []string{"FORCE_COLOR=1", "NO_COLOR=1"},
		"-locale", "ru")
	require.Equal(t, listTextRU, stdout)
}

func TestListFormat(t *testing.T) {
	dir := listModule(t)
	list := func(t *testing.T, args ...string) (stdout, stderr string) {
		t.Helper()
		return runListStderr(t, dir, args...)
	}

	stdout, stderr := list(t, "-locale", "ru", "-limit", "2",
		"-format", "{status} {locale} {id} {file}:{line}:{column} | {text}")
	require.Equal(t, `blank ru msg7557f99a9b87579e admin/admin.go:5:43 | Users
incomplete ru msg9275690cfb4995db main.go:14:14 | `+
		`{var0, plural, one {# файл} other {# файла}} скопировано.
`, stdout)
	require.Equal(t, "2 of 3 messages to translate\n-offset 2 lists the next messages\n",
		stderr, "people read the summary on stderr")

	stdout, _ = list(t, "-locale", "ru", "-status", "",
		"-format", "{id} {context}|{domain}|{status}|{missing}|{positions}")
	require.Equal(t, `msg7557f99a9b87579e [page title]|tstmod.admin|blank||`+
		`admin/admin.go:5:43
msg9275690cfb4995db |tstmod|incomplete|few, many|main.go:14:14
msg137ae28933f39130 |tstmod|blank||main.go:15:14, main.go:16:14
msgac94a9aad2b4b43 |tstmod|complete||main.go:15:33
`, stdout)

	stdout, _ = list(t, "-locale", "de", "-domain", "tstmod",
		"-format", "{description}|{plural-options}|{selectordinal-options}|{source}")
	require.Equal(t, `Status line after a copy finishes.|one, other||`+
		`{var0, plural, other {# files}} copied.
||other|You''re {var0, selectordinal, other {#th}} in line.
`, stdout)

	stdout, _ = list(t, "-locale", "ru", "-limit", "1",
		"-format", "{id} {text:q} {missing:q}")
	require.Equal(t, "msg7557f99a9b87579e \"Users\" \"\"\n", stdout)

	stdout, _ = list(t, "-locale", "de", "-limit", "1", "-format", "{position} {oops")
	require.Equal(t, "admin/admin.go:5:43 {oops\n", stdout, "{ without } is text")
}

// TestListFormatColor makes sure FORCE_COLOR colors the fields of -format
// as the default output does, but not its text.
func TestListFormatColor(t *testing.T) {
	dir := listModule(t)
	args := []string{
		"-locale", "ru", "-limit", "2",
		"-format", "{status} {locale} {id:q} {position} | {missing} | {text}",
	}
	plain := `blank ru "msg7557f99a9b87579e" admin/admin.go:5:43 |  | Users
incomplete ru "msg9275690cfb4995db" main.go:14:14 | few, many | ` +
		`{var0, plural, one {# файл} other {# файла}} скопировано.
`
	stdout, r, exitCode := runListEnv(t, dir, []string{"FORCE_COLOR=1"}, args...)
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, plain, ansiEscape.ReplaceAllString(stdout, ""))
	for _, colored := range []string{
		"\x1b[31mblank\x1b[0m ",
		"\x1b[33mincomplete\x1b[0m ",
		"\x1b[36mru\x1b[0m ",
		"\x1b[2m\"msg7557f99a9b87579e\"\x1b[22m ",
		"\x1b[1madmin/admin.go:5:43\x1b[22m | ",
		"| \x1b[35mfew, many\x1b[0m | ",
		"| {var0, plural",
	} {
		require.Contains(t, stdout, colored)
	}

	stdout, _, _ = runListEnv(t, dir, []string{"FORCE_COLOR=1", "NO_COLOR=1"}, args...)
	require.Equal(t, plain, stdout)
}

func TestListSummary(t *testing.T) {
	dir := listModule(t)
	stdout, r, exitCode := runList(t, dir, "-summary")
	require.NoError(t, r.Err)
	require.Zero(t, exitCode)
	require.Equal(t, `LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
de          3         0        0           0         1       25%
en          0         0        0           2         2       50%
ru          2         0        0           1         1       25%
Total       5         0        0           3         4       33%
`, stdout)

	stdout, _, _ = runList(t, dir, "-summary", "-domain", "tstmod.admin", "-locale", "en")
	require.Equal(t, `LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
en          0         0        0           0         1      100%
`, stdout, "a single locale has no total")

	stdout, _, _ = runList(t, dir, "-summary", "-match", "файл")
	require.Equal(t, `LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
de          0         0        0           0         0         -
en          0         0        0           0         0         -
ru          0         0        0           1         0        0%
Total       0         0        0           1         0        0%
`, stdout, "a locale without messages has no progress")

	stdout, r, _ = runList(t, dir, "-summary", "-json", "-locale", "de,ru")
	require.NoError(t, r.Err)
	require.JSONEq(t, `{
		"blank": 5, "outdated": 0, "invalid": 0, "incomplete": 1, "complete": 2,
		"locales": [
			{"locale": "de",
				"blank": 3, "outdated": 0, "invalid": 0, "incomplete": 0, "complete": 1},
			{"locale": "ru",
				"blank": 2, "outdated": 0, "invalid": 0, "incomplete": 1, "complete": 1}
		]
	}`, stdout)

	stdout, _, _ = runList(t, dir, "-summary=domain")
	require.Equal(t,
		`DOMAIN        LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
tstmod        de          2         0        0           0         1       33%
tstmod        en          0         0        0           2         1       33%
tstmod        ru          1         0        0           1         1       33%
tstmod.admin  de          1         0        0           0         0        0%
tstmod.admin  en          0         0        0           0         1      100%
tstmod.admin  ru          1         0        0           0         0        0%
Total                     5         0        0           3         4       33%
`, stdout)
	spaced, _, _ := runList(t, dir, "-summary", "domain")
	require.Equal(t, stdout, spaced, "-summary domain")

	stdout, _, _ = runList(t, dir, "-summary=domain", "-json", "-locale", "en")
	require.JSONEq(t, `{
		"blank": 0, "outdated": 0, "invalid": 0, "incomplete": 2, "complete": 2,
		"locales": [
			{"domain": "tstmod", "locale": "en",
				"blank": 0, "outdated": 0, "invalid": 0, "incomplete": 2, "complete": 1},
			{"domain": "tstmod.admin", "locale": "en",
				"blank": 0, "outdated": 0, "invalid": 0, "incomplete": 0, "complete": 1}
		]
	}`, stdout)

	stdout, _, _ = runListEnv(t, dir, []string{"FORCE_COLOR=1"}, "-summary")
	for _, colored := range []string{
		"\x1b[1mLOCALE\x1b[",
		"\x1b[31m3\x1b[",
		"\x1b[33m2\x1b[",
		"\x1b[1mTotal\x1b[",
	} {
		require.Contains(t, stdout, colored)
	}
}

// ansiEscape matches the escape sequences that color text in a terminal.
var ansiEscape = regexp.MustCompile("\x1b\\[[0-9;]*m")

func TestListErr(t *testing.T) {
	t.Run("no bundle", func(t *testing.T) {
		dir := t.TempDir()
		testmod.Init(t, dir, ModName)
		_, r, exitCode := runList(t, dir)
		require.ErrorIs(t, r.Err, cli.ErrNoBundle)
		require.Equal(t, 1, exitCode)
	})
	t.Run("out of date", func(t *testing.T) {
		dir := listModule(t)
		writeFiles(t, dir, map[string]string{
			"admin/new.go": `
package admin

import "github.com/romshark/toki"

func Subtitle(r toki.Reader) string { return r.String("New") }
`,
		})
		_, r, exitCode := runList(t, dir)
		require.ErrorIs(t, r.Err, cli.ErrBundleOutdated)
		require.Equal(t, 1, exitCode)
	})
	t.Run("no catalog", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-locale", "de,pt-BR")
		require.Equal(t, &cli.NoCatalogError{Locale: "pt-BR"}, r.Err)
		require.Equal(t, 1, exitCode)
	})
	t.Run("no domain", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-domain", "admin")
		require.Equal(t, &cli.NoDomainError{Domain: "admin"}, r.Err)
		require.Equal(t, 1, exitCode)
	})
	t.Run("no message", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-id", "msg137ae28933f39130,msg0")
		require.Equal(t, &cli.NoMessageError{ID: "msg0"}, r.Err)
		require.Equal(t, 1, exitCode)
	})
	t.Run("invalid locale", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-locale", "xx")
		require.ErrorIs(t, r.Err, cli.ErrInvalidCLIArgs)
		require.Equal(t, 2, exitCode)
	})
	t.Run("invalid status", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-status", "blank,new")
		require.ErrorIs(t, r.Err, cli.ErrInvalidCLIArgs)
		var choice *cli.ChoiceFlagError
		require.ErrorAs(t, r.Err, &choice)
		require.Equal(t, "new", choice.Choice)
		require.Equal(t, 2, exitCode)
	})
	t.Run("invalid sort key", func(t *testing.T) {
		for _, sort := range []string{"source", "-source"} {
			_, r, exitCode := runList(t, t.TempDir(), "-sort", sort)
			var choice *cli.ChoiceFlagError
			require.ErrorAs(t, r.Err, &choice)
			require.Equal(t, "source", choice.Choice)
			require.Equal(t, 2, exitCode)
		}
	})
	t.Run("invalid match", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-match", "(")
		var re *cli.FlagValueError
		require.ErrorAs(t, r.Err, &re)
		require.Equal(t, 2, exitCode)
	})
	t.Run("boolean flags set to false", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t),
			"-summary=false", "-limit", "1", "-json=false", "-format", "{id}")
		require.NoError(t, r.Err)
		require.Zero(t, exitCode)
	})
	t.Run("argument after the value of a flag", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-match", "-json", "id")
		var unexpected *cli.UnexpectedArgError
		require.ErrorAs(t, r.Err, &unexpected)
		require.Equal(t, "id", unexpected.Arg)
		require.Equal(t, 2, exitCode)
	})
	t.Run("no parent domain", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-domain", "admin.*")
		require.Equal(t, &cli.NoDomainError{Domain: "admin.*"}, r.Err)
		require.Equal(t, 1, exitCode)
	})
	t.Run("no path", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-path", "nope")
		var value *cli.FlagValueError
		require.ErrorAs(t, r.Err, &value)
		require.ErrorIs(t, r.Err, fs.ErrNotExist)
		require.Equal(t, 2, exitCode)
	})
	t.Run("path outside the module", func(t *testing.T) {
		_, r, exitCode := runList(t, listModule(t), "-path", "..")
		require.Equal(t, 2, exitCode)
		var outside *cli.OutsideModuleError
		require.ErrorAs(t, r.Err, &outside)
	})
	t.Run("unknown format verb", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-format", "{text:x}")
		var choice *cli.ChoiceFlagError
		require.ErrorAs(t, r.Err, &choice)
		require.Equal(t, "x", choice.Choice)
		require.Equal(t, 2, exitCode)
	})
	t.Run("unknown format field", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-format", "{id} {stat}")
		var choice *cli.ChoiceFlagError
		require.ErrorAs(t, r.Err, &choice)
		require.Equal(t, "{stat}", choice.Choice)
		require.Equal(t, 2, exitCode)
	})
	t.Run("unknown summary grouping", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-summary=path")
		var choice *cli.ChoiceFlagError
		require.ErrorAs(t, r.Err, &choice)
		require.Equal(t, "path", choice.Choice)
		require.Equal(t, 2, exitCode)
	})
	t.Run("unknown json field", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-json=id,position")
		var choice *cli.ChoiceFlagError
		require.ErrorAs(t, r.Err, &choice)
		require.Equal(t, "position", choice.Choice)
		require.Equal(t, 2, exitCode)
	})
	for _, flags := range [][]string{
		{"-format", "{id}", "-json"},
		{"-format", "{id}", "-json=id"},
		{"-summary", "-json=id"},
		{"-summary=domain", "-limit", "1"},
		{"-summary", "-format", "{id}"},
		{"-summary", "-status", "blank"},
		{"-summary", "-sort", "id"},
		{"-summary", "-offset", "1"},
		{"-summary", "-limit", "1"},
	} {
		t.Run("conflict "+strings.Join(flags, " "), func(t *testing.T) {
			_, r, exitCode := runList(t, t.TempDir(), flags...)
			var conflict *cli.FlagConflictError
			require.ErrorAs(t, r.Err, &conflict)
			require.Equal(t, 2, exitCode)
		})
	}
	t.Run("negative limit", func(t *testing.T) {
		_, r, exitCode := runList(t, t.TempDir(), "-limit", "-1")
		require.ErrorIs(t, r.Err, cli.ErrInvalidCLIArgs)
		require.Equal(t, 2, exitCode)
	})
	t.Run("source errors", func(t *testing.T) {
		dir := listModule(t)
		writeFiles(t, dir, map[string]string{
			"admin/bad.go": `
package admin

import "github.com/romshark/toki"

func Bad(r toki.Reader, s string) string { return r.String(s) }
`,
		})
		_, r, exitCode := runList(t, dir)
		require.ErrorIs(t, r.Err, cli.ErrSourceErrors)
		require.Equal(t, 1, exitCode)
	})
}
