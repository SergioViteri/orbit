// Zacatrus patch (ZACA-GO.md): private teamspaces. These tests compile on upstream on purpose (they only use
// upstream's symbols and raw SQL for the zaca_ tables), so that "without the patch" they fail instead of
// not compiling: Zaca-Prueba.

package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coollabsio/orbit/server/internal/apitokens"
	"github.com/coollabsio/orbit/server/internal/databases"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
	"github.com/coollabsio/orbit/server/internal/testdb"
	"github.com/gorilla/websocket"
)

// zacaMark is a word that appears only in the private page's title, so any leak is one grep away.
const zacaMark = "ZACAMARK"

// zacaLeaked: the body carries one of the private titles (the bare mark may be an echo of a query argument).
func zacaLeaked(body string) bool {
	for _, title := range []string{"secreto", "tabla", "papelera"} {
		if strings.Contains(body, zacaMark+" "+title) {
			return true
		}
	}
	return false
}

// zacaWorld is a workspace with an open default teamspace (General) and a private one (Ofi) holding one
// page. Alice is listed in Ofi; Bob is a plain member who is not; there are also an admin, a guest and the owner.
type zacaWorld struct {
	t       *testing.T
	server  *App
	origin  string
	handler http.Handler
	ws      id.ID
	general string
	ofi     string
	page    string
	owner   string
	admin   string
	alice   string
	bob     string
	guest   string
	bobID   id.ID
	guestID id.ID
}

