//! Zacatrus patch (ZACA-CHANGES.md): the access of a teamspace, Workspace or Private, and its
//! member list. These routes stay out of the OpenAPI document on purpose: the contract test
//! counts the documented operations and the generated client changes with every upstream
//! commit, so documenting them would make the patch conflict on each update. The web calls them
//! with the generated client's raw methods.
//!
//! - `GET    /api/v1/workspaces/{ws}/teamspaces/{id}/access` → `{ private, members }`
//! - `PUT    /api/v1/workspaces/{ws}/teamspaces/{id}/access` `{ private }` → the same
//! - `POST   /api/v1/workspaces/{ws}/teamspaces/{id}/members` `{ user_id }` → 201 the member
//! - `DELETE /api/v1/workspaces/{ws}/teamspaces/{id}/members/{user_id}` → 204
//!
//! An unseen teamspace is 404 `teamspace_not_found`, as in upstream's teamspace routes.

use std::sync::Arc;

use axum::extract::{Extension, Path, State};
use axum::http::{HeaderMap, StatusCode};
use axum::response::{IntoResponse, Response};
use axum::routing::{delete, get, post};
use axum::{Json, Router};
use orbit_platform::{Id, RequestId, TimestampMillis};
use serde::Deserialize;

use crate::auth_routes::CookieMode;
use crate::repositories::identity::IdentityRepository;
use crate::repositories::zaca_teamspaces::{
    TeamspaceAccess, TeamspaceMemberRecord, ZacaTeamspaceError, ZacaTeamspaceRepository,
};
use crate::task_routes::{
    ApiError, ApiJson, authenticate_session, request_id_value, validation,
};

#[derive(Clone)]
pub struct ZacaTeamspaceState {
    identity: Arc<IdentityRepository>,
    teamspaces: Arc<ZacaTeamspaceRepository>,
    cookie_mode: CookieMode,
}

