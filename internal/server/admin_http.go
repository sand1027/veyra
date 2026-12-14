// Milestone 13's administrative API: database/collection management,
// storage/index/connection statistics, CDC/replication status, and
// config inspection for the locally running instance — explicitly not
// remote/cloud provisioning (docs/IMPLEMENTATION_CHECKLIST.md
// Milestone 13; docs/API_AND_SDK_SPEC.md §8 keeps this kind of
// surface out of sdk/go on purpose, a veyra-cli/dashboard concern).
//
// Every route requires a valid session (the same
// *auth.SessionManager/session-token mechanism the gRPC data plane
// uses — see resolveSessionFor) whose role is auth.RoleDBAdmin, per
// docs/DEPLOYMENT_AND_SECURITY.md §7's RBAC model: this is the first
// place in the codebase that actually *enforces* a role rather than
// merely recording and returning one (Milestone 9's Authenticate did
// the latter only).
package server

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"time"

	"veyra/internal/auth"
	"veyra/internal/config"
	"veyra/internal/engine/cdc"
	"veyra/internal/engine/indexing"
	"veyra/internal/observability/metrics"
	"veyra/internal/protocol/admin"
)

// adminDeps bundles what the administrative API's handlers need,
// beyond the logger/metrics NewHTTPHandler already took for the
// Milestone 1 health/metrics routes — its own type so adding an
// admin-surface dependency later doesn't keep growing
// NewHTTPHandler's own parameter list.
type adminDeps struct {
	cfg      config.Config
	dbs      *DatabaseSet
	sessions *auth.SessionManager
	conns    *connectionTracker
	repl     *GRPCReplicationServer
}

func registerAdminRoutes(mux *http.ServeMux, reg *metrics.Registry, deps adminDeps) {
	route := func(pattern string, scoped bool, handler http.HandlerFunc) {
		var guarded http.HandlerFunc
		if scoped {
			guarded = requireAdminForPathDatabase(deps, handler)
		} else {
			guarded = requireAdmin(deps.sessions, handler)
		}
		mux.Handle(pattern, instrument(reg, pattern, guarded))
	}

	// Login is deliberately unauthenticated (it's how a caller obtains
	// a session in the first place); Logout only needs a valid
	// session, not specifically DBAdmin, since any authenticated
	// caller may give up its own token.
	mux.Handle("POST /admin/v1/login", instrument(reg, "/admin/v1/login", handleAdminLogin(deps)))
	mux.Handle("POST /admin/v1/logout", instrument(reg, "/admin/v1/logout", handleAdminLogout(deps)))

	route("GET /admin/v1/config", false, handleAdminConfig(deps))
	route("GET /admin/v1/connections", false, handleAdminConnections(deps))
	route("GET /admin/v1/databases", false, handleAdminListDatabases(deps))

	route("GET /admin/v1/databases/{db}/collections", true, handleAdminListCollections(deps))
	route("POST /admin/v1/databases/{db}/collections", true, handleAdminCreateCollection(deps))
	route("DELETE /admin/v1/databases/{db}/collections/{name}", true, handleAdminDropCollection(deps))
	route("GET /admin/v1/databases/{db}/stats", true, handleAdminStats(deps))
	route("GET /admin/v1/databases/{db}/indexes", true, handleAdminIndexes(deps))
	route("GET /admin/v1/databases/{db}/cdc", true, handleAdminCDCStatus(deps))
	route("GET /admin/v1/databases/{db}/watch", true, handleAdminWatch(deps))
	route("GET /admin/v1/databases/{db}/replication", true, handleAdminReplicationStatus(deps))

	route("POST /admin/v1/databases/{db}/collections/{name}/find", true, handleAdminFindDocuments(deps))
	route("POST /admin/v1/databases/{db}/collections/{name}/aggregate", true, handleAdminAggregate(deps))
	route("POST /admin/v1/databases/{db}/collections/{name}/explain", true, handleAdminExplain(deps))
	route("POST /admin/v1/databases/{db}/collections/{name}/documents", true, handleAdminInsertDocument(deps))
	route("POST /admin/v1/databases/{db}/collections/{name}/documents/bulk", true, handleAdminBulkInsertDocuments(deps))
	route("PATCH /admin/v1/databases/{db}/collections/{name}/documents", true, handleAdminBulkUpdateDocuments(deps))
	route("DELETE /admin/v1/databases/{db}/collections/{name}/documents", true, handleAdminBulkDeleteDocuments(deps))
	route("PATCH /admin/v1/databases/{db}/collections/{name}/documents/{id}", true, handleAdminUpdateDocument(deps))
	route("PUT /admin/v1/databases/{db}/collections/{name}/documents/{id}", true, handleAdminReplaceDocument(deps))
	route("DELETE /admin/v1/databases/{db}/collections/{name}/documents/{id}", true, handleAdminDeleteDocument(deps))

	// Index listing stays database-wide (GET /admin/v1/databases/{db}/indexes
	// above, each entry carrying its own Collection field) since the
	// dashboard's Indexes page is a top-level nav item showing every
	// index across the database, not nested under one collection
	// (docs/FRONTEND_DESIGN.md §2); create/drop are collection-scoped
	// because an index name is only unique within its own collection.
	route("POST /admin/v1/databases/{db}/collections/{name}/indexes", true, handleAdminCreateIndex(deps))
	route("DELETE /admin/v1/databases/{db}/collections/{name}/indexes/{index}", true, handleAdminDropIndex(deps))
	route("GET /admin/v1/databases/{db}/users", true, handleAdminListUsers(deps))
	route("POST /admin/v1/databases/{db}/users", true, handleAdminCreateUser(deps))
	route("DELETE /admin/v1/databases/{db}/users/{username}", true, handleAdminDeleteUser(deps))
	route("PATCH /admin/v1/databases/{db}/users/{username}", true, handleAdminRotateUserPassword(deps))
	route("GET /admin/v1/databases/{db}/apikeys", true, handleAdminListAPIKeys(deps))
	route("POST /admin/v1/databases/{db}/apikeys", true, handleAdminCreateAPIKey(deps))
	route("DELETE /admin/v1/databases/{db}/apikeys/{id}", true, handleAdminRevokeAPIKey(deps))
	route("GET /admin/v1/databases/{db}/security/allowlist", true, handleAdminGetAllowlist(deps))
	route("PUT /admin/v1/databases/{db}/security/allowlist", true, handleAdminSetAllowlist(deps))
}

