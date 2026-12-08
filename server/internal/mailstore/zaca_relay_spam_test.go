package mailstore

import (
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Zacatrus patch (sistemas/orbit-parches): the filter in front of Orbit (rspamd) marks spam with `X-Spam: Yes`;
// such a message goes to Spam like a DMARC failure, and does not join an inbox thread. Without the field, with
// `No`, with a look-alike field, with the text in the subject or the body, or folded into another field, it is
// filed as usual.
func TestZacaRelaySpamFieldFilesTheMessageAsSpam(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := itSetup(t, database)
		from := "Ann <ann@sender.test>"
		f.deliver(itFirst())
		f.deliver(itMail(from, "no@sender.test", "X-Spam: No\r\n", "Lunch on Friday", "Are you coming?"))
		f.deliver(itMail(from, "status@sender.test", "X-Spam-Status: Yes, score=9\r\n", "Lunch on Monday", "Soup."))
		f.deliver(itMail(from, "subject@sender.test", "", "X-Spam: Yes", "A subject is not a field."))
		f.deliver(itMail(from, "body@sender.test", "", "Lunch on Tuesday", "X-Spam: Yes\r\nA body is not a field."))
		f.deliver(itMail(from, "folded@sender.test", "X-Relay: a\r\n X-Spam: Yes\r\n", "Lunch on Wednesday", "Folded."))
		f.deliver(itMail(from, "spam@sender.test", "In-Reply-To: <first@sender.test>\r\nX-Spam: Yes\r\n",
			"Re: Invoice for October", "Cheap watches."))
		f.deliver(itMail(from, "lower@sender.test", "x-spam:yes\r\n", "Lunch on Thursday", "Cheap pills."))
		f.deliver(itMail(from, "score@sender.test", "X-Spam : YES, score=9\r\n", "Lunch on Saturday", "Cheap cars."))
		threads := f.threads()
		if len(threads) != 9 {
			t.Fatalf("the spam does not join the inbox thread: %d threads %+v", len(threads), threads)
		}
		if threads[0].count != 1 {
			t.Fatalf("the spam joined the inbox thread: %+v", threads[0])
		}
		for i, thread := range threads {
			want := "inbox"
			if i >= 6 {
				want = "spam"
			}
			if thread.folder != want {
				t.Errorf("thread %d (%s): %s, want %s", i, thread.subject, thread.folder, want)
			}
		}
	})
}
