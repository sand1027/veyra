// Package admin defines the JSON request/response shapes for Veyra's
// administrative/health HTTP API. This is the first (and, for
// Milestone 1, only) wire contract Veyra exposes; it is intentionally
// kept separate from the data-plane gRPC protocol that later milestones
// define under internal/protocol, since the two serve different
// purposes (operational introspection vs database operations) and
// evolve on different schedules.
//
// Every field is versioned via the top-level "version" field on
// HealthResponse/VersionResponse rather than per-field versioning, since
// these are small, additive-by-convention shapes; a breaking change
// bumps the admin API's own version, tracked independently of the
// data-plane protocol version (API_AND_SDK_SPEC.md §9).
package admin

import "time"

// HealthStatus is the liveness/readiness state reported by the server.
type HealthStatus string

const (
	StatusOK          HealthStatus = "ok"
	StatusUnavailable HealthStatus = "unavailable"
)

// HealthResponse is returned by GET /healthz and GET /readyz.
type HealthResponse struct {
	Status HealthStatus `json:"status"`
	// Checks reports the status of individual subsystems once the
	// server has subsystems worth reporting on (storage, replication,
	// ...). Empty in Milestone 1, populated starting Milestone 3.
	Checks map[string]HealthStatus `json:"checks,omitempty"`
}

// VersionResponse is returned by GET /version and describes the running
// build, so clients (including the dashboard) can display and the
// protocol-version-negotiation logic (added in later milestones) can
// reason about compatibility.
type VersionResponse struct {
	// Version is Veyra's own release version (semver, or "dev" for an
	// unreleased build).
	Version string `json:"version"`
	// Commit is the VCS commit hash the binary was built from, or
	// "unknown" if not supplied at build time.
	Commit string `json:"commit"`
	// GoVersion is the Go toolchain version used to build the binary.
	GoVersion string `json:"goVersion"`
	// APIVersion is the administrative HTTP API's own version, bumped on
	// breaking changes to this package's shapes.
	APIVersion string `json:"apiVersion"`
}

// CurrentAPIVersion is the version of the administrative HTTP API
// described by this package.
const CurrentAPIVersion = "v1"

// ErrorResponse is the shape of every non-2xx administrative API
// response, so clients (including the dashboard) have exactly one error
// shape to parse across every endpoint.
type ErrorResponse struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// --- Milestone 13: administrative API (local instance scope only —
// no remote/cloud provisioning; docs/IMPLEMENTATION_CHECKLIST.md
// Milestone 13). Every shape below is deliberately independent of the
// internal engine types it reports on (indexing.IndexDef,
// config.Config, ...), the same "wire shape decoupled from internal
// representation" principle internal/protocol's data-plane conversion
// layer and sdk/go's own types already follow, so an engine-internal
// refactor never forces an administrative API/dashboard breaking
// change.

// DatabaseListResponse is returned by GET /admin/v1/databases.
type DatabaseListResponse struct {
	Databases []string `json:"databases"`
}

// CreateCollectionRequest is the body of
// POST /admin/v1/databases/{db}/collections.
type CreateCollectionRequest struct {
	Name string `json:"name"`
}

// CollectionListResponse is returned by
// GET /admin/v1/databases/{db}/collections.
type CollectionListResponse struct {
	Collections []string `json:"collections"`
}

// StorageStatsResponse is returned by
// GET /admin/v1/databases/{db}/stats.
type StorageStatsResponse struct {
	MemtableBytes    int64  `json:"memtableBytes"`
	MemtableEntries  int    `json:"memtableEntries"`
	ImmutablePending bool   `json:"immutablePending"`
	TableCount       int    `json:"tableCount"`
	NextWALLSN       uint64 `json:"nextWalLsn"`
	CollectionCount  int    `json:"collectionCount"`
}

// --- Document CRUD and index management over HTTP, for the
// dashboard's Document Explorer, Query Explorer, and Indexes pages —
// the browser-facing twin of the gRPC data plane's equivalent RPCs
// (internal/protocol/veyra.proto), added because a browser cannot
// speak gRPC directly and this project has no cloud control-plane
// REST proxy in front of it (docs/FRONTEND_DESIGN.md §6 assumes one;
// this self-hosted-scope implementation extends the admin HTTP API
// instead — see docs/IMPLEMENTATION_CHECKLIST.md's dashboard-wiring
// notes). Document shapes here are plain JSON (map[string]interface{}
// on the Go side), not the wire-protocol's DocumentValue/DocumentObject
// oneof encoding — the HTTP/JSON transport doesn't need that encoding's
// int64-vs-float64 precision trick; see FindRequest's doc comment for
// the one place that distinction still matters.

