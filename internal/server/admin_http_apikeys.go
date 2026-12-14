// API key management over HTTP, for the dashboard's Security page —
// a long-lived bearer credential alternative to the session-token
// login flow, per internal/auth/apikeys.go's doc comment. Per-database,
// same scoping as users.
package server

import (
	"net/http"
	"time"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

func handleAdminListAPIKeys(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		keys, err := auth.ListAPIKeys(r.Context(), db.Store)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		resp := admin.APIKeyListResponse{Keys: make([]admin.APIKeyInfo, len(keys))}
		for i, k := range keys {
			resp.Keys[i] = admin.APIKeyInfo{ID: k.ID, Label: k.Label, Role: k.Role, CreatedAt: k.CreatedAt}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func handleAdminCreateAPIKey(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req admin.CreateAPIKeyRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if req.Label == "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "label is required")
			return
		}
		if !knownRoles[req.Role] {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "role must be one of DBAdmin, ReadWrite, ReadOnly")
			return
		}
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		id, token, err := auth.CreateAPIKey(r.Context(), db.Store, req.Label, req.Role)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, admin.CreateAPIKeyResponse{
			ID: id, Token: token, Label: req.Label, Role: req.Role, CreatedAt: time.Now(),
		})
	}
}

func handleAdminRevokeAPIKey(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := auth.RevokeAPIKey(r.Context(), db.Store, r.PathValue("id")); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
