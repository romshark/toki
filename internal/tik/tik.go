package tik

import (
	"regexp"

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
	regexpOldOrdinal   = regexp.MustCompile(`(\{var\d+, )selectordinal, other \{#th\}\}`)
	regexpGenderOfName = regexp.MustCompile(
		`\{var\d+_gender, select, other \{(\{var\d+\})\}\}`)
)

// UpgradeArguments replaces the arguments in the ICU message icu that Toki up to
// v0.8.5 wrote for a {currency} and an {ordinal}, and that translations copied.
// A {currency} had the skeleton ::currency/auto, which ICU doesn't accept,
// and an {ordinal} had the English suffix "th" in every locale.
func UpgradeArguments(icu string) string {
	icu = regexpOldCurrency.ReplaceAllString(icu, "${1}currency$2")
	return regexpOldOrdinal.ReplaceAllString(icu, "${1}ordinal}")
}

// LacksGender reports whether icu, which went through [UpgradeArguments], is expected
// without its selects on the gender of a {name}, which Toki up to v0.8.5 didn't write.
func LacksGender(icu, expected string) bool {
	return icu != expected && icu == regexpGenderOfName.ReplaceAllString(expected, "$1")
}
