package collection

import (
	"context"
	"errors"
	"testing"

	"veyra/internal/engine/storage"
)

func newTestCollections(t *testing.T) *Collections {
	t.Helper()
	ctx := context.Background()
	store, err := openStorageForTest(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return New(store)
}

func openStorageForTest(ctx context.Context, dir string) (*storage.Storage, error) {
	return storage.Open(ctx, dir, storage.Options{})
}

func TestCreateCollection_And_List(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if err := c.CreateCollection(ctx, "users"); err != nil {
		t.Fatalf("CreateCollection() error: %v", err)
	}
	if err := c.CreateCollection(ctx, "orders"); err != nil {
		t.Fatalf("CreateCollection() error: %v", err)
	}

	names, err := c.ListCollections(ctx)
	if err != nil {
		t.Fatalf("ListCollections() error: %v", err)
	}
	if len(names) != 2 || names[0] != "orders" || names[1] != "users" {
		t.Fatalf("ListCollections() = %v, want [orders users]", names)
	}
}

func TestCreateCollection_RejectsDuplicate(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if err := c.CreateCollection(ctx, "users"); err != nil {
		t.Fatalf("CreateCollection() error: %v", err)
	}
	err := c.CreateCollection(ctx, "users")
	if !errors.Is(err, ErrCollectionAlreadyExists) {
		t.Fatalf("CreateCollection() (duplicate) error = %v, want ErrCollectionAlreadyExists", err)
	}
}

func TestCreateCollection_RejectsInvalidName(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if err := c.CreateCollection(ctx, ""); !errors.Is(err, ErrInvalidCollectionName) {
		t.Errorf("CreateCollection(\"\") error = %v, want ErrInvalidCollectionName", err)
	}
	if err := c.CreateCollection(ctx, "$collections"); !errors.Is(err, ErrInvalidCollectionName) {
		t.Errorf("CreateCollection(reserved name) error = %v, want ErrInvalidCollectionName", err)
	}
}

func TestDropCollection_RemovesCollectionAndItsDocuments(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if _, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	if err := c.DropCollection(ctx, "users"); err != nil {
		t.Fatalf("DropCollection() error: %v", err)
	}

	found, err := c.CollectionExists(ctx, "users")
	if err != nil {
		t.Fatalf("CollectionExists() error: %v", err)
	}
	if found {
		t.Error("collection still exists after DropCollection")
	}

	// Recreating it should find it empty (no leftover documents).
	if err := c.CreateCollection(ctx, "users"); err != nil {
		t.Fatalf("CreateCollection() after drop error: %v", err)
	}
	docs, err := c.Find(ctx, "users", nil)
	if err != nil {
		t.Fatalf("Find() error: %v", err)
	}
	if len(docs) != 0 {
		t.Errorf("Find() after drop+recreate = %d docs, want 0", len(docs))
	}
}

func TestDropCollection_NotFound(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if err := c.DropCollection(ctx, "nope"); !errors.Is(err, ErrCollectionNotFound) {
		t.Fatalf("DropCollection() error = %v, want ErrCollectionNotFound", err)
	}
}

func TestInsertOne_ImplicitlyCreatesCollection(t *testing.T) {
	ctx := context.Background()
	c := newTestCollections(t)

	if _, err := c.InsertOne(ctx, "users", map[string]interface{}{"name": "Alex"}); err != nil {
		t.Fatalf("InsertOne() error: %v", err)
	}
	found, err := c.CollectionExists(ctx, "users")
	if err != nil || !found {
		t.Fatalf("expected implicit collection creation, found=%v err=%v", found, err)
	}
}
