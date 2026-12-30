package template

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/romshark/cldr/datetime"
	"github.com/romshark/cldr/display"
	"github.com/romshark/cldr/locale"
	"github.com/romshark/cldr/number"
	"github.com/romshark/icumsg"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/buildinfo"
	"github.com/romshark/toki/internal/icu"
)

// fmtInt formats n for the language of tr, as 10,000 in English.
func fmtInt(tr toki.Reader, n int) string {
	s, _ := number.Decimal(tr.Locale()).FormatInt(int64(n))
	return s
}

// fmtPercent formats ratio, from 0 to 1, as a percentage for the language of tr,
// with up to 2 decimals and no trailing zeros, as 12.5% in English. A
// positive ratio too small for 2 decimals shows as <0.01%.
func fmtPercent(tr toki.Reader, ratio float64) string {
	const smallest = 0.0001 // 0.01%
	f := number.Percent(tr.Locale()).WithFractionDigits(0, 2)
	if ratio > 0 && ratio < smallest {
		s, _ := f.FormatFloat(smallest)
		return "<" + s
	}
	s, _ := f.FormatFloat(ratio)
	return s
}

// localeName names the locale id in the language of tr, as German for de in English.
// It returns "" when it knows no name.
func localeName(tr toki.Reader, id string) string {
	tag, err := locale.Parse(id)
	if err != nil {
		return ""
	}
	return capitalize(display.In(tr.Locale()).Name(tag))
}

// systemLangLabel labels the option of the language picker that follows
// the system, which picks language t.
func systemLangLabel(tr toki.Reader, t locale.Tag) string {
	// The option of the language picker that follows the language of the browser,
	// or of the terminal in the desktop app. The placeholder names
	// that language in itself, as Deutsch, as the other options do.
	return tr.String("System Default ({text})", ownLangName(t))
}

// ownLangName names locale t of the editor in t itself, as Deutsch for de,
// which is how a language picker lists it.
func ownLangName(t locale.Tag) string {
	return capitalize(display.Self(langNameTag(t)))
}

// langName names locale t of the editor in the language of tr,
// as German for de in English.
func langName(tr toki.Reader, t locale.Tag) string {
	return capitalize(display.In(tr.Locale()).Name(langNameTag(t)))
}

// langNameTag returns t with its likely region if it has none and the editor has
// another locale of its language, as en-US for en beside en-GB. Otherwise it returns t.
func langNameTag(t locale.Tag) locale.Tag {
	if t.Region() != "" {
		return t
	}
	for o := range toki.Locales() {
		if o != t && o.Language() == t.Language() {
			r, err := locale.Parse(t.String() + "-" + t.Maximize().Region())
			if err != nil {
				return t
			}
			return r
		}
	}
	return t
}

// capitalize returns s with its first letter in upper case, as languages
// such as Russian name languages in lower case.
func capitalize(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 || unicode.IsUpper(r) {
		return s
	}
	return string(unicode.ToUpper(r)) + s[size:]
}

// versionText returns version, or in the language of tr what stands in for it
// in a build without one.
func versionText(tr toki.Reader, version string) string {
	if version == buildinfo.Devel {
		// Stands in for the version of the editor in its settings,
		// when a developer of the editor built it.
		return tr.String("Development build")
	}
	return version
}

// buildText describes b, whose version [editorName] shows, in the language of tr,
// as "Commit 1c5d854 · December 29, 2026 · Go 1.27.5, macOS arm64".
func buildText(tr toki.Reader, b buildinfo.Info) string {
	var parts []string
	if b.Version == buildinfo.Devel {
		parts = append(parts, versionText(tr, b.Version))
	}
	if b.Commit != "" {
		short := b.Commit[:min(7, len(b.Commit))]
		// Detail of the build of the editor in its settings.
		// The placeholder is the short hash of a Git commit, as 1c5d854.
		parts = append(parts, tr.String("Commit {text}", short))
	}
	if t, err := time.Parse(time.RFC3339, b.Date); err == nil {
		parts = append(parts, datetime.Date(tr.Locale(), datetime.Long).Format(t))
	}
	system := runtime.GOOS
	switch system {
	case "darwin":
		system = "macOS"
	case "linux":
		system = "Linux"
	case "windows":
		system = "Windows"
	}
	parts = append(parts, fmt.Sprintf("Go %s, %s %s",
		strings.TrimPrefix(runtime.Version(), "go"), system, runtime.GOARCH))
	return strings.Join(parts, " · ")
}

// copyBuildLabel labels the button that copies the build of the editor.
func copyBuildLabel(tr toki.Reader) string {
	// Button in the settings that copies the version of the editor, its commit
	// and the system it runs on to the clipboard, for a bug report.
	return tr.String("Copy Details")
}

