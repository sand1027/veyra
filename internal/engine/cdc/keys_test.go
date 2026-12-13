package cdc

import (
	"bytes"
	"testing"
)

func TestChangeLogKey_RoundTripsSeq(t *testing.T) {
	for _, seq := range []uint64{0, 1, 42, 1 << 40} {
		key := changeLogKey(seq)
		got, ok := seqFromChangeLogKey(key)
		if !ok {
			t.Fatalf("seqFromChangeLogKey(%x) ok=false, want true", key)
		}
		if got != seq {
			t.Errorf("seqFromChangeLogKey(changeLogKey(%d)) = %d", seq, got)
		}
	}
}

func TestChangeLogKey_SortsBySeq(t *testing.T) {
	a, b := changeLogKey(5), changeLogKey(6)
	if bytes.Compare(a, b) >= 0 {
		t.Errorf("changeLogKey(5) must sort before changeLogKey(6) for Scan's ascending-key-order replay to equal ascending-seq-order replay")
	}
}

func TestSeqFromChangeLogKey_RejectsForeignKeys(t *testing.T) {
	if _, ok := seqFromChangeLogKey([]byte("not a change log key")); ok {
		t.Error("seqFromChangeLogKey() on an unrelated key: ok=true, want false")
	}
	if _, ok := seqFromChangeLogKey(watermarkKey()); ok {
		t.Error("seqFromChangeLogKey() on the watermark key: ok=true, want false (different namespace/length)")
	}
}
