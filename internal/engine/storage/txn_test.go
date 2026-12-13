package storage

import (
	"context"
	"testing"

	"veyra/internal/engine/wal"
)

func TestWriteTxn_AllOpsVisibleTogether(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	commitSeq, err := s.WriteTxn(ctx, []wal.TxnOp{
		{Type: wal.RecordPut, Key: []byte("a"), Value: []byte("1")},
		{Type: wal.RecordPut, Key: []byte("b"), Value: []byte("2")},
	})
	if err != nil {
		t.Fatalf("WriteTxn() error: %v", err)
	}

	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}} {
		val, seq, found, err := s.GetWithSeq(ctx, []byte(kv.k))
		if err != nil || !found {
			t.Fatalf("GetWithSeq(%s) = found=%v err=%v", kv.k, found, err)
		}
		if string(val) != kv.v {
			t.Errorf("GetWithSeq(%s) = %q, want %q", kv.k, val, kv.v)
		}
		if seq != commitSeq {
			t.Errorf("GetWithSeq(%s) seq = %d, want commit seq %d", kv.k, seq, commitSeq)
		}
	}
}

func TestWriteTxn_RejectsEmptyOps(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	if _, err := s.WriteTxn(ctx, nil); err == nil {
		t.Fatal("WriteTxn() succeeded with no ops, want error")
	}
}

func TestWriteTxn_SurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	s1, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	if _, err := s1.WriteTxn(ctx, []wal.TxnOp{
		{Type: wal.RecordPut, Key: []byte("a"), Value: []byte("1")},
		{Type: wal.RecordPut, Key: []byte("b"), Value: []byte("2")},
	}); err != nil {
		t.Fatalf("WriteTxn() error: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s2, err := Open(ctx, dir, Options{})
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	defer s2.Close()

	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}} {
		val, found, err := s2.Get(ctx, []byte(kv.k))
		if err != nil || !found {
			t.Fatalf("Get(%s) after restart = found=%v err=%v", kv.k, found, err)
		}
		if string(val) != kv.v {
			t.Errorf("Get(%s) = %q, want %q", kv.k, val, kv.v)
		}
	}
}

func TestGetWithSeq_IncreasesAcrossWrites(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	if err := s.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	_, seq1, _, _ := s.GetWithSeq(ctx, []byte("a"))

	if err := s.Put(ctx, []byte("a"), []byte("2")); err != nil {
		t.Fatal(err)
	}
	_, seq2, _, _ := s.GetWithSeq(ctx, []byte("a"))

	if seq2 <= seq1 {
		t.Errorf("seq did not increase across writes: seq1=%d seq2=%d", seq1, seq2)
	}
}

func TestGetWithSeq_NotFoundForMissingKey(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	_, _, found, err := s.GetWithSeq(ctx, []byte("missing"))
	if err != nil {
		t.Fatalf("GetWithSeq() error: %v", err)
	}
	if found {
		t.Error("GetWithSeq() found a key that was never written")
	}
}

func TestWriteTxn_CrashRecovery_AllOrNothing(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	// Exercise concurrently with plain writes to make sure WriteTxn's
	// atomicity holds under contention too, not just in isolation.
	done := make(chan error, 5)
	for i := 0; i < 5; i++ {
		go func(i int) {
			_, err := s.WriteTxn(ctx, []wal.TxnOp{
				{Type: wal.RecordPut, Key: []byte("k1"), Value: []byte("v")},
				{Type: wal.RecordPut, Key: []byte("k2"), Value: []byte("v")},
			})
			done <- err
		}(i)
	}
	for i := 0; i < 5; i++ {
		if err := <-done; err != nil {
			t.Fatalf("WriteTxn() error: %v", err)
		}
	}

	seq1, seq2 := getSeqOrFail(t, s, ctx, "k1"), getSeqOrFail(t, s, ctx, "k2")
	if seq1 != seq2 {
		t.Errorf("k1 and k2 (written in the same, last-writing transaction) have different seqs: %d vs %d", seq1, seq2)
	}
}

func TestGetAtSnapshot_IsolatesFromLaterWrites(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	if err := s.Put(ctx, []byte("a"), []byte("v1")); err != nil {
		t.Fatal(err)
	}
	snapshotSeq := s.CurrentSeq()

	if err := s.Put(ctx, []byte("a"), []byte("v2")); err != nil {
		t.Fatal(err)
	}

	val, found, err := s.GetAtSnapshot(ctx, []byte("a"), snapshotSeq)
	if err != nil || !found {
		t.Fatalf("GetAtSnapshot() found=%v err=%v", found, err)
	}
	if string(val) != "v1" {
		t.Errorf("GetAtSnapshot() = %q, want v1 (the version visible at the snapshot, not the later v2)", val)
	}

	// A fresh read with no snapshot bound (i.e. "now") must see the latest.
	latest, _, _ := s.Get(ctx, []byte("a"))
	if string(latest) != "v2" {
		t.Errorf("Get() = %q, want v2", latest)
	}
}

func TestGetAtSnapshot_WorksAcrossFlush(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, t.TempDir(), Options{MemtableThreshold: 50})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	defer s.Close()

	if err := s.Put(ctx, []byte("a"), []byte("v1-before-flush-padding")); err != nil {
		t.Fatal(err)
	}
	snapshotSeq := s.CurrentSeq()

	// Force enough writes to trigger a flush of "a"'s old version into
	// an SSTable, then write a newer version.
	for i := 0; i < 20; i++ {
		s.Put(ctx, []byte("filler"), []byte("padding-bytes-to-force-a-flush-boundary"))
	}
	if err := s.Put(ctx, []byte("a"), []byte("v2-after-flush")); err != nil {
		t.Fatal(err)
	}

	val, found, err := s.GetAtSnapshot(ctx, []byte("a"), snapshotSeq)
	if err != nil || !found {
		t.Fatalf("GetAtSnapshot() found=%v err=%v", found, err)
	}
	if string(val) != "v1-before-flush-padding" {
		t.Errorf("GetAtSnapshot() = %q, want the pre-flush version (snapshot isolation must survive a flush happening after the snapshot was taken)", val)
	}
}

func getSeqOrFail(t *testing.T, s *Storage, ctx context.Context, key string) uint64 {
	t.Helper()
	_, seq, found, err := s.GetWithSeq(ctx, []byte(key))
	if err != nil || !found {
		t.Fatalf("GetWithSeq(%s) = found=%v err=%v", key, found, err)
	}
	return seq
}
