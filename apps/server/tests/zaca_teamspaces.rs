//! Zacatrus patch (ZACA-CHANGES.md): private teamspaces. A teamspace is Workspace or Private;
//! a private one and everything in it (pages, comments, files, versions, databases and their
//! rows, trash, search, mentions, co-editing) exists only for its listed members and for the
//! workspace's owners and admins. The whole app runs here (`App::build`), so the rule is checked
//! where every client reaches it: the web API, the public API, MCP and the collab socket.
//!
//! `no_route_leaks_a_private_teamspace_to_a_non_member` is the leak guard: it takes every
//! operation from the OpenAPI document and every MCP tool at test time, calls them as a member
//! who is not in the teamspace with the real ids, and fails if the marker that is in the
//! teamspace's name and in every kind of content comes back. A route upstream adds is covered
//! without touching this file.

use std::collections::BTreeMap;

use orbit_platform::{Id, TimestampMillis};
use orbit_server::repositories::api_tokens::{ApiTokenRepository, ApiTokenScope, TokenProjects};
use serde_json::{Value, json};
use tempfile::TempDir;

use crate::collab_support::{COOKIE, Client, Server, Users, add_user, create_page, fast_config, setup};

/// The word that must never reach a non-member. It is in the teamspace's name, a page title and
/// body, a stored version, a comment and its quote, a file name and its bytes, a database and a
/// row, and a trashed page.
const MARK: &str = "ZACAMARK";

struct World {
    server: Server,
    users: Users,
    ws: String,
    /// `users.member`: Alice, listed in the private teamspace.
    alice: String,
    alice_id: Id,
    admin: String,
    bob: String,
    bob_id: Id,
    guest: String,
    guest_id: Id,
    /// The default teamspace.
    general: Value,
    /// The private teamspace, named with the marker.
    ofi: Value,
    /// Alice's page in Ofi (marker in title and body), after its edits.
    page: Value,
    thread_id: String,
    comment_id: String,
    file_id: String,
    version_id: String,
    database_id: String,
    row_id: String,
    trashed_id: String,
    project_id: String,
}

