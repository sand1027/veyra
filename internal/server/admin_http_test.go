package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"veyra/internal/auth"
	"veyra/internal/protocol"
	"veyra/internal/protocol/admin"
	"veyra/internal/protocol/veyrapb"
)

// adminTestApp starts a real App (both its HTTP admin server and its
// gRPC data-plane server, on real listeners) and returns helpers for
// provisioning a user and obtaining a real session token over the
// real Authenticate RPC — this test drives the administrative API the
// same way an operator or the dashboard actually would, not through
// any in-process shortcut.
type adminTestApp struct {
	app     *App
	baseURL string
	grpc    veyrapb.VeyraDataClient
}

func newAdminTestApp(t *testing.T) *adminTestApp {
	t.Helper()
	app, baseURL := newTestApp(t)

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-runErr:
		case <-time.After(5 * time.Second):
			t.Error("App.Run() did not return after shutdown")
		}
	})

	waitForHealthy(t, baseURL+"/healthz")

	conn, err := grpc.NewClient(app.cfg.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient() error: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	return &adminTestApp{app: app, baseURL: baseURL, grpc: veyrapb.NewVeyraDataClient(conn)}
}

// token provisions username/role against database and returns a real
// session token obtained via the Authenticate RPC.
func (a *adminTestApp) token(t *testing.T, database, username, role string) string {
	t.Helper()
	ctx := context.Background()
	db, err := a.app.dbs.Get(ctx, database)
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := auth.CreateUser(ctx, db.Store, username, "pass1234", role); err != nil {
		t.Fatalf("auth.CreateUser() error: %v", err)
	}
	resp, err := a.grpc.Authenticate(ctx, &veyrapb.AuthenticateRequest{Database: database, Username: username, Password: "pass1234"})
	if err != nil {
		t.Fatalf("Authenticate() error: %v", err)
	}
	return resp.GetSessionToken()
}

func (a *adminTestApp) get(t *testing.T, path, bearer string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, a.baseURL+path, nil)
	if err != nil {
		t.Fatalf("NewRequest() error: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s error: %v", path, err)
	}
	defer resp.Body.Close()
	var buf [4096]byte
	n, _ := resp.Body.Read(buf[:])
	return resp, buf[:n]
}

func (a *adminTestApp) do(t *testing.T, method, path, bearer, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, a.baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("NewRequest() error: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s error: %v", method, path, err)
	}
	return resp
}

