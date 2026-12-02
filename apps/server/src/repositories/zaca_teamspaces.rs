//! Zacatrus patch (ZACA-CHANGES.md): private teamspaces, until upstream closes issue #136.
//!
//! A teamspace is Workspace (every member sees it, as before) or Private: only the people in
//! `zaca_teamspace_members` see it and its pages, plus workspace owners and admins. Guests see no
//! docs at all. Whoever sees a private teamspace manages its access and its member list, as the
//! ticket asks (private projects moved to `projects.manage` later; change `require_visible` to
//! follow them). The tables are created by `orbit_platform` on every migration run.
//!
//! One SQL predicate is the source of truth: [`sees_teamspace_sql`]. Upstream's `pages::visible`
//! and the hand copies of its predicate call [`visible_pages_sql`], so every reader of pages
//! applies the same rule. An unseen teamspace answers like a missing one (404, never 403).

use orbit_domain::WorkspaceRole;
use orbit_platform::{Database, Flag, Id, Row, TimestampMillis};
use serde::Serialize;
use serde_json::json;
use sqlx::{Any, Transaction};
use thiserror::Error;

use super::membership;
use super::tasks::{TaskError, require_access_tx};
use super::teamspaces::{TeamspaceError, TeamspaceList};
use crate::audit::{self, AuditOutcome};
use crate::collab::CollabHub;

/// A row makes the teamspace private. Also the `Zaca-Marca` of the patch (a literal in the binary).
pub const PRIVATE_TABLE: &str = "zaca_teamspace_private";
/// Who sees a private teamspace besides owners and admins.
pub const MEMBERS_TABLE: &str = "zaca_teamspace_members";

/// SQL: the user `user_sql` sees the teamspace `teamspace_sql` of the workspace `workspace_sql`
/// (the three are SQL expressions or placeholders; a placeholder may repeat). True for every
/// Workspace teamspace, and for a private one when the user is listed or is an owner or admin.
pub(crate) fn sees_teamspace_sql(teamspace_sql: &str, workspace_sql: &str, user_sql: &str) -> String {
    format!(
        "(NOT EXISTS (SELECT 1 FROM {PRIVATE_TABLE} AS zaca_private \
                      WHERE zaca_private.teamspace_id = {teamspace_sql}) \
          OR EXISTS (SELECT 1 FROM {MEMBERS_TABLE} AS zaca_member \
                     WHERE zaca_member.teamspace_id = {teamspace_sql} AND zaca_member.user_id = {user_sql}) \
          OR EXISTS (SELECT 1 FROM memberships AS zaca_role \
                     WHERE zaca_role.workspace_id = {workspace_sql} AND zaca_role.user_id = {user_sql} \
                     AND zaca_role.role IN ('owner', 'admin')))"
    )
}

/// The predicate of upstream's `pages::visible`, for a query whose pages table is called `pages`:
/// the user's own private pages, plus the pages of the teamspaces the user sees.
///
/// It is never NULL. A teamspace page has `owner_id` NULL, and `NOT (NULL OR false)` is NULL,
/// which a `CASE WHEN` skips: the collab socket negates this predicate and would let everyone
/// in (upstream wrote that check with `IS DISTINCT FROM` for the same reason).
pub(crate) fn visible_pages_sql(user_sql: &str) -> String {
    format!(
        "((pages.teamspace_id IS NULL AND pages.owner_id IS NOT NULL AND pages.owner_id = {user_sql}) \
          OR (pages.teamspace_id IS NOT NULL AND {}))",
        sees_teamspace_sql("pages.teamspace_id", "pages.workspace_id", user_sql)
    )
}

/// A page (table alias `alias`) in a teamspace the user sees; never NULL. It is what upstream
/// calls an open place (`owner_id IS NULL`) in the storage panel's list of largest files.
pub(crate) fn page_in_open_place_sql(alias: &str, user_sql: &str) -> String {
    format!(
        "({alias}.owner_id IS NULL AND {alias}.teamspace_id IS NOT NULL AND {})",
        sees_teamspace_sql(&format!("{alias}.teamspace_id"), &format!("{alias}.workspace_id"), user_sql)
    )
}

