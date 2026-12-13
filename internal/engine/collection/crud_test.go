package collection

import (
	"context"
	"errors"
	"sort"
	"testing"
)

func TestInsertOne_GeneratesIDWhenMissing(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	res, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if res.InsertedID == "" {
		t.Fatal("InsertOne() did not assign an _id")
	}

	doc, found, err := c.FindOne(ctx, "users", Filter{"_id": res.InsertedID})
	if err != nil || !found {
		t.Fatalf("FindOne() by generated _id: found=%v err=%v", found, err)
	}
	if nameVal, ok := doc.Get("name"); !ok || mustString(nameVal) != "Alex" {
		t.Error("expected name field to round-trip")
	}
}

func TestInsertOne_UsesProvidedID(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	res, err := c.InsertOne(ctx, "users", map[string]interface{}{"_id": "custom-id", "name": "Alex"})
	if err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if res.InsertedID != "custom-id" {
		t.Errorf("InsertedID = %q, want custom-id", res.InsertedID)
	}
}

func TestInsertOne_RejectsDuplicateID(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if _, err := c.InsertOne(ctx, "users", map[string]interface{}{"_id": "dup", "name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	_, err := c.InsertOne(ctx, "users", map[string]interface{}{"_id": "dup", "name": "Sam"})
	if !errors.Is(err, ErrDuplicateKey) {
		t.Fatalf("InsertOne() (duplicate) error = %v, want ErrDuplicateKey", err)
	}
}

func TestInsertMany_Ordered_StopsAtFirstError(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	docs := []map[string]interface{}{
		{"_id": "a", "n": 1},
		{"_id": "a", "n": 2}, // duplicate of the first -> error
		{"_id": "b", "n": 3},
	}
	result, err := c.InsertMany(ctx, "users", docs, true)
	if err != nil {
		t.Fatalf("InsertMany() error: %v", err)
	}
	if len(result.InsertedIDs) != 1 {
		t.Fatalf("InsertedIDs = %v, want exactly 1 (ordered stops after the first failure)", result.InsertedIDs)
	}
	if _, ok := result.Errors[1]; !ok {
		t.Errorf("expected an error recorded at index 1, got %v", result.Errors)
	}

	found, _ := c.CollectionExists(ctx, "users")
	if !found {
		t.Fatal("collection should exist after a partially successful InsertMany")
	}
	all, _ := c.Find(ctx, "users", nil)
	if len(all) != 1 {
		t.Errorf("expected only 1 document to have been inserted (ordered stop), got %d", len(all))
	}
}

func TestInsertMany_Unordered_ContinuesPastErrors(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	docs := []map[string]interface{}{
		{"_id": "a", "n": 1},
		{"_id": "a", "n": 2}, // duplicate -> error, but unordered continues
		{"_id": "b", "n": 3},
	}
	result, err := c.InsertMany(ctx, "users", docs, false)
	if err != nil {
		t.Fatalf("InsertMany() error: %v", err)
	}
	if len(result.InsertedIDs) != 2 {
		t.Fatalf("InsertedIDs = %v, want 2 (a and b both succeed despite the duplicate in between)", result.InsertedIDs)
	}
	if _, ok := result.Errors[1]; !ok {
		t.Errorf("expected an error recorded at index 1, got %v", result.Errors)
	}
}

func TestFind_FiltersByEquality(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "status": "active", "age": int64(30)})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2", "status": "inactive", "age": int64(25)})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "3", "status": "active", "age": int64(40)})

	results, err := c.Find(ctx, "users", Filter{"status": "active"})
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("Find(status=active) returned %d docs, want 2", len(results))
	}

	var ids []string
	for _, d := range results {
		ids = append(ids, d.ID())
	}
	sort.Strings(ids)
	if ids[0] != "1" || ids[1] != "3" {
		t.Errorf("Find(status=active) ids = %v, want [1 3]", ids)
	}
}

func TestFind_NilFilterMatchesEverything(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2"})

	results, err := c.Find(ctx, "users", nil)
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("Find(nil) returned %d docs, want 2", len(results))
	}
}

func TestFind_NestedFieldFilter(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{
		"_id":     "1",
		"profile": map[string]interface{}{"country": "US"},
	})
	c.InsertOne(ctx, "users", map[string]interface{}{
		"_id":     "2",
		"profile": map[string]interface{}{"country": "FR"},
	})

	results, err := c.Find(ctx, "users", Filter{"profile.country": "US"})
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	if len(results) != 1 || results[0].ID() != "1" {
		t.Fatalf("Find(profile.country=US) = %v, want just doc 1", results)
	}
}

func TestUpdateOne_AppliesToFirstMatchOnly(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "status": "pending"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2", "status": "pending"})

	result, err := c.UpdateOne(ctx, "users", Filter{"status": "pending"}, Update{Set: map[string]interface{}{"status": "done"}})
	if err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}
	if result.MatchedCount != 1 || result.ModifiedCount != 1 {
		t.Errorf("UpdateOne() result = %+v, want matched=1 modified=1", result)
	}

	remaining, _ := c.Find(ctx, "users", Filter{"status": "pending"})
	if len(remaining) != 1 {
		t.Errorf("expected exactly 1 document to remain pending, got %d", len(remaining))
	}
}

