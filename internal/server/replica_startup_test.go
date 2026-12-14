package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"veyra/internal/auth"
	"veyra/internal/config"
	"veyra/internal/observability/logging"
	"veyra/internal/observability/metrics"
	"veyra/internal/observability/tracing"
	"veyra/internal/protocol/admin"
)

// TestApp_ReplicaOf_ConnectsToARealPrimaryOverTheWire is the actual
// end-to-end proof the dashboard's Replication page needed: two real
// App instances (not an in-process RunReplica call against a
// manually-built gRPC client, like the other replication tests use),
// one configured via cfg.ReplicaOfAddr/Database/Username/Password to
// replicate the other purely through veyra-server's own startup path
// (runReplicaOf), on real listeners, exactly as an operator running
// two separate processes would get.
func TestApp_ReplicaOf_ConnectsToARealPrimaryOverTheWire(t *testing.T) {
	primary := newAdminTestApp(t)
	primaryToken := primary.token(t, "app", "admin", auth.RoleDBAdmin)

	ctx := context.Background()
	primaryDB, err := primary.app.dbs.Get(ctx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	// Written before the replica even starts, to exercise initial sync
	// (not only incremental streaming).
	if err := primaryDB.Store.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := auth.CreateUser(ctx, primaryDB.Store, "replicator", "pass1234", auth.RoleReadWrite); err != nil {
		t.Fatalf("CreateUser() error: %v", err)
	}

	replicaCfg := config.Default()
	port := freePort(t)
	grpcPort := freePort(t)
	replicaCfg.HTTPAddr = fmtAddr(port)
	replicaCfg.GRPCAddr = fmtAddr(grpcPort)
	replicaCfg.DataDir = t.TempDir()
	replicaCfg.ShutdownTimeout = 5 * time.Second
	replicaCfg.ReplicaOfAddr = primary.app.cfg.GRPCAddr
	replicaCfg.ReplicaOfDatabase = "app"
	replicaCfg.ReplicaOfUsername = "replicator"
	replicaCfg.ReplicaOfPassword = "pass1234"
	if err := replicaCfg.Validate(); err != nil {
		t.Fatalf("replicaCfg.Validate() error: %v", err)
	}

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	replicaApp, err := New(replicaCfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	if !replicaApp.StartedAsReplica() {
		t.Fatal("StartedAsReplica() = false, want true")
	}

	replicaCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- replicaApp.Run(replicaCtx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-runErr:
		case <-time.After(5 * time.Second):
			t.Error("replica App.Run() did not return after shutdown")
		}
	})

	replicaLocalDB, err := replicaApp.dbs.Get(context.Background(), "app")
	if err != nil {
		t.Fatalf("replica dbs.Get() error: %v", err)
	}
	waitForKey(t, replicaLocalDB.Store, "a", "1", 5*time.Second)

	// Incremental: a write on the primary after the replica already
	// connected and caught up must also arrive.
	if err := primaryDB.Store.Put(ctx, []byte("b"), []byte("2")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	waitForKey(t, replicaLocalDB.Store, "b", "2", 5*time.Second)

	// And the primary's own admin API -- what the dashboard's
	// Replication page actually reads -- reports it.
	deadline := time.Now().Add(5 * time.Second)
	var out admin.ReplicationStatusResponse
	for time.Now().Before(deadline) {
		resp, body := primary.get(t, "/admin/v1/databases/app/replication", primaryToken)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200, body=%s", resp.StatusCode, body)
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if len(out.Replicas) == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("Replicas = %v, want exactly one connected replica reported by the primary's admin API", out.Replicas)
}

func TestApp_ReplicaOf_RetriesWhenPrimaryIsNotYetReachable(t *testing.T) {
	// The primary address is a real, free port with nothing listening
	// on it: the replica must retry (not crash or give up permanently)
	// until it's canceled.
	unreachablePort := freePort(t)

	replicaCfg := config.Default()
	port := freePort(t)
	grpcPort := freePort(t)
	replicaCfg.HTTPAddr = fmtAddr(port)
	replicaCfg.GRPCAddr = fmtAddr(grpcPort)
	replicaCfg.DataDir = t.TempDir()
	replicaCfg.ShutdownTimeout = 2 * time.Second
	replicaCfg.ReplicaOfAddr = fmtAddr(unreachablePort)
	replicaCfg.ReplicaOfDatabase = "app"
	replicaCfg.ReplicaOfUsername = "replicator"
	replicaCfg.ReplicaOfPassword = "pass1234"

	logger, _ := logging.New(logging.Options{Level: "error", Format: "text"})
	reg := metrics.New()
	tracer, _ := tracing.New(tracing.Options{Exporter: "none"})
	app, err := New(replicaCfg, logger, reg, tracer)
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(ctx) }()

	// Give it time to attempt and fail a couple of times without
	// crashing the whole process -- the admin HTTP server must stay up
	// and healthy throughout.
	time.Sleep(300 * time.Millisecond)
	resp, err := http.Get("http://" + replicaCfg.HTTPAddr + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz error: %v (server should stay up despite an unreachable configured primary)", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("healthz status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Error("App.Run() did not return after shutdown")
	}
}

func fmtAddr(port int) string {
	return fmt.Sprintf("127.0.0.1:%d", port)
}
