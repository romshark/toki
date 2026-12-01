package typescript_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/romshark/icumsg"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/romshark/toki/internal/pluginhost"
	"github.com/romshark/toki/internal/plugins/typescript"
	"github.com/romshark/toki/plugin/pluginpb"
)

// tsconfig makes the modules import each other with the extension .ts,
// which lets Node run them.
const tsconfig = `{
	"compilerOptions": {
		"target": "es2022",
		"module": "nodenext",
		"strict": true,
		"noEmit": true,
		"rewriteRelativeImportExtensions": true
	}
}`

// newProject writes the files of a project into a new directory, and the runtime
// of the bundle tokibundle, and returns the directory.
func newProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["tsconfig.json"] = tsconfig
	files["package.json"] = `{"type": "module"}`
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	generate(t, dir, &pluginpb.GenerateRequest{DefaultLocale: "en"})
	return dir
}

// generate writes the bundle tokibundle of the project in dir for req.
func generate(t *testing.T, dir string, req *pluginpb.GenerateRequest) {
	t.Helper()
	req.SourceDir = dir
	req.BundleDir = filepath.Join(dir, "tokibundle")
	s := &typescript.Server{Stderr: io.Discard}
	res, err := s.Generate(t.Context(), req)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(req.BundleDir, 0o755))
	for _, f := range res.Files {
		require.NoError(t, os.WriteFile(
			filepath.Join(req.BundleDir, f.Path), f.Content, 0o644))
	}
}

func analyze(t *testing.T, dir string) *pluginpb.AnalyzeResponse {
	t.Helper()
	s := &typescript.Server{Stderr: io.Discard}
	res, err := s.Analyze(t.Context(), &pluginpb.AnalyzeRequest{
		SourceDir: dir, BundleDir: filepath.Join(dir, "tokibundle"),
	})
	require.NoError(t, err)
	return res
}

type text struct {
	TIK      string
	Pos      string
	Comments []string
}

func texts(dir string, res *pluginpb.AnalyzeResponse) []text {
	var l []text
	for _, t := range res.Texts {
		l = append(l, text{TIK: t.Tik, Pos: pos(dir, t.Position), Comments: t.Comments})
	}
	return l
}

func errs(dir string, res *pluginpb.AnalyzeResponse) []string {
	var l []string
	for _, e := range res.Errors {
		l = append(l, pos(dir, e.Position)+": "+e.Message)
	}
	return l
}

func pos(dir string, p *pluginpb.Position) string {
	rel, _ := filepath.Rel(dir, p.File)
	return fmt.Sprintf("%s:%d:%d", rel, p.Line, p.Column)
}

func TestAnalyze(t *testing.T) {
	dir := newProject(t, map[string]string{
		"src/main.ts": `import type { Reader, TString }
	from "../tokibundle/bundle_gen.ts";

const greeting = "Hello {text}";

export function render(tr: Reader, name: TString, n: number): string[] {
	return [
		// The title of the page.
		tr.t("Welcome"),
		tr.t(greeting, "world"),
		/**
		 * The number of files.
		 * Keep it short.
		 */
		tr.t("{# files in {text}} copied", n, "docs"),
		tr.t("{name} joined on {date-full}", name, new Date()),
		tr.t("Total: {currency}", { amount: 4, currency: "EUR" }),
	];
}

// A comment that leads no call.

export const title = (tr: Reader) => tr.t("[page] Title");
`,
		"src/errors.ts": `import type { Reader } from "../tokibundle/bundle_gen.ts";

export function errors(tr: Reader, s: string, ok: boolean) {
	tr.t(s);
	tr.t(ok ? "Yes" : "No");
	tr.t("Hello {text}", 42);
	tr.t("Hello {text}");
	tr.t("Hello", "extra");
	tr.t("Hello {foo}", "x");
	tr.t("{name} joined", "Bob");
	tr.t("");
}
`,
		// t of other types isn't Reader.t.
		"src/other.ts": `const i18n = { t: (s: string) => s };
export const x = i18n.t("not a TIK " + Math.random());
`,
	})
	res := analyze(t, dir)

	require.Equal(t, int64(3), res.FilesTraversed)
	require.Equal(t, []text{
		{
			TIK: "Welcome", Pos: "src/main.ts:9:3",
			Comments: []string{"The title of the page."},
		},
		{TIK: "Hello {text}", Pos: "src/main.ts:10:3"},
		{
			TIK: "{# files in {text}} copied", Pos: "src/main.ts:15:3",
			Comments: []string{"The number of files.", "Keep it short."},
		},
		{TIK: "{name} joined on {date-full}", Pos: "src/main.ts:16:3"},
		{TIK: "Total: {currency}", Pos: "src/main.ts:17:3"},
		{TIK: "[page] Title", Pos: "src/main.ts:23:38"},
	}, texts(dir, res))

	require.Equal(t, []string{
		"src/errors.ts:4:7: TIK: not a string constant: string",
		`src/errors.ts:5:7: TIK: not a string constant: "No" | "Yes"`,
		"src/errors.ts:6:23: arg 0 must be string but received: 42",
		"src/errors.ts:7:7: missing argument 0 for placeholder (text)",
		`src/errors.ts:8:16: arg "extra" doesn't match any TIK placeholder`,
		"src/errors.ts:9:7: TIK: at index 6: unknown placeholder",
		`src/errors.ts:10:24: arg 0 must be TString but received: "Bob"`,
		"src/errors.ts:11:7: TIK: at index 0: empty text body",
	}, errs(dir, res))
}

