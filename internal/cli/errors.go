package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/romshark/toki"
	"github.com/romshark/toki/internal/config"
	"github.com/romshark/toki/internal/icu"
)

// UnknownCommandError is the error of a command that toki doesn't have.
// It's [ErrUnknownCommand].
type UnknownCommandError struct{ Command string }

func (e *UnknownCommandError) Error() string {
	return fmt.Sprintf("%v %q, run 'toki help' for a list of commands",
		ErrUnknownCommand, e.Command)
}

func (*UnknownCommandError) Is(target error) bool { return target == ErrUnknownCommand }

// BundleCorruptError is the error of a bundle with messages of the default locale
// that disagree with their TIK. It is [ErrBundleCorrupt].
type BundleCorruptError struct{ Corrupt int64 }

func (e *BundleCorruptError) Error() string {
	return fmt.Sprintf("%v (%d messages)",
		ErrBundleCorrupt, e.Corrupt)
}

func (*BundleCorruptError) Is(target error) bool { return target == ErrBundleCorrupt }

// LocaleMismatchError is the error of a flag -l that differs from the
// default locale of the bundle.
type LocaleMismatchError struct {
	Flag, Bundle string // The locales of the flag and of the bundle.
	BundlePkg    string // The path of the bundle package.
}

func (e *LocaleMismatchError) Error() string {
	return fmt.Sprintf("parameter -l (%q) must either match "+
		"DefaultLocale (%q) in package %q or not be set at all",
		e.Flag, e.Bundle, e.BundlePkg)
}

// NoCatalogError is the error of a flag -locale that names a locale without a catalog.
type NoCatalogError struct{ Locale string }

func (e *NoCatalogError) Error() string {
	return fmt.Sprintf("no catalog for locale %q", e.Locale)
}

// NoDomainError is the error of a flag -domain that names no domain of the module.
type NoDomainError struct{ Domain string }

func (e *NoDomainError) Error() string { return fmt.Sprintf("no domain %q", e.Domain) }

// ChoiceFlagError is the error of a flag whose comma-separated value
// holds an item that the flag doesn't accept.
type ChoiceFlagError struct {
	Flag    string // The name of the flag, as status.
	Value   string
	Choice  string   // The rejected item of Value.
	Choices []string // The accepted items.
}

func (e *ChoiceFlagError) Error() string {
	return fmt.Sprintf("argument %s=%q: %q is not one of %s",
		e.Flag, e.Value, e.Choice, strings.Join(e.Choices, ", "))
}

// FlagConflictError is the error of 2 flags that exclude each other.
type FlagConflictError struct {
	Flags [2]string // The names of the flags, as format and json.
}

func (e *FlagConflictError) Error() string {
	return fmt.Sprintf("flags -%s and -%s exclude each other", e.Flags[0], e.Flags[1])
}

// FlagRequiresError is the error of a flag that works only with another one.
type FlagRequiresError struct {
	Flag, Required string // The names of the flags, as locale and drafts.
}

func (e *FlagRequiresError) Error() string {
	return fmt.Sprintf("flag -%s requires -%s", e.Flag, e.Required)
}

// OutsideModuleError is the error of a flag -path that names a file
// or directory outside the module.
type OutsideModuleError struct{ Path string }

func (e *OutsideModuleError) Error() string {
	return fmt.Sprintf("argument path=%q: outside the module", e.Path)
}

// FlagValueError is the error of a flag value that another package rejects,
// with Err in English.
type FlagValueError struct {
	Flag  string // The name of the flag, as match.
	Value string
	Err   error // As an error of [regexp.Compile].
}

func (e *FlagValueError) Error() string {
	return fmt.Sprintf("argument %s=%q: %v", e.Flag, e.Value, e.Err)
}

func (e *FlagValueError) Unwrap() error { return e.Err }

// UnexpectedArgError is the error of a command line argument the command doesn't take.
type UnexpectedArgError struct{ Arg string }

func (e *UnexpectedArgError) Error() string {
	return fmt.Sprintf("unexpected argument %q", e.Arg)
}

// Errors of the input of toki apply.
var (
	ErrNoMessages    = errors.New("the input has no messages")
	ErrTrailingInput = errors.New("the input continues after the JSON object")
)

