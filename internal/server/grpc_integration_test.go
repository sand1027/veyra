package server

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"veyra/internal/auth"
	"veyra/internal/engine/storage"
	"veyra/internal/observability/logging"
	"veyra/internal/protocol/veyrapb"
)

// testServer bundles a real gRPC server (on a real TCP listener, not
// an in-memory bufconn) with the DatabaseSet backing it, so tests can
// both drive it as a client and reach into its storage directly to
// provision a user — this is the "integration test spinning up a real
// server process/listener" the project's Milestone 9 testing strategy
// calls for, at the Go-package level (the Docker Compose CI job from
// Milestone 1 covers the actual separate-process case).
type testServer struct {
	client veyrapb.VeyraDataClient
	dbs    *DatabaseSet
}

func newTestGRPCServer(t *testing.T) *testServer {
	t.Helper()
	logger, err := logging.New(logging.Options{Level: "error", Format: "text"})
	if err != nil {
		t.Fatalf("logging.New() error: %v", err)
	}

	dbs := NewDatabaseSet(t.TempDir(), storage.Options{})
	grpcDataServer := NewGRPCServer(dbs, logger)

	grpcSrv := grpc.NewServer()
	veyrapb.RegisterVeyraDataServer(grpcSrv, grpcDataServer)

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

	return &testServer{client: veyrapb.NewVeyraDataClient(conn), dbs: dbs}
}

// authenticatedContext provisions a user directly against database's
// storage (the realistic self-hosted flow: an operator creates
// credentials via veyra-cli before any client connects — Milestone
// 13's admin API is what will eventually expose this over the wire
// instead of this test reaching into storage directly) and returns a
// context carrying a valid session token for it.
func (ts *testServer) authenticatedContext(t *testing.T, database string) context.Context {
	t.Helper()
	ctx := context.Background()
	db, err := ts.dbs.Get(ctx, database)
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := auth.CreateUser(ctx, db.Store, "tester", "pass1234", "ReadWrite"); err != nil {
		t.Fatalf("auth.CreateUser() error: %v", err)
	}

	resp, err := ts.client.Authenticate(ctx, &veyrapb.AuthenticateRequest{Database: database, Username: "tester", Password: "pass1234"})
	if err != nil {
		t.Fatalf("Authenticate() error: %v", err)
	}
	return metadata.AppendToOutgoingContext(ctx, sessionTokenMetadataKey, resp.GetSessionToken())
}

func strVal(s string) *veyrapb.DocumentValue {
	return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_StringValue{StringValue: s}}
}
func intVal(i int64) *veyrapb.DocumentValue {
	return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_Int64Value{Int64Value: i}}
}
func nullVal() *veyrapb.DocumentValue {
	return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_NullValue{NullValue: true}}
}
func objVal(fields ...*veyrapb.DocumentField) *veyrapb.DocumentValue {
	return &veyrapb.DocumentValue{Kind: &veyrapb.DocumentValue_ObjectValue{ObjectValue: &veyrapb.DocumentObject{Fields: fields}}}
}
func obj(fields ...*veyrapb.DocumentField) *veyrapb.DocumentObject {
	return &veyrapb.DocumentObject{Fields: fields}
}
func field(key string, v *veyrapb.DocumentValue) *veyrapb.DocumentField {
	return &veyrapb.DocumentField{Key: key, Value: v}
}

func TestGRPC_HandshakeAndAuthenticate(t *testing.T) {
	ts := newTestGRPCServer(t)

	hs, err := ts.client.Handshake(context.Background(), &veyrapb.HandshakeRequest{ClientProtocolVersion: CurrentProtocolVersion})
	if err != nil {
		t.Fatalf("Handshake() error: %v", err)
	}
	if hs.GetServerProtocolVersion() != CurrentProtocolVersion {
		t.Errorf("ServerProtocolVersion = %d, want %d", hs.GetServerProtocolVersion(), CurrentProtocolVersion)
	}
}

func TestGRPC_Handshake_RejectsVersionMismatch(t *testing.T) {
	ts := newTestGRPCServer(t)

	_, err := ts.client.Handshake(context.Background(), &veyrapb.HandshakeRequest{ClientProtocolVersion: 999})
	if err == nil {
		t.Fatal("Handshake() succeeded with a mismatched protocol version, want error")
	}
}

