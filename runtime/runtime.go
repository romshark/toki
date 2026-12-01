// Package runtime is the support code of the bundle package that toki generate writes.
// The bundle package registers its catalogs with it when a program
// imports the bundle package. Apps use package [github.com/romshark/toki].
package runtime

import (
	"fmt"
	"io"

	"github.com/go-playground/locales"
	"golang.org/x/text/language"
)

// Catalog holds the messages of 1 locale.
type Catalog struct {
	Locale     language.Tag
	Translator locales.Translator

	// Messages maps each TIK to the function that writes its message.
	// A TIK without a function has no translation in Locale.
	Messages map[string]func(w io.Writer, args ...any) (written int, err error)
}

type registration struct {
	defaultLocale language.Tag
	catalogs      []Catalog
}

var registered *registration

// Register registers the catalogs of the bundle package, which include
// the catalog of defaultLocale. The bundle package calls it in its init function,
// which is why importing it registers the bundle.
//
// Register panics when called more than once: a program has 1 bundle.
// It panics when no catalog is of defaultLocale.
func Register(defaultLocale language.Tag, catalogs ...Catalog) {
	if registered != nil {
		panic("toki: Register called twice: a program can import only 1 bundle package")
	}
	hasDefault := false
	for _, c := range catalogs {
		if c.Locale.String() == defaultLocale.String() {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		panic(fmt.Sprintf("toki: the bundle has no catalog of its default locale %s: "+
			"run toki generate", defaultLocale))
	}
	registered = &registration{defaultLocale: defaultLocale, catalogs: catalogs}
}

// Registered returns the default locale and the catalogs that [Register] registered,
// which package toki reads. ok is false before Register.
func Registered() (defaultLocale language.Tag, catalogs []Catalog, ok bool) {
	if registered == nil {
		return language.Und, nil, false
	}
	return registered.defaultLocale, registered.catalogs, true
}