impl World {
    async fn new(root: &TempDir) -> Self {
        let server = Server::start(root, fast_config()).await;
        let users = setup(&server).await;
        let ws = users.workspace.clone();
        let (admin_id, admin) =
            add_user(&server, Some(&ws), "ada@example.com", "Ada Admin").await;
        set_role(&server, admin_id, "admin").await;
        let (bob_id, bob) = add_user(&server, Some(&ws), "bob@example.com", "Bob Builder").await;
        let (guest_id, guest) =
            add_user(&server, Some(&ws), "guest@example.com", "Gus Guest").await;
        set_role(&server, guest_id, "guest").await;
        let alice = users.member.clone();
        let alice_id = users.member_id;
        let owner = users.owner.clone();
        let w = |path: &str| format!("/api/v1/workspaces/{ws}{path}");

        let (status, list) = server.api(&owner, "GET", &w("/teamspaces"), None).await;
        assert_eq!(status, 200, "{list}");
        let general = list["items"][0].clone();
        assert_eq!(general["is_default"], true);
        assert_eq!(general["private"], false, "the patch adds `private` to a teamspace");

        let (status, ofi) = server
            .api(&owner, "POST", &w("/teamspaces"), Some(json!({"name": format!("Ofi {MARK}")})))
            .await;
        assert_eq!(status, 201, "{ofi}");
        let ofi_id = ofi["id"].as_str().unwrap().to_owned();
        let (status, access) = server
            .api(&owner, "PUT", &w(&format!("/teamspaces/{ofi_id}/access")), Some(json!({"private": true})))
            .await;
        assert_eq!(status, 200, "{access}");
        assert_eq!(access["private"], true);
        // The owner is not listed (owners and admins see everything), Alice is.
        assert_eq!(access["members"].as_array().unwrap().len(), 0);
        let (status, member) = server
            .api(&owner, "POST", &w(&format!("/teamspaces/{ofi_id}/members")), Some(json!({"user_id": alice_id.to_string()})))
            .await;
        assert_eq!(status, 201, "{member}");
        assert_eq!(member["user_id"], alice_id.to_string());

        // Alice fills the teamspace with every kind of content.
        let page = create_page(
            &server,
            &users,
            &alice,
            json!({"teamspace_id": ofi_id, "title": format!("{MARK} title")}),
            &format!("{MARK} body"),
        )
        .await;
        let page_id = page["id"].as_str().unwrap().to_owned();
        // A second edit of an older page stores the first body as a version.
        sqlx::query("UPDATE pages SET created_at = created_at - 3600000 WHERE id = $1")
            .bind(&page_id)
            .execute(server.database.pool())
            .await
            .unwrap();
        let (status, page) = server
            .api(
                &alice,
                "PATCH",
                &w(&format!("/pages/{page_id}")),
                Some(json!({"expected_version": page["version"], "content": paragraph(&format!("{MARK} body, second edit"))})),
            )
            .await;
        assert_eq!(status, 200, "{page}");
        let (status, versions) = server.api(&alice, "GET", &w(&format!("/pages/{page_id}/versions")), None).await;
        assert_eq!(status, 200, "{versions}");
        let version_id = versions["items"][0]["id"].as_str().expect("one version").to_owned();

        let (status, thread) = server
            .api(
                &alice,
                "POST",
                &w(&format!("/pages/{page_id}/threads")),
                Some(json!({"body": paragraph(&format!("{MARK} comment")), "quote": format!("{MARK} quote")})),
            )
            .await;
        assert_eq!(status, 201, "{thread}");
        let thread_id = thread["id"].as_str().unwrap().to_owned();
        let comment_id = thread["comments"][0]["id"].as_str().unwrap().to_owned();

        let file = upload(&server, &alice, &w(&format!("/pages/{page_id}/files")), &format!("{MARK}-file.txt"), format!("{MARK} file body").as_bytes()).await;
        let file_id = file["id"].as_str().expect("a file id").to_owned();

        let (status, database) = server
            .api(&alice, "POST", &w("/pages"), Some(json!({"kind": "database", "teamspace_id": ofi_id, "title": format!("{MARK} database")})))
            .await;
        assert_eq!(status, 201, "{database}");
        let database_id = database["id"].as_str().unwrap().to_owned();
        let (status, row) = server
            .api(&alice, "POST", &w(&format!("/databases/{database_id}/rows")), Some(json!({"title": format!("{MARK} row")})))
            .await;
        assert_eq!(status, 201, "{row}");
        let row_id = row["id"].as_str().unwrap().to_owned();

        let (status, trashed) = server
            .api(&alice, "POST", &w("/pages"), Some(json!({"teamspace_id": ofi_id, "title": format!("{MARK} trashed")})))
            .await;
        assert_eq!(status, 201, "{trashed}");
        let trashed_id = trashed["id"].as_str().unwrap().to_owned();
        let (status, _) = server
            .api(&alice, "DELETE", &w(&format!("/pages/{trashed_id}?expected_version={}", trashed["version"])), None)
            .await;
        assert_eq!(status, 204);

        let (status, _) = server.api(&alice, "PUT", &w(&format!("/pages/{page_id}/favorite")), None).await;
        assert!(status == 200 || status == 201 || status == 204, "favorite: {status}");
        let (status, _) = server.api(&alice, "POST", &w(&format!("/pages/{page_id}/visit")), None).await;
        assert_eq!(status, 204);

        let (status, projects) = server.api(&owner, "GET", &w("/projects"), None).await;
        assert_eq!(status, 200, "{projects}");
        let project_id = projects["items"][0]["id"]
            .as_str()
            .or_else(|| projects[0]["id"].as_str())
            .expect("the setup project")
            .to_owned();

        Self {
            server,
            users,
            ws,
            alice,
            alice_id,
            admin,
            bob,
            bob_id,
            guest,
            guest_id,
            general,
            ofi,
            page,
            thread_id,
            comment_id,
            file_id,
            version_id,
            database_id,
            row_id,
            trashed_id,
            project_id,
        }
    }

    fn w(&self, path: &str) -> String {
        format!("/api/v1/workspaces/{}{path}", self.ws)
    }

    fn ofi_id(&self) -> &str {
        self.ofi["id"].as_str().unwrap()
    }

    fn page_id(&self) -> &str {
        self.page["id"].as_str().unwrap()
    }

    async fn api(&self, token: &str, method: &str, path: &str, body: Option<Value>) -> (u16, Value) {
        self.server.api(token, method, &self.w(path), body).await
    }

    /// `(status, body)` as text, to look for the marker anywhere in the answer.
    async fn text(&self, token: &str, method: &str, path: &str) -> (u16, String) {
        let (status, body) = self.api(token, method, path, None).await;
        (status, body.to_string())
    }

    /// A bearer token of `actor` with every content scope and every project, like a personal MCP
    /// token. Only admins may mint tokens and the role is read again on each request, so `actor`
    /// is an admin while the token is minted and a plain member right after.
    async fn token(&self, actor: Id) -> String {
        set_role(&self.server, actor, "admin").await;
        let scopes = [
            ApiTokenScope::TasksRead,
            ApiTokenScope::TasksWrite,
            ApiTokenScope::TasksImport,
            ApiTokenScope::DocsRead,
            ApiTokenScope::DocsWrite,
            ApiTokenScope::ChatRead,
            ApiTokenScope::MailRead,
            ApiTokenScope::MailWrite,
        ];
        let issued = ApiTokenRepository::new(self.server.database.clone())
            .create(
                self.ws.parse().unwrap(),
                actor,
                "probe".to_owned(),
                TokenProjects::All,
                &scopes,
                false,
                None,
                "zaca-test",
                TimestampMillis::now(),
            )
            .await
            .unwrap();
        set_role(&self.server, actor, "member").await;
        issued.token
    }
}

async fn set_role(server: &Server, user_id: Id, role: &str) {
    sqlx::query("UPDATE memberships SET role = $1 WHERE user_id = $2")
        .bind(role)
        .bind(user_id.to_string())
        .execute(server.database.pool())
        .await
        .unwrap();
}