// SortSpec is one field to sort by, for FindRequest.
type SortSpec struct {
	Field      string `json:"field"`
	Descending bool   `json:"descending"`
}

// ProjectionSpec shapes which fields a Find response includes.
type ProjectionSpec struct {
	Include bool     `json:"include"`
	Fields  []string `json:"fields"`
}

// FindRequest is the body of
// POST /admin/v1/databases/{db}/collections/{name}/find.
//
// Filter/sort/projection values are decoded with json.Decoder.UseNumber
// server-side (not plain float64 decoding) so a whole-number filter
// value like {"age": 30} is preserved as an int64 through
// document.FromGo rather than silently becoming a float64 — the same
// int64-vs-float64 distinction the gRPC wire protocol's DocumentValue
// oneof exists to preserve, achieved here via json.Number instead of a
// typed oneof.
type FindRequest struct {
	Filter        map[string]interface{} `json:"filter"`
	Sort          []SortSpec             `json:"sort,omitempty"`
	Limit         *int                   `json:"limit,omitempty"`
	Skip          *int                   `json:"skip,omitempty"`
	Projection    *ProjectionSpec        `json:"projection,omitempty"`
	ResumeAfterID string                 `json:"resumeAfterId,omitempty"`
}

// DocumentListResponse is returned by Find/Aggregate.
type DocumentListResponse struct {
	Documents []map[string]interface{} `json:"documents"`
}

// InsertDocumentResponse is returned by a successful document insert.
type InsertDocumentResponse struct {
	InsertedID string `json:"insertedId"`
}

// UpdateDocumentRequest is the body of a document update-by-_id call.
type UpdateDocumentRequest struct {
	Set   map[string]interface{} `json:"set"`
	Unset []string               `json:"unset,omitempty"`
}

// UpdateResultResponse is returned by a document update.
type UpdateResultResponse struct {
	MatchedCount  int `json:"matchedCount"`
	ModifiedCount int `json:"modifiedCount"`
}

// ReplaceResultResponse is returned by a document replace.
type ReplaceResultResponse struct {
	MatchedCount  int `json:"matchedCount"`
	ReplacedCount int `json:"replacedCount"`
}

// DeleteResultResponse is returned by a document delete.
type DeleteResultResponse struct {
	DeletedCount int `json:"deletedCount"`
}

// BulkInsertDocumentsRequest is the body of
// POST /admin/v1/databases/{db}/collections/{name}/documents/bulk —
// the HTTP-facing twin of collection.Collections.InsertMany, for the
// dashboard's "Import JSON file" action.
type BulkInsertDocumentsRequest struct {
	Documents []map[string]interface{} `json:"documents"`
	Ordered   bool                     `json:"ordered"`
}

// BulkInsertDocumentsResponse is returned by a bulk insert.
// InsertedIDs is in input order (successful inserts only); Errors
// maps a failed input index (as a string, since JSON object keys are
// always strings) to that document's error message.
type BulkInsertDocumentsResponse struct {
	InsertedIDs []string          `json:"insertedIds"`
	Errors      map[string]string `json:"errors,omitempty"`
}

// BulkUpdateDocumentsRequest is the body of
// PATCH /admin/v1/databases/{db}/collections/{name}/documents — the
// HTTP-facing twin of collection.Collections.UpdateMany, for the
// dashboard's "Bulk update" action (applies to every document
// matching Filter, not just one by _id).
type BulkUpdateDocumentsRequest struct {
	Filter map[string]interface{} `json:"filter"`
	Set    map[string]interface{} `json:"set"`
	Unset  []string               `json:"unset,omitempty"`
}

// BulkDeleteDocumentsRequest is the body of
// DELETE /admin/v1/databases/{db}/collections/{name}/documents — the
// HTTP-facing twin of collection.Collections.DeleteMany, for the
// dashboard's "Bulk delete" action.
type BulkDeleteDocumentsRequest struct {
	Filter map[string]interface{} `json:"filter"`
}

