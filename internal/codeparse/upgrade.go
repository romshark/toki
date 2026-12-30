package codeparse

import (
	"fmt"

	"github.com/romshark/toki/internal/arb"
	"github.com/romshark/toki/internal/icu"
	tikutil "github.com/romshark/toki/internal/tik"
)

// upgradeMessages rewrites the messages of scan that Toki up to v0.8.5 encoded
// in another way than [tik.ICUTranslator] does now. Must be called after both
// CollectARBFiles and collectTexts.
func (p *Parser) upgradeMessages(scan *Scan) error {
	for c := range scan.Catalogs.SeqRead() {
		changed := false
		for id, msg := range c.ARB.Messages {
			message := msg.ICUMessage
			if msg.ICUMessageError == nil { // toki apply replaces invalid ones.
				message = tikutil.UpgradeArguments(message)
			}
			if i, ok := scan.TextIndexByID.Get(id); ok &&
				c.ARB.Locale == scan.DefaultLocale {
				expected := p.icuTranslator.TIK2ICU(scan.Texts.At(i).TIK)
				if tikutil.LacksGender(message, expected) {
					message = expected
				}
			}
			attributes := upgradeAttributes(&msg)
			if message == msg.ICUMessage && !attributes {
				continue
			}
			if message != msg.ICUMessage {
				tokens, err := icu.Tokenize(p.icuDecoder, c.ARB.Locale, nil, message)
				if err != nil {
					return fmt.Errorf("upgrading message %s: %w", id, err)
				}
				msg.ICUMessage, msg.ICUMessageTokens = message, tokens
			}
			c.ARB.Messages[id] = msg
			changed = true
		}
		if changed {
			c.CountIncomplete()
		}
	}
	return nil
}

// upgradeAttributes upgrades the draft and the previous translation of msg
// and reports whether it changed them.
func upgradeAttributes(msg *arb.Message) (changed bool) {
	for _, name := range []string{AttrDraft, AttrPreviousSource, AttrPreviousMessage} {
		old, _ := msg.CustomAttributes[name].(string)
		if upgraded := tikutil.UpgradeArguments(old); upgraded != old {
			msg.CustomAttributes[name] = upgraded
			changed = true
		}
	}
	return changed
}
