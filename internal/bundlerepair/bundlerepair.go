// Package bundlerepair repairs corrupt native-locale bundle messages
// (see [codeparse.CatalogStatistics.MessagesCorrupt]) by regenerating
// the ICU from the TIK.
//
// Corruption is specifically "TIK and ARB entry disagree" — locked-ICU
// mismatch or placeholder-metadata mismatch. Missing ARB entries for TIKs
// found in source code are NOT repaired here; that is `toki generate`'s job.
package bundlerepair

import (
	"github.com/romshark/cldr/locale"
	"github.com/romshark/icumsg"
	tik "github.com/romshark/tik/tik-go"
	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/codeparse"
	tikutil "github.com/romshark/toki/internal/tik"
)

// Repaired describes a single repaired message.
type Repaired struct {
	TIKID      string
	ICUMessage string
}

// Repair fixes corrupt native locale messages in the scan by fully
// regenerating them from the TIK (ICU text, placeholders, metadata).
// It modifies catalog.ARB.Messages in place.
// The caller is responsible for writing ARB files to disk afterward.
func Repair(
	scan *codeparse.Scan,
	tikICUTranslator *tik.ICUTranslator,
	icuTokenizer *icumsg.Tokenizer,
) []Repaired {
	var nativeCatalog *codeparse.Catalog
	for c := range scan.Catalogs.Seq() {
		if c.ARB.Locale == scan.DefaultLocale {
			nativeCatalog = c
			break
		}
	}
	if nativeCatalog == nil {
		return nil
	}

	defaultLocale := scan.DefaultLocale
	var repaired []Repaired
	for _, i := range scan.TextIndexByID.SeqRead() {
		t := scan.Texts.At(i)
		expectedICU := tikICUTranslator.TIK2ICU(t.TIK)

		msg := nativeCatalog.ARB.Messages[t.IDHash]
		corrupt := false
		switch {
		case msg.ICUMessage == "":
			// Missing, not corrupt — skip (generate handles it).
		case tikutil.ProducesCompleteICU(defaultLocale, t.TIK) &&
			msg.ICUMessage != expectedICU:
			corrupt = true
		case codeparse.PlaceholdersMismatch(t.TIK, msg):
			corrupt = true
		}
		if !corrupt {
			continue
		}

		// Rebuild the entire message from the TIK.
		newMsg := newARBMessage(t, expectedICU, defaultLocale, icuTokenizer)
		nativeCatalog.ARB.Messages[t.IDHash] = newMsg
		repaired = append(repaired, Repaired{TIKID: t.IDHash, ICUMessage: expectedICU})
	}
	nativeCatalog.MessagesCorrupt.Store(0)
	return repaired
}

// newARBMessage builds a complete arb.Message from a codeparse.Text.
func newARBMessage(
	text codeparse.Text, icuMsg string,
	locale locale.Tag, icuTokenizer *icumsg.Tokenizer,
) arb.Message {
	var icuTokens []icumsg.Token
	tokens, err := icuTokenizer.Tokenize(locale, nil, icuMsg)
	if err == nil {
		icuTokens = tokens
	}

	return arb.Message{
		ID:               text.IDHash,
		ICUMessage:       icuMsg,
		ICUMessageTokens: icuTokens,
		Description:      text.Description(),
		Type:             arb.MessageTypeText,
		Context:          text.Context(),
		Placeholders:     codeparse.Placeholders(text.TIK),
	}
}