fn paragraph(text: &str) -> Value {
    json!([{"type": "paragraph", "content": [{"type": "text", "text": text, "styles": {}}], "children": []}])
}

async fn upload(server: &Server, token: &str, path: &str, name: &str, bytes: &[u8]) -> Value {
    let mut body = format!(
        "--B\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{name}\"\r\nContent-Type: text/plain\r\n\r\n"
    )
    .into_bytes();
    body.extend_from_slice(bytes);
    body.extend_from_slice(b"\r\n--B--\r\n");
    let response = server
        .http
        .post(format!("{}{path}", server.base))
        .header("origin", &server.base)
        .header("cookie", format!("{COOKIE}={token}"))
        .header("content-type", "multipart/form-data; boundary=B")
        .body(body)
        .send()
        .await
        .unwrap();
    let status = response.status().as_u16();
    let text = response.text().await.unwrap();
    assert_eq!(status, 201, "{text}");
    serde_json::from_str(&text).unwrap()
}

/// `Zaca-Prueba` of the patch: fails on upstream (Bob sees everything) and passes with it.
#[tokio::test]
async fn private_teamspace_hides_everything_from_a_non_member() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let page = w.page_id().to_owned();
    let ofi = w.ofi_id().to_owned();

    // Bob is a member of the workspace, not of the teamspace.
    let (status, list) = w.api(&w.bob, "GET", "/teamspaces", None).await;
    assert_eq!(status, 200);
    let names: Vec<&str> = list["items"].as_array().unwrap().iter().map(|t| t["name"].as_str().unwrap()).collect();
    assert_eq!(names, vec!["General"], "Bob lists only the open teamspace");
    let (status, pages) = w.text(&w.bob, "GET", "/pages").await;
    assert_eq!(status, 200);
    assert!(!pages.contains(MARK), "the page tree: {pages}");
    for path in [
        format!("/pages/{page}"),
        format!("/pages/{page}/versions"),
        format!("/pages/{page}/versions/{}", w.version_id),
        format!("/pages/{page}/threads"),
        format!("/pages/{page}/files/{}", w.file_id),
        format!("/databases/{}", w.database_id),
        format!("/pages/trash/{}", w.trashed_id),
        format!("/teamspaces/{ofi}/access"),
    ] {
        let (status, body) = w.text(&w.bob, "GET", &path).await;
        assert_eq!(status, 404, "{path}: {body}");
        assert!(!body.contains(MARK), "{path}: {body}");
    }
    for path in ["/pages/search?q=ZACAMARK", "/pages/trash", "/pages/recent", "/pages/favorites"] {
        let (status, body) = w.text(&w.bob, "GET", path).await;
        assert_eq!(status, 200, "{path}: {body}");
        assert!(!body.contains(MARK), "{path}: {body}");
    }
    // A guest sees no docs at all.
    let (status, body) = w.text(&w.guest, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 404, "{body}");

    // Alice (listed), the admin and the owner see the page and find it.
    for (who, token) in [("alice", &w.alice), ("admin", &w.admin), ("owner", &w.users.owner)] {
        let (status, body) = w.text(token, "GET", &format!("/pages/{page}")).await;
        assert_eq!(status, 200, "{who}: {body}");
        assert!(body.contains(MARK), "{who}: {body}");
        let (status, found) = w.api(token, "GET", "/pages/search?q=ZACAMARK", None).await;
        assert_eq!(status, 200);
        assert!(!found["items"].as_array().unwrap().is_empty(), "{who} searches: {found}");
        let (status, list) = w.api(token, "GET", "/teamspaces", None).await;
        assert_eq!(status, 200);
        let ofi_item = list["items"].as_array().unwrap().iter().find(|t| t["id"] == ofi).expect("Ofi listed");
        assert_eq!(ofi_item["private"], true, "{who}: {ofi_item}");
    }
    // The link to a private page answers like a missing one, not like a forbidden one.
    let (status, body) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 404);
    assert!(body.contains("page_not_found") || body.contains("not found"), "{body}");
    w.server.stop().await;
}

