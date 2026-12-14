package config

import (
	"testing"
	"time"
)

func clearVeyraEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"ENVIRONMENT", "HTTP_ADDR", "DATA_DIR", "LOG_LEVEL",
		"LOG_FORMAT", "SHUTDOWN_TIMEOUT", "METRICS_ENABLED",
		"TLS_CERT_FILE", "TLS_KEY_FILE", "IDLE_TIMEOUT",
		"REPLICA_OF_ADDR", "REPLICA_OF_DATABASE", "REPLICA_OF_USERNAME", "REPLICA_OF_PASSWORD",
	}
	for _, k := range keys {
		t.Setenv(EnvPrefix+k, "")
		// t.Setenv with "" still counts as "set" for os.LookupEnv, but
		// our lookupEnv treats empty as unset, which is what we want for
		// test isolation without needing os.Unsetenv + restoration.
	}
}

func TestLoad_Defaults(t *testing.T) {
	clearVeyraEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned error with no env vars set: %v", err)
	}
	want := Default()
	if cfg != want {
		t.Fatalf("Load() = %+v, want default %+v", cfg, want)
	}
}

func TestLoad_OverridesFromEnv(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"HTTP_ADDR", ":9999")
	t.Setenv(EnvPrefix+"DATA_DIR", "/tmp/veyra-data")
	t.Setenv(EnvPrefix+"LOG_LEVEL", "debug")
	t.Setenv(EnvPrefix+"LOG_FORMAT", "json")
	t.Setenv(EnvPrefix+"SHUTDOWN_TIMEOUT", "30s")
	t.Setenv(EnvPrefix+"METRICS_ENABLED", "false")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned error: %v", err)
	}
	if cfg.HTTPAddr != ":9999" {
		t.Errorf("HTTPAddr = %q, want :9999", cfg.HTTPAddr)
	}
	if cfg.DataDir != "/tmp/veyra-data" {
		t.Errorf("DataDir = %q, want /tmp/veyra-data", cfg.DataDir)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q, want debug", cfg.LogLevel)
	}
	if cfg.LogFormat != "json" {
		t.Errorf("LogFormat = %q, want json", cfg.LogFormat)
	}
	if cfg.ShutdownTimeout != 30*time.Second {
		t.Errorf("ShutdownTimeout = %s, want 30s", cfg.ShutdownTimeout)
	}
	if cfg.MetricsEnabled {
		t.Errorf("MetricsEnabled = true, want false")
	}
}

func TestLoad_ProductionDefaultsToJSONLogging(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"ENVIRONMENT", "production")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() returned error: %v", err)
	}
	if cfg.LogFormat != "json" {
		t.Errorf("LogFormat = %q, want json for production environment", cfg.LogFormat)
	}
}

func TestLoad_InvalidDurationRejected(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"SHUTDOWN_TIMEOUT", "not-a-duration")

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with an invalid SHUTDOWN_TIMEOUT, want error")
	}
}

func TestLoad_InvalidBoolRejected(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"METRICS_ENABLED", "not-a-bool")

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with an invalid METRICS_ENABLED, want error")
	}
}

func TestValidate_RejectsEmptyHTTPAddr(t *testing.T) {
	cfg := Default()
	cfg.HTTPAddr = "  "
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() succeeded with blank HTTPAddr, want error")
	}
}

func TestValidate_RejectsUnknownLogLevel(t *testing.T) {
	cfg := Default()
	cfg.LogLevel = "verbose"
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() succeeded with unknown LogLevel, want error")
	}
}

func TestValidate_RejectsNonPositiveShutdownTimeout(t *testing.T) {
	cfg := Default()
	cfg.ShutdownTimeout = 0
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() succeeded with zero ShutdownTimeout, want error")
	}
}

func TestTLSEnabled_FalseByDefault(t *testing.T) {
	if Default().TLSEnabled() {
		t.Error("Default().TLSEnabled() = true, want false")
	}
}

