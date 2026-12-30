package icu_test

import (
	"slices"
	"testing"

	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/icu"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	tik "github.com/romshark/tik/tik-go"
	"github.com/stretchr/testify/require"
)

func TestAnalysisReport(t *testing.T) {
	tk := new(icumsg.Tokenizer)
	var buffer []icumsg.Token
	f := func(t *testing.T, tag, input string, expectReport []string) {
		t.Helper()
		var err error
		buffer = buffer[:0]
		l := locale.MustParse(tag)
		buffer, err = tk.Tokenize(l, buffer, input)
		require.NoError(t, err)
		report := icu.AnalysisReport(l, input, buffer, codeparse.ICUSelectOptions)
		require.Equal(t, expectReport, report)
	}

	// Complete.
	f(t, "en", "complete message", nil)
	f(t, "en-GB", "complete message", nil)
	f(t, "en-US", "complete message", nil)
	f(t, "de", "vollwertige Nachricht", nil)
	f(t, "ru", "полноценное сообщение", nil)
	f(t, "uk", "повноцінне повідомлення", nil)

	// Complete - Cardinal.
	f(t, "en",
		"{var0, plural, other {# things} one {# thing}}",
		nil)
	f(t, "en-GB",
		"{var0, plural, other {# things} one {# thing}}",
		nil)
	f(t, "de",
		`{var0, plural,
			one {# unvollständige Nachricht}
			other {# unvollständige Nachrichten}
		}`,
		nil)
	f(t, "ru",
		`{var0, plural,
			one {# незавершённое собщение}
			few {# незавершённых собщений}
			many {# незавершённых собщений}
			other {# незавершённых собщений}
		}`,
		nil)
	f(t, "cy",
		`{var0, plural,
			zero {# cŵn}
			one {# ci}
			two {# gi}
			few {# chi}
			many {# chi}
			other {# ci}
		}`,
		nil)

	// Complete - Ordinal.
	f(t, "en",
		"{var0, selectordinal, other {#th} one {#st} few {#rd} two {#nd}}",
		nil)
	f(t, "en-GB",
		"{var0, selectordinal, other {#th} one {#st} few {#rd} two {#nd}}",
		nil)
	f(t, "de",
		`{var0, selectordinal, other {#.}}`,
		nil)
	f(t, "ru",
		"{var0, selectordinal, other {#-й}}",
		nil)
	f(t, "uk",
		"{var0, selectordinal, few {#-я} other {#-а}}",
		nil)
	f(t, "cy",
		`{var0, selectordinal,
			zero {yr 0fed}
			one {yr 1af}
			two {yr 2il}
			few {yr 3ydd}
			many {yr 20fed}
			other {yr #ain}
		}`,
		nil)

	// Complete - Gender.
	f(t, "en",
		`{
			var0_gender, select,
			other {{var0} notified}
			female {{var0} notified}
			male {{var0} notified}
		}`,
		nil)
	f(t, "ru",
		`{
			var0_gender, select,
			other {{var0} сообщил}
			female {{var0} сообщила}
			male {{var0} сообщил}
		}`,
		nil)
	f(t, "uk",
		`{
			var0_gender, select,
			female {{var0} повідомила}
			male {{var0} повідомив}
			other {{var0} повідомило}
		}`,
		nil)

	// Incomplete - Cardinal.
	f(t, "en",
		"{var0, plural, other {# things}}",
		[]string{`Argument "var0" is missing options [one]`})
	f(t, "de",
		"{var0, plural, other {# Dinge}}",
		[]string{`Argument "var0" is missing options [one]`})

	f(t, "ru",
		"{var0, plural, other {# незавершённых собщений}}",
		[]string{`Argument "var0" is missing options [one,few,many]`})
	f(t, "ru",
		`{
			var0, plural,
			other {# незавершённых собщений}
			one {# незавершённое собщение}
		}`,
		[]string{`Argument "var0" is missing options [few,many]`})
	f(t, "ru",
		`{var0, plural,
			=0 {нет незавершённых собщений}
			other {# незавершённых собщений}
			few {# незавершённых собщений}
			one {# незавершённое собщение}
		}`,
		[]string{`Argument "var0" is missing options [many]`})
	f(t, "lv",
		`{var0, plural, other {# diennaktis}}`,
		[]string{`Argument "var0" is missing options [zero,one]`})

	// Incomplete - Ordinal.
	f(t, "en",
		"{var0, selectordinal, other {#th}}",
		[]string{`Argument "var0" is missing options [one,two,few]`})
	f(t, "en-GB",
		"{var0, selectordinal, other {#th} one {#st}}",
		[]string{`Argument "var0" is missing options [two,few]`})
	f(t, "en-US",
		"{var0, selectordinal, other {#th} one {#st} few {#rd}}",
		[]string{`Argument "var0" is missing options [two]`})
	f(t, "uk",
		"{var0, selectordinal, other {#-а}}",
		[]string{`Argument "var0" is missing options [few]`})
	f(t, "cy",
		`{var0, selectordinal,
			zero {yr 0fed}
			one {yr 1af}
			two {yr 2il}
			few {yr 3ydd}
			other {yr #ain}
		}`,
		[]string{`Argument "var0" is missing options [many]`})
	f(t, "cy",
		`{var0, selectordinal,
			zero {yr 0fed}
			one {yr 1af}
			few {yr 3ydd}
			many {yr 20fed}
			other {yr #ain}
		}`,
		[]string{`Argument "var0" is missing options [two]`})

	// Complete - Gender: the name alone, as a TIK gives it.
	f(t, "ru", "{var0_gender, select, other {{var0}}} online", nil)
	// Incomplete - Gender.
	f(t, "ru",
		"{var0_gender, select, other {{var1}}} {var0}",
		[]string{`Argument "var0_gender" is missing options [male,female]`})
	f(t, "en",
		"{var0_gender, select, other {{var0}} female {{var0}}} notified",
		[]string{`Argument "var0_gender" is missing options [male]`})
	f(t, "ru",
		"{var0_gender, select, other {{var0} сообщил}}",
		[]string{`Argument "var0_gender" is missing options [male,female]`})
	f(t, "uk",
		"{var0_gender, select, male {{var0} повідомив} other {{var0} повідомило}}",
		[]string{`Argument "var0_gender" is missing options [female]`})

	// Invalid - Gender.
	f(t, "en",
		"{var0_gender, select, male {he} female {she} neutral {they} other {they}}",
		[]string{`Argument "var0_gender": invalid option "neutral"`})

	// Multiple incomplete arguments.
	f(t, "uk",
		`{
			var0_gender, select,
			other {{var0} online}
		} and {
			var1_gender, select,
			female {{var1}}
			other {{var1}}
		} and {
			var2_gender, select,
			male {{var1}}
			other {{var1}}
		}`,
		[]string{
			`Argument "var0_gender" is missing options [male,female]`,
			`Argument "var1_gender" is missing options [male]`,
			`Argument "var2_gender" is missing options [female]`,
		})

	// Multiple nested incomplete arguments.
	f(t, "uk",
		`{
			var0_gender, select,
			other {
				{var1_gender, select,
					other {
						{var0} {var1}		
					}
				}
			}
		}`,
		[]string{
			`Argument "var1_gender" is missing options [male,female]`,
			`Argument "var0_gender" is missing options [male,female]`,
		})

	f(t, "uk",
		`{
			var0_gender, select,
			other {
				{var1, selectordinal,
					other{
						{var0} перше отримало {var2, plural,
							other {# повідомлень}
						}
					}
				}
			}
		}`,
		[]string{
			`Argument "var2" is missing options [one,few,many]`,
			`Argument "var1" is missing options [few]`,
			`Argument "var0_gender" is missing options [male,female]`,
		})
}

