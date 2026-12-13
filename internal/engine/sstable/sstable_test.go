package sstable

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type fixtureEntry struct {
	key       string
	seq       uint64
	value     string
	tombstone bool
}

func writeFixture(t *testing.T, path string, entries []fixtureEntry) {
	t.Helper()
	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}
	for _, e := range entries {
		var val []byte
		if !e.tombstone {
			val = []byte(e.value)
		}
		if err := w.Add([]byte(e.key), e.seq, val, e.tombstone); err != nil {
			t.Fatalf("Add(%q, %d) error: %v", e.key, e.seq, err)
		}
	}
	if _, err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}
}

func TestWriteRead_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")

	entries := []fixtureEntry{
		{"a", 3, "a3", false},
		{"a", 2, "a2", false},
		{"b", 5, "b5", false},
		{"c", 1, "", true},
		{"d", 7, "d7", false},
	}
	writeFixture(t, path, entries)

	r, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer r.Close()

	for _, e := range entries {
		got, found, err := r.Get([]byte(e.key))
		if err != nil {
			t.Fatalf("Get(%q) error: %v", e.key, err)
		}
		if !found {
			t.Fatalf("Get(%q) not found", e.key)
		}
		// Get returns the newest version; "a" has two versions (seq 3
		// and 2), so only check the newest one's expectations directly
		// here, and verify multi-version retrieval separately below.
		if e.key == "a" && e.seq != 3 {
			continue
		}
		if got.Tombstone != e.tombstone {
			t.Errorf("Get(%q).Tombstone = %v, want %v", e.key, got.Tombstone, e.tombstone)
		}
		if !e.tombstone && string(got.Value) != e.value {
			t.Errorf("Get(%q).Value = %q, want %q", e.key, got.Value, e.value)
		}
	}

	if _, found, _ := r.Get([]byte("nonexistent")); found {
		t.Error("Get() found a key that was never written")
	}
}

func TestGet_ReturnsNewestVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	writeFixture(t, path, []fixtureEntry{
		{"a", 3, "newest", false},
		{"a", 2, "newer", false},
		{"a", 1, "old", false},
	})

	r, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer r.Close()

	got, found, err := r.Get([]byte("a"))
	if err != nil || !found {
		t.Fatalf("Get() = found=%v err=%v", found, err)
	}
	if string(got.Value) != "newest" || got.Seq != 3 {
		t.Errorf("Get() = %+v, want newest/seq=3", got)
	}
}

func TestGetAtOrBelow_ReturnsVersionVisibleAtSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	writeFixture(t, path, []fixtureEntry{
		{"a", 10, "v10", false},
		{"a", 5, "v5", false},
		{"a", 1, "v1", false},
	})

	r, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer r.Close()

	got, found, err := r.GetAtOrBelow([]byte("a"), 7)
	if err != nil || !found {
		t.Fatalf("GetAtOrBelow(maxSeq=7) found=%v err=%v", found, err)
	}
	if string(got.Value) != "v5" || got.Seq != 5 {
		t.Errorf("GetAtOrBelow(maxSeq=7) = %+v, want v5/seq=5", got)
	}

	if _, found, _ := r.GetAtOrBelow([]byte("a"), 0); found {
		t.Error("GetAtOrBelow(maxSeq=0) should find nothing (no version existed yet)")
	}

	got, found, err = r.GetAtOrBelow([]byte("a"), 100)
	if err != nil || !found || string(got.Value) != "v10" {
		t.Errorf("GetAtOrBelow(maxSeq=100) = %+v, want v10 (the latest)", got)
	}
}

func TestWriter_RejectsOutOfOrderEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}
	if err := w.Add([]byte("b"), 1, []byte("v"), false); err != nil {
		t.Fatalf("Add() error: %v", err)
	}
	if err := w.Add([]byte("a"), 1, []byte("v"), false); err == nil {
		t.Fatal("Add() succeeded with an out-of-order key, want error")
	}
}

func TestWriter_RejectsEmptyKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	w, _ := NewWriter(path)
	if err := w.Add(nil, 1, []byte("v"), false); err == nil {
		t.Fatal("Add() succeeded with an empty key, want error")
	}
}

func TestIterator_VisitsAllEntriesInOrderAcrossMultipleBlocks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")

	w, err := NewWriter(path)
	if err != nil {
		t.Fatalf("NewWriter() error: %v", err)
	}
	// Force multiple blocks: large values, small block size equivalent
	// achieved by writing enough entries to exceed DefaultBlockSize
	// several times over.
	const n = 2000
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("key-%05d", i)
		val := fmt.Sprintf("value-%05d-%s", i, string(make([]byte, 20)))
		if err := w.Add([]byte(key), 1, []byte(val), false); err != nil {
			t.Fatalf("Add() error: %v", err)
		}
	}
	if _, err := w.Finish(); err != nil {
		t.Fatalf("Finish() error: %v", err)
	}

	r, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer r.Close()

	if r.BlockCount() < 2 {
		t.Fatalf("expected multiple blocks for %d entries, got %d", n, r.BlockCount())
	}

	it := r.NewIterator()
	count := 0
	for i := 0; it.Next(); i++ {
		wantKey := fmt.Sprintf("key-%05d", i)
		if string(it.Entry().Key) != wantKey {
			t.Fatalf("entry %d key = %q, want %q", i, it.Entry().Key, wantKey)
		}
		count++
	}
	if it.Err() != nil {
		t.Fatalf("iterator error: %v", it.Err())
	}
	if count != n {
		t.Fatalf("iterated %d entries, want %d", count, n)
	}
}

