package mailstore

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// A Reply or Forward from the menu of one message names it; the thread's one draft answers another message, so it
// is refused (409 draft_other_message) and left as it was, instead of coming back as if it answered that one.
func TestZacaDraftOfAnotherMessageIsNotReturned(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newDraftFixture(t, database)
		ctx := context.Background()
		// a second message in the thread
		_, second, _ := f.deliver(f.team, "Re: Plans")
		f.exec("UPDATE mail_thread_messages SET thread_id = $1 WHERE message_id = $2", f.thread, second)
		of := func(mode DraftMode, message *id.ID) (Draft, bool, error) {
			return f.store.CreateDraft(ctx, f.ann, f.workspace, NewDraft{Mode: mode, ThreadID: &f.thread,
				ParentMessageID: message})
		}
		reply, created, err := of(DraftModeReply, &f.message)
		if err != nil || !created || reply.ParentMessageID == nil || *reply.ParentMessageID != f.message {
			t.Fatal(err, created, reply.ParentMessageID)
		}
		for _, mode := range []DraftMode{DraftModeReply, DraftModeReplyAll, DraftModeForward, DraftModeForwardAttached} {
			_, _, err = of(mode, &second)
			draftsWantErr(t, err, Conflict("draft_other_message"))
		}
		kept := draftsMust(f.store.GetDraft(ctx, f.ann, reply.ID))
		if kept.Mode != DraftModeReply || kept.Version != reply.Version || len(kept.Files) != 0 {
			t.Fatal(kept.Mode, kept.Version, kept.Files)
		}
		// the same message: the draft, in the mode asked
		forward, created, err := of(DraftModeForward, &f.message)
		if err != nil || created || forward.ID != reply.ID || forward.Mode != DraftModeForward {
			t.Fatal(err, created, forward.Mode)
		}
		// no message named (the reply row, R / A / F): the thread's draft, as before
		again, created, err := of(DraftModeReply, nil)
		if err != nil || created || again.ID != reply.ID {
			t.Fatal(err, created)
		}
		// once it is gone, the other message can be answered
		if err := f.store.DeleteDraft(ctx, f.ann, reply.ID); err != nil {
			t.Fatal(err)
		}
		other, created, err := of(DraftModeForward, &second)
		if err != nil || !created || other.ParentMessageID == nil || *other.ParentMessageID != second {
			t.Fatal(err, created)
		}
	})
}
