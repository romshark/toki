package icu

import (
	"fmt"
	"slices"
	"strings"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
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

// Problem is a plural or select argument of an ICU message that lacks options
// its locale needs, or that has a select option that isn't allowed.
type Problem struct {
	// Arg is the name of the argument.
	Arg string
	// Missing lists the options the argument lacks. It's empty when Invalid is set.
	Missing []string
	// Invalid is the select option that isn't allowed.
	Invalid string
}

// String describes p in English.
func (p Problem) String() string {
	if p.Invalid != "" {
		return fmt.Sprintf("Argument %q: invalid select option %q", p.Arg, p.Invalid)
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
	for err := range icumsg.Errors(locale, raw, tokens, selectOptions) {
		switch err := err.(type) {
		case icumsg.ErrorPluralMissingOption:
			problems = append(problems, Problem{
				Arg:     tokens[err.TokenIndex+1].String(raw, tokens),
				Missing: slices.Collect(err.MissingOptions()),
			})
		case icumsg.ErrorSelectMissingOption:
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