// Why toki apply and toki draft reject a message, besides [NoCatalogError]
// and the error types that follow.
var (
	ErrEmptyMessage      = errors.New("empty message")
	ErrDuplicateMessage  = errors.New("message given more than once")
	ErrDeterminedMessage = errors.New(
		"the TIK fully determines this message, change the TIK in the source code")
	// Only of toki draft.
	ErrOtherDraft = errors.New("the message has another draft")
)

// NoMessageError is the error of an ID that no TIK of the module has.
type NoMessageError struct{ ID string }

func (e *NoMessageError) Error() string { return fmt.Sprintf("no message %q", e.ID) }

// ArgError is the error of a message with an argument that its TIK doesn't give,
// or without one that it does.
type ArgError struct{ icu.ArgProblem }

func (e *ArgError) Error() string {
	switch {
	case e.Missing:
		return fmt.Sprintf("missing argument %s", e.Arg)
	case len(e.Allowed) == 0:
		return fmt.Sprintf("unknown argument %s, the message takes none", e.Arg)
	}
	return fmt.Sprintf("unknown argument %s, use %s", e.Arg, joinArgs(e.Allowed))
}

// joinArgs joins args with commas: {var0}, {var1, number}.
func joinArgs(args []icu.Arg) string {
	var b strings.Builder
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.String())
	}
	return b.String()
}

// OptionError is the error of a plural or select argument that lacks options
// its locale needs, or has one it mustn't.
type OptionError struct{ icu.Problem }

func (e *OptionError) Error() string {
	switch {
	case e.Invalid != "":
		return fmt.Sprintf("argument %s: invalid option %q", e.Arg, e.Invalid)
	case len(e.Missing) == 1:
		return fmt.Sprintf("argument %s: missing option %q", e.Arg, e.Missing[0])
	}
	return fmt.Sprintf("argument %s: missing options %s", e.Arg, quoteList(e.Missing))
}

// quoteList quotes items and joins them with commas: "few", "many".
func quoteList(items []string) string {
	var b strings.Builder
	for i, item := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Quote(item))
	}
	return b.String()
}

// RejectedError is the error of toki apply and toki draft when they reject
// messages. They still write the others.
type RejectedError struct{ Rejected int }

func (e *RejectedError) Error() string {
	if e.Rejected == 1 {
		return "rejected 1 message"
	}
	return fmt.Sprintf("rejected %d messages", e.Rejected)
}