func TestUpdateMany_AppliesToAllMatches(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "status": "pending"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2", "status": "pending"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "3", "status": "other"})

	result, err := c.UpdateMany(ctx, "users", Filter{"status": "pending"}, Update{Set: map[string]interface{}{"status": "done"}})
	if err != nil {
		t.Fatalf("UpdateMany() error: %v", err)
	}
	if result.MatchedCount != 2 || result.ModifiedCount != 2 {
		t.Errorf("UpdateMany() result = %+v, want matched=2 modified=2", result)
	}

	remaining, _ := c.Find(ctx, "users", Filter{"status": "pending"})
	if len(remaining) != 0 {
		t.Errorf("expected 0 documents still pending, got %d", len(remaining))
	}
}

func TestUpdate_UnsetRemovesField(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "temp": "x", "keep": "y"})

	_, err := c.UpdateOne(ctx, "users", Filter{"_id": "1"}, Update{Unset: []string{"temp"}})
	if err != nil {
		t.Fatalf("UpdateOne() error: %v", err)
	}

	doc, found, _ := c.FindOne(ctx, "users", Filter{"_id": "1"})
	if !found {
		t.Fatal("document not found after update")
	}
	if _, ok := doc.Get("temp"); ok {
		t.Error("expected 'temp' field to be removed")
	}
	if v, ok := doc.Get("keep"); !ok || mustString(v) != "y" {
		t.Error("expected 'keep' field to survive the update")
	}
}

func TestUpdate_RejectsIDMutation(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1"})

	_, err := c.UpdateOne(ctx, "users", Filter{"_id": "1"}, Update{Set: map[string]interface{}{"_id": "2"}})
	if err == nil {
		t.Fatal("UpdateOne() succeeded while trying to mutate _id, want error")
	}
}

func TestDeleteOne_RemovesFirstMatchOnly(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "status": "x"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2", "status": "x"})

	result, err := c.DeleteOne(ctx, "users", Filter{"status": "x"})
	if err != nil {
		t.Fatalf("DeleteOne() error: %v", err)
	}
	if result.DeletedCount != 1 {
		t.Errorf("DeletedCount = %d, want 1", result.DeletedCount)
	}
	remaining, _ := c.Find(ctx, "users", nil)
	if len(remaining) != 1 {
		t.Errorf("expected 1 document to remain, got %d", len(remaining))
	}
}

func TestDeleteMany_RemovesAllMatches(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "status": "x"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "2", "status": "x"})
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "3", "status": "y"})

	result, err := c.DeleteMany(ctx, "users", Filter{"status": "x"})
	if err != nil {
		t.Fatalf("DeleteMany() error: %v", err)
	}
	if result.DeletedCount != 2 {
		t.Errorf("DeletedCount = %d, want 2", result.DeletedCount)
	}
	remaining, _ := c.Find(ctx, "users", nil)
	if len(remaining) != 1 {
		t.Errorf("expected 1 document to remain, got %d", len(remaining))
	}
}

func TestReplaceOne_PreservesID(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)
	c.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "name": "Alex", "extra": "x"})

	result, err := c.ReplaceOne(ctx, "users", Filter{"_id": "1"}, map[string]interface{}{"name": "Sam"})
	if err != nil {
		t.Fatalf("ReplaceOne() error: %v", err)
	}
	if result.MatchedCount != 1 || result.ReplacedCount != 1 {
		t.Errorf("ReplaceOne() result = %+v, want matched=1 replaced=1", result)
	}

	doc, found, _ := c.FindOne(ctx, "users", Filter{"_id": "1"})
	if !found {
		t.Fatal("document not found after replace")
	}
	if nameVal, _ := doc.Get("name"); mustString(nameVal) != "Sam" {
		t.Errorf("name after replace = %v, want Sam", mustString(nameVal))
	}
	if _, ok := doc.Get("extra"); ok {
		t.Error("expected 'extra' field from the old document to be gone after full replace")
	}
}

func TestReplaceOne_NoMatch(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	result, err := c.ReplaceOne(ctx, "users", Filter{"_id": "nope"}, map[string]interface{}{"name": "Sam"})
	if err != nil {
		t.Fatalf("ReplaceOne() error: %v", err)
	}
	if result.MatchedCount != 0 {
		t.Errorf("MatchedCount = %d, want 0", result.MatchedCount)
	}
}

func mustString(v interface{ AsString() (string, bool) }) string {
	s, _ := v.AsString()
	return s
}

func TestCRUD_DataSurvivesStorageRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	store1, err := openStorageForTest(ctx, dir)
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	c1 := New(store1)
	if _, err := c1.InsertOne(ctx, "users", map[string]interface{}{"_id": "1", "name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if err := store1.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	store2, err := openStorageForTest(ctx, dir)
	if err != nil {
		t.Fatalf("reopening storage: %v", err)
	}
	defer store2.Close()
	c2 := New(store2)

	doc, found, err := c2.FindOne(ctx, "users", Filter{"_id": "1"})
	if err != nil || !found {
		t.Fatalf("FindOne() after restart: found=%v err=%v", found, err)
	}
	if nameVal, _ := doc.Get("name"); mustString(nameVal) != "Alex" {
		t.Errorf("name after restart = %v, want Alex", mustString(nameVal))
	}

	names, err := c2.ListCollections(ctx)
	if err != nil || len(names) != 1 || names[0] != "users" {
		t.Errorf("ListCollections() after restart = %v, err=%v, want [users]", names, err)
	}
}
