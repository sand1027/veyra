package wal

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAppend_And_Replay_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	type op struct {
		typ RecordType
		key string
		val string
	}
	ops := []op{
		{RecordPut, "a", "1"},
		{RecordPut, "b", "2"},
		{RecordDelete, "a", ""},
		{RecordPut, "c", "3"},
	}

	var lsns []uint64
	for _, o := range ops {
		var val []byte
		if o.typ == RecordPut {
			val = []byte(o.val)
		}
		lsn, err := w.Append(ctx, o.typ, []byte(o.key), val)
		if err != nil {
			t.Fatalf("Append() error: %v", err)
		}
		lsns = append(lsns, lsn)
	}
	for i := 1; i < len(lsns); i++ {
		if lsns[i] != lsns[i-1]+1 {
			t.Fatalf("LSNs not sequential: %v", lsns)
		}
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Error("expected no truncation for a cleanly closed WAL")
	}
	if len(records) != len(ops) {
		t.Fatalf("replayed %d records, want %d", len(records), len(ops))
	}
	for i, rec := range records {
		if rec.Type != ops[i].typ {
			t.Errorf("record %d type = %v, want %v", i, rec.Type, ops[i].typ)
		}
		if string(rec.Key) != ops[i].key {
			t.Errorf("record %d key = %q, want %q", i, rec.Key, ops[i].key)
		}
		if ops[i].typ == RecordPut && string(rec.Value) != ops[i].val {
			t.Errorf("record %d value = %q, want %q", i, rec.Value, ops[i].val)
		}
	}
	if info.LastLSN != lsns[len(lsns)-1] {
		t.Errorf("LastLSN = %d, want %d", info.LastLSN, lsns[len(lsns)-1])
	}
}

func TestAppend_RejectsEmptyKey(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	if _, err := w.Append(ctx, RecordPut, nil, []byte("v")); err == nil {
		t.Fatal("Append() succeeded with an empty key, want error")
	}
}

func TestOpen_ReopenAfterCleanClose_ContinuesLSNSequence(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	w1, _ := Open(ctx, dir, Options{})
	lsn1, _ := w1.Append(ctx, RecordPut, []byte("a"), []byte("1"))
	w1.Close()

	w2, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("reopening WAL error: %v", err)
	}
	defer w2.Close()

	if got := w2.NextLSN(); got != lsn1+1 {
		t.Errorf("NextLSN() after reopen = %d, want %d", got, lsn1+1)
	}
	lsn2, err := w2.Append(ctx, RecordPut, []byte("b"), []byte("2"))
	if err != nil {
		t.Fatalf("Append() after reopen error: %v", err)
	}
	if lsn2 != lsn1+1 {
		t.Errorf("lsn2 = %d, want %d", lsn2, lsn1+1)
	}
}

func TestSegmentRotation(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	// A tiny segment size forces rotation after just a couple of records.
	w, err := Open(ctx, dir, Options{SegmentSize: 40})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}

	for i := 0; i < 20; i++ {
		if _, err := w.Append(ctx, RecordPut, []byte("key"), []byte("value-that-is-not-tiny")); err != nil {
			t.Fatalf("Append() %d error: %v", i, err)
		}
	}
	w.Close()

	segments, err := listSegments(dir)
	if err != nil {
		t.Fatalf("listSegments() error: %v", err)
	}
	if len(segments) < 2 {
		t.Fatalf("expected rotation to produce multiple segments, got %d", len(segments))
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() error: %v", err)
	}
	if info.Truncated {
		t.Error("expected no truncation across cleanly rotated segments")
	}
	if len(records) != 20 {
		t.Fatalf("replayed %d records across segments, want 20", len(records))
	}
	for i := 1; i < len(records); i++ {
		if records[i].LSN != records[i-1].LSN+1 {
			t.Fatalf("LSNs not sequential across segment boundary: %d then %d", records[i-1].LSN, records[i].LSN)
		}
	}
}

