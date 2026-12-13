package indexing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"veyra/internal/engine/document"
	"veyra/internal/engine/storage"
)

// Status is an index's lifecycle state, per
// docs/INDEXING_AND_AGGREGATION.md §2: an index is only used by the
// query planner once Ready. Building exists so a (currently
// synchronous) backfill has a state to represent; this implementation
// does CreateIndex's backfill inline rather than as a separately
// resumable background job, so in practice an index is Building only
// for the duration of one CreateIndex call — see CreateIndex's doc
// comment for why that is a documented, acceptable simplification here.
type Status string

const (
	StatusBuilding Status = "building"
	StatusReady    Status = "ready"
)

// IndexDef describes one index.
type IndexDef struct {
	Name       string   `json:"name"`
	Collection string   `json:"collection"`
	Fields     []string `json:"fields"` // ordered; ascending only (see keys.go's doc comment on scope)
	Unique     bool     `json:"unique"`
	Status     Status   `json:"status"`

	// EntryCount is an approximate statistic
	// (docs/INDEXING_AND_AGGREGATION.md §7), updated on each maintained
	// write; not reconciled against drift from a crash mid-update
	// (documented limitation — Milestone 13's admin surface can add a
	// recount operation if that proves to matter in practice).
	EntryCount int `json:"entryCount"`
	UseCount   int `json:"useCount"`
}

var (
	ErrIndexAlreadyExists = errors.New("indexing: index already exists")
	ErrIndexNotFound      = errors.New("indexing: index not found")
	ErrInvalidIndexDef    = errors.New("indexing: invalid index definition")
	ErrUniqueViolation    = errors.New("indexing: unique index violation")
)

// ValidateDef checks that def is structurally usable.
func ValidateDef(def IndexDef) error {
	if def.Name == "" {
		return fmt.Errorf("%w: name must not be empty", ErrInvalidIndexDef)
	}
	if def.Collection == "" {
		return fmt.Errorf("%w: collection must not be empty", ErrInvalidIndexDef)
	}
	if len(def.Fields) == 0 {
		return fmt.Errorf("%w: at least one field is required", ErrInvalidIndexDef)
	}
	seen := make(map[string]bool, len(def.Fields))
	for _, f := range def.Fields {
		if f == "" {
			return fmt.Errorf("%w: field path must not be empty", ErrInvalidIndexDef)
		}
		if seen[f] {
			return fmt.Errorf("%w: duplicate field %q", ErrInvalidIndexDef, f)
		}
		seen[f] = true
	}
	return nil
}

// CreateIndex creates def: validates it, checks for a duplicate name,
// backfills by scanning def.Collection's current documents (enforcing
// uniqueness as it goes, if def.Unique), then marks it Ready.
//
// Documented simplification vs. the fully online build described in
// docs/INDEXING_AND_AGGREGATION.md §2 (backfill + concurrent
// maintenance against writes that land during the backfill): this
// implementation does not yet accept concurrent writes to the
// collection while CreateIndex is running — CreateIndex holds no lock
// over the collection, but any write that commits *during* the
// backfill scan may or may not be picked up depending on timing
// relative to the scan's position, matching the same "collection
// scan sees a point-in-time-ish but not snapshot-isolated view"
// property engine/storage's Scanner already has (no MVCC snapshots
// exist until Milestone 8). This is acceptable for Milestone 6's
// scope and is revisited once Milestone 8 gives CreateIndex a real
// snapshot to backfill from.
func CreateIndex(ctx context.Context, store *storage.Storage, def IndexDef) error {
	if err := ValidateDef(def); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if _, found, err := store.Get(ctx, indexCatalogKey(def.Collection, def.Name)); err != nil {
		return err
	} else if found {
		return fmt.Errorf("%w: %q on collection %q", ErrIndexAlreadyExists, def.Name, def.Collection)
	}

	def.Status = StatusBuilding
	def.EntryCount = 0
	if err := putCatalogEntry(ctx, store, def); err != nil {
		return err
	}

	count, err := backfill(ctx, store, def)
	if err != nil {
		// Leave the catalog entry absent-of-success: remove the
		// Building placeholder so CreateIndex can be retried cleanly
		// rather than leaving a permanently stuck "building" entry.
		store.Delete(ctx, indexCatalogKey(def.Collection, def.Name))
		return err
	}

	def.Status = StatusReady
	def.EntryCount = count
	return putCatalogEntry(ctx, store, def)
}

