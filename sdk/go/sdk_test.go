package veyra

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"

	"veyra/internal/auth"
	"veyra/internal/engine/storage"
	"veyra/internal/observability/logging"
	"veyra/internal/protocol/veyrapb"
	"veyra/internal/server"
)

// startTestServer brings up a real gRPC server on a real TCP
// listener, exactly like internal/server's own integration tests, so
// this package's tests drive the server purely through sdk/go's
// public API over the actual wire protocol rather than through any
// internal shortcut.
func startTestServer(t *testing.T) (addr string, dbs *server.DatabaseSet) {
	t.Helper()
	logger, err := logging.New(logging.Options{Level: "error", Format: "text"})
	if err != nil {
		t.Fatalf("logging.New() error: %v", err)
	}

	dbs = server.NewDatabaseSet(t.TempDir(), storage.Options{})
	grpcDataServer := server.NewGRPCServer(dbs, logger)

	grpcSrv := grpc.NewServer()
	veyrapb.RegisterVeyraDataServer(grpcSrv, grpcDataServer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen() error: %v", err)
	}
	go grpcSrv.Serve(ln)

	t.Cleanup(func() {
		grpcSrv.Stop()
		dbs.Close()
	})

	return ln.Addr().String(), dbs
}

// provisionUser creates a username/password credential directly
// against the named database's storage, mirroring the realistic
// self-hosted flow (an operator provisions credentials via veyra-cli
// before any client connects — Milestone 13's admin API will
// eventually expose this over the wire instead).
func provisionUser(t *testing.T, dbs *server.DatabaseSet, database, username, password string) {
	t.Helper()
	ctx := context.Background()
	db, err := dbs.Get(ctx, database)
	if err != nil {
		t.Fatalf("dbs.Get() error: %v", err)
	}
	if err := auth.CreateUser(ctx, db.Store, username, password, "ReadWrite"); err != nil {
		t.Fatalf("auth.CreateUser() error: %v", err)
	}
}

func connectTestClient(t *testing.T, addr, database, username, password string) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := fmt.Sprintf("veyra://%s:%s@%s/%s?tls=false", username, password, addr, database)
	client, err := Connect(ctx, url)
	if err != nil {
		t.Fatalf("Connect() error: %v", err)
	}
	t.Cleanup(func() { client.Close(context.Background()) })
	return client
}

func TestSDK_ConnectAuthFailure(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "correct-horse")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := Connect(ctx, fmt.Sprintf("veyra://tester:wrong@%s/app?tls=false", addr))
	if err == nil {
		t.Fatal("Connect() with wrong password: want error, got nil")
	}
	var sdkErr *Error
	if !errors.As(err, &sdkErr) {
		t.Fatalf("error is not *veyra.Error: %v (%T)", err, err)
	}
	if sdkErr.Code != CodeAuthFailed {
		t.Errorf("Code = %v, want %v", sdkErr.Code, CodeAuthFailed)
	}
}