// licensesText tells the license of Toki and the number of third-party components.
func licensesText(tr toki.Reader, numThirdParty int) string {
	// Text about the licenses of the software in the editor.
	// The components are the libraries, fonts, icons and data it includes.
	return tr.String("Toki has the MIT license and includes "+
		"{# open-source components}.", numThirdParty)
}

// notFoundText is the text of [PageNotFound].
func notFoundText(tr toki.Reader) string {
	// The page for a URL that doesn't exist shows this text as if it were an
	// ICU message. The placeholders show {name} and {text} as they are,
	// as placeholders that nothing fills. Keep the line breaks.
	return tr.String("Hello, {text}!\n"+
		"The page \"{text}\" you asked for doesn't exist.\n"+
		"Want to go back, or to the dashboard?", "{name}", "{text}")
}

// ICUError is a syntax error in an ICU message.
type ICUError struct {
	// Index is the byte index in the message at which parsing failed.
	Index int
	// Err is the error of the parser, one of the errors of package icumsg.
	Err error
}

// icuErrorText describes e in the language of tr.
func icuErrorText(tr toki.Reader, e *ICUError) string {
	switch {
	case errors.Is(e.Err, icumsg.ErrUnclosedQuote):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Unclosed quote at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrUnexpectedToken):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Unexpected token at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrUnexpectedEOF):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Unexpected end of the message at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrExpectedComma):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Expected a comma at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrExpectedColon):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Expected a colon at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrExpectBracketOpen):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Expected an opening brace at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrExpectBracketClose):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Expected a closing brace at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrMissingOptionOther):
		// ICU syntax error. Keep "other", the name of an ICU option. The
		// placeholder is the byte index of the error.
		return tr.String("Missing the mandatory option other at index {integer}.",
			e.Index)
	case errors.Is(e.Err, icumsg.ErrInvalidOption):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Invalid option at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrDuplicateOption):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Duplicate option at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrInvalidArgNumber):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Invalid argument number at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrNestingTooDeep):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Nesting too deep at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrInvalidOffset):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String("Invalid offset at index {integer}.", e.Index)
	case errors.Is(e.Err, icumsg.ErrUnsupportedPluralRule):
		// ICU syntax error. The placeholder is the byte index of the error.
		return tr.String(
			"The locale doesn't support this plural rule at index {integer}.", e.Index)
	}
	// ICU syntax error that the editor has no text for. The first placeholder
	// is the byte index of the error, the second the error in English.
	return tr.String("Error at index {integer}: {text}", e.Index, e.Err.Error())
}

// problemText describes problem p of an ICU message in the language of tr.
func problemText(tr toki.Reader, p icu.Problem) string {
	if p.Invalid != "" {
		// Note under an ICU message editor. The first placeholder is the name of
		// an ICU argument, the second the name of a select option.
		return tr.String("Argument {text} has the invalid select option {text}.",
			p.Arg, p.Invalid)
	}
	// Note under an ICU message editor. The first placeholder is the name of
	// an ICU argument, the last lists the names of the plural or select options
	// it lacks, as "one, few".
	return tr.String("Argument {text} is missing {# options}: {text}.",
		p.Arg, len(p.Missing), strings.Join(p.Missing, ", "))
}

// argProblemText describes problem p of an ICU message in the language of tr.
func argProblemText(tr toki.Reader, p icu.ArgProblem) string {
	switch {
	case p.Missing:
		// Note under an ICU message editor. The placeholder is an ICU argument
		// of the TIK that the message leaves out, as {var0}.
		return tr.String("The message lacks the argument {text} of the TIK.",
			p.Arg.String())
	case len(p.Allowed) == 0:
		// Note under an ICU message editor.
		// The placeholder is an ICU argument of the message, as {var5}.
		return tr.String("The TIK has no arguments. Remove {text}.", p.Arg.String())
	}
	allowed := make([]string, len(p.Allowed))
	for i, a := range p.Allowed {
		allowed[i] = a.String()
	}
	// Note under an ICU message editor. The first placeholder is an ICU argument
	// of the message, as {var5}, the second lists those the message may use,
	// as "{var0}, {var1, number}".
	return tr.String("The TIK has no argument {text}. Use {text}.",
		p.Arg.String(), strings.Join(allowed, ", "))
}

// argProblemsText explains the Invalid status of a message with argument problems
// or options that aren't allowed in the language of tr.
func argProblemsText(tr toki.Reader) string {
	// Popover of the Invalid status of an ICU message.
	return tr.String("This message uses arguments or options that aren't allowed, " +
		"or leaves out arguments of its TIK. The app would show it wrong or crash. " +
		"The notes below the editor list them.")
}

// ProjectErrorKind is the reason the editor can't load a project.
type ProjectErrorKind uint8

