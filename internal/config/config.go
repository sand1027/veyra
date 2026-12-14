// Package config loads Veyra's runtime configuration from environment
// variables (and, optionally, a config file), applying defaults and
// validation. All configuration is environment-driven: no credential or
// connection value is ever hardcoded in source.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// EnvPrefix is prepended to every environment variable Veyra reads.
const EnvPrefix = "VEYRA_"

// Config is the complete runtime configuration for veyra-server.
//
// Every field has a sensible local-development default so the server can
// start with zero configuration, per Milestone 1's acceptance criteria.
// Fields are added incrementally as later milestones need them (storage
// directory, auth, replication, etc.) rather than speculatively.
type Config struct {
	// Environment is a free-form deployment label ("development",
	// "production", ...), used only to select human-friendly defaults
	// (e.g. log format); it has no effect on feature availability.
	Environment string

	// HTTPAddr is the address the administrative/health HTTP server
	// listens on (host:port). Also serves /metrics.
	HTTPAddr string

	// DataDir is the directory veyra-server stores all persistent data
	// in: each named database gets its own subdirectory, each with its
	// own WAL, SSTables, and manifest (internal/engine/storage, per
	// database, via internal/server.DatabaseSet).
	DataDir string

	// GRPCAddr is the address the data-plane gRPC server
	// (internal/server.GRPCServer) listens on.
	GRPCAddr string

	// MaxConnections bounds concurrent client connections to the gRPC
	// data-plane server (docs/DEPLOYMENT_AND_SECURITY.md §4.2).
	MaxConnections int

	// LogLevel is one of "debug", "info", "warn", "error".
	LogLevel string

	// LogFormat is one of "json" (default, machine-parseable) or "text"
	// (human-friendly, used for local development).
	LogFormat string

	// ShutdownTimeout bounds how long graceful shutdown waits for
	// in-flight work to finish before forcing an exit.
	ShutdownTimeout time.Duration

	// MetricsEnabled toggles whether /metrics is served. Always true by
	// default; exists so a deployment can disable it explicitly.
	MetricsEnabled bool

	// ReplicaOfAddr, when set, makes this veyra-server instance start
	// as a replica of the primary at this gRPC address on startup
	// (internal/server/replica_startup.go, which drives the already-
	// implemented and tested RunReplica/GRPCReplicationServer —
	// nothing about the replication protocol itself is new here, only
	// the operational wiring to actually run it from the command line
	// was previously missing). ReplicaOfDatabase/Username/Password
	// authenticate against the primary's ordinary Authenticate RPC,
	// exactly like any other client — a replica is not a special kind
	// of credential, per docs/DEPLOYMENT_AND_SECURITY.md §6. All four
	// must be set together or not at all (see Validate).
	ReplicaOfAddr     string
	ReplicaOfDatabase string
	ReplicaOfUsername string
	ReplicaOfPassword string

	// IdleTimeout, when positive, closes a gRPC client connection that
	// has had no active RPC for this long (grpc-go's own
	// keepalive.ServerParameters.MaxConnectionIdle — internal/server
	// passes it straight through, no custom idle-tracking logic of its
	// own). Zero (the default) means no idle timeout: an existing
	// self-hosted deployment's long-lived connections keep working
	// exactly as before unless an operator opts in.
	IdleTimeout time.Duration

	// TLSCertFile and TLSKeyFile, together, enable TLS for both the
	// administrative HTTP server and the data-plane gRPC server
	// (internal/server.App.Run) when both are set — PEM-encoded
	// certificate and private key file paths. Neither is set by
	// default: a freshly started veyra-server speaks plaintext,
	// matching Milestone 1's "start with zero configuration" goal. A
	// production deployment sets both to require encrypted traffic,
	// per docs/DEPLOYMENT_AND_SECURITY.md's expectation that network
	// traffic to a production instance is encrypted; see Validate for
	// why exactly one being set is rejected rather than silently
	// ignored.
	TLSCertFile string
	TLSKeyFile  string
}

// IsReplica reports whether this instance is configured to start as a
// replica of another instance.
func (c Config) IsReplica() bool {
	return c.ReplicaOfAddr != ""
}

// TLSEnabled reports whether both TLSCertFile and TLSKeyFile are set —
// the single place that decides "is TLS on," so the HTTP server, the
// gRPC server, and the admin API's reported config can never disagree
// about it.
func (c Config) TLSEnabled() bool {
	return c.TLSCertFile != "" && c.TLSKeyFile != ""
}

// Default returns the configuration used when no environment variables
// are set, suitable for `go run ./cmd/veyra-server` with no setup.
func Default() Config {
	return Config{
		Environment:     "development",
		HTTPAddr:        ":8080",
		DataDir:         "./data",
		LogLevel:        "info",
		LogFormat:       "text",
		ShutdownTimeout: 10 * time.Second,
		MetricsEnabled:  true,
		GRPCAddr:        ":7000",
		MaxConnections:  1000,
	}
}

