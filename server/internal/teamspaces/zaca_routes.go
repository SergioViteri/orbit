// Zacatrus patch (ZACA-GO.md / ZACA-CHANGES.md): the routes of private teamspaces. Registered as undocumented
// on purpose: they are not in OpenAPI nor in the generated client, so the patch stays out of upstream's files.

package teamspaces

import (
	"net/http"

	"github.com/coollabsio/orbit/server/internal/httpx"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/session"
)

// RegisterZaca adds the access and member routes of private teamspaces.
func RegisterZaca(r *httpx.Router, auth *session.Authenticator, store *Store) {
	h := &routes{auth: auth, store: store}
	const base = "/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}"
	r.HandleUndocumented("GET "+base+"/access", h.zacaAccess)
	r.HandleUndocumented("PUT "+base+"/access", h.zacaSetAccess)
	r.HandleUndocumented("POST "+base+"/members", h.zacaAddMember)
	r.HandleUndocumented("DELETE "+base+"/members/{user_id}", h.zacaRemoveMember)
}

type zacaAccessBody struct {
	Private bool `json:"private"`
}

type zacaMemberBody struct {
	UserID string `json:"user_id"`
}

func (h *routes) zacaAccess(c *httpx.Ctx) error {
	workspaceID, teamspaceID, actorID, err := h.zacaScope(c)
	if err != nil {
		return err
	}
	result, err := h.store.ZacaAccess(c.Context(), workspaceID, teamspaceID, actorID)
	if err != nil {
		return zacaProblem(err)
	}
	return c.OK(result)
}

func (h *routes) zacaSetAccess(c *httpx.Ctx) error {
	var body zacaAccessBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, teamspaceID, actorID, err := h.zacaScope(c)
	if err != nil {
		return err
	}
	result, err := h.store.ZacaSetPrivate(c.Context(), workspaceID, teamspaceID, actorID, body.Private, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return zacaProblem(err)
	}
	return c.OK(result)
}

func (h *routes) zacaAddMember(c *httpx.Ctx) error {
	var body zacaMemberBody
	if err := c.DecodeJSON(&body); err != nil {
		return err
	}
	workspaceID, teamspaceID, actorID, err := h.zacaScope(c)
	if err != nil {
		return err
	}
	userID, err := httpx.ParseID(body.UserID, httpx.Validation("user_id"))
	if err != nil {
		return err
	}
	member, err := h.store.ZacaAddMember(c.Context(), workspaceID, teamspaceID, actorID, userID, c.RequestID(),
		timestamp.Now())
	if err != nil {
		return zacaProblem(err)
	}
	return c.Created(member)
}

func (h *routes) zacaRemoveMember(c *httpx.Ctx) error {
	workspaceID, teamspaceID, actorID, err := h.zacaScope(c)
	if err != nil {
		return err
	}
	userID, err := httpx.ParseID(c.Path("user_id"), notFound())
	if err != nil {
		return err
	}
	if err := h.store.ZacaRemoveMember(c.Context(), workspaceID, teamspaceID, actorID, userID, c.RequestID(),
		timestamp.Now()); err != nil {
		return zacaProblem(err)
	}
	return c.NoContent()
}

func (h *routes) zacaScope(c *httpx.Ctx) (workspaceID, teamspaceID, actorID id.ID, err error) {
	workspaceID, actorID, err = h.scope(c)
	if err != nil {
		return id.ID{}, id.ID{}, id.ID{}, err
	}
	teamspaceID, err = httpx.ParseID(c.Path("teamspace_id"), notFound())
	return workspaceID, teamspaceID, actorID, err
}

// zacaPrivateDefaultProblem is the problem of a private default teamspace, shared with upstream's problem().
func zacaPrivateDefaultProblem() *httpx.Error {
	return httpx.NewError(http.StatusUnprocessableEntity, "teamspace_default_private", "Default teamspace cannot be private",
		"The first teamspace is where new pages of everyone go, so it stays open to the workspace. "+
			"Move another teamspace to the top first.")
}

func zacaProblem(err error) error {
	if err == ErrInvalidMember {
		return httpx.Validation("user_id")
	}
	return problem(err)
}