#[tokio::test]
async fn members_are_added_and_removed_and_anyone_who_sees_it_manages_it() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let ofi = w.ofi_id().to_owned();
    let page = w.page_id().to_owned();
    let members = format!("/teamspaces/{ofi}/members");

    // Only non-guest members of the workspace can be listed.
    let (status, body) = w.api(&w.users.owner, "POST", &members, Some(json!({"user_id": w.guest_id.to_string()}))).await;
    assert_eq!(status, 422, "{body}");
    let (status, body) = w.api(&w.users.owner, "POST", &members, Some(json!({"user_id": Id::new_v7().to_string()}))).await;
    assert_eq!(status, 422, "{body}");
    let (status, body) = w.api(&w.users.owner, "POST", &members, Some(json!({"user_id": "nonsense"}))).await;
    assert_eq!(status, 422, "{body}");
    // Bob cannot list himself: he does not see the teamspace.
    let (status, body) = w.api(&w.bob, "POST", &members, Some(json!({"user_id": w.bob_id.to_string()}))).await;
    assert_eq!(status, 404, "{body}");

    // Alice, a plain member who sees it, may add Bob; adding him twice is idempotent.
    let (status, body) = w.api(&w.alice, "POST", &members, Some(json!({"user_id": w.bob_id.to_string()}))).await;
    assert_eq!(status, 201, "{body}");
    let (status, body) = w.api(&w.alice, "POST", &members, Some(json!({"user_id": w.bob_id.to_string()}))).await;
    assert_eq!(status, 201, "{body}");
    let (status, access) = w.api(&w.bob, "GET", &format!("/teamspaces/{ofi}/access"), None).await;
    assert_eq!(status, 200, "{access}");
    assert_eq!(access["members"].as_array().unwrap().len(), 2, "{access}");
    let (status, body) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 200, "{body}");
    assert!(body.contains(MARK));
    let (status, found) = w.api(&w.bob, "GET", "/pages/search?q=ZACAMARK", None).await;
    assert_eq!(status, 200);
    assert!(!found["items"].as_array().unwrap().is_empty(), "{found}");

    // Bob leaves and loses it again; removing him again is 404.
    let (status, _) = w.api(&w.bob, "DELETE", &format!("{members}/{}", w.bob_id), None).await;
    assert_eq!(status, 204);
    let (status, body) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 404, "{body}");
    let (status, _) = w.api(&w.users.owner, "DELETE", &format!("{members}/{}", w.bob_id), None).await;
    assert_eq!(status, 404);

    // Opening the teamspace to the workspace shows it to Bob; closing it hides it again, and the
    // member list is kept meanwhile.
    let (status, access) = w.api(&w.alice, "PUT", &format!("/teamspaces/{ofi}/access"), Some(json!({"private": false}))).await;
    assert_eq!(status, 200, "{access}");
    assert_eq!(access["private"], false);
    assert_eq!(access["members"].as_array().unwrap().len(), 1);
    let (status, _) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 200);
    let (status, list) = w.api(&w.bob, "GET", "/teamspaces", None).await;
    assert_eq!(status, 200);
    assert_eq!(list["items"].as_array().unwrap().len(), 2);
    let (status, access) = w.api(&w.alice, "PUT", &format!("/teamspaces/{ofi}/access"), Some(json!({"private": true}))).await;
    assert_eq!(status, 200, "{access}");
    assert_eq!(access["members"].as_array().unwrap().len(), 1, "Alice was listed already");
    let (status, _) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 404);

    // Someone removed from the workspace loses the row (and the teamspace stays private).
    let (status, _) = w.api(&w.users.owner, "POST", &members, Some(json!({"user_id": w.bob_id.to_string()}))).await;
    assert_eq!(status, 201);
    sqlx::query("DELETE FROM memberships WHERE user_id = $1")
        .bind(w.bob_id.to_string())
        .execute(w.server.database.pool())
        .await
        .unwrap();
    let (status, access) = w.api(&w.users.owner, "GET", &format!("/teamspaces/{ofi}/access"), None).await;
    assert_eq!(status, 200);
    assert_eq!(access["private"], true);
    assert_eq!(access["members"].as_array().unwrap().len(), 1, "{access}");
    w.server.stop().await;
}

#[tokio::test]
async fn the_default_teamspace_stays_open_to_the_workspace() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let general = w.general["id"].as_str().unwrap().to_owned();
    let ofi = w.ofi_id().to_owned();
    let owner = w.users.owner.clone();

    let (status, body) = w.api(&owner, "PUT", &format!("/teamspaces/{general}/access"), Some(json!({"private": true}))).await;
    assert_eq!(status, 422, "{body}");
    assert_eq!(body["code"], "teamspace_default_private", "{body}");
    // Moving the private teamspace to the top would make it the default.
    let (status, body) = w.api(&owner, "POST", &format!("/teamspaces/{ofi}/move"), Some(json!({"expected_version": w.ofi["version"], "position": 0}))).await;
    assert_eq!(status, 422, "{body}");
    assert_eq!(body["code"], "teamspace_default_private", "{body}");
    // So would moving the default below it.
    let (status, body) = w.api(&owner, "POST", &format!("/teamspaces/{general}/move"), Some(json!({"expected_version": w.general["version"], "position": 5}))).await;
    assert_eq!(status, 422, "{body}");
    // And deleting the default while the private one comes next.
    let (status, body) = w.api(&owner, "DELETE", &format!("/teamspaces/{general}?expected_version={}", w.general["version"]), None).await;
    assert_eq!(status, 422, "{body}");
    assert_eq!(body["code"], "teamspace_default_private", "{body}");
    // With an open teamspace at the top the delete goes through.
    let (status, third) = w.api(&owner, "POST", "/teamspaces", Some(json!({"name": "Tres"}))).await;
    assert_eq!(status, 201, "{third}");
    let (status, list) = w.api(&owner, "POST", &format!("/teamspaces/{}/move", third["id"].as_str().unwrap()), Some(json!({"expected_version": third["version"], "position": 0}))).await;
    assert_eq!(status, 200, "{list}");
    let (status, general_now) = w.api(&owner, "GET", "/teamspaces", None).await;
    assert_eq!(status, 200);
    let general_version = general_now["items"].as_array().unwrap().iter().find(|t| t["id"] == general).unwrap()["version"].clone();
    let (status, body) = w.api(&owner, "DELETE", &format!("/teamspaces/{general}?expected_version={general_version}"), None).await;
    assert_eq!(status, 204, "{body}");
    w.server.stop().await;
}

