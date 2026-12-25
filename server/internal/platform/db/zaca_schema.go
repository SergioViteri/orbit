// Zacatrus patch (ZACA-GO.md / ZACA-CHANGES.md): the tables of private teamspaces.
//
// They live outside the migration catalog on purpose. Runner.Run creates them with CREATE TABLE IF NOT
// EXISTS after the catalog, on every start, so an upstream migration with any version applies as before,
// and removing the patch leaves nothing in schema_migrations that a binary without it would refuse. The
// Postgres restore replays the catalog and then runs ZacaSchemaSQL too, because it compares the dumped
// tables with the rebuilt schema.
//
// Table names carry the zaca_ prefix so they never collide with what upstream may add for issue #136
// (teamspaces.private, teamspace_members).

package db

import (
	"context"
	"strings"
)

const (
	// ZacaPrivateTable: a row makes the teamspace visible to its members only (plus workspace owners and
	// admins). No foreign key to teamspaces on purpose: a rebuild of that table by an upstream migration must
	// not cascade into this one and silently reopen the teamspace. Orphan rows of a deleted teamspace are
	// harmless (ids are never reused).
	ZacaPrivateTable = "zaca_teamspace_private"
	// ZacaMembersTable: who sees a private teamspace, besides owners and admins. Goes with the membership:
	// someone removed from the workspace loses the rows, and does not get them back on return. Also the
	// Zaca-Marca of the patch.
	ZacaMembersTable = "zaca_teamspace_members"
)

// ZacaSchemaSQL is the idempotent statements that create the tables for backend.
func ZacaSchemaSQL(backend Backend) string {
	integer := "INTEGER"
	if backend == Postgres {
		integer = "BIGINT"
	}
	return strings.NewReplacer("{P}", ZacaPrivateTable, "{M}", ZacaMembersTable, "{INT}", integer).Replace(
		"CREATE TABLE IF NOT EXISTS {P} (" +
			"teamspace_id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, created_by TEXT, created_at {INT} NOT NULL); " +
			"CREATE INDEX IF NOT EXISTS {P}_workspace ON {P} (workspace_id); " +
			"CREATE TABLE IF NOT EXISTS {M} (" +
			"teamspace_id TEXT NOT NULL, workspace_id TEXT NOT NULL, user_id TEXT NOT NULL, created_at {INT} NOT NULL, " +
			"PRIMARY KEY (teamspace_id, user_id), " +
			"FOREIGN KEY (workspace_id, user_id) REFERENCES memberships (workspace_id, user_id) ON DELETE CASCADE); " +
			"CREATE INDEX IF NOT EXISTS {M}_user ON {M} (workspace_id, user_id)")
}

// ZacaEnsureSchema creates the tables if they are missing. Called at the end of every migration run.
func ZacaEnsureSchema(ctx context.Context, d *Database) error {
	_, err := d.Pool().ExecContext(ctx, ZacaSchemaSQL(d.Backend()))
	return err
}
