package wal

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestReadRaw_ReturnsEveryRecordIncludingTxnFraming(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	if _, err := w.Append(ctx, RecordPut, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Append() error: %v", err)
	}
	if _, err := w.AppendTxn(ctx, []TxnOp{
		{Type: RecordPut, Key: []byte("b"), Value: []byte("2")},
		{Type: RecordPut, Key: []byte("c"), Value: []byte("3")},
	}); err != nil {
		t.Fatalf("AppendTxn() error: %v", err)
	}

	records, err := ReadRaw(ctx, dir, 0)
	if err != nil {
		t.Fatalf("ReadRaw() error: %v", err)
	}
	// Append(1) + TXN_BEGIN + 2 ops + TXN_COMMIT = 5 records, unlike
	// Replay which would collapse the transaction into 2.
	if len(records) != 5 {
		t.Fatalf("ReadRaw() returned %d records, want 5 (including TXN_BEGIN/COMMIT framing)", len(records))
	}
	wantTypes := []RecordType{RecordPut, RecordTxnBegin, RecordPut, RecordPut, RecordTxnCommit}
	for i, rec := range records {
		if rec.Type != wantTypes[i] {
			t.Errorf("records[%d].Type = %v, want %v", i, rec.Type, wantTypes[i])
		}
		if i > 0 && records[i-1].LSN >= rec.LSN {
			t.Errorf("records not strictly increasing in LSN at index %d", i)
		}
	}
}

func TestReadRaw_AfterLSNResumesPartway(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	lsn1, err := w.Append(ctx, RecordPut, []byte("a"), []byte("1"))
	if err != nil {
		t.Fatalf("Append() error: %v", err)
	}
	if _, err := w.Append(ctx, RecordPut, []byte("b"), []byte("2")); err != nil {
		t.Fatalf("Append() error: %v", err)
	}

	records, err := ReadRaw(ctx, dir, lsn1)
	if err != nil {
		t.Fatalf("ReadRaw() error: %v", err)
	}
	if len(records) != 1 || string(records[0].Key) != "b" {
		t.Fatalf("ReadRaw(afterLSN=%d) = %+v, want just the b record", lsn1, records)
	}
}

func TestReadRaw_EmptyWAL_ReturnsNoRecordsNoError(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	records, err := ReadRaw(ctx, dir, 0)
	if err != nil {
		t.Fatalf("ReadRaw() error: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("ReadRaw() on an empty WAL returned %d records, want 0", len(records))
	}
}

func TestReadRaw_ReturnsErrResyncRequired_WhenEarlyHistoryIsGone(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{SegmentSize: 1}) // force a new segment per record
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	var lsns []uint64
	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}, {"c", "3"}, {"d", "4"}} {
		lsn, err := w.Append(ctx, RecordPut, []byte(kv.k), []byte(kv.v))
		if err != nil {
			t.Fatalf("Append() error: %v", err)
		}
		lsns = append(lsns, lsn)
	}
	w.Close()

	// Simulate real WAL retention/GC: it can only ever remove a
	// contiguous PREFIX of the oldest segments (newer segments can
	// never be reclaimed before older ones, since the flush checkpoint
	// they depend on only ever advances forward) — so remove segments
	// 1 and 2 (holding a and b) entirely, leaving 3 and 4 (c, d). A
	// replica checkpointed at lsns[0] (it has only seen "a") would
	// next want "b" — which is now gone, a real gap, unlike resuming
	// from the newest-removed record's own seq (see the companion test
	// below).
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error: %v", err)
	}
	var segmentFiles []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) == segmentFileExt {
			segmentFiles = append(segmentFiles, e.Name())
		}
	}
	sort.Strings(segmentFiles)
	if len(segmentFiles) != 4 {
		t.Fatalf("got %d segment files, want 4 (one per record, SegmentSize=1 forces rotation)", len(segmentFiles))
	}
	for _, name := range segmentFiles[0:2] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatalf("Remove(%s) error: %v", name, err)
		}
	}

	if _, err := ReadRaw(ctx, dir, lsns[0]); err != ErrResyncRequired {
		t.Fatalf("ReadRaw() after removing a prefix past the checkpoint: error = %v, want ErrResyncRequired", err)
	}
}

func TestReadRaw_ResumingFromTheLastRetainedRecordIsNotResyncRequired(t *testing.T) {
	// Mirrors cdc's isCheckpointTooOld boundary case: a checkpoint at
	// exactly the newest-removed record's own seq has no gap — the
	// very next record is still present — so it must NOT trigger
	// ErrResyncRequired, even though an earlier segment was removed.
	ctx := context.Background()
	dir := t.TempDir()
	w, err := Open(ctx, dir, Options{SegmentSize: 1})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	var lsns []uint64
	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}} {
		lsn, err := w.Append(ctx, RecordPut, []byte(kv.k), []byte(kv.v))
		if err != nil {
			t.Fatalf("Append() error: %v", err)
		}
		lsns = append(lsns, lsn)
	}
	w.Close()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir() error: %v", err)
	}
	var segmentFiles []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) == segmentFileExt {
			segmentFiles = append(segmentFiles, e.Name())
		}
	}
	sort.Strings(segmentFiles)
	if err := os.Remove(filepath.Join(dir, segmentFiles[0])); err != nil {
		t.Fatalf("Remove() error: %v", err)
	}

	records, err := ReadRaw(ctx, dir, lsns[0])
	if err != nil {
		t.Fatalf("ReadRaw(afterLSN=%d) error = %v, want nil", lsns[0], err)
	}
	if len(records) != 1 || string(records[0].Key) != "b" {
		t.Fatalf("ReadRaw(afterLSN=%d) = %+v, want just the b record", lsns[0], records)
	}
}
