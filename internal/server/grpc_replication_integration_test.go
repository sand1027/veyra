package server

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"veyra/internal/auth"
	"veyra/internal/engine/storage"
	"veyra/internal/engine/wal"
	"veyra/internal/observability/logging"
	"veyra/internal/protocol"
	"veyra/internal/protocol/veyrapb"
)

// testReplicationServer bundles a real gRPC server exposing BOTH
// VeyraData (for Authenticate) and VeyraReplication (the service this
// file actually tests) on one real TCP listener, plus the DatabaseSet
// backing it — the same "no in-process shortcut" bar
// grpc_integration_test.go set for the data plane.
type testReplicationServer struct {
	dataClient veyrapb.VeyraDataClient
	replClient veyrapb.VeyraReplicationClient
	dbs        *DatabaseSet
}

func newTestReplicationServer(t *testing.T) *testReplicationServer {
	t.Helper()
	logger, err := logging.New(logging.Options{Level: "error", Format: "text"})
	if err != nil {
		t.Fatalf("logging.New() error: %v", err)
	}

	dbs := NewDatabaseSet(t.TempDir(), storage.Options{})
	grpcDataServer := NewGRPCServer(dbs, logger)
	grpcReplServer := NewGRPCReplicationServer(dbs, grpcDataServer.Sessions(), logger)

	grpcSrv := grpc.NewServer()
	veyrapb.RegisterVeyraDataServer(grpcSrv, grpcDataServer)
	veyrapb.RegisterVeyraReplicationServer(grpcSrv, grpcReplServer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error: %v", err)
	}
	go grpcSrv.Serve(ln)

	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient() error: %v", err)
	}

	t.Cleanup(func() {
		conn.Close()
		grpcSrv.Stop()
		dbs.Close()
	})

	return &testReplicationServer{
		dataClient: veyrapb.NewVeyraDataClient(conn),
		replClient: veyrapb.NewVeyraReplicationClient(conn),
		dbs:        dbs,
	}
}

func (ts *testReplicationServer) authenticatedContext(t *testing.T, database string) context.Context {
	t.Helper()
	ctx := context.Background()
	db, err := ts.dbs.Get(ctx, database)
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := auth.CreateUser(ctx, db.Store, "replicator", "pass1234", "ReadWrite"); err != nil {
		t.Fatalf("auth.CreateUser() error: %v", err)
	}
	resp, err := ts.dataClient.Authenticate(ctx, &veyrapb.AuthenticateRequest{Database: database, Username: "replicator", Password: "pass1234"})
	if err != nil {
		t.Fatalf("Authenticate() error: %v", err)
	}
	return metadata.AppendToOutgoingContext(ctx, protocol.SessionTokenMetadataKey, resp.GetSessionToken())
}