const (
	// ProjectErrorNone means the project loaded.
	ProjectErrorNone ProjectErrorKind = iota
	// ProjectErrorNoDir means no project directory is selected.
	ProjectErrorNoDir
	// ProjectErrorBundleMissing means the bundle file Path doesn't exist.
	ProjectErrorBundleMissing
	// ProjectErrorBundleCheck means checking the bundle file Path failed with Err.
	ProjectErrorBundleCheck
	// ProjectErrorAnalyze means analyzing the source code failed with Err.
	ProjectErrorAnalyze
	// ProjectErrorSource means the source code has errors, which the
	// source errors of the project list.
	ProjectErrorSource
)

// ProjectError is why the editor can't load a project.
type ProjectError struct {
	Kind ProjectErrorKind
	Path string // The bundle file, see Kind.
	Err  string // The message of the underlying error, see Kind.
}

// Error describes e in English for the log.
func (e ProjectError) Error() string {
	switch e.Kind {
	case ProjectErrorNoDir:
		return "no directory selected"
	case ProjectErrorBundleMissing:
		return fmt.Sprintf("bundle file %q not found", e.Path)
	case ProjectErrorBundleCheck:
		return fmt.Sprintf("checking bundle file %q: %s", e.Path, e.Err)
	case ProjectErrorAnalyze:
		return "analyzing source: " + e.Err
	case ProjectErrorSource:
		return "source code contains errors"
	}
	return ""
}

// projectErrorText describes e in the language of tr.
func projectErrorText(tr toki.Reader, e ProjectError) string {
	switch e.Kind {
	case ProjectErrorNoDir:
		return tr.String("No project folder selected.")
	case ProjectErrorBundleMissing:
		// The placeholder is the path of a file. Keep toki init, a command.
		return tr.String("Bundle file {text} not found. Run toki init first.", e.Path)
	case ProjectErrorBundleCheck:
		// The first placeholder is the path of a file, the second an error in English.
		return tr.String("Checking bundle file {text} failed: {text}", e.Path, e.Err)
	case ProjectErrorAnalyze:
		// The placeholder is an error in English.
		return tr.String("Analyzing the source code failed: {text}", e.Err)
	case ProjectErrorSource:
		return tr.String("The source code contains errors.")
	}
	return ""
}

// CheckProblem is the first thing that keeps a folder from opening as a project.
type CheckProblem uint8

const (
	CheckOK       CheckProblem = iota
	CheckNoFolder              // The folder doesn't exist.
	CheckNoModule              // The folder has no go.mod.
	CheckNoBundle              // The module has no Toki bundle.
)

// ProjectCheck is what the project page finds in a folder before it opens it.
type ProjectCheck struct {
	Dir        string // The folder, "" for none.
	Problem    CheckProblem
	Module     string // The module path of its go.mod.
	Bundle     string // The package path of the bundle in the module.
	NumLocales int    // The catalogs of the bundle.
	// InitCommand creates the bundle, with Problem [CheckNoBundle].
	InitCommand string
}

// checkLine is a finding of a [ProjectCheck].
type checkLine struct {
	OK   bool
	Text string // With codeMark in place of Code, unless Code is "".
	Code string
}

// checkLines lists what c found in the language of tr, up to its problem.
// They show under the folder that the user types on the project page.
func checkLines(tr toki.Reader, c ProjectCheck) []checkLine {
	switch c.Problem {
	case CheckNoFolder:
		// Finding in the folder that the user types on the project page.
		return []checkLine{{Text: tr.String("Folder not found")}}
	case CheckNoModule:
		// Finding in the folder that the user types on the project page.
		// Keep go.mod, the name of a file.
		return []checkLine{{Text: tr.String("No go.mod in this folder")}}
	}
	lines := []checkLine{{
		OK: true,
		// Finding in the folder that the user types on the project page.
		// The placeholder is the path of a Go module, as example.com/shop.
		Text: tr.String("Go module {text}", codeMark),
		Code: c.Module,
	}}
	if c.Problem == CheckNoBundle {
		return append(lines, checkLine{
			// Finding in the folder that the user types on the project page.
			// The placeholder is the path of a package, as internal/tokibundle.
			Text: tr.String("No Toki bundle in {text}", codeMark),
			Code: c.Bundle,
		})
	}
	return append(lines,
		checkLine{
			OK: true,
			// Finding in the folder that the user types on the project page.
			// The placeholder is the path of a package, as internal/tokibundle.
			Text: tr.String("Toki bundle in {text}", codeMark),
			Code: c.Bundle,
		},
		checkLine{
			OK: true,
			// Finding in the folder that the user types on the project page:
			// the number of the catalogs of its bundle.
			Text: tr.String("{# locales}", c.NumLocales),
		},
	)
}
