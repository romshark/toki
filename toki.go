// Package toki reads the localized texts of a program.
//
// Each text is a [TIK], a Textual Internationalization Key: the text in the
// default locale, which is also the key of its translations.
// A TIK is passed as a string constant to [Reader.String] or [Reader.Write]:
//
//	reader, _ := toki.Match(language.German)
//	fmt.Println(reader.String("{# files} copied", n))
//
// A reader writes plurals, numbers, dates, times and currencies by the
// [CLDR] rules of its locale.
//
// `toki generate` collects the TIKs of a module into a generated bundle
// package that holds their translations. Import it in your main package
// to make the translations available:
//
//	import _ "example.com/app/tokibundle"
//
// `toki lint` and `toki generate` check how the code uses TIKs and report
// errors such as a malformed TIK, an argument of the wrong type or a main
// package that uses TIKs without importing the bundle, etc.
//
// [TIK]: https://github.com/romshark/tik
// [CLDR]: https://cldr.unicode.org/
package toki

import (
	"bytes"
	"fmt"
	"io"
	"iter"
	"slices"
	"sync"

	"github.com/go-playground/locales"
	"github.com/go-playground/locales/currency"
	"golang.org/x/text/language"

	tokiruntime "github.com/romshark/toki/runtime"
)

// Reader reads localized messages.
type Reader interface {
	// Locale provides the locale this reader localizes for.
	Locale() language.Tag

	// String provides a localized translation string for the given TIK.
	String(tik string, args ...any) (localized string)

	// Write writes a localized translation for the given TIK to writer.
	Write(writer io.Writer, tik string, args ...any) (written int, err error)

	// Translator returns the localized translator of github.com/go-playground/locales
	// for the locale this reader localizes for.
	Translator() locales.Translator
}

// Gender is the [grammatical gender] of what a String names, a person or a thing.
// Translations choose their wording by it: GenderMale picks the male option,
// GenderFemale the female one and GenderNeutral the other one, which covers
// the remaining genders, such as neuter.
//
// [grammatical gender]: https://www.unicode.org/reports/tr35/tr35-general.html#Grammatical_Features
type Gender uint8

const (
	_ Gender = iota

	// GenderNeutral represents the neutral gender.
	GenderNeutral // They

	// GenderMale represents the male gender.
	GenderMale // He

	// GenderFemale represents the female gender.
	GenderFemale // She
)

// String is a string value infused with gender information.
type String struct {
	Value  string
	Gender Gender
}

// Currency is a [currency amount]: an amount of money in a currency, such as:
//
//	toki.Currency{Amount: 1234.56, Type: currency.CHF}
//
// The locale of the reader decides how it's written:
//   - English (en): CHF1,234.56
//   - German (de): 1.234,56 CHF
//   - French (fr): 1 234,56 CHF
//
// [currency amount]: https://www.unicode.org/reports/tr35/tr35-numbers.html#currency-codes-and-currency-amounts
type Currency struct {
	Amount float64
	Type   currency.Type
}

// BufferCap defines the default buffer capacity of 8KiB.
var BufferCap = 8 * 1024

// MissingTranslation writes the text of tik for a reader whose catalog
// has no translation of it. By default it falls back to the catalog of the
// default locale. If a translation is missing for the default locale it panics.
var MissingTranslation = func(
	w io.Writer, locale language.Tag, tik string, args ...any,
) (written int, err error) {
	d := bundle().defaultReader
	if locale == d.c.Locale {
		panic(fmt.Errorf("missing translation for TIK: %q", tik))
	}
	// Calling through the interface avoids an initialization cycle.
	var r Reader = d
	return r.Write(w, tik, args...)
}

// registry holds the readers of the bundle's catalogs.
type registry struct {
	defaultReader  *catalogReader
	readers        iter.Seq[Reader]
	locales        iter.Seq[language.Tag]
	matcher        language.Matcher
	readerByLocale map[string]*catalogReader
}

