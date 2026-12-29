package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/romshark/toki"
)

var (
	ErrNoBundle           = errors.New("bundle not found: run `toki init -l <locale>`")
	ErrNoLocales          = errors.New("no locales given")
	ErrSourceErrors       = errors.New("source code contains errors")
	ErrUnknownCommand     = errors.New("unknown command")
	ErrAnalyzingSource    = errors.New("analyzing sources")
	ErrInvalidCLIArgs     = errors.New("invalid arguments")
	ErrMissingLocaleParam = errors.New(
		"please provide a valid non-und BCP 47 locale for the default language of your " +
			"original code base using the 'l' parameter",
	)
	ErrBundleIncomplete = errors.New("bundle contains incomplete catalogs")
	ErrInvalidMessages  = errors.New("catalogs contain invalid messages")
	ErrBundleOutdated   = errors.New("bundle is out of date: run `toki generate`")
	ErrReadingMessages  = errors.New("reading the messages")
	ErrNoModule         = errors.New(
		"go.mod not found in the current directory or any parent directory")
)

var (
	// Version is the version of Toki, such as "v1.2.3".
	Version = "(devel)"
	Commit  = ""
	Date    = ""
)

const MainBundleFileGo = "bundle_gen.go"

// command is a command of toki in the usage text.
type command struct {
	name, synopsis string
	args           string // As [file].
	details        string // A paragraph after synopsis in the usage of the command.
}

// commands lists the commands for the usage text, described in the language of tr.
func commands(tr toki.Reader) []command {
	return []command{
		{
			name: "init",
			// The synopsis of toki init in the list of commands.
			synopsis: tr.String("Create the localization bundle"),
			// Usage of toki init. Keep -l, a flag, and .claude/skills and
			// .agents/skills, the directories of the skills.
			details: tr.String("Creates the bundle package with the catalog of the " +
				"default locale that -l gives, unless the bundle exists. Writes the " +
				"skills for AI coding agents to .claude/skills and .agents/skills " +
				"on every run, which updates them to this version of toki."),
		},
		{
			name: "add",
			// The synopsis of toki add in the list of commands.
			synopsis: tr.String("Add catalogs for locales to the bundle"),
			args:     "<locale>...",
			// Usage of toki add.
			details: tr.String("Creates a blank catalog for each locale and " +
				"regenerates the bundle. Skips the locales that have a catalog."),
		},
		// The synopsis of toki generate in the list of commands.
		{name: "generate", synopsis: tr.String(
			"Extract texts from the source code and generate the localization bundle")},
		// The synopsis of toki lint in the list of commands.
		{name: "lint", synopsis: tr.String(
			"Check the source code and the catalogs without writing any files")},
		// The synopsis of toki list in the list of commands.
		{name: "list", synopsis: tr.String(
			"List the messages of the catalogs, by default those to translate")},
		{
			name: "apply",
			// The synopsis of toki apply in the list of commands.
			synopsis: tr.String("Check translations and write them into the catalogs"),
			args:     "[file]",
			// Usage of toki apply. Keep file, its argument, toki list -json,
			// a command, and -drafts, a flag. The placeholder is a JSON example.
			details: tr.String("Reads translations as JSON from file or else from "+
				"stdin: an object that maps message IDs to objects that map locales "+
				"to messages, as {text}, or the JSON that toki list -json prints. "+
				"Writes those that pass its checks into the catalogs, regenerates "+
				"the bundle and lists the others with the reasons. With -drafts, "+
				"applies the drafts in the catalogs instead.", applyExample),
		},
		{
			name: "draft",
			// The synopsis of toki draft in the list of commands.
			synopsis: tr.String(
				"Check translations and write them into the catalogs as drafts"),
			args: "[file]",
			// Usage of toki draft. Keep toki apply, toki apply -drafts and toki edit,
			// commands.
			details: tr.String("Takes the input of toki apply and runs its checks. " +
				"Writes the translations that pass them into the catalogs as drafts, " +
				"which the bundle leaves out until toki apply -drafts or toki edit " +
				"applies them, and lists the others with the reasons. Rejects " +
				"the translation of a message that has another draft."),
		},
		// The synopsis of toki edit in the list of commands.
		{name: "edit", synopsis: tr.String("Open the translation editor")},
		// The synopsis of toki repair in the list of commands.
		{name: "repair", synopsis: tr.String(
			"Rewrite the messages of the default locale that disagree with their TIK")},
		// The synopsis of toki version in the list of commands.
		{name: "version", synopsis: tr.String("Print version information")},
		// The synopsis of toki help in the list of commands.
		{name: "help", synopsis: tr.String("Print the usage of a command")},
	}
}

