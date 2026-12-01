package gengo

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/plugin"

	"github.com/romshark/icumsg"
	"golang.org/x/text/language"
)

const TypePrefixCatalog = "catalog_"

// Header is the first line of each Go file Toki generates. Toki relies on it
// to detect these files, and Go tools recognize generated files by its form.
const Header = "// " + plugin.GeneratedMarker

type Writer struct {
	tokiVersion string

	scan *codeparse.Scan
	w    io.Writer      // Destination writer.
	l    language.Tag   // Locale
	m    string         // ICU message.
	t    []icumsg.Token // ICU tokens.
	i    int            // Current index in t.

	translatorVar string
}

func NewWriter(tokiVersion string, scan *codeparse.Scan) *Writer {
	return &Writer{
		tokiVersion: tokiVersion,
		scan:        scan,
	}
}

func (w *Writer) printf(format string, a ...any) {
	_, _ = fmt.Fprintf(w.w, format, a...)
}

func (w *Writer) println(a ...any) {
	_, _ = fmt.Fprintln(w.w, a...)
}

type Message struct {
	ID        string
	TIK       string
	ICUMsg    string
	ICUTokens []icumsg.Token
}

func newMsgIter(scan *codeparse.Scan, locale language.Tag) iter.Seq[Message] {
	var cat *codeparse.Catalog
	for c := range scan.Catalogs.SeqRead() {
		if c.ARB.Locale == locale {
			cat = c
			break
		}
	}
	if cat == nil {
		return func(yield func(Message) bool) {}
	}
	return func(yield func(Message) bool) {
		sorted := slices.Sorted(maps.Keys(cat.ARB.Messages))
		for _, msgID := range sorted {
			m := cat.ARB.Messages[msgID]
			txt := scan.Texts.At(scan.TextIndexByID.GetValue(msgID))
			if !yield(Message{
				ID:        txt.IDHash,
				TIK:       txt.TIK.Raw,
				ICUMsg:    m.ICUMessage,
				ICUTokens: m.ICUMessageTokens,
			}) {
				break
			}
		}
	}
}

var replacerCatalogSuffix = strings.NewReplacer("-", "_")

func localeToCatalogSuffix(t language.Tag) string {
	s := t.String()
	return strings.ToLower(replacerCatalogSuffix.Replace(s))
}

func FileNameWithLocale(t language.Tag, prefix, extension string) string {
	s := localeToCatalogSuffix(t)
	return fmt.Sprintf("%s_%s%s", prefix, s, extension)
}

//go:embed template.go.txt
var templateGoTxt string

// WritePackageBundle writes the main bundle Go file.
func (w *Writer) WritePackageBundle(
	writer io.Writer, packageName string, headTxtLines []string,
) {
	w.w, w.l = writer, w.scan.DefaultLocale

	w.println(Header)
	for _, l := range headTxtLines {
		w.printf("// %s\n", l)
	}
	w.printf(templateGoTxt, packageName, w.tokiVersion, w.scan.DefaultLocale.String())

	w.println("// init registers the catalogs when a program imports this package.")
	w.println("func init() {")
	w.println("tokiruntime.Register(language.MustParse(DefaultLocale),")
	for c := range w.scan.Catalogs.SeqRead() {
		w.printf("%s,\n", TypePrefixCatalog+localeToCatalogSuffix(c.ARB.Locale))
	}
	w.println(")}")

	// TIKs
	w.println("// TIKs")
	w.printf("const (\n")
	for msg := range newMsgIter(w.scan, w.scan.DefaultLocale) {
		// Raw strings may span lines, which CanBackquote doesn't allow.
		if strconv.CanBackquote(strings.ReplaceAll(msg.TIK, "\n", "")) {
			w.printf("\t%s = `%s`\n", msg.ID, msg.TIK)
		} else {
			w.printf("\t%s = %q\n", msg.ID, msg.TIK)
		}
	}
	w.println(`)`)
}

func goPlaygroundLocalesPkg(locale language.Tag) string {
	return replacerCatalogSuffix.Replace(locale.String())
}

// WritePackageCatalog writes a catalog Go file.
func (w *Writer) WritePackageCatalog(
	writer io.Writer, locale language.Tag, packageName string, headTxtLines []string,
) {
	w.w, w.l = writer, locale

	w.println(Header)
	for _, l := range headTxtLines {
		w.printf("// %s\n", l)
	}
	w.printf("\npackage %s\n", packageName)
	w.println("import (")
	w.println(`"fmt"`)
	w.println(`"io"`)
	w.println(`"time"`)
	w.println("")
	w.printf("\tlocales \"github.com/go-playground/locales\"\n")
	w.printf("\t locale \"github.com/go-playground/locales/%s\"\n",
		goPlaygroundLocalesPkg(locale))
	w.println(`"github.com/romshark/toki"`)
	w.println(`tokiruntime "github.com/romshark/toki/runtime"`)
	w.println("\tlanguage" + `"golang.org/x/text/language"`)
	w.println(")") // End of imports.

	w.writeCatalog(locale)
}

func (w *Writer) writeCatalog(locale language.Tag) {
	localeCatalogSuffix := localeToCatalogSuffix(w.l)
	w.translatorVar = "tr_" + localeCatalogSuffix

	w.printf("\n// This prevents the \"imported and not used\" error " +
		"when some features are not used.\n")
	w.println("var (")
	w.println("_ fmt.Formatter = nil")
	w.println("_ time.Time")
	w.println("_ locales.PluralRule")
	w.println("_ toki.Gender")
	w.println("")
	w.printf("%s = locale.New()\n", w.translatorVar)
	w.println(")")

	// The catalog with its translation functions by TIK.
	w.printf("\nvar %s = tokiruntime.Catalog{\n", TypePrefixCatalog+localeCatalogSuffix)
	w.printf("Locale: language.MustParse(%q),\n", locale.String())
	w.printf("Translator: %s,\n", w.translatorVar)
	w.println("Messages: map[string]func(w io.Writer, args ...any) (int, error) {")
	for msg := range newMsgIter(w.scan, locale) {
		w.writeFunc(msg.ID, msg.ICUMsg, msg.ICUTokens)
	}
	w.println("},")
	w.println("}")
}

var ErrUnsupportedGenderOption = errors.New("unsupported gender option")

// genderConst returns the toki.Gender constant of a gender select option.
// codeparse rejects options other than these and "other".
func genderConst(option string) string {
	switch option {
	case "male":
		return "toki.GenderMale"
	case "female":
		return "toki.GenderFemale"
	}
	panic(fmt.Errorf("%w: %q", ErrUnsupportedGenderOption, option))
}

// literalConcat returns "" if message isn't just a sequence
// of literal tokens.
func (w *Writer) literalConcat(endIndex int) string {
	l := 0
	for i := w.i; i < endIndex; i++ {
		t := w.t[i]
		switch t.Type {
		case icumsg.TokenTypeLiteral:
			l += len(t.String(w.m, w.t))
		default:
			return "" // Not a sequence of literals, abort.
		}
	}

	var s strings.Builder
	s.Grow(l)
	for i := w.i; i < endIndex; i++ {
		t := w.t[i]
		if t.Type == icumsg.TokenTypeLiteral {
			s.WriteString(t.String(w.m, w.t))
		}
	}
	return s.String()
}