// TestAnalyzeTSX finds the TIKs of React components in .tsx files.
func TestAnalyzeTSX(t *testing.T) {
	dir := newProject(t, map[string]string{
		"src/greeting.tsx": `import type { Reader, TString }
	from "../tokibundle/bundle_gen.ts";

declare global {
	namespace JSX {
		interface IntrinsicElements {
			[name: string]: unknown;
		}
	}
}

export function Greeting({ tr, name }: { tr: Reader; name: TString }) {
	return (
		<p title={tr.t("[tooltip] Greeting")}>
			{/* Greets the user on the home page. */}
			{tr.t("Hello {name}", name)}
			{tr.t("You have {# messages}", "3")}
		</p>
	);
}
`,
	})
	res := analyze(t, dir)
	require.Equal(t, []text{
		{TIK: "[tooltip] Greeting", Pos: "src/greeting.tsx:14:13"},
		{
			TIK: "Hello {name}", Pos: "src/greeting.tsx:16:5",
			Comments: []string{"Greets the user on the home page."},
		},
	}, texts(dir, res))
	require.Equal(t, []string{
		`src/greeting.tsx:17:35: arg 0 must be number but received: "3"`,
	}, errs(dir, res))
}

// TestAnalyzeJSX finds the TIKs of React components in .jsx files of a JavaScript
// project, whose jsconfig.json allows JavaScript. TypeScript infers the type
// of a reader from match or from JSDoc.
func TestAnalyzeJSX(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"jsconfig.json": `{"compilerOptions": {
			"jsx": "preserve", "allowImportingTsExtensions": true
		}}`,
		"src/inbox.jsx": `import { match } from "../tokibundle/bundle_gen.ts";

/** @param {{ tr: import("../tokibundle/bundle_gen.ts").Reader }} props */
export function Inbox({ tr }) {
	return (
		<p>
			{/* The number of unread messages. */}
			{tr.t("You have {# messages}", 3)}
		</p>
	);
}

export async function title() {
	const tr = await match("en");
	// The title of the inbox.
	return tr.t("Inbox {text}");
}
`,
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	generate(t, dir, &pluginpb.GenerateRequest{DefaultLocale: "en"})

	res := analyze(t, dir)
	require.Equal(t, []text{
		{
			TIK: "You have {# messages}", Pos: "src/inbox.jsx:8:5",
			Comments: []string{"The number of unread messages."},
		},
	}, texts(dir, res))
	require.Equal(t, []string{
		"src/inbox.jsx:16:14: missing argument 0 for placeholder (text)",
	}, errs(dir, res))
}