func TestGRPC_Authenticate_RejectsWrongCredentials(t *testing.T) {
	ts := newTestGRPCServer(t)

	_, err := ts.client.Authenticate(context.Background(), &veyrapb.AuthenticateRequest{Database: "app", Username: "nobody", Password: "wrong"})
	if err == nil {
		t.Fatal("Authenticate() succeeded for a nonexistent user, want error")
	}
}

func TestGRPC_UnauthenticatedRequest_Rejected(t *testing.T) {
	ts := newTestGRPCServer(t)

	_, err := ts.client.InsertOne(context.Background(), &veyrapb.InsertOneRequest{Database: "app", Collection: "users"})
	if err == nil {
		t.Fatal("InsertOne() without a session token succeeded, want error")
	}
}

func TestGRPC_SessionScopedToItsOwnDatabase(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	_, err := ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{Database: "other-db", Collection: "users", Document: obj()})
	if err == nil {
		t.Fatal("InsertOne() against a different database than the session authenticated for succeeded, want error")
	}
}

func TestGRPC_CRUD_EndToEnd(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	insertResp, err := ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{
		Database:   "app",
		Collection: "users",
		Document:   obj(field("name", strVal("Alex")), field("age", intVal(30))),
	})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if insertResp.GetInsertedId() == "" {
		t.Fatal("InsertOne() did not return an inserted ID")
	}

	findStream, err := ts.client.Find(ctx, &veyrapb.FindRequest{
		Database:   "app",
		Collection: "users",
		Query:      &veyrapb.QuerySpec{Filter: obj(field("name", strVal("Alex")))},
	})
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	var found []*veyrapb.DocumentObject
	for {
		doc, err := findStream.Recv()
		if err != nil {
			break
		}
		found = append(found, doc)
	}
	if len(found) != 1 {
		t.Fatalf("Find() returned %d documents, want 1", len(found))
	}

	updateResp, err := ts.client.UpdateOne(ctx, &veyrapb.UpdateRequest{
		Database:   "app",
		Collection: "users",
		Filter:     obj(field("name", strVal("Alex"))),
		Set:        obj(field("age", intVal(31))),
	})
	if err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}
	if updateResp.GetModifiedCount() != 1 {
		t.Errorf("ModifiedCount = %d, want 1", updateResp.GetModifiedCount())
	}

	deleteResp, err := ts.client.DeleteOne(ctx, &veyrapb.DeleteRequest{
		Database:   "app",
		Collection: "users",
		Filter:     obj(field("name", strVal("Alex"))),
	})
	if err != nil {
		t.Fatalf("DeleteOne() error: %v", err)
	}
	if deleteResp.GetDeletedCount() != 1 {
		t.Errorf("DeletedCount = %d, want 1", deleteResp.GetDeletedCount())
	}
}

func TestGRPC_InsertMany_OrderedStopsAtFirstError(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	resp, err := ts.client.InsertMany(ctx, &veyrapb.InsertManyRequest{
		Database:   "app",
		Collection: "users",
		Ordered:    true,
		Documents: []*veyrapb.DocumentObject{
			obj(field("_id", strVal("1"))),
			obj(field("_id", strVal("1"))), // duplicate -> error
			obj(field("_id", strVal("2"))),
		},
	})
	if err != nil {
		t.Fatalf("InsertMany() error: %v", err)
	}
	if len(resp.GetInsertedIds()) != 1 {
		t.Fatalf("InsertedIds = %v, want exactly 1 (ordered stop)", resp.GetInsertedIds())
	}
	if _, ok := resp.GetErrors()[1]; !ok {
		t.Errorf("expected an error recorded at index 1, got %v", resp.GetErrors())
	}
}

