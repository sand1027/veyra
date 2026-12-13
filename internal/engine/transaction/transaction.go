package transaction

import (
	"context"
	"fmt"
	"sync"
	"time"

	"veyra/internal/engine/storage"
	"veyra/internal/engine/wal"
)

type pendingWrite struct {
	recType wal.RecordType
	value   []byte
}

// Transaction is a single, in-progress multi-document transaction.
// All reads are served from a fixed snapshot taken at Begin; all
// writes are buffered in memory and only become durable (or even
// validated against concurrent commits) at Commit — nothing is
// written to the WAL until then, which is exactly why Abort needs no
// on-disk undo (docs/TRANSACTIONS_AND_CONCURRENCY.md §3.7).
//
// A Transaction is safe for concurrent use by multiple goroutines
// (guarded by an internal mutex), though the typical and recommended
// usage is single-goroutine, sequential operations within one
// WithRetry callback.
type Transaction struct {
	store *storage.Storage
	opts  Options

	snapshotSeq uint64
	startTime   time.Time

	mu       sync.Mutex
	writes   map[string]*pendingWrite
	keyOrder []string // preserves first-write order for deterministic WAL op ordering
	done     bool
}

// Get reads key, honoring read-your-own-writes within this
// transaction (a key this transaction already wrote is served from
// its own write buffer, not re-read from storage) and otherwise
// reading from this transaction's fixed snapshot.
func (t *Transaction) Get(ctx context.Context, key []byte) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.done {
		return nil, false, ErrClosed
	}
	if err := t.checkDeadlineLocked(); err != nil {
		return nil, false, err
	}

	if w, ok := t.writes[string(key)]; ok {
		if w.recType == wal.RecordDelete {
			return nil, false, nil
		}
		return w.value, true, nil
	}

	return t.store.GetAtSnapshot(ctx, key, t.snapshotSeq)
}

// Put buffers a write; it is not visible to any other transaction or
// to a non-transactional Get until Commit succeeds.
func (t *Transaction) Put(ctx context.Context, key, value []byte) error {
	return t.bufferWrite(ctx, key, wal.RecordPut, value)
}

// Delete buffers a tombstone.
func (t *Transaction) Delete(ctx context.Context, key []byte) error {
	return t.bufferWrite(ctx, key, wal.RecordDelete, nil)
}

func (t *Transaction) bufferWrite(ctx context.Context, key []byte, recType wal.RecordType, value []byte) error {
	if len(key) == 0 {
		return ErrEmptyKey
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.done {
		return ErrClosed
	}
	if err := t.checkDeadlineLocked(); err != nil {
		return err
	}

	k := string(key)
	if _, exists := t.writes[k]; !exists {
		if len(t.writes) >= t.opts.MaxKeys {
			return fmt.Errorf("%w: limit is %d", ErrTooManyKeys, t.opts.MaxKeys)
		}
		t.keyOrder = append(t.keyOrder, k)
	}
	t.writes[k] = &pendingWrite{recType: recType, value: value}
	return nil
}

// Commit validates every written key against concurrent commits
// (optimistic concurrency control: has anyone else committed a newer
// version of this key since my snapshot?) and, if validation passes,
// durably commits every buffered write as one atomic transaction via
// storage.Storage.WriteTxn. On a conflict, the transaction is left
// closed (not retried automatically — see WithRetry for that) and
// ErrConflict is returned; the caller is expected to retry with a new
// transaction.
func (t *Transaction) Commit(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.done {
		return ErrClosed
	}
	if err := t.checkDeadlineLocked(); err != nil {
		t.done = true
		return err
	}

	if len(t.keyOrder) == 0 {
		t.done = true
		return nil // nothing to commit; not an error
	}

	// OCC validation: re-check each written key's current committed
	// seq against this transaction's snapshot
	// (docs/TRANSACTIONS_AND_CONCURRENCY.md §3.4). Only the write set
	// is validated, not the read set — snapshot isolation, not
	// serializability, exactly as documented at the top of this
	// package.
	for _, k := range t.keyOrder {
		// GetWithSeq reports found=false both for "never existed" and
		// for "currently a tombstone" — but it still returns the real
		// seq of whatever it last saw (0 only for "truly never
		// existed"). That single number is all OCC needs: *any* commit
		// of *any* kind (update or delete) with a seq greater than our
		// snapshot is a conflict, regardless of whether the current
		// state happens to be "found" or "deleted". This also means a
		// key deleted by someone else after our snapshot correctly
		// conflicts with our write to it, not just a key *updated*
		// after our snapshot.
		_, seq, _, err := t.store.GetWithSeq(ctx, []byte(k))
		if err != nil {
			t.done = true
			return fmt.Errorf("transaction: validating key %q at commit: %w", k, err)
		}
		if seq > t.snapshotSeq {
			t.done = true
			return fmt.Errorf("%w: key %q was modified (seq %d) after this transaction's snapshot (seq %d)", ErrConflict, k, seq, t.snapshotSeq)
		}
	}

	ops := make([]wal.TxnOp, 0, len(t.keyOrder))
	for _, k := range t.keyOrder {
		w := t.writes[k]
		ops = append(ops, wal.TxnOp{Type: w.recType, Key: []byte(k), Value: w.value})
	}

	if _, err := t.store.WriteTxn(ctx, ops); err != nil {
		t.done = true
		return fmt.Errorf("transaction: commit failed: %w", err)
	}

	t.done = true
	return nil
}

// Abort discards every buffered write. Since nothing was ever written
// to the WAL, there is no on-disk state to undo
// (docs/TRANSACTIONS_AND_CONCURRENCY.md §3.7).
func (t *Transaction) Abort(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.done {
		return ErrClosed
	}
	t.done = true
	t.writes = nil
	t.keyOrder = nil
	return nil
}

func (t *Transaction) checkDeadlineLocked() error {
	if time.Since(t.startTime) > t.opts.MaxDuration {
		return fmt.Errorf("%w: open for %s, limit is %s", ErrTimedOut, time.Since(t.startTime), t.opts.MaxDuration)
	}
	return nil
}