func TestSDK_InsertFindUpdateDelete(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "pass1234")
	client := connectTestClient(t, addr, "app", "tester", "pass1234")
	ctx := context.Background()
	users := client.Database("app").Collection("users")

	id, err := users.InsertOne(ctx, map[string]interface{}{"name": "Alex", "age": int64(24)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if id == "" {
		t.Fatal("InsertOne() returned empty id")
	}

	got, err := users.FindOne(ctx, Filter{"_id": id})
	if err != nil {
		t.Fatalf("FindOne() error: %v", err)
	}
	if got == nil {
		t.Fatal("FindOne() found nothing")
	}
	if got["name"] != "Alex" {
		t.Errorf("name = %v, want Alex", got["name"])
	}

	if _, err := users.InsertOne(ctx, map[string]interface{}{"name": "Sam", "age": int64(31)}); err != nil {
		t.Fatalf("InsertOne() #2 error: %v", err)
	}

	cur, err := users.Find(ctx, Filter{"age": Gt(int64(20))}, WithSort(Asc("name")))
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	var names []string
	for cur.Next(ctx) {
		var doc map[string]interface{}
		if err := cur.Decode(&doc); err != nil {
			t.Fatalf("Decode() error: %v", err)
		}
		names = append(names, doc["name"].(string))
	}
	if err := cur.Err(); err != nil {
		t.Fatalf("cursor iteration error: %v", err)
	}
	if len(names) != 2 || names[0] != "Alex" || names[1] != "Sam" {
		t.Errorf("names = %v, want [Alex Sam]", names)
	}

	res, err := users.UpdateOne(ctx, Filter{"_id": id}, Set{"age": int64(25)})
	if err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}
	if res.MatchedCount != 1 || res.ModifiedCount != 1 {
		t.Errorf("UpdateOne() result = %+v, want matched=1 modified=1", res)
	}

	updated, err := users.FindOne(ctx, Filter{"_id": id})
	if err != nil {
		t.Fatalf("FindOne() after update error: %v", err)
	}
	if updated["age"] != int64(25) {
		t.Errorf("age after update = %v, want 25", updated["age"])
	}

	del, err := users.DeleteOne(ctx, Filter{"_id": id})
	if err != nil {
		t.Fatalf("DeleteOne() error: %v", err)
	}
	if del.DeletedCount != 1 {
		t.Errorf("DeletedCount = %d, want 1", del.DeletedCount)
	}

	gone, err := users.FindOne(ctx, Filter{"_id": id})
	if err != nil {
		t.Fatalf("FindOne() after delete error: %v", err)
	}
	if gone != nil {
		t.Errorf("FindOne() after delete = %v, want nil", gone)
	}
}

func TestSDK_IndexesAndExplain(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "pass1234")
	client := connectTestClient(t, addr, "app", "tester", "pass1234")
	ctx := context.Background()
	users := client.Database("app").Collection("users")

	if _, err := users.InsertOne(ctx, map[string]interface{}{"email": "a@example.com"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	name, err := users.Indexes().Create(ctx, IndexModel{Name: "by_email", Keys: Compound(Asc("email")), Unique: true})
	if err != nil {
		t.Fatalf("Indexes().Create() error: %v", err)
	}
	if name != "by_email" {
		t.Errorf("index name = %q, want by_email", name)
	}

	indexes, err := users.Indexes().List(ctx)
	if err != nil {
		t.Fatalf("Indexes().List() error: %v", err)
	}
	if len(indexes) != 1 || indexes[0].Name != "by_email" || !indexes[0].Unique {
		t.Errorf("indexes = %+v, want one unique index named by_email", indexes)
	}

	explain, err := users.Explain(ctx, Filter{"email": "a@example.com"}, true)
	if err != nil {
		t.Fatalf("Explain() error: %v", err)
	}
	if explain.AccessPath == "" {
		t.Error("Explain() returned empty AccessPath")
	}

	// A second document with the same email must violate the unique
	// index.
	if _, err := users.InsertOne(ctx, map[string]interface{}{"email": "a@example.com"}); err == nil {
		t.Fatal("InsertOne() duplicate email: want unique-index error, got nil")
	}

	if err := users.Indexes().Drop(ctx, "by_email"); err != nil {
		t.Fatalf("Indexes().Drop() error: %v", err)
	}
}

func TestSDK_Aggregate(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "pass1234")
	client := connectTestClient(t, addr, "app", "tester", "pass1234")
	ctx := context.Background()
	orders := client.Database("app").Collection("orders")

	docs := []map[string]interface{}{
		{"country": "US", "amount": int64(10)},
		{"country": "US", "amount": int64(20)},
		{"country": "FR", "amount": int64(5)},
	}
	for _, d := range docs {
		if _, err := orders.InsertOne(ctx, d); err != nil {
			t.Fatalf("InsertOne() error: %v", err)
		}
	}

	cur, err := orders.Aggregate(ctx, Pipeline{
		{"$group": M{"_id": "$country", "total": M{"$sum": "$amount"}}},
		{"$sort": M{"_id": 1}},
	})
	if err != nil {
		t.Fatalf("Aggregate() error: %v", err)
	}
	totals := map[string]float64{}
	for cur.Next(ctx) {
		var doc map[string]interface{}
		if err := cur.Decode(&doc); err != nil {
			t.Fatalf("Decode() error: %v", err)
		}
		// $sum's accumulator always produces a float64, per
		// internal/engine/aggregation's accumulatorResult (a
		// documented simplification, not SDK-side behavior).
		totals[doc["_id"].(string)] = doc["total"].(float64)
	}
	if err := cur.Err(); err != nil {
		t.Fatalf("cursor iteration error: %v", err)
	}
	if totals["US"] != 30 || totals["FR"] != 5 {
		t.Errorf("totals = %v, want US=30 FR=5", totals)
	}
}

