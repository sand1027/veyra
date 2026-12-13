package collection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"veyra/internal/engine/cdc"
	"veyra/internal/engine/document"
	"veyra/internal/engine/indexing"
	"veyra/internal/engine/storage"
)

var (
	// ErrCollectionNotFound is returned by operations that require an
	// existing collection (DropCollection) when it does not exist.
	ErrCollectionNotFound = errors.New("collection: collection not found")
	// ErrCollectionAlreadyExists is returned by CreateCollection when
	// the collection already exists.
	ErrCollectionAlreadyExists = errors.New("collection: collection already exists")
	// ErrDuplicateKey is returned by Insert operations when the
	// document's _id already exists in the collection.
	ErrDuplicateKey = errors.New("collection: duplicate _id")
	// ErrInvalidCollectionName is returned for a malformed collection name.
	ErrInvalidCollectionName = errors.New("collection: invalid collection name")
)

// ValidateName reports whether name is usable as a collection name:
// non-empty, no NUL byte, and not the reserved catalog namespace.
func ValidateName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: name must not be empty", ErrInvalidCollectionName)
	}
	if strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("%w: name must not contain a NUL byte", ErrInvalidCollectionName)
	}
	if name == catalogNamespace {
		return fmt.Errorf("%w: %q is reserved", ErrInvalidCollectionName, name)
	}
	return nil
}

// Collections provides collection management and document CRUD on top
// of one engine/storage.Storage instance (one "database" in
// docs/API_AND_SDK_SPEC.md terms; multi-database naming is layered on
// by the server in Milestone 9 by running one Collections per named
// database, not by this package).
type Collections struct {
	store       *storage.Storage
	mu          sync.Mutex // serializes catalog create/drop against each other (not required for data CRUD, which Storage already serializes correctly)
	broadcaster *cdc.Broadcaster
}

// New wraps store. Every CRUD write also durably appends a change
// event (internal/engine/cdc) in the same atomic WAL transaction as
// the mutation itself, and fans it out live to whatever is currently
// subscribed via CDC() — see crud.go's writeWithChangeEvent.
func New(store *storage.Storage) *Collections {
	return &Collections{store: store, broadcaster: cdc.NewBroadcaster(0, 0)}
}

// CDC returns the change-event broadcaster backing this Collections,
// for a caller (a future Watch RPC handler, or a test) to Subscribe/
// Follow against.
func (c *Collections) CDC() *cdc.Broadcaster { return c.broadcaster }

// CreateCollection creates an empty collection. Returns
// ErrCollectionAlreadyExists if it already exists (including implicitly,
// via a prior InsertOne/InsertMany that auto-created it — see those
// methods' doc comments).
func (c *Collections) CreateCollection(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.createCollectionLocked(ctx, name)
}

func (c *Collections) createCollectionLocked(ctx context.Context, name string) error {
	_, found, err := c.store.Get(ctx, catalogKey(name))
	if err != nil {
		return err
	}
	if found {
		return fmt.Errorf("%w: %q", ErrCollectionAlreadyExists, name)
	}
	return c.store.Put(ctx, catalogKey(name), []byte("1"))
}

// ensureCollectionExists is used by Insert* to implicitly create a
// collection on first write, matching the common document-database
// convention (and the Go SDK usage shown in docs/API_AND_SDK_SPEC.md
// §7, which calls InsertOne directly with no separate "create
// collection" call).
func (c *Collections) ensureCollectionExists(ctx context.Context, name string) error {
	found, err := c.CollectionExists(ctx, name)
	if err != nil {
		return err
	}
	if found {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	err = c.createCollectionLocked(ctx, name)
	if errors.Is(err, ErrCollectionAlreadyExists) {
		return nil // lost a benign race with a concurrent implicit create
	}
	return err
}

// CollectionExists reports whether name has a catalog entry.
func (c *Collections) CollectionExists(ctx context.Context, name string) (bool, error) {
	_, found, err := c.store.Get(ctx, catalogKey(name))
	return found, err
}

// DropCollection deletes a collection's catalog entry and every
// document in it.
func (c *Collections) DropCollection(ctx context.Context, name string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	found, err := c.CollectionExists(ctx, name)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}

	indexes, err := indexing.ListIndexes(ctx, c.store, name)
	if err != nil {
		return err
	}
	for _, idx := range indexes {
		if err := indexing.DropIndex(ctx, c.store, name, idx.Name); err != nil {
			return fmt.Errorf("collection: dropping index %q during collection drop: %w", idx.Name, err)
		}
	}

	keys, err := c.collectionDataKeys(ctx, name)
	if err != nil {
		return err
	}
	for _, k := range keys {
		if err := c.store.Delete(ctx, k); err != nil {
			return fmt.Errorf("collection: deleting document during drop: %w", err)
		}
	}
	return c.store.Delete(ctx, catalogKey(name))
}

// ListCollections returns every existing collection name, sorted.
func (c *Collections) ListCollections(ctx context.Context) ([]string, error) {
	scanner, err := c.store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	prefix := catalogPrefix()
	var names []string
	for scanner.Next() {
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		names = append(names, string(e.Key[len(prefix):]))
	}
	sort.Strings(names)
	return names, nil
}

// collectionDataKeys returns every raw storage key currently holding a
// document in name, via a full scan filtered by that collection's
// prefix — the "collection scan" access path
// (docs/QUERY_ENGINE_DESIGN.md §6.1's fallback, and the only access
// path that exists before Milestone 6 adds indexes).
func (c *Collections) collectionDataKeys(ctx context.Context, name string) ([][]byte, error) {
	scanner, err := c.store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	prefix := dataPrefix(name)
	var keys [][]byte
	for scanner.Next() {
		e := scanner.Entry()
		if bytes.HasPrefix(e.Key, prefix) {
			keys = append(keys, append([]byte(nil), e.Key...))
		}
	}
	return keys, nil
}

// scanDocuments returns every document currently stored in name (a
// full collection scan), decoded. See collectionDataKeys for the
// prefix-matching rationale.
func (c *Collections) scanDocuments(ctx context.Context, name string) ([]document.Document, error) {
	scanner, err := c.store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	prefix := dataPrefix(name)
	var docs []document.Document
	for scanner.Next() {
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		doc, err := document.UnmarshalDocument(e.Value)
		if err != nil {
			return nil, fmt.Errorf("collection: decoding stored document: %w", err)
		}
		docs = append(docs, doc)
	}
	return docs, nil
}