// Run runs the command of osArgs. It writes its text for the user in the
// language of tr. The output of -json, which programs read, is English.
func Run(
	osArgs, env []string, tr toki.Reader, stdin io.Reader, stderr, stdout io.Writer,
	now time.Time,
) (result Result, exitCode int) {
	if len(osArgs) < 2 {
		printUsage(tr, stderr)
		return Result{}, 2
	}

	if isHelp(osArgs[1]) {
		if len(osArgs) < 3 || isHelp(osArgs[2]) {
			printUsage(tr, stdout)
			return Result{}, 0
		}
		// `toki help <command>` is the same as `toki <command> -h`.
		osArgs = []string{osArgs[0], osArgs[2], "-h"}
	}

	switch osArgs[1] {
	case "version", "-version", "--version":
		fs := newFlagSet("version")
		// The usage of a flag of toki version.
		full := fs.Bool("full", false, tr.String(
			"also print the build information with the module dependencies"))
		if err := flagError(tr, fs, stdout, fs.Parse(osArgs[2:]), 0); err != nil {
			return exit(Result{Err: err})
		}
		printVersion(stdout, *full)
		return Result{}, 0

	case "repair":
		return exit(Result{Err: new(Repair).Run(osArgs, env, tr, stderr, stdout)})

	case "init":
		return exit(newGenerate().Init(osArgs, env, tr, stderr, stdout, now))

	case "add":
		return exit(newGenerate().Add(osArgs, env, tr, stderr, stdout, now))

	case "lint", "generate":
		lintOnly := osArgs[1] == "lint"
		return exit(newGenerate().Run(osArgs, env, tr, lintOnly, stderr, stdout, now))

	case "list":
		return exit(new(List).Run(osArgs, env, tr, stderr, stdout))

	case "apply":
		return exit(new(Apply).Run(osArgs, env, tr, stdin, stderr, stdout))

	case "draft":
		return exit(new(Draft).Run(osArgs, env, tr, stdin, stderr, stdout))

	case "edit":
		return exit(Result{Err: new(Edit).Run(osArgs, env, tr, stderr, stdout)})
	}
	return Result{Err: &UnknownCommandError{Command: osArgs[1]}}, 2
}

// exit returns r with the exit code of its error: 0 for none or a help request,
// 2 for invalid arguments and 1 for any other error.
func exit(r Result) (Result, int) {
	switch {
	case r.Err == nil:
		return r, 0
	case errors.Is(r.Err, flag.ErrHelp):
		return Result{}, 0
	case errors.Is(r.Err, ErrInvalidCLIArgs):
		return r, 2
	}
	return r, 1
}

func isHelp(arg string) bool {
	switch arg {
	case "help", "-h", "-help", "--help":
		return true
	}
	return false
}

// findModule returns the directory of the module that holds dir:
// the nearest one up from dir with a go.mod file.
func findModule(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolving directory: %w", err)
	}
	for {
		fi, err := os.Stat(filepath.Join(dir, "go.mod"))
		if err == nil && !fi.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ErrNoModule
		}
		dir = parent
	}
}

