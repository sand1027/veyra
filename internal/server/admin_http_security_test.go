package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

func TestAdminAPI_Allowlist_DefaultsToEmptyAndAllowsEveryone(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp, body := a.get(t, "/admin/v1/databases/app/security/allowlist", token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.GetAllowlistResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.Entries) != 0 {
		t.Errorf("Entries = %+v, want empty (no allowlist configured yet)", out.Entries)
	}
}

func TestAdminAPI_Allowlist_SaveIncludingOwnAddressSucceeds(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	// Tests connect over 127.0.0.1, so a /8 loopback range covers them.
	resp := a.do(t, http.MethodPut, "/admin/v1/databases/app/security/allowlist", token, `{"entries":[{"cidr":"127.0.0.0/8","label":"loopback"}]}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}

	// The caller is still covered, so it still works afterward.
	getResp, getBody := a.get(t, "/admin/v1/databases/app/security/allowlist", token)
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("status after save = %d, want 200, body=%s", getResp.StatusCode, getBody)
	}
	var out admin.GetAllowlistResponse
	json.Unmarshal(getBody, &out)
	if len(out.Entries) != 1 || out.Entries[0].CIDR != "127.0.0.0/8" {
		t.Errorf("Entries = %+v, want one 127.0.0.0/8 entry", out.Entries)
	}
}

func TestAdminAPI_Allowlist_SaveExcludingOwnAddressIsRejectedWithoutForce(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodPut, "/admin/v1/databases/app/security/allowlist", token, `{"entries":[{"cidr":"203.0.113.0/24","label":"not-me"}]}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (would lock the caller out), body=%s", resp.StatusCode, body)
	}

	// Rejected: the allowlist must still be unset.
	getResp, getBody := a.get(t, "/admin/v1/databases/app/security/allowlist", token)
	if getResp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", getResp.StatusCode, getBody)
	}
	var out admin.GetAllowlistResponse
	json.Unmarshal(getBody, &out)
	if len(out.Entries) != 0 {
		t.Errorf("Entries = %+v, want still empty after the rejected save", out.Entries)
	}
}

func TestAdminAPI_Allowlist_ForceSavesEvenIfItLocksCallerOut(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodPut, "/admin/v1/databases/app/security/allowlist", token, `{"entries":[{"cidr":"203.0.113.0/24","label":"not-me"}],"force":true}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200 with force=true, body=%s", resp.StatusCode, body)
	}

	// The caller (127.0.0.1) really is now locked out, same as any
	// other client outside the saved range would be.
	getResp, getBody := a.get(t, "/admin/v1/databases/app/security/allowlist", token)
	if getResp.StatusCode != http.StatusForbidden {
		t.Errorf("status after self-forced lockout = %d, want 403, body=%s", getResp.StatusCode, getBody)
	}
}

func TestAdminAPI_Allowlist_RejectsInvalidCIDR(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodPut, "/admin/v1/databases/app/security/allowlist", token, `{"entries":[{"cidr":"not-a-cidr","label":"x"}]}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status = %d, want 400 for an invalid CIDR", resp.StatusCode)
	}
}

func TestAdminAPI_Allowlist_BlocksLoginFromAnExcludedAddress(t *testing.T) {
	a := newAdminTestApp(t)
	adminToken := a.token(t, "app", "admin", auth.RoleDBAdmin)
	a.do(t, http.MethodPut, "/admin/v1/databases/app/security/allowlist", adminToken,
		`{"entries":[{"cidr":"203.0.113.0/24","label":"not-me"}],"force":true}`).Body.Close()

	resp := a.do(t, http.MethodPost, "/admin/v1/login", "", `{"database":"app","username":"admin","password":"pass1234"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("login status = %d, want 403 once the caller's address is excluded", resp.StatusCode)
	}
}