#[tokio::test]
async fn pages_move_between_private_and_open_teamspaces() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let general = w.general["id"].as_str().unwrap().to_owned();
    let ofi = w.ofi_id().to_owned();
    let page = w.page_id().to_owned();

    // Bob cannot create or move a page into a teamspace he does not see.
    let (status, body) = w.api(&w.bob, "POST", "/pages", Some(json!({"teamspace_id": ofi, "title": "Bob's"}))).await;
    assert_eq!(status, 404, "{body}");
    assert_eq!(body["code"], "teamspace_not_found", "{body}");
    let (status, bobs) = w.api(&w.bob, "POST", "/pages", Some(json!({"teamspace_id": general, "title": "Bob's"}))).await;
    assert_eq!(status, 201, "{bobs}");
    let (status, body) = w
        .api(&w.bob, "POST", &format!("/pages/{}/move", bobs["id"].as_str().unwrap()), Some(json!({"expected_version": bobs["version"], "parent_id": null, "teamspace_id": ofi, "position": 0})))
        .await;
    assert_eq!(status, 404, "{body}");

    // Alice moves her page into General: Bob sees it. Back into Ofi: he does not.
    let (status, moved) = w
        .api(&w.alice, "POST", &format!("/pages/{page}/move"), Some(json!({"expected_version": w.page["version"], "parent_id": null, "teamspace_id": general, "position": 0})))
        .await;
    assert_eq!(status, 200, "{moved}");
    let (status, body) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 200, "{body}");
    assert!(body.contains(MARK));
    let (status, found) = w.api(&w.bob, "GET", "/pages/search?q=ZACAMARK", None).await;
    assert_eq!(status, 200);
    assert!(!found["items"].as_array().unwrap().is_empty(), "{found}");
    let (status, body) = w.text(&w.bob, "GET", &format!("/pages/{page}/threads")).await;
    assert_eq!(status, 200, "{body}");
    assert!(body.contains(MARK));
    let (status, moved) = w
        .api(&w.alice, "POST", &format!("/pages/{page}/move"), Some(json!({"expected_version": moved["version"], "parent_id": null, "teamspace_id": ofi, "position": 0})))
        .await;
    assert_eq!(status, 200, "{moved}");
    let (status, _) = w.text(&w.bob, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 404);
    let (status, found) = w.api(&w.bob, "GET", "/pages/search?q=ZACAMARK", None).await;
    assert_eq!(status, 200);
    assert!(found["items"].as_array().unwrap().is_empty(), "{found}");
    w.server.stop().await;
}

#[tokio::test]
async fn removing_a_member_closes_their_open_collab_session() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let page = w.page_id().to_owned();
    let ofi = w.ofi_id().to_owned();

    // Bob cannot even open the socket.
    let url = w.server.ws_url(&w.ws, &page, &format!("v=1&epoch={}", w.page["collab_epoch"].as_str().unwrap()));
    let base = w.server.base.clone();
    assert_eq!(w.server.socket(&url, Some(&w.bob), Some(&base)).await.err(), Some(404));

    // Alice is editing when the owner removes her from the teamspace: her socket closes.
    let mut alice = Client::open(&w.server, &w.users, &w.alice, &page).await;
    let (status, _) = w.api(&w.users.owner, "DELETE", &format!("/teamspaces/{ofi}/members/{}", w.alice_id), None).await;
    assert_eq!(status, 204);
    assert_eq!(alice.wait_close().await, 4403);
    let (status, _) = w.text(&w.alice, "GET", &format!("/pages/{page}")).await;
    assert_eq!(status, 404);

    // Listed again, she is back; making the teamspace private while editing cuts a non-member.
    let (status, _) = w.api(&w.users.owner, "POST", &format!("/teamspaces/{ofi}/members"), Some(json!({"user_id": w.alice_id.to_string()}))).await;
    assert_eq!(status, 201);
    let (status, _) = w.api(&w.users.owner, "PUT", &format!("/teamspaces/{ofi}/access"), Some(json!({"private": false}))).await;
    assert_eq!(status, 200);
    let mut bob = Client::open(&w.server, &w.users, &w.bob, &page).await;
    let (status, _) = w.api(&w.users.owner, "PUT", &format!("/teamspaces/{ofi}/access"), Some(json!({"private": true}))).await;
    assert_eq!(status, 200);
    assert_eq!(bob.wait_close().await, 4403);
    w.server.stop().await;
}

