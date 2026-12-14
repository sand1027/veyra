package server

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"

	"veyra/internal/config"
	"veyra/internal/observability/logging"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
	"veyra/internal/protocol/veyrapb"
)

// TestApp_GRPC_IdleTimeoutClosesAnIdleConnection proves IdleTimeout is
// real enforcement, not just a passed-through option nobody checked:
// it makes one RPC (to put the connection in a known-good READY
// state), then waits past a short configured idle timeout with no
// further RPCs, and checks the client connection actually left READY
// — grpc-go's MaxConnectionIdle sends the client a GOAWAY once it has
// had no active RPC for that long, which the client surfaces as a
// connectivity state transition away from Ready.
func TestApp_GRPC_IdleTimeoutClosesAnIdleConnection(t *testing.T) {
	port := freePort(t)
	grpcPort := freePort(t)

	cfg := config.Default()
	cfg.HTTPAddr = fmt.Sprintf("127.0.0.1:%d", port)
	cfg.GRPCAddr = fmt.Sprintf("127.0.0.1:%d", grpcPort)
	cfg.DataDir = t.TempDir()
	cfg.ShutdownTimeout = 5 * time.Second
	cfg.IdleTimeout = 200 * time.Millisecond
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate() error: %v", err)
	}

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	app, err := New(cfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-runErr
	})

	grpcAddr := fmt.Sprintf("127.0.0.1:%d", grpcPort)
	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("NewClient() error: %v", err)
	}
	defer conn.Close()
	client := veyrapb.NewVeyraDataClient(conn)

	// Make one real RPC so the connection actually reaches READY
	// (grpc.NewClient alone doesn't dial eagerly).
	callCtx, cancelCall := context.WithTimeout(context.Background(), 2*time.Second)
	client.Authenticate(callCtx, &veyrapb.AuthenticateRequest{Database: "app", Username: "nobody", Password: "x"})
	cancelCall()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if conn.GetState() != connectivity.Ready {
			return // the idle connection was closed/transitioned, as expected
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("connection stayed Ready for 5s past a 200ms idle timeout; state=%s", conn.GetState())
}

func TestApp_GRPC_NoIdleTimeoutKeepsConnectionReady(t *testing.T) {
	port := freePort(t)
	grpcPort := freePort(t)

	cfg := config.Default()
	cfg.HTTPAddr = fmt.Sprintf("127.0.0.1:%d", port)
	cfg.GRPCAddr = fmt.Sprintf("127.0.0.1:%d", grpcPort)
	cfg.DataDir = t.TempDir()
	cfg.ShutdownTimeout = 5 * time.Second
	// IdleTimeout left at its default (0, disabled).

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	app, err := New(cfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-runErr
	})

	grpcAddr := fmt.Sprintf("127.0.0.1:%d", grpcPort)
	conn, err := grpc.NewClient(grpcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("NewClient() error: %v", err)
	}
	defer conn.Close()
	client := veyrapb.NewVeyraDataClient(conn)

	callCtx, cancelCall := context.WithTimeout(context.Background(), 2*time.Second)
	client.Authenticate(callCtx, &veyrapb.AuthenticateRequest{Database: "app", Username: "nobody", Password: "x"})
	cancelCall()

	// Same idle wait a 200ms-idle-timeout deployment would have
	// triggered on — without IdleTimeout configured, the connection
	// must still be Ready afterward.
	time.Sleep(500 * time.Millisecond)
	if state := conn.GetState(); state != connectivity.Ready {
		t.Errorf("state = %s, want Ready (no idle timeout configured)", state)
	}
}
