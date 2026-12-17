package gengo

import (
	"bytes"
	"go/format"
	"strings"
	"testing"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	tik "github.com/romshark/tik/tik-go"
	"github.com/stretchr/testify/require"
)

// TestWriteGofmt makes sure the writers write gofmt-formatted code.
// Its alignment depends on the lengths of the IDs and on the messages that span lines.
func TestWriteGofmt(t *testing.T) {
	f := func(t *testing.T, msgs map[string][2]string) { // ID: TIK, ICU message.
		t.Helper()
		en := locale.MustParse("en")
		scan := codeparse.NewScan(en, "v1.0.0")
		catalog := &arb.File{Locale: en, Messages: map[string]arb.Message{}}
		var tokenizer icumsg.Tokenizer
		for id, m := range msgs {
			scan.TextIndexByID.Set(id, scan.Texts.Append(codeparse.Text{
				IDHash: id, TIK: tik.TIK{Raw: m[0]},
			}))
			tokens, err := tokenizer.Tokenize(en, nil, m[1])
			require.NoError(t, err)
			catalog.Messages[id] = arb.Message{
				ID: id, ICUMessage: m[1], ICUMessageTokens: tokens,
			}
		}
		scan.Catalogs.Append(&codeparse.Catalog{ARB: catalog})

		for _, write := range []func(w *Writer, b *bytes.Buffer){
			func(w *Writer, b *bytes.Buffer) { w.WritePackageBundle(b, "pkg", nil) },
			func(w *Writer, b *bytes.Buffer) { w.WritePackageCatalog(b, en, "pkg", nil) },
		} {
			var b bytes.Buffer
			write(NewWriter("v1.0.0", scan), &b)
			formatted, err := format.Source(b.Bytes())
			require.NoError(t, err, b.String())
			require.Equal(t, string(formatted), b.String())
		}
	}

	f(t, nil)
	f(t, map[string][2]string{"msg1": {"a", ""}})
	f(t, map[string][2]string{
		"msg1":       {"a", ""},
		"msg12345":   {"b", ""},
		"msg12":      {"multi\nline", "Hi"},
		"msg123":     {"c", ""},
		"msg1234567": {"d", "{var0, plural, =0 {none} one {# file} other {# files}}"},
		"msg2":       {"e\nf", "{var0_gender, select, female {{var0}} other {x}}"},
		"msg3":       {"g", ""},
	})
}

// TestMsgIterWithoutTIK makes sure the bundle leaves out the messages whose TIK
// is gone, which toki apply keeps in the catalogs.
func TestMsgIterWithoutTIK(t *testing.T) {
	en := locale.MustParse("en")
	scan := codeparse.NewScan(en, "v1.0.0")
	scan.TextIndexByID.Set("msg2", scan.Texts.Append(codeparse.Text{IDHash: "msg2"}))
	scan.Catalogs.Append(&codeparse.Catalog{ARB: &arb.File{
		Locale:   en,
		Messages: map[string]arb.Message{"msg1": {}, "msg2": {}, "msg3": {}},
	}})
	var ids []string
	for m := range newMsgIter(scan, en) {
		ids = append(ids, m.ID)
	}
	require.Equal(t, []string{"msg2"}, ids)
}

func TestUnescapeICULiteral(t *testing.T) {
	f := func(t *testing.T, raw, expect string) {
		t.Helper()
		requireSingleLiteral(t, raw, raw)
		require.Equal(t, expect, unescapeICULiteral(raw))
	}

	f(t, "plain text", "plain text")
	f(t, "He's here", "He's here")
	f(t, "It''s fine", "It's fine")
	f(t, "''", "'")
	f(t, "'leading", "'leading")
	f(t, "trailing '", "trailing '")
	f(t, "'{'braces'}'", "{braces}")
	f(t, "'{it''s quoted}'", "{it's quoted}")
	f(t, "'{' isn't '}'", "{ isn't }")
	f(t, "Use '#' here", "Use '#' here") // '#' is syntax only in plural options.
}

func TestIterLiteralPartsPlural(t *testing.T) {
	f := func(t *testing.T, raw, expect string) {
		t.Helper()
		requireSingleLiteral(t, "{var0, plural, other {"+raw+"}}", raw)
		var b strings.Builder
		for s, numberSign := range iterLiteralParts(raw, true) {
			if numberSign {
				b.WriteString("<N>")
				continue
			}
			b.WriteString(s)
		}
		require.Equal(t, expect, b.String())
	}

	f(t, "files", "files")
	f(t, "#", "<N>")
	f(t, "# files", "<N> files")
	f(t, "## files", "<N><N> files")
	f(t, "it's # files", "it's <N> files")
	f(t, "it''s #", "it's <N>")
	f(t, "''#", "'<N>")
	f(t, "'#'1 and #", "#1 and <N>")
	f(t, "'''#'", "'#")
	f(t, "'#''s'", "#'s")
	f(t, "'#' is '{'#'}'", "# is {<N>}")
}

// requireSingleLiteral requires icumsg to tokenize raw in msg as a single literal.
func requireSingleLiteral(t *testing.T, msg, raw string) {
	t.Helper()
	var tokenizer icumsg.Tokenizer
	tokens, err := tokenizer.Tokenize(locale.MustParse("en"), nil, msg)
	require.NoError(t, err)
	var literals []string
	for _, tok := range tokens {
		if tok.Type == icumsg.TokenTypeLiteral {
			literals = append(literals, tok.String(msg, tokens))
		}
	}
	require.Equal(t, []string{raw}, literals)
}