#[tokio::test]
async fn mentions_in_a_private_teamspace_do_not_reach_non_members() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let page = w.page_id().to_owned();
    let mention = |user: Id, name: &str| json!({"type": "mention", "props": {"userId": user.to_string(), "name": name}});

    // In the page body and in a comment, Alice mentions Bob (not listed) and the admin (sees it).
    let content = json!([{"type": "paragraph", "content": [
        {"type": "text", "text": format!("{MARK} hello "), "styles": {}},
        mention(w.bob_id, "Bob Builder"),
        {"type": "text", "text": " and ", "styles": {}},
        mention(w.users.owner_id, "Olivia Owner"),
    ], "children": []}]);
    let (status, body) = w.api(&w.alice, "PATCH", &format!("/pages/{page}"), Some(json!({"expected_version": w.page["version"], "content": content.clone()}))).await;
    assert_eq!(status, 200, "{body}");
    let (status, body) = w.api(&w.alice, "POST", &format!("/pages/{page}/threads"), Some(json!({"body": content}))).await;
    assert_eq!(status, 201, "{body}");

    let (status, inbox) = w.text(&w.bob, "GET", "/notifications").await;
    assert_eq!(status, 200, "{inbox}");
    assert!(!inbox.contains(MARK) && !inbox.contains(&page), "Bob was notified: {inbox}");
    let (status, inbox) = w.text(&w.users.owner, "GET", "/notifications").await;
    assert_eq!(status, 200, "{inbox}");
    assert!(inbox.contains(&page), "the owner was not notified: {inbox}");
    w.server.stop().await;
}

/// The leak guard. Every operation of the OpenAPI document (web API and public API) and every
/// MCP tool, called as Bob with the real ids of the private content, must answer without the
/// marker. The document is read at test time, so a route upstream adds is covered too.
#[tokio::test]
async fn no_route_leaks_a_private_teamspace_to_a_non_member() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let document: Value = serde_json::from_str(&orbit_server::openapi::openapi_json().unwrap()).unwrap();
    let ids = w.known_ids();
    let bearer = w.token(w.bob_id).await;
    let mut leaks = Vec::new();
    let mut calls = 0usize;

    for operation in operations(&document, &ids) {
        let (status, text) = if operation.path.starts_with("/api/public/") {
            w.bearer_call(&bearer, &operation).await
        } else {
            w.session_call(&w.bob, &operation).await
        };
        calls += 1;
        if text.contains(MARK) {
            leaks.push(format!("{} {} → {status}: {}", operation.method, operation.template, snippet(&text)));
        }
    }
    assert!(calls > 300, "the document should hold hundreds of operations, got {calls}");

    // MCP: every tool, with the private ids as arguments.
    let tools = w.mcp(&bearer, "tools/list", json!({})).await;
    let tools = tools["result"]["tools"].as_array().cloned().unwrap_or_default();
    assert!(tools.len() > 20, "MCP tools: {tools:?}");
    for tool in &tools {
        let name = tool["name"].as_str().unwrap();
        let arguments = example(&document, &tool["inputSchema"], "", &ids);
        let answer = w.mcp(&bearer, "tools/call", json!({"name": name, "arguments": arguments})).await.to_string();
        if answer.contains(MARK) {
            leaks.push(format!("MCP {name}: {}", snippet(&answer)));
        }
    }

    // The co-editing socket.
    let url = w.server.ws_url(&w.ws, &w.page_id().to_owned(), &format!("v=1&epoch={}", w.page["collab_epoch"].as_str().unwrap()));
    let base = w.server.base.clone();
    if w.server.socket(&url, Some(&w.bob), Some(&base)).await.is_ok() {
        leaks.push("collab socket: Bob joined the private page".to_owned());
    }

    assert!(leaks.is_empty(), "the marker of the private teamspace leaked through:\n  {}", leaks.join("\n  "));

    // The probes changed nothing Alice sees.
    let (status, body) = w.text(&w.alice, "GET", &format!("/pages/{}", w.page_id())).await;
    assert_eq!(status, 200, "{body}");
    assert!(body.contains(MARK));
    w.server.stop().await;
}

struct Operation {
    method: String,
    template: String,
    path: String,
    body: Option<Value>,
}