// Load builds a Config starting from Default() and overriding any field
// whose corresponding VEYRA_* environment variable is set. It returns an
// error if a set variable fails to parse or the resulting configuration
// fails Validate.
func Load() (Config, error) {
	cfg := Default()

	if v, ok := lookupEnv("ENVIRONMENT"); ok {
		cfg.Environment = v
		// In production, default log format to JSON unless the operator
		// overrides it explicitly below.
		if strings.EqualFold(v, "production") {
			cfg.LogFormat = "json"
		}
	}
	if v, ok := lookupEnv("HTTP_ADDR"); ok {
		cfg.HTTPAddr = v
	}
	if v, ok := lookupEnv("DATA_DIR"); ok {
		cfg.DataDir = v
	}
	if v, ok := lookupEnv("LOG_LEVEL"); ok {
		cfg.LogLevel = v
	}
	if v, ok := lookupEnv("LOG_FORMAT"); ok {
		cfg.LogFormat = v
	}
	if v, ok := lookupEnv("SHUTDOWN_TIMEOUT"); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: invalid %sSHUTDOWN_TIMEOUT %q: %w", EnvPrefix, v, err)
		}
		cfg.ShutdownTimeout = d
	}
	if v, ok := lookupEnv("METRICS_ENABLED"); ok {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: invalid %sMETRICS_ENABLED %q: %w", EnvPrefix, v, err)
		}
		cfg.MetricsEnabled = b
	}
	if v, ok := lookupEnv("GRPC_ADDR"); ok {
		cfg.GRPCAddr = v
	}
	if v, ok := lookupEnv("MAX_CONNECTIONS"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: invalid %sMAX_CONNECTIONS %q: %w", EnvPrefix, v, err)
		}
		cfg.MaxConnections = n
	}
	if v, ok := lookupEnv("TLS_CERT_FILE"); ok {
		cfg.TLSCertFile = v
	}
	if v, ok := lookupEnv("TLS_KEY_FILE"); ok {
		cfg.TLSKeyFile = v
	}
	if v, ok := lookupEnv("REPLICA_OF_ADDR"); ok {
		cfg.ReplicaOfAddr = v
	}
	if v, ok := lookupEnv("REPLICA_OF_DATABASE"); ok {
		cfg.ReplicaOfDatabase = v
	}
	if v, ok := lookupEnv("REPLICA_OF_USERNAME"); ok {
		cfg.ReplicaOfUsername = v
	}
	if v, ok := lookupEnv("REPLICA_OF_PASSWORD"); ok {
		cfg.ReplicaOfPassword = v
	}
	if v, ok := lookupEnv("IDLE_TIMEOUT"); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: invalid %sIDLE_TIMEOUT %q: %w", EnvPrefix, v, err)
		}
		cfg.IdleTimeout = d
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks that the configuration is internally consistent and
// usable, independent of where its values came from.
func (c Config) Validate() error {
	if strings.TrimSpace(c.HTTPAddr) == "" {
		return fmt.Errorf("config: HTTP_ADDR must not be empty")
	}
	if strings.TrimSpace(c.DataDir) == "" {
		return fmt.Errorf("config: DATA_DIR must not be empty")
	}
	switch strings.ToLower(c.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("config: LOG_LEVEL must be one of debug|info|warn|error, got %q", c.LogLevel)
	}
	switch strings.ToLower(c.LogFormat) {
	case "json", "text":
	default:
		return fmt.Errorf("config: LOG_FORMAT must be one of json|text, got %q", c.LogFormat)
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("config: SHUTDOWN_TIMEOUT must be positive, got %s", c.ShutdownTimeout)
	}
	if strings.TrimSpace(c.GRPCAddr) == "" {
		return fmt.Errorf("config: GRPC_ADDR must not be empty")
	}
	if c.MaxConnections <= 0 {
		return fmt.Errorf("config: MAX_CONNECTIONS must be positive, got %d", c.MaxConnections)
	}
	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return fmt.Errorf("config: TLS_CERT_FILE and TLS_KEY_FILE must both be set or both be empty, got cert=%q key=%q", c.TLSCertFile, c.TLSKeyFile)
	}
	if c.IdleTimeout < 0 {
		return fmt.Errorf("config: IDLE_TIMEOUT must not be negative, got %s", c.IdleTimeout)
	}
	replicaFieldsSet := map[string]bool{
		"REPLICA_OF_ADDR":     c.ReplicaOfAddr != "",
		"REPLICA_OF_DATABASE": c.ReplicaOfDatabase != "",
		"REPLICA_OF_USERNAME": c.ReplicaOfUsername != "",
		"REPLICA_OF_PASSWORD": c.ReplicaOfPassword != "",
	}
	anyReplicaFieldSet := false
	allReplicaFieldsSet := true
	for _, set := range replicaFieldsSet {
		if set {
			anyReplicaFieldSet = true
		} else {
			allReplicaFieldsSet = false
		}
	}
	if anyReplicaFieldSet && !allReplicaFieldsSet {
		return fmt.Errorf("config: REPLICA_OF_ADDR, REPLICA_OF_DATABASE, REPLICA_OF_USERNAME, and REPLICA_OF_PASSWORD must all be set together or not at all")
	}
	return nil
}

func lookupEnv(key string) (string, bool) {
	v, ok := os.LookupEnv(EnvPrefix + key)
	if !ok || v == "" {
		return "", false
	}
	return v, true
}
