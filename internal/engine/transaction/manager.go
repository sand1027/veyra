package transaction

import (
	"context"
	"time"

	"veyra/internal/engine/storage"
)

// DefaultMaxKeys and DefaultMaxDuration match the bounds documented in
// docs/TRANSACTIONS_AND_CONCURRENCY.md §3.2.
const (
	DefaultMaxKeys     = 1000
	DefaultMaxDuration = 10 * time.Second
)

// Options bounds a transaction's size and duration.
type Options struct {
	MaxKeys     int
	MaxDuration time.Duration
}

func (o Options) withDefaults() Options {
	if o.MaxKeys <= 0 {
		o.MaxKeys = DefaultMaxKeys
	}
	if o.MaxDuration <= 0 {
		o.MaxDuration = DefaultMaxDuration
	}
	return o
}

// Manager creates transactions against one Storage instance.
type Manager struct {
	store *storage.Storage
	opts  Options
}

// NewManager creates a Manager.
func NewManager(store *storage.Storage, opts Options) *Manager {
	return &Manager{store: store, opts: opts.withDefaults()}
}

// Begin starts a new transaction, fixing its read snapshot at the
// current highest committed sequence number
// (docs/TRANSACTIONS_AND_CONCURRENCY.md §3.3).
func (m *Manager) Begin(ctx context.Context) (*Transaction, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Transaction{
		store:       m.store,
		opts:        m.opts,
		snapshotSeq: m.store.CurrentSeq(),
		startTime:   time.Now(),
		writes:      make(map[string]*pendingWrite),
	}, nil
}
