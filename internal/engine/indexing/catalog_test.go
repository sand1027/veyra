package indexing

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"veyra/internal/engine/document"
	"veyra/internal/engine/storage"
)

func newTestStore(t *testing.T) *storage.Storage {
	t.Helper()
	ctx := context.Background()
	store, err := storage.Open(ctx, t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// putDoc writes a document directly into the collection's data
// keyspace using the exact key scheme engine/collection uses, without
// depending on that package (avoiding a test-only import cycle risk
// and keeping this package's tests self-contained).
func putDoc(t *testing.T, store *storage.Storage, collectionName string, fields map[string]interface{}) document.Document {
	t.Helper()
	if _, ok := fields["_id"]; !ok {
		fields["_id"] = document.NewID().String()
	}
	d, err := document.FromGoDocument(fields)
	if err != nil {
		t.Fatalf("building document: %v", err)
	}
	encoded, err := document.MarshalDocument(d)
	if err != nil {
		t.Fatalf("marshaling document: %v", err)
	}
	ctx := context.Background()
	if err := store.Put(ctx, collectionDataKey(collectionName, d.ID()), encoded); err != nil {
		t.Fatalf("storing document: %v", err)
	}
	return d
}

// putDocWithID stores an already-built document.Document at its own
// data key, for tests that construct the document separately from
// calling MaintainOnWrite (which only maintains indexes, not the
// document's own data key — that pairing is engine/collection's job
// in production).
func putDocWithID(t *testing.T, store *storage.Storage, collectionName string, doc document.Document) {
	t.Helper()
	encoded, err := document.MarshalDocument(doc)
	if err != nil {
		t.Fatalf("marshaling document: %v", err)
	}
	if err := store.Put(context.Background(), collectionDataKey(collectionName, doc.ID()), encoded); err != nil {
		t.Fatalf("storing document: %v", err)
	}
}

func TestCreateIndex_ValidatesDef(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	cases := []IndexDef{
		{Name: "", Collection: "users", Fields: []string{"a"}},
		{Name: "idx", Collection: "", Fields: []string{"a"}},
		{Name: "idx", Collection: "users", Fields: nil},
		{Name: "idx", Collection: "users", Fields: []string{"a", "a"}},
	}
	for _, def := range cases {
		if err := CreateIndex(ctx, store, def); !errors.Is(err, ErrInvalidIndexDef) {
			t.Errorf("CreateIndex(%+v) error = %v, want ErrInvalidIndexDef", def, err)
		}
	}
}

func TestCreateIndex_RejectsDuplicateName(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	def := IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}}

	if err := CreateIndex(ctx, store, def); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}
	if err := CreateIndex(ctx, store, def); !errors.Is(err, ErrIndexAlreadyExists) {
		t.Errorf("CreateIndex() (duplicate) error = %v, want ErrIndexAlreadyExists", err)
	}
}

func TestCreateIndex_BackfillsExistingDocuments(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	for i := 0; i < 5; i++ {
		putDoc(t, store, "users", map[string]interface{}{"status": "active", "n": int64(i)})
	}
	putDoc(t, store, "users", map[string]interface{}{"status": "inactive", "n": int64(99)})

	def := IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}}
	if err := CreateIndex(ctx, store, def); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}

	got, found, err := GetIndex(ctx, store, "users", "by_status")
	if err != nil || !found {
		t.Fatalf("GetIndex() found=%v err=%v", found, err)
	}
	if got.Status != StatusReady {
		t.Errorf("Status = %q, want %q", got.Status, StatusReady)
	}
	if got.EntryCount != 6 {
		t.Errorf("EntryCount = %d, want 6 (backfilled from existing documents)", got.EntryCount)
	}

	src, err := NewIndexScanSource(ctx, store, got, encodeFieldValue(nil, document.String("active"), true))
	if err != nil {
		t.Fatalf("NewIndexScanSource() error: %v", err)
	}
	count := 0
	for {
		_, ok, err := src.Next(ctx)
		if err != nil {
			t.Fatalf("Next() error: %v", err)
		}
		if !ok {
			break
		}
		count++
	}
	if count != 5 {
		t.Errorf("index scan for status=active returned %d docs, want 5", count)
	}
}

