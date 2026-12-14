// IP allowlist management over HTTP, for the dashboard's Security
// page, per internal/auth/allowlist.go's doc comment. Per-database,
// same scoping as users and API keys; enforcement itself lives in
// requireAdminForPathDatabase (admin_http.go), which runs for every
// database-scoped admin route including these two — so saving a list
// that excludes the caller's own address really does lock that caller
// out of managing it further, same as a real firewall rule would;
// that is exactly why handleAdminSetAllowlist checks for and warns
// about that case before saving, rather than the routes here being
// quietly exempt from their own enforcement.
package server

import (
	"net/http"

	"veyra/internal/auth"
	"veyra/internal/protocol/admin"
)

func handleAdminGetAllowlist(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		entries, err := auth.GetAllowlist(r.Context(), db.Store)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		resp := admin.GetAllowlistResponse{Entries: make([]admin.AllowlistEntry, len(entries))}
		for i, e := range entries {
			resp.Entries[i] = admin.AllowlistEntry{CIDR: e.CIDR, Label: e.Label, CreatedAt: e.CreatedAt}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func handleAdminSetAllowlist(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req admin.SetAllowlistRequest
		if err := decodeJSONBody(r, &req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		for _, e := range req.Entries {
			if e.CIDR == "" {
				writeAdminError(w, http.StatusBadRequest, "invalid_request", "every entry needs a CIDR")
				return
			}
			if err := auth.ValidateCIDR(e.CIDR); err != nil {
				writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
				return
			}
		}

		entries := make([]auth.AllowlistEntry, len(req.Entries))
		for i, e := range req.Entries {
			entries[i] = auth.AllowlistEntry{CIDR: e.CIDR, Label: e.Label, CreatedAt: e.CreatedAt}
		}

		if !req.Force && !auth.IsAllowed(entries, remoteIP(r)) {
			writeAdminError(w, http.StatusBadRequest, "would_lock_out",
				"saving this list would exclude your own current address ("+remoteIP(r)+"); pass force=true to save it anyway")
			return
		}

		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := auth.SetAllowlist(r.Context(), db.Store, entries); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		writeJSON(w, http.StatusOK, admin.GetAllowlistResponse{Entries: req.Entries})
	}
}