func zacaSetup(t *testing.T) *zacaWorld {
	t.Helper()
	ctx := context.Background()
	cfg := testConfig(t)
	// The route enumeration below makes hundreds of calls in a second.
	for _, limit := range []*uint32{&cfg.RateLimits.AuthenticationPerMinute, &cfg.RateLimits.RecoveryPerMinute,
		&cfg.RateLimits.InvitationPerMinute, &cfg.RateLimits.UploadPerMinute, &cfg.RateLimits.GeneralPerMinute} {
		*limit = 1_000_000
	}
	server, err := Build(ctx, cfg, Options{Version: "0.0.0-test", Frontend: fstest.MapFS{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	database := server.Database()
	ownerID := testdb.User(t, database, "owner@zaca.test")
	ws := testdb.Workspace(t, database, ownerID, "Zaca")
	w := &zacaWorld{t: t, server: server, origin: cfg.HTTP.PublicOrigin, handler: server.Handler(), ws: ws,
		owner: testdb.Session(t, database, ownerID)}
	w.bobID = w.member(database, "bob@zaca.test", "member")
	aliceID := w.member(database, "alice@zaca.test", "member")
	adminID := w.member(database, "admin@zaca.test", "admin")
	w.guestID = w.member(database, "guest@zaca.test", "guest")
	w.alice = testdb.Session(t, database, aliceID)
	w.bob = testdb.Session(t, database, w.bobID)
	w.admin = testdb.Session(t, database, adminID)
	w.guest = testdb.Session(t, database, w.guestID)

	// The default teamspace first, then the one that becomes private, with its page.
	w.general = w.created(w.owner, "/teamspaces", `{"name":"General"}`)
	w.ofi = w.created(w.owner, "/teamspaces", `{"name":"Ofi"}`)
	w.page = w.created(w.owner, "/pages", fmt.Sprintf(`{"title":"%s secreto","teamspace_id":%q}`, zacaMark, w.ofi))

	// Private, with Alice listed: raw SQL instead of the patch's routes, so this file compiles on upstream.
	zacaExec(t, database, "CREATE TABLE IF NOT EXISTS zaca_teamspace_private (teamspace_id TEXT PRIMARY KEY, "+
		"workspace_id TEXT NOT NULL, created_by TEXT, created_at INTEGER NOT NULL)")
	zacaExec(t, database, "CREATE TABLE IF NOT EXISTS zaca_teamspace_members (teamspace_id TEXT NOT NULL, "+
		"workspace_id TEXT NOT NULL, user_id TEXT NOT NULL, created_at INTEGER NOT NULL, PRIMARY KEY (teamspace_id, user_id))")
	zacaExec(t, database, "INSERT INTO zaca_teamspace_private (teamspace_id, workspace_id, created_by, created_at) "+
		"VALUES ($1, $2, $3, 1)", w.ofi, ws.String(), ownerID.String())
	zacaExec(t, database, "INSERT INTO zaca_teamspace_members (teamspace_id, workspace_id, user_id, created_at) "+
		"VALUES ($1, $2, $3, 1)", w.ofi, ws.String(), aliceID.String())
	return w
}

func zacaExec(t *testing.T, database *db.Database, query string, args ...any) {
	t.Helper()
	if _, err := database.Pool().ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func (w *zacaWorld) member(database *db.Database, email, role string) id.ID {
	userID := testdb.User(w.t, database, email)
	testdb.Member(w.t, database, w.ws, userID, role)
	return userID
}

// call sends the request as the session token's user and returns the status and the body.
func (w *zacaWorld) call(token, method, path, body string) (int, string) {
	w.t.Helper()
	return w.raw(token, method, "/api/v1/workspaces/"+w.ws.String()+path, body)
}

// raw is call with the full URL path; a handler that streams or waits is cut after a few seconds.
func (w *zacaWorld) raw(token, method, path, body string) (int, string) {
	w.t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request := httptest.NewRequest(method, path, reader).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	w.handler.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

// created POSTs and returns the id of the created record.
func (w *zacaWorld) created(token, path, body string) string {
	w.t.Helper()
	status, response := w.call(token, http.MethodPost, path, body)
	if status != http.StatusCreated {
		w.t.Fatalf("POST %s: %d %s", path, status, response)
	}
	var record struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(response), &record); err != nil || record.ID == "" {
		w.t.Fatalf("POST %s: no id in %s", path, response)
	}
	return record.ID
}

func zacaNames(t *testing.T, body string) []string {
	t.Helper()
	var list struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("list: %s", body)
	}
	names := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		names = append(names, item.Name)
	}
	return names
}

// TestZacaPrivateTeamspaceHidesEverythingFromANonMember is the Zaca-Prueba of the patch: on upstream Bob sees
// everything (the teamspace, the page, the search hit); with the patch nothing of Ofi reaches him.
func TestZacaPrivateTeamspaceHidesEverythingFromANonMember(t *testing.T) {
	w := zacaSetup(t)
	// An open page whose title is one letter away from the private word.
	open := w.created(w.owner, "/pages", fmt.Sprintf(`{"title":"Zacamarx abierta","teamspace_id":%q}`, w.general))

	// Bob is a member of the workspace, not of the teamspace.
	status, body := w.call(w.bob, http.MethodGet, "/teamspaces", "")
	if status != 200 || strings.Join(zacaNames(t, body), ",") != "General" {
		t.Fatalf("Bob lists the teamspaces: %d %s", status, body)
	}
	for _, path := range []string{"/pages/" + w.page, "/pages/" + w.page + "/versions", "/pages/" + w.page + "/threads",
		"/pages/" + w.page + "/descendants"} {
		status, body := w.call(w.bob, http.MethodGet, path, "")
		if status != http.StatusNotFound || strings.Contains(body, zacaMark) {
			t.Errorf("Bob GET %s: %d %s", path, status, body)
		}
	}
	for _, path := range []string{"/pages", "/pages/search?q=" + zacaMark, "/search?q=" + zacaMark,
		"/search?section=docs&q=" + zacaMark, "/pages/trash", "/pages/recent", "/pages/favorites", "/search/recent"} {
		status, body := w.call(w.bob, http.MethodGet, path, "")
		if status != http.StatusOK || strings.Contains(body, zacaMark) {
			t.Errorf("Bob GET %s: %d %s", path, status, body)
		}
	}
	// ⌘K corrects typos from the words every member sees (the searches above built that vocabulary). For Bob
	// the private title's word is a typo of the open one; if it were a known word, he would learn it exists.
	status, body = w.call(w.bob, http.MethodGet, "/search?q="+strings.ToLower(zacaMark), "")
	if status != http.StatusOK || !strings.Contains(body, `"corrected":"zacamarx"`) || !strings.Contains(body, open) {
		t.Errorf("Bob GET /search with the private word: %d %s", status, body)
	}
	// A guest sees no docs at all.
	if status, body := w.call(w.guest, http.MethodGet, "/pages/"+w.page, ""); status != http.StatusNotFound {
		t.Errorf("guest GET page: %d %s", status, body)
	}
	// Alice (listed), the admin and the owner see the page and find it, and see the teamspace as private.
	for who, token := range map[string]string{"alice": w.alice, "admin": w.admin, "owner": w.owner} {
		status, body := w.call(token, http.MethodGet, "/pages/"+w.page, "")
		if status != http.StatusOK || !strings.Contains(body, zacaMark) {
			t.Errorf("%s GET page: %d %s", who, status, body)
		}
		for _, path := range []string{"/pages/search?q=" + zacaMark, "/search?q=" + zacaMark} {
			status, body = w.call(token, http.MethodGet, path, "")
			if status != http.StatusOK || !strings.Contains(body, zacaMark) {
				t.Errorf("%s GET %s: %d %s", who, path, status, body)
			}
		}
		status, body = w.call(token, http.MethodGet, "/teamspaces", "")
		if status != http.StatusOK || !strings.Contains(body, `"private":true`) {
			t.Errorf("%s lists the teamspaces: %d %s", who, status, body)
		}
	}
	// The link to a private page answers like a missing one, not like a forbidden one.
	if status, body := w.call(w.bob, http.MethodGet, "/pages/"+w.page, ""); status != http.StatusNotFound ||
		!strings.Contains(body, "not_found") {
		t.Errorf("Bob GET page: %d %s", status, body)
	}
	zacaRelationHidesPrivateRows(t, w)
}

// zacaRelationHidesPrivateRows: a database in General relates to one in Ofi and rolls up its titles. Upstream
// #212 rewrote the query of the relation links with its own copy of the visibility predicate, and its stored
// rollups and formulas are computed once for every reader: neither may show Bob the titles of the private
// rows, live or stored, while Alice (listed in Ofi) keeps seeing them.
func zacaRelationHidesPrivateRows(t *testing.T, w *zacaWorld) {
	t.Helper()
	open := w.created(w.owner, "/pages", fmt.Sprintf(`{"kind":"database","title":"Pedidos","teamspace_id":%q}`, w.general))
	secret := w.created(w.owner, "/pages", fmt.Sprintf(`{"kind":"database","title":"%s tabla","teamspace_id":%q}`,
		zacaMark, w.ofi))
	relation := w.created(w.owner, "/databases/"+open+"/properties", fmt.Sprintf(
		`{"name":"Ofi","type":"relation","config":{"database_id":%q,"limit":"none","two_way":false}}`, secret))
	w.created(w.owner, "/databases/"+open+"/properties", fmt.Sprintf(`{"name":"Nombres","type":"rollup",`+
		`"config":{"relation_property_id":%q,"target_property_id":%q,"function":"show_original"}}`,
		relation, zacaTitleProperty(t, w, secret)))
	hidden := w.created(w.owner, "/databases/"+secret+"/rows", fmt.Sprintf(`{"title":"%s secreto fila"}`, zacaMark))
	row := w.created(w.owner, "/databases/"+open+"/rows",
		fmt.Sprintf(`{"title":"Pedido 1","values":{%q:[%q]}}`, relation, hidden))
	check := func(when string) {
		for _, probe := range []struct{ method, path, body string }{
			{http.MethodGet, "/databases/" + open + "/rows/" + row, ""},
			{http.MethodPost, "/databases/" + open + "/query", "{}"},
		} {
			status, body := w.call(w.bob, probe.method, probe.path, probe.body)
			if status != http.StatusOK || zacaLeaked(body) {
				t.Errorf("%s, Bob %s %s: %d %s", when, probe.method, probe.path, status, body)
			}
			status, body = w.call(w.alice, probe.method, probe.path, probe.body)
			if status != http.StatusOK || !zacaLeaked(body) {
				t.Errorf("%s, Alice %s %s: %d %s", when, probe.method, probe.path, status, body)
			}
		}
	}
	check("live")
	// The job stores the rollups and formulas it may compute once for every reader; a private database must stay
	// out of them. Run here as the worker would.
	if _, err := databases.NewStore(w.server.Database()).RunComputedValuesJob(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	check("stored")
}

// zacaTitleProperty is the id of the title property of a database.
func zacaTitleProperty(t *testing.T, w *zacaWorld, database string) string {
	t.Helper()
	status, body := w.call(w.owner, http.MethodGet, "/databases/"+database, "")
	var detail struct {
		Properties []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal([]byte(body), &detail); err != nil || status != http.StatusOK {
		t.Fatalf("GET database: %d %s", status, body)
	}
	for _, property := range detail.Properties {
		if property.Type == "title" {
			return property.ID
		}
	}
	t.Fatalf("no title property in %s", body)
	return ""
}

// TestZacaNoRouteLeaksAPrivateTeamspaceToANonMember calls every registered route as Bob with the real ids of the
// private teamspace (and bodies and queries that carry them) and fails naming the route if the marker of the
// private page, database or trashed page comes back; then every MCP tool with the ids as arguments, and the
// co-editing socket of the private page.
func TestZacaNoRouteLeaksAPrivateTeamspaceToANonMember(t *testing.T) {
	w := zacaSetup(t)
	database := w.created(w.owner, "/pages", fmt.Sprintf(`{"kind":"database","title":"%s tabla","teamspace_id":%q}`, zacaMark, w.ofi))
	trashed := w.created(w.owner, "/pages", fmt.Sprintf(`{"title":"%s papelera","teamspace_id":%q}`, zacaMark, w.ofi))
	if status, body := w.call(w.owner, http.MethodDelete, "/pages/"+trashed+"?expected_version=0", ""); status/100 != 2 {
		t.Fatalf("trash the page: %d %s", status, body)
	}
	ids := map[string]string{"workspace_id": w.ws.String(), "workspace": w.ws.String(), "teamspace_id": w.ofi,
		"page_id": w.page, "parent_id": w.page, "doc_id": w.page, "id": w.page, "database_id": database,
		"user_id": w.bobID.String()}
	rich := fmt.Sprintf(`{"page_id":%[1]q,"parent_id":%[1]q,"teamspace_id":%[2]q,"database_id":%[3]q,"title":"x",`+
		`"q":%[4]q,"query":%[4]q,"ids":[%[1]q,%[3]q,%[5]q],"page_ids":[%[1]q,%[3]q,%[5]q],"expected_version":0}`,
		w.page, w.ofi, database, zacaMark, trashed)
	query := fmt.Sprintf("q=%s&query=%s&expected_version=0&page_id=%s&teamspace_id=%s&parent_id=%s",
		zacaMark, zacaMark, w.page, w.ofi, w.page)
	param := regexp.MustCompile(`\{([a-z_]+)(\.\.\.)?\}`)
	routes := w.server.mount.Router.Routes()
	sort.Slice(routes, func(i, j int) bool { return routes[i].Path+routes[i].Method < routes[j].Path+routes[j].Method })
	var leaks []string
	calls := 0
	statuses := map[int]int{}
	// Bob's session and membership have to survive the probes, or everything after a logout is a 401 and no probe.
	danger := regexp.MustCompile(`auth|session|logout|leave|password|credential`)
	for _, route := range routes {
		if danger.MatchString(route.Path) {
			continue
		}
		path := param.ReplaceAllStringFunc(route.Path, func(match string) string {
			name := param.FindStringSubmatch(match)[1]
			if value, ok := ids[name]; ok {
				return value
			}
			return trashed
		})
		bodies := []string{""}
		if route.Method == http.MethodPost || route.Method == http.MethodPut || route.Method == http.MethodPatch {
			bodies = []string{"{}", rich}
		}
		for _, body := range bodies {
			status, text := w.raw(w.bob, route.Method, path+"?"+query, body)
			calls++
			statuses[status]++
			if zacaLeaked(text) {
				leaks = append(leaks, fmt.Sprintf("%s %s → %d: %.300s", route.Method, route.Path, status, text))
			}
		}
	}
	t.Logf("%d calls: %v", calls, statuses)
	if calls < 300 {
		t.Fatalf("the router should hold hundreds of routes, got %d calls", calls)
	}

	// MCP: every tool, as an API token of Bob's with the docs scopes, with the private ids as arguments. Plain
	// members cannot issue tokens themselves (api_tokens.manage is owner/admin), so the row goes in by hand, hashed
	// as the store does.
	bobToken := "orb_" + id.New().String() + id.New().String()
	hash := sha256.Sum256([]byte(bobToken))
	zacaExec(t, w.server.Database(), "INSERT INTO api_tokens (id, workspace_id, project_id, name, token_hash, "+
		"token_prefix, scopes, created_by, created_at, service_account_id, expires_at, all_projects) "+
		"VALUES ($1, $2, NULL, 'probe', $3, $4, $5, $6, $7, NULL, NULL, 1)", id.New(), w.ws, hash[:], bobToken[:12],
		apitokens.FormatScopeList([]apitokens.Scope{apitokens.DocsRead, apitokens.DocsWrite, apitokens.TasksRead,
			apitokens.ChatRead}), w.bobID, timestamp.Now())
	issued := struct{ Token string }{bobToken}
	mcp := func(body string) string {
		request := httptest.NewRequest(http.MethodPost, w.origin+"/mcp", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		request.Header.Set("Authorization", "Bearer "+issued.Token)
		recorder := httptest.NewRecorder()
		w.handler.ServeHTTP(recorder, request)
		return recorder.Body.String()
	}
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Properties map[string]json.RawMessage `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	raw := mcp(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	if err := json.Unmarshal([]byte(raw), &listed); err != nil || len(listed.Result.Tools) < 5 {
		t.Fatalf("MCP tools/list (%v): %.400s", err, raw)
	}
	for _, tool := range listed.Result.Tools {
		arguments := map[string]any{}
		for name, property := range tool.InputSchema.Properties {
			// The property's type, as a word; a list of types or a $ref count as a string.
			kind := string(property)
			switch {
			case ids[name] != "":
				arguments[name] = ids[name]
			case name == "project_id":
				// Optional in the docs tools; a page id there is refused before anything is read.
				continue
			case name == "q" || strings.Contains(name, "query") || strings.Contains(name, "search") ||
				strings.Contains(name, "text") || strings.Contains(name, "title"):
				arguments[name] = zacaMark
			case strings.Contains(kind, `"type":"integer"`) || strings.Contains(kind, `"type":"number"`):
				arguments[name] = 1
			case strings.Contains(kind, `"type":"boolean"`):
				arguments[name] = true
			case strings.Contains(kind, `"type":"array"`):
				arguments[name] = []string{w.page, database, trashed}
			case strings.Contains(kind, `"type":"object"`):
				arguments[name] = map[string]any{}
			default:
				arguments[name] = w.page
			}
		}
		encoded, _ := json.Marshal(arguments)
		answer := mcp(fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":%s}}`,
			tool.Name, encoded))
		calls++
		if zacaLeaked(answer) {
			leaks = append(leaks, fmt.Sprintf("MCP %s: %.300s", tool.Name, answer))
		}
	}
	// The control that the token works and the probe is real: list_docs answers Bob with a result, not an error, and
	// without the private titles.
	control := mcp(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_docs","arguments":{}}}`)
	if !strings.Contains(control, `"result"`) || strings.Contains(control, `"isError":true`) {
		t.Fatalf("MCP list_docs as Bob: %.400s", control)
	}
	if zacaLeaked(control) {
		leaks = append(leaks, fmt.Sprintf("MCP list_docs: %.300s", control))
	}
	t.Logf("%d MCP tools probed", len(listed.Result.Tools))

	// The co-editing socket: Bob's handshake has to be refused; Alice's is the control that the probe is real.
	live := httptest.NewServer(w.handler)
	defer live.Close()
	var detail struct {
		CollabEpoch string `json:"collab_epoch"`
	}
	if _, pageJSON := w.call(w.owner, http.MethodGet, "/pages/"+w.page, ""); json.Unmarshal([]byte(pageJSON), &detail) != nil {
		t.Fatalf("page detail: %s", pageJSON)
	}
	socketURL := "ws" + strings.TrimPrefix(live.URL, "http") + "/api/v1/workspaces/" + w.ws.String() + "/pages/" + w.page +
		"/collab?v=1&epoch=" + url.QueryEscape(detail.CollabEpoch)
	dial := func(token string) (*websocket.Conn, int) {
		conn, response, err := websocket.DefaultDialer.Dial(socketURL, http.Header{"Authorization": {"Bearer " + token}})
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		if err != nil {
			return nil, status
		}
		return conn, status
	}
	if conn, status := dial(w.alice); conn == nil {
		t.Fatalf("Alice's socket was refused: %d", status)
	} else {
		conn.Close()
	}
	if conn, status := dial(w.bob); conn != nil {
		conn.Close()
		leaks = append(leaks, fmt.Sprintf("collab socket: Bob joined the private page (%d)", status))
	}
	if len(leaks) > 0 {
		t.Fatalf("the marker of the private teamspace leaked through:\n  %s", strings.Join(leaks, "\n  "))
	}
	// The probes left Bob a member with a live session, so every call above was a real attempt.
	if status, body := w.call(w.bob, http.MethodGet, "/teamspaces", ""); status != http.StatusOK {
		t.Fatalf("Bob after the probes: %d %s", status, body)
	}
	// And they changed nothing Alice sees.
	if status, body := w.call(w.alice, http.MethodGet, "/pages/"+w.page, ""); status != http.StatusOK || !strings.Contains(body, zacaMark) {
		t.Fatalf("Alice after the probes: %d %s", status, body)
	}
}
