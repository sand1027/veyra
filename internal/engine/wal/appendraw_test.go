package wal

import (
	"context"
	"testing"
)

func TestAppendRaw_WritesRecordVerbatimAtItsOwnLSN(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	rec := Record{LSN: 1, Type: RecordPut, Key: []byte("a"), Value: []byte("1")}
	if err := w.AppendRaw(ctx, rec); err != nil {
		t.Fatalf("AppendRaw() error: %v", err)
	}
	if got := w.NextLSN(); got != 2 {
		t.Errorf("NextLSN() = %d, want 2", got)
	}

	records, _, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if len(records) != 1 || string(records[0].Key) != "a" || records[0].LSN != 1 {
		t.Fatalf("ReplayAll() = %+v, want [{LSN:1 Key:a}]", records)
	}
}

func TestAppendRaw_RejectsOutOfOrderLSN(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	// A fresh WAL expects LSN 1 first; skipping ahead must be rejected
	// rather than silently creating a gap no replay could ever cross.
	if err := w.AppendRaw(ctx, Record{LSN: 5, Type: RecordPut, Key: []byte("a"), Value: []byte("1")}); err == nil {
		t.Fatal("AppendRaw() with LSN 5 on a fresh WAL: want error, got nil")
	}
	if got := w.NextLSN(); got != 1 {
		t.Errorf("NextLSN() after a rejected AppendRaw = %d, want unchanged 1", got)
	}
}

func TestAppendRaw_CanReplicateATransactionsRawFraming(t *testing.T) {
	// Simulates a replica applying a primary's exact record sequence
	// for a multi-op transaction, framing included — AppendRaw itself
	// doesn't interpret TXN_BEGIN/COMMIT, it just writes whatever
	// Record it's given at the next LSN; interpretation is Applier's
	// job (see applier_test.go), kept deliberately separate.
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	records := []Record{
		{LSN: 1, Type: RecordTxnBegin},
		{LSN: 2, Type: RecordPut, TxnID: 1, Key: []byte("a"), Value: []byte("1")},
		{LSN: 3, Type: RecordPut, TxnID: 1, Key: []byte("b"), Value: []byte("2")},
		{LSN: 4, Type: RecordTxnCommit, TxnID: 1},
	}
	for _, rec := range records {
		if err := w.AppendRaw(ctx, rec); err != nil {
			t.Fatalf("AppendRaw(%+v) error: %v", rec, err)
		}
	}

	replayed, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Fatal("ReplayAll() reported Truncated=true, want a clean, fully committed transaction")
	}
	if len(replayed) != 2 {
		t.Fatalf("ReplayAll() returned %d records, want 2 (a and b, both at the commit's LSN)", len(replayed))
	}
	for _, rec := range replayed {
		if rec.LSN != 4 {
			t.Errorf("replayed record %q has LSN %d, want 4 (the shared commit LSN)", rec.Key, rec.LSN)
		}
	}
}
