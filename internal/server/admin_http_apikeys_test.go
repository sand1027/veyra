package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

func TestAdminAPI_APIKeyLifecycle(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	// Created with the DBAdmin role: the admin HTTP API requires
	// DBAdmin for every route (including ones the dashboard uses), the
	// same restriction a session has — see
	// TestAdminAPI_APIKey_NonAdminRoleStillRejected for the other case.
	createResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/apikeys", token, `{"label":"ci-script","role":"DBAdmin"}`)
	body, _ := readAll(createResp)
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201, body=%s", createResp.StatusCode, body)
	}
	var created admin.CreateAPIKeyResponse
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if created.ID == "" || created.Token == "" {
		t.Fatalf("created = %+v, want non-empty ID and Token", created)
	}

	listResp, listBody := a.get(t, "/admin/v1/databases/app/apikeys", token)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list: status = %d, want 200, body=%s", listResp.StatusCode, listBody)
	}
	var out admin.APIKeyListResponse
	if err := json.Unmarshal(listBody, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.Keys) != 1 || out.Keys[0].ID != created.ID || out.Keys[0].Label != "ci-script" || out.Keys[0].Role != "DBAdmin" {
		t.Fatalf("Keys = %+v, want one ci-script/DBAdmin key with ID %q", out.Keys, created.ID)
	}

	// The API key itself can now authenticate against the admin API,
	// in place of a session token.
	keyListResp, keyListBody := a.get(t, "/admin/v1/databases/app/collections", created.Token)
	if keyListResp.StatusCode != http.StatusOK {
		t.Fatalf("using API key on an admin route: status = %d, want 200, body=%s", keyListResp.StatusCode, keyListBody)
	}

	revokeResp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/apikeys/"+created.ID, token, "")
	revokeResp.Body.Close()
	if revokeResp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke: status = %d, want 204", revokeResp.StatusCode)
	}

	// The revoked key no longer works.
	afterRevokeResp, _ := a.get(t, "/admin/v1/databases/app/collections", created.Token)
	if afterRevokeResp.StatusCode != http.StatusUnauthorized {
		t.Errorf("using revoked API key: status = %d, want 401", afterRevokeResp.StatusCode)
	}
}

func TestAdminAPI_CreateAPIKey_RejectsUnknownRole(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/apikeys", token, `{"label":"x","role":"SuperAdmin"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for an unrecognized role", resp.StatusCode)
	}
}

func TestAdminAPI_APIKey_NonAdminRoleStillRejected(t *testing.T) {
	a := newAdminTestApp(t)
	adminToken := a.token(t, "app", "admin", auth.RoleDBAdmin)
	createResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/apikeys", adminToken, `{"label":"readonly-key","role":"ReadOnly"}`)
	body, _ := readAll(createResp)
	createResp.Body.Close()
	var created admin.CreateAPIKeyResponse
	json.Unmarshal(body, &created)

	// A ReadOnly-role API key is still rejected by the admin API's
	// DBAdmin-only requirement, exactly like a ReadOnly session would be.
	resp, _ := a.get(t, "/admin/v1/databases/app/collections", created.Token)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for a ReadOnly-role API key", resp.StatusCode)
	}
}

func TestAdminAPI_APIKey_ScopedToItsOwnDatabase(t *testing.T) {
	a := newAdminTestApp(t)
	appToken := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.token(t, "other-db", "admin2", auth.RoleDBAdmin) // just to create "other-db"

	createResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/apikeys", appToken, `{"label":"x","role":"DBAdmin"}`)
	body, _ := readAll(createResp)
	createResp.Body.Close()
	var created admin.CreateAPIKeyResponse
	json.Unmarshal(body, &created)

	resp, _ := a.get(t, "/admin/v1/databases/other-db/collections", created.Token)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 for an API key used against a different database", resp.StatusCode)
	}
}

func TestAdminAPI_RevokeAPIKey_UnknownIDReturnsNotFound(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/apikeys/nonexistent", token, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for an unknown API key id", resp.StatusCode)
	}
}

func readAll(resp *http.Response) ([]byte, error) {
	buf := make([]byte, 8192)
	n, err := resp.Body.Read(buf)
	if err != nil && n == 0 {
		return nil, err
	}
	return buf[:n], nil
}