// authenticateSession extracts and validates a "Bearer <token>"
// session token from r, with no role check — authentication
// (identity) is deliberately separate from authorization (role),
// following ordinary REST convention: a missing/invalid/expired token
// is 401 Unauthorized, while a valid token with an insufficient role
// is 403 Forbidden, and the two must stay distinguishable rather than
// both collapsing to a single "false."
func authenticateSession(sessions *auth.SessionManager, r *http.Request) (auth.Session, bool) {
	authz := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(authz, "Bearer ")
	if !ok || token == "" {
		return auth.Session{}, false
	}
	sess, err := sessions.Validate(token)
	if err != nil {
		return auth.Session{}, false
	}
	return sess, true
}

// requireAdmin guards a server-wide (not database-scoped) admin route:
// 401 for no/invalid session, 403 for a valid session whose role isn't
// auth.RoleDBAdmin.
func requireAdmin(sessions *auth.SessionManager, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess, ok := authenticateSession(sessions, r)
		if !ok {
			writeAdminError(w, http.StatusUnauthorized, "unauthorized", "a valid session token is required (Authorization: Bearer <token>)")
			return
		}
		if sess.Role != auth.RoleDBAdmin {
			writeAdminError(w, http.StatusForbidden, "forbidden", "the DBAdmin role is required for administrative operations")
			return
		}
		next(w, r)
	}
}

// authenticateForDatabase resolves r's "Bearer <token>" against
// database (already-opened, scoped to the path's {db}), accepting
// either a session token (authenticateSession) or an API key
// (auth.VerifyAPIKey, checked against database's own credential
// store — API keys are a per-database credential, same as users).
// Session lookup is tried first since it never needs a storage read;
// only a token that doesn't match any active session is then tried as
// an API key.
//
// This is why API-key auth only works on *path-scoped* admin routes
// (this function, used by requireAdminForPathDatabase): the unscoped
// routes guarded by plain requireAdmin (config/connections/databases)
// have no single path database to check a key against, so they accept
// only a session token.
func authenticateForDatabase(deps adminDeps, r *http.Request, dbName string, database *Database) (auth.Session, bool) {
	if sess, ok := authenticateSession(deps.sessions, r); ok {
		return sess, true
	}
	authz := r.Header.Get("Authorization")
	token, ok := strings.CutPrefix(authz, "Bearer ")
	if !ok || token == "" {
		return auth.Session{}, false
	}
	role, err := auth.VerifyAPIKey(r.Context(), database.Store, token)
	if err != nil {
		return auth.Session{}, false
	}
	return auth.Session{Username: "api-key", Role: role, Database: dbName}, true
}

