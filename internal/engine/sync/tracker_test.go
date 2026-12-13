package sync

import (
	"context"
	"testing"

	"veyra/internal/engine/collection"
	"veyra/internal/engine/storage"
)

func openTestStore(t *testing.T) *storage.Storage {
	t.Helper()
	s, err := storage.Open(context.Background(), t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTracker_ObserveLocal_IncrementsNodeIDOnEachWrite(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	collections := collection.New(store)
	tracker := NewTracker(store, "node-a")

	res, err := collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := tracker.ObserveLocal(ctx); err != nil {
		t.Fatalf("ObserveLocal() error: %v", err)
	}
	state, found, err := tracker.VectorFor(ctx, "users", res.InsertedID)
	if err != nil || !found {
		t.Fatalf("VectorFor() found=%v err=%v", found, err)
	}
	if state.Vector["node-a"] != 1 {
		t.Errorf("vector[node-a] = %d, want 1", state.Vector["node-a"])
	}

	if _, err := collections.UpdateOne(ctx, "users", collection.Filter{"_id": res.InsertedID}, collection.Update{Set: map[string]interface{}{"name": "Alexandra"}}); err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}
	if _, err := tracker.ObserveLocal(ctx); err != nil {
		t.Fatalf("ObserveLocal() #2 error: %v", err)
	}
	state, found, err = tracker.VectorFor(ctx, "users", res.InsertedID)
	if err != nil || !found {
		t.Fatalf("VectorFor() #2 found=%v err=%v", found, err)
	}
	if state.Vector["node-a"] != 2 {
		t.Errorf("vector[node-a] after update = %d, want 2", state.Vector["node-a"])
	}
}

func TestTracker_ObserveLocal_IsIdempotent(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	collections := collection.New(store)
	tracker := NewTracker(store, "node-a")

	res, err := collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := tracker.ObserveLocal(ctx); err != nil {
		t.Fatalf("ObserveLocal() #1 error: %v", err)
	}
	processed, err := tracker.ObserveLocal(ctx)
	if err != nil {
		t.Fatalf("ObserveLocal() #2 error: %v", err)
	}
	if processed != 0 {
		t.Errorf("ObserveLocal() #2 processed = %d, want 0 (no new events)", processed)
	}
	state, _, err := tracker.VectorFor(ctx, "users", res.InsertedID)
	if err != nil {
		t.Fatalf("VectorFor() error: %v", err)
	}
	if state.Vector["node-a"] != 1 {
		t.Errorf("vector[node-a] after redundant ObserveLocal = %d, want still 1", state.Vector["node-a"])
	}
}

func TestTracker_ObserveLocal_SurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := storage.Open(ctx, dir, storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	collections := collection.New(store)
	tracker := NewTracker(store, "node-a")

	res, err := collections.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := tracker.ObserveLocal(ctx); err != nil {
		t.Fatalf("ObserveLocal() error: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close() error: %v", err)
	}

	store, err = storage.Open(ctx, dir, storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() after restart error: %v", err)
	}
	defer store.Close()
	tracker = NewTracker(store, "node-a")

	processed, err := tracker.ObserveLocal(ctx)
	if err != nil {
		t.Fatalf("ObserveLocal() after restart error: %v", err)
	}
	if processed != 0 {
		t.Errorf("ObserveLocal() after restart processed = %d, want 0 (cursor survived)", processed)
	}
	state, found, err := tracker.VectorFor(ctx, "users", res.InsertedID)
	if err != nil || !found {
		t.Fatalf("VectorFor() after restart found=%v err=%v", found, err)
	}
	if state.Vector["node-a"] != 1 {
		t.Errorf("vector[node-a] after restart = %d, want 1 (not re-incremented)", state.Vector["node-a"])
	}
}

func TestTracker_MarkProcessed_NeverMovesBackward(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	tracker := NewTracker(store, "node-a")

	if err := tracker.MarkProcessed(ctx, 10); err != nil {
		t.Fatalf("MarkProcessed(10) error: %v", err)
	}
	if err := tracker.MarkProcessed(ctx, 5); err != nil {
		t.Fatalf("MarkProcessed(5) error: %v", err)
	}
	got, err := tracker.cursor(ctx)
	if err != nil {
		t.Fatalf("cursor() error: %v", err)
	}
	if got != 10 {
		t.Errorf("cursor() = %d, want 10 (unchanged by a smaller MarkProcessed)", got)
	}
}

func TestTracker_PeerState_RoundTrips(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	tracker := NewTracker(store, "node-a")

	want := PeerState{LastPulledSeq: 7, LastPushedSeq: 3, LastSyncAtMillis: 1234}
	if err := tracker.SetPeerStateFor(ctx, "node-b", want); err != nil {
		t.Fatalf("SetPeerStateFor() error: %v", err)
	}
	got, err := tracker.PeerStateFor(ctx, "node-b")
	if err != nil {
		t.Fatalf("PeerStateFor() error: %v", err)
	}
	if got != want {
		t.Errorf("PeerStateFor() = %+v, want %+v", got, want)
	}
}
