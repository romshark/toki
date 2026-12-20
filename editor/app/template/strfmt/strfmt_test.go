package strfmt_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/editor/app/template/strfmt"
)

func TestSingleQuote(t *testing.T) {
	for s, expect := range map[string]string{
		"":              `''`,
		"dark":          `'dark'`,
		`x'+alert(1)+'`: `'x\'+alert(1)+\''`,
		`a\'`:           `'a\\\''`,
		"a\r\nb":        `'a\r\nb'`,
	} {
		require.Equal(t, expect, strfmt.SingleQuote(s), "%q", s)
	}
}
