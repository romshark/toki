package codeparse

import "github.com/romshark/toki/internal/arb"

// AttrDraft is the message attribute that holds an invalid edit
// from the editor until it's valid.
const AttrDraft = "x-draft"

// Draft returns the draft of msg, if it has one.
func Draft(msg arb.Message) (draft string, ok bool) {
	draft, ok = msg.CustomAttributes[AttrDraft].(string)
	return draft, ok
}

// SetDraft sets the draft of msg.
func SetDraft(msg *arb.Message, draft string) {
	if msg.CustomAttributes == nil {
		msg.CustomAttributes = make(map[string]any, 1)
	}
	msg.CustomAttributes[AttrDraft] = draft
}

// ClearDraft removes the draft of msg and reports whether it had one.
func ClearDraft(msg *arb.Message) bool {
	_, ok := msg.CustomAttributes[AttrDraft]
	delete(msg.CustomAttributes, AttrDraft)
	return ok
}
