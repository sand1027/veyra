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
}