impl World {
    /// The real ids, by the parameter and field names the document uses for them.
    fn known_ids(&self) -> BTreeMap<&'static str, String> {
        let mut ids = BTreeMap::new();
        ids.insert("workspace_id", self.ws.clone());
        ids.insert("teamspace_id", self.ofi_id().to_owned());
        ids.insert("page_id", self.page_id().to_owned());
        ids.insert("parent_id", self.page_id().to_owned());
        ids.insert("doc_id", self.page_id().to_owned());
        ids.insert("thread_id", self.thread_id.clone());
        ids.insert("comment_id", self.comment_id.clone());
        ids.insert("file_id", self.file_id.clone());
        ids.insert("version_id", self.version_id.clone());
        ids.insert("database_id", self.database_id.clone());
        ids.insert("row_id", self.row_id.clone());
        ids.insert("trashed_page_id", self.trashed_id.clone());
        ids.insert("user_id", self.alice_id.to_string());
        ids.insert("project_id", self.project_id.clone());
        ids.insert("q", MARK.to_owned());
        ids.insert("query", MARK.to_owned());
        ids.insert("search", MARK.to_owned());
        ids
    }

    async fn session_call(&self, token: &str, operation: &Operation) -> (u16, String) {
        let mut request = self
            .server
            .http
            .request(operation.method.parse().unwrap(), format!("{}{}", self.server.base, operation.path))
            .header("origin", &self.server.base)
            .header("cookie", format!("{COOKIE}={token}"));
        if let Some(body) = &operation.body {
            request = request.json(body);
        }
        send(request).await
    }

    async fn bearer_call(&self, bearer: &str, operation: &Operation) -> (u16, String) {
        let mut request = self
            .server
            .http
            .request(operation.method.parse().unwrap(), format!("{}{}", self.server.base, operation.path))
            .bearer_auth(bearer);
        if let Some(body) = &operation.body {
            request = request.json(body);
        }
        send(request).await
    }

    /// A JSON-RPC call to `/mcp`. The MCP endpoint only serves the configured public origin
    /// (`http://127.0.0.1:8080` by default), so the request names that host.
    async fn mcp(&self, bearer: &str, method: &str, params: Value) -> Value {
        let response = self
            .server
            .http
            .post(format!("{}/mcp", self.server.base))
            .header("host", "127.0.0.1:8080")
            .header("origin", "http://127.0.0.1:8080")
            .header("accept", "application/json, text/event-stream")
            .header("mcp-protocol-version", "2025-11-25")
            .bearer_auth(bearer)
            .json(&json!({"jsonrpc": "2.0", "id": 1, "method": method, "params": params}))
            .send()
            .await
            .unwrap();
        let status = response.status().as_u16();
        let text = response.text().await.unwrap();
        assert!(status < 500, "MCP {method}: {status} {text}");
        serde_json::from_str(&text).unwrap_or(Value::String(text))
    }
}

async fn send(request: reqwest::RequestBuilder) -> (u16, String) {
    let response = request.send().await.unwrap();
    let status = response.status().as_u16();
    let text = response.text().await.unwrap_or_default();
    (status, text)
}

fn snippet(text: &str) -> String {
    let at = text.find(MARK).unwrap_or(0);
    let start = at.saturating_sub(60);
    let end = (at + 80).min(text.len());
    let mut s = start;
    while !text.is_char_boundary(s) {
        s -= 1;
    }
    let mut e = end;
    while !text.is_char_boundary(e) {
        e += 1;
    }
    text[s..e].replace('\n', " ")
}

/// Every operation under the workspace scope and the public API, with the private ids in the
/// path and a body that fits its schema (the private ids wherever a field is named like one).
/// Reads first, then writes, deletes last, so that a probe does not hide what a later one reads.
fn operations(document: &Value, ids: &BTreeMap<&'static str, String>) -> Vec<Operation> {
    let mut operations = Vec::new();
    for (template, item) in document["paths"].as_object().unwrap() {
        if !template.starts_with("/api/v1/workspaces/{workspace_id}") && !template.starts_with("/api/public/v1/") {
            continue;
        }
        for (method, operation) in item.as_object().unwrap() {
            if !["get", "post", "patch", "put", "delete"].contains(&method.as_str()) {
                continue;
            }
            let mut path = template.clone();
            let mut query = Vec::new();
            for parameter in operation["parameters"].as_array().into_iter().flatten() {
                let parameter = resolve(document, parameter);
                let name = parameter["name"].as_str().unwrap();
                let value = match example(document, &parameter["schema"], name, ids) {
                    Value::String(value) => value,
                    other => other.to_string(),
                };
                if parameter["in"] == "path" {
                    path = path.replace(&format!("{{{name}}}"), &value);
                } else if parameter["in"] == "query" && (parameter["required"] == true || ids.contains_key(name)) {
                    query.push(format!("{name}={value}"));
                }
            }
            if !query.is_empty() {
                path = format!("{path}?{}", query.join("&"));
            }
            let schema = &operation["requestBody"]["content"]["application/json"]["schema"];
            let body = schema.is_object().then(|| example(document, schema, "", ids));
            operations.push(Operation {
                method: method.to_uppercase(),
                template: template.clone(),
                path,
                body,
            });
        }
    }
    operations.sort_by_key(|operation| match operation.method.as_str() {
        "GET" => 0,
        "DELETE" => 2,
        _ => 1,
    });
    operations
}

fn resolve<'a>(document: &'a Value, value: &'a Value) -> &'a Value {
    match value["$ref"].as_str() {
        Some(reference) => {
            let mut node = document;
            for part in reference.trim_start_matches("#/").split('/') {
                node = &node[part];
            }
            resolve(document, node)
        }
        None => value,
    }
}