func TestAdminAPI_Login_SucceedsAndReturnsUsableToken(t *testing.T) {
	a := newAdminTestApp(t)
	ctx := context.Background()
	db, err := a.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := auth.CreateUser(ctx, db.Store, "admin", "pass1234", auth.RoleDBAdmin); err != nil {
		t.Fatalf("auth.CreateUser() error: %v", err)
	}

	resp := a.do(t, http.MethodPost, "/admin/v1/login", "", `{"database":"app","username":"admin","password":"pass1234"}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var out admin.LoginResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if out.SessionToken == "" {
		t.Fatal("SessionToken is empty")
	}
	if out.Role != auth.RoleDBAdmin || out.Database != "app" {
		t.Errorf("Role=%q Database=%q, want DBAdmin/app", out.Role, out.Database)
	}

	// The token must actually work against a real admin route.
	listResp, _ := a.get(t, "/admin/v1/databases/app/collections", out.SessionToken)
	if listResp.StatusCode != http.StatusOK {
		t.Errorf("using login token on an admin route: status = %d, want 200", listResp.StatusCode)
	}
}

func TestAdminAPI_Login_RejectsWrongPassword(t *testing.T) {
	a := newAdminTestApp(t)
	ctx := context.Background()
	db, err := a.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := auth.CreateUser(ctx, db.Store, "admin", "pass1234", auth.RoleDBAdmin); err != nil {
		t.Fatalf("auth.CreateUser() error: %v", err)
	}

	resp := a.do(t, http.MethodPost, "/admin/v1/login", "", `{"database":"app","username":"admin","password":"wrong"}`)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

func TestAdminAPI_Logout_RevokesTokenAndIsIdempotent(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	// Token works before logout.
	resp, _ := a.get(t, "/admin/v1/databases", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pre-logout: status = %d, want 200", resp.StatusCode)
	}

	logoutResp := a.do(t, http.MethodPost, "/admin/v1/logout", token, "")
	logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusNoContent {
		t.Fatalf("logout: status = %d, want 204", logoutResp.StatusCode)
	}

	resp2, _ := a.get(t, "/admin/v1/databases", token)
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Errorf("post-logout: status = %d, want 401 (token revoked)", resp2.StatusCode)
	}

	// Logging out again (already-revoked token) must not error.
	logoutResp2 := a.do(t, http.MethodPost, "/admin/v1/logout", token, "")
	logoutResp2.Body.Close()
	if logoutResp2.StatusCode != http.StatusNoContent {
		t.Errorf("second logout: status = %d, want 204 (idempotent)", logoutResp2.StatusCode)
	}

	// Logout with no token at all must also not error.
	logoutResp3 := a.do(t, http.MethodPost, "/admin/v1/logout", "", "")
	logoutResp3.Body.Close()
	if logoutResp3.StatusCode != http.StatusNoContent {
		t.Errorf("logout with no token: status = %d, want 204", logoutResp3.StatusCode)
	}
}

func TestAdminAPI_RequiresAuthentication(t *testing.T) {
	a := newAdminTestApp(t)
	resp, _ := a.get(t, "/admin/v1/databases", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 with no token", resp.StatusCode)
	}
}

func TestAdminAPI_RejectsNonAdminRole(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "writer", auth.RoleReadWrite)
	resp, _ := a.get(t, "/admin/v1/databases", token)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for a ReadWrite token", resp.StatusCode)
	}
}

func TestAdminAPI_ListDatabases(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	// Touch a second database so it exists on disk.
	a.token(t, "other", "admin2", auth.RoleDBAdmin)

	resp, body := a.get(t, "/admin/v1/databases", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.DatabaseListResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v (body=%s)", err, body)
	}
	found := map[string]bool{}
	for _, name := range out.Databases {
		found[name] = true
	}
	if !found["app"] || !found["other"] {
		t.Errorf("Databases = %v, want both app and other", out.Databases)
	}
}

func TestAdminAPI_CollectionLifecycle(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	createResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections", token, `{"name":"users"}`)
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201", createResp.StatusCode)
	}

	listResp, body := a.get(t, "/admin/v1/databases/app/collections", token)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list: status = %d, want 200", listResp.StatusCode)
	}
	var out admin.CollectionListResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.Collections) != 1 || out.Collections[0] != "users" {
		t.Errorf("Collections = %v, want [users]", out.Collections)
	}

	dropResp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/collections/users", token, "")
	dropResp.Body.Close()
	if dropResp.StatusCode != http.StatusNoContent {
		t.Fatalf("drop: status = %d, want 204", dropResp.StatusCode)
	}

	listResp2, body2 := a.get(t, "/admin/v1/databases/app/collections", token)
	if listResp2.StatusCode != http.StatusOK {
		t.Fatalf("list after drop: status = %d, want 200", listResp2.StatusCode)
	}
	var out2 admin.CollectionListResponse
	if err := json.Unmarshal(body2, &out2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out2.Collections) != 0 {
		t.Errorf("Collections after drop = %v, want empty", out2.Collections)
	}
}

func TestAdminAPI_CreateCollection_DuplicateReturnsConflict(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections", token, `{"name":"users"}`).Body.Close()
	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections", token, `{"name":"users"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("status = %d, want 409 for a duplicate collection", resp.StatusCode)
	}
}

func TestAdminAPI_RejectsSessionForADifferentDatabase(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp, _ := a.get(t, "/admin/v1/databases/other-db/collections", token)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for a database the session isn't authenticated for", resp.StatusCode)
	}
}

