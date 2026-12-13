// Package transaction implements Veyra's single-node multi-document
// transaction manager: snapshot-isolated reads, buffered writes, and
// optimistic concurrency control (OCC) validated at commit time, per
// docs/TRANSACTIONS_AND_CONCURRENCY.md §3.
//
// Scope, stated plainly per that document's "clearly distinguish
// implemented guarantees from future aspirations" requirement: this
// is Snapshot Isolation, not serializability (write skew is possible
// and not prevented); transactions are single-node only (no
// cross-node two-phase commit); and conflict detection validates the
// write set only, not the read set. All of this is explicit in
// TRANSACTIONS_AND_CONCURRENCY.md and ADR-0005, not something this
// package quietly falls short of without saying so.
package transaction

import "errors"

var (
	// ErrConflict is returned by Commit when another transaction
	// committed a newer version of a key this transaction wrote, since
	// this transaction's snapshot was taken. Retryable — see WithRetry.
	ErrConflict = errors.New("transaction: write-write conflict detected at commit")

	// ErrTooManyKeys is returned when a transaction's write set would
	// exceed Options.MaxKeys (docs/TRANSACTIONS_AND_CONCURRENCY.md
	// §3.2's bounded-size requirement).
	ErrTooManyKeys = errors.New("transaction: exceeds the maximum number of keys per transaction")

	// ErrTimedOut is returned when a transaction has been open longer
	// than Options.MaxDuration.
	ErrTimedOut = errors.New("transaction: exceeded the maximum transaction duration")

	// ErrClosed is returned by any operation on a transaction that has
	// already committed or aborted.
	ErrClosed = errors.New("transaction: transaction is already committed or aborted")

	// ErrEmptyKey is returned by Put/Delete for an empty key, matching
	// engine/storage's own requirement.
	ErrEmptyKey = errors.New("transaction: key must not be empty")
)