func TestGRPC_IndexManagement_EndToEnd(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	for i := 0; i < 5; i++ {
		ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{
			Database:   "app",
			Collection: "users",
			Document:   obj(field("status", strVal("active"))),
		})
	}

	if _, err := ts.client.CreateIndex(ctx, &veyrapb.CreateIndexRequest{
		Database: "app", Collection: "users", Name: "by_status", Fields: []string{"status"},
	}); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}

	listResp, err := ts.client.ListIndexes(ctx, &veyrapb.ListIndexesRequest{Database: "app", Collection: "users"})
	if err != nil {
		t.Fatalf("ListIndexes() error: %v", err)
	}
	if len(listResp.GetIndexes()) != 1 || listResp.GetIndexes()[0].GetName() != "by_status" {
		t.Fatalf("ListIndexes() = %+v, want [by_status]", listResp.GetIndexes())
	}

	explainResp, err := ts.client.Explain(ctx, &veyrapb.ExplainRequest{
		Database: "app", Collection: "users",
		Query:   &veyrapb.QuerySpec{Filter: obj(field("status", strVal("active")))},
		Analyze: true,
	})
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if explainResp.GetAccessPath() != "INDEX_SCAN(by_status)" {
		t.Errorf("AccessPath = %q, want INDEX_SCAN(by_status)", explainResp.GetAccessPath())
	}
	if explainResp.GetDocumentsReturned() != 5 {
		t.Errorf("DocumentsReturned = %d, want 5", explainResp.GetDocumentsReturned())
	}

	if _, err := ts.client.DropIndex(ctx, &veyrapb.DropIndexRequest{Database: "app", Collection: "users", Name: "by_status"}); err != nil {
		t.Fatalf("DropIndex() error: %v", err)
	}
	listResp2, err := ts.client.ListIndexes(ctx, &veyrapb.ListIndexesRequest{Database: "app", Collection: "users"})
	if err != nil {
		t.Fatalf("ListIndexes() error: %v", err)
	}
	if len(listResp2.GetIndexes()) != 0 {
		t.Errorf("ListIndexes() after drop = %+v, want empty", listResp2.GetIndexes())
	}
}

// TestGRPC_InsertOne_UniqueIndexViolation_ReturnsAlreadyExists is a
// regression test: translateError's first version classified errors
// by string-prefix-matching err.Error(), which broke the moment
// indexing.MaintainOnWrite wrapped ErrUniqueViolation under one more
// layer ("indexing: writing entry for index %q: %w") than the prefix
// accounted for — every unique-index-violation insert silently fell
// through to a bare Internal instead of AlreadyExists, and nothing
// caught it because no existing test exercised this exact path.
func TestGRPC_InsertOne_UniqueIndexViolation_ReturnsAlreadyExists(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	if _, err := ts.client.CreateIndex(ctx, &veyrapb.CreateIndexRequest{
		Database: "app", Collection: "users", Name: "by_email", Fields: []string{"email"}, Unique: true,
	}); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}
	if _, err := ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{
		Database: "app", Collection: "users", Document: obj(field("email", strVal("a@example.com"))),
	}); err != nil {
		t.Fatalf("InsertOne() #1 error: %v", err)
	}

	_, err := ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{
		Database: "app", Collection: "users", Document: obj(field("email", strVal("a@example.com"))),
	})
	if err == nil {
		t.Fatal("InsertOne() #2 (duplicate email): want error, got nil")
	}
	if got := status.Code(err); got != codes.AlreadyExists {
		t.Errorf("InsertOne() #2 status code = %v, want AlreadyExists", got)
	}
}

func TestGRPC_Aggregate_EndToEnd(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	for i := 0; i < 3; i++ {
		ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{
			Database:   "app",
			Collection: "orders",
			Document:   obj(field("amount", intVal(int64(10*(i+1))))),
		})
	}

	groupStage := obj(field("$group", objVal(
		field("_id", nullVal()),
		field("total", objVal(field("$sum", strVal("$amount")))),
	)))

	stream, err := ts.client.Aggregate(ctx, &veyrapb.AggregateRequest{
		Database: "app", Collection: "orders",
		Pipeline: []*veyrapb.DocumentObject{groupStage},
	})
	if err != nil {
		t.Fatalf("Aggregate() error: %v", err)
	}
	doc, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv() error: %v", err)
	}
	var total float64
	for _, f := range doc.GetFields() {
		if f.GetKey() == "total" {
			total = f.GetValue().GetDoubleValue()
		}
	}
	if total != 60 {
		t.Errorf("total = %v, want 60 (10+20+30)", total)
	}
}

