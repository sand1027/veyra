package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestPutGetDelete_Basic(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	if err := s.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	val, found, err := s.Get(ctx, []byte("a"))
	if err != nil || !found {
		t.Fatalf("Get() = found=%v err=%v", found, err)
	}
	if string(val) != "1" {
		t.Errorf("Get() = %q, want 1", val)
	}

	if err := s.Delete(ctx, []byte("a")); err != nil {
		t.Fatalf("Delete() error: %v", err)
	}
	_, found, err = s.Get(ctx, []byte("a"))
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if found {
		t.Error("Get() found a deleted key")
	}

	if _, found, _ := s.Get(ctx, []byte("missing")); found {
		t.Error("Get() found a key that was never written")
	}
}

func TestFlush_DataReadableAfterFlush(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// Tiny threshold so a handful of writes trigger a real flush.
	s, err := Open(ctx, dir, Options{MemtableThreshold: 200})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	for i := 0; i < 50; i++ {
		key := fmt.Sprintf("key-%03d", i)
		val := fmt.Sprintf("value-%03d-padding-to-exceed-threshold", i)
		if err := s.Put(ctx, []byte(key), []byte(val)); err != nil {
			t.Fatalf("Put() %d error: %v", i, err)
		}
	}

	waitForCondition(t, 5*time.Second, func() bool {
		return s.Stats().TableCount > 0
	}, "expected at least one flushed SSTable")

	for i := 0; i < 50; i++ {
		key := fmt.Sprintf("key-%03d", i)
		wantVal := fmt.Sprintf("value-%03d-padding-to-exceed-threshold", i)
		val, found, err := s.Get(ctx, []byte(key))
		if err != nil || !found {
			t.Fatalf("Get(%s) = found=%v err=%v", key, found, err)
		}
		if string(val) != wantVal {
			t.Errorf("Get(%s) = %q, want %q", key, val, wantVal)
		}
	}
	if bgErr := s.LastBackgroundError(); bgErr != nil {
		t.Fatalf("unexpected background error: %v", bgErr)
	}
}

func TestRecovery_AfterCleanRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	s1, err := Open(ctx, dir, Options{MemtableThreshold: 300})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	for i := 0; i < 100; i++ {
		key := fmt.Sprintf("key-%03d", i)
		val := fmt.Sprintf("value-%03d", i)
		if err := s1.Put(ctx, []byte(key), []byte(val)); err != nil {
			t.Fatalf("Put() %d error: %v", i, err)
		}
	}
	// Delete a few, to verify tombstones survive restart too.
	for i := 0; i < 10; i++ {
		if err := s1.Delete(ctx, []byte(fmt.Sprintf("key-%03d", i))); err != nil {
			t.Fatalf("Delete() %d error: %v", i, err)
		}
	}
	waitForCondition(t, 5*time.Second, func() bool { return s1.Stats().TableCount > 0 }, "expected a flush before restart")
	if err := s1.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s2, err := Open(ctx, dir, Options{MemtableThreshold: 300})
	if err != nil {
		t.Fatalf("reopening after clean restart: %v", err)
	}
	defer s2.Close()

	for i := 0; i < 100; i++ {
		key := fmt.Sprintf("key-%03d", i)
		val, found, err := s2.Get(ctx, []byte(key))
		if err != nil {
			t.Fatalf("Get(%s) error: %v", key, err)
		}
		if i < 10 {
			if found {
				t.Errorf("Get(%s) found a deleted key after restart", key)
			}
			continue
		}
		if !found {
			t.Fatalf("Get(%s) not found after restart", key)
		}
		if want := fmt.Sprintf("value-%03d", i); string(val) != want {
			t.Errorf("Get(%s) = %q, want %q", key, val, want)
		}
	}
}

func TestRecovery_ReplaysUnflushedWALOnRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Large threshold: nothing flushes, everything stays in the WAL +
	// active memtable only, exercising the "replay unflushed WAL"
	// recovery path specifically (as opposed to the "read from
	// SSTables" path exercised above).
	s1, err := Open(ctx, dir, Options{MemtableThreshold: DefaultMemtableThreshold})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	for i := 0; i < 20; i++ {
		if err := s1.Put(ctx, []byte(fmt.Sprintf("k%d", i)), []byte(fmt.Sprintf("v%d", i))); err != nil {
			t.Fatalf("Put() error: %v", err)
		}
	}
	if s1.Stats().TableCount != 0 {
		t.Fatalf("expected no flush yet, got %d tables", s1.Stats().TableCount)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s2, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	defer s2.Close()

	for i := 0; i < 20; i++ {
		val, found, err := s2.Get(ctx, []byte(fmt.Sprintf("k%d", i)))
		if err != nil || !found {
			t.Fatalf("Get(k%d) = found=%v err=%v", i, found, err)
		}
		if want := fmt.Sprintf("v%d", i); string(val) != want {
			t.Errorf("Get(k%d) = %q, want %q", i, val, want)
		}
	}
}

func TestCompaction_MergesTablesAndPreservesLatestData(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, Options{MemtableThreshold: 150, L0CompactionThreshold: 3})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	// Overwrite the same set of keys repeatedly across many flush
	// generations, so compaction has real multi-version data to
	// collapse, not just disjoint keys.
	const keys = 10
	const generations = 8
	for g := 0; g < generations; g++ {
		for i := 0; i < keys; i++ {
			key := fmt.Sprintf("key-%02d", i)
			val := fmt.Sprintf("gen-%d-val-padding-bytes-to-force-flush", g)
			if err := s.Put(ctx, []byte(key), []byte(val)); err != nil {
				t.Fatalf("Put() error: %v", err)
			}
		}
	}

	waitForCondition(t, 10*time.Second, func() bool {
		st := s.Stats()
		return st.TableCount > 0 && st.TableCount < generations // compaction must have reduced table count at some point
	}, "expected compaction to reduce table count below the number of flush generations")

	for i := 0; i < keys; i++ {
		key := fmt.Sprintf("key-%02d", i)
		val, found, err := s.Get(ctx, []byte(key))
		if err != nil || !found {
			t.Fatalf("Get(%s) = found=%v err=%v", key, found, err)
		}
		want := fmt.Sprintf("gen-%d-val-padding-bytes-to-force-flush", generations-1)
		if string(val) != want {
			t.Errorf("Get(%s) = %q, want %q (latest generation)", key, val, want)
		}
	}
	if bgErr := s.LastBackgroundError(); bgErr != nil {
		t.Fatalf("unexpected background error: %v", bgErr)
	}
}

func TestCompaction_DropsTombstonedKeys(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, Options{MemtableThreshold: 100, L0CompactionThreshold: 2})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	if err := s.Put(ctx, []byte("a"), []byte("1-padding-bytes-to-force-a-flush-boundary")); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, []byte("b"), []byte("2-padding-bytes-to-force-a-flush-boundary")); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, []byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, []byte("c"), []byte("3-padding-bytes-to-force-a-flush-boundary")); err != nil {
		t.Fatal(err)
	}

	waitForCondition(t, 10*time.Second, func() bool {
		return s.Stats().TableCount > 0
	}, "expected flush/compaction activity")
	// Give any in-flight compaction a moment to finish settling.
	time.Sleep(200 * time.Millisecond)

	if _, found, _ := s.Get(ctx, []byte("a")); found {
		t.Error("deleted key 'a' is still visible after flush/compaction")
	}
	if _, found, _ := s.Get(ctx, []byte("b")); !found {
		t.Error("key 'b' should still be visible")
	}
}

func TestConcurrentPutGet_UnderRace(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, Options{MemtableThreshold: 500})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	const writers = 10
	const keysPerWriter = 100

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < keysPerWriter; i++ {
				key := fmt.Sprintf("w%d-k%d", w, i)
				val := fmt.Sprintf("v%d-%d", w, i)
				if err := s.Put(ctx, []byte(key), []byte(val)); err != nil {
					t.Errorf("Put() error: %v", err)
				}
			}
		}(w)
	}
	// Concurrent readers racing with the writers.
	stop := make(chan struct{})
	var readerWG sync.WaitGroup
	for r := 0; r < 4; r++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
					s.Get(ctx, []byte("w0-k0"))
				}
			}
		}()
	}

	wg.Wait()
	close(stop)
	readerWG.Wait()

	for w := 0; w < writers; w++ {
		for i := 0; i < keysPerWriter; i++ {
			key := fmt.Sprintf("w%d-k%d", w, i)
			want := fmt.Sprintf("v%d-%d", w, i)
			val, found, err := s.Get(ctx, []byte(key))
			if err != nil || !found {
				t.Fatalf("Get(%s) = found=%v err=%v", key, found, err)
			}
			if string(val) != want {
				t.Errorf("Get(%s) = %q, want %q", key, val, want)
			}
		}
	}
}

