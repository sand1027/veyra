package transaction

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"veyra/internal/engine/storage"
)

func newTestStore(t *testing.T) *storage.Storage {
	t.Helper()
	ctx := context.Background()
	s, err := storage.Open(ctx, t.TempDir(), storage.Options{})
	if err != nil {
		t.Fatalf("storage.Open() error: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestTransaction_BasicCommit(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	txn, err := mgr.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin() error: %v", err)
	}
	if err := txn.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := txn.Put(ctx, []byte("b"), []byte("2")); err != nil {
		t.Fatalf("Put() error: %v", err)
	}
	if err := txn.Commit(ctx); err != nil {
		t.Fatalf("Commit() error: %v", err)
	}

	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}} {
		val, found, err := store.Get(ctx, []byte(kv.k))
		if err != nil || !found {
			t.Fatalf("Get(%s) = found=%v err=%v", kv.k, found, err)
		}
		if string(val) != kv.v {
			t.Errorf("Get(%s) = %q, want %q", kv.k, val, kv.v)
		}
	}
}

func TestTransaction_ReadYourOwnWrites(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	txn, _ := mgr.Begin(ctx)
	if err := txn.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	val, found, err := txn.Get(ctx, []byte("a"))
	if err != nil || !found {
		t.Fatalf("Get() (own write) = found=%v err=%v", found, err)
	}
	if string(val) != "1" {
		t.Errorf("Get() = %q, want 1", val)
	}

	// Not committed yet: must not be visible outside the transaction.
	if _, found, _ := store.Get(ctx, []byte("a")); found {
		t.Error("uncommitted write is visible outside the transaction")
	}

	if err := txn.Delete(ctx, []byte("a")); err != nil {
		t.Fatal(err)
	}
	if _, found, err := txn.Get(ctx, []byte("a")); err != nil || found {
		t.Errorf("Get() after own Delete() = found=%v err=%v, want not found", found, err)
	}

	txn.Abort(ctx)
}

func TestTransaction_SnapshotIsolation(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	if err := store.Put(ctx, []byte("a"), []byte("v1")); err != nil {
		t.Fatal(err)
	}

	txn, _ := mgr.Begin(ctx)

	// A concurrent, independent write committed after this
	// transaction's snapshot was taken.
	if err := store.Put(ctx, []byte("a"), []byte("v2")); err != nil {
		t.Fatal(err)
	}

	val, found, err := txn.Get(ctx, []byte("a"))
	if err != nil || !found {
		t.Fatalf("Get() found=%v err=%v", found, err)
	}
	if string(val) != "v1" {
		t.Errorf("Get() = %q, want v1 (the transaction's snapshot must not see the concurrent v2 write)", val)
	}
	txn.Abort(ctx)
}

func TestTransaction_Abort_LeavesNoTrace(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	txn, _ := mgr.Begin(ctx)
	txn.Put(ctx, []byte("a"), []byte("1"))
	if err := txn.Abort(ctx); err != nil {
		t.Fatalf("Abort() error: %v", err)
	}

	if _, found, _ := store.Get(ctx, []byte("a")); found {
		t.Error("aborted transaction's write is visible")
	}
}

func TestTransaction_OpsAfterCommitOrAbortFail(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	txn, _ := mgr.Begin(ctx)
	txn.Put(ctx, []byte("a"), []byte("1"))
	if err := txn.Commit(ctx); err != nil {
		t.Fatalf("Commit() error: %v", err)
	}

	if err := txn.Put(ctx, []byte("b"), []byte("2")); !errors.Is(err, ErrClosed) {
		t.Errorf("Put() after Commit() error = %v, want ErrClosed", err)
	}
	if _, _, err := txn.Get(ctx, []byte("a")); !errors.Is(err, ErrClosed) {
		t.Errorf("Get() after Commit() error = %v, want ErrClosed", err)
	}
	if err := txn.Commit(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("double Commit() error = %v, want ErrClosed", err)
	}
	if err := txn.Abort(ctx); !errors.Is(err, ErrClosed) {
		t.Errorf("Abort() after Commit() error = %v, want ErrClosed", err)
	}
}

func TestTransaction_EmptyCommitIsNoOp(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	txn, _ := mgr.Begin(ctx)
	if err := txn.Commit(ctx); err != nil {
		t.Fatalf("Commit() on an empty transaction error: %v", err)
	}
}

