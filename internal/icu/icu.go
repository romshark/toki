package icu

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/cldr/plural"
	"github.com/romshark/icumsg"
	tik "github.com/romshark/tik/tik-go"
)

// ParseLocale returns the locale of the BCP 47 language tag s.
// Unlike [locale.Parse], it rejects subtags that CLDR doesn't know, as xx.
func ParseLocale(s string) (locale.Tag, error) {
	t, err := locale.Parse(s)
	if err != nil {
		return locale.Root, err
	}
	if err := t.Validate(); err != nil {
		return locale.Root, err
	}
	return t, nil
}

// Welsh has every plural category, cardinal and ordinal.
var everyPluralCategory = locale.MustParse("cy")

// Tokenize is [icumsg.Tokenizer.Tokenize], but accepts plural options
// that locale doesn't have, for [Analyze] to report.
// Its errors are [*SyntaxError]s.
func Tokenize(
	t *icumsg.Tokenizer, locale locale.Tag, buffer []icumsg.Token, s string,
) ([]icumsg.Token, error) {
	tokens, err := t.Tokenize(locale, buffer, s)
	if errors.Is(err, icumsg.ErrUnsupportedPluralRule) {
		// The locale only decides which options pass.
		tokens, err = t.Tokenize(everyPluralCategory, buffer, s)
	}
	if err != nil {
		return nil, &SyntaxError{Index: t.Pos(), Err: err}
	}
	return tokens, nil
}

// SyntaxError is the error of an ICU message that doesn't tokenize.
type SyntaxError struct {
	Index int // Byte offset in the message, from [icumsg.Tokenizer.Pos].
	Err   error
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("invalid ICU message at index %d: %v", e.Index, e.Err)
}

func (e *SyntaxError) Unwrap() error { return e.Err }

// Problem is a plural or select argument of an ICU message that lacks options
// its locale needs, or that has an option that isn't allowed.
type Problem struct {
	// Arg is the name of the argument.
	Arg string
	// Missing lists the options the argument lacks. It's empty when Invalid is set.
	Missing []string
	// Invalid is an option that the argument or the locale doesn't allow.
	Invalid string
}

// String describes p in English.
func (p Problem) String() string {
	if p.Invalid != "" {
		return fmt.Sprintf("Argument %q: invalid option %q", p.Arg, p.Invalid)
	}
	return fmt.Sprintf("Argument %q is missing options [%s]",
		p.Arg, strings.Join(p.Missing, ","))
}

// Analyze returns the problems of the ICU message raw,
// which tokens holds the tokens of, in locale.
func Analyze(
	locale locale.Tag, raw string, tokens []icumsg.Token,
	selectOptions icumsg.SelectOptions,
) (problems []Problem) {
	cardinal, ordinal := plural.LocaleCategories(locale)
	for i, t := range tokens {
		rules := cardinal
		switch t.Type {
		case icumsg.TokenTypePlural:
		case icumsg.TokenTypeSelectOrdinal:
			rules = ordinal
		default:
			continue
		}
		for o := range icumsg.Options(tokens, i) {
			if name, ok := pluralOptionName(tokens[o].Type, rules); !ok {
				problems = append(problems, Problem{
					Arg: tokens[i+1].String(raw, tokens), Invalid: name,
				})
			}
		}
	}
	for err := range icumsg.Errors(locale, raw, tokens, selectOptions) {
		switch err := err.(type) {
		case icumsg.ErrorPluralMissingOption:
			// An extra option, reported above, fails this check too.
			missing := slices.Collect(err.MissingOptions())
			if missing == nil {
				continue
			}
			problems = append(problems, Problem{
				Arg:     tokens[err.TokenIndex+1].String(raw, tokens),
				Missing: missing,
			})
		case icumsg.ErrorSelectMissingOption:
			if isNameOfAnyGender(raw, tokens, err.TokenIndex) {
				continue
			}
			problems = append(problems, Problem{
				Arg:     tokens[err.TokenIndex+1].String(raw, tokens),
				Missing: slices.Collect(err.MissingOptions()),
			})
		case icumsg.ErrorSelectInvalidOption:
			problems = append(problems, Problem{
				Arg: tokens[err.TokenIndexArgument+1].String(raw, tokens),
				// The name follows the option.
				Invalid: tokens[err.TokenIndexOption+1].String(raw, tokens),
			})
		}
	}
	return problems
}

// isNameOfAnyGender reports whether the select at tokens[i] only writes a name,
// as {var0_gender, select, other {{var0}}}. Such a select, which a TIK gives
// for a {name}, reads the same for every gender.
func isNameOfAnyGender(raw string, tokens []icumsg.Token, i int) bool {
	name, ok := strings.CutSuffix(tokens[i+1].String(raw, tokens), "_gender")
	return ok && tokens[i].IndexEnd == i+6 &&
		tokens[i+2].Type == icumsg.TokenTypeOptionOther &&
		tokens[i+3].Type == icumsg.TokenTypeSimpleArg &&
		tokens[i+4].String(raw, tokens) == name
}

// pluralOptionName returns the name of option type t and whether rules allow it.
func pluralOptionName(t icumsg.TokenType, rules plural.Categories) (string, bool) {
	switch t {
	case icumsg.TokenTypeOptionZero:
		return "zero", rules.Zero
	case icumsg.TokenTypeOptionOne:
		return "one", rules.One
	case icumsg.TokenTypeOptionTwo:
		return "two", rules.Two
	case icumsg.TokenTypeOptionFew:
		return "few", rules.Few
	case icumsg.TokenTypeOptionMany:
		return "many", rules.Many
	}
	return "", true
}

