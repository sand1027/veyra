package cdc

import (
	"context"
	"testing"

	"veyra/internal/engine/storage"
	"veyra/internal/engine/wal"
)

// writeEvent mimics what engine/collection's writeWithChangeEvent
// does: commit a data op and a change-log entry atomically, under the
// seq assigned to the transaction's begin record, returning that seq.
func writeEvent(t *testing.T, store *storage.Storage, evt Event) uint64 {
	t.Helper()
	prepared, err := Prepare(evt)
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	var seq uint64
	_, err = store.WriteTxnFunc(context.Background(), func(beginSeq uint64) []wal.TxnOp {
		seq = beginSeq
		dataKey := []byte("data/" + evt.DocumentID)
		return []wal.TxnOp{
			{Type: wal.RecordPut, Key: dataKey, Value: []byte("x")},
			prepared.Op(beginSeq),
		}
	})
	if err != nil {
		t.Fatalf("WriteTxnFunc() error: %v", err)
	}
	return seq
}

func openTestStorage(t *testing.T) *storage.Storage {
	t.Helper()
	s, err := storage.Open(context.Background(), t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestScan_ReplaysEventsInCommitOrder(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)

	var seqs []uint64
	for i, id := range []string{"a", "b", "c"} {
		seq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: id, CommitTimestamp: Now()})
		seqs = append(seqs, seq)
		_ = i
	}

	events, err := Scan(ctx, store, 0, "", 0)
	if err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if len(events) != 3 {
		t.Fatalf("Scan() returned %d events, want 3", len(events))
	}
	for i, evt := range events {
		if evt.Seq != seqs[i] {
			t.Errorf("events[%d].Seq = %d, want %d", i, evt.Seq, seqs[i])
		}
		if i > 0 && events[i-1].Seq >= evt.Seq {
			t.Errorf("events not in strictly increasing seq order at index %d", i)
		}
	}
	wantIDs := []string{"a", "b", "c"}
	for i, evt := range events {
		if evt.DocumentID != wantIDs[i] {
			t.Errorf("events[%d].DocumentID = %q, want %q", i, evt.DocumentID, wantIDs[i])
		}
	}
}

func TestScan_AfterSeqResumesWithoutReplayingAlreadySeenEvents(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)

	seq1 := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "a"})
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "b"})
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "c"})

	events, err := Scan(ctx, store, seq1, "", 0)
	if err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("Scan(afterSeq=seq1) returned %d events, want 2 (b and c)", len(events))
	}
	if events[0].DocumentID != "b" || events[1].DocumentID != "c" {
		t.Errorf("events = %v, want [b c]", []string{events[0].DocumentID, events[1].DocumentID})
	}
}

func TestScan_FiltersByCollection(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)

	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "u1"})
	writeEvent(t, store, Event{Collection: "orders", Op: OpInsert, DocumentID: "o1"})
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "u2"})

	events, err := Scan(ctx, store, 0, "users", 0)
	if err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("Scan(collection=users) returned %d events, want 2", len(events))
	}
	for _, evt := range events {
		if evt.Collection != "users" {
			t.Errorf("Scan(collection=users) returned an event for %q", evt.Collection)
		}
	}
}

func TestScan_RespectsLimit(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: id})
	}

	events, err := Scan(ctx, store, 0, "", 2)
	if err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("Scan(limit=2) returned %d events, want 2", len(events))
	}
	if events[0].DocumentID != "a" || events[1].DocumentID != "b" {
		t.Errorf("events = %v, want [a b]", []string{events[0].DocumentID, events[1].DocumentID})
	}
}

func TestScan_OnlyMutationsThatActuallyCommittedAreVisible(t *testing.T) {
	// A canceled context before the write is attempted must not
	// produce a change event — docs/CDC_AND_REPLICATION.md §3's "only
	// committed mutations are published" guarantee.
	ctx := context.Background()
	store := openTestStorage(t)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	prepared, err := Prepare(Event{Collection: "users", Op: OpInsert, DocumentID: "a"})
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	_, err = store.WriteTxnFunc(canceledCtx, func(beginSeq uint64) []wal.TxnOp {
		return []wal.TxnOp{{Type: wal.RecordPut, Key: []byte("data/a"), Value: []byte("x")}, prepared.Op(beginSeq)}
	})
	if err == nil {
		t.Fatal("WriteTxnFunc() with a canceled context: want error, got nil")
	}

	events, err := Scan(ctx, store, 0, "", 0)
	if err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("Scan() after a failed/uncommitted write returned %d events, want 0", len(events))
	}
}
