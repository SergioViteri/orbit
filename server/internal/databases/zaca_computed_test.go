// Zacatrus patch (ZACA-GO.md): private teamspaces. This test compiles on upstream on purpose (upstream's symbols
// and raw SQL for the zaca_ table only), so that "without the patch" it fails instead of not compiling.

package databases

import (
	"context"
	"fmt"
	"testing"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
)

// TestZacaARollupOverAPrivateTeamspaceIsNotStored: a stored rollup or formula is computed once and served to
// every reader of its database, so a relation into a database of a private teamspace may not feed one (upstream
// keeps a user's private database out the same way, with the same reason). On upstream the rollup is stored.
func TestZacaARollupOverAPrivateTeamspaceIsNotStored(t *testing.T) {
	testdb.EachBackend(t, func(t *testing.T, database *db.Database) {
		f := newFixture(t, database)
		tasks := f.rlDatabase(t, "Tasks")
		diary := f.rlDatabase(t, "Diary")
		// Diary moves to Ofi, a private teamspace (raw SQL instead of the patch's routes: see the file comment).
		ofi := id.New()
		now := timestamp.Now()
		f.exec(t, "INSERT INTO teamspaces (id, workspace_id, name, position, version, created_at, updated_at) "+
			"VALUES ($1, $2, 'Ofi', 1, 0, $3, $4)", ofi, f.workspace, now, now)
		f.exec(t, "UPDATE pages SET teamspace_id = $1 WHERE id = $2", ofi, diary)
		f.exec(t, "CREATE TABLE IF NOT EXISTS zaca_teamspace_private (teamspace_id TEXT PRIMARY KEY, "+
			"workspace_id TEXT NOT NULL, created_by TEXT, created_at INTEGER NOT NULL)")
		f.exec(t, "INSERT INTO zaca_teamspace_private (teamspace_id, workspace_id, created_by, created_at) "+
			"VALUES ($1, $2, $3, 1)", ofi.String(), f.workspace.String(), f.owner.String())
		secret := rlID(t, f.rlRelate(t, tasks, "Secret", diary, false))
		size := rlID(t, f.rlAddProperty(t, f.owner, diary, "Size", TypeNumber, ""))
		private := rlID(t, f.rlAddProperty(t, f.owner, tasks, "Private", TypeRollup, fmt.Sprintf(
			`{"relation_property_id":%q,"target_property_id":%q,"function":"count_all"}`, secret, size)))
		entry := f.rlRow(t, f.owner, diary, "Dear diary", fmt.Sprintf(`{%q: 3}`, size))
		f.rlRow(t, f.owner, tasks, "Write", fmt.Sprintf(`{%q: [%q]}`, secret, entry))

		ctx := context.Background()
		if _, err := f.store.RunComputedValuesJob(ctx, nil); err != nil {
			t.Fatal(err)
		}
		page, err := f.store.QueryView(ctx, UTCScope(f.workspace, f.owner), tasks, ViewQuery{
			Config: &ViewConfig{Sorts: []ViewSort{{PropertyID: private}}}})
		if err != nil {
			t.Fatal(err)
		}
		if page.engine != engineMemory || page.blocker.Reason != "related pages that some readers cannot read" {
			t.Errorf("a rollup over a database of a private teamspace: %s (%v)", page.engine, page.blocker)
		}
		var stored int64
		if err := database.Pool().QueryRowContext(ctx, "SELECT COUNT(*) FROM page_computed_values WHERE property_id = $1",
			private).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if stored != 0 {
			t.Errorf("%d stored values of a rollup over a private teamspace", stored)
		}
	})
}