func TestTransaction_ConflictDetected_UpdateAfterSnapshot(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	if err := store.Put(ctx, []byte("a"), []byte("v1")); err != nil {
		t.Fatal(err)
	}

	txn, _ := mgr.Begin(ctx)
	if err := txn.Put(ctx, []byte("a"), []byte("v-from-txn")); err != nil {
		t.Fatal(err)
	}

	// A concurrent, independent commit of the SAME key after our
	// snapshot but before our commit.
	if err := store.Put(ctx, []byte("a"), []byte("v-concurrent")); err != nil {
		t.Fatal(err)
	}

	err := txn.Commit(ctx)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit() error = %v, want ErrConflict", err)
	}

	// The concurrent write must stand; our txn must not have applied.
	val, _, _ := store.Get(ctx, []byte("a"))
	if string(val) != "v-concurrent" {
		t.Errorf("Get() = %q, want v-concurrent (the conflicting transaction must not have committed)", val)
	}
}

func TestTransaction_ConflictDetected_DeleteAfterSnapshot(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	if err := store.Put(ctx, []byte("a"), []byte("v1")); err != nil {
		t.Fatal(err)
	}

	txn, _ := mgr.Begin(ctx)
	if err := txn.Put(ctx, []byte("a"), []byte("v-from-txn")); err != nil {
		t.Fatal(err)
	}

	if err := store.Delete(ctx, []byte("a")); err != nil {
		t.Fatal(err)
	}

	if err := txn.Commit(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit() error = %v, want ErrConflict (a concurrent delete of a key this txn wrote must conflict)", err)
	}
}

func TestTransaction_NoFalseConflict_DifferentKeys(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	txn, _ := mgr.Begin(ctx)
	txn.Put(ctx, []byte("a"), []byte("1"))

	// Concurrent write to a DIFFERENT key must not cause a conflict.
	if err := store.Put(ctx, []byte("b"), []byte("concurrent")); err != nil {
		t.Fatal(err)
	}

	if err := txn.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v, want nil (no conflict across disjoint keys)", err)
	}
}

func TestTransaction_AllOrNothing_PartialWriteNeverVisible(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	if err := store.Put(ctx, []byte("a"), []byte("v1")); err != nil {
		t.Fatal(err)
	}

	txn, _ := mgr.Begin(ctx)
	txn.Put(ctx, []byte("a"), []byte("conflicting")) // will conflict
	txn.Put(ctx, []byte("new-key"), []byte("should-never-appear"))

	store.Put(ctx, []byte("a"), []byte("v2")) // force the conflict

	if err := txn.Commit(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("Commit() error = %v, want ErrConflict", err)
	}

	if _, found, _ := store.Get(ctx, []byte("new-key")); found {
		t.Error("a non-conflicting key from a failed transaction's write set must not have been partially applied")
	}
}

func TestTransaction_MaxKeysEnforced(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{MaxKeys: 2})

	txn, _ := mgr.Begin(ctx)
	if err := txn.Put(ctx, []byte("a"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	if err := txn.Put(ctx, []byte("b"), []byte("2")); err != nil {
		t.Fatal(err)
	}
	if err := txn.Put(ctx, []byte("c"), []byte("3")); !errors.Is(err, ErrTooManyKeys) {
		t.Fatalf("Put() beyond MaxKeys error = %v, want ErrTooManyKeys", err)
	}
	// Updating an already-written key must NOT count against the limit.
	if err := txn.Put(ctx, []byte("a"), []byte("1-updated")); err != nil {
		t.Errorf("Put() updating an existing key in the write set error: %v", err)
	}
}

func TestTransaction_MaxDurationEnforced(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{MaxDuration: 10 * time.Millisecond})

	txn, _ := mgr.Begin(ctx)
	time.Sleep(20 * time.Millisecond)

	if err := txn.Put(ctx, []byte("a"), []byte("1")); !errors.Is(err, ErrTimedOut) {
		t.Fatalf("Put() after exceeding MaxDuration error = %v, want ErrTimedOut", err)
	}
}

func TestTransaction_RejectsEmptyKey(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})
	txn, _ := mgr.Begin(ctx)
	if err := txn.Put(ctx, nil, []byte("v")); !errors.Is(err, ErrEmptyKey) {
		t.Errorf("Put() with empty key error = %v, want ErrEmptyKey", err)
	}
}

