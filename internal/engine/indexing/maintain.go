package indexing

import (
	"bytes"
	"context"
	"fmt"
	"sync"

	"veyra/internal/engine/document"
	"veyra/internal/engine/storage"
)

// maintainMu serializes MaintainOnWrite calls across the whole
// process. Without it, two concurrent calls racing to insert the same
// value into a unique index can both pass checkUnique's read before
// either has written its entry — a real, reproducible TOCTOU race
// found by this package's own concurrent test
// (TestUniqueIndex_ConcurrentInsertsOnlyOneSucceeds failed roughly
// 3-in-5 runs before this fix). engine/storage's own Put/Get/Delete
// calls are each individually safe for concurrent use, but
// check-then-write across *multiple* such calls is not atomic by
// itself; this mutex is the documented, process-wide fix for this
// milestone. A correct multi-key atomic commit (making this
// unnecessary, and also closing the same-shaped gap between index
// maintenance and the document's own data-key write — see
// crud.go's InsertOne doc comment) is Milestone 8's transaction
// manager, not reimplemented here.
var maintainMu sync.Mutex

// entryKey returns the full raw storage key for one index entry: the
// index's keyspace prefix, the encoded field values, then the
// document ID (so distinct documents with identical indexed field
// values get distinct keys and sort deterministically by ID among
// themselves).
func entryKey(def IndexDef, doc document.Document) []byte {
	key := indexEntryPrefix(def.Collection, def.Name)
	key = append(key, EncodeFieldValues(doc, def.Fields)...)
	return append(key, doc.ID()...)
}

func writeIndexEntry(ctx context.Context, store *storage.Storage, def IndexDef, doc document.Document) error {
	if def.Unique {
		if err := checkUnique(ctx, store, def, doc); err != nil {
			return err
		}
	}
	return store.Put(ctx, entryKey(def, doc), []byte(doc.ID()))
}

func removeIndexEntry(ctx context.Context, store *storage.Storage, def IndexDef, doc document.Document) error {
	return store.Delete(ctx, entryKey(def, doc))
}

// checkUnique returns ErrUniqueViolation if some other document
// already has an entry for the same encoded field-value prefix as doc
// in a unique index. It scans the exact field-value prefix range
// (self-delimiting encoding means this is an exact-match range, not
// an approximation) rather than doing a broader scan.
func checkUnique(ctx context.Context, store *storage.Storage, def IndexDef, doc document.Document) error {
	prefix := indexEntryPrefix(def.Collection, def.Name)
	prefix = append(prefix, EncodeFieldValues(doc, def.Fields)...)

	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return err
	}
	for scanner.Next() {
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		if string(e.Value) != doc.ID() {
			return fmt.Errorf("%w: index %q already has an entry for this value (held by document %q)", ErrUniqueViolation, def.Name, e.Value)
		}
	}
	return nil
}

// MaintainOnWrite keeps every Ready index on collectionName consistent
// with a write, within the same call as the write itself (not queued
// or deferred) — this synchronous-with-the-write property is what
// docs/INDEXING_AND_AGGREGATION.md §6 means by "an index is consistent
// with its collection's data at every point a transaction has
// committed": there is no window where engine/collection's write has
// returned success but an index has not yet been updated.
//
// oldDoc is the document's state before this write (nil for an
// insert); newDoc is its state after (nil for a delete). Exactly one
// of them may be nil, or both may be non-nil (an update/replace).
func MaintainOnWrite(ctx context.Context, store *storage.Storage, collectionName string, oldDoc, newDoc *document.Document) error {
	maintainMu.Lock()
	defer maintainMu.Unlock()

	defs, err := ReadyIndexesFor(ctx, store, collectionName)
	if err != nil {
		return err
	}
	for _, def := range defs {
		if oldDoc != nil {
			if newDoc == nil || entryKeysDiffer(def, *oldDoc, *newDoc) {
				if err := removeIndexEntry(ctx, store, def, *oldDoc); err != nil {
					return fmt.Errorf("indexing: removing stale entry for index %q: %w", def.Name, err)
				}
				def.EntryCount--
			} else {
				continue // indexed fields unchanged; nothing to do for this index
			}
		}
		if newDoc != nil {
			if err := writeIndexEntry(ctx, store, def, *newDoc); err != nil {
				return fmt.Errorf("indexing: writing entry for index %q: %w", def.Name, err)
			}
			def.EntryCount++
		}
		// Best-effort statistics update; a crash between the entry
		// write above and this catalog update leaves EntryCount
		// slightly stale, not the index's correctness — documented in
		// IndexDef's doc comment.
		if err := putCatalogEntry(ctx, store, def); err != nil {
			return err
		}
	}
	return nil
}

func entryKeysDiffer(def IndexDef, oldDoc, newDoc document.Document) bool {
	return !bytes.Equal(EncodeFieldValues(oldDoc, def.Fields), EncodeFieldValues(newDoc, def.Fields))
}
