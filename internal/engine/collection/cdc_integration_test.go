package collection

import (
	"context"
	"testing"

	"veyra/internal/engine/cdc"
)

// These tests verify engine/collection's CRUD paths actually produce
// real, durable, correctly-shaped change events (not just that
// writeWithChangeEvent compiles) — the Milestone 10 guarantee that
// matters is end to end, from a real InsertOne/UpdateOne/DeleteOne
// call through to what cdc.Scan/Follow report.

func TestCollections_InsertOne_ProducesInsertEvent(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	res, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	events, err := cdc.Scan(ctx, c.store, 0, "users", 0)
	if err != nil {
		t.Fatalf("cdc.Scan() error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("cdc.Scan() returned %d events, want 1", len(events))
	}
	evt := events[0]
	if evt.Op != cdc.OpInsert || evt.DocumentID != res.InsertedID || evt.Collection != "users" {
		t.Errorf("event = %+v, want insert on users/%s", evt, res.InsertedID)
	}
	if evt.Before != nil {
		t.Errorf("Before = %+v, want nil for an insert", evt.Before)
	}
	if evt.After == nil {
		t.Fatal("After = nil, want the inserted document")
	}
	if name, ok := evt.After.Get("name"); !ok || mustString(name) != "Alex" {
		t.Errorf("After.name = %v, want Alex", name)
	}
}

func TestCollections_UpdateOne_ProducesUpdateEventWithBeforeAndAfter(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	res, err := c.InsertOne(ctx, "accounts", map[string]interface{}{"balance": int64(100)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	if _, err := c.UpdateOne(ctx, "accounts", Filter{"_id": res.InsertedID}, Update{Set: map[string]interface{}{"balance": int64(90)}}); err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}

	events, err := cdc.Scan(ctx, c.store, 0, "accounts", 0)
	if err != nil {
		t.Fatalf("cdc.Scan() error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("cdc.Scan() returned %d events, want 2 (insert then update)", len(events))
	}
	updateEvt := events[1]
	if updateEvt.Op != cdc.OpUpdate {
		t.Fatalf("second event Op = %q, want update", updateEvt.Op)
	}
	if updateEvt.Before == nil || updateEvt.After == nil {
		t.Fatal("update event missing Before or After image")
	}
	beforeBalance, _ := updateEvt.Before.Get("balance")
	afterBalance, _ := updateEvt.After.Get("balance")
	if mustInt64(beforeBalance) != 100 {
		t.Errorf("Before.balance = %v, want 100", beforeBalance)
	}
	if mustInt64(afterBalance) != 90 {
		t.Errorf("After.balance = %v, want 90", afterBalance)
	}
	// Seq must be strictly increasing across the two events — the
	// durable offset a consumer checkpoints against.
	if events[0].Seq >= events[1].Seq {
		t.Errorf("seqs = [%d %d], want strictly increasing", events[0].Seq, events[1].Seq)
	}
}

func TestCollections_DeleteOne_ProducesDeleteEventWithBeforeImageOnly(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	res, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := c.DeleteOne(ctx, "users", Filter{"_id": res.InsertedID}); err != nil {
		t.Fatalf("DeleteOne() error: %v", err)
	}

	events, err := cdc.Scan(ctx, c.store, 0, "users", 0)
	if err != nil {
		t.Fatalf("cdc.Scan() error: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("cdc.Scan() returned %d events, want 2 (insert then delete)", len(events))
	}
	deleteEvt := events[1]
	if deleteEvt.Op != cdc.OpDelete {
		t.Fatalf("second event Op = %q, want delete", deleteEvt.Op)
	}
	if deleteEvt.After != nil {
		t.Errorf("After = %+v, want nil for a delete", deleteEvt.After)
	}
	if deleteEvt.Before == nil {
		t.Fatal("Before = nil, want the deleted document's last state")
	}
}

func TestCollections_ReplaceOne_ProducesUpdateEvent(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	res, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex", "age": int64(20)})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if _, err := c.ReplaceOne(ctx, "users", Filter{"_id": res.InsertedID}, map[string]interface{}{"name": "Alexandra"}); err != nil {
		t.Fatalf("ReplaceOne() error: %v", err)
	}

	events, err := cdc.Scan(ctx, c.store, 0, "users", 0)
	if err != nil {
		t.Fatalf("cdc.Scan() error: %v", err)
	}
	if len(events) != 2 || events[1].Op != cdc.OpUpdate {
		t.Fatalf("events = %+v, want [insert update] (ReplaceOne reported as an update)", events)
	}
}

func TestCollections_ChangeEventsAreAlsoPublishedLive(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	sub := c.CDC().Subscribe("users")
	defer c.CDC().Unsubscribe(sub)

	res, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}

	select {
	case evt := <-sub.Events():
		if evt.DocumentID != res.InsertedID || evt.Op != cdc.OpInsert {
			t.Errorf("live event = %+v, want insert on %s", evt, res.InsertedID)
		}
	default:
		t.Fatal("no live change event delivered for InsertOne")
	}
}

func mustInt64(v interface{ AsInt64() (int64, bool) }) int64 {
	i, _ := v.AsInt64()
	return i
}
