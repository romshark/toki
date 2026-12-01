package pluginhost_test

import (
	"testing"

	"github.com/romshark/icumsg"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/romshark/toki/internal/pluginhost"
	"github.com/romshark/toki/plugin/pluginpb"
)

func text(s string) *pluginpb.Part {
	return &pluginpb.Part{Kind: &pluginpb.Part_Text{Text: s}}
}

func arg(index int32, f pluginpb.Format, s pluginpb.Style) *pluginpb.Part {
	return &pluginpb.Part{Kind: &pluginpb.Part_Argument{
		Argument: &pluginpb.Argument{Index: index, Format: f, Style: s},
	}}
}

func number() *pluginpb.Part {
	return &pluginpb.Part{Kind: &pluginpb.Part_PluralNumber{
		PluralNumber: new(pluginpb.PluralNumber),
	}}
}

func category(c string, parts ...*pluginpb.Part) *pluginpb.PluralOption {
	return &pluginpb.PluralOption{
		Selector: &pluginpb.PluralOption_Category{Category: c}, Parts: parts,
	}
}

func exact(v float64, parts ...*pluginpb.Part) *pluginpb.PluralOption {
	return &pluginpb.PluralOption{
		Selector: &pluginpb.PluralOption_Exact{Exact: v}, Parts: parts,
	}
}

func option(v string, parts ...*pluginpb.Part) *pluginpb.SelectOption {
	return &pluginpb.SelectOption{Value: v, Parts: parts}
}

func TestParts(t *testing.T) {
	const (
		text_ = pluginpb.Format_FORMAT_TEXT
		none  = pluginpb.Style_STYLE_UNSPECIFIED
	)
	f := func(t *testing.T, msg string, expect ...*pluginpb.Part) {
		t.Helper()
		tokens, err := new(icumsg.Tokenizer).Tokenize(language.English, nil, msg)
		require.NoError(t, err)
		parts, err := pluginhost.Parts(msg, tokens)
		require.NoError(t, err)
		e := &pluginpb.Message{Parts: expect}
		a := &pluginpb.Message{Parts: parts}
		require.True(t, proto.Equal(e, a),
			"expected: %s\nactual:   %s", protojson.Format(e), protojson.Format(a))
	}

	f(t, "")
	f(t, "Hello", text("Hello"))
	f(t, "It''s '{'quoted'}'", text("It's {quoted}"))
	f(t, "Hello {var0}!", text("Hello "), arg(0, text_, none), text("!"))
	f(t, "{var0, number} items",
		arg(0, pluginpb.Format_FORMAT_NUMBER, none), text(" items"))
	f(t, "{var1, number, integer}", arg(1, pluginpb.Format_FORMAT_INTEGER, none))
	f(t, "{var0, number, ::currency/auto}", arg(0, pluginpb.Format_FORMAT_CURRENCY, none))
	f(t, "{var0, date, full} {var1, time, short}",
		arg(0, pluginpb.Format_FORMAT_DATE, pluginpb.Style_STYLE_FULL), text(" "),
		arg(1, pluginpb.Format_FORMAT_TIME, pluginpb.Style_STYLE_SHORT))
	f(t, "{var0, date}", arg(0, pluginpb.Format_FORMAT_DATE, pluginpb.Style_STYLE_MEDIUM))

	f(t, "{var0, plural, offset:1 =0 {none} one {# file in {var1}} other {# files}}!",
		&pluginpb.Part{Kind: &pluginpb.Part_Plural{Plural: &pluginpb.Plural{
			Index:  0,
			Offset: 1,
			Options: []*pluginpb.PluralOption{
				exact(0, text("none")),
				category("one", number(), text(" file in "), arg(1, text_, none)),
				category("other", number(), text(" files")),
			},
		}}},
		text("!"))

	f(t, "You're {var0, selectordinal, one {#st} other {#th}}",
		text("You're "),
		&pluginpb.Part{Kind: &pluginpb.Part_Plural{Plural: &pluginpb.Plural{
			Ordinal: true,
			Options: []*pluginpb.PluralOption{
				category("one", number(), text("st")),
				category("other", number(), text("th")),
			},
		}}})

	// '#' is literal in a select, even in a plural option.
	f(t, "{var0, plural, other {{var1_gender, select, male {he #} other {they #}}}}",
		&pluginpb.Part{Kind: &pluginpb.Part_Plural{Plural: &pluginpb.Plural{
			Options: []*pluginpb.PluralOption{
				category("other", &pluginpb.Part{Kind: &pluginpb.Part_Select{
					Select: &pluginpb.Select{
						Index:  1,
						Gender: true,
						Options: []*pluginpb.SelectOption{
							option("male", text("he #")),
							option("other", text("they #")),
						},
					},
				}}),
			},
		}}})
}

func TestPartsUnsupported(t *testing.T) {
	for _, msg := range []string{
		"{var0, spellout}",
		"{var0, number, percent}",
		"{count}",
	} {
		tokens, err := new(icumsg.Tokenizer).Tokenize(language.English, nil, msg)
		require.NoError(t, err)
		_, err = pluginhost.Parts(msg, tokens)
		require.Error(t, err, msg)
	}
}