// printUsage prints the usage of toki to w in the language of tr.
func printUsage(tr toki.Reader, w io.Writer) {
	var b strings.Builder
	// The first line of the usage of toki.
	b.WriteString(tr.String("Toki is an i18n framework for Go."))
	b.WriteString("\n\n")
	// The heading of the usage line, as in "Usage: toki <command> [flags]".
	b.WriteString(tr.String("Usage:"))
	b.WriteString("\n\n\ttoki <command> [flags]\n\n")
	// The heading of the list of commands.
	b.WriteString(tr.String("Commands:"))
	b.WriteString("\n\n")
	for _, c := range commands(tr) {
		_, _ = fmt.Fprintf(&b, "\t%-10s %s\n", c.name, c.synopsis)
	}
	b.WriteString("\n")
	// The last line of the usage of toki. Keep toki help <command>, a command.
	b.WriteString(tr.String("Run 'toki help <command>' for the usage of a command."))
	b.WriteString("\n")
	_, _ = io.WriteString(w, b.String())
}

// newFlagSet returns a flag set for the named command that prints nothing itself.
// Pass the error of its Parse to flagError.
func newFlagSet(command string) *flag.FlagSet {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// flagError returns the error of the command fs parses arguments for given err,
// the error of parsing them, and maxArgs, the number of arguments it takes
// after its flags. On a help request it prints the usage of the command to stdout
// in the language of tr and returns [flag.ErrHelp]. It wraps any other error
// in [ErrInvalidCLIArgs], as an [UnexpectedArgError] for an argument beyond maxArgs.
// Parsing stops at the first argument, which would leave the flags after it unseen.
func flagError(
	tr toki.Reader, fs *flag.FlagSet, stdout io.Writer, err error, maxArgs int,
) error {
	switch {
	case errors.Is(err, flag.ErrHelp):
		printCommandUsage(tr, stdout, fs)
		return flag.ErrHelp
	case err == nil && fs.NArg() > maxArgs:
		err = &UnexpectedArgError{Arg: fs.Arg(maxArgs)}
	case err == nil:
		return nil
	}
	return fmt.Errorf("%w: %w", ErrInvalidCLIArgs, err)
}

// flagConflict returns a [FlagConflictError], wrapped in [ErrInvalidCLIArgs],
// for the first of the pairs of flags conflicts that fs parsed both of.
func flagConflict(fs *flag.FlagSet, conflicts [][2]string) error {
	set := setFlags(fs)
	for _, flags := range conflicts {
		if set[flags[0]] && set[flags[1]] {
			return fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
				&FlagConflictError{Flags: flags})
		}
	}
	return nil
}

// flagRequires returns a [FlagRequiresError], wrapped in [ErrInvalidCLIArgs],
// for the first of flags that fs parsed without the flag required.
func flagRequires(fs *flag.FlagSet, required string, flags ...string) error {
	set := setFlags(fs)
	if set[required] {
		return nil
	}
	for _, f := range flags {
		if set[f] {
			return fmt.Errorf("%w: %w", ErrInvalidCLIArgs,
				&FlagRequiresError{Flag: f, Required: required})
		}
	}
	return nil
}

// setFlags returns the names of the flags that fs parsed. A boolean flag
// set to false, as -summary=false, counts as unset.
func setFlags(fs *flag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			set[f.Name] = f.Value.String() != "false"
			return
		}
		set[f.Name] = true
	})
	return set
}

