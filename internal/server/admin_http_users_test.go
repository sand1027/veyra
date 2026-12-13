package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

func TestAdminAPI_UserLifecycle(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	createResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/users", token, `{"username":"alice","password":"pass1234","role":"ReadWrite"}`)
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		t.Fatalf("create: status = %d, want 201", createResp.StatusCode)
	}

	listResp, body := a.get(t, "/admin/v1/databases/app/users", token)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("list: status = %d, want 200, body=%s", listResp.StatusCode, body)
	}
	var out admin.UserListResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	byName := map[string]string{}
	for _, u := range out.Users {
		byName[u.Username] = u.Role
	}
	if byName["admin"] != auth.RoleDBAdmin || byName["alice"] != "ReadWrite" {
		t.Fatalf("Users = %+v, want admin=DBAdmin alice=ReadWrite", out.Users)
	}

	rotateResp := a.do(t, http.MethodPatch, "/admin/v1/databases/app/users/alice", token, `{"password":"new-pass"}`)
	rotateResp.Body.Close()
	if rotateResp.StatusCode != http.StatusNoContent {
		t.Fatalf("rotate: status = %d, want 204", rotateResp.StatusCode)
	}

	deleteResp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/users/alice", token, "")
	deleteResp.Body.Close()
	if deleteResp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: status = %d, want 204", deleteResp.StatusCode)
	}

	listResp2, body2 := a.get(t, "/admin/v1/databases/app/users", token)
	if listResp2.StatusCode != http.StatusOK {
		t.Fatalf("list after delete: status = %d, want 200", listResp2.StatusCode)
	}
	var out2 admin.UserListResponse
	if err := json.Unmarshal(body2, &out2); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	for _, u := range out2.Users {
		if u.Username == "alice" {
			t.Errorf("alice still listed after delete: %+v", out2.Users)
		}
	}
}

func TestAdminAPI_CreateUser_DuplicateReturnsConflict(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.do(t, http.MethodPost, "/admin/v1/databases/app/users", token, `{"username":"alice","password":"pass1234","role":"ReadOnly"}`).Body.Close()

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/users", token, `{"username":"alice","password":"other","role":"ReadOnly"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("status = %d, want 409 for a duplicate username", resp.StatusCode)
	}
}

func TestAdminAPI_CreateUser_RejectsUnknownRole(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/users", token, `{"username":"alice","password":"pass1234","role":"SuperAdmin"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for an unrecognized role", resp.StatusCode)
	}
}

func TestAdminAPI_DeleteUser_UnknownUserReturnsNotFound(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/users/nobody", token, "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404 for an unknown user", resp.StatusCode)
	}
}

func TestAdminAPI_Users_RejectsNonAdminRole(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "writer", auth.RoleReadWrite)

	resp, _ := a.get(t, "/admin/v1/databases/app/users", token)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for a ReadWrite token", resp.StatusCode)
	}
}