/// A value for `schema`: a known id for a field named like one, else something of the right
/// type. Objects get their required properties and every property named like a known id.
fn example(document: &Value, schema: &Value, name: &str, ids: &BTreeMap<&'static str, String>) -> Value {
    let schema = resolve(document, schema);
    if let Some(id) = ids.get(name) {
        if schema["type"] == "array" {
            return json!([id]);
        }
        if schema["type"] != "integer" && schema["type"] != "boolean" && schema["type"] != "object" {
            return Value::String(id.clone());
        }
    }
    if let Some(variants) = schema["oneOf"].as_array().or_else(|| schema["anyOf"].as_array()) {
        if let Some(first) = variants.iter().find(|v| resolve(document, v)["type"] != "null") {
            return example(document, first, name, ids);
        }
    }
    if let Some(all) = schema["allOf"].as_array() {
        let mut merged = serde_json::Map::new();
        for part in all {
            if let Value::Object(object) = example(document, part, name, ids) {
                merged.extend(object);
            }
        }
        return Value::Object(merged);
    }
    if let Some(values) = schema["enum"].as_array() {
        return values.first().cloned().unwrap_or(Value::Null);
    }
    let kind = schema["type"].as_str().or_else(|| schema["type"].as_array().and_then(|t| t.iter().find_map(|v| v.as_str().filter(|s| *s != "null"))));
    match kind {
        Some("object") | None if schema["properties"].is_object() => {
            let required: Vec<&str> = schema["required"].as_array().into_iter().flatten().filter_map(Value::as_str).collect();
            let mut object = serde_json::Map::new();
            for (property, property_schema) in schema["properties"].as_object().unwrap() {
                if required.contains(&property.as_str()) || ids.contains_key(property.as_str()) {
                    object.insert(property.clone(), example(document, property_schema, property, ids));
                }
            }
            Value::Object(object)
        }
        Some("array") => {
            let item = &schema["items"];
            if item.is_object() && ids.contains_key(name.trim_end_matches('s')) {
                json!([ids[name.trim_end_matches('s')]])
            } else {
                json!([])
            }
        }
        Some("integer") | Some("number") => json!(schema["minimum"].as_i64().unwrap_or(0)),
        Some("boolean") => json!(false),
        Some("string") => match schema["format"].as_str() {
            Some("date-time") => json!("2026-01-01T00:00:00Z"),
            Some("date") => json!("2026-01-01"),
            _ => json!("probe"),
        },
        _ => json!({}),
    }
}

/// A member given admin-like permissions through a custom role (`pages.purge`, `workspace.update`)
/// still does not reach a private teamspace: emptying the trash leaves its pages, and the storage
/// panel's list of largest files hides their names.
#[tokio::test]
async fn a_custom_role_does_not_reach_the_private_trash_or_its_file_names() {
    let root = TempDir::new().unwrap();
    let w = World::new(&root).await;
    let owner = w.users.owner.clone();

    let (status, role) = w.api(&owner, "POST", "/roles", Some(json!({"name": "Limpieza", "permissions": ["pages.purge", "workspace.update"]}))).await;
    assert_eq!(status, 201, "{role}");
    let (status, members) = w.api(&owner, "GET", "/members", None).await;
    assert_eq!(status, 200, "{members}");
    let bob = members["items"]
        .as_array()
        .unwrap()
        .iter()
        .find(|m| m["user_id"] == w.bob_id.to_string() || m["user"]["id"] == w.bob_id.to_string())
        .expect("Bob's membership")
        .clone();
    let (status, body) = w
        .api(&owner, "PUT", &format!("/members/{}/custom-role", bob["id"].as_str().unwrap()), Some(json!({"role_id": role["id"], "expected_version": bob["version"]})))
        .await;
    assert!(status == 200 || status == 204, "{status} {body}");

    // The file of the private page is the largest (the only) one, and the panel lists it as private.
    let (status, storage) = w.text(&w.bob, "GET", "/storage?files=50").await;
    assert_eq!(status, 200, "{storage}");
    assert!(!storage.contains(MARK), "the storage panel named a private file: {storage}");
    let (status, storage) = w.text(&w.users.owner, "GET", "/storage?files=50").await;
    assert_eq!(status, 200, "{storage}");
    assert!(storage.contains(MARK), "the owner sees the file name: {storage}");

    // Emptying the trash purges nothing Bob does not see; Alice's trashed page is still there.
    let (status, emptied) = w.api(&w.bob, "POST", "/pages/trash/empty", None).await;
    assert_eq!(status, 200, "{emptied}");
    assert_eq!(emptied["purged"], 0, "{emptied}");
    let (status, body) = w.text(&w.alice, "GET", &format!("/pages/trash/{}", w.trashed_id)).await;
    assert_eq!(status, 200, "{body}");
    assert!(body.contains(MARK));
    // Purging it by id answers like a page Bob does not see.
    let (status, body) = w.api(&w.bob, "DELETE", &format!("/pages/{}/permanent?expected_version=1", w.trashed_id), None).await;
    assert_eq!(status, 404, "{body}");
    let (status, _) = w.text(&w.alice, "GET", &format!("/pages/trash/{}", w.trashed_id)).await;
    assert_eq!(status, 200);
    // The owner, who sees it and may purge, empties the trash and it goes.
    let (status, emptied) = w.api(&w.users.owner, "POST", "/pages/trash/empty", None).await;
    assert_eq!(status, 200, "{emptied}");
    assert_eq!(emptied["purged"], 1, "{emptied}");
    w.server.stop().await;
}
