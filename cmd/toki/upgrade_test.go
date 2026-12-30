package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/testmod"
)

// TestGenerateOldEncoding makes sure toki generate takes the catalogs of Toki up to
// v0.8.5, which encoded {ordinal}, {name} and {currency} in another way, that it
// keeps the translations and completed messages, and what the bundle writes.
func TestGenerateOldEncoding(t *testing.T) {
	dir := t.TempDir()
	testmod.Init(t, dir, ModName)
	writeFiles(t, dir, map[string]string{
		"main.go": `
			package main
			import "fmt"
			import "github.com/romshark/cldr/currency"
			import "github.com/romshark/cldr/locale"
			import "github.com/romshark/toki"
			import _ "tstmod/tokibundle"
			func main() {
				for _, l := range []string{"en", "de"} {
					r, _ := toki.Match(locale.MustParse(l))
					ada := toki.String{Value: "Ada", Gender: toki.GenderFemale}
					eur := toki.Currency{Amount: 9.5, Type: currency.EUR}
					fmt.Println(r.String("{name} is {ordinal}", ada, 2))
					fmt.Println(r.String("{name} paid {currency}", ada, eur))
					fmt.Println(r.String("{# files of {name}}", 1, ada))
					fmt.Println(r.String("Price: {currency}", eur))
					fmt.Println(r.String("{ordinal} of {# files}", 2, 1))
				}
			}
		`,
	})
	runOK(t, dir, "init", "-l=en")
	runOK(t, dir, "add", "de")

	const (
		name  = "{var0_gender, select, other {{var0}}}"
		place = name + " is {var1, ordinal}"
		paid  = name + " paid {var1, number, currency}"
		files = "{var0, plural, other {# files of " +
			"{var1_gender, select, other {{var1}}}}}"
		price   = "Price: {var0, number, currency}"
		oldEuro = "{var0, number, ::currency/auto}"
		nth     = "{var0, ordinal} of {var1, plural, other {# files}}"
		oldNth  = "{var0, selectordinal, other {#th}}"
	)
	placeID, paidID := idOf(t, dir, place), idOf(t, dir, paid)
	filesID, priceID := idOf(t, dir, files), idOf(t, dir, price)
	nthID := idOf(t, dir, nth)

	// The bundle of Toki v0.8.5, with plurals that someone completed.
	const completed = "{var0, plural, one {# file of {var1}} other {# files of {var1}}}"
	setMessages(t, dir, "de", map[string]string{
		place: "{var0} ist {var1, ordinal}",
		paid:  "{var0} zahlte {var1, number, ::currency/auto}",
		files: "{var0, plural, one {# Datei} other {# Dateien}} von {var1}",
		nth:   oldNth + " von {var1, plural, one {# Datei} other {# Dateien}}",
	})
	setDraft(t, dir, "de", priceID, "Preis: "+oldEuro)
	setMessages(t, dir, "en", map[string]string{
		place: "{var0} is {var1, selectordinal, other {#th}}",
		paid:  "{var0} paid {var1, number, ::currency/auto}",
		files: completed,
		price: "Price: " + oldEuro,
		nth:   oldNth + " of {var1, plural, one {# file} other {# files}}",
	})

	runOK(t, dir, "lint", "-q")
	require.Equal(t, "Price: "+oldEuro,
		readCatalog(t, dir, "en").Messages[priceID].ICUMessage,
		"toki lint writes nothing")
	stdout, _, r, _ := runApply(t, dir, "", "-drafts")
	require.NoError(t, r.Err, stdout)
	runOK(t, dir, "generate", "-require-complete")

	en, de := readCatalog(t, dir, "en").Messages, readCatalog(t, dir, "de").Messages
	require.Equal(t, place, en[placeID].ICUMessage)
	require.Equal(t, paid, en[paidID].ICUMessage)
	require.Equal(t, completed, en[filesID].ICUMessage)
	require.Equal(t, price, en[priceID].ICUMessage)
	require.Equal(t, "{var0} zahlte {var1, number, currency}", de[paidID].ICUMessage)
	require.Equal(t, "Preis: {var0, number, currency}", de[priceID].ICUMessage)
	require.Equal(t, "{var0, ordinal} of {var1, plural, one {# file} other {# files}}",
		en[nthID].ICUMessage)
	require.Equal(t,
		"{var0, ordinal} von {var1, plural, one {# Datei} other {# Dateien}}",
		de[nthID].ICUMessage)
	_, hasDraft := codeparse.Draft(de[priceID])
	require.False(t, hasDraft)

	entries, err := os.ReadDir(filepath.Join(dir, "tokibundle"))
	require.NoError(t, err)
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, "tokibundle", e.Name()))
		require.NoError(t, err)
		require.NotContains(t, string(b), "::currency/auto", e.Name())
	}

	requireGofmt(t, dir)
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "output: %q", string(out))
	require.Equal(t, "Ada is 2nd\nAda paid €9.50\n1 file of Ada\nPrice: €9.50\n"+
		"2nd of 1 file\n"+
		"Ada ist 2.\nAda zahlte 9,50 €\n1 Datei von Ada\nPreis: 9,50 €\n"+
		"2. von 1 Datei\n",
		strings.ReplaceAll(string(out), "\u00a0", " "))
}