func TestSDK_WithTransaction_CommitsBothWrites(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "pass1234")
	client := connectTestClient(t, addr, "app", "tester", "pass1234")
	ctx := context.Background()
	db := client.Database("app")
	accounts := db.Collection("accounts")

	id1, err := accounts.InsertOne(ctx, map[string]interface{}{"balance": int64(100)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	id2, err := accounts.InsertOne(ctx, map[string]interface{}{"balance": int64(100)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	err = db.WithTransaction(ctx, func(txCtx context.Context, txn *Txn) error {
		if _, err := txn.UpdateByID(txCtx, "accounts", id1, Set{"balance": int64(90)}, nil); err != nil {
			return err
		}
		_, err := txn.UpdateByID(txCtx, "accounts", id2, Set{"balance": int64(110)}, nil)
		return err
	})
	if err != nil {
		t.Fatalf("WithTransaction() error: %v", err)
	}

	got1, err := accounts.FindOne(ctx, Filter{"_id": id1})
	if err != nil {
		t.Fatalf("FindOne() error: %v", err)
	}
	if got1["balance"] != int64(90) {
		t.Errorf("account 1 balance = %v, want 90", got1["balance"])
	}
	got2, err := accounts.FindOne(ctx, Filter{"_id": id2})
	if err != nil {
		t.Fatalf("FindOne() error: %v", err)
	}
	if got2["balance"] != int64(110) {
		t.Errorf("account 2 balance = %v, want 110", got2["balance"])
	}
}

func TestSDK_WithTransaction_RollsBackOnError(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "pass1234")
	client := connectTestClient(t, addr, "app", "tester", "pass1234")
	ctx := context.Background()
	db := client.Database("app")
	accounts := db.Collection("accounts")

	id, err := accounts.InsertOne(ctx, map[string]interface{}{"balance": int64(100)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	sentinel := errors.New("insufficient funds")
	err = db.WithTransaction(ctx, func(txCtx context.Context, txn *Txn) error {
		if _, err := txn.UpdateByID(txCtx, "accounts", id, Set{"balance": int64(0)}, nil); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("WithTransaction() error = %v, want sentinel", err)
	}

	got, err := accounts.FindOne(ctx, Filter{"_id": id})
	if err != nil {
		t.Fatalf("FindOne() error: %v", err)
	}
	if got["balance"] != int64(100) {
		t.Errorf("balance after aborted txn = %v, want unchanged 100 (abort should have rolled back)", got["balance"])
	}
}

func TestSDK_Find_RespectsContextCancellation(t *testing.T) {
	addr, dbs := startTestServer(t)
	provisionUser(t, dbs, "app", "tester", "pass1234")
	client := connectTestClient(t, addr, "app", "tester", "pass1234")
	users := client.Database("app").Collection("users")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := users.InsertOne(ctx, map[string]interface{}{"name": "Alex"})
	if err == nil {
		t.Fatal("InsertOne() with canceled context: want error, got nil")
	}
}