func TestDropIndex_RemovesCatalogEntryAndAllIndexEntries(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	putDoc(t, store, "users", map[string]interface{}{"status": "active"})

	def := IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}}
	if err := CreateIndex(ctx, store, def); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}
	if err := DropIndex(ctx, store, "users", "by_status"); err != nil {
		t.Fatalf("DropIndex() error: %v", err)
	}

	if _, found, _ := GetIndex(ctx, store, "users", "by_status"); found {
		t.Error("index catalog entry still present after DropIndex")
	}

	// No stray index entries should remain either.
	scanner, _ := store.NewScanner(ctx)
	prefix := indexEntryPrefix("users", "by_status")
	for scanner.Next() {
		e := scanner.Entry()
		if len(e.Key) >= len(prefix) && string(e.Key[:len(prefix)]) == string(prefix) {
			t.Fatalf("found a leftover index entry after DropIndex: %x", e.Key)
		}
	}
}

func TestDropIndex_NotFound(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	if err := DropIndex(ctx, store, "users", "nope"); !errors.Is(err, ErrIndexNotFound) {
		t.Errorf("DropIndex() error = %v, want ErrIndexNotFound", err)
	}
}

func TestListIndexes_SortedByName(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateIndex(ctx, store, IndexDef{Name: "zz", Collection: "users", Fields: []string{"a"}})
	CreateIndex(ctx, store, IndexDef{Name: "aa", Collection: "users", Fields: []string{"b"}})

	list, err := ListIndexes(ctx, store, "users")
	if err != nil {
		t.Fatalf("ListIndexes() error: %v", err)
	}
	if len(list) != 2 || list[0].Name != "aa" || list[1].Name != "zz" {
		t.Fatalf("ListIndexes() = %+v, want [aa zz]", list)
	}
}

func TestRebuildIndex_RestoresEntriesFromCurrentData(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	for i := 0; i < 3; i++ {
		putDoc(t, store, "users", map[string]interface{}{"status": "active", "n": int64(i)})
	}
	CreateIndex(ctx, store, IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}})

	if err := RebuildIndex(ctx, store, "users", "by_status"); err != nil {
		t.Fatalf("RebuildIndex() error: %v", err)
	}

	def, found, err := GetIndex(ctx, store, "users", "by_status")
	if err != nil || !found {
		t.Fatalf("GetIndex() after rebuild: found=%v err=%v", found, err)
	}
	if def.EntryCount != 3 {
		t.Errorf("EntryCount after rebuild = %d, want 3", def.EntryCount)
	}
}

func TestUniqueIndex_RejectsDuplicateValueOnInsert(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)

	def := IndexDef{Name: "by_email", Collection: "users", Fields: []string{"email"}, Unique: true}
	if err := CreateIndex(ctx, store, def); err != nil {
		t.Fatalf("CreateIndex() error: %v", err)
	}

	d1, err := document.FromGoDocument(map[string]interface{}{"_id": "1", "email": "a@x.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := MaintainOnWrite(ctx, store, "users", nil, &d1); err != nil {
		t.Fatalf("MaintainOnWrite() error: %v", err)
	}

	d2, err := document.FromGoDocument(map[string]interface{}{"_id": "2", "email": "a@x.com"})
	if err != nil {
		t.Fatal(err)
	}
	err = MaintainOnWrite(ctx, store, "users", nil, &d2)
	if !errors.Is(err, ErrUniqueViolation) {
		t.Fatalf("MaintainOnWrite() for a duplicate unique value error = %v, want ErrUniqueViolation", err)
	}
}

func TestMaintainOnWrite_UpdatesEntryWhenIndexedFieldChanges(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateIndex(ctx, store, IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}})

	// NewIndexScanSource resolves each index entry back to the actual
	// document (so a stale index entry pointing at a deleted document
	// is skipped rather than returned) — so this test, like real
	// callers (engine/collection), must write the document's own data
	// key alongside maintaining its indexes, not call MaintainOnWrite
	// in isolation.
	oldDoc, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "status": "pending"})
	if err := MaintainOnWrite(ctx, store, "users", nil, &oldDoc); err != nil {
		t.Fatalf("MaintainOnWrite(insert) error: %v", err)
	}
	putDocWithID(t, store, "users", oldDoc)

	newDoc, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "status": "done"})
	if err := MaintainOnWrite(ctx, store, "users", &oldDoc, &newDoc); err != nil {
		t.Fatalf("MaintainOnWrite(update) error: %v", err)
	}
	putDocWithID(t, store, "users", newDoc)

	def, _, _ := GetIndex(ctx, store, "users", "by_status")

	oldPrefix := encodeFieldValue(nil, document.String("pending"), true)
	src, _ := NewIndexScanSource(ctx, store, def, oldPrefix)
	if _, ok, _ := src.Next(ctx); ok {
		t.Error("expected the stale 'pending' index entry to be gone after the update")
	}

	newPrefix := encodeFieldValue(nil, document.String("done"), true)
	src2, _ := NewIndexScanSource(ctx, store, def, newPrefix)
	if _, ok, err := src2.Next(ctx); err != nil || !ok {
		t.Fatalf("expected the new 'done' index entry to exist: ok=%v err=%v", ok, err)
	}
}