func TestOpen_DetectsCorruptedSSTableFile(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, Options{MemtableThreshold: 50})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	for i := 0; i < 20; i++ {
		if err := s.Put(ctx, []byte(fmt.Sprintf("k%d", i)), []byte(fmt.Sprintf("v%d-padding", i))); err != nil {
			t.Fatal(err)
		}
	}
	waitForCondition(t, 5*time.Second, func() bool { return s.Stats().TableCount > 0 }, "expected a flush")
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// Corrupt the (only) SSTable file on disk.
	sstDir := filepath.Join(dir, "sst")
	entries, err := os.ReadDir(sstDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected at least one sstable file, got entries=%v err=%v", entries, err)
	}
	path := filepath.Join(sstDir, entries[0].Name())
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1)
	f.ReadAt(buf, 10)
	buf[0] ^= 0xFF
	f.WriteAt(buf, 10)
	f.Close()

	if _, err := Open(ctx, dir, Options{}); err == nil {
		t.Fatal("Open() succeeded despite a corrupted SSTable file, want a clear error")
	}
}

func TestOpen_SurvivesCorruptedWALTail(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	// Large threshold so nothing flushes; all data stays in the WAL.
	s, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	for i := 0; i < 5; i++ {
		if err := s.Put(ctx, []byte(fmt.Sprintf("k%d", i)), []byte(fmt.Sprintf("v%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	// Simulate a crash mid-write: append a garbage, incomplete record
	// tail directly to the WAL segment file.
	walDir := filepath.Join(dir, "wal")
	entries, err := os.ReadDir(walDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected a WAL segment, got entries=%v err=%v", entries, err)
	}
	segPath := filepath.Join(walDir, entries[0].Name())
	f, err := os.OpenFile(segPath, os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte{0, 0, 0, 0, 0, 0, 0, 9, 0xFF, 0xFF, 0xFF})
	f.Close()

	s2, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() with a torn WAL tail returned an error, want recovery: %v", err)
	}
	defer s2.Close()

	for i := 0; i < 5; i++ {
		val, found, err := s2.Get(ctx, []byte(fmt.Sprintf("k%d", i)))
		if err != nil || !found {
			t.Fatalf("Get(k%d) after torn-tail recovery = found=%v err=%v", i, found, err)
		}
		if want := fmt.Sprintf("v%d", i); string(val) != want {
			t.Errorf("Get(k%d) = %q, want %q", i, val, want)
		}
	}

	// Storage must remain usable after recovery.
	if err := s2.Put(ctx, []byte("new"), []byte("ok")); err != nil {
		t.Fatalf("Put() after recovery error: %v", err)
	}
}

func TestScanner_ReturnsLatestNonTombstonedEntriesInOrder(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, dir, Options{MemtableThreshold: 100})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	s.Put(ctx, []byte("c"), []byte("c1-padding-bytes-here"))
	s.Put(ctx, []byte("a"), []byte("a1-padding-bytes-here"))
	s.Put(ctx, []byte("b"), []byte("b1-padding-bytes-here"))
	s.Put(ctx, []byte("a"), []byte("a2-padding-bytes-here")) // overwrite
	s.Delete(ctx, []byte("b"))

	waitForCondition(t, 5*time.Second, func() bool { return true }, "") // allow any async flush to settle if triggered

	scanner, err := s.NewScanner(ctx)
	if err != nil {
		t.Fatalf("NewScanner() error: %v", err)
	}

	var got []string
	for scanner.Next() {
		got = append(got, fmt.Sprintf("%s=%s", scanner.Entry().Key, scanner.Entry().Value))
	}
	want := []string{"a=a2-padding-bytes-here", "c=c1-padding-bytes-here"}
	if len(got) != len(want) {
		t.Fatalf("Scanner produced %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func waitForCondition(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cond() {
		t.Fatalf("condition not met within %s: %s", timeout, msg)
	}
}
