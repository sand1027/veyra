// Command veyra-server runs a Veyra database node: the administrative/
// health HTTP surface (/healthz, /readyz, /version, /metrics) plus the
// gRPC data-plane server (internal/protocol's VeyraData service) that
// sdk/go and other clients connect to. CDC, replication, and offline
// sync are added in later milestones per docs/IMPLEMENTATION_ROADMAP.md.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"veyra/internal/config"
	"veyra/internal/observability/logging"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
	"veyra/internal/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "veyra-server:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("loading configuration: %w", err)
	}

	logger, err := logging.New(logging.Options{Level: cfg.LogLevel, Format: cfg.LogFormat})
	if err != nil {
		return fmt.Errorf("initializing logger: %w", err)
	}

	tracerExporter := os.Getenv("VEYRA_TRACE_EXPORTER") // "" (none) or "stdout"
	tracer, err := tracing.New(tracing.Options{
		ServiceName:    "veyra-server",
		ServiceVersion: cfg.Environment,
		Exporter:       tracerExporter,
	})
	if err != nil {
		return fmt.Errorf("initializing tracing: %w", err)
	}

	reg := metrics.New()

	app, err := server.New(cfg, logger, reg, tracer)
	if err != nil {
		return fmt.Errorf("constructing server: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return app.Run(ctx)
}