// TestAnalyzeWithoutBundle analyzes source code before its bundle exists.
func TestAnalyzeWithoutBundle(t *testing.T) {
	newProject := func(t *testing.T, main string) string {
		t.Helper()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(
			filepath.Join(dir, "tsconfig.json"), []byte(tsconfig), 0o644))
		require.NoError(t, os.WriteFile(
			filepath.Join(dir, "main.ts"), []byte(main), 0o644))
		return dir
	}
	analyze := func(dir string) (*pluginpb.AnalyzeResponse, error) {
		s := &typescript.Server{Stderr: io.Discard}
		return s.Analyze(t.Context(), &pluginpb.AnalyzeRequest{
			SourceDir: dir, BundleDir: filepath.Join(dir, "tokibundle"),
		})
	}

	t.Run("doesn't use Toki", func(t *testing.T) {
		res, err := analyze(newProject(t, "export const x = 1;"))
		require.NoError(t, err)
		require.Empty(t, res.Texts)
	})

	t.Run("imports the bundle", func(t *testing.T) {
		_, err := analyze(newProject(t,
			`import { match } from "./tokibundle/bundle_gen.ts";`))
		require.Equal(t, codes.FailedPrecondition, status.Code(err))
	})
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"web/tsconfig.json":   `{"include": ["src"]}`,
		"web/src/app.ts":      "export {};",
		"web/src/ui/view.tsx": "export {};",
		"api/tsconfig.json": `{"compilerOptions": {"rootDir": "lib"},
			"include": ["lib/sub"]}`,
		"api/lib/sub/server.ts": "export {};",
		"legacy/jsconfig.json":  "{}",
		"legacy/app.jsx":        "export {};",
		"legacy/old/util.js":    "export {};",
		"loose/script.ts":       "export {};",
	}
	var paths []string
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		if !strings.HasSuffix(name, ".json") {
			paths = append(paths, path)
		}
	}
	s := &typescript.Server{Stderr: io.Discard}
	res, err := s.Discover(t.Context(), &pluginpb.DiscoverRequest{
		ModuleDir: dir, Files: paths,
	})
	require.NoError(t, err)

	var projects [][2]string
	for _, p := range res.Projects {
		src, err := filepath.Rel(dir, p.SourceDir)
		require.NoError(t, err)
		bundle, err := filepath.Rel(dir, p.BundleDir)
		require.NoError(t, err)
		projects = append(projects,
			[2]string{filepath.ToSlash(src), filepath.ToSlash(bundle)})
	}
	require.Equal(t, [][2]string{
		{"api", "api/lib/tokibundle"},   // The rootDir of the project.
		{"legacy", "legacy/tokibundle"}, // A JavaScript project.
		{"web", "web/src/tokibundle"},   // The common directory of its files.
	}, projects)
	require.Equal(t, []string{
		filepath.FromSlash("loose/script.ts") +
			" belongs to no project: no tsconfig.json or jsconfig.json " +
			"is in the directories above",
	}, res.Warnings)
}

// catalog returns the catalog of locale with the ICU messages of the TIKs.
func catalog(t *testing.T, locale string, tikToICU ...string) *pluginpb.Catalog {
	t.Helper()
	c := &pluginpb.Catalog{Locale: locale}
	for i := 0; i < len(tikToICU); i += 2 {
		tik, msg := tikToICU[i], tikToICU[i+1]
		var tokenizer icumsg.Tokenizer
		tokens, err := tokenizer.Tokenize(language.MustParse(locale), nil, msg)
		require.NoError(t, err, msg)
		parts, err := pluginhost.Parts(msg, tokens)
		require.NoError(t, err, msg)
		c.Messages = append(c.Messages, &pluginpb.Message{Tik: tik, Parts: parts})
	}
	return c
}