func TestTokenize(t *testing.T) {
	de := locale.MustParse("de")
	for _, tt := range []struct {
		name, input string
		expect      []icu.Problem
	}{
		{
			"cardinal",
			"{var0, plural, one {# Datei} few {# Dateien} other {# Dateien}} kopiert.",
			[]icu.Problem{{Arg: "var0", Invalid: "few"}},
		},
		{
			"ordinal",
			"{var0, selectordinal, one {#.} two {#.} other {#.}}",
			[]icu.Problem{{Arg: "var0", Invalid: "one"}, {Arg: "var0", Invalid: "two"}},
		},
		{
			"nested",
			"{var1_gender, select, other {{var0, plural, " +
				"many {# Dateien} one {# Datei} other {# Dateien}}}}",
			[]icu.Problem{
				{Arg: "var0", Invalid: "many"},
				{Arg: "var1_gender", Missing: []string{"male", "female"}},
			},
		},
		{
			"allowed",
			"{var0, plural, =0 {keine Datei} one {# Datei} other {# Dateien}}",
			nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var tokenizer icumsg.Tokenizer
			tokens, err := icu.Tokenize(&tokenizer, de, nil, tt.input)
			require.NoError(t, err)
			require.Equal(t, tt.expect,
				icu.Analyze(de, tt.input, tokens, codeparse.ICUSelectOptions))
		})
	}

	// Syntax errors still fail.
	var tokenizer icumsg.Tokenizer
	tokens, err := icu.Tokenize(&tokenizer, de, nil, "{var0, plural, few {x} other {y}")
	require.Nil(t, tokens)
	require.ErrorIs(t, err, icumsg.ErrUnexpectedEOF)
	require.EqualError(t, err, "invalid ICU message at index 32: unexpected EOF")
}