func backfill(ctx context.Context, store *storage.Storage, def IndexDef) (int, error) {
	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return 0, err
	}
	prefix := encodeNamePrefix(def.Collection)

	count := 0
	for scanner.Next() {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		doc, err := document.UnmarshalDocument(e.Value)
		if err != nil {
			return count, fmt.Errorf("indexing: decoding document during backfill: %w", err)
		}
		if err := writeIndexEntry(ctx, store, def, doc); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func putCatalogEntry(ctx context.Context, store *storage.Storage, def IndexDef) error {
	encoded, err := json.Marshal(def)
	if err != nil {
		return fmt.Errorf("indexing: encoding index catalog entry: %w", err)
	}
	return store.Put(ctx, indexCatalogKey(def.Collection, def.Name), encoded)
}

// DropIndex removes def's catalog entry and every one of its index
// entries.
func DropIndex(ctx context.Context, store *storage.Storage, collectionName, indexName string) error {
	def, found, err := GetIndex(ctx, store, collectionName, indexName)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: %q on collection %q", ErrIndexNotFound, indexName, collectionName)
	}

	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return err
	}
	prefix := indexEntryPrefix(collectionName, indexName)
	var keys [][]byte
	for scanner.Next() {
		e := scanner.Entry()
		if bytes.HasPrefix(e.Key, prefix) {
			keys = append(keys, append([]byte(nil), e.Key...))
		}
	}
	for _, k := range keys {
		if err := store.Delete(ctx, k); err != nil {
			return fmt.Errorf("indexing: deleting index entry during drop: %w", err)
		}
	}
	_ = def
	return store.Delete(ctx, indexCatalogKey(collectionName, indexName))
}

// GetIndex returns collectionName's indexName definition, if it exists.
func GetIndex(ctx context.Context, store *storage.Storage, collectionName, indexName string) (IndexDef, bool, error) {
	raw, found, err := store.Get(ctx, indexCatalogKey(collectionName, indexName))
	if err != nil || !found {
		return IndexDef{}, found, err
	}
	var def IndexDef
	if err := json.Unmarshal(raw, &def); err != nil {
		return IndexDef{}, false, fmt.Errorf("indexing: decoding index catalog entry: %w", err)
	}
	return def, true, nil
}

// ListIndexes returns every index defined on collectionName, sorted by name.
func ListIndexes(ctx context.Context, store *storage.Storage, collectionName string) ([]IndexDef, error) {
	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	prefix := indexCatalogPrefixForCollection(collectionName)
	var defs []IndexDef
	for scanner.Next() {
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		var def IndexDef
		if err := json.Unmarshal(e.Value, &def); err != nil {
			return nil, fmt.Errorf("indexing: decoding index catalog entry: %w", err)
		}
		defs = append(defs, def)
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].Name < defs[j].Name })
	return defs, nil
}

// ReadyIndexesFor returns only the Ready indexes on collectionName —
// what the query planner (engine/collection) and write-path
// maintenance (maintain.go) should actually use/update. A Building
// index is intentionally excluded from planner consideration
// (docs/INDEXING_AND_AGGREGATION.md §6) and from write-path
// maintenance too, since CreateIndex's own backfill is the only writer
// touching a Building index's entries in this implementation.
func ReadyIndexesFor(ctx context.Context, store *storage.Storage, collectionName string) ([]IndexDef, error) {
	all, err := ListIndexes(ctx, store, collectionName)
	if err != nil {
		return nil, err
	}
	var ready []IndexDef
	for _, d := range all {
		if d.Status == StatusReady {
			ready = append(ready, d)
		}
	}
	return ready, nil
}

// RebuildIndex drops and recreates indexName's entries from the
// collection's current data, per
// docs/INDEXING_AND_AGGREGATION.md §5 — used after suspected
// corruption or (in a future milestone) a field-encoding format
// change. The index stays visible under its existing definition
// during rebuild in the full design; this implementation rebuilds via
// drop-then-recreate instead of a shadow-index swap (documented
// simplification: the index is briefly absent from the catalog mid-
// rebuild, so a concurrent query cannot use it during that window —
// acceptable for Milestone 6, revisited if that gap matters in
// practice).
func RebuildIndex(ctx context.Context, store *storage.Storage, collectionName, indexName string) error {
	def, found, err := GetIndex(ctx, store, collectionName, indexName)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: %q on collection %q", ErrIndexNotFound, indexName, collectionName)
	}
	if err := DropIndex(ctx, store, collectionName, indexName); err != nil {
		return err
	}
	return CreateIndex(ctx, store, IndexDef{
		Name:       def.Name,
		Collection: def.Collection,
		Fields:     def.Fields,
		Unique:     def.Unique,
	})
}
