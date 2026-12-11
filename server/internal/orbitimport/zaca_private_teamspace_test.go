// Zacatrus patch (ZACA-GO.md): private teamspaces. This test compiles on upstream on purpose (upstream's symbols
// and raw SQL for the zaca_ table only), so that "without the patch" it fails instead of not compiling.

package orbitimport

import (
	"context"
	"testing"

	"github.com/coollabsio/orbit/server/internal/pages"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/workspaceexport"
)

// TestZacaAnImportAddsNoRowToAPrivateTeamspaceTheImporterDoesNotSee: createDatabasePage reads the columns of the
// destination database without the visibility filter, so the row store it ends in is what must refuse a database
// that went into a private teamspace since the previous import.
func TestZacaAnImportAddsNoRowToAPrivateTeamspaceTheImporterDoesNotSee(t *testing.T) {
	eachBackend(t, false, func(t *testing.T, h *harness) {
		ctx := context.Background()
		exec := func(query string, args ...any) {
			t.Helper()
			if _, err := h.database.Pool().ExecContext(ctx, query, args...); err != nil {
				t.Fatalf("%s: %v", query, err)
			}
		}
		now := timestamp.Now()
		ofi := id.New()
		exec("INSERT INTO teamspaces (id, workspace_id, name, position, version, created_at, updated_at) "+
			"VALUES ($1, $2, 'Ofi', 1, 0, $3, $4)", ofi, h.workspaceID, now, now)
		database, err := h.service.pages.Create(ctx, h.workspaceID, h.ownerID, pages.CreatePage{Title: "Secret table",
			Kind: pages.KindDatabase, Space: pages.SpaceRequest{TeamspaceID: &ofi}}, "test", now)
		if err != nil {
			t.Fatal(err)
		}
		exec("CREATE TABLE IF NOT EXISTS zaca_teamspace_private (teamspace_id TEXT PRIMARY KEY, " +
			"workspace_id TEXT NOT NULL, created_by TEXT, created_at BIGINT NOT NULL)")
		exec("INSERT INTO zaca_teamspace_private (teamspace_id, workspace_id, created_by, created_at) "+
			"VALUES ($1, $2, $3, 1)", ofi.String(), h.workspaceID.String(), h.ownerID.String())

		row := func(userID id.ID) error {
			r := &run{importID: id.New(), workspaceID: h.workspaceID, userID: userID, sourceWorkspaceID: id.New().String(),
				mode: workspaceexport.ModeFull, job: ctx, requestID: "test"}
			return h.service.createDatabasePage(ctx, r, id.New(), pages.CreatePage{Kind: pages.KindPage, Title: "Row",
				ParentID: &database.ID}, Page{DatabaseCells: []databaseCell{}, CreatedAt: now.String()})
		}
		rows := func() int64 { return h.count("SELECT COUNT(*) FROM pages WHERE parent_id = $1", database.ID) }
		if err := row(h.bobID); err == nil || rows() != 0 {
			t.Errorf("Bob, not in the private teamspace, imported a row into it: %v, %d rows", err, rows())
		}
		if err := row(h.ownerID); err != nil || rows() != 1 {
			t.Errorf("the owner's row: %v, %d rows", err, rows())
		}
	})
}
