package cli

import (
	"go/token"
	"testing"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
)

// enMessage tokenizes icu as an en message.
func enMessage(tb testing.TB, icu string) arb.Message {
	tb.Helper()
	var tokenizer icumsg.Tokenizer
	tokens, err := tokenizer.Tokenize(locale.MustParse("en"), nil, icu)
	require.NoError(tb, err)
	return arb.Message{ICUMessage: icu, ICUMessageTokens: tokens}
}

func TestSourceText(t *testing.T) {
	for _, tt := range []struct{ icu, expect string }{
		{"Saved", "Saved"},
		{"Hello {var0}!", "Hello !"},
		{"It''s {var0, number}.", "It''s ."},
	} {
		require.Equal(t, tt.expect, sourceText(enMessage(t, tt.icu)), tt.icu)
	}

	// Options that the default locale adds to a TIK's message don't count.
	for _, tt := range []struct{ tik, completed string }{
		{
			"{var0, plural, other {# files}} copied.",
			"{var0, plural, =0 {No files} one {# file} other {# files}} copied.",
		},
		{
			"You're {var0, selectordinal, other {#th}}.",
			"You're {var0, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}.",
		},
		{
			"{var0, plural, other {# files in {var1, plural, other {# folders}}}}",
			"{var0, plural, one {# file in {var1, plural, one {# folder} " +
				"other {# folders}}} other {# files in {var1, plural, one {# folder} " +
				"other {# folders}}}}",
		},
	} {
		require.Equal(t, sourceText(enMessage(t, tt.tik)),
			sourceText(enMessage(t, tt.completed)), tt.completed)
	}
}

func TestSimilarity(t *testing.T) {
	var m textMatcher
	for _, tt := range []struct {
		a, b   string
		expect float64
	}{
		{"", "", 1},
		{"Saved", "Saved", 1},
		{"Couldn't conect to ", "Couldn't connect to ", 0.95},
		{"Delete file", "Delete folder", 1 - 3.0/13},
		{"Cancel", "Cancel order", 0.5},
		{"Open", "Close", 0},         // Below minSimilarity.
		{"Save", "Save the file", 0}, // Too long to reach it.
		{"Saved", "", 0},
	} {
		require.InDelta(t, tt.expect, m.similarity([]rune(tt.a), []rune(tt.b)), 1e-9,
			"%q, %q", tt.a, tt.b)
		require.InDelta(t, tt.expect, m.similarity([]rune(tt.b), []rune(tt.a)), 1e-9,
			"%q, %q", tt.b, tt.a)
	}
}

func TestPairChangedTIKs(t *testing.T) {
	native := &arb.File{Messages: map[string]arb.Message{}}
	// text returns a new TIK with the en message icu at line.
	text := func(id, icu string, line int) codeparse.Text {
		native.Messages[id] = enMessage(t, icu)
		return codeparse.Text{IDHash: id, Position: token.Position{
			Filename: "main.go", Line: line,
		}}
	}
	// removed adds a removed TIK with the en message icu.
	removed := func(id, icu string) string {
		native.Messages[id] = enMessage(t, icu)
		return id
	}

	added := []codeparse.Text{
		// A TIK moved into another domain, completed in en, with the same text.
		text("new1", "{var0, plural, other {# files}} copied.", 1),
		// A typo fix.
		text("new2", "Couldn't connect to {var0}.", 2),
		// 2 TIKs as similar to 1 removed one: the first gets it.
		text("new4", "Save as", 4),
		text("new3", "Save it", 3),
		// Nothing like it was removed.
		text("new5", "Quit", 5),
	}
	pairs := pairChangedTIKs(native, added, []string{
		removed("old1", "{var0, plural, one {# file} other {# files}} copied."),
		removed("old2", "Couldn't conect to {var0}."),
		removed("old3", "Save"),
		removed("old4", "Delete everything"),
	})
	ids := make(map[string]string, len(pairs))
	for _, p := range pairs {
		ids[p.text.IDHash] = p.removed
	}
	require.Equal(t, map[string]string{
		"new1": "old1",
		"new2": "old2",
		"new3": "old3",
	}, ids)
}
