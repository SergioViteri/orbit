//! Zacatrus patch (see ZACA-CHANGES.md at the repo root): the tables of private teamspaces.
//!
//! They live outside the migration catalog on purpose. `MigrationRunner::run` creates them with
//! `CREATE TABLE IF NOT EXISTS` after the catalog, on every start, so an upstream migration with
//! any version applies as before, and removing the patch leaves nothing in `schema_migrations`
//! that a binary without it would refuse. The Postgres restore replays the catalog and then calls
//! `ddl` too, because it compares the dumped tables with the rebuilt schema.
//!
//! Table names carry the `zaca_` prefix so they never collide with what upstream may add for
//! issue #136 (`teamspaces.private`, `teamspace_members`).

use super::{Backend, Database};

/// The teamspaces that are private: a row makes the teamspace visible to its members only
/// (plus workspace owners and admins). No foreign key to `teamspaces` on purpose: a rebuild of
/// that table by an upstream migration must not cascade into this one and silently reopen the
/// teamspace. Orphan rows of a deleted teamspace are harmless (ids are never reused).
pub const PRIVATE_TABLE: &str = "zaca_teamspace_private";
/// Who sees a private teamspace, besides owners and admins. Goes with the membership: someone
/// removed from the workspace loses the rows, and does not get them back on return.
pub const MEMBERS_TABLE: &str = "zaca_teamspace_members";

/// The idempotent statements that create the tables for `backend`.
pub fn ddl(backend: Backend) -> String {
    let integer = match backend {
        Backend::Sqlite => "INTEGER",
        Backend::Postgres => "BIGINT",
    };
    format!(
        "CREATE TABLE IF NOT EXISTS {PRIVATE_TABLE} (\
            teamspace_id TEXT PRIMARY KEY,\
            workspace_id TEXT NOT NULL,\
            created_by TEXT,\
            created_at {integer} NOT NULL\
        );\
        CREATE INDEX IF NOT EXISTS {PRIVATE_TABLE}_workspace ON {PRIVATE_TABLE} (workspace_id);\
        CREATE TABLE IF NOT EXISTS {MEMBERS_TABLE} (\
            teamspace_id TEXT NOT NULL,\
            workspace_id TEXT NOT NULL,\
            user_id TEXT NOT NULL,\
            created_at {integer} NOT NULL,\
            PRIMARY KEY (teamspace_id, user_id),\
            FOREIGN KEY (workspace_id, user_id) REFERENCES memberships (workspace_id, user_id) ON DELETE CASCADE\
        );\
        CREATE INDEX IF NOT EXISTS {MEMBERS_TABLE}_user ON {MEMBERS_TABLE} (workspace_id, user_id)"
    )
}

/// Creates the tables if they are missing. Called at the end of every migration run.
pub async fn ensure(database: &Database) -> Result<(), sqlx::Error> {
    sqlx::raw_sql(sqlx::AssertSqlSafe(ddl(database.backend())))
        .execute(database.pool())
        .await?;
    Ok(())
}