func TestTLSEnabled_TrueWhenBothSet(t *testing.T) {
	cfg := Default()
	cfg.TLSCertFile = "/tmp/cert.pem"
	cfg.TLSKeyFile = "/tmp/key.pem"
	if !cfg.TLSEnabled() {
		t.Error("TLSEnabled() = false, want true when both cert and key are set")
	}
}

func TestLoad_TLSFromEnv(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"TLS_CERT_FILE", "/tmp/cert.pem")
	t.Setenv(EnvPrefix+"TLS_KEY_FILE", "/tmp/key.pem")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.TLSCertFile != "/tmp/cert.pem" || cfg.TLSKeyFile != "/tmp/key.pem" || !cfg.TLSEnabled() {
		t.Errorf("cfg = %+v, want both TLS paths set and TLSEnabled() true", cfg)
	}
}

func TestIdleTimeout_DisabledByDefault(t *testing.T) {
	if Default().IdleTimeout != 0 {
		t.Errorf("Default().IdleTimeout = %s, want 0 (disabled)", Default().IdleTimeout)
	}
}

func TestLoad_IdleTimeoutFromEnv(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"IDLE_TIMEOUT", "5m")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if cfg.IdleTimeout != 5*time.Minute {
		t.Errorf("IdleTimeout = %s, want 5m", cfg.IdleTimeout)
	}
}

func TestLoad_InvalidIdleTimeoutRejected(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"IDLE_TIMEOUT", "not-a-duration")

	if _, err := Load(); err == nil {
		t.Fatal("Load() succeeded with an invalid IDLE_TIMEOUT, want error")
	}
}

func TestValidate_RejectsNegativeIdleTimeout(t *testing.T) {
	cfg := Default()
	cfg.IdleTimeout = -time.Second
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() succeeded with a negative IdleTimeout, want error")
	}
}

func TestIsReplica_FalseByDefault(t *testing.T) {
	if Default().IsReplica() {
		t.Error("Default().IsReplica() = true, want false")
	}
}

func TestLoad_ReplicaOfFromEnv(t *testing.T) {
	clearVeyraEnv(t)
	t.Setenv(EnvPrefix+"REPLICA_OF_ADDR", "primary.example.com:7000")
	t.Setenv(EnvPrefix+"REPLICA_OF_DATABASE", "app")
	t.Setenv(EnvPrefix+"REPLICA_OF_USERNAME", "replicator")
	t.Setenv(EnvPrefix+"REPLICA_OF_PASSWORD", "pass1234")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}
	if !cfg.IsReplica() || cfg.ReplicaOfAddr != "primary.example.com:7000" || cfg.ReplicaOfDatabase != "app" ||
		cfg.ReplicaOfUsername != "replicator" || cfg.ReplicaOfPassword != "pass1234" {
		t.Errorf("cfg = %+v, want every ReplicaOf* field set from env", cfg)
	}
}

func TestValidate_RejectsPartialReplicaOfConfig(t *testing.T) {
	cfg := Default()
	cfg.ReplicaOfAddr = "primary.example.com:7000"
	// Database/Username/Password deliberately left unset.
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() succeeded with only ReplicaOfAddr set, want error")
	}

	cfg2 := Default()
	cfg2.ReplicaOfDatabase = "app"
	if err := cfg2.Validate(); err == nil {
		t.Fatal("Validate() succeeded with only ReplicaOfDatabase set, want error")
	}
}

func TestValidate_RejectsOnlyOneTLSFieldSet(t *testing.T) {
	cfg := Default()
	cfg.TLSCertFile = "/tmp/cert.pem"
	// TLSKeyFile deliberately left empty.
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate() succeeded with only TLSCertFile set, want error")
	}

	cfg2 := Default()
	cfg2.TLSKeyFile = "/tmp/key.pem"
	if err := cfg2.Validate(); err == nil {
		t.Fatal("Validate() succeeded with only TLSKeyFile set, want error")
	}
}