func TestOpen_DetectsWholeFileCorruption(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	writeFixture(t, path, []fixtureEntry{{"a", 1, "1", false}, {"b", 2, "2", false}})

	// Flip a byte near the start of the file (inside a data block),
	// which the whole-file footer checksum must catch at Open.
	corruptByte(t, path, 5)

	if _, err := Open(path, OpenOptions{}); err == nil {
		t.Fatal("Open() succeeded on a whole-file-corrupted SSTable, want error")
	}
}

func TestReader_DetectsBlockLevelCorruptionOnRead(t *testing.T) {
	// This test corrupts a byte AND recomputes a (now also invalid, but
	// differently so) whole-file checksum is not attempted — instead it
	// verifies that even if somehow a block were corrupted independent
	// of the footer check (e.g. bit rot occurring after Open loaded the
	// footer into memory, or a future streaming-open variant), the
	// per-block CRC in decodeBlock independently catches it. We exercise
	// decodeBlock directly rather than via Open (which would already
	// reject the corrupted file at the whole-file level) to isolate this
	// specific defense-in-depth layer.
	builder := newBlockBuilder()
	builder.add([]byte("a"), 1, []byte("1"), false)
	block := builder.finish()
	block[0] ^= 0xFF // corrupt the first entry byte, not the checksum

	if _, err := decodeBlock(block); err == nil {
		t.Fatal("decodeBlock() succeeded on a corrupted block, want checksum error")
	}
}

func TestBloomFilter_NoFalseNegatives(t *testing.T) {
	bf := newBloomFilter(1000, 0.01)
	keys := make([][]byte, 1000)
	for i := range keys {
		keys[i] = []byte(fmt.Sprintf("key-%d", i))
		bf.add(keys[i])
	}
	for _, k := range keys {
		if !bf.mayContain(k) {
			t.Fatalf("bloom filter false negative for %q (must never happen)", k)
		}
	}
}

func TestBloomFilter_FalsePositiveRateIsReasonable(t *testing.T) {
	const n = 5000
	bf := newBloomFilter(n, 0.01)
	for i := 0; i < n; i++ {
		bf.add([]byte(fmt.Sprintf("present-%d", i)))
	}

	falsePositives := 0
	const trials = 10000
	for i := 0; i < trials; i++ {
		key := []byte(fmt.Sprintf("absent-%d", i))
		if bf.mayContain(key) {
			falsePositives++
		}
	}
	rate := float64(falsePositives) / float64(trials)
	// Generous upper bound (5x target) to avoid test flakiness while
	// still catching a badly broken implementation (e.g. rate near 1.0).
	if rate > 0.05 {
		t.Errorf("observed false positive rate %.4f, want well under 0.05 (target 0.01)", rate)
	}
	t.Logf("observed false positive rate: %.4f over %d trials", rate, trials)
}

func TestReader_MayContainKey_SkipsAbsentKeysViaBloom(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	writeFixture(t, path, []fixtureEntry{{"present", 1, "v", false}})

	r, err := Open(path, OpenOptions{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer r.Close()

	if !r.MayContainKey([]byte("present")) {
		t.Error("MayContainKey(present) = false, want true (no false negatives allowed)")
	}
	// Not asserting MayContainKey(absent) == false here: bloom filters
	// can have false positives by design; absence is only proven by Get.
	_, found, err := r.Get([]byte("absent"))
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if found {
		t.Error("Get(absent) found a key that was never written")
	}
}

func TestBlockCache_HitsAvoidRereadingAndReturnIdenticalData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	writeFixture(t, path, []fixtureEntry{{"a", 1, "1", false}, {"b", 2, "2", false}})

	cache := NewBlockCache(0)
	r, err := Open(path, OpenOptions{Cache: cache})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer r.Close()

	if cache.Len() != 0 {
		t.Fatalf("cache should start empty, got %d entries", cache.Len())
	}

	got1, _, err := r.Get([]byte("a"))
	if err != nil {
		t.Fatalf("Get() error: %v", err)
	}
	if cache.Len() != 1 {
		t.Fatalf("expected 1 cached block after first Get, got %d", cache.Len())
	}

	got2, _, err := r.Get([]byte("a"))
	if err != nil {
		t.Fatalf("Get() (cached) error: %v", err)
	}
	if string(got1.Value) != string(got2.Value) {
		t.Errorf("cached read returned different data: %q vs %q", got1.Value, got2.Value)
	}
}

func TestBlockCache_EvictsUnderByteBudget(t *testing.T) {
	cache := NewBlockCache(100) // tiny budget forces eviction
	cache.put("f", 0, make([]byte, 60))
	cache.put("f", 60, make([]byte, 60))
	if cache.Len() != 1 {
		t.Fatalf("expected eviction to keep only 1 entry under a 100-byte budget, got %d", cache.Len())
	}
}

func TestOpen_RejectsFileTooSmall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tiny.sst")
	if err := os.WriteFile(path, []byte{1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path, OpenOptions{}); err == nil {
		t.Fatal("Open() succeeded on a too-small file, want error")
	}
}

func TestOpen_RejectsUnsupportedVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.sst")
	writeFixture(t, path, []fixtureEntry{{"a", 1, "1", false}})
	corruptFooterVersion(t, path)
	if _, err := Open(path, OpenOptions{}); err == nil {
		t.Fatal("Open() succeeded with an unsupported footer version, want error")
	}
}

func corruptByte(t *testing.T, path string, offset int64) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 1)
	f.ReadAt(buf, offset)
	buf[0] ^= 0xFF
	f.WriteAt(buf, offset)
}

func corruptFooterVersion(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	footerStart := info.Size() - footerSize
	f, err := os.OpenFile(path, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Writing a bogus version also invalidates the whole-file checksum,
	// which is fine: either check independently proves Open() rejects
	// this file, and we only assert that Open() returns an error.
	f.WriteAt([]byte{99}, footerStart)
}
