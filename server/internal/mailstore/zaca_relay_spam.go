// Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): the spam verdict of the filter in front of
// Orbit.
//
// Upstream files a received message as spam only when DMARC failed (or SPF failed without a DMARC policy). In front
// of our Orbit there is a filter (Postfix + rspamd, Orbit in relay mode) that also judges reputation, block lists
// and content, and writes its verdict the way rspamd's milter does: an `X-Spam: Yes` field. A message carrying
// that field is filed like a DMARC failure: in Spam, and it does not join a thread of the inbox.
//
// The field is trusted from anyone, on purpose: a sender who forges it only sends its own message to Spam. Our
// relay removes the copies a message brings with it (Postfix header_checks), so what Orbit sees is rspamd's
// verdict and not an upstream filter's.

package mailstore

import (
	"bytes"
	"log/slog"
)

// zacaRelaySpam is whether the header of raw has an X-Spam field whose value starts with "yes" (the field
// rspamd's milter adds to a message it judges spam). Only the header is read: it stops at the first empty line.
// A continuation line never counts as a field, and with the field repeated one "yes" is enough.
func zacaRelaySpam(raw []byte) bool {
	for len(raw) > 0 {
		line := raw
		if end := bytes.IndexByte(raw, '\n'); end >= 0 {
			line, raw = raw[:end], raw[end+1:]
		} else {
			raw = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) == 0 {
			return false
		}
		colon := bytes.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		name := bytes.TrimRight(line[:colon], " \t")
		value := bytes.TrimLeft(line[colon+1:], " \t")
		if bytes.EqualFold(name, []byte("x-spam")) && len(value) >= 3 && bytes.EqualFold(value[:3], []byte("yes")) {
			slog.Info("zaca: the relay marked the message as spam (X-Spam: Yes)")
			return true
		}
	}
	return false
}