// remoteIP extracts the bare IP address from r.RemoteAddr (which is
// normally "ip:port"), falling back to the raw value if it doesn't
// parse as host:port — used by the IP allowlist check, which needs an
// address comparable against a CIDR, not a socket address.
func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// requireAdminForPathDatabase guards a /admin/v1/databases/{db}/...
// route: the caller's address must be on the database's IP allowlist
// (auth.IsAllowed — a no-op check when no allowlist has been
// configured), then it must present either a session or an API key
// (authenticateForDatabase) with the DBAdmin role, scoped to the exact
// database named in the path — the same scoping rule resolveSessionFor
// enforces for the data plane, applied here too so a DBAdmin
// credential for one database can't administer another.
func requireAdminForPathDatabase(deps adminDeps, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbName := r.PathValue("db")
		database, err := deps.dbs.Get(r.Context(), dbName)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}

		entries, err := auth.GetAllowlist(r.Context(), database.Store)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		if !auth.IsAllowed(entries, remoteIP(r)) {
			writeAdminError(w, http.StatusForbidden, "forbidden", "this client's address is not on the database's IP allowlist")
			return
		}

		sess, ok := authenticateForDatabase(deps, r, dbName, database)
		if !ok {
			writeAdminError(w, http.StatusUnauthorized, "unauthorized", "a valid session token or API key is required (Authorization: Bearer <token>)")
			return
		}
		if sess.Role != auth.RoleDBAdmin {
			writeAdminError(w, http.StatusForbidden, "forbidden", "the DBAdmin role is required for administrative operations")
			return
		}
		if sess.Database != dbName {
			writeAdminError(w, http.StatusForbidden, "forbidden", "credential is not authenticated against this database")
			return
		}
		next(w, r)
	}
}

func writeAdminError(w http.ResponseWriter, status int, code, message string) {
	var resp admin.ErrorResponse
	resp.Error.Code = code
	resp.Error.Message = message
	writeJSON(w, status, resp)
}

// writeAdminErrorFromEngine maps an engine error to an HTTP status the
// same way translateError maps engine errors to gRPC status codes —
// literally the same classifier (errorClassOf, matching via errors.Is
// against the engine's actual sentinel errors, not err.Error()'s
// text), so the two surfaces can never disagree about what counts as
// "not found" vs "already exists" vs "invalid."
func writeAdminErrorFromEngine(w http.ResponseWriter, err error) {
	switch errorClassOf(err) {
	case errClassNotFound:
		writeAdminError(w, http.StatusNotFound, "not_found", err.Error())
	case errClassAlreadyExists:
		writeAdminError(w, http.StatusConflict, "already_exists", err.Error())
	case errClassInvalidArgument:
		writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeAdminError(w, http.StatusInternalServerError, "internal", err.Error())
	}
}

// handleAdminLogin is the HTTP-facing twin of GRPCServer.Authenticate:
// same auth.VerifyPassword check, same *auth.SessionManager (shared
// via adminDeps.sessions), so a token issued here works for every
// other /admin/v1/* route and vice versa. Deliberately returns the
// same error regardless of whether the username doesn't exist or the
// password is wrong, same anti-enumeration reasoning as the gRPC
// Authenticate handler.
func handleAdminLogin(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req admin.LoginRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if req.Database == "" || req.Username == "" {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", "database and username are required")
			return
		}
		db, err := deps.dbs.Get(r.Context(), req.Database)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		entries, err := auth.GetAllowlist(r.Context(), db.Store)
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		if !auth.IsAllowed(entries, remoteIP(r)) {
			writeAdminError(w, http.StatusForbidden, "forbidden", "this client's address is not on the database's IP allowlist")
			return
		}
		role, err := auth.VerifyPassword(r.Context(), db.Store, req.Username, req.Password)
		if err != nil {
			writeAdminError(w, http.StatusUnauthorized, "unauthorized", "invalid username or password")
			return
		}
		token, err := deps.sessions.Issue(req.Username, role, req.Database)
		if err != nil {
			writeAdminError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, admin.LoginResponse{SessionToken: token, Role: role, Database: req.Database})
	}
}