func TestGenerateRun(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not found")
	}
	// Node runs TypeScript since version 22.18.
	features, err := exec.Command(node, "-p", "process.features.typescript").Output()
	if err != nil || strings.TrimSpace(string(features)) != "strip" &&
		strings.TrimSpace(string(features)) != "transform" {
		t.Skip("node doesn't run TypeScript")
	}

	const (
		files    = "{# files in {text}} copied"
		joined   = "{name} joined"
		queue    = "You're {ordinal} in the queue"
		total    = "Total: {currency}"
		literal  = `It's "quoted" \{escaped\} \ back`
		untransl = "Only in English"
		inbox    = "You have {# messages}"
		date     = "Due on {date-short} at {time-short}"
		integer  = "Score: {integer}"
	)
	js := func(s string) string {
		b, err := json.Marshal(s)
		require.NoError(t, err)
		return string(b)
	}
	dir := newProject(t, map[string]string{
		"main.ts": `import { match, defaultLocale, locales }
	from "./tokibundle/bundle_gen.ts";

console.log(defaultLocale, locales.join(","));
const due = new Date(Date.UTC(2026, 0, 2, 15, 4));
for (const l of ["en", "de-CH", "uk", "xx"]) {
	const tr = await match(l);
	console.log("locale", tr.locale);
	console.log(tr.t(` + js(files) + `, 1, "docs"));
	console.log(tr.t(` + js(files) + `, 3, "docs"));
	console.log(tr.t(` + js(joined) + `, { value: "Ada", gender: "female" }));
	console.log(tr.t(` + js(joined) + `, { value: "Bob", gender: "male" }));
	console.log(tr.t(` + js(queue) + `, 2));
	console.log(tr.t(` + js(queue) + `, 23));
	console.log(tr.t(` + js(total) + `, { amount: 1234.5, currency: "EUR" }));
	console.log(tr.t(` + js(literal) + `));
	console.log(tr.t(` + js(untransl) + `));
	console.log(tr.t(` + js(inbox) + `, 0));
	console.log(tr.t(` + js(inbox) + `, 1));
	console.log(tr.t(` + js(inbox) + `, 5));
	console.log(tr.t(` + js(integer) + `, 4.7));
	console.log(tr.t(` + js(date) + `, due, due).length > 0);
}
try {
	(await match("en")).t("New TIK");
} catch (e) {
	console.log((e as Error).message);
}
`,
	})
	generate(t, dir, &pluginpb.GenerateRequest{
		TokiVersion:   "v1.2.3",
		DefaultLocale: "en",
		Header:        []string{"Copyright test"},
		Catalogs: []*pluginpb.Catalog{
			catalog(t, "de",
				files, "{var0, plural, one {# Datei in {var1}} "+
					"other {# Dateien in {var1}}} kopiert",
				joined, "{var0} ist beigetreten",
				queue, "Sie sind {var0, selectordinal, other {#.}} in der Warteschlange",
				total, "Gesamt: {var0, number, ::currency/auto}",
				literal, `Es ist "zitiert" '{'escaped'}' \ back`,
				untransl, "",
				inbox, "{var0, plural, =0 {Keine Nachrichten} one {Eine Nachricht} "+
					"other {# Nachrichten}}",
				date, "Fällig am {var0, date, short} um {var1, time, short}",
				integer, "Punkte: {var0, number, integer}",
			),
			catalog(t, "en",
				files, "{var0, plural, one {# file in {var1}} "+
					"other {# files in {var1}}} copied",
				joined, "{var0} joined",
				queue, "You're {var0, selectordinal, "+
					"one {#st} two {#nd} few {#rd} other {#th}} in the queue",
				total, "Total: {var0, number, ::currency/auto}",
				literal, `It''s "quoted" '{'escaped'}' \ back`,
				untransl, "Only in English",
				inbox, "You have {var0, plural, offset:1 "+
					"=0 {no messages} one {a message} other {# more messages}}",
				date, "Due on {var0, date, short} at {var1, time, short}",
				integer, "Score: {var0, number, integer}",
			),
			catalog(t, "uk",
				files, "{var0, plural, one {# файл у {var1}} few {# файли у {var1}} "+
					"many {# файлів у {var1}} other {# файлу у {var1}}} скопійовано",
				joined, "{var0_gender, select, male {{var0} приєднався} "+
					"female {{var0} приєдналася} other {{var0} приєднались}}",
				queue, "Ви {var0}-й у черзі",
				total, "Разом: {var0, number, ::currency/auto}",
				literal, `Це "цитата" '{'escaped'}' \ back`,
				untransl, "",
				inbox, "У вас {var0, plural, one {# повідомлення} few {# повідомлення} "+
					"many {# повідомлень} other {# повідомлення}}",
				date, "До {var0, date, short} о {var1, time, short}",
				integer, "Бали: {var0, number, integer}",
			),
		},
	})

	for _, f := range []string{"toki_gen.ts", "bundle_gen.ts", "catalog_de_gen.ts"} {
		content, err := os.ReadFile(filepath.Join(dir, "tokibundle", f))
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(string(content),
			"// Code generated by github.com/romshark/toki. DO NOT EDIT.\n"+
				"// Copyright test\n"), f)
	}

	cmd := exec.Command(node, "main.ts")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TZ=UTC")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	// ⍽ shows the no-break spaces of Intl.
	require.Equal(t, `en de,en,uk
locale en
1 file in docs copied
3 files in docs copied
Ada joined
Bob joined
You're 2nd in the queue
You're 23rd in the queue
Total: €1,234.50
It's "quoted" {escaped} \ back
Only in English
You have no messages
You have 0 more messages
You have 4 more messages
Score: 4
true
locale de
1 Datei in docs kopiert
3 Dateien in docs kopiert
Ada ist beigetreten
Bob ist beigetreten
Sie sind 2. in der Warteschlange
Sie sind 23. in der Warteschlange
Gesamt: 1.234,50⍽€
Es ist "zitiert" {escaped} \ back
Only in English
Keine Nachrichten
Eine Nachricht
5 Nachrichten
Punkte: 4
true
locale uk
1 файл у docs скопійовано
3 файли у docs скопійовано
Ada приєдналася
Bob приєднався
Ви 2-й у черзі
Ви 23-й у черзі
Разом: 1⍽234,50⍽EUR
Це "цитата" {escaped} \ back
Only in English
У вас 0 повідомлень
У вас 1 повідомлення
У вас 5 повідомлень
Бали: 4
true
locale en
1 file in docs copied
3 files in docs copied
Ada joined
Bob joined
You're 2nd in the queue
You're 23rd in the queue
Total: €1,234.50
It's "quoted" {escaped} \ back
Only in English
You have no messages
You have 0 more messages
You have 4 more messages
Score: 4
true
toki: missing translation for TIK "New TIK" (en)
`, strings.ReplaceAll(string(out), "\u00a0", "⍽"))
}
