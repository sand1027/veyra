package server

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"veyra/internal/config"
	"veyra/internal/observability/logging"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
)

// freePort asks the OS for an available TCP port so tests don't collide
// on a fixed address when run concurrently.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding free port: %v", err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func newTestApp(t *testing.T) (*App, string) {
	t.Helper()
	port := freePort(t)
	grpcPort := freePort(t)
	cfg := config.Default()
	cfg.HTTPAddr = fmt.Sprintf("127.0.0.1:%d", port)
	cfg.GRPCAddr = fmt.Sprintf("127.0.0.1:%d", grpcPort)
	cfg.DataDir = t.TempDir()
	cfg.ShutdownTimeout = 5 * time.Second

	logger, err := logging.New(logging.Options{Level: "error", Format: "text"})
	if err != nil {
		t.Fatalf("logging.New() error: %v", err)
	}
	reg := metrics.New()
	tracer, err := tracing.New(tracing.Options{Exporter: "none"})
	if err != nil {
		t.Fatalf("tracing.New() error: %v", err)
	}

	app, err := New(cfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	return app, fmt.Sprintf("http://127.0.0.1:%d", port)
}

func TestApp_StartsServesAndShutsDownCleanly(t *testing.T) {
	app, baseURL := newTestApp(t)

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()

	waitForHealthy(t, baseURL+"/healthz")

	resp, err := http.Get(baseURL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	cancel()

	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Run() returned error after shutdown signal: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run() did not return within shutdown timeout after context cancellation")
	}

	// Port must be released after shutdown.
	if _, err := http.Get(baseURL + "/healthz"); err == nil {
		t.Fatal("expected connection to fail after graceful shutdown, server still accepting requests")
	}
}

func TestApp_Run_FailsOnPortInUse(t *testing.T) {
	// Occupy a port, then try to start a second App on it.
	port := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("occupying port: %v", err)
	}
	defer ln.Close()

	cfg := config.Default()
	cfg.HTTPAddr = addr
	cfg.ShutdownTimeout = time.Second

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	app, err := New(cfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}

	if err := app.Run(context.Background()); err == nil {
		t.Fatal("expected Run() to fail when the configured port is already in use")
	}
}

func waitForHealthy(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("server at %s did not become healthy in time", url)
}
