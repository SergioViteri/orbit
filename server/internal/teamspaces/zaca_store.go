// Zacatrus patch (ZACA-GO.md / ZACA-CHANGES.md): the access of a teamspace, Workspace or Private, and its
// member list. Whoever sees a private teamspace manages its access and its list, as the ticket asks (private
// projects moved to projects.manage later; change zacaRequireVisible to follow them). The predicate every
// reader applies is access.ZacaSeesTeamspaceSQL; the tables are created by platform/db on every migration run.

package teamspaces

import (
	"context"
	"database/sql"
	"errors"

	"github.com/coollabsio/orbit/server/internal/access"
	"github.com/coollabsio/orbit/server/internal/audit"
	"github.com/coollabsio/orbit/server/internal/hooks"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/policy"
)

var (
	// ErrPrivateDefault: the default teamspace stays open to the workspace.
	ErrPrivateDefault = errors.New("the default teamspace cannot be private")
	// ErrInvalidMember: a listed person must be a member of the workspace who is not a guest.
	ErrInvalidMember = errors.New("invalid user_id")
)

// Member is someone who sees a private teamspace.
type Member struct {
	TeamspaceID id.ID            `json:"teamspace_id"`
	UserID      id.ID            `json:"user_id"`
	CreatedAt   timestamp.Millis `json:"created_at"`
}

// Access is the access of a teamspace: Workspace or Private, and who is listed. The list is kept while the
// teamspace is open again, so closing it again finds the same people.
type Access struct {
	Private bool     `json:"private"`
	Members []Member `json:"members"`
}

// ZacaAccess is the access of a teamspace the actor sees.
func (s *Store) ZacaAccess(ctx context.Context, workspaceID, teamspaceID, actorID id.ID) (Access, error) {
	tx, err := s.db.Transaction(ctx)
	if err != nil {
		return Access{}, err
	}
	defer tx.Rollback()
	if _, err := access.Require(ctx, tx, workspaceID, actorID); err != nil {
		return Access{}, accessError(err)
	}
	if err := zacaRequireVisible(ctx, tx, workspaceID, teamspaceID, actorID); err != nil {
		return Access{}, err
	}
	return zacaAccessInTx(ctx, tx, teamspaceID)
}

// ZacaSetPrivate makes the teamspace Private (listing the actor, so they keep seeing it) or Workspace. Open
// co-editing sockets of the teamspace's pages re-check their access right away.
func (s *Store) ZacaSetPrivate(ctx context.Context, workspaceID, teamspaceID, actorID id.ID, private bool,
	requestID string, now timestamp.Millis) (Access, error) {
	result, err := s.zacaSetPrivate(ctx, workspaceID, teamspaceID, actorID, private, requestID, now)
	hooks.RevalidateDocs(&workspaceID)
	return result, err
}

func (s *Store) zacaSetPrivate(ctx context.Context, workspaceID, teamspaceID, actorID id.ID, private bool,
	requestID string, now timestamp.Millis) (Access, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return Access{}, err
	}
	defer tx.Rollback()
	actor, err := access.Require(ctx, tx, workspaceID, actorID)
	if err != nil {
		return Access{}, accessError(err)
	}
	if err := zacaRequireVisible(ctx, tx, workspaceID, teamspaceID, actorID); err != nil {
		return Access{}, err
	}
	before, err := zacaAccessInTx(ctx, tx, teamspaceID)
	if err != nil {
		return Access{}, err
	}
	switch {
	case private && !before.Private:
		defaultID, err := DefaultTeamspace(ctx, tx, workspaceID)
		if err != nil {
			return Access{}, err
		}
		if defaultID != nil && *defaultID == teamspaceID {
			return Access{}, ErrPrivateDefault
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+db.ZacaPrivateTable+" (teamspace_id, workspace_id, created_by, "+
			"created_at) VALUES ($1, $2, $3, $4) ON CONFLICT (teamspace_id) DO NOTHING",
			teamspaceID, workspaceID, actorID, now); err != nil {
			return Access{}, err
		}
		// Owners and admins see everything anyway and are not listed, as in private projects.
		if actor.Role != policy.Owner && actor.Role != policy.Admin {
			if _, err := zacaInsertMember(ctx, tx, workspaceID, teamspaceID, actorID, now); err != nil {
				return Access{}, err
			}
		}
	case !private && before.Private:
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+db.ZacaPrivateTable+" WHERE teamspace_id = $1",
			teamspaceID); err != nil {
			return Access{}, err
		}
	}
	if private != before.Private {
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "teamspace.updated",
			Outcome: audit.Success, ResourceType: "teamspace", ResourceID: &teamspaceID, RequestID: requestID,
			Metadata: map[string]any{"changes": map[string]any{"private": map[string]any{"from": before.Private,
				"to": private}}}, Now: now}); err != nil {
			return Access{}, err
		}
	}
	after, err := zacaAccessInTx(ctx, tx, teamspaceID)
	if err != nil {
		return Access{}, err
	}
	return after, tx.Commit()
}