// errorText describes err in the language of tr. It translates the errors
// of the command line, and leaves the details that the errors of other
// layers add in English.
func errorText(tr toki.Reader, err error) string {
	var (
		unknownCommand *UnknownCommandError
		bundleCorrupt  *BundleCorruptError
		localeMismatch *LocaleMismatchError
		localeFlag     *config.LocaleFlagError
		noCatalog      *NoCatalogError
		noDomain       *NoDomainError
		choiceFlag     *ChoiceFlagError
		flagValue      *FlagValueError
		outsideModule  *OutsideModuleError
		flagConflict   *FlagConflictError
		flagRequires   *FlagRequiresError
		unexpectedArg  *UnexpectedArgError
		noMessage      *NoMessageError
		icuSyntax      *icu.SyntaxError
		arg            *ArgError
		option         *OptionError
		rejected       *RejectedError
	)
	if detail, ok := wrapped(err, ErrReadingMessages); ok {
		// Error of toki apply. The placeholder is the reason,
		// as a JSON syntax error, which may be in English.
		return tr.String("reading the messages: {text}", errorText(tr, detail))
	}
	if detail, ok := wrapped(err, ErrInvalidCLIArgs); ok {
		// The placeholder is the error of the arguments, in English unless
		// it's one of the errors this domain translates.
		return tr.String("invalid arguments: {text}", errorText(tr, detail))
	}
	if detail, ok := wrapped(err, ErrAnalyzingSource); ok {
		// The placeholder is the error of the analysis in English.
		return tr.String("analyzing sources: {text}", detail.Error())
	}
	switch {
	case errors.As(err, &unknownCommand):
		// The placeholder is the command that toki doesn't have.
		// Keep toki help, a command.
		return tr.String(
			"unknown command \"{text}\", run 'toki help' for a list of commands",
			unknownCommand.Command)
	case errors.As(err, &bundleCorrupt):
		// Keep toki repair, a command.
		return tr.String(
			"bundle contains corrupt messages of the default locale: "+
				"run `toki repair` ({# messages})", bundleCorrupt.Corrupt)
	case errors.As(err, &localeMismatch):
		// Keep -l, a flag, and DefaultLocale, a Go constant. The placeholders
		// are the locale of the flag, the default locale of the bundle and the
		// path of the bundle package.
		return tr.String("parameter -l (\"{text}\") must either match "+
			"DefaultLocale (\"{text}\") in package \"{text}\" or not be set at all",
			localeMismatch.Flag, localeMismatch.Bundle, localeMismatch.BundlePkg)
	case errors.As(err, &localeFlag):
		if localeFlag.Err == nil {
			// The placeholders are a flag, as l, and its value.
			// Keep BCP 47 and "und", the undetermined locale.
			return tr.String("argument {text}=\"{text}\": "+
				"must be a valid non-und BCP 47 locale: is und",
				localeFlag.Flag, localeFlag.Value)
		}
		// The placeholders are a flag, as l, its value and the error of
		// parsing it in English. Keep BCP 47 and "und", the undetermined locale.
		return tr.String("argument {text}=\"{text}\": "+
			"must be a valid non-und BCP 47 locale: {text}",
			localeFlag.Flag, localeFlag.Value, localeFlag.Err.Error())
	case errors.Is(err, ErrMissingLocaleParam):
		// Keep BCP 47, "und", the undetermined locale, and 'l', a flag.
		return tr.String("please provide a valid non-und BCP 47 locale for the default " +
			"language of your original code base using the 'l' parameter")
	case errors.Is(err, ErrSourceErrors):
		return tr.String("source code contains errors")
	case errors.Is(err, ErrBundleIncomplete):
		return tr.String("bundle contains incomplete catalogs")
	case errors.Is(err, ErrInvalidMessages):
		// Error of toki generate and toki lint after the log listed the messages.
		return tr.String("catalogs contain invalid messages")
	case errors.Is(err, ErrBundleOutdated):
		// Keep toki generate, a command.
		return tr.String("bundle is out of date: run `toki generate`")
	case errors.Is(err, ErrNoBundle):
		// Keep toki init -l <locale>, a command.
		return tr.String("bundle not found: run `toki init -l <locale>`")
	case errors.Is(err, ErrNoLocales):
		// Error of toki add without the locales to add.
		return tr.String("no locales given")
	case errors.Is(err, ErrNoModule):
		// Error of toki outside a Go module. Keep go.mod, the name of a file.
		return tr.String(
			"go.mod not found in the current directory or any parent directory")
	case errors.As(err, &choiceFlag):
		// The placeholders are a flag, as status, its value, the item of the value
		// that the flag doesn't accept and the items it accepts, as "blank,
		// incomplete, complete", which stay as they are.
		return tr.String("argument {text}=\"{text}\": \"{text}\" is not one of {text}",
			choiceFlag.Flag, choiceFlag.Value, choiceFlag.Choice,
			strings.Join(choiceFlag.Choices, ", "))
	case errors.As(err, &outsideModule):
		// The placeholder is a file or directory, as ../app. Keep path, a flag.
		return tr.String("argument path=\"{text}\": outside the module",
			outsideModule.Path)
	case errors.As(err, &flagValue):
		// The placeholders are a flag, as match, its value and why the value
		// doesn't work in English, as an error of parsing a regular expression.
		return tr.String("argument {text}=\"{text}\": {text}",
			flagValue.Flag, flagValue.Value, flagValue.Err.Error())
	case errors.As(err, &flagConflict):
		// The placeholders are the names of 2 flags, as format and json.
		return tr.String("flags -{text} and -{text} exclude each other",
			flagConflict.Flags[0], flagConflict.Flags[1])
	case errors.As(err, &flagRequires):
		// The placeholders are the names of 2 flags, as locale and drafts.
		// The first works only with the second.
		return tr.String("flag -{text} requires -{text}",
			flagRequires.Flag, flagRequires.Required)
	case errors.As(err, &noCatalog):
		// The placeholder is a locale, as pt-BR.
		return tr.String("no catalog for locale \"{text}\"", noCatalog.Locale)
	case errors.As(err, &noDomain):
		// The placeholder is the name of a domain, as toki.cli.
		return tr.String("no domain \"{text}\"", noDomain.Domain)
	case errors.As(err, &unexpectedArg):
		// The placeholder is a command line argument that the command doesn't take.
		return tr.String("unexpected argument \"{text}\"", unexpectedArg.Arg)
	case errors.Is(err, ErrNoMessages):
		// Error of toki apply.
		return tr.String("the input has no messages")
	case errors.Is(err, ErrTrailingInput):
		// Error of toki apply, as for 2 JSON objects one after the other.
		return tr.String("the input continues after the JSON object")
	case errors.Is(err, ErrEmptyMessage):
		// Why toki apply rejects a message.
		return tr.String("empty message")
	case errors.Is(err, ErrDuplicateMessage):
		// Why toki apply rejects a message: the input has it twice.
		return tr.String("message given more than once")
	case errors.Is(err, ErrDeterminedMessage):
		// Why toki apply rejects a change to a message of the default locale,
		// as one of a TIK without plurals.
		return tr.String("the TIK fully determines this message, " +
			"change the TIK in the source code")
	case errors.Is(err, ErrOtherDraft):
		// Why toki draft rejects a translation: the catalog holds a different
		// draft of the message, which a person or AI agent wrote and nobody
		// applied or discarded yet.
		return tr.String("the message has another draft")
	case errors.As(err, &noMessage):
		// Why toki apply rejects a message, or toki list -id fails.
		// The placeholder is an ID, as msgbe2fefc496f64dfb.
		return tr.String("no message \"{text}\"", noMessage.ID)
	case errors.As(err, &icuSyntax):
		// Why a message is invalid. The placeholders are a byte offset
		// and the error in English, as "unexpected token".
		return tr.String("invalid ICU message at index {integer}: {text}",
			icuSyntax.Index, icuSyntax.Err.Error())
	case errors.As(err, &arg):
		return argErrorText(tr, arg)
	case errors.As(err, &option):
		return optionErrorText(tr, option)
	case errors.As(err, &rejected):
		// Error of toki apply and toki draft. They wrote the other messages.
		return tr.String("rejected {# messages}", rejected.Rejected)
	}
	return err.Error()
}

