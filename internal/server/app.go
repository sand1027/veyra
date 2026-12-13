package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"veyra/internal/buildinfo"
	"veyra/internal/config"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
)

// App owns veyra-server's full process lifecycle: construction of its
// observability stack, the administrative HTTP server, and coordinated
// startup/shutdown. Later milestones extend App with the storage engine,
// gRPC data-plane server, and background workers (compaction, CDC,
// replication) rather than introducing a second lifecycle owner, so
// there is exactly one place that knows the correct start/stop order.
type App struct {
	cfg     config.Config
	logger  *slog.Logger
	metrics *metrics.Registry
	tracer  *tracing.Provider

	httpServer *http.Server
}

// New assembles an App from cfg. It does not start anything network-
// facing yet; call Run for that.
func New(cfg config.Config, logger *slog.Logger, reg *metrics.Registry, tracer *tracing.Provider) *App {
	reg.BuildInfo.WithLabelValues(buildinfo.Version, buildinfo.Commit, buildinfo.GoVersion()).Set(1)

	handler := NewHTTPHandler(logger, reg, cfg.MetricsEnabled)

	return &App{
		cfg:     cfg,
		logger:  logger,
		metrics: reg,
		tracer:  tracer,
		httpServer: &http.Server{
			Addr:              cfg.HTTPAddr,
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
	}
}

// Run starts the application and blocks until ctx is canceled (e.g. by a
// SIGINT/SIGTERM handler installed by the caller) or an unrecoverable
// startup error occurs. On return, every component has been shut down:
// Run never leaves the process in a partially-stopped state.
func (a *App) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("server: listening on %s: %w", a.httpServer.Addr, err)
	}

	serveErr := make(chan error, 1)
	go func() {
		a.logger.Info("administrative http server listening", "addr", ln.Addr().String())
		if err := a.httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	a.metrics.Up.Set(1)
	a.logger.Info("veyra-server started", "environment", a.cfg.Environment)

	select {
	case <-ctx.Done():
		a.logger.Info("shutdown signal received")
	case err := <-serveErr:
		if err != nil {
			a.logger.Error("administrative http server failed", "error", err)
			_ = a.Shutdown(context.Background())
			return err
		}
	}

	return a.Shutdown(context.Background())
}

// Shutdown gracefully stops every component, bounded by the configured
// shutdown timeout. It is safe to call even if Run returned via the
// serveErr path above (components are shut down at most once each by
// their own idempotent Shutdown/Close semantics).
func (a *App) Shutdown(parent context.Context) error {
	a.metrics.Up.Set(0)

	ctx, cancel := context.WithTimeout(parent, a.cfg.ShutdownTimeout)
	defer cancel()

	var errs []error

	if err := a.httpServer.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("http server shutdown: %w", err))
	}
	if a.tracer != nil {
		if err := a.tracer.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("tracer shutdown: %w", err))
		}
	}

	a.logger.Info("veyra-server stopped")

	return errors.Join(errs...)
}