func TestArgs(t *testing.T) {
	f := func(t *testing.T, input string, expect []icu.Arg, expectStrings []string) {
		t.Helper()
		tokens, err := new(icumsg.Tokenizer).Tokenize(locale.MustParse("en"), nil, input)
		require.NoError(t, err)
		args := icu.Args(input, tokens)
		require.Equal(t, expect, args)
		strs := make([]string, len(args))
		for i, a := range args {
			strs[i] = a.String()
		}
		require.Equal(t, expectStrings, strs)
	}

	f(t, "no arguments", nil, []string{})
	f(t, "{var0} and {var1, number} and {var0}",
		[]icu.Arg{{Name: "var0"}, {Name: "var1", Type: "number"}},
		[]string{"{var0}", "{var1, number}"})
	f(t, "{var0, number, integer} {var1, date, short} {var2, number, currency}",
		[]icu.Arg{
			{Name: "var0", Type: "number", Style: "integer"},
			{Name: "var1", Type: "date", Style: "short"},
			{Name: "var2", Type: "number", Style: "currency"},
		},
		[]string{
			"{var0, number, integer}", "{var1, date, short}",
			"{var2, number, currency}",
		})
	f(t, "{var0, plural, one {# file in {var1}} other {# files in {var1}}}",
		[]icu.Arg{{Name: "var0", Type: "plural"}, {Name: "var1"}},
		[]string{"{var0, plural, ...}", "{var1}"})
	f(t, "{var0_gender, select, female {{var0}, she} other {{var0}}} "+
		"{var1, selectordinal, other {#th}}",
		[]icu.Arg{
			{Name: "var0_gender", Type: "select"},
			{Name: "var0"},
			{Name: "var1", Type: "selectordinal"},
		},
		[]string{"{var0_gender, select, ...}", "{var0}", "{var1, selectordinal, ...}"})
}

func TestTIKSignature(t *testing.T) {
	parser := tik.NewParser()
	translator := tik.NewICUTranslator()
	f := func(t *testing.T, raw string, expect icu.Signature) {
		t.Helper()
		tk, err := parser.Parse(raw)
		require.NoError(t, err)
		sig, err := icu.TIKSignature(translator, tk)
		require.NoError(t, err)
		require.Equal(t, expect, sig)
	}

	f(t, "Saved", icu.Signature{})
	f(t, "{name} copied {# files} to {text} at {time-short}", icu.Signature{
		Args: []icu.Arg{
			{Name: "var0"},
			{Name: "var1", Type: "plural"},
			{Name: "var2"},
			{Name: "var3", Type: "time", Style: "short"},
		},
		Optional: []icu.Arg{
			{Name: "var0", Type: "select"},
			{Name: "var2", Type: "select"},
			{Name: "var0_gender", Type: "select"},
		},
	})
	f(t, "You're {ordinal}", icu.Signature{
		Args:     []icu.Arg{{Name: "var0", Type: "ordinal"}},
		Optional: []icu.Arg{{Name: "var0", Type: "selectordinal"}},
	})
}

func TestSignatureCheck(t *testing.T) {
	sig := icu.Signature{
		Args: []icu.Arg{
			{Name: "var0"},
			{Name: "var1", Type: "number", Style: "integer"},
		},
		Optional: []icu.Arg{
			{Name: "var0", Type: "select"},
			{Name: "var0_gender", Type: "select"},
		},
	}
	allowed := slices.Concat(sig.Args, sig.Optional)

	require.Empty(t, sig.Check(sig.Args))
	require.Empty(t, sig.Check(allowed))
	require.Empty(t, sig.Check([]icu.Arg{
		{Name: "var0", Type: "select"}, {Name: "var1", Type: "number", Style: "integer"},
	}), "select on a value")
	require.Empty(t, sig.Check([]icu.Arg{
		{Name: "var0_gender", Type: "select"},
		{Name: "var1", Type: "number", Style: "integer"},
	}), "pronoun in place of the name")
	require.Equal(t, []icu.ArgProblem{
		{Arg: icu.Arg{Name: "var1", Type: "number"}, Allowed: allowed},
		{Arg: icu.Arg{Name: "var2"}, Allowed: allowed},
		{Arg: icu.Arg{Name: "var0"}, Missing: true},
	}, sig.Check([]icu.Arg{{Name: "var1", Type: "number"}, {Name: "var2"}}))
	require.Equal(t, []icu.ArgProblem{{Arg: icu.Arg{Name: "var0"}}},
		icu.Signature{}.Check([]icu.Arg{{Name: "var0"}}))
}
