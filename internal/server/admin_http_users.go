// User management over HTTP, for the dashboard's Security page — the
// browser-facing twin of auth.CreateUser/DeleteUser/RotatePassword/
// ListUsers (internal/auth/credentials.go). Per-database, since
// credentials are stored per-database (see that package's doc
// comment), same as every other collection/index-scoped admin route.
package server

import (
	"net/http"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

// knownRoles is the set of role strings Veyra's own authorization
// checks actually understand (auth.RoleDBAdmin/ReadWrite/ReadOnly —
// see that package's roles.go doc comment: anything else is accepted
// by auth.CreateUser but silently grants no permissions). The admin
// HTTP API rejects anything else at creation time instead of letting
// an operator create a locked-out account by typo; auth.CreateUser
// itself stays permissive since it has other, non-dashboard callers
// (tests, possibly a future CLI) that may have their own validation.
var knownRoles = map[string]bool{
	auth.RoleDBAdmin:   true,
	auth.RoleReadWrite: true,
	auth.RoleReadOnly:  true,
}

func handleAdminListUsers(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		users, err := auth.ListUsers(r.Context(), db.Store)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		resp := admin.UserListResponse{Users: make([]admin.UserInfo, len(users))}
		for i, u := range users {
			resp.Users[i] = admin.UserInfo{Username: u.Username, Role: u.Role}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func handleAdminCreateUser(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req admin.CreateUserRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if req.Username == "" || req.Password == "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "username and password are required")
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
		if err := auth.CreateUser(r.Context(), db.Store, req.Username, req.Password, req.Role); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}
}

func handleAdminDeleteUser(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := auth.DeleteUser(r.Context(), db.Store, r.PathValue("username")); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleAdminRotateUserPassword(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req admin.RotateUserPasswordRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if req.Password == "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "password is required")
			return
		}
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := auth.RotatePassword(r.Context(), db.Store, r.PathValue("username"), req.Password); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