/// Whether the teamspace exists in the workspace and `user_id` sees it.
pub(crate) async fn teamspace_usable(
    tx: &mut Transaction<'_, Any>,
    workspace_id: Id,
    teamspace_id: Id,
    user_id: Id,
) -> Result<bool, sqlx::Error> {
    let Flag(found) = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT EXISTS(SELECT 1 FROM teamspaces WHERE id = $1 AND workspace_id = $2 AND {})",
        sees_teamspace_sql("teamspaces.id", "teamspaces.workspace_id", "$3")
    )))
    .bind(teamspace_id.to_string())
    .bind(workspace_id.to_string())
    .bind(user_id.to_string())
    .fetch_one(&mut **tx)
    .await?;
    Ok(found)
}

/// `NotFound` unless the actor sees the teamspace: the check upstream's teamspace mutations run
/// after loading the record, so an outsider learns nothing.
pub(crate) async fn require_visible(
    tx: &mut Transaction<'_, Any>,
    workspace_id: Id,
    teamspace_id: Id,
    actor_id: Id,
) -> Result<(), TeamspaceError> {
    if teamspace_usable(tx, workspace_id, teamspace_id, actor_id).await? {
        Ok(())
    } else {
        Err(TeamspaceError::NotFound)
    }
}

/// Whether `user_id` sees the live page `page_id` (no page: false). For the mention notifications,
/// which decide recipient by recipient.
pub(crate) async fn user_sees_page(
    tx: &mut Transaction<'_, Any>,
    page_id: Id,
    user_id: Id,
) -> Result<bool, sqlx::Error> {
    let Flag(seen) = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT EXISTS(SELECT 1 FROM pages WHERE pages.id = $1 AND pages.deleted_at IS NULL AND {})",
        visible_pages_sql("$2")
    )))
    .bind(page_id.to_string())
    .bind(user_id.to_string())
    .fetch_one(&mut **tx)
    .await?;
    Ok(seen)
}

/// `list` without the private teamspaces `actor_id` does not see. The default (first) teamspace
/// is never private, so `is_default` stays right.
pub(crate) async fn retain_visible(
    connection: &mut sqlx::AnyConnection,
    list: TeamspaceList,
    workspace_id: Id,
    actor_id: Id,
) -> Result<TeamspaceList, TeamspaceError> {
    let visible: Vec<String> = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT id FROM teamspaces WHERE workspace_id = $1 AND {}",
        sees_teamspace_sql("teamspaces.id", "teamspaces.workspace_id", "$2")
    )))
    .bind(workspace_id.to_string())
    .bind(actor_id.to_string())
    .fetch_all(&mut *connection)
    .await?;
    let items = list
        .items
        .into_iter()
        .filter(|teamspace| visible.contains(&teamspace.id.to_string()))
        .collect();
    Ok(TeamspaceList { items })
}

/// `PrivateDefault` when the workspace's first teamspace by position (the default, where new
/// root pages of everyone go) is private. Run after a move or a delete, before the commit.
pub(crate) async fn refuse_private_default(
    tx: &mut Transaction<'_, Any>,
    workspace_id: Id,
) -> Result<(), TeamspaceError> {
    let Flag(private) = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT EXISTS(SELECT 1 FROM {PRIVATE_TABLE} WHERE teamspace_id = \
         (SELECT id FROM teamspaces WHERE workspace_id = $1 ORDER BY position, id LIMIT 1))"
    )))
    .bind(workspace_id.to_string())
    .fetch_one(&mut **tx)
    .await?;
    if private {
        Err(TeamspaceError::PrivateDefault)
    } else {
        Ok(())
    }
}

/// Someone who sees a private teamspace.
#[derive(Clone, Debug, Serialize)]
pub struct TeamspaceMemberRecord {
    pub teamspace_id: Id,
    pub user_id: Id,
    pub created_at: TimestampMillis,
}

