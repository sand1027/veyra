package cdc

import (
	"context"
	"testing"
	"time"
)

func TestFollow_ReplaysBacklogThenLiveEvents(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)
	broadcaster := NewBroadcaster(10, time.Second)

	backlogSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "backlog"})

	cur, err := Follow(ctx, store, broadcaster, 0, "")
	if err != nil {
		t.Fatalf("Follow() error: %v", err)
	}
	defer cur.Close()

	if !cur.Next(ctx) {
		t.Fatalf("Next() = false, want the backlog event; err=%v", cur.Err())
	}
	if cur.Event().DocumentID != "backlog" || cur.Event().Seq != backlogSeq {
		t.Errorf("first event = %+v, want the backlog event at seq %d", cur.Event(), backlogSeq)
	}

	// Now a live event, published (not just written) after Follow
	// already started.
	liveSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "live"})
	broadcaster.Publish(Event{Collection: "users", Op: OpInsert, DocumentID: "live", Seq: liveSeq})

	if !cur.Next(ctx) {
		t.Fatalf("Next() = false, want the live event; err=%v", cur.Err())
	}
	if cur.Event().DocumentID != "live" || cur.Event().Seq != liveSeq {
		t.Errorf("second event = %+v, want the live event at seq %d", cur.Event(), liveSeq)
	}
}

func TestFollow_DoesNotDuplicateAnEventSeenInBothBacklogAndLiveFeed(t *testing.T) {
	// Simulates the exact race Follow's doc comment describes: an
	// event committed while the backlog scan is still running would,
	// without dedup, be both replayed by Scan and delivered live.
	ctx := context.Background()
	store := openTestStorage(t)
	broadcaster := NewBroadcaster(10, time.Second)

	seq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "a"})

	cur, err := Follow(ctx, store, broadcaster, 0, "")
	if err != nil {
		t.Fatalf("Follow() error: %v", err)
	}
	defer cur.Close()

	// A live Publish for the SAME event the backlog scan already
	// picked up (as if it landed in storage just before Follow's
	// Subscribe call, and was then also independently published).
	broadcaster.Publish(Event{Collection: "users", Op: OpInsert, DocumentID: "a", Seq: seq})

	nextSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "b"})
	broadcaster.Publish(Event{Collection: "users", Op: OpInsert, DocumentID: "b", Seq: nextSeq})

	var got []string
	for i := 0; i < 2; i++ {
		if !cur.Next(ctx) {
			t.Fatalf("Next() = false at i=%d, err=%v", i, cur.Err())
		}
		got = append(got, cur.Event().DocumentID)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("got %v, want exactly [a b] with no duplicate", got)
	}

	// Confirm no stray duplicate is sitting in the channel either.
	select {
	case evt := <-cur.sub.Events():
		t.Fatalf("unexpected extra event delivered: %+v", evt)
	default:
	}
}

func TestFollow_ReturnsErrCheckpointTooOldWhenResumingAPrunedPosition(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)
	broadcaster := NewBroadcaster(10, time.Second)

	now := time.Now()
	checkpointSeq := writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "old1", CommitTimestamp: CommitTimestamp{Physical: now.Add(-48 * time.Hour).UnixMilli()}})
	writeEvent(t, store, Event{Collection: "users", Op: OpInsert, DocumentID: "old2", CommitTimestamp: CommitTimestamp{Physical: now.Add(-47 * time.Hour).UnixMilli()}})
	if _, err := PruneOlderThan(ctx, store, Retention{MaxAge: 24 * time.Hour}, now); err != nil {
		t.Fatalf("PruneOlderThan() error: %v", err)
	}

	if _, err := Follow(ctx, store, broadcaster, checkpointSeq, ""); err != ErrCheckpointTooOld {
		t.Fatalf("Follow() error = %v, want ErrCheckpointTooOld", err)
	}
}

func TestFollow_CloseUnsubscribes(t *testing.T) {
	ctx := context.Background()
	store := openTestStorage(t)
	broadcaster := NewBroadcaster(10, time.Second)

	cur, err := Follow(ctx, store, broadcaster, 0, "")
	if err != nil {
		t.Fatalf("Follow() error: %v", err)
	}
	cur.Close()
	cur.Close() // must be safe to call twice

	broadcaster.mu.Lock()
	n := len(broadcaster.subs)
	broadcaster.mu.Unlock()
	if n != 0 {
		t.Errorf("broadcaster still has %d subscribers after Close(), want 0", n)
	}
}
