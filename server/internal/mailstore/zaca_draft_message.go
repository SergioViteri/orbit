package mailstore

import "github.com/coollabsio/orbit/server/internal/platform/id"

// zacaDraftOfOtherMessage is true when the member's draft of a thread answers another message than the one a Reply
// or Forward from the menu of one message names. Returning that draft would answer the wrong message without
// saying so, so CreateDraft refuses with Conflict("draft_other_message"); without a message named (the reply row,
// R / A / F) the draft of the thread is the answer, as always.
func zacaDraftOfOtherMessage(current Draft, asked *id.ID) bool {
	return asked != nil && (current.ParentMessageID == nil || *current.ParentMessageID != *asked)
}
