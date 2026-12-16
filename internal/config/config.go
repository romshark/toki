package config

import (
	"errors"
	"flag"
	"fmt"

	"github.com/romshark/cldr/locale"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/icu"
)

// DefaultBundlePkgPath is the bundle package path that the flag -b defaults to.
const DefaultBundlePkgPath = "tokibundle"

// BundlePkgFlag defines the flag -b, the path of the bundle package relative to
// the module, on fs and describes it in the language of tr.
func BundlePkgFlag(tr toki.Reader, fs *flag.FlagSet) *string {
	// The usage of a flag.
	return fs.String("b", DefaultBundlePkgPath, tr.String(
		"path to generated Go bundle package relative to the module"))
}

type ConfigGenerate struct {
	JSON            bool
	Stat            bool // Whether to print the summary.
	QuietMode       bool
	VerboseMode     bool
	BundlePkgPath   string
	RequireComplete bool
}

var ErrLocaleNotBCP47 = errors.New("must be a valid non-und BCP 47 locale")

// LocaleFlagError is the error of a flag whose value isn't a valid non-und
// BCP 47 locale. It is [ErrLocaleNotBCP47].
type LocaleFlagError struct {
	Flag  string // The name of the flag, as l.
	Value string
	Err   error // Why Value doesn't parse, nil for und.
}

func (e *LocaleFlagError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("argument %s=%q: %v: is und",
			e.Flag, e.Value, ErrLocaleNotBCP47)
	}
	return fmt.Sprintf("argument %s=%q: %v: %v",
		e.Flag, e.Value, ErrLocaleNotBCP47, e.Err)
}

func (e *LocaleFlagError) Unwrap() []error {
	if e.Err == nil {
		return []error{ErrLocaleNotBCP47}
	}
	return []error{ErrLocaleNotBCP47, e.Err}
}

// ParseLocaleFlag parses value, the value of the flag name, as a non-und
// BCP 47 locale.
func ParseLocaleFlag(name, value string) (locale.Tag, error) {
	t, err := icu.ParseLocale(value)
	if err != nil {
		return t, &LocaleFlagError{Flag: name, Value: value, Err: err}
	}
	if t == locale.Root {
		return t, &LocaleFlagError{Flag: name, Value: value}
	}
	return t, nil
}

// ParseCLIArgsGenerate defines the flags of the commands "generate" and "lint"
// on cli, describing them in the language of tr, and parses args with it.
func ParseCLIArgsGenerate(
	tr toki.Reader, cli *flag.FlagSet, args []string,
) (*ConfigGenerate, error) {
	c := &ConfigGenerate{}
	// The usage of a flag.
	cli.BoolVar(&c.JSON, "json", false, tr.String("enables JSON output"))
	// The usage of a flag.
	cli.BoolVar(&c.Stat, "stat", false, tr.String(
		"prints the summary of the TIKs and catalogs"))
	// The usage of a flag.
	cli.BoolVar(&c.QuietMode, "q", false, tr.String("logs only errors"))
	// The usage of a flag.
	cli.BoolVar(&c.VerboseMode, "v", false, tr.String("enables verbose console logging"))
	bundlePkg := BundlePkgFlag(tr, cli)
	// The usage of a flag.
	cli.BoolVar(&c.RequireComplete, "require-complete", false, tr.String(
		"fails the command if any active catalog has a completeness < 1.0 (under 100%)"))

	if err := cli.Parse(args); err != nil {
		return nil, fmt.Errorf("parsing: %w", err)
	}
	c.BundlePkgPath = *bundlePkg
	return c, nil
}
