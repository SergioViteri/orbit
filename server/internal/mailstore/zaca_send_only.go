// Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): send-only mail domains.
//
// Upstream sends from a domain only while its MX points to Orbit (SendReadiness, inbound_not_live). A send-only
// domain keeps its mail at another provider (zacatrus.es stays in Gmail, which forwards a copy to Orbit) and still
// sends from Orbit through its route, signed with its DKIM key. The list is the table zaca_mail_send_only (one
// lowercase domain name per row). Orbit only reads it and never creates it: without the table, or on any error,
// no domain is send-only and upstream behaviour holds. Removing the patch leaves an unused table behind.
//
// Mail to a send-only domain never stays here (IsLocalDomain): its mailboxes live at the other provider, so its
// recipients go out by the route like any outside domain's, even when its MX check is OK or the address has a
// mailbox in Orbit. Delivered here, mail to a colleague without an Orbit mailbox bounced with
// 5.1.1 No such user here.

package mailstore

import (
	"context"
	"log/slog"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/db"
)

// zacaIsSendOnly is whether name is a send-only domain.
func zacaIsSendOnly(ctx context.Context, database *db.Database, name string) bool {
	var count int64
	err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM zaca_mail_send_only WHERE name = $1",
		strings.ToLower(name)).Scan(&count)
	return err == nil && count > 0
}

// zacaTakesMailHere is whether mail to name, a domain of this instance, may be delivered here: not when it is
// send-only.
func zacaTakesMailHere(ctx context.Context, database *db.Database, name string) bool {
	if zacaIsSendOnly(ctx, database, name) {
		slog.Debug("zaca send-only domain: its recipients go by the route", "domain", name)
		return false
	}
	return true
}
