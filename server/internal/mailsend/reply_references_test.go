package mailsend

// A reply to a message whose References or In-Reply-To came broken by the sender's mail program (an ID folded in
// the middle, or one left unclosed and glued to the next) is sent with the IDs mended, not held as build_failed.

import (
	"net/netip"
	"slices"
	"testing"

	"github.com/coollabsio/orbit/server/internal/mail"
	"github.com/coollabsio/orbit/server/internal/mailintake"
	"github.com/coollabsio/orbit/server/internal/mailstore"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

// receive delivers raw to team@one.test and returns the message and its thread.
func (f *deliverFixture) receive(raw string) (id.ID, id.ID) {
	f.t.Helper()
	from := "carl@sender.test"
	receipts, err := f.intake.Accept(f.ctx, mailintake.InboundMessage{Source: mailintake.Source{
		Kind: mailintake.SourceSmtp}, Raw: []byte(raw), MailFrom: &from, Recipients: []mailintake.Recipient{{
		Kind: mailintake.RecipientMailbox, WorkspaceID: f.workspace, AddressID: f.address, Rcpt: "team@one.test"}},
		PeerIP: netip.MustParseAddr("192.0.2.1"), Helo: "mx.sender.test"})
	if err != nil || len(receipts) != 1 {
		f.t.Fatalf("accept: %v %v", receipts, err)
	}
	if _, err := f.mail.Ingest(f.ctx, receipts[0], timestamp.Now()); err != nil {
		f.t.Fatal(err)
	}
	message := id.MustParse(f.text("SELECT id FROM mail_messages WHERE receipt_id = $1", receipts[0]))
	return message, id.MustParse(f.text("SELECT thread_id FROM mail_thread_messages WHERE message_id = $1", message))
}

func TestReplyMendsTheBrokenThreadIDsOfTheParent(t *testing.T) {
	for _, tc := range []struct {
		name, messageID, headers string
		references               []string
	}{{
		// One ID left unclosed with the next glued to it, then one folded in the middle.
		name: "unclosed_and_folded",
		headers: "References: <CAD3AHhMq7Xb2kLm9fRt0YwZe1Qv5uNs8Hc4Gd6Jp3Tz@mail.gmail.com>\r\n" +
			" <AKwAJQBSLAbe3Rk9Lm2Xp7Qz.3.1795746123296.Hmail.user <CANt9UrxQ4mZ8pL2wX7vR1kT6yN3sB5dF0gH9jC2eA@mail.gmail.com>\r\n" +
			" <AF2AXADzLFzq8Wp3Rn5Tk1Ym.3.1796029204112.H\r\n mail.user@example.com>\r\n",
		references: []string{"CAD3AHhMq7Xb2kLm9fRt0YwZe1Qv5uNs8Hc4Gd6Jp3Tz@mail.gmail.com",
			"CANt9UrxQ4mZ8pL2wX7vR1kT6yN3sB5dF0gH9jC2eA@mail.gmail.com",
			"AF2AXADzLFzq8Wp3Rn5Tk1Ym.3.1796029204112.Hmail.user@example.com", "parent@sender.test"},
	}, {
		// Folded in the middle with a tab.
		name: "folded_with_a_tab",
		headers: "References: <019001dd5a41$d5b6bd40$812437c0$@example.net>\r\n <CAD3AHhO-YYuy8\r\n" +
			"\t2=S67QJWeH9kEbdiA4VnjrO5m2ZY6diGT4B5A@mail.gmail.com>\r\n",
		references: []string{"019001dd5a41$d5b6bd40$812437c0$@example.net",
			"CAD3AHhO-YYuy82=S67QJWeH9kEbdiA4VnjrO5m2ZY6diGT4B5A@mail.gmail.com", "parent@sender.test"},
	}, {
		// No References: the folded In-Reply-To stands for them.
		name:       "folded_in_reply_to",
		headers:    "In-Reply-To: <CAD3AHhO-YYuy8\r\n\t2=S67QJWeH9kEbdiA4VnjrO5m2ZY6diGT4B5A@mail.gmail.com>\r\n",
		references: []string{"CAD3AHhO-YYuy82=S67QJWeH9kEbdiA4VnjrO5m2ZY6diGT4B5A@mail.gmail.com", "parent@sender.test"},
	}, {
		// Nothing of the In-Reply-To is an ID: the reply goes as to a parent without it.
		name:       "in_reply_to_without_an_id",
		headers:    "In-Reply-To: <AKwAJQBSLAbe3Rk9Lm2Xp7Qz.3.1795746123296.H\r\n mail.user>\r\n",
		references: []string{"parent@sender.test"},
	}, {
		// The parent's own Message-ID folded in the middle.
		name:       "folded_message_id",
		messageID:  "<parent@sen\r\n der.test>",
		headers:    "References: <root@sender.test>\r\n",
		references: []string{"root@sender.test", "parent@sender.test"},
	}} {
		if tc.messageID == "" {
			tc.messageID = "<parent@sender.test>"
		}
		t.Run(tc.name, func(t *testing.T) {
			eachDeliverBackend(t, "refs", func(t *testing.T, f *deliverFixture) {
				f.replyToBrokenParent(tc.messageID, tc.headers, tc.references)
			})
		})
	}
}

// replyToBrokenParent receives a message with the Message-ID messageID and the headers, replies to it and checks
// the reply is sent with In-Reply-To parent@sender.test and references.
func (f *deliverFixture) replyToBrokenParent(messageID, headers string, references []string) {
	t := f.t
	t.Helper()
	parent, thread := f.receive("From: Carl <carl@sender.test>\r\nTo: team@one.test\r\nSubject: Order 42\r\n" +
		"Message-ID: " + messageID + "\r\nDate: Mon, 07 Dec 2026 10:00:00 +0000\r\n" + headers +
		"\r\nWhere is my order?\r\n")
	draft, _, err := f.mail.CreateDraft(f.ctx, f.membership, f.workspace, mailstore.NewDraft{
		Mode: mailstore.DraftModeReply, ThreadID: &thread, ParentMessageID: &parent})
	if err != nil {
		t.Fatal(err)
	}
	outbound, err := f.mail.SendDraft(f.ctx, f.membership, draft.ID, nil, timestamp.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.clearRuns()
	f.run(outbound.ID, outbound.ReleaseAt.Int64())

	if status, hold, _ := f.outbound(outbound.ID); status != "done" || hold != "" {
		t.Fatalf("outbound %s %s: want done", status, hold)
	}
	calls := f.fake.recorded()
	if len(calls) != 1 || !slices.Equal(calls[0].recipients, []string{"carl@sender.test"}) {
		t.Fatalf("calls %+v", calls)
	}
	sent, err := mail.Parse([]byte(calls[0].raw), mail.DefaultParseLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent.InReplyTo, []string{"parent@sender.test"}) {
		t.Fatalf("In-Reply-To %q", sent.InReplyTo)
	}
	if !slices.Equal(sent.References, references) {
		t.Fatalf("References %q\nwant %q", sent.References, references)
	}
}
