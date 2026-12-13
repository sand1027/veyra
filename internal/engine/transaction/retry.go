package transaction

import (
	"context"
	"errors"
	"time"
)

// RetryOptions configures WithRetry.
type RetryOptions struct {
	MaxAttempts int           // default 3, matching docs/API_AND_SDK_SPEC.md §7's documented SDK retry count
	Backoff     time.Duration // delay before each retry; default 10ms
	TxnOptions  Options
}

func (o RetryOptions) withDefaults() RetryOptions {
	if o.MaxAttempts <= 0 {
		o.MaxAttempts = 3
	}
	if o.Backoff <= 0 {
		o.Backoff = 10 * time.Millisecond
	}
	return o
}

// WithRetry runs fn inside a new transaction, retrying on ErrConflict
// up to MaxAttempts times with a fixed backoff between attempts — the
// engine-level primitive behind the retryable transaction helper
// docs/API_AND_SDK_SPEC.md §7 describes the Go SDK exposing
// (`client.WithTransaction`); the SDK (Milestone 9) will call into
// this rather than reimplementing retry logic.
//
// fn receives the transaction and must call neither Commit nor Abort
// itself — WithRetry commits on a nil return and aborts on a non-nil
// one, retrying only for ErrConflict (any other error from fn is
// returned immediately, un-retried, since it represents an
// application-level decision to fail, not a transient commit race).
func WithRetry(ctx context.Context, mgr *Manager, opts RetryOptions, fn func(ctx context.Context, txn *Transaction) error) error {
	opts = opts.withDefaults()

	var lastErr error
	for attempt := 0; attempt < opts.MaxAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(opts.Backoff):
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		txn, err := mgr.beginWithOptions(ctx, opts.TxnOptions)
		if err != nil {
			return err
		}

		if err := fn(ctx, txn); err != nil {
			txn.Abort(ctx)
			return err
		}

		err = txn.Commit(ctx)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrConflict) {
			return err
		}
		lastErr = err
	}
	return lastErr
}

// beginWithOptions lets WithRetry pass per-call Options without
// mutating the shared Manager.
func (m *Manager) beginWithOptions(ctx context.Context, opts Options) (*Transaction, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	merged := opts.withDefaults()
	if opts == (Options{}) {
		merged = m.opts
	}
	return &Transaction{
		store:       m.store,
		opts:        merged,
		snapshotSeq: m.store.CurrentSeq(),
		startTime:   time.Now(),
		writes:      make(map[string]*pendingWrite),
	}, nil
}
