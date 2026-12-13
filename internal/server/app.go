package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"golang.org/x/net/netutil"
	"google.golang.org/grpc"

	"veyra/internal/buildinfo"
	"veyra/internal/config"
	"veyra/internal/engine/storage"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
	"veyra/internal/protocol/veyrapb"
)

// App owns veyra-server's full process lifecycle: construction of its
// observability stack, the administrative HTTP server, the data-plane
// gRPC server, and coordinated startup/shutdown. There is exactly one
// place (this type) that knows the correct start/stop order for every
// component.
type App struct {
	cfg     config.Config
	logger  *slog.Logger
	metrics *metrics.Registry
	tracer  *tracing.Provider

	httpServer *http.Server
	grpcServer *grpc.Server
	dbs        *DatabaseSet
	conns      *connectionTracker
}

// New assembles an App from cfg. It does not start anything network-
// facing yet; call Run for that.
func New(cfg config.Config, logger *slog.Logger, reg *metrics.Registry, tracer *tracing.Provider) *App {
	reg.BuildInfo.WithLabelValues(buildinfo.Version, buildinfo.Commit, buildinfo.GoVersion()).Set(1)

	dbs := NewDatabaseSet(cfg.DataDir, storage.Options{})
	grpcDataServer := NewGRPCServer(dbs, logger)
	grpcReplicationServer := NewGRPCReplicationServer(dbs, grpcDataServer.Sessions(), logger)
	conns := &connectionTracker{}

	httpHandler := NewHTTPHandler(logger, reg, cfg.MetricsEnabled, adminDeps{
		cfg:      cfg,
		dbs:      dbs,
		sessions: grpcDataServer.Sessions(),
		conns:    conns,
		repl:     grpcReplicationServer,
	})

	grpcSrv := grpc.NewServer(
		grpc.ChainUnaryInterceptor(conns.unaryInterceptor, unaryTimeoutInterceptor),
		grpc.ChainStreamInterceptor(conns.streamInterceptor),
	)
	veyrapb.RegisterVeyraDataServer(grpcSrv, grpcDataServer)
	veyrapb.RegisterVeyraReplicationServer(grpcSrv, grpcReplicationServer)

	return &App{
		cfg:     cfg,
		logger:  logger,
		metrics: reg,
		tracer:  tracer,
		httpServer: &http.Server{
			Addr:              cfg.HTTPAddr,
			Handler:           httpHandler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
		grpcServer: grpcSrv,
		dbs:        dbs,
		conns:      conns,
	}
}

// Run starts the application and blocks until ctx is canceled (e.g. by a
// SIGINT/SIGTERM handler installed by the caller) or an unrecoverable
// startup error occurs. On return, every component has been shut down:
// Run never leaves the process in a partially-stopped state.
func (a *App) Run(ctx context.Context) error {
	httpLn, err := net.Listen("tcp", a.httpServer.Addr)
	if err != nil {
		return fmt.Errorf("server: listening on %s (admin http): %w", a.httpServer.Addr, err)
	}

	grpcLn, err := net.Listen("tcp", a.cfg.GRPCAddr)
	if err != nil {
		httpLn.Close()
		return fmt.Errorf("server: listening on %s (grpc): %w", a.cfg.GRPCAddr, err)
	}
	// Connection limit (docs/DEPLOYMENT_AND_SECURITY.md §4.2): bound the
	// number of simultaneous TCP connections the gRPC listener accepts,
	// independent of the per-connection stream/request tracking
	// connectionTracker does.
	grpcLn = netutil.LimitListener(grpcLn, a.cfg.MaxConnections)

	serveErr := make(chan error, 2)
	go func() {
		a.logger.Info("administrative http server listening", "addr", httpLn.Addr().String())
		if err := a.httpServer.Serve(httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("admin http server: %w", err)
			return
		}
		serveErr <- nil
	}()
	go func() {
		a.logger.Info("data-plane grpc server listening", "addr", grpcLn.Addr().String(), "max_connections", a.cfg.MaxConnections)
		if err := a.grpcServer.Serve(grpcLn); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			serveErr <- fmt.Errorf("grpc server: %w", err)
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
			a.logger.Error("server failed", "error", err)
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

	// GracefulStop blocks until in-flight RPCs finish or the ctx-based
	// watchdog below forces a hard Stop — grpc.Server has no
	// context-aware GracefulStop, so this goroutine+select is the
	// standard pattern for bounding it by the shutdown timeout.
	grpcStopped := make(chan struct{})
	go func() {
		a.grpcServer.GracefulStop()
		close(grpcStopped)
	}()
	select {
	case <-grpcStopped:
	case <-ctx.Done():
		a.grpcServer.Stop()
	}

	if err := a.httpServer.Shutdown(ctx); err != nil {
		errs = append(errs, fmt.Errorf("http server shutdown: %w", err))
	}
	if err := a.dbs.Close(); err != nil {
		errs = append(errs, fmt.Errorf("closing databases: %w", err))
	}
	if a.tracer != nil {
		if err := a.tracer.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("tracer shutdown: %w", err))
		}
	}

	a.logger.Info("veyra-server stopped")

	return errors.Join(errs...)
}