var localeStringCache = newStringified[language.Tag](0)

// bundle builds the registry on first use: the bundle package registers
// its catalogs after this package initializes.
var bundle = sync.OnceValue(func() *registry {
	defaultLocale, catalogs, ok := tokiruntime.Registered()
	if !ok {
		panic(`toki: no bundle registered: import the bundle package that ` +
			`toki generate writes in package main, ` +
			`as import _ "example.com/app/tokibundle"`)
	}
	return newRegistry(defaultLocale, catalogs)
})

// newRegistry expects a catalog of defaultLocale among catalogs.
func newRegistry(defaultLocale language.Tag, catalogs []tokiruntime.Catalog) *registry {
	readers := make([]Reader, len(catalogs))
	locales := make([]language.Tag, len(catalogs))
	r := &registry{readerByLocale: make(map[string]*catalogReader, len(catalogs))}
	for i, c := range catalogs {
		reader := &catalogReader{c: c}
		readers[i] = reader
		locales[i] = c.Locale
		r.readerByLocale[localeStringCache.String(c.Locale)] = reader
	}
	r.defaultReader = r.readerByLocale[localeStringCache.String(defaultLocale)]
	r.matcher = language.NewMatcher(locales)
	// The iterators keep callers from changing the slices.
	r.readers, r.locales = slices.Values(readers), slices.Values(locales)
	return r
}

// Match returns the best matching reader for locales.
func Match(locales ...language.Tag) (Reader, language.Confidence) {
	b := bundle()
	t, _, c := b.matcher.Match(locales...)
	for t := t; t != language.Und; t = t.Parent() {
		if r, ok := b.readerByLocale[localeStringCache.String(t)]; ok {
			return r, c
		}
	}
	return b.defaultReader, language.No
}

// Default returns the reader for the default locale: the locale the TIKs are
// written in, which `toki generate -l` sets when it creates the bundle.
func Default() Reader { return bundle().defaultReader }

// Locales returns an iterator over all locales of the bundle.
func Locales() iter.Seq[language.Tag] { return bundle().locales }

// Readers returns an iterator over all readers of the bundle.
func Readers() iter.Seq[Reader] { return bundle().readers }

type catalogReader struct{ c tokiruntime.Catalog }

func (r *catalogReader) Locale() language.Tag { return r.c.Locale }

func (r *catalogReader) Translator() locales.Translator { return r.c.Translator }

func (r *catalogReader) String(tik string, args ...any) string {
	b := poolBufGet()
	defer poolBufPut(b)
	_, _ = r.Write(b, tik, args...)
	return b.String()
}

func (r *catalogReader) Write(
	writer io.Writer, tik string, args ...any,
) (written int, err error) {
	if f := r.c.Messages[tik]; f != nil {
		return f(writer, args...)
	}
	return MissingTranslation(writer, r.c.Locale, tik, args...)
}

var poolBuf = sync.Pool{
	New: func() any {
		var b bytes.Buffer
		b.Grow(BufferCap)
		return &b
	},
}

func poolBufGet() *bytes.Buffer {
	return poolBuf.Get().(*bytes.Buffer)
}

func poolBufPut(b *bytes.Buffer) {
	if b.Cap() > BufferCap {
		return // Too large to keep.
	}
	b.Reset()
	poolBuf.Put(b)
}

type stringifier interface {
	comparable
	String() string
}

type stringified[T stringifier] struct {
	lock sync.RWMutex
	m    map[T]string
}

// String returns t.String(), cached.
func (c *stringified[T]) String(t T) string {
	c.lock.RLock()
	s, ok := c.m[t]
	c.lock.RUnlock()

	if ok {
		return s
	}

	s = t.String()
	c.lock.Lock()
	defer c.lock.Unlock()
	c.m[t] = s
	return s
}

func newStringified[T stringifier](size int) *stringified[T] {
	return &stringified[T]{m: make(map[T]string, size)}
}
