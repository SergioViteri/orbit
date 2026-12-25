// Zacatrus patch (ZACA-GO.md / ZACA-CHANGES.md): private teamspaces, until upstream closes issue #136.
//
// A teamspace is Workspace (every member sees it, as before) or Private: only the people in
// zaca_teamspace_members see it and its pages, plus workspace owners and admins. Guests see no docs at all.
// One SQL predicate is the source of truth: ZacaSeesTeamspaceSQL. Upstream's pages.Visible and the hand
// copies of its predicate call ZacaVisiblePagesSQL, so every reader of pages applies the same rule. An
// unseen teamspace answers like a missing one (404, never 403).

package access

import (
	"context"
	"fmt"

	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
)

// ZacaSeesTeamspaceSQL is the SQL condition "the user userSQL sees the teamspace teamspaceSQL of the workspace
// workspaceSQL" (the three are SQL expressions or placeholders; a placeholder may repeat). True for every
// Workspace teamspace, and for a private one when the user is listed or is an owner or admin. It binds nothing.
func ZacaSeesTeamspaceSQL(teamspaceSQL, workspaceSQL, userSQL string) string {
	return "(" + ZacaTeamspaceOpenSQL(teamspaceSQL) + fmt.Sprintf(" "+
		"OR EXISTS (SELECT 1 FROM %[4]s AS zaca_member WHERE zaca_member.teamspace_id = %[1]s "+
		"AND zaca_member.user_id = %[3]s) "+
		"OR EXISTS (SELECT 1 FROM memberships AS zaca_role WHERE zaca_role.workspace_id = %[2]s "+
		"AND zaca_role.user_id = %[3]s AND zaca_role.role IN ('owner', 'admin')))",
		teamspaceSQL, workspaceSQL, userSQL, db.ZacaMembersTable)
}

// ZacaTeamspaceOpenSQL is the SQL condition "the teamspace teamspaceSQL is not private": every member of the
// workspace sees it and its pages. For what is computed once and served to every reader (upstream's stored
// rollups and formulas), which may read rows of open teamspaces only. It binds nothing.
func ZacaTeamspaceOpenSQL(teamspaceSQL string) string {
	return fmt.Sprintf("NOT EXISTS (SELECT 1 FROM %s AS zaca_private WHERE zaca_private.teamspace_id = %s)",
		db.ZacaPrivateTable, teamspaceSQL)
}

// ZacaVisiblePagesSQL is the predicate of upstream's pages.Visible, for a query whose pages table is called
// pages: the user's own private pages, plus the pages of the teamspaces the user sees.
//
// It is never NULL. A teamspace page has owner_id NULL, and NOT (NULL OR false) is NULL, which a CASE WHEN
// skips: the collab socket negates this predicate and would let everyone in (upstream wrote that check with
// IS DISTINCT FROM for the same reason).
func ZacaVisiblePagesSQL(userSQL string) string {
	return "((pages.teamspace_id IS NULL AND pages.owner_id IS NOT NULL AND pages.owner_id = " + userSQL + ") " +
		"OR (pages.teamspace_id IS NOT NULL AND " +
		ZacaSeesTeamspaceSQL("pages.teamspace_id", "pages.workspace_id", userSQL) + "))"
}

// ZacaPageInOpenPlaceSQL is a page (table alias alias) in a teamspace the user sees; never NULL. It is what
// upstream calls an open place (owner_id IS NULL) in the storage panel's list of largest files.
func ZacaPageInOpenPlaceSQL(alias, userSQL string) string {
	return "(" + alias + ".owner_id IS NULL AND " + alias + ".teamspace_id IS NOT NULL AND " +
		ZacaSeesTeamspaceSQL(alias+".teamspace_id", alias+".workspace_id", userSQL) + ")"
}

// ZacaTeamspaceUsable reports whether the teamspace exists in the workspace and userID sees it.
func ZacaTeamspaceUsable(ctx context.Context, q db.Querier, workspaceID, teamspaceID, userID id.ID) (bool, error) {
	var found db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM teamspaces WHERE id = $1 AND workspace_id = $2 AND "+
		ZacaSeesTeamspaceSQL("teamspaces.id", "teamspaces.workspace_id", "$3")+")",
		teamspaceID, workspaceID, userID).Scan(&found)
	return bool(found), err
}

// ZacaUserSeesPage reports whether userID sees the live page pageID (no page: false). For the notifications
// that decide recipient by recipient.
func ZacaUserSeesPage(ctx context.Context, q db.Querier, pageID, userID id.ID) (bool, error) {
	var seen db.Flag
	err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pages WHERE pages.id = $1 AND pages.deleted_at IS NULL AND "+
		ZacaVisiblePagesSQL("$2")+")", pageID, userID).Scan(&seen)
	return bool(seen), err
}
