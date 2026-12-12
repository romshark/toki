package runtime

import (
	"testing"

	"github.com/romshark/cldr/locale"
	"github.com/stretchr/testify/require"
)

var (
	english = locale.MustParse("en")
	german  = locale.MustParse("de")
)

// register registers catalogs with the default locale English
// and unregisters them when t ends.
func register(t *testing.T, catalogs ...Catalog) {
	t.Helper()
	t.Cleanup(func() { registered = nil })
	Register(english, catalogs...)
}

func TestRegistered(t *testing.T) {
	_, _, ok := Registered()
	require.False(t, ok)

	en, de := Catalog{Locale: english}, Catalog{Locale: german}
	register(t, de, en)
	defaultLocale, catalogs, ok := Registered()
	require.True(t, ok)
	require.Equal(t, english, defaultLocale)
	require.Equal(t, []Catalog{de, en}, catalogs)
}

func TestRegisterTwice(t *testing.T) {
	register(t, Catalog{Locale: english})
	require.PanicsWithValue(t,
		"toki: Register called twice: a program can import only 1 bundle package",
		func() { Register(english, Catalog{Locale: english}) })
}

func TestRegisterWithoutDefaultCatalog(t *testing.T) {
	t.Cleanup(func() { registered = nil })
	require.PanicsWithValue(t,
		"toki: the bundle has no catalog of its default locale en: run toki generate",
		func() { Register(english, Catalog{Locale: german}) })
	_, _, ok := Registered()
	require.False(t, ok)
}
