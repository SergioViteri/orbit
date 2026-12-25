// Zacatrus patch (ZACA-GO.md): private teamspaces. This test compiles on upstream on purpose (upstream's symbols
// and raw SQL for the zaca_ tables only), so that "without the patch" it fails instead of not compiling.

package workspaceexport_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/coollabsio/orbit/server/internal/databases"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// TestZacaAFullExportLeavesOutThePrivateTeamspacesTheRequesterDoesNotSee: a custom role may let a plain member
// export the whole workspace. The archive holds page bodies, previous versions (history/) and database cells: none
// of a private teamspace may be in it unless the member is listed there, not even as the text of a relation,
// rollup or formula of an open database.
func TestZacaAFullExportLeavesOutThePrivateTeamspacesTheRequesterDoesNotSee(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := setup(t, database)
		ctx := context.Background()
		now := timestamp.Now()
		role := id.New()
		f.exec("INSERT INTO workspace_roles (id, workspace_id, name, permissions, version, created_at, updated_at) "+
			"VALUES ($1, $2, 'Exporter', $3, 0, $4, $5)", role, f.ws, `["workspace.export"]`, now, now)
		aliceID, alice := f.member("alice@example.com", "member")
		bobID, bob := f.member("bob@example.com", "member")
		f.exec("UPDATE memberships SET custom_role_id = $1 WHERE user_id IN ($2, $3)", role, aliceID, bobID)

		// Ofi, private, with Alice listed: raw SQL instead of the patch's routes (see the file comment).
		ofi := id.New()
		f.exec("INSERT INTO teamspaces (id, workspace_id, name, position, version, created_at, updated_at) "+
			"VALUES ($1, $2, 'ZACAMARK Ofi', 1, 0, $3, $4)", ofi, f.ws, now, now)
		f.exec("CREATE TABLE IF NOT EXISTS zaca_teamspace_private (teamspace_id TEXT PRIMARY KEY, " +
			"workspace_id TEXT NOT NULL, created_by TEXT, created_at BIGINT NOT NULL)")
		f.exec("CREATE TABLE IF NOT EXISTS zaca_teamspace_members (teamspace_id TEXT NOT NULL, " +
			"workspace_id TEXT NOT NULL, user_id TEXT NOT NULL, created_at BIGINT NOT NULL, PRIMARY KEY (teamspace_id, user_id))")
		f.exec("INSERT INTO zaca_teamspace_private (teamspace_id, workspace_id, created_by, created_at) "+
			"VALUES ($1, $2, $3, 1)", ofi.String(), f.ws.String(), f.ownerID.String())
		f.exec("INSERT INTO zaca_teamspace_members (teamspace_id, workspace_id, user_id, created_at) "+
			"VALUES ($1, $2, $3, 1)", ofi.String(), f.ws.String(), aliceID.String())

		page := func(body string) id.ID {
			t.Helper()
			return id.MustParse(f.json(f.owner, "POST", f.path("/pages"), body, 201)["id"].(string))
		}
		note := page(fmt.Sprintf(`{"title":"ZACAMARK note","teamspace_id":%q}`, ofi))
		f.exec("INSERT INTO page_versions (id, workspace_id, page_id, title, content_json, kind, created_by, created_at) "+
			"VALUES ($1, $2, $3, 'ZACAMARK old title', '[]', 'import', $4, $5)", id.New(), f.ws, note, f.ownerID, now)
		hidden := page(fmt.Sprintf(`{"title":"ZACAMARK table","kind":"database","teamspace_id":%q}`, ofi))
		open := page(`{"title":"Orders","kind":"database"}`)
		store := databases.NewStore(database)
		row, err := store.CreateRow(ctx, f.ws, hidden, f.ownerID, databases.NewRow{Title: "ZACAMARK row"}, "test", now)
		if err != nil {
			t.Fatal(err)
		}
		property := func(name string, kind databases.PropertyType, config string) id.ID {
			t.Helper()
			if _, err := store.CreateProperty(ctx, f.ws, open, f.ownerID, databases.NewProperty{Name: &name, Type: kind,
				Config: json.RawMessage(config)}, "test", now); err != nil {
				t.Fatal(err)
			}
			return id.MustParse(f.scalar("SELECT id FROM database_properties WHERE database_id = $1 AND name = $2", open, name))
		}
		relation := property("Link", databases.TypeRelation, fmt.Sprintf(`{"database_id":%q,"limit":"none","two_way":false}`, hidden))
		title := f.scalar("SELECT id FROM database_properties WHERE database_id = $1 AND type = 'title'", hidden)
		property("Names", databases.TypeRollup, fmt.Sprintf(
			`{"relation_property_id":%q,"target_property_id":%q,"function":"show_original"}`, relation, title))
		property("Formula", databases.TypeFormula, `{"expression":"prop(\"Names\")"}`)
		if _, err := store.CreateRow(ctx, f.ws, open, f.ownerID, databases.NewRow{Title: "Order 1",
			Values: []databases.RawValue{{PropertyID: relation, Value: []any{row.ID.String()}}}}, "test", now); err != nil {
			t.Fatal(err)
		}
		if _, err := store.RunComputedValuesJob(ctx, nil); err != nil {
			t.Fatal(err)
		}

		export := func(token string) archive {
			t.Helper()
			exportID := f.start(token)
			if err := f.run(exportID, 1); err != nil {
				t.Fatal(err)
			}
			response, entries := f.download(token, exportID)
			if response.Code != 200 {
				t.Fatalf("download: %d %s", response.Code, response.Body)
			}
			return entries
		}
		// Where the mark shows, by kind of entry.
		found := func(entries archive) (names, bodies, history, cells bool) {
			for name, data := range entries {
				marked := strings.Contains(string(data), "ZACAMARK")
				names = names || strings.Contains(name, "ZACAMARK")
				bodies = bodies || marked
				history = history || marked && strings.HasPrefix(name, "history/")
				cells = cells || marked && strings.HasPrefix(name, "pages/General/")
			}
			return
		}
		entries := export(bob)
		if _, ok := entries["pages/General/Orders.csv"]; !ok {
			t.Fatalf("Bob's export has no open database: %v", entries.names())
		}
		if names, bodies, history, cells := found(entries); names || bodies || history || cells {
			t.Errorf("Bob's export holds the private teamspace: names %v, bodies %v, history %v, cells %v (%v)",
				names, bodies, history, cells, entries.names())
		}
		// The probe is real: Alice, listed in Ofi, gets the page, its history and the titles in the open database.
		if names, bodies, history, cells := found(export(alice)); !names || !bodies || !history || !cells {
			t.Errorf("Alice's export: names %v, bodies %v, history %v, cells %v", names, bodies, history, cells)
		}
	})
}