// Arg is an argument of an ICU message with the type and style the message
// gives it, as {var0, number, integer}.
type Arg struct {
	Name  string // As var0.
	Type  string // As number or plural, "" for none.
	Style string // As integer or short, "" for none.
}

// String returns a in ICU syntax,
// with ... for the options of a plural, selectordinal or select.
func (a Arg) String() string {
	var b strings.Builder
	b.WriteByte('{')
	b.WriteString(a.Name)
	for _, s := range []string{a.Type, a.Style} {
		if s != "" {
			b.WriteString(", ")
			b.WriteString(s)
		}
	}
	switch a.Type {
	case "plural", "selectordinal", "select":
		b.WriteString(", ...")
	}
	b.WriteByte('}')
	return b.String()
}

// Args returns the distinct arguments of the ICU message raw with tokens,
// in order of first use.
func Args(raw string, tokens []icumsg.Token) (args []Arg) {
	for i, t := range tokens {
		var a Arg
		switch t.Type {
		case icumsg.TokenTypeSimpleArg:
			if i+2 < len(tokens) && isArgType(tokens[i+2].Type) {
				a.Type = tokens[i+2].String(raw, tokens)
				if i+3 < len(tokens) && isArgStyle(tokens[i+3].Type) {
					a.Style = tokens[i+3].String(raw, tokens)
				}
			}
		case icumsg.TokenTypePlural:
			a.Type = "plural"
		case icumsg.TokenTypeSelectOrdinal:
			a.Type = "selectordinal"
		case icumsg.TokenTypeSelect:
			a.Type = "select"
		default:
			continue
		}
		a.Name = tokens[i+1].String(raw, tokens) // The name follows the argument.
		if !slices.Contains(args, a) {
			args = append(args, a)
		}
	}
	return args
}

// Signature is the arguments of the messages of a TIK.
type Signature struct {
	// Those of the ICU message of the TIK, which every message uses,
	// without the select on the gender of a {name}.
	Args []Arg
	// Those a message may add: a {varN, select, ...} for each {varN} of
	// a {text} or {name} placeholder, a {varN_gender, select, ...}
	// for each {name}, and a {varN, selectordinal, ...} for each {ordinal},
	// which writes the ordinal for a gender or case.
	Optional []Arg
}

// TIKSignature returns the signature of the messages of t,
// whose ICU message tr writes.
func TIKSignature(tr *tik.ICUTranslator, t tik.TIK) (Signature, error) {
	raw := tr.TIK2ICU(t)
	var tokenizer icumsg.Tokenizer
	tokens, err := tokenizer.Tokenize(locale.Root, nil, raw)
	if err != nil {
		return Signature{}, fmt.Errorf("ICU message %q of TIK %q: %w", raw, t.Raw, err)
	}
	s := Signature{Args: Args(raw, tokens)}
	for _, a := range s.Args {
		switch a.Type {
		case "":
			s.Optional = append(s.Optional, Arg{Name: a.Name, Type: "select"})
		case "ordinal":
			s.Optional = append(s.Optional, Arg{Name: a.Name, Type: "selectordinal"})
		}
	}
	for i, p := range t.Placeholders() {
		if p.Type == tik.TokenTypeTextWithGender {
			gender := Arg{Name: fmt.Sprintf("var%d_gender", i), Type: "select"}
			s.Args = slices.DeleteFunc(s.Args, func(a Arg) bool { return a == gender })
			s.Optional = append(s.Optional, gender)
		}
	}
	return s, nil
}

// ArgProblem is an argument that a message uses but mustn't, or lacks.
type ArgProblem struct {
	Arg     Arg
	Missing bool  // The message lacks Arg. Otherwise it mustn't use it.
	Allowed []Arg // The arguments the message may use, when it mustn't use Arg.
}

// Check returns the problems of args, the arguments of a message of s.
func (s Signature) Check(args []Arg) (problems []ArgProblem) {
	var allowed []Arg
	for _, a := range args {
		if slices.Contains(s.Args, a) || slices.Contains(s.Optional, a) {
			continue
		}
		if allowed == nil {
			allowed = slices.Concat(s.Args, s.Optional)
		}
		problems = append(problems, ArgProblem{Arg: a, Allowed: allowed})
	}
	// An argument with another type or style is already a problem.
	// A select on the gender of a name, as for a pronoun, uses the name too.
	for _, r := range s.Args {
		if !slices.ContainsFunc(args, func(a Arg) bool {
			return a.Name == r.Name || a.Name == r.Name+"_gender"
		}) {
			problems = append(problems, ArgProblem{Arg: r, Missing: true})
		}
	}
	return problems
}

func isArgType(t icumsg.TokenType) bool {
	return t >= icumsg.TokenTypeArgTypeNumber && t <= icumsg.TokenTypeArgTypeDuration
}

func isArgStyle(t icumsg.TokenType) bool {
	return t >= icumsg.TokenTypeArgStyleShort && t <= icumsg.TokenTypeArgStyleSkeleton
}

// AnalysisReport describes each problem that Analyze returns in English.
func AnalysisReport(
	locale locale.Tag, raw string, tokens []icumsg.Token,
	selectOptions icumsg.SelectOptions,
) (report []string) {
	for _, p := range Analyze(locale, raw, tokens, selectOptions) {
		report = append(report, p.String())
	}
	return report
}
