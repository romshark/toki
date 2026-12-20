// Package strfmt provides text formatting helpers for templates.
package strfmt

import "strings"

// jsEscaper escapes what would end a JavaScript string in single quotes.
var jsEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`)

// SingleQuote returns s as a JavaScript string in single quotes.
func SingleQuote(s string) string {
	return "'" + jsEscaper.Replace(s) + "'"
}

// Bool returns "true" or "false".
func Bool(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
