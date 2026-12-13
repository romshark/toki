package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPrintFormatQuote makes sure :q keeps a message of several lines
// on the line of its message.
func TestPrintFormatQuote(t *testing.T) {
	format, err := parseFormat("{id} {text:q} | {text}")
	require.NoError(t, err)
	var b strings.Builder
	printFormat(&b, messageList{Messages: []listMessage{
		{ID: "msg1", Source: "Line 1\n\"Line 2\""},
	}}, format, false)
	require.Equal(t, `msg1 "Line 1\n\"Line 2\"" | Line 1
"Line 2"
`, b.String())
}