// argErrorText describes err in the language of tr.
func argErrorText(tr toki.Reader, err *ArgError) string {
	switch {
	case err.Missing:
		// Why toki apply rejects a translation, and toki lint a message.
		// The placeholder is the argument it leaves out, as {var0}.
		return tr.String("missing argument {text}", err.Arg.String())
	case len(err.Allowed) == 0:
		// Why toki apply rejects a translation, and toki lint a message.
		// The placeholder is an argument that its TIK doesn't give, as {var5}.
		return tr.String("unknown argument {text}, the message takes none",
			err.Arg.String())
	}
	// Why toki apply rejects a translation, and toki lint a message.
	// The placeholders are an argument that its TIK doesn't give, as {var5},
	// and those to use, as {var0}, {var1}.
	return tr.String("unknown argument {text}, use {text}",
		err.Arg.String(), joinArgs(err.Allowed))
}

// optionErrorText describes err in the language of tr.
func optionErrorText(tr toki.Reader, err *OptionError) string {
	switch {
	case err.Invalid != "":
		// Why toki apply rejects a translation. The placeholders are an argument,
		// as var0_gender, and the option in quotes, as "neutral".
		return tr.String("argument {text}: invalid option {text}",
			err.Arg, strconv.Quote(err.Invalid))
	case len(err.Missing) == 1:
		// Why toki apply rejects a translation. The placeholders are an argument,
		// as var0, and the option its language needs in quotes, as "one".
		return tr.String("argument {text}: missing option {text}",
			err.Arg, strconv.Quote(err.Missing[0]))
	}
	// Why toki apply rejects a translation. The placeholders are an argument,
	// as var0, and the options its language needs in quotes, as "few", "many".
	return tr.String("argument {text}: missing options {text}",
		err.Arg, quoteList(err.Missing))
}

// wrapped returns the error that err, an error from
// fmt.Errorf("%w: %w", sentinel, other), wraps besides sentinel,
// and false when err isn't one.
func wrapped(err, sentinel error) (error, bool) {
	u, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return nil, false
	}
	if errs := u.Unwrap(); len(errs) == 2 && errs[0] == sentinel {
		return errs[1], true
	}
	return nil, false
}