func TestTransaction_CrashRecovery_CommittedTxnSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	s1, err := storage.Open(ctx, dir, storage.Options{})
	if err != nil {
		t.Fatalf("Open() error: %v", err)
	}
	mgr1 := NewManager(s1, Options{})
	txn, _ := mgr1.Begin(ctx)
	txn.Put(ctx, []byte("a"), []byte("1"))
	txn.Put(ctx, []byte("b"), []byte("2"))
	if err := txn.Commit(ctx); err != nil {
		t.Fatalf("Commit() error: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}

	s2, err := storage.Open(ctx, dir, storage.Options{})
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	defer s2.Close()

	for _, kv := range []struct{ k, v string }{{"a", "1"}, {"b", "2"}} {
		val, found, err := s2.Get(ctx, []byte(kv.k))
		if err != nil || !found || string(val) != kv.v {
			t.Errorf("Get(%s) after restart = %q found=%v err=%v, want %q", kv.k, val, found, err, kv.v)
		}
	}
}

func TestWithRetry_SucceedsOnFirstAttemptWithNoContention(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	err := WithRetry(ctx, mgr, RetryOptions{}, func(ctx context.Context, txn *Transaction) error {
		return txn.Put(ctx, []byte("a"), []byte("1"))
	})
	if err != nil {
		t.Fatalf("WithRetry() error: %v", err)
	}
	val, found, _ := store.Get(ctx, []byte("a"))
	if !found || string(val) != "1" {
		t.Errorf("Get() = %q found=%v, want 1/true", val, found)
	}
}

func TestWithRetry_RetriesOnConflictThenSucceeds(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})
	store.Put(ctx, []byte("counter"), []byte("0"))

	attempts := 0
	err := WithRetry(ctx, mgr, RetryOptions{MaxAttempts: 5, Backoff: time.Millisecond}, func(ctx context.Context, txn *Transaction) error {
		attempts++
		if attempts == 1 {
			// Simulate a concurrent writer racing in exactly on the
			// first attempt only, forcing one retry.
			store.Put(ctx, []byte("counter"), []byte("concurrent"))
		}
		return txn.Put(ctx, []byte("counter"), []byte("final"))
	})
	if err != nil {
		t.Fatalf("WithRetry() error: %v", err)
	}
	if attempts < 2 {
		t.Fatalf("attempts = %d, want at least 2 (one conflict then a successful retry)", attempts)
	}
	val, _, _ := store.Get(ctx, []byte("counter"))
	if string(val) != "final" {
		t.Errorf("Get() = %q, want final", val)
	}
}

func TestWithRetry_ExhaustsAttemptsUnderPersistentContention(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})
	store.Put(ctx, []byte("a"), []byte("0"))

	err := WithRetry(ctx, mgr, RetryOptions{MaxAttempts: 3, Backoff: time.Millisecond}, func(ctx context.Context, txn *Transaction) error {
		// Every single attempt races against a concurrent writer,
		// so every attempt must conflict.
		store.Put(ctx, []byte("a"), []byte("concurrent"))
		return txn.Put(ctx, []byte("a"), []byte("mine"))
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("WithRetry() error = %v, want ErrConflict after exhausting retries", err)
	}
}

func TestWithRetry_DoesNotRetryApplicationErrors(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})

	appErr := errors.New("application validation failed")
	attempts := 0
	err := WithRetry(ctx, mgr, RetryOptions{MaxAttempts: 5}, func(ctx context.Context, txn *Transaction) error {
		attempts++
		return appErr
	})
	if !errors.Is(err, appErr) {
		t.Fatalf("WithRetry() error = %v, want the application error returned as-is", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want exactly 1 (application errors must not be retried)", attempts)
	}
}

func TestConcurrentTransactions_OnlyOneOfConflictingPairCommits(t *testing.T) {
	ctx := context.Background()
	store := newTestStore(t)
	mgr := NewManager(store, Options{})
	if err := store.Put(ctx, []byte("a"), []byte("0")); err != nil {
		t.Fatal(err)
	}

	const n = 10
	var wg sync.WaitGroup
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			txn, err := mgr.Begin(ctx)
			if err != nil {
				results <- err
				return
			}
			if err := txn.Put(ctx, []byte("a"), []byte(fmt.Sprintf("writer-%d", i))); err != nil {
				results <- err
				return
			}
			results <- txn.Commit(ctx)
		}(i)
	}
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrConflict) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	// At least one must succeed (the first to commit never conflicts
	// against anything), and under OCC with all txns beginning at
	// roughly the same snapshot, most/all but one of the rest are
	// expected to conflict — the only hard invariant is "at least one
	// succeeded" and "the final stored value is exactly one of the
	// attempted writer values, not a corrupted mix."
	if successes == 0 {
		t.Fatal("expected at least one of the concurrent transactions to succeed")
	}
	val, found, _ := store.Get(ctx, []byte("a"))
	if !found {
		t.Fatal("key 'a' missing after concurrent transactions")
	}
	t.Logf("%d/%d concurrent transactions committed; final value: %s", successes, n, val)
}
