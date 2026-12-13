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