func openReplicaStorage(t *testing.T) *storage.Storage {
	t.Helper()
	s, err := storage.Open(context.Background(), t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func waitForKey(t *testing.T, store *storage.Storage, key, wantValue string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if val, found, _ := store.Get(context.Background(), []byte(key)); found && string(val) == wantValue {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("key %q never reached value %q within %s", key, wantValue, timeout)
}

func TestGRPCReplication_InitialSyncAndIncrementalStreaming(t *testing.T) {
	ts := newTestReplicationServer(t)
	authCtx := ts.authenticatedContext(t, "app")
	primaryDB, err := ts.dbs.Get(authCtx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}

	// Initial sync: write before the replica ever connects.
	if err := primaryDB.Store.Put(authCtx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	replicaStore := openReplicaStorage(t)
	replicaCtx, cancel := context.WithCancel(authCtx)
	defer cancel()

	runErrCh := make(chan error, 1)
	go func() { runErrCh <- RunReplica(replicaCtx, ts.replClient, "app", replicaStore) }()

	waitForKey(t, replicaStore, "a", "1", 2*time.Second)

	// Incremental streaming: a write after the replica is already
	// connected and caught up.
	if err := primaryDB.Store.Put(authCtx, []byte("b"), []byte("2")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	waitForKey(t, replicaStore, "b", "2", 2*time.Second)

	cancel()
	select {
	case <-runErrCh:
	case <-time.After(2 * time.Second):
		t.Fatal("RunReplica() did not return after ctx cancellation")
	}
}

func TestGRPCReplication_ReconnectResumesWithoutReplayingEverything(t *testing.T) {
	ts := newTestReplicationServer(t)
	authCtx := ts.authenticatedContext(t, "app")
	primaryDB, err := ts.dbs.Get(authCtx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}

	replicaStore := openReplicaStorage(t)

	if err := primaryDB.Store.Put(authCtx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	// First connection: catch up, then disconnect deliberately.
	firstCtx, firstCancel := context.WithCancel(authCtx)
	runErrCh := make(chan error, 1)
	go func() { runErrCh <- RunReplica(firstCtx, ts.replClient, "app", replicaStore) }()
	waitForKey(t, replicaStore, "a", "1", 2*time.Second)
	firstCancel()
	select {
	case <-runErrCh:
	case <-time.After(2 * time.Second):
		t.Fatal("first RunReplica() did not return after cancellation")
	}

	resumeLSN := replicaStore.CurrentSeq()

	// More writes while disconnected.
	if err := primaryDB.Store.Put(authCtx, []byte("b"), []byte("2")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := primaryDB.Store.Put(authCtx, []byte("c"), []byte("3")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	// Reconnect.
	secondCtx, secondCancel := context.WithCancel(authCtx)
	defer secondCancel()
	go func() { runErrCh <- RunReplica(secondCtx, ts.replClient, "app", replicaStore) }()

	waitForKey(t, replicaStore, "b", "2", 2*time.Second)
	waitForKey(t, replicaStore, "c", "3", 2*time.Second)
	if got := replicaStore.CurrentSeq(); got <= resumeLSN {
		t.Errorf("replicaStore.CurrentSeq() = %d, want it to have advanced past %d after reconnect", got, resumeLSN)
	}
}

func TestGRPCReplication_RequiresAuthentication(t *testing.T) {
	ts := newTestReplicationServer(t)
	replicaStore := openReplicaStorage(t)

	// No session token attached at all.
	err := RunReplica(context.Background(), ts.replClient, "app", replicaStore)
	if err == nil {
		t.Fatal("RunReplica() with no session: want error, got nil")
	}
}

func TestGRPCReplication_RejectsSessionForADifferentDatabase(t *testing.T) {
	ts := newTestReplicationServer(t)
	authCtx := ts.authenticatedContext(t, "app") // session scoped to "app"
	replicaStore := openReplicaStorage(t)

	err := RunReplica(authCtx, ts.replClient, "other-db", replicaStore)
	if err == nil {
		t.Fatal("RunReplica() against a database the session isn't authenticated for: want error, got nil")
	}
}

func TestGRPCReplication_TransactionReplicatesAtomically(t *testing.T) {
	ts := newTestReplicationServer(t)
	authCtx := ts.authenticatedContext(t, "app")
	primaryDB, err := ts.dbs.Get(authCtx, "app")
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}

	replicaStore := openReplicaStorage(t)
	replicaCtx, cancel := context.WithCancel(authCtx)
	defer cancel()
	go func() { RunReplica(replicaCtx, ts.replClient, "app", replicaStore) }()

	commitSeq, err := primaryDB.Store.WriteTxn(authCtx, []wal.TxnOp{
		{Type: wal.RecordPut, Key: []byte("x"), Value: []byte("10")},
		{Type: wal.RecordPut, Key: []byte("y"), Value: []byte("20")},
	})
	if err != nil {
		t.Fatalf("WriteTxn() error: %v", err)
	}

	waitForKey(t, replicaStore, "x", "10", 2*time.Second)
	waitForKey(t, replicaStore, "y", "20", 2*time.Second)

	_, seq, found, err := replicaStore.GetWithSeq(context.Background(), []byte("x"))
	if err != nil || !found {
		t.Fatalf("replicaStore.GetWithSeq(x) = found=%v err=%v", found, err)
	}
	if seq != commitSeq {
		t.Errorf("replicated seq = %d, want the primary's shared commit seq %d", seq, commitSeq)
	}
}
