package cdc

import (
	"context"
	"testing"
	"time"
)

func TestPruneOlderThan_RemovesOnlyEventsPastMaxAge(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)

	now := time.Now()
	oldSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "old", CommitTimestamp: CommitTimestamp{Physical: now.Add(-48 * time.Hour).UnixMilli()}})
	newSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "new", CommitTimestamp: CommitTimestamp{Physical: now.UnixMilli()}})

	removed, err := PruneOlderThan(ctx, store, Retention{MaxAge: 24 * time.Hour}, now)
	if err != nil {
		t.Fatalf("PruneOlderThan() error: %v", err)
	}
	if removed != 1 {
		t.Fatalf("PruneOlderThan() removed %d events, want 1", removed)
	}

	events, err := Scan(ctx, store, 0, "", 0)
	if err != nil {
		t.Fatalf("Scan() error: %v", err)
	}
	if len(events) != 1 || events[0].Seq != newSeq {
		t.Fatalf("Scan() after prune = %+v, want only the event at seq %d", events, newSeq)
	}
	_ = oldSeq
}

func TestPruneOlderThan_NoPolicy_PrunesNothing(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "a", CommitTimestamp: CommitTimestamp{Physical: 0}})

	removed, err := PruneOlderThan(ctx, store, Retention{}, time.Now())
	if err != nil {
		t.Fatalf("PruneOlderThan() error: %v", err)
	}
	if removed != 0 {
		t.Errorf("PruneOlderThan() with MaxAge=0 removed %d events, want 0", removed)
	}
}

func TestScan_ReturnsErrCheckpointTooOld_AfterPruning(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)

	now := time.Now()
	// old1 is the consumer's last-processed checkpoint; old2 is a real
	// event the consumer hasn't seen yet that gets pruned before the
	// consumer resumes — a genuine gap, unlike resuming from a seq
	// that was itself the newest pruned event (nothing unseen is
	// missing in that case, see isCheckpointTooOld's doc comment).
	checkpointSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "old1", CommitTimestamp: CommitTimestamp{Physical: now.Add(-48 * time.Hour).UnixMilli()}})
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "old2", CommitTimestamp: CommitTimestamp{Physical: now.Add(-47 * time.Hour).UnixMilli()}})
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "new", CommitTimestamp: CommitTimestamp{Physical: now.UnixMilli()}})

	if _, err := PruneOlderThan(ctx, store, Retention{MaxAge: 24 * time.Hour}, now); err != nil {
		t.Fatalf("PruneOlderThan() error: %v", err)
	}

	// Resuming from checkpointSeq must fail loudly: old2 (which the
	// consumer never saw) has already been pruned, so silently
	// skipping ahead to "new" would hide a real gap.
	if _, err := Scan(ctx, store, checkpointSeq, "", 0); err != ErrCheckpointTooOld {
		t.Fatalf("Scan(afterSeq=%d) error = %v, want ErrCheckpointTooOld", checkpointSeq, err)
	}

	// A seq that was never pruned (the watermark itself) still works.
	wm, err := watermark(ctx, store)
	if err != nil {
		t.Fatalf("watermark() error: %v", err)
	}
	if _, err := Scan(ctx, store, wm, "", 0); err != nil {
		t.Fatalf("Scan(afterSeq=watermark) error = %v, want nil", err)
	}
}

func TestPruneOlderThan_Idempotent(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)
	now := time.Now()
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "old", CommitTimestamp: CommitTimestamp{Physical: now.Add(-48 * time.Hour).UnixMilli()}})

	if _, err := PruneOlderThan(ctx, store, Retention{MaxAge: 24 * time.Hour}, now); err != nil {
		t.Fatalf("PruneOlderThan() #1 error: %v", err)
	}
	removed, err := PruneOlderThan(ctx, store, Retention{MaxAge: 24 * time.Hour}, now)
	if err != nil {
		t.Fatalf("PruneOlderThan() #2 error: %v", err)
	}
	if removed != 0 {
		t.Errorf("PruneOlderThan() #2 removed %d events, want 0 (already pruned)", removed)
	}
}
