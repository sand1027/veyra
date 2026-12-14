package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"golang.org/x/net/netutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"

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

	// replicaCancel/replicaDone exist only when cfg.IsReplica(): the
	// background goroutine that keeps this instance synced from its
	// configured primary (runReplicaOf) gets its own cancelable
	// context rather than reusing Run's ctx parameter, because
	// Shutdown can be reached by a path where Run's own ctx was never
	// canceled (the server-failed branch) — Shutdown must still be
	// able to stop this goroutine and wait for it to actually finish
	// before closing dbs, so it never writes to an already-closed
	// Storage.
	replicaCancel context.CancelFunc
	replicaDone   chan struct{}
}

// New assembles an App from cfg. It does not start anything network-
// facing yet; call Run for that. Returns an error only if cfg enables
// TLS (both TLSCertFile and TLSKeyFile set) and that certificate/key
// pair fails to load — every other failure mode this constructor could
// have is already ruled out by cfg.Validate() before New is ever
// called (see cmd/veyra-server/main.go and every test's newTestApp).
func New(cfg config.Config, logger *slog.Logger, reg *metrics.Registry, tracer *tracing.Provider) (*App, error) {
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

	// TLS, when configured, is loaded once here (not per-connection) and
	// shared between the gRPC server (which needs its credentials at
	// construction time, as a grpc.ServerOption) and the HTTP server
	// (which takes a *tls.Config directly) — one certificate, one
	// decision, used identically by both listeners Run starts.
	var tlsConfig *tls.Config
	grpcOpts := []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(conns.unaryInterceptor, unaryTimeoutInterceptor),
		grpc.ChainStreamInterceptor(conns.streamInterceptor),
	}
	if cfg.TLSEnabled() {
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("server: loading TLS certificate/key: %w", err)
		}
		tlsConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		grpcOpts = append(grpcOpts, grpc.Creds(credentials.NewTLS(tlsConfig)))
	}
	if cfg.IdleTimeout > 0 {
		// grpc-go closes a connection with no active RPC for longer
		// than MaxConnectionIdle by sending it a GOAWAY — this is
		// grpc-go's own idle-connection mechanism, not a custom
		// tracker; connectionTracker (conns, above) counts active
		// connections/streams but was never built to time them out.
		grpcOpts = append(grpcOpts, grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionIdle: cfg.IdleTimeout}))
	}

	grpcSrv := grpc.NewServer(grpcOpts...)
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
			TLSConfig:         tlsConfig,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      15 * time.Second,
			IdleTimeout:       60 * time.Second,
		},
		grpcServer: grpcSrv,
		dbs:        dbs,
		conns:      conns,
	}, nil
}

// StartedAsReplica reports whether this App is configured to run as a
// replica of another instance (cfg.IsReplica()) — exposed for
// cmd/veyra-server's startup log line and tests, without exposing cfg
// itself.
func (a *App) StartedAsReplica() bool {
	return a.cfg.IsReplica()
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
		a.logger.Info("administrative http server listening", "addr", httpLn.Addr().String(), "tls", a.cfg.TLSEnabled())
		// ServeTLS with empty cert/key file arguments reuses
		// a.httpServer.TLSConfig's already-loaded certificate (set once
		// in New) rather than reloading it from disk per listener.
		var serveErr2 error
		if a.cfg.TLSEnabled() {
			serveErr2 = a.httpServer.ServeTLS(httpLn, "", "")
		} else {
			serveErr2 = a.httpServer.Serve(httpLn)
		}
		if serveErr2 != nil && !errors.Is(serveErr2, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("admin http server: %w", serveErr2)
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

	if a.cfg.IsReplica() {
		replicaCtx, cancel := context.WithCancel(context.Background())
		a.replicaCancel = cancel
		a.replicaDone = make(chan struct{})
		go func() {
			defer close(a.replicaDone)
			runReplicaOf(replicaCtx, a.cfg, a.dbs, a.logger)
		}()
	}

	a.metrics.Up.Set(1)
	a.logger.Info("veyra-server started", "environment", a.cfg.Environment, "replica_of", a.cfg.ReplicaOfAddr)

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

	if a.replicaCancel != nil {
		a.replicaCancel()
		select {
		case <-a.replicaDone:
		case <-ctx.Done():
		}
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
