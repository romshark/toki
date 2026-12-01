package icu

import (
	"errors"
	"fmt"
	"iter"
	"strconv"
	"strings"

	"github.com/romshark/icumsg"
)

var ErrUnsupportedArgName = errors.New("unsupported argument name")

// ArgName is the name of an argument of an ICU message that Toki writes for a
// TIK: var<index>, or var<index>_gender for the gender of a {name}.
type ArgName struct {
	Index  int
	Gender bool
}

// ParseArgName parses s as an [ArgName].
func ParseArgName(s string) (ArgName, error) {
	if len(s) < len("var0") || !strings.HasPrefix(s, "var") {
		return ArgName{}, fmt.Errorf("%w: %q", ErrUnsupportedArgName, s)
	}
	gender := strings.HasSuffix(s, "_gender")

	digits := s[len("var"):]
	end := 0
	for end < len(digits) && digits[end] >= '0' && digits[end] <= '9' {
		end++
	}

	v, err := strconv.ParseUint(digits[:end], 10, 32)
	if err != nil {
		return ArgName{}, err
	}
	return ArgName{Index: int(v), Gender: gender}, nil
}

// IsArgType reports whether t is the type of an argument, as number.
func IsArgType(t icumsg.TokenType) bool {
	return t >= icumsg.TokenTypeArgTypeNumber && t <= icumsg.TokenTypeArgTypeDuration
}

// IsArgStyle reports whether t is the style of an argument, as integer.
func IsArgStyle(t icumsg.TokenType) bool {
	return t >= icumsg.TokenTypeArgStyleShort && t <= icumsg.TokenTypeArgStyleSkeleton
}

// LiteralParts yields the text of raw, the source of an ICU literal token.
// Like icumsg, it follows ICU's DOUBLE_OPTIONAL apostrophe mode: a doubled
// apostrophe is a literal apostrophe, and a single apostrophe starts quoted text
// only before a syntax character (see startsQuote). Quoted text ends at the next
// single apostrophe. Any other apostrophe is literal.
// pluralStyle must be true only in plural and selectordinal options,
// where each unquoted '#' yields "", true.
func LiteralParts(raw string, pluralStyle bool) iter.Seq2[string, bool] {
	return func(yield func(string, bool) bool) {
		var b strings.Builder
		inQuote := false
		for i := 0; i < len(raw); i++ {
			c := raw[i]
			switch {
			case c == '\'' && i+1 < len(raw) && raw[i+1] == '\'':
				i++ // Write one of the two apostrophes.
			case c == '\'' && inQuote:
				inQuote = false
				continue
			case c == '\'' && i+1 < len(raw) && startsQuote(raw[i+1], pluralStyle):
				inQuote = true
				continue
			case c == '#' && pluralStyle && !inQuote:
				if b.Len() > 0 {
					if !yield(b.String(), false) {
						return
					}
					b.Reset()
				}
				if !yield("", true) {
					return
				}
				continue
			}
			b.WriteByte(c)
		}
		if b.Len() > 0 {
			yield(b.String(), false)
		}
	}
}

// startsQuote reports whether an apostrophe before c starts quoted text.
// '#' is a syntax character only in plural and selectordinal options.
func startsQuote(c byte, pluralStyle bool) bool {
	return c == '{' || c == '}' || (pluralStyle && c == '#')
}

// UnescapeLiteral returns the text of raw, the source of an ICU literal token
// outside of plural and selectordinal options.
func UnescapeLiteral(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for s := range LiteralParts(raw, false) {
		b.WriteString(s)
	}
	return b.String()
}