// printCommandUsage prints the usage of the command of fs to w in the language of tr.
func printCommandUsage(tr toki.Reader, w io.Writer, fs *flag.FlagSet) {
	var c command
	cmds := commands(tr)
	if i := slices.IndexFunc(cmds, func(c command) bool {
		return c.name == fs.Name()
	}); i >= 0 {
		c = cmds[i]
	}
	var hasFlags bool
	fs.VisitAll(func(*flag.Flag) { hasFlags = true })
	var b strings.Builder
	switch {
	case !hasFlags:
		// The usage line of a command without flags.
		// The placeholder is the command, as version.
		b.WriteString(tr.String("Usage: toki {text}", fs.Name()))
	case c.args != "":
		// Usage line of a command with arguments,
		// as "Usage: toki apply [flags] [file]". Keep [flags].
		b.WriteString(tr.String("Usage: toki {text} [flags] {text}", fs.Name(), c.args))
	default:
		// The usage line of a command. The placeholder is the command, as generate.
		// Keep [flags], which stands for its flags.
		b.WriteString(tr.String("Usage: toki {text} [flags]", fs.Name()))
	}
	b.WriteString("\n\n")
	b.WriteString(c.synopsis)
	b.WriteString(".\n")
	if c.details != "" {
		b.WriteString("\n")
		b.WriteString(c.details)
		b.WriteString("\n")
	}
	if hasFlags {
		b.WriteString("\n")
		// The heading of the list of the flags of a command.
		b.WriteString(tr.String("Flags:"))
		b.WriteString("\n")
	}
	_, _ = io.WriteString(w, b.String())
	printFlags(tr, w, fs)
}

// printFlags prints the flags of fs to w as [flag.FlagSet.PrintDefaults] does,
// in the language of tr.
func printFlags(tr toki.Reader, w io.Writer, fs *flag.FlagSet) {
	var b strings.Builder
	fs.VisitAll(func(f *flag.Flag) {
		b.WriteString("  -")
		b.WriteString(f.Name)
		name, usage := flag.UnquoteUsage(f)
		if name != "" {
			b.WriteByte(' ')
			b.WriteString(name)
		}
		if len(f.Name) == 1 && name == "" {
			b.WriteByte('\t') // A boolean flag of 1 letter keeps its usage on its line.
		} else {
			b.WriteString("\n    \t")
		}
		b.WriteString(strings.ReplaceAll(usage, "\n", "\n    \t"))
		if def := defaultValue(f); def != "" {
			b.WriteByte(' ')
			// Follows the usage of a flag. The placeholder is its default value,
			// as "tokibundle" or true.
			b.WriteString(tr.String("(default {text})", def))
		}
		b.WriteByte('\n')
	})
	_, _ = io.WriteString(w, b.String())
}

// defaultValue returns the default value of f as the usage shows it, quoted
// for a string, and "" for the zero value, which the usage leaves out.
func defaultValue(f *flag.Flag) string {
	switch f.DefValue {
	case "", "false", "0":
		return ""
	}
	if g, ok := f.Value.(flag.Getter); ok {
		if _, ok := g.Get().(string); ok {
			return strconv.Quote(f.DefValue)
		}
	}
	return f.DefValue
}

// UseBuildInfo sets [Version], [Commit] and [Date] from the build info in the binary,
// the only place where go install records them.
func UseBuildInfo() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	Version = cmp.Or(info.Main.Version, Version)
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			Commit = s.Value
		case "vcs.time":
			Date = s.Value
		}
	}
}

// printVersion prints the version of Toki and Go to w. With full it adds the
// build information, including the module dependencies.
func printVersion(w io.Writer, full bool) {
	_, _ = fmt.Fprintf(w, "Toki %s\n", Version)
	if Commit != "" {
		_, _ = fmt.Fprintf(w, "commit: %s\n", Commit)
	}
	if Date != "" {
		_, _ = fmt.Fprintf(w, "built:  %s\n", Date)
	}
	_, _ = fmt.Fprintf(w, "go:     %s %s/%s\n",
		runtime.Version(), runtime.GOOS, runtime.GOARCH)
	if !full {
		return
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		_, _ = fmt.Fprintf(w, "\n%s", info)
	}
}

// releaseVersion returns the release of this build, as "v1.2.3",
// or "" for a build that isn't a release, such as one from a pseudo-version.
func releaseVersion() string {
	if !semver.IsValid(Version) || semver.Build(Version) != "" ||
		module.IsPseudoVersion(Version) {
		return ""
	}
	return Version
}