// ZacaAddMember lists a workspace member (not a guest) in the teamspace; listing them again returns their row
// and records nothing.
func (s *Store) ZacaAddMember(ctx context.Context, workspaceID, teamspaceID, actorID, userID id.ID,
	requestID string, now timestamp.Millis) (Member, error) {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return Member{}, err
	}
	defer tx.Rollback()
	if _, err := access.Require(ctx, tx, workspaceID, actorID); err != nil {
		return Member{}, accessError(err)
	}
	if err := zacaRequireVisible(ctx, tx, workspaceID, teamspaceID, actorID); err != nil {
		return Member{}, err
	}
	// Guests and people outside the workspace see no docs, listed or not.
	member, err := access.Actor(ctx, tx, workspaceID, userID)
	if err != nil {
		return Member{}, err
	}
	if member == nil {
		return Member{}, ErrInvalidMember
	}
	inserted, err := zacaInsertMember(ctx, tx, workspaceID, teamspaceID, userID, now)
	if err != nil {
		return Member{}, err
	}
	if inserted {
		if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "teamspace.member_added",
			Outcome: audit.Success, ResourceType: "teamspace", ResourceID: &teamspaceID, RequestID: requestID,
			Metadata: map[string]any{"user_id": userID}, Now: now}); err != nil {
			return Member{}, err
		}
	}
	var row Member
	if err := tx.QueryRowContext(ctx, "SELECT teamspace_id, user_id, created_at FROM "+db.ZacaMembersTable+
		" WHERE teamspace_id = $1 AND user_id = $2", teamspaceID, userID).
		Scan(&row.TeamspaceID, &row.UserID, &row.CreatedAt); err != nil {
		return Member{}, err
	}
	return row, tx.Commit()
}

// ZacaRemoveMember removes someone from the list; not listed is ErrNotFound. A member may remove themselves,
// and then no longer sees the teamspace while it is private.
func (s *Store) ZacaRemoveMember(ctx context.Context, workspaceID, teamspaceID, actorID, userID id.ID,
	requestID string, now timestamp.Millis) error {
	err := s.zacaRemoveMember(ctx, workspaceID, teamspaceID, actorID, userID, requestID, now)
	hooks.RevalidateDocs(&workspaceID)
	return err
}

func (s *Store) zacaRemoveMember(ctx context.Context, workspaceID, teamspaceID, actorID, userID id.ID,
	requestID string, now timestamp.Millis) error {
	tx, err := s.db.ImmediateTransaction(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := access.Require(ctx, tx, workspaceID, actorID); err != nil {
		return accessError(err)
	}
	if err := zacaRequireVisible(ctx, tx, workspaceID, teamspaceID, actorID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM "+db.ZacaMembersTable+" WHERE teamspace_id = $1 AND user_id = $2",
		teamspaceID, userID)
	if err != nil {
		return err
	}
	if removed, err := result.RowsAffected(); err != nil {
		return err
	} else if removed == 0 {
		return ErrNotFound
	}
	if err := audit.Record(ctx, tx, workspaceID, audit.Entry{ActorID: &actorID, Action: "teamspace.member_removed",
		Outcome: audit.Success, ResourceType: "teamspace", ResourceID: &teamspaceID, RequestID: requestID,
		Metadata: map[string]any{"user_id": userID}, Now: now}); err != nil {
		return err
	}
	return tx.Commit()
}

// zacaRequireVisible is ErrNotFound unless the actor sees the teamspace, so an outsider learns nothing.
func zacaRequireVisible(ctx context.Context, q db.Querier, workspaceID, teamspaceID, actorID id.ID) error {
	usable, err := access.ZacaTeamspaceUsable(ctx, q, workspaceID, teamspaceID, actorID)
	if err != nil {
		return err
	}
	if !usable {
		return ErrNotFound
	}
	return nil
}

// zacaRefusePrivateDefault is ErrPrivateDefault when the workspace's first teamspace by position (the default,
// where new root pages of everyone go) is private. Run after a move or a delete, before the commit.
func zacaRefusePrivateDefault(ctx context.Context, q db.Querier, workspaceID id.ID) error {
	var private db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+db.ZacaPrivateTable+" WHERE teamspace_id = "+
		"(SELECT id FROM teamspaces WHERE workspace_id = $1 ORDER BY position, id LIMIT 1))", workspaceID).
		Scan(&private); err != nil {
		return err
	}
	if private {
		return ErrPrivateDefault
	}
	return nil
}

// zacaInsertMember inserts the row; false when the person was listed already.
func zacaInsertMember(ctx context.Context, tx *sql.Tx, workspaceID, teamspaceID, userID id.ID,
	now timestamp.Millis) (bool, error) {
	result, err := tx.ExecContext(ctx, "INSERT INTO "+db.ZacaMembersTable+" (teamspace_id, workspace_id, user_id, "+
		"created_at) VALUES ($1, $2, $3, $4) ON CONFLICT (teamspace_id, user_id) DO NOTHING",
		teamspaceID, workspaceID, userID, now)
	if err != nil {
		return false, err
	}
	inserted, err := result.RowsAffected()
	return inserted > 0, err
}

func zacaAccessInTx(ctx context.Context, q db.Querier, teamspaceID id.ID) (Access, error) {
	var private db.Flag
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+db.ZacaPrivateTable+" WHERE teamspace_id = $1)",
		teamspaceID).Scan(&private); err != nil {
		return Access{}, err
	}
	rows, err := q.QueryContext(ctx, "SELECT teamspace_id, user_id, created_at FROM "+db.ZacaMembersTable+
		" WHERE teamspace_id = $1 ORDER BY created_at, user_id", teamspaceID)
	if err != nil {
		return Access{}, err
	}
	defer rows.Close()
	result := Access{Private: bool(private), Members: []Member{}}
	for rows.Next() {
		var member Member
		if err := rows.Scan(&member.TeamspaceID, &member.UserID, &member.CreatedAt); err != nil {
			return Access{}, err
		}
		result.Members = append(result.Members, member)
	}
	return result, rows.Err()
}
