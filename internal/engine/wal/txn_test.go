package wal

import (
	"context"
	"os"
	"testing"
)

func TestAppendTxn_AllOpsShareCommitLSN(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	commitLSN, err := w.AppendTxn(ctx, []TxnOp{
		{Type: RecordPut, Key: []byte("a"), Value: []byte("1")},
		{Type: RecordPut, Key: []byte("b"), Value: []byte("2")},
		{Type: RecordDelete, Key: []byte("c")},
	})
	if err != nil {
		t.Fatalf("AppendTxn() error: %v", err)
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Error("expected no truncation for a cleanly committed transaction")
	}
	if len(records) != 3 {
		t.Fatalf("replayed %d records, want 3", len(records))
	}
	for _, r := range records {
		if r.LSN != commitLSN {
			t.Errorf("record %+v has LSN %d, want the commit LSN %d (every op in a transaction must share one seq)", r, r.LSN, commitLSN)
		}
	}
}

func TestAppendTxn_RejectsEmptyOps(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	if _, err := w.AppendTxn(ctx, nil); err == nil {
		t.Fatal("AppendTxn() succeeded with no ops, want error")
	}
}

func TestReplay_IncompleteTransactionDiscardedEntirely(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	// A plain, non-transactional write before the incomplete txn, to
	// confirm it survives regardless.
	if _, err := w.Append(ctx, RecordPut, []byte("before"), []byte("1")); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	// Manually append a TXN_BEGIN + one op, but never a TXN_COMMIT —
	// simulating a crash mid-transaction. We reach into the package's
	// own lower-level appendLocked via a second WAL-internal call
	// sequence by using unexported access (this test lives in package
	// wal, so it can).
	w.mu.Lock()
	txnID, err := w.appendLocked(0, RecordTxnBegin, nil, nil)
	if err != nil {
		w.mu.Unlock()
		t.Fatalf("appendLocked(begin) error: %v", err)
	}
	if _, err := w.appendLocked(txnID, RecordPut, []byte("orphan"), []byte("x")); err != nil {
		w.mu.Unlock()
		t.Fatalf("appendLocked(put) error: %v", err)
	}
	w.mu.Unlock()
	// No TXN_COMMIT ever written.
	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if !info.Truncated {
		t.Error("expected Truncated=true for a transaction left without a commit")
	}
	if len(records) != 1 || string(records[0].Key) != "before" {
		t.Fatalf("replayed %v, want only the pre-transaction 'before' record (the incomplete transaction's 'orphan' record must not appear)", records)
	}
}

func TestReplay_AbortedTransactionDiscarded(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	w.mu.Lock()
	txnID, err := w.appendLocked(0, RecordTxnBegin, nil, nil)
	if err != nil {
		w.mu.Unlock()
		t.Fatalf("appendLocked(begin) error: %v", err)
	}
	if _, err := w.appendLocked(txnID, RecordPut, []byte("rolledback"), []byte("x")); err != nil {
		w.mu.Unlock()
		t.Fatalf("appendLocked(put) error: %v", err)
	}
	if _, err := w.appendLocked(txnID, RecordTxnAbort, nil, nil); err != nil {
		w.mu.Unlock()
		t.Fatalf("appendLocked(abort) error: %v", err)
	}
	w.mu.Unlock()
	w.Close()

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Error("an explicit TXN_ABORT is a clean outcome, not a truncation")
	}
	if len(records) != 0 {
		t.Fatalf("replayed %v, want none (aborted transaction's op must not appear)", records)
	}
}

func TestReplay_TransactionSpanningSegmentBoundary(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	// Tiny segment size to force a rotation mid-transaction.
	w, err := Open(ctx, dir, Options{SegmentSize: 1})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	commitLSN, err := w.AppendTxn(ctx, []TxnOp{
		{Type: RecordPut, Key: []byte("a"), Value: []byte("1")},
		{Type: RecordPut, Key: []byte("b"), Value: []byte("2")},
	})
	if err != nil {
		t.Fatalf("AppendTxn() error: %v", err)
	}
	w.Close()

	segments, err := listSegments(dir)
	if err != nil {
		t.Fatalf("listSegments() error: %v", err)
	}
	if len(segments) < 2 {
		t.Skip("segment rotation did not split the transaction across segments on this run; nothing further to verify")
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Error("expected no truncation for a transaction that straddles a segment boundary but still commits cleanly")
	}
	if len(records) != 2 {
		t.Fatalf("replayed %d records, want 2", len(records))
	}
	for _, r := range records {
		if r.LSN != commitLSN {
			t.Errorf("record %+v LSN = %d, want commit LSN %d", r, r.LSN, commitLSN)
		}
	}
}

func TestAppendTxn_ConcurrentWithPlainAppend_NoInterleaving(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	done := make(chan error, 2)
	go func() {
		_, err := w.AppendTxn(ctx, []TxnOp{
			{Type: RecordPut, Key: []byte("txn-a"), Value: []byte("1")},
			{Type: RecordPut, Key: []byte("txn-b"), Value: []byte("2")},
		})
		done <- err
	}()
	go func() {
		_, err := w.Append(ctx, RecordPut, []byte("plain"), []byte("x"))
		done <- err
	}()
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("concurrent append error: %v", err)
		}
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Error("expected no truncation")
	}
	// Whatever interleaving happened at the WAL level, the transaction's
	// two ops must always end up with the SAME LSN as each other
	// (never split by the concurrent plain append landing between
	// them) — verify by finding them and comparing.
	var txnALSN, txnBLSN uint64
	for _, r := range records {
		switch string(r.Key) {
		case "txn-a":
			txnALSN = r.LSN
		case "txn-b":
			txnBLSN = r.LSN
		}
	}
	if txnALSN == 0 || txnBLSN == 0 {
		t.Fatalf("transaction records not found in replay: %v", records)
	}
	if txnALSN != txnBLSN {
		t.Errorf("transaction ops got different LSNs (%d vs %d) — a concurrent plain Append interleaved inside the transaction", txnALSN, txnBLSN)
	}
}

func TestOpen_RejectsOldFormatVersion(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	w.Close()

	segments, _ := listSegments(dir)
	path := segmentPath(dir, segments[0])
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteAt([]byte{1}, 0) // simulate an old version-1 segment header
	f.Close()

	if _, err := Open(ctx, dir, Options{}); err == nil {
		t.Fatal("Open() succeeded on a version-1 segment under the version-2 format, want error")
	}
}
