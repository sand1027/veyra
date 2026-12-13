package collection

import (
	"context"
	"errors"
	"testing"
)

func TestBulkWrite_MixedOperations(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "status": "pending"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2", "status": "pending"})

	ops := []WriteOp{
		{Kind: OpInsert, Doc: map[string]interface{}{"_id": "3", "status": "new"}},
		{Kind: OpUpdateMany, Filter: Filter{"status": "pending"}, Update: Update{Set: map[string]interface{}{"status": "done"}}},
		{Kind: OpDeleteOne, Filter: Filter{"_id": "3"}},
	}

	result, err := c.BulkWrite(ctx, "users", ops, true)
	if err != nil {
		t.Fatalf("BulkWrite() error: %v", err)
	}
	if len(result.Errors) != 0 {
		t.Fatalf("unexpected errors: %v", result.Errors)
	}
	if result.InsertedIDs[0] != "3" {
		t.Errorf("InsertedIDs = %v, want index 0 -> 3", result.InsertedIDs)
	}
	if result.MatchedCount != 2 || result.ModifiedCount != 2 {
		t.Errorf("Matched/Modified = %d/%d, want 2/2", result.MatchedCount, result.ModifiedCount)
	}
	if result.DeletedCount != 1 {
		t.Errorf("DeletedCount = %d, want 1", result.DeletedCount)
	}

	remaining, _ := c.Find(ctx, "users", nil)
	if len(remaining) != 2 {
		t.Errorf("expected 2 documents remaining (1 and 2, both now done), got %d", len(remaining))
	}
}

func TestBulkWrite_Ordered_StopsAtFirstError(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1"})

	ops := []WriteOp{
		{Kind: OpInsert, Doc: map[string]interface{}{"_id": "1"}}, // duplicate -> error
		{Kind: OpInsert, Doc: map[string]interface{}{"_id": "2"}}, // should not run (ordered)
	}

	result, err := c.BulkWrite(ctx, "users", ops, true)
	if err != nil {
		t.Fatalf("BulkWrite() error: %v", err)
	}
	if !errors.Is(result.Errors[0], ErrDuplicateKey) {
		t.Errorf("Errors[0] = %v, want ErrDuplicateKey", result.Errors[0])
	}
	if _, ran := result.InsertedIDs[1]; ran {
		t.Error("expected the second op to NOT run after an ordered failure")
	}

	remaining, _ := c.Find(ctx, "users", nil)
	if len(remaining) != 1 {
		t.Errorf("expected only the original document to exist, got %d", len(remaining))
	}
}

func TestBulkWrite_Unordered_ContinuesPastErrors(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1"})

	ops := []WriteOp{
		{Kind: OpInsert, Doc: map[string]interface{}{"_id": "1"}}, // duplicate -> error
		{Kind: OpInsert, Doc: map[string]interface{}{"_id": "2"}}, // should still run
	}

	result, err := c.BulkWrite(ctx, "users", ops, false)
	if err != nil {
		t.Fatalf("BulkWrite() error: %v", err)
	}
	if result.InsertedIDs[1] != "2" {
		t.Errorf("InsertedIDs[1] = %v, want 2", result.InsertedIDs[1])
	}

	remaining, _ := c.Find(ctx, "users", nil)
	if len(remaining) != 2 {
		t.Errorf("expected 2 documents to exist, got %d", len(remaining))
	}
}

func TestBulkWrite_ContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := newTestCollections(t)

	_, err := c.BulkWrite(ctx, "users", []WriteOp{{Kind: OpInsert, Doc: map[string]interface{}{"_id": "1"}}}, true)
	if err == nil {
		t.Fatal("BulkWrite() with an already-canceled context succeeded, want error")
	}
}