func TestMaintainOnWrite_NoOpWhenIndexedFieldUnchanged(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateIndex(ctx, store, IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}})

	oldDoc, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "status": "pending", "n": int64(1)})
	MaintainOnWrite(ctx, store, "users", nil, &oldDoc)

	newDoc, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "status": "pending", "n": int64(2)})
	if err := MaintainOnWrite(ctx, store, "users", &oldDoc, &newDoc); err != nil {
		t.Fatalf("MaintainOnWrite() error: %v", err)
	}

	def, _, _ := GetIndex(ctx, store, "users", "by_status")
	if def.EntryCount != 1 {
		t.Errorf("EntryCount = %d, want 1 (unchanged indexed field should not add/remove entries)", def.EntryCount)
	}
}

func TestMaintainOnWrite_DeleteRemovesEntry(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateIndex(ctx, store, IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}})

	doc, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "status": "active"})
	MaintainOnWrite(ctx, store, "users", nil, &doc)
	if err := MaintainOnWrite(ctx, store, "users", &doc, nil); err != nil {
		t.Fatalf("MaintainOnWrite(delete) error: %v", err)
	}
	// Note: delete removes the index entry entirely, so there is no
	// document to resolve regardless — no putDocWithID needed here;
	// the assertion below only checks absence.

	def, _, _ := GetIndex(ctx, store, "users", "by_status")
	src, _ := NewIndexScanSource(ctx, store, def, nil)
	if _, ok, _ := src.Next(ctx); ok {
		t.Error("expected no index entries after delete")
	}
}

func TestMaintainOnWrite_IgnoresBuildingIndexes(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	// Directly insert a "Building" catalog entry without going through
	// CreateIndex's backfill, to isolate MaintainOnWrite's own
	// Building-exclusion behavior.
	def := IndexDef{Name: "by_status", Collection: "users", Fields: []string{"status"}, Status: StatusBuilding}
	if err := putCatalogEntry(ctx, store, def); err != nil {
		t.Fatalf("putCatalogEntry() error: %v", err)
	}

	doc, _ := document.FromGoDocument(map[string]interface{}{"_id": "1", "status": "active"})
	if err := MaintainOnWrite(ctx, store, "users", nil, &doc); err != nil {
		t.Fatalf("MaintainOnWrite() error: %v", err)
	}
	putDocWithID(t, store, "users", doc)

	src, _ := NewIndexScanSource(ctx, store, def, nil)
	if _, ok, _ := src.Next(ctx); ok {
		t.Error("expected MaintainOnWrite to skip a Building index")
	}
}

func TestUniqueIndex_ConcurrentInsertsOnlyOneSucceeds(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	CreateIndex(ctx, store, IndexDef{Name: "by_email", Collection: "users", Fields: []string{"email"}, Unique: true})

	const attempts = 20
	results := make(chan error, attempts)
	for i := 0; i < attempts; i++ {
		go func(i int) {
			doc, _ := document.FromGoDocument(map[string]interface{}{
				"_id":   fmt.Sprintf("user-%d", i),
				"email": "shared@example.com",
			})
			results <- MaintainOnWrite(ctx, store, "users", nil, &doc)
		}(i)
	}

	successes := 0
	for i := 0; i < attempts; i++ {
		if err := <-results; err == nil {
			successes++
		} else if !errors.Is(err, ErrUniqueViolation) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	// This is a genuine TOCTOU race test, not a documentation pin: the
	// first version of MaintainOnWrite failed this test roughly 3-in-5
	// runs (two concurrent calls could both pass checkUnique's read
	// before either wrote its entry) until maintain.go added
	// process-wide serialization around the whole check-then-write
	// sequence — see maintainMu's doc comment for the fix and its
	// documented scope (a single-process mutex, not a general
	// multi-key transaction; Milestone 8 provides the latter).
	if successes != 1 {
		t.Errorf("successes = %d, want exactly 1 (unique index must allow only one winner even under concurrent attempts)", successes)
	}
}
