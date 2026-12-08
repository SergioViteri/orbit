package mailstore

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Zacatrus patch (sistemas/orbit-parches): moving a thread into Spam hands each message it received to rspamd's
// controller (POST /learnspam, the raw message, the password in the Password field); moving it out of Spam to the
// inbox or the archive teaches ham. Other moves teach nothing. The controller is ZACA_RSPAMD_CONTROLLER_URL.
func TestZacaMovesIntoAndOutOfSpamTeachRspamd(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := itSetup(t, database)
		type learned struct {
			path, password string
			body           []byte
		}
		got := make(chan learned, 8)
		fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			got <- learned{r.URL.Path, r.Header.Get("Password"), body}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"success":true}`))
		}))
		defer fake.Close()
		t.Setenv("ZACA_RSPAMD_CONTROLLER_URL", fake.URL+"/")
		t.Setenv("ZACA_RSPAMD_PASSWORD", "secret")
		raw := itFirst()
		f.deliver(raw)
		threads := f.threads()
		if len(threads) != 1 {
			t.Fatalf("threads: %+v", threads)
		}
		threadID, err := parseID(threads[0].id)
		if err != nil {
			t.Fatal(err)
		}
		move := func(folder MailFolder) {
			t.Helper()
			if _, err := f.store.UpdateThreads(f.ctx, f.workspace, f.owner, []id.ID{threadID},
				&ThreadChange{Folder: &folder}); err != nil {
				t.Fatal(err)
			}
		}
		next := func(want string) learned {
			t.Helper()
			select {
			case lesson := <-got:
				if lesson.path != want || lesson.password != "secret" || !bytes.Equal(lesson.body, raw) {
					t.Fatalf("rspamd got %s (password %q, %d bytes), want %s with the raw message",
						lesson.path, lesson.password, len(lesson.body), want)
				}
				return lesson
			case <-time.After(3 * time.Second):
				t.Fatalf("rspamd got no %s within 3 s", want)
			}
			return learned{}
		}
		move(MailFolderSpam)
		next("/learnspam")
		move(MailFolderInbox)
		next("/learnham")
		// Archiving from the inbox, trashing and restoring teach nothing; back into Spam teaches spam again.
		move(MailFolderArchive)
		move(MailFolderTrash)
		if _, err := f.store.UpdateThreads(f.ctx, f.workspace, f.owner, []id.ID{threadID},
			&ThreadChange{Restore: true}); err != nil {
			t.Fatal(err)
		}
		move(MailFolderSpam)
		next("/learnspam")
		if len(got) != 0 {
			t.Fatalf("other moves taught rspamd: %d lessons", len(got))
		}
		// Out of Spam to the archive is ham too.
		move(MailFolderArchive)
		next("/learnham")
	})
}