// AggregateRequest is the body of
// POST /admin/v1/databases/{db}/collections/{name}/aggregate. Each
// pipeline entry is a single-key stage document (e.g.
// {"$match": {...}}), the same shape the gRPC data plane's Aggregate
// RPC takes.
type AggregateRequest struct {
	Pipeline []map[string]interface{} `json:"pipeline"`
}

// ExplainRequest is the body of
// POST /admin/v1/databases/{db}/collections/{name}/explain — a
// FindRequest plus Analyze.
type ExplainRequest struct {
	Filter        map[string]interface{} `json:"filter"`
	Sort          []SortSpec             `json:"sort,omitempty"`
	Limit         *int                   `json:"limit,omitempty"`
	Skip          *int                   `json:"skip,omitempty"`
	Projection    *ProjectionSpec        `json:"projection,omitempty"`
	ResumeAfterID string                 `json:"resumeAfterId,omitempty"`
	Analyze       bool                   `json:"analyze"`
}

// ExplainResponse mirrors the gRPC data plane's ExplainResponse.
type ExplainResponse struct {
	AccessPath        string `json:"accessPath"`
	FilterDescription string `json:"filterDescription"`
	DocumentsExamined int    `json:"documentsExamined"`
	DocumentsReturned int    `json:"documentsReturned"`
	DurationMicros    int64  `json:"durationMicros"`
}

// CreateIndexRequest is the body of
// POST /admin/v1/databases/{db}/collections/{name}/indexes.
type CreateIndexRequest struct {
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
	Unique bool     `json:"unique"`
}

// IndexInfo describes one index, for IndexListResponse.
type IndexInfo struct {
	Name       string   `json:"name"`
	Collection string   `json:"collection"`
	Fields     []string `json:"fields"`
	Unique     bool     `json:"unique"`
	Status     string   `json:"status"`
	EntryCount int      `json:"entryCount"`
	UseCount   int      `json:"useCount"`
}

// IndexListResponse is returned by
// GET /admin/v1/databases/{db}/indexes.
type IndexListResponse struct {
	Indexes []IndexInfo `json:"indexes"`
}

// ConnectionsResponse is returned by GET /admin/v1/connections —
// server-wide, not per-database, since gRPC connections aren't
// scoped to one database at the transport level.
type ConnectionsResponse struct {
	Active int64 `json:"active"`
}

// ChangeEventDTO is one event on the Server-Sent Events stream from
// GET /admin/v1/databases/{db}/watch, for the dashboard's Change
// Streams page — the browser-facing JSON encoding of cdc.Event
// (internal/engine/cdc), per docs/CDC_AND_REPLICATION.md §1's event
// shape. Before is omitted for an insert, After for a delete, exactly
// like cdc.Event itself.
type ChangeEventDTO struct {
	Seq                   uint64                 `json:"seq"`
	Collection            string                 `json:"collection"`
	Op                    string                 `json:"op"`
	DocumentID            string                 `json:"documentId"`
	Before                map[string]interface{} `json:"before,omitempty"`
	After                 map[string]interface{} `json:"after,omitempty"`
	CommitTimestampMillis int64                  `json:"commitTimestampMillis"`
}

// CDCStatusResponse is returned by
// GET /admin/v1/databases/{db}/cdc.
type CDCStatusResponse struct {
	LatestSeq          uint64 `json:"latestSeq"`
	RetentionWatermark uint64 `json:"retentionWatermark"`
	LiveSubscribers    int    `json:"liveSubscribers"`
}

// ReplicaInfo describes one currently-connected replica, for
// ReplicationStatusResponse.
type ReplicaInfo struct {
	RemoteAddr  string    `json:"remoteAddr"`
	ConnectedAt time.Time `json:"connectedAt"`
	PrimaryLSN  uint64    `json:"primaryLsn"`
	ReplicaLSN  uint64    `json:"replicaLsn"`
	LagLSN      uint64    `json:"lagLsn"`
}

// ReplicationStatusResponse is returned by
// GET /admin/v1/databases/{db}/replication.
type ReplicationStatusResponse struct {
	Replicas []ReplicaInfo `json:"replicas"`
}