// handleAdminLogout revokes the caller's own session token, if any.
// Idempotent: revoking an already-invalid/missing token is a no-op,
// not an error — logging out twice (or logging out after the token
// already expired) should never fail.
func handleAdminLogout(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authz := r.Header.Get("Authorization")
		if token, ok := strings.CutPrefix(authz, "Bearer "); ok && token != "" {
			deps.sessions.Revoke(token)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleAdminConfig(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg := deps.cfg
		writeJSON(w, http.StatusOK, admin.ConfigResponse{
			Environment:     cfg.Environment,
			HTTPAddr:        cfg.HTTPAddr,
			GRPCAddr:        cfg.GRPCAddr,
			DataDir:         cfg.DataDir,
			MaxConnections:  cfg.MaxConnections,
			LogLevel:        cfg.LogLevel,
			LogFormat:       cfg.LogFormat,
			ShutdownTimeout: cfg.ShutdownTimeout.String(),
			MetricsEnabled:  cfg.MetricsEnabled,
			TLSEnabled:      cfg.TLSEnabled(),
			IdleTimeout:     idleTimeoutString(cfg.IdleTimeout),
		})
	}
}

// idleTimeoutString renders d for ConfigResponse.IdleTimeout: "" (not
// "0s") when disabled, since "disabled" and "a zero-length timeout"
// are different concepts the dashboard should render differently.
func idleTimeoutString(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return d.String()
}

func handleAdminConnections(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, admin.ConnectionsResponse{Active: deps.conns.Active()})
	}
}

func handleAdminListDatabases(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		names, err := deps.dbs.ListNames()
		if err != nil {
			writeAdminError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, admin.DatabaseListResponse{Databases: names})
	}
}

func handleAdminListCollections(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		names, err := db.Collections.ListCollections(r.Context())
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		writeJSON(w, http.StatusOK, admin.CollectionListResponse{Collections: names})
	}
}

func handleAdminCreateCollection(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req admin.CreateCollectionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := db.Collections.CreateCollection(r.Context(), req.Name); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}
}

func handleAdminDropCollection(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		if err := db.Collections.DropCollection(r.Context(), r.PathValue("name")); err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleAdminStats(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		names, err := db.Collections.ListCollections(r.Context())
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		stats := db.Store.Stats()
		writeJSON(w, http.StatusOK, admin.StorageStatsResponse{
			MemtableBytes:    stats.MemtableBytes,
			MemtableEntries:  stats.MemtableEntries,
			ImmutablePending: stats.ImmutablePending,
			TableCount:       stats.TableCount,
			NextWALLSN:       stats.NextWALLSN,
			CollectionCount:  len(names),
		})
	}
}

func handleAdminIndexes(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		names, err := db.Collections.ListCollections(r.Context())
		if err != nil {
			writeAdminErrorFromEngine(w, err)
			return
		}
		var out []admin.IndexInfo
		for _, name := range names {
			defs, err := indexing.ListIndexes(r.Context(), db.Store, name)
			if err != nil {
				writeAdminErrorFromEngine(w, err)
				return
			}
			for _, d := range defs {
				out = append(out, admin.IndexInfo{
					Name: d.Name, Collection: d.Collection, Fields: d.Fields,
					Unique: d.Unique, Status: string(d.Status), EntryCount: d.EntryCount, UseCount: d.UseCount,
				})
			}
		}
		writeJSON(w, http.StatusOK, admin.IndexListResponse{Indexes: out})
	}
}

func handleAdminCDCStatus(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		db, err := deps.dbs.Get(r.Context(), r.PathValue("db"))
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		wm, err := cdc.Watermark(r.Context(), db.Store)
		if err != nil {
			writeAdminError(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, admin.CDCStatusResponse{
			LatestSeq:          db.Store.CurrentSeq(),
			RetentionWatermark: wm,
			LiveSubscribers:    db.Collections.CDC().SubscriberCount(),
		})
	}
}

func handleAdminReplicationStatus(deps adminDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		dbName := r.PathValue("db")
		if _, err := deps.dbs.Get(r.Context(), dbName); err != nil {
			writeAdminError(w, http.StatusBadRequest, "invalid_database", err.Error())
			return
		}
		var replicas []admin.ReplicaInfo
		if deps.repl != nil {
			for _, s := range deps.repl.ActiveSessions(dbName) {
				replicas = append(replicas, admin.ReplicaInfo{
					RemoteAddr: s.RemoteAddr, ConnectedAt: s.ConnectedAt,
					PrimaryLSN: s.PrimaryLSN, ReplicaLSN: s.ReplicaLSN, LagLSN: s.LagLSN,
				})
			}
		}
		writeJSON(w, http.StatusOK, admin.ReplicationStatusResponse{Replicas: replicas})
	}
}
