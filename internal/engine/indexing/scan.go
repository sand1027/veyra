package indexing

import (
	"bytes"
	"context"
	"fmt"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
	"veyra/internal/engine/storage"
)

// indexScanSource is a query.DocumentSource that walks one index's
// entries within a given encoded prefix range, resolving each to its
// full document via the collection's primary keyspace — the "index
// scan" physical access path from docs/QUERY_ENGINE_DESIGN.md §7.
type indexScanSource struct {
	store   *storage.Storage
	scanner *storage.Scanner
	prefix  []byte

	collection string
}

// NewIndexScanSource returns a query.DocumentSource over def's entries
// whose encoded leading field values match equalityPrefix exactly
// (the bytes produced by EncodeEqualityPrefix for however many of
// def.Fields have an equality constraint in the query). An empty
// equalityPrefix scans the whole index (still useful: it's sorted by
// the index's fields, which is more than a raw collection scan
// guarantees).
func NewIndexScanSource(ctx context.Context, store *storage.Storage, def IndexDef, equalityPrefix []byte) (query.DocumentSource, error) {
	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	prefix := indexEntryPrefix(def.Collection, def.Name)
	prefix = append(prefix, equalityPrefix...)
	return &indexScanSource{store: store, scanner: scanner, prefix: prefix, collection: def.Collection}, nil
}

func (s *indexScanSource) Next(ctx context.Context) (document.Document, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		if !s.scanner.Next() {
			return document.Document{}, false, nil
		}
		e := s.scanner.Entry()
		if !bytes.HasPrefix(e.Key, s.prefix) {
			continue
		}
		docID := string(e.Value)
		raw, found, err := s.store.Get(ctx, collectionDataKey(s.collection, docID))
		if err != nil {
			return document.Document{}, false, err
		}
		if !found {
			// The index entry outlived its document (should not
			// happen given synchronous maintenance, but defensively
			// skip rather than fail the whole scan over one stale
			// entry — e.g. a crash between removing the old data key
			// and this index entry update in a future milestone that
			// changes write ordering would surface here).
			continue
		}
		doc, err := document.UnmarshalDocument(raw)
		if err != nil {
			return document.Document{}, false, fmt.Errorf("indexing: decoding document found via index scan: %w", err)
		}
		return doc, true, nil
	}
}

func (s *indexScanSource) Close() error { return nil }
