package storage

import (
	"context"
	"testing"

	"veyra/internal/engine/wal"
)

// These tests exercise ReadWALFrom/ApplyReplicatedRecord directly
// between two real *Storage instances (a "primary" and a "replica"),
// at the storage layer, below Milestone 11's network protocol —
// proving the underlying mechanism converges two independent storage
// directories to identical state before any gRPC plumbing is added.

func replicateAll(t *testing.T, primary, replica *Storage, afterLSN uint64) uint64 {
	t.Helper()
	ctx := context.Background()
	records, err := primary.ReadWALFrom(ctx, afterLSN)
	if err != nil {
		t.Fatalf("ReadWALFrom() error: %v", err)
	}
	for _, rec := range records {
		if err := replica.ApplyReplicatedRecord(ctx, rec); err != nil {
			t.Fatalf("ApplyReplicatedRecord(%+v) error: %v", rec, err)
		}
	}
	if len(records) == 0 {
		return afterLSN
	}
	return records[len(records)-1].LSN
}

func TestReplication_SimpleWritesConverge(t *testing.T) {
	ctx := context.Background()
	primary, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(primary) error: %v", err)
	}
	defer primary.Close()
	replica, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(replica) error: %v", err)
	}
	defer replica.Close()

	if err := primary.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := primary.Put(ctx, []byte("b"), []byte("2")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}

	lastApplied := replicateAll(t, primary, replica, 0)
	if lastApplied != primary.CurrentSeq() {
		t.Errorf("lastApplied = %d, want primary.CurrentSeq() = %d", lastApplied, primary.CurrentSeq())
	}

	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}} {
		val, found, err := replica.Get(ctx, []byte(kv.k))
		if err != nil || !found {
			t.Fatalf("replica.Get(%s) = found=%v err=%v", kv.k, found, err)
		}
		if string(val) != kv.v {
			t.Errorf("replica.Get(%s) = %q, want %q", kv.k, val, kv.v)
		}
	}
}

func TestReplication_DeleteConverges(t *testing.T) {
	ctx := context.Background()
	primary, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(primary) error: %v", err)
	}
	defer primary.Close()
	replica, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(replica) error: %v", err)
	}
	defer replica.Close()

	if err := primary.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	lastApplied := replicateAll(t, primary, replica, 0)

	if err := primary.Delete(ctx, []byte("a")); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	replicateAll(t, primary, replica, lastApplied)

	if _, found, err := replica.Get(ctx, []byte("a")); err != nil || found {
		t.Fatalf("replica.Get(a) after replicated delete = found=%v err=%v, want found=false", found, err)
	}
}

func TestReplication_MultiOpTransactionAppliesAtomicallyWithSharedSeq(t *testing.T) {
	ctx := context.Background()
	primary, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(primary) error: %v", err)
	}
	defer primary.Close()
	replica, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(replica) error: %v", err)
	}
	defer replica.Close()

	commitSeq, err := primary.WriteTxn(ctx, []wal.TxnOp{
		{Type: wal.RecordPut, Key: []byte("a"), Value: []byte("1")},
		{Type: wal.RecordPut, Key: []byte("b"), Value: []byte("2")},
	})
	if err != nil {
		t.Fatalf("WriteTxn() error: %v", err)
	}

	replicateAll(t, primary, replica, 0)

	for _, k := range []string{"a", "b"} {
		val, seq, found, err := replica.GetWithSeq(ctx, []byte(k))
		if err != nil || !found {
			t.Fatalf("replica.GetWithSeq(%s) = found=%v err=%v", k, found, err)
		}
		if seq != commitSeq {
			t.Errorf("replica.GetWithSeq(%s) seq = %d, want the shared commit seq %d", k, seq, commitSeq)
		}
		_ = val
	}
}

func TestReplication_AbortedTransactionNeverAppliesOnReplica(t *testing.T) {
	ctx := context.Background()
	primary, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(primary) error: %v", err)
	}
	defer primary.Close()
	replica, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open(replica) error: %v", err)
	}
	defer replica.Close()

	// Write raw TXN_BEGIN + op + TXN_ABORT directly to the primary's
	// WAL via AppendRaw (reaching into the unexported s.w field, since
	// this test lives in package storage, but only calling w's own
	// exported methods) to simulate an aborted transaction —
	// engine/transaction's own Abort never calls WriteTxn at all in
	// practice (an aborted transaction was never durable to begin
	// with), so this constructs the on-disk scenario directly, the
	// same way wal's own replay tests do.
	beginLSN := primary.w.NextLSN()
	if err := primary.w.AppendRaw(ctx, wal.Record{LSN: beginLSN, Type: wal.RecordTxnBegin}); err != nil {
		t.Fatalf("AppendRaw(BEGIN) error: %v", err)
	}
	putLSN := primary.w.NextLSN()
	if err := primary.w.AppendRaw(ctx, wal.Record{LSN: putLSN, Type: wal.RecordPut, TxnID: beginLSN, Key: []byte("a"), Value: []byte("1")}); err != nil {
		t.Fatalf("AppendRaw(PUT) error: %v", err)
	}
	abortLSN := primary.w.NextLSN()
	if err := primary.w.AppendRaw(ctx, wal.Record{LSN: abortLSN, Type: wal.RecordTxnAbort, TxnID: beginLSN}); err != nil {
		t.Fatalf("AppendRaw(ABORT) error: %v", err)
	}

	replicateAll(t, primary, replica, 0)

	if _, found, err := replica.Get(ctx, []byte("a")); err != nil || found {
		t.Fatalf("replica.Get(a) after replicating an aborted txn = found=%v err=%v, want found=false", found, err)
	}
}