func TestAdminAPI_Stats(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections", token, `{"name":"users"}`).Body.Close()

	resp, body := a.get(t, "/admin/v1/databases/app/stats", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.StorageStatsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if out.CollectionCount != 1 {
		t.Errorf("CollectionCount = %d, want 1", out.CollectionCount)
	}
}

func TestAdminAPI_Indexes(t *testing.T) {
	a := newAdminTestApp(t)
	ctx := context.Background()
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	db, err := a.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if _, err := db.Collections.InsertOne(ctx, "users", map[string]interface{}{"email": "a@example.com"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	resp, body := a.get(t, "/admin/v1/databases/app/indexes", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.IndexListResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.Indexes) != 0 {
		t.Errorf("Indexes = %v, want none yet (no index created)", out.Indexes)
	}
}

func TestAdminAPI_CDCStatus(t *testing.T) {
	a := newAdminTestApp(t)
	ctx := context.Background()
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	db, err := a.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if _, err := db.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	resp, body := a.get(t, "/admin/v1/databases/app/cdc", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.CDCStatusResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if out.LatestSeq == 0 {
		t.Error("LatestSeq = 0, want > 0 after an insert")
	}
}

func TestAdminAPI_ReplicationStatus_EmptyWhenNoReplicasConnected(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp, body := a.get(t, "/admin/v1/databases/app/replication", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.ReplicationStatusResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.Replicas) != 0 {
		t.Errorf("Replicas = %v, want none connected", out.Replicas)
	}
}

func TestAdminAPI_ReplicationStatus_ReportsAConnectedReplica(t *testing.T) {
	a := newAdminTestApp(t)
	ctx := context.Background()
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	db, err := a.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := db.Store.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	replicaStore := openReplicaStorage(t)
	replConn, err := grpc.NewClient(a.app.cfg.GRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient() error: %v", err)
	}
	t.Cleanup(func() { replConn.Close() })
	replClient := veyrapb.NewVeyraReplicationClient(replConn)

	replicaCtx, cancel := context.WithCancel(metadata.AppendToOutgoingContext(ctx, protocol.SessionTokenMetadataKey, token))
	t.Cleanup(cancel)
	go func() { RunReplica(replicaCtx, replClient, "app", replicaStore) }()
	waitForKey(t, replicaStore, "a", "1", 2*time.Second)

	deadline := time.Now().Add(2 * time.Second)
	var out admin.ReplicationStatusResponse
	for time.Now().Before(deadline) {
		resp, body := a.get(t, "/admin/v1/databases/app/replication", token)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if len(out.Replicas) == 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(out.Replicas) != 1 {
		t.Fatalf("Replicas = %v, want exactly one connected replica", out.Replicas)
	}
	if out.Replicas[0].RemoteAddr == "" {
		t.Error("RemoteAddr is empty, want the replica's actual address")
	}
}

func TestAdminAPI_DocumentLifecycle(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	insertResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Alex","age":30}`)
	var inserted admin.InsertDocumentResponse
	if err := json.NewDecoder(insertResp.Body).Decode(&inserted); err != nil {
		t.Fatalf("decoding insert response: %v", err)
	}
	insertResp.Body.Close()
	if insertResp.StatusCode != http.StatusCreated {
		t.Fatalf("insert: status = %d, want 201", insertResp.StatusCode)
	}
	if inserted.InsertedID == "" {
		t.Fatal("InsertedID is empty")
	}

	findResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/find", token, `{"filter":{"_id":"`+inserted.InsertedID+`"}}`)
	// Decode with UseNumber on this side too: age=30 (a whole number
	// with no decimal point in the request body) must round-trip as an
	// integer on the server's own side (verified via document.FromGo's
	// json.Number handling) — plain json.Unmarshal into interface{}
	// always produces float64 for ANY JSON number regardless of
	// whether the server stored it as int64 or float64 internally, so
	// asserting on that distinction requires UseNumber on the test's
	// decode too, or it isn't actually testing anything.
	findDec := json.NewDecoder(findResp.Body)
	findDec.UseNumber()
	var found admin.DocumentListResponse
	if err := findDec.Decode(&found); err != nil {
		t.Fatalf("decoding find response: %v", err)
	}
	findResp.Body.Close()
	if findResp.StatusCode != http.StatusOK {
		t.Fatalf("find: status = %d, want 200", findResp.StatusCode)
	}
	if len(found.Documents) != 1 || found.Documents[0]["name"] != "Alex" {
		t.Fatalf("Documents = %v, want one document named Alex", found.Documents)
	}
	if age, ok := found.Documents[0]["age"].(json.Number); !ok || age.String() != "30" {
		t.Errorf("age = %v (%T), want json.Number(\"30\") with no decimal point", found.Documents[0]["age"], found.Documents[0]["age"])
	}

	updateResp := a.do(t, http.MethodPatch, "/admin/v1/databases/app/collections/users/documents/"+inserted.InsertedID, token, `{"set":{"age":31}}`)
	var updated admin.UpdateResultResponse
	if err := json.NewDecoder(updateResp.Body).Decode(&updated); err != nil {
		t.Fatalf("decoding update response: %v", err)
	}
	updateResp.Body.Close()
	if updateResp.StatusCode != http.StatusOK {
		t.Fatalf("update: status = %d, want 200", updateResp.StatusCode)
	}
	if updated.MatchedCount != 1 || updated.ModifiedCount != 1 {
		t.Errorf("update result = %+v, want matched=1 modified=1", updated)
	}

	replaceResp := a.do(t, http.MethodPut, "/admin/v1/databases/app/collections/users/documents/"+inserted.InsertedID, token, `{"name":"Alexandra"}`)
	var replaced admin.ReplaceResultResponse
	if err := json.NewDecoder(replaceResp.Body).Decode(&replaced); err != nil {
		t.Fatalf("decoding replace response: %v", err)
	}
	replaceResp.Body.Close()
	if replaceResp.StatusCode != http.StatusOK {
		t.Fatalf("replace: status = %d, want 200", replaceResp.StatusCode)
	}
	if replaced.MatchedCount != 1 || replaced.ReplacedCount != 1 {
		t.Errorf("replace result = %+v, want matched=1 replaced=1", replaced)
	}

	deleteResp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/collections/users/documents/"+inserted.InsertedID, token, "")
	deleteResp.Body.Close()
	if deleteResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", deleteResp.StatusCode)
	}

	findResp2 := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/find", token, `{"filter":{"_id":"`+inserted.InsertedID+`"}}`)
	var foundAfterDelete admin.DocumentListResponse
	json.NewDecoder(findResp2.Body).Decode(&foundAfterDelete)
	findResp2.Body.Close()
	if len(foundAfterDelete.Documents) != 0 {
		t.Errorf("Documents after delete = %v, want none", foundAfterDelete.Documents)
	}
}

func TestAdminAPI_UpdateDocument_NotFoundReturns404(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Alex"}`).Body.Close()

	resp := a.do(t, http.MethodPatch, "/admin/v1/databases/app/collections/users/documents/does-not-exist", token, `{"set":{"age":1}}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}

func TestAdminAPI_Find_RespectsSortAndLimit(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	for _, name := range []string{"Charlie", "Alice", "Bob"} {
		a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"`+name+`"}`).Body.Close()
	}

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/find", token, `{"filter":{},"sort":[{"field":"name"}],"limit":2}`)
	var out admin.DocumentListResponse
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if len(out.Documents) != 2 {
		t.Fatalf("Documents = %v, want exactly 2 (limit)", out.Documents)
	}
	if out.Documents[0]["name"] != "Alice" || out.Documents[1]["name"] != "Bob" {
		t.Errorf("order = [%v %v], want [Alice Bob]", out.Documents[0]["name"], out.Documents[1]["name"])
	}
}

func TestAdminAPI_IndexLifecycle(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"email":"a@example.com"}`).Body.Close()

	createResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/indexes", token, `{"name":"by_email","fields":["email"],"unique":true}`)
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create index: status = %d, want 201", createResp.StatusCode)
	}

	listResp, body := a.get(t, "/admin/v1/databases/app/indexes", token)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list indexes: status = %d, want 200, body=%s", listResp.StatusCode, body)
	}
	var out admin.IndexListResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.Indexes) != 1 || out.Indexes[0].Name != "by_email" || !out.Indexes[0].Unique {
		t.Fatalf("Indexes = %+v, want one unique index named by_email", out.Indexes)
	}

	// A duplicate email must now be rejected by the unique index.
	dupResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"email":"a@example.com"}`)
	dupResp.Body.Close()
	if dupResp.StatusCode != http.StatusConflict {
		t.Errorf("duplicate email insert: status = %d, want 409", dupResp.StatusCode)
	}

	dropResp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/collections/users/indexes/by_email", token, "")
	dropResp.Body.Close()
	if dropResp.StatusCode != http.StatusNoContent {
		t.Fatalf("drop index: status = %d, want 204", dropResp.StatusCode)
	}

	listResp2, body2 := a.get(t, "/admin/v1/databases/app/indexes", token)
	listResp2.Body.Close()
	var out2 admin.IndexListResponse
	json.Unmarshal(body2, &out2)
	if len(out2.Indexes) != 0 {
		t.Errorf("Indexes after drop = %v, want none", out2.Indexes)
	}
}

func TestAdminAPI_Aggregate(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	for _, body := range []string{
		`{"country":"US","amount":10}`,
		`{"country":"US","amount":20}`,
		`{"country":"FR","amount":5}`,
	} {
		a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/orders/documents", token, body).Body.Close()
	}

	pipeline := `{"pipeline":[{"$group":{"_id":"$country","total":{"$sum":"$amount"}}},{"$sort":{"_id":1}}]}`
	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/orders/aggregate", token, pipeline)
	var out admin.DocumentListResponse
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if len(out.Documents) != 2 {
		t.Fatalf("Documents = %v, want 2 groups (FR, US)", out.Documents)
	}
	totals := map[string]float64{}
	for _, d := range out.Documents {
		totals[d["_id"].(string)] = d["total"].(float64)
	}
	if totals["US"] != 30 || totals["FR"] != 5 {
		t.Errorf("totals = %v, want US=30 FR=5", totals)
	}
}

func TestAdminAPI_Explain(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"status":"active"}`).Body.Close()
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/indexes", token, `{"name":"by_status","fields":["status"]}`).Body.Close()

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/explain", token, `{"filter":{"status":"active"},"analyze":true}`)
	var out admin.ExplainResponse
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if out.AccessPath != "INDEX_SCAN(by_status)" {
		t.Errorf("AccessPath = %q, want INDEX_SCAN(by_status)", out.AccessPath)
	}
	if out.DocumentsReturned != 1 {
		t.Errorf("DocumentsReturned = %d, want 1", out.DocumentsReturned)
	}
}

func TestAdminAPI_Watch_StreamsBacklogThenLiveEvents(t *testing.T) {
	a := newAdminTestApp(t)
	ctx := context.Background()
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	db, err := a.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if _, err := db.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Backlog"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	req, err := http.NewRequest(http.MethodGet, a.baseURL+"/admin/v1/databases/app/watch?collection=users", nil)
	if err != nil {
		t.Fatalf("NewRequest() error: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /watch error: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}

	events := make(chan admin.ChangeEventDTO, 10)
	scanErrCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var evt admin.ChangeEventDTO
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt); err != nil {
				scanErrCh <- err
				return
			}
			events <- evt
		}
		scanErrCh <- scanner.Err()
	}()

	first := readEventWithTimeout(t, events, 2*time.Second)
	if first.DocumentID == "" || first.Collection != "users" || first.Op != "insert" {
		t.Fatalf("first event = %+v, want the backlog insert", first)
	}
	if first.After["name"] != "Backlog" {
		t.Errorf("first.After = %v, want name=Backlog", first.After)
	}

	if _, err := db.Collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Live"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	second := readEventWithTimeout(t, events, 2*time.Second)
	if second.After["name"] != "Live" {
		t.Errorf("second.After = %v, want name=Live", second.After)
	}
}

func readEventWithTimeout(t *testing.T, ch <-chan admin.ChangeEventDTO, timeout time.Duration) admin.ChangeEventDTO {
	t.Helper()
	select {
	case evt := <-ch:
		return evt
	case <-time.After(timeout):
		t.Fatalf("no event received within %s", timeout)
		return admin.ChangeEventDTO{}
	}
}

func TestAdminAPI_Watch_RequiresAuthentication(t *testing.T) {
	a := newAdminTestApp(t)
	resp, _ := a.get(t, "/admin/v1/databases/app/watch", "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", resp.StatusCode)
	}
}

func TestAdminAPI_Config(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp, body := a.get(t, "/admin/v1/config", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.ConfigResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if out.GRPCAddr != a.app.cfg.GRPCAddr {
		t.Errorf("GRPCAddr = %q, want %q", out.GRPCAddr, a.app.cfg.GRPCAddr)
	}
	if out.TLSEnabled {
		t.Error("TLSEnabled = true, want false (this test app has no TLS cert/key configured)")
	}
	if out.IdleTimeout != "" {
		t.Errorf("IdleTimeout = %q, want empty (disabled, this test app has no idle timeout configured)", out.IdleTimeout)
	}
}

func TestAdminAPI_Connections(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp, body := a.get(t, "/admin/v1/connections", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.ConnectionsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	// Active is a snapshot taken after this very HTTP request's gRPC
	// calls (Authenticate) have already completed, so it legitimately
	// may be 0 — just confirm the field decodes as a sane non-negative
	// number, not a specific count.
	if out.Active < 0 {
		t.Errorf("Active = %d, want >= 0", out.Active)
	}
}