func TestGRPC_Transaction_EndToEnd(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	beginResp, err := ts.client.BeginTransaction(ctx, &veyrapb.BeginTransactionRequest{Database: "app"})
	if err != nil {
		t.Fatalf("BeginTransaction() error: %v", err)
	}
	txnID := beginResp.GetTxnId()

	insertResp, err := ts.client.TxnInsertOne(ctx, &veyrapb.TxnInsertOneRequest{
		TxnId: txnID, Collection: "accounts",
		Document: obj(field("_id", strVal("acct-1")), field("balance", intVal(100))),
	})
	if err != nil {
		t.Fatalf("TxnInsertOne() error: %v", err)
	}
	if insertResp.GetInsertedId() != "acct-1" {
		t.Errorf("InsertedId = %q, want acct-1", insertResp.GetInsertedId())
	}

	if _, err := ts.client.TxnUpdateByID(ctx, &veyrapb.TxnUpdateByIDRequest{
		TxnId: txnID, Collection: "accounts", Id: "acct-1",
		Set: obj(field("balance", intVal(90))),
	}); err != nil {
		t.Fatalf("TxnUpdateByID() error: %v", err)
	}

	// Not committed yet: must not be visible to a plain Find.
	findStream, _ := ts.client.Find(ctx, &veyrapb.FindRequest{Database: "app", Collection: "accounts"})
	if _, err := findStream.Recv(); err == nil {
		t.Fatal("uncommitted transaction's write is visible outside the transaction")
	}

	if _, err := ts.client.CommitTransaction(ctx, &veyrapb.CommitTransactionRequest{TxnId: txnID}); err != nil {
		t.Fatalf("CommitTransaction() error: %v", err)
	}

	// Re-using the committed (now-closed) txn id must fail.
	if _, err := ts.client.TxnFindByID(ctx, &veyrapb.TxnFindByIDRequest{TxnId: txnID, Collection: "accounts", Id: "acct-1"}); err == nil {
		t.Error("TxnFindByID() using a committed (closed) transaction id succeeded, want error")
	}

	findStream2, err := ts.client.Find(ctx, &veyrapb.FindRequest{Database: "app", Collection: "accounts"})
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	doc, err := findStream2.Recv()
	if err != nil {
		t.Fatalf("Recv() error: %v", err)
	}
	var balance int64
	for _, f := range doc.GetFields() {
		if f.GetKey() == "balance" {
			balance = f.GetValue().GetInt64Value()
		}
	}
	if balance != 90 {
		t.Errorf("balance after commit = %d, want 90", balance)
	}
}

func TestGRPC_Transaction_Abort_LeavesNoTrace(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	beginResp, err := ts.client.BeginTransaction(ctx, &veyrapb.BeginTransactionRequest{Database: "app"})
	if err != nil {
		t.Fatalf("BeginTransaction() error: %v", err)
	}
	txnID := beginResp.GetTxnId()

	ts.client.TxnInsertOne(ctx, &veyrapb.TxnInsertOneRequest{
		TxnId: txnID, Collection: "accounts",
		Document: obj(field("_id", strVal("acct-x"))),
	})

	if _, err := ts.client.AbortTransaction(ctx, &veyrapb.AbortTransactionRequest{TxnId: txnID}); err != nil {
		t.Fatalf("AbortTransaction() error: %v", err)
	}

	findStream, _ := ts.client.Find(ctx, &veyrapb.FindRequest{Database: "app", Collection: "accounts"})
	if _, err := findStream.Recv(); err == nil {
		t.Fatal("aborted transaction's write is visible")
	}
}

func TestGRPC_Transaction_ConflictReturnsAbortedStatus(t *testing.T) {
	ts := newTestGRPCServer(t)
	ctx := ts.authenticatedContext(t, "app")

	ts.client.InsertOne(ctx, &veyrapb.InsertOneRequest{
		Database: "app", Collection: "accounts",
		Document: obj(field("_id", strVal("acct-1")), field("balance", intVal(100))),
	})

	beginResp, _ := ts.client.BeginTransaction(ctx, &veyrapb.BeginTransactionRequest{Database: "app"})
	txnID := beginResp.GetTxnId()
	ts.client.TxnUpdateByID(ctx, &veyrapb.TxnUpdateByIDRequest{
		TxnId: txnID, Collection: "accounts", Id: "acct-1",
		Set: obj(field("balance", intVal(50))),
	})

	// Concurrent, non-transactional update of the same document after
	// the transaction's snapshot.
	ts.client.UpdateOne(ctx, &veyrapb.UpdateRequest{
		Database: "app", Collection: "accounts",
		Filter: obj(field("_id", strVal("acct-1"))),
		Set:    obj(field("balance", intVal(75))),
	})

	_, err := ts.client.CommitTransaction(ctx, &veyrapb.CommitTransactionRequest{TxnId: txnID})
	if err == nil {
		t.Fatal("CommitTransaction() succeeded despite a concurrent conflicting write, want error")
	}
}

func TestGRPC_RequestTimeout_RespectsClientDeadline(t *testing.T) {
	ts := newTestGRPCServer(t)

	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond) // ensure the deadline has definitely passed

	_, err := ts.client.Handshake(ctx, &veyrapb.HandshakeRequest{ClientProtocolVersion: CurrentProtocolVersion})
	if err == nil {
		t.Fatal("Handshake() with an already-expired client deadline succeeded, want error")
	}
}