func TestReplay_DetectsChecksumCorruption(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	w, _ := Open(ctx, dir, Options{})
	w.Append(ctx, RecordPut, []byte("a"), []byte("1"))
	w.Append(ctx, RecordPut, []byte("b"), []byte("2"))
	w.Append(ctx, RecordPut, []byte("c"), []byte("3"))
	w.Close()

	segments, _ := listSegments(dir)
	path := segmentPath(dir, segments[0])
	corruptByteAtOffset(t, path, 30) // flip a byte inside the second record's header/body region

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() returned an error instead of a truncated result: %v", err)
	}
	if !info.Truncated {
		t.Fatal("expected Truncated=true after corrupting a record")
	}
	if len(records) == 0 {
		t.Fatal("expected at least the first, uncorrupted record to replay")
	}
	// Every record that *did* replay must be genuinely valid (checksums
	// passed) — replay must not skip over the corrupted record and
	// resume with later, possibly-also-untrustworthy data.
	if len(records) >= 3 {
		t.Fatalf("expected replay to stop at or before the corrupted record, got %d records", len(records))
	}
}

func TestOpen_TruncatesTornTailAndAllowsFurtherAppends(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()

	w, _ := Open(ctx, dir, Options{})
	w.Append(ctx, RecordPut, []byte("a"), []byte("1"))
	lsn2, _ := w.Append(ctx, RecordPut, []byte("b"), []byte("2"))
	w.Close()

	segments, _ := listSegments(dir)
	path := segmentPath(dir, segments[0])

	// Simulate a crash mid-write: append a few garbage bytes that look
	// like the start of a third record's header but never complete.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("opening segment for tampering: %v", err)
	}
	if _, err := f.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x03, 0xFF, 0xFF}); err != nil {
		t.Fatalf("writing torn tail: %v", err)
	}
	f.Close()

	sizeBeforeReopen, _ := fileSize(path)

	w2, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() with a torn tail returned an error, want recovery: %v", err)
	}
	defer w2.Close()

	sizeAfterReopen, _ := fileSize(path)
	if sizeAfterReopen >= sizeBeforeReopen {
		t.Errorf("expected Open() to truncate the torn tail (shrink the file); before=%d after=%d", sizeBeforeReopen, sizeAfterReopen)
	}

	if got := w2.NextLSN(); got != lsn2+1 {
		t.Errorf("NextLSN() after torn-tail recovery = %d, want %d", got, lsn2+1)
	}

	lsn3, err := w2.Append(ctx, RecordPut, []byte("c"), []byte("3"))
	if err != nil {
		t.Fatalf("Append() after recovery error: %v", err)
	}
	if lsn3 != lsn2+1 {
		t.Errorf("lsn3 = %d, want %d", lsn3, lsn2+1)
	}

	records, info, err := ReplayAll(ctx, dir)
	if err != nil {
		t.Fatalf("ReplayAll() after recovery error: %v", err)
	}
	if info.Truncated {
		t.Error("expected no truncation reported after the torn tail was already cleaned up by Open()")
	}
	if len(records) != 3 {
		t.Fatalf("replayed %d records after recovery, want 3", len(records))
	}
}

func TestAppend_ConcurrentCallersProduceUniqueSequentialLSNs(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	const goroutines = 20
	const perGoroutine = 50

	var wg sync.WaitGroup
	lsnCh := make(chan uint64, goroutines*perGoroutine)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < perGoroutine; i++ {
				lsn, err := w.Append(ctx, RecordPut, []byte("k"), []byte("v"))
				if err != nil {
					t.Errorf("Append() error: %v", err)
					return
				}
				lsnCh <- lsn
			}
		}(g)
	}
	wg.Wait()
	close(lsnCh)

	seen := make(map[uint64]bool)
	for lsn := range lsnCh {
		if seen[lsn] {
			t.Fatalf("duplicate LSN %d issued under concurrent Append", lsn)
		}
		seen[lsn] = true
	}
	if len(seen) != goroutines*perGoroutine {
		t.Fatalf("got %d unique LSNs, want %d", len(seen), goroutines*perGoroutine)
	}
}

func corruptByteAtOffset(t *testing.T, path string, offset int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("opening file to corrupt: %v", err)
	}
	defer f.Close()

	buf := make([]byte, 1)
	if _, err := f.ReadAt(buf, offset); err != nil {
		t.Fatalf("reading byte to corrupt: %v", err)
	}
	buf[0] ^= 0xFF
	if _, err := f.WriteAt(buf, offset); err != nil {
		t.Fatalf("writing corrupted byte: %v", err)
	}
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func TestListSegments_IgnoresUnrelatedFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	w, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer w.Close()

	segments, err := listSegments(dir)
	if err != nil {
		t.Fatalf("listSegments() error: %v", err)
	}
	if len(segments) != 1 {
		t.Fatalf("listSegments() = %v, want exactly 1 (the unrelated file must be ignored)", segments)
	}
}
