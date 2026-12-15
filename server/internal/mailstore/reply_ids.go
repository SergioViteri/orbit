package mailstore

import (
	"log/slog"
	"regexp"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// Some mail programs break the IDs of References (or, more rarely, of In-Reply-To and Message-ID) as they fold the
// header: they fold inside an ID, or leave one unclosed so that the next one is glued to it ("<a <b@x>"). The
// parser keeps them as they came, and the message builder refuses an ID with a line break, a bracket or a space, so
// a reply to such a message failed to build (build_failed) and was never sent.

// folding is a line break and the blanks that follow it: unfolding drops them, they were never part of the ID.
var folding = regexp.MustCompile(`[\r\n]+[ \t]*`)

// messageIDs is the message IDs a stored value holds, without brackets: unfolded, split at blanks and brackets,
// and kept only when shaped left@right with no control character. The rest is dropped.
func messageIDs(value string) []string {
	pieces := strings.FieldsFunc(folding.ReplaceAllString(value, ""), func(r rune) bool {
		return r == '<' || r == '>' || r == ' ' || r == '\t'
	})
	ids := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		left, right, ok := strings.Cut(piece, "@")
		if !ok || left == "" || right == "" || strings.Contains(right, "@") ||
			strings.IndexFunc(piece, func(r rune) bool { return r < 0x20 || r >= 0x7f && r <= 0x9f }) >= 0 {
			continue
		}
		ids = append(ids, piece)
	}
	return ids
}

// repairParentIDs mends the thread IDs of the message a reply answers and drops what cannot be mended, so a broken
// ID never blocks the reply: a Message-ID or In-Reply-To that does not hold exactly one ID becomes absent (the
// reply then goes as it would to a parent without it), and References keeps the IDs it holds.
func repairParentIDs(parent *releaseParent, messageID id.ID) {
	repaired := false
	unchanged := func(value string, ids []string) bool {
		return len(ids) == 1 && bracketed(ids[0]) == bracketed(value)
	}
	one := func(value *string) *string {
		if value == nil || *value == "" {
			return nil
		}
		ids := messageIDs(*value)
		if unchanged(*value, ids) {
			return value
		}
		repaired = true
		if len(ids) != 1 {
			return nil
		}
		return &ids[0]
	}
	parent.messageIDHeader = one(parent.messageIDHeader)
	parent.inReplyTo = one(parent.inReplyTo)
	references := make([]string, 0, len(parent.references))
	for _, ref := range parent.references {
		ids := messageIDs(ref)
		if !unchanged(ref, ids) {
			repaired = true
		}
		references = append(references, ids...)
	}
	parent.references = references
	if repaired {
		slog.Info("mail reply: repaired the broken thread IDs of the parent", "message_id", messageID.String())
	}
}
