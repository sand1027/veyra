package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"

	"veyra/internal/engine/collection"
	"veyra/internal/engine/storage"
	"veyra/internal/engine/transaction"
)

// Database bundles the per-database engine components a gRPC session
// needs: the storage engine, the CRUD/query/index/aggregation layer,
// and the transaction manager.
type Database struct {
	Name        string
	Store       *storage.Storage
	Collections *collection.Collections
	Txn         *transaction.Manager
}

var validDatabaseName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]*$`)

// DatabaseSet lazily opens and caches one Database per name, each
// rooted at its own subdirectory of rootDir — so veyra-server can host
// multiple named databases (per docs/API_AND_SDK_SPEC.md's connection
// URL carrying a database name) from one process, each with a fully
// independent storage engine instance (no shared mutable state between
// databases, consistent with the tenant-isolation principle in
// docs/DEPLOYMENT_AND_SECURITY.md §10, applied here at the
// local/self-hosted scope rather than cloud).
type DatabaseSet struct {
	mu      sync.Mutex
	rootDir string
	opts    storage.Options
	dbs     map[string]*Database
}

// NewDatabaseSet creates a DatabaseSet rooted at rootDir.
func NewDatabaseSet(rootDir string, opts storage.Options) *DatabaseSet {
	return &DatabaseSet{rootDir: rootDir, opts: opts, dbs: make(map[string]*Database)}
}

// ValidateDatabaseName reports whether name is a safe database
// directory name (alphanumeric/underscore/hyphen, starting with a
// letter) — rejected names never reach the filesystem as a path
// component, closing the obvious path-traversal angle (e.g. "../etc").
func ValidateDatabaseName(name string) error {
	if !validDatabaseName.MatchString(name) {
		return fmt.Errorf("server: invalid database name %q", name)
	}
	return nil
}

// Get returns (opening if necessary) the Database named name.
func (ds *DatabaseSet) Get(ctx context.Context, name string) (*Database, error) {
	if err := ValidateDatabaseName(name); err != nil {
		return nil, err
	}

	ds.mu.Lock()
	defer ds.mu.Unlock()

	if db, ok := ds.dbs[name]; ok {
		return db, nil
	}

	store, err := storage.Open(ctx, filepath.Join(ds.rootDir, name), ds.opts)
	if err != nil {
		return nil, fmt.Errorf("server: opening database %q: %w", name, err)
	}
	db := &Database{
		Name:        name,
		Store:       store,
		Collections: collection.New(store),
		Txn:         transaction.NewManager(store, transaction.Options{}),
	}
	ds.dbs[name] = db
	return db, nil
}

// ListNames returns every database that exists on disk under rootDir
// — not just the ones already opened this session (Get opens lazily
// on first use), since Milestone 13's admin API needs to list
// databases an operator created in a previous process run too.
func (ds *DatabaseSet) ListNames() ([]string, error) {
	entries, err := os.ReadDir(ds.rootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("server: listing databases: %w", err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && validDatabaseName.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Close closes every opened database's storage engine.
func (ds *DatabaseSet) Close() error {
	ds.mu.Lock()
	defer ds.mu.Unlock()
	var firstErr error
	for _, db := range ds.dbs {
		if err := db.Store.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