// UserInfo describes one registered data-plane user, for
// UserListResponse — the JSON-facing twin of auth.UserInfo (password
// hash/salt never cross this boundary).
type UserInfo struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

// UserListResponse is returned by
// GET /admin/v1/databases/{db}/users.
type UserListResponse struct {
	Users []UserInfo `json:"users"`
}

// CreateUserRequest is the body of
// POST /admin/v1/databases/{db}/users.
type CreateUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

// RotateUserPasswordRequest is the body of
// PATCH /admin/v1/databases/{db}/users/{username}.
type RotateUserPasswordRequest struct {
	Password string `json:"password"`
}

// APIKeyInfo describes one API key's metadata (never its secret), for
// APIKeyListResponse.
type APIKeyInfo struct {
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// APIKeyListResponse is returned by
// GET /admin/v1/databases/{db}/apikeys.
type APIKeyListResponse struct {
	Keys []APIKeyInfo `json:"keys"`
}

// CreateAPIKeyRequest is the body of
// POST /admin/v1/databases/{db}/apikeys.
type CreateAPIKeyRequest struct {
	Label string `json:"label"`
	Role  string `json:"role"`
}

// CreateAPIKeyResponse is returned by a successful
// POST /admin/v1/databases/{db}/apikeys — Token is revealed exactly
// once, here, and never again; losing it means revoking this key and
// creating a new one.
type CreateAPIKeyResponse struct {
	ID        string    `json:"id"`
	Token     string    `json:"token"`
	Label     string    `json:"label"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
}

// AllowlistEntry is one CIDR range permitted to reach the
// administrative HTTP API for a database.
type AllowlistEntry struct {
	CIDR      string    `json:"cidr"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"createdAt"`
}

// GetAllowlistResponse is returned by
// GET /admin/v1/databases/{db}/security/allowlist.
type GetAllowlistResponse struct {
	Entries []AllowlistEntry `json:"entries"`
}

// SetAllowlistRequest is the body of
// PUT /admin/v1/databases/{db}/security/allowlist — replaces the
// entire allowlist. Force must be true to save a list that would
// exclude the caller's own current address (otherwise the server
// rejects it with a would-lock-you-out error, per
// docs/FRONTEND_DESIGN.md §3.9's "will this lock me out" warning).
type SetAllowlistRequest struct {
	Entries []AllowlistEntry `json:"entries"`
	Force   bool             `json:"force"`
}

// LoginRequest is the body of POST /admin/v1/login — the HTTP-facing
// twin of the gRPC data plane's Authenticate RPC (veyra.proto's
// AuthenticateRequest), added so a browser-based client (the
// dashboard) that cannot speak gRPC at all can still obtain a session
// token usable against every other /admin/v1/* route. Both issue
// tokens from the exact same *auth.SessionManager, so a token from
// either is interchangeable.
type LoginRequest struct {
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is returned by a successful POST /admin/v1/login.
type LoginResponse struct {
	SessionToken string `json:"sessionToken"`
	Role         string `json:"role"`
	Database     string `json:"database"`
}

// ConfigResponse is returned by GET /admin/v1/config — every
// non-secret field of the running config.Config (there are currently
// no secret-shaped fields in config.Config at all; this type exists
// so adding one later is a deliberate, reviewable decision about
// whether to expose it here, not an accidental `encoding/json`
// struct-tag omission).
type ConfigResponse struct {
	Environment     string `json:"environment"`
	HTTPAddr        string `json:"httpAddr"`
	GRPCAddr        string `json:"grpcAddr"`
	DataDir         string `json:"dataDir"`
	MaxConnections  int    `json:"maxConnections"`
	LogLevel        string `json:"logLevel"`
	LogFormat       string `json:"logFormat"`
	ShutdownTimeout string `json:"shutdownTimeout"`
	MetricsEnabled  bool   `json:"metricsEnabled"`
	// TLSEnabled reports whether both the admin HTTP server and the
	// gRPC data-plane server are serving TLS — never the certificate
	// or key file paths themselves (no secret-shaped value here, same
	// principle as this type's own doc comment above).
	TLSEnabled bool `json:"tlsEnabled"`
	// IdleTimeout is the configured gRPC connection idle timeout as a
	// Go duration string, or "" if disabled (the default).
	IdleTimeout string `json:"idleTimeout"`
}