pub fn router(identity: Arc<IdentityRepository>, cookie_mode: CookieMode) -> Router {
    let state = ZacaTeamspaceState {
        teamspaces: Arc::new(ZacaTeamspaceRepository::new(identity.database().clone())),
        identity,
        cookie_mode,
    };
    Router::new()
        .route(
            "/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/access",
            get(get_access).put(set_access),
        )
        .route(
            "/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/members",
            post(add_member),
        )
        .route(
            "/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/members/{user_id}",
            delete(remove_member),
        )
        .with_state(state)
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct AccessBody {
    private: bool,
}

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct MemberBody {
    user_id: String,
}

async fn get_access(
    State(state): State<ZacaTeamspaceState>,
    Path((workspace, teamspace)): Path<(String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
) -> Result<Json<TeamspaceAccess>, ApiError> {
    let instance = format!("/api/v1/workspaces/{workspace}/teamspaces/{teamspace}/access");
    let request = request_id.as_ref();
    let (workspace_id, teamspace_id, actor_id) =
        scope(&state, &headers, &workspace, &teamspace, &instance, request).await?;
    state
        .teamspaces
        .access(workspace_id, teamspace_id, actor_id)
        .await
        .map(Json)
        .map_err(|error| problem(error, instance, request))
}

async fn set_access(
    State(state): State<ZacaTeamspaceState>,
    Path((workspace, teamspace)): Path<(String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
    ApiJson(body): ApiJson<AccessBody>,
) -> Result<Json<TeamspaceAccess>, ApiError> {
    let instance = format!("/api/v1/workspaces/{workspace}/teamspaces/{teamspace}/access");
    let request = request_id.as_ref();
    let (workspace_id, teamspace_id, actor_id) =
        scope(&state, &headers, &workspace, &teamspace, &instance, request).await?;
    state
        .teamspaces
        .set_private(
            workspace_id,
            teamspace_id,
            actor_id,
            body.private,
            request_id_value(request),
            TimestampMillis::now(),
        )
        .await
        .map(Json)
        .map_err(|error| problem(error, instance, request))
}

async fn add_member(
    State(state): State<ZacaTeamspaceState>,
    Path((workspace, teamspace)): Path<(String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
    ApiJson(body): ApiJson<MemberBody>,
) -> Result<Response, ApiError> {
    let instance = format!("/api/v1/workspaces/{workspace}/teamspaces/{teamspace}/members");
    let request = request_id.as_ref();
    let (workspace_id, teamspace_id, actor_id) =
        scope(&state, &headers, &workspace, &teamspace, &instance, request).await?;
    let user_id: Id = body
        .user_id
        .parse()
        .map_err(|_| validation("user_id", &instance, request))?;
    state
        .teamspaces
        .add_member(
            workspace_id,
            teamspace_id,
            actor_id,
            user_id,
            request_id_value(request),
            TimestampMillis::now(),
        )
        .await
        .map(|member: TeamspaceMemberRecord| (StatusCode::CREATED, Json(member)).into_response())
        .map_err(|error| problem(error, instance, request))
}

async fn remove_member(
    State(state): State<ZacaTeamspaceState>,
    Path((workspace, teamspace, user)): Path<(String, String, String)>,
    headers: HeaderMap,
    request_id: Option<Extension<RequestId>>,
) -> Result<StatusCode, ApiError> {
    let instance =
        format!("/api/v1/workspaces/{workspace}/teamspaces/{teamspace}/members/{user}");
    let request = request_id.as_ref();
    let (workspace_id, teamspace_id, actor_id) =
        scope(&state, &headers, &workspace, &teamspace, &instance, request).await?;
    let user_id = parse_id(&user, &instance, request)?;
    state
        .teamspaces
        .remove_member(
            workspace_id,
            teamspace_id,
            actor_id,
            user_id,
            request_id_value(request),
            TimestampMillis::now(),
        )
        .await
        .map(|()| StatusCode::NO_CONTENT)
        .map_err(|error| problem(error, instance, request))
}

async fn scope(
    state: &ZacaTeamspaceState,
    headers: &HeaderMap,
    workspace: &str,
    teamspace: &str,
    instance: &str,
    request_id: Option<&Extension<RequestId>>,
) -> Result<(Id, Id, Id), ApiError> {
    let session = authenticate_session(
        &state.identity,
        state.cookie_mode,
        headers,
        instance,
        request_id,
    )
    .await?;
    Ok((
        parse_id(workspace, instance, request_id)?,
        parse_id(teamspace, instance, request_id)?,
        session.user.id,
    ))
}

fn parse_id(
    value: &str,
    instance: &str,
    request_id: Option<&Extension<RequestId>>,
) -> Result<Id, ApiError> {
    value
        .parse()
        .map_err(|_| not_found(instance.to_owned(), request_id))
}

fn not_found(instance: String, request_id: Option<&Extension<RequestId>>) -> ApiError {
    ApiError::new(
        StatusCode::NOT_FOUND,
        "teamspace_not_found",
        "Teamspace not found",
        "The requested teamspace was not found.",
        instance,
        request_id,
    )
}

/// The problem of a private default teamspace, shared with upstream's `teamspace_problem`.
pub(crate) fn private_default_problem(
    instance: String,
    request_id: Option<&Extension<RequestId>>,
) -> ApiError {
    ApiError::new(
        StatusCode::UNPROCESSABLE_ENTITY,
        "teamspace_default_private",
        "Default teamspace cannot be private",
        "The first teamspace is where new pages of everyone go, so it stays open to the workspace. \
         Move another teamspace to the top first.",
        instance,
        request_id,
    )
}

fn problem(
    error: ZacaTeamspaceError,
    instance: String,
    request_id: Option<&Extension<RequestId>>,
) -> ApiError {
    match error {
        ZacaTeamspaceError::NotFound => not_found(instance, request_id),
        ZacaTeamspaceError::Invalid { field } => validation(field, &instance, request_id),
        ZacaTeamspaceError::PrivateDefault => private_default_problem(instance, request_id),
        ZacaTeamspaceError::Corrupt | ZacaTeamspaceError::Unavailable(_) => ApiError::new(
            StatusCode::INTERNAL_SERVER_ERROR,
            "teamspace_unavailable",
            "Teamspace unavailable",
            "The teamspace could not be read or changed.",
            instance,
            request_id,
        ),
    }
}
