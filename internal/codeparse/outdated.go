package codeparse

import "github.com/romshark/toki/internal/arb"

// Custom attributes of an outdated message, a blank message whose TIK
// replaced a translated one.
const (
	// AttrPreviousSource holds the source message of the replaced TIK.
	AttrPreviousSource = "x-previous-source"
	// AttrPreviousMessage holds the translation of the replaced TIK.
	AttrPreviousMessage = "x-previous-message"
)

// Previous returns the previous translation of msg and its source message.
// ok reports whether msg is outdated.
func Previous(msg arb.Message) (source, message string, ok bool) {
	if msg.ICUMessage != "" {
		return "", "", false
	}
	source, _ = msg.CustomAttributes[AttrPreviousSource].(string)
	message, _ = msg.CustomAttributes[AttrPreviousMessage].(string)
	return source, message, message != ""
}

// SetPrevious makes msg outdated with message, the translation of source.
func SetPrevious(msg *arb.Message, source, message string) {
	if msg.CustomAttributes == nil {
		msg.CustomAttributes = make(map[string]any, 2)
	}
	msg.CustomAttributes[AttrPreviousSource] = source
	msg.CustomAttributes[AttrPreviousMessage] = message
}

// ClearPrevious removes the previous translation of msg
// and reports whether it had one.
func ClearPrevious(msg *arb.Message) bool {
	_, hasSource := msg.CustomAttributes[AttrPreviousSource]
	_, hasMessage := msg.CustomAttributes[AttrPreviousMessage]
	delete(msg.CustomAttributes, AttrPreviousSource)
	delete(msg.CustomAttributes, AttrPreviousMessage)
	return hasSource || hasMessage
}
