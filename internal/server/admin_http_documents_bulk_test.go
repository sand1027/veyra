package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

func TestAdminAPI_BulkInsertDocuments(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents/bulk", token,
		`{"documents":[{"name":"Alice"},{"name":"Bob"}],"ordered":true}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body=%s", resp.StatusCode, body)
	}
	var out admin.BulkInsertDocumentsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.InsertedIDs) != 2 {
		t.Fatalf("InsertedIDs = %v, want 2 ids", out.InsertedIDs)
	}

	listResp, listBody := a.get(t, "/admin/v1/databases/app/stats", token)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("stats: status = %d, body=%s", listResp.StatusCode, listBody)
	}
}

func TestAdminAPI_BulkInsertDocuments_UnorderedReportsPerDocumentErrors(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	// Seed one document with a fixed _id, then try to bulk-insert a
	// duplicate of it alongside a brand new one, unordered: the new
	// one must still succeed even though the duplicate fails.
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"_id":"dup","name":"first"}`).Body.Close()

	resp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents/bulk", token,
		`{"documents":[{"_id":"dup","name":"second"},{"name":"third"}],"ordered":false}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d, want 201, body=%s", resp.StatusCode, body)
	}
	var out admin.BulkInsertDocumentsResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if len(out.InsertedIDs) != 1 {
		t.Errorf("InsertedIDs = %v, want exactly 1 (the non-duplicate)", out.InsertedIDs)
	}
	if len(out.Errors) != 1 || out.Errors["0"] == "" {
		t.Errorf("Errors = %v, want one error at index \"0\"", out.Errors)
	}
}

func TestAdminAPI_BulkUpdateDocuments(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Alice","active":false}`).Body.Close()
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Bob","active":false}`).Body.Close()
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Carol","active":true}`).Body.Close()

	resp := a.do(t, http.MethodPatch, "/admin/v1/databases/app/collections/users/documents", token,
		`{"filter":{"active":false},"set":{"active":true}}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.UpdateResultResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if out.MatchedCount != 2 || out.ModifiedCount != 2 {
		t.Errorf("result = %+v, want matched=2 modified=2", out)
	}

	findResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/find", token, `{"filter":{"active":true}}`)
	findBody, _ := readAll(findResp)
	findResp.Body.Close()
	var findOut admin.DocumentListResponse
	if err := json.Unmarshal(findBody, &findOut); err != nil {
		t.Fatalf("decoding find response: %v", err)
	}
	if len(findOut.Documents) != 3 {
		t.Errorf("active documents after bulk update = %d, want 3 (all of them)", len(findOut.Documents))
	}
}

func TestAdminAPI_BulkDeleteDocuments(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Alice","active":false}`).Body.Close()
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Bob","active":false}`).Body.Close()
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Carol","active":true}`).Body.Close()

	resp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/collections/users/documents", token, `{"filter":{"active":false}}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
	}
	var out admin.DeleteResultResponse
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decoding response: %v", err)
	}
	if out.DeletedCount != 2 {
		t.Errorf("DeletedCount = %d, want 2", out.DeletedCount)
	}

	findResp := a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/find", token, `{"filter":{}}`)
	findBody, _ := readAll(findResp)
	findResp.Body.Close()
	var findOut admin.DocumentListResponse
	if err := json.Unmarshal(findBody, &findOut); err != nil {
		t.Fatalf("decoding find response: %v", err)
	}
	if len(findOut.Documents) != 1 || findOut.Documents[0]["name"] != "Carol" {
		t.Errorf("remaining documents = %+v, want only Carol", findOut.Documents)
	}
}

func TestAdminAPI_BulkDeleteDocuments_EmptyFilterDeletesEverything(t *testing.T) {
	a := newAdminTestApp(t)
	token := a.token(t, "app", "admin", auth.RoleDBAdmin)

	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Alice"}`).Body.Close()
	a.do(t, http.MethodPost, "/admin/v1/databases/app/collections/users/documents", token, `{"name":"Bob"}`).Body.Close()

	resp := a.do(t, http.MethodDelete, "/admin/v1/databases/app/collections/users/documents", token, `{"filter":{}}`)
	body, _ := readAll(resp)
	resp.Body.Close()
	var out admin.DeleteResultResponse
	json.Unmarshal(body, &out)
	if out.DeletedCount != 2 {
		t.Errorf("DeletedCount = %d, want 2 (empty filter matches everything, same as Find/{})", out.DeletedCount)
	}
}
