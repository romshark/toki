package toki

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"testing"

	"github.com/go-playground/locales/de"
	"github.com/go-playground/locales/en"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"

	tokiruntime "github.com/romshark/toki/runtime"
)

// use makes the package read catalogs, with the default locale English,
// until t ends.
func use(t *testing.T, catalogs ...tokiruntime.Catalog) {
	t.Helper()
	prev := bundle
	r := newRegistry(language.English, catalogs)
	bundle = func() *registry { return r }
	t.Cleanup(func() { bundle = prev })
}

// messages returns the message functions that write the values of texts by TIK.
func messages(texts map[string]string) map[string]func(io.Writer, ...any) (int, error) {
	m := make(map[string]func(io.Writer, ...any) (int, error), len(texts))
	for tik, text := range texts {
		m[tik] = func(w io.Writer, args ...any) (int, error) {
			return fmt.Fprintf(w, text, args...)
		}
	}
	return m
}

func catalogEN() tokiruntime.Catalog {
	return tokiruntime.Catalog{
		Locale:     language.English,
		Translator: en.New(),
		Messages: messages(map[string]string{
			"hello {text}": "hello %s",
			"only en":      "only en",
		}),
	}
}

func catalogDE() tokiruntime.Catalog {
	return tokiruntime.Catalog{
		Locale:     language.German,
		Translator: de.New(),
		Messages:   messages(map[string]string{"hello {text}": "hallo %s"}),
	}
}

func TestMatch(t *testing.T) {
	use(t, catalogEN(), catalogDE())

	f := func(t *testing.T, expectLocale language.Tag, expectConf language.Confidence,
		locales ...language.Tag,
	) {
		t.Helper()
		r, conf := Match(locales...)
		require.Equal(t, expectLocale, r.Locale())
		require.Equal(t, expectConf, conf)
	}

	f(t, language.German, language.Exact, language.German)
	f(t, language.German, language.High, language.MustParse("de-CH"))
	f(t, language.English, language.Exact, language.French, language.English)
	f(t, language.English, language.No, language.Japanese)
}

func TestDefaultLocalesReaders(t *testing.T) {
	use(t, catalogDE(), catalogEN())

	require.Equal(t, language.English, Default().Locale())
	require.Equal(t, []language.Tag{language.German, language.English},
		slices.Collect(Locales()))
	readers := slices.Collect(Readers())
	require.Len(t, readers, 2)
	require.Equal(t, language.German, readers[0].Locale())
	require.Equal(t, "de", readers[0].Translator().Locale())
}

func TestStringWrite(t *testing.T) {
	use(t, catalogEN(), catalogDE())
	r, _ := Match(language.German)

	require.Equal(t, "hallo Welt", r.String("hello {text}", "Welt"))

	var b bytes.Buffer
	n, err := r.Write(&b, "hello {text}", "Welt")
	require.NoError(t, err)
	require.Equal(t, len("hallo Welt"), n)
	require.Equal(t, "hallo Welt", b.String())
}

func TestMissingTranslation(t *testing.T) {
	use(t, catalogEN(), catalogDE())
	r, _ := Match(language.German)

	// The catalog of German falls back to the one of the default locale.
	require.Equal(t, "only en", r.String("only en"))

	require.PanicsWithError(t, `missing translation for TIK: "unknown"`, func() {
		_ = r.String("unknown")
	})
}

// TestNoBundle runs in a program that imports no bundle package.
func TestNoBundle(t *testing.T) {
	require.PanicsWithValue(t, `toki: no bundle registered: import the bundle package `+
		`that toki generate writes in package main, `+
		`as import _ "example.com/app/tokibundle"`,
		func() { Default() })
}
