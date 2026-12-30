package tik

import (
	"regexp"
	"strings"

	"github.com/romshark/cldr/locale"
	"github.com/romshark/cldr/plural"
	tikgo "github.com/romshark/tik/tik-go"
)

// ProducesCompleteICU returns true for TIKs that produce a complete ICU message
// that doesn't require no further translation. For example, a TIK like
// `Hello World` generates a complete ICU message for all locales, whereas the TIK
// `You have {# unread messages}` only produces a complete ICU for languages like
// Japanese, Korean and others that only support the "other" cardinal plural rule.
// For English, the TIK `You have {# unread messages}` would require an addiotional
// "one" rule that can't be produced from the TIK.
// TIKs containing the `{ordinal}` placeholder like
// `You're {ordinal} in the waiting queue` never do either: the ordinal may depend
// on a gender or case that the TIK doesn't give, such as 1er and 1re in French.
// Neither do TIKs containing the `{name}` placeholder, whose gender may change
// the sentence, such as "Анна получила" and "Иван получил" in Russian.
// Other placeholders like `Today is {date-full}` always produce complete ICU messages.
func ProducesCompleteICU(locale locale.Tag, t tikgo.TIK) bool {
	cardReq, _ := plural.LocaleCategories(locale)
	cardOtherOnly := cardReq == plural.Categories{Other: true}
	for _, t := range t.Tokens {
		switch t.Type {
		case tikgo.TokenTypeCardinalPluralStart:
			if !cardOtherOnly {
				return false
			}
		case tikgo.TokenTypeOrdinal, tikgo.TokenTypeTextWithGender:
			return false
		}
	}
	return true
}

var (
	regexpOldCurrency  = regexp.MustCompile(`(\bnumber\s*,\s*)::currency/auto(\s*\})`)
	regexpGenderOfName = regexp.MustCompile(
		`\{var\d+_gender, select, other \{(\{var\d+\})\}\}`)
)

// UpgradeCurrency returns the ICU message icu with the number style currency in place
// of the skeleton ::currency/auto, which Toki up to v0.8.5 wrote for a {currency}
// and translations copied. ICU doesn't accept it.
func UpgradeCurrency(icu string) string {
	return regexpOldCurrency.ReplaceAllString(icu, "${1}currency$2")
}

// HasOldEncoding reports whether icu, which went through [UpgradeCurrency], is the
// message that Toki up to v0.8.5 wrote for the TIK whose message is now expected.
// It gave each {ordinal} the English suffix "th", and a {name} no select on its gender.
func HasOldEncoding(icu, expected string) bool {
	return icu != expected && regexpGenderOfName.ReplaceAllString(expected, "$1") ==
		strings.ReplaceAll(icu, ", selectordinal, other {#th}}", ", ordinal}")
}