/// The access of a teamspace: Workspace or Private, and who is listed. The list is kept while
/// the teamspace is open again, so closing it again finds the same people.
#[derive(Clone, Debug, Serialize)]
pub struct TeamspaceAccess {
    pub private: bool,
    pub members: Vec<TeamspaceMemberRecord>,
}

#[derive(Debug, Error)]
pub enum ZacaTeamspaceError {
    /// The teamspace does not exist, or the actor does not see it.
    #[error("teamspace was not found")]
    NotFound,
    /// A listed person must be a member of the workspace who is not a guest.
    #[error("invalid {field}")]
    Invalid { field: &'static str },
    /// The default teamspace stays open to the workspace.
    #[error("the default teamspace cannot be private")]
    PrivateDefault,
    #[error("stored teamspace data is invalid")]
    Corrupt,
    #[error("teamspace repository is unavailable")]
    Unavailable(#[from] sqlx::Error),
}

impl From<TaskError> for ZacaTeamspaceError {
    fn from(error: TaskError) -> Self {
        match error {
            TaskError::Unavailable(error) => Self::Unavailable(error),
            _ => Self::NotFound,
        }
    }
}

impl From<TeamspaceError> for ZacaTeamspaceError {
    fn from(error: TeamspaceError) -> Self {
        match error {
            TeamspaceError::Unavailable(error) => Self::Unavailable(error),
            TeamspaceError::PrivateDefault => Self::PrivateDefault,
            _ => Self::NotFound,
        }
    }
}

#[derive(Clone)]
pub struct ZacaTeamspaceRepository {
    database: Database,
}

impl ZacaTeamspaceRepository {
    #[must_use]
    pub fn new(database: Database) -> Self {
        Self { database }
    }

    /// The access of a teamspace the actor sees.
    pub async fn access(
        &self,
        workspace_id: Id,
        teamspace_id: Id,
        actor_id: Id,
    ) -> Result<TeamspaceAccess, ZacaTeamspaceError> {
        let mut tx = self.database.transaction().await?;
        require_access_tx(&mut tx, workspace_id, actor_id).await?;
        require_visible(&mut tx, workspace_id, teamspace_id, actor_id).await?;
        let access = access_in_tx(&mut tx, teamspace_id).await?;
        tx.commit().await?;
        Ok(access)
    }

    /// Makes the teamspace Private (listing the actor, so they keep seeing it) or Workspace.
    pub async fn set_private(
        &self,
        workspace_id: Id,
        teamspace_id: Id,
        actor_id: Id,
        private: bool,
        request_id: &str,
        now: TimestampMillis,
    ) -> Result<TeamspaceAccess, ZacaTeamspaceError> {
        let result = self
            .set_private_unchecked(workspace_id, teamspace_id, actor_id, private, request_id, now)
            .await;
        // Open co-editing sockets of the teamspace's pages re-check their access right away.
        CollabHub::revalidate_database(&self.database, Some(workspace_id));
        result
    }

    async fn set_private_unchecked(
        &self,
        workspace_id: Id,
        teamspace_id: Id,
        actor_id: Id,
        private: bool,
        request_id: &str,
        now: TimestampMillis,
    ) -> Result<TeamspaceAccess, ZacaTeamspaceError> {
        let mut tx = self.database.immediate_transaction().await?;
        require_access_tx(&mut tx, workspace_id, actor_id).await?;
        require_visible(&mut tx, workspace_id, teamspace_id, actor_id).await?;
        let before = access_in_tx(&mut tx, teamspace_id).await?;
        if private && !before.private {
            let is_default: Option<String> = sqlx::query_scalar(
                "SELECT id FROM teamspaces WHERE workspace_id = $1 ORDER BY position, id LIMIT 1",
            )
            .bind(workspace_id.to_string())
            .fetch_optional(&mut *tx)
            .await?;
            if is_default.as_deref() == Some(teamspace_id.to_string().as_str()) {
                return Err(ZacaTeamspaceError::PrivateDefault);
            }
            sqlx::query(sqlx::AssertSqlSafe(format!(
                "INSERT INTO {PRIVATE_TABLE} (teamspace_id, workspace_id, created_by, created_at) \
                 VALUES ($1, $2, $3, $4) ON CONFLICT (teamspace_id) DO NOTHING"
            )))
            .bind(teamspace_id.to_string())
            .bind(workspace_id.to_string())
            .bind(actor_id.to_string())
            .bind(now.as_millis())
            .execute(&mut *tx)
            .await?;
            // Owners and admins see everything anyway and are not listed, as in private projects.
            let actor = membership::actor(&mut *tx, workspace_id, actor_id)
                .await?
                .ok_or(ZacaTeamspaceError::NotFound)?;
            if !matches!(actor.role, WorkspaceRole::Owner | WorkspaceRole::Admin) {
                insert_member(&mut tx, workspace_id, teamspace_id, actor_id, now).await?;
            }
        } else if !private && before.private {
            sqlx::query(sqlx::AssertSqlSafe(format!(
                "DELETE FROM {PRIVATE_TABLE} WHERE teamspace_id = $1"
            )))
            .bind(teamspace_id.to_string())
            .execute(&mut *tx)
            .await?;
        }
        if private != before.private {
            audit::record(
                &mut tx,
                workspace_id,
                Some(actor_id),
                "teamspace.updated",
                AuditOutcome::Success,
                "teamspace",
                Some(teamspace_id),
                request_id,
                json!({ "changes": { "private": { "from": before.private, "to": private } } }),
                now,
            )
            .await?;
        }
        let access = access_in_tx(&mut tx, teamspace_id).await?;
        tx.commit().await?;
        Ok(access)
    }

    /// Lists a workspace member (not a guest) in the teamspace; listing them again returns their
    /// row and records nothing.
    pub async fn add_member(
        &self,
        workspace_id: Id,
        teamspace_id: Id,
        actor_id: Id,
        user_id: Id,
        request_id: &str,
        now: TimestampMillis,
    ) -> Result<TeamspaceMemberRecord, ZacaTeamspaceError> {
        let mut tx = self.database.immediate_transaction().await?;
        require_access_tx(&mut tx, workspace_id, actor_id).await?;
        require_visible(&mut tx, workspace_id, teamspace_id, actor_id).await?;
        // Guests and people outside the workspace see no docs, listed or not.
        if membership::actor(&mut *tx, workspace_id, user_id)
            .await?
            .is_none()
        {
            return Err(ZacaTeamspaceError::Invalid { field: "user_id" });
        }
        if insert_member(&mut tx, workspace_id, teamspace_id, user_id, now).await? {
            audit::record(
                &mut tx,
                workspace_id,
                Some(actor_id),
                "teamspace.member_added",
                AuditOutcome::Success,
                "teamspace",
                Some(teamspace_id),
                request_id,
                json!({ "user_id": user_id }),
                now,
            )
            .await?;
        }
        let member = member_in_tx(&mut tx, teamspace_id, user_id)
            .await?
            .ok_or(ZacaTeamspaceError::Corrupt)?;
        tx.commit().await?;
        Ok(member)
    }

    /// Removes someone from the list; not listed is `NotFound`. A member may remove themselves,
    /// and then no longer sees the teamspace while it is private.
    pub async fn remove_member(
        &self,
        workspace_id: Id,
        teamspace_id: Id,
        actor_id: Id,
        user_id: Id,
        request_id: &str,
        now: TimestampMillis,
    ) -> Result<(), ZacaTeamspaceError> {
        let result = self
            .remove_member_unchecked(workspace_id, teamspace_id, actor_id, user_id, request_id, now)
            .await;
        CollabHub::revalidate_database(&self.database, Some(workspace_id));
        result
    }

    async fn remove_member_unchecked(
        &self,
        workspace_id: Id,
        teamspace_id: Id,
        actor_id: Id,
        user_id: Id,
        request_id: &str,
        now: TimestampMillis,
    ) -> Result<(), ZacaTeamspaceError> {
        let mut tx = self.database.immediate_transaction().await?;
        require_access_tx(&mut tx, workspace_id, actor_id).await?;
        require_visible(&mut tx, workspace_id, teamspace_id, actor_id).await?;
        let removed = sqlx::query(sqlx::AssertSqlSafe(format!(
            "DELETE FROM {MEMBERS_TABLE} WHERE teamspace_id = $1 AND user_id = $2"
        )))
        .bind(teamspace_id.to_string())
        .bind(user_id.to_string())
        .execute(&mut *tx)
        .await?
        .rows_affected();
        if removed == 0 {
            return Err(ZacaTeamspaceError::NotFound);
        }
        audit::record(
            &mut tx,
            workspace_id,
            Some(actor_id),
            "teamspace.member_removed",
            AuditOutcome::Success,
            "teamspace",
            Some(teamspace_id),
            request_id,
            json!({ "user_id": user_id }),
            now,
        )
        .await?;
        tx.commit().await?;
        Ok(())
    }
}

/// Inserts the row; false when the person was listed already.
async fn insert_member(
    tx: &mut Transaction<'_, Any>,
    workspace_id: Id,
    teamspace_id: Id,
    user_id: Id,
    now: TimestampMillis,
) -> Result<bool, sqlx::Error> {
    let inserted = sqlx::query(sqlx::AssertSqlSafe(format!(
        "INSERT INTO {MEMBERS_TABLE} (teamspace_id, workspace_id, user_id, created_at) \
         VALUES ($1, $2, $3, $4) ON CONFLICT (teamspace_id, user_id) DO NOTHING"
    )))
    .bind(teamspace_id.to_string())
    .bind(workspace_id.to_string())
    .bind(user_id.to_string())
    .bind(now.as_millis())
    .execute(&mut **tx)
    .await?
    .rows_affected();
    Ok(inserted > 0)
}

async fn access_in_tx(
    tx: &mut Transaction<'_, Any>,
    teamspace_id: Id,
) -> Result<TeamspaceAccess, ZacaTeamspaceError> {
    let Flag(private) = sqlx::query_scalar(sqlx::AssertSqlSafe(format!(
        "SELECT EXISTS(SELECT 1 FROM {PRIVATE_TABLE} WHERE teamspace_id = $1)"
    )))
    .bind(teamspace_id.to_string())
    .fetch_one(&mut **tx)
    .await?;
    let members = sqlx::query(sqlx::AssertSqlSafe(format!(
        "SELECT teamspace_id, user_id, created_at FROM {MEMBERS_TABLE} \
         WHERE teamspace_id = $1 ORDER BY created_at, user_id"
    )))
    .bind(teamspace_id.to_string())
    .fetch_all(&mut **tx)
    .await?
    .into_iter()
    .map(member_from_row)
    .collect::<Result<_, _>>()?;
    Ok(TeamspaceAccess { private, members })
}

async fn member_in_tx(
    tx: &mut Transaction<'_, Any>,
    teamspace_id: Id,
    user_id: Id,
) -> Result<Option<TeamspaceMemberRecord>, ZacaTeamspaceError> {
    sqlx::query(sqlx::AssertSqlSafe(format!(
        "SELECT teamspace_id, user_id, created_at FROM {MEMBERS_TABLE} \
         WHERE teamspace_id = $1 AND user_id = $2"
    )))
    .bind(teamspace_id.to_string())
    .bind(user_id.to_string())
    .fetch_optional(&mut **tx)
    .await?
    .map(member_from_row)
    .transpose()
}

fn member_from_row(row: sqlx::any::AnyRow) -> Result<TeamspaceMemberRecord, ZacaTeamspaceError> {
    let parse = |value: String| value.parse().map_err(|_| ZacaTeamspaceError::Corrupt);
    Ok(TeamspaceMemberRecord {
        teamspace_id: parse(row.get("teamspace_id"))?,
        user_id: parse(row.get("user_id"))?,
        created_at: TimestampMillis::from_millis(row.get("created_at")),
    })
}
