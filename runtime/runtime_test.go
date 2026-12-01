package runtime

import (
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

// register registers catalogs with the default locale English
// and unregisters them when t ends.
func register(t *testing.T, catalogs ...Catalog) {
	t.Helper()
	t.Cleanup(func() { registered = nil })
	Register(language.English, catalogs...)
}

func TestRegistered(t *testing.T) {
	_, _, ok := Registered()
	require.False(t, ok)

	en, de := Catalog{Locale: language.English}, Catalog{Locale: language.German}
	register(t, de, en)
	defaultLocale, catalogs, ok := Registered()
	require.True(t, ok)
	require.Equal(t, language.English, defaultLocale)
	require.Equal(t, []Catalog{de, en}, catalogs)
}

func TestRegisterTwice(t *testing.T) {
	register(t, Catalog{Locale: language.English})
	require.PanicsWithValue(t,
		"toki: Register called twice: a program can import only 1 bundle package",
		func() { Register(language.English, Catalog{Locale: language.English}) })
}

func TestRegisterWithoutDefaultCatalog(t *testing.T) {
	t.Cleanup(func() { registered = nil })
	require.PanicsWithValue(t,
		"toki: the bundle has no catalog of its default locale en: run toki generate",
		func() { Register(language.English, Catalog{Locale: language.German}) })
	_, _, ok := Registered()
	require.False(t, ok)
}
