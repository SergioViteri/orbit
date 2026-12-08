package mailstore

import (
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// Zacatrus patch (sistemas/orbit-parches in the Orquestador's repo): a send-only domain (a row in
// zaca_mail_send_only) sends while its MX points elsewhere; any other domain still waits for inbound.
func TestZacaSendOnlyDomainSendsWithoutInbound(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newS1Fixture(t, database)
		domain := f.domain(f.first, "zacatrus.test")
		// Verified, with an active key and a route, but the MX stays at the other provider.
		report := UnknownDnsReport()
		report.Verify = RecordOk
		if _, err := f.store.RecordDnsReport(f.ctx, domain.ID, report, timestamp.Now()); err != nil {
			t.Fatal(err)
		}
		if ok, err := f.store.ActivateDkim(f.ctx, domain.ID, domain.Dkim.Selector, timestamp.Now()); err != nil || !ok {
			t.Fatal(ok, err)
		}
		route := id.New()
		f.exec("INSERT INTO mail_send_routes (id, workspace_id, name, kind, secrets, settings, created_at, updated_at) "+
			"VALUES ($1, NULL, 'Relay', 'smtp', $2, '{\"spf\":\"include:relay.test\"}', 1, 1)", route, []byte{0})
		f.exec("UPDATE instance_settings SET mail_send_route_id = $1 WHERE id = 1", route)
		readiness := func() NotReadyReason {
			ready, err := f.store.SendReadiness(f.ctx, domain.ID, nil)
			if err != nil {
				t.Fatal(err)
			}
			return ready.Reason
		}
		if got := readiness(); got != NotReadyInboundNotLive {
			t.Fatalf("without the row: %q, want inbound_not_live", got)
		}
		f.exec("CREATE TABLE IF NOT EXISTS zaca_mail_send_only (name TEXT PRIMARY KEY)")
		f.exec("INSERT INTO zaca_mail_send_only (name) VALUES ('another.test')")
		if got := readiness(); got != NotReadyInboundNotLive {
			t.Fatalf("another domain does not count: %q", got)
		}
		f.exec("INSERT INTO zaca_mail_send_only (name) VALUES ('zacatrus.test')")
		if got := readiness(); got != "" {
			t.Fatalf("send-only domain: %q, want ready", got)
		}
	})
}

// Zacatrus patch: a send-only domain keeps its mailboxes at the other provider, so mail to it goes by the route
// even with its MX right (IsLocalDomain is false). Without the row the same domain stays local, as upstream.
func TestZacaSendOnlyDomainIsNotLocal(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newS1Fixture(t, database)
		domain := f.domain(f.first, "zacatrus.test")
		f.verified(domain)
		local := func() bool {
			ok, err := f.store.IsLocalDomain(f.ctx, "zacatrus.test")
			if err != nil {
				t.Fatal(err)
			}
			return ok
		}
		if !local() {
			t.Fatal("without the row the domain is local, as in upstream")
		}
		f.exec("CREATE TABLE IF NOT EXISTS zaca_mail_send_only (name TEXT PRIMARY KEY)")
		f.exec("INSERT INTO zaca_mail_send_only (name) VALUES ('another.test')")
		if !local() {
			t.Fatal("another domain does not count")
		}
		f.exec("INSERT INTO zaca_mail_send_only (name) VALUES ('zacatrus.test')")
		if local() {
			t.Fatal("a send-only domain is not local: its recipients go by the route")
		}
	})
}
