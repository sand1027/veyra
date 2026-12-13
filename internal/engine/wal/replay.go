package wal

import (
	"context"
	"fmt"
)

// ReplayInfo summarizes a replay pass.
type ReplayInfo struct {
	// LastLSN is the highest LSN successfully replayed (0 if none).
	LastLSN uint64
	// RecordCount is how many Put/Delete records were replayed
	// (TXN_BEGIN/COMMIT/ABORT framing records are not themselves
	// passed to the replay callback, see Replay's doc comment).
	RecordCount int
	// Truncated reports whether replay stopped before the physical end
	// of the WAL directory's data because a torn/corrupt record was
	// encountered, OR because a transaction's TXN_BEGIN was found with
	// no matching TXN_COMMIT before the data ended (an incomplete
	// transaction, discarded per
	// docs/TRANSACTIONS_AND_CONCURRENCY.md §3.9) — informational for
	// callers that want to log/alert on it; it is not itself an error,
	// since this is the expected behavior after an unclean shutdown.
	Truncated bool
}

// Replay reads every segment in dir in order and calls fn once per
// valid, *committed* Put/Delete record, in commit order:
//   - A plain (non-transactional, TxnID==0) Put/Delete is applied
//     immediately, exactly as before Milestone 8.
//   - A transaction's Put/Delete records (TxnID equal to their
//     TXN_BEGIN record's own LSN) are buffered until a matching
//     TXN_COMMIT is found, at which point every buffered record is
//     passed to fn with its LSN overridden to the TXN_COMMIT record's
//     LSN — so every op in one transaction is applied with the exact
//     same sequence number, per
//     docs/TRANSACTIONS_AND_CONCURRENCY.md §3.6 step 5.
//   - A TXN_ABORT, or a transaction left pending when replay stops
//     (torn tail, or the WAL simply ends before a commit/abort is
//     found), discards its buffered records entirely — this is what
//     "recovery of incomplete transactions" means in practice: they
//     leave no trace, matching the WAL's own torn-tail-discard
//     semantics in docs/STORAGE_ENGINE_DESIGN.md §8.
//
// fn's error, if any, aborts replay and is returned to the caller — a
// bug in the caller's apply logic should not be silently swallowed
// the way a storage-level torn tail is.
func Replay(ctx context.Context, dir string, fn func(Record) error) (ReplayInfo, error) {
	ids, err := listSegments(dir)
	if err != nil {
		return ReplayInfo{}, err
	}

	var info ReplayInfo
	applier := NewApplier()

	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		truncated, err := replaySegment(segmentPath(dir, id), &info, applier, fn)
		if err != nil {
			return info, fmt.Errorf("wal: replaying segment %d: %w", id, err)
		}
		if truncated {
			info.Truncated = true
			// A torn/corrupt record can only legitimately occur in the
			// most recently written segment; stop replay entirely
			// rather than continuing into a later segment.
			break
		}
	}

	if applier.Pending() > 0 {
		// One or more transactions began but never committed or
		// aborted before the WAL ended — discarded, per this
		// function's doc comment.
		info.Truncated = true
	}

	return info, nil
}

// ReplayAll is a convenience wrapper over Replay that collects every
// valid, committed record into a slice. Intended for tests and small
// WALs; the callback form (Replay) is what production code
// (engine/storage's recovery path) uses to avoid materializing an
// entire WAL in memory.
func ReplayAll(ctx context.Context, dir string) ([]Record, ReplayInfo, error) {
	var records []Record
	info, err := Replay(ctx, dir, func(r Record) error {
		records = append(records, r)
		return nil
	})
	return records, info, err
}

// Applier holds the transaction-buffering state machine Replay's doc
// comment describes — begin/buffer/commit-with-shared-LSN/discard-on-
// abort-or-truncation — factored out into its own type so it can be
// driven one incoming record at a time, not just over a whole segment
// file in one pass. internal/engine/storage's replica-apply path
// (ApplyReplicatedRecord) is the other caller: a physically replicated
// WAL stream arrives as individual records over a network connection,
// and must be folded into "what actually becomes a visible mutation"
// using the exact same rules crash recovery uses — reusing this type
// is what makes that "the same code path," not a parallel
// reimplementation that could silently drift from it.
//
// An Applier is not safe for concurrent use; it is meant to be owned
// by exactly one replay/apply loop.
type Applier struct {
	pending map[uint64][]Record
}

// NewApplier returns an Applier with no in-flight transactions.
func NewApplier() *Applier {
	return &Applier{pending: make(map[uint64][]Record)}
}

// Feed processes one record (of any RecordType) and returns the
// Put/Delete records, if any, that become applicable as a direct
// result — stamped with the correct seq each should be applied at
// (a plain record's own LSN, or a transaction's TXN_COMMIT LSN for
// every op it covers). Most calls return nil: TXN_BEGIN only opens a
// buffer, a transactional Put/Delete only buffers, and TXN_ABORT
// discards its buffer without returning anything.
func (a *Applier) Feed(rec Record) []Record {
	switch rec.Type {
	case RecordTxnBegin:
		a.pending[rec.LSN] = nil
		return nil

	case RecordPut, RecordDelete:
		if rec.TxnID == 0 {
			return []Record{rec}
		}
		a.pending[rec.TxnID] = append(a.pending[rec.TxnID], rec)
		return nil

	case RecordTxnCommit:
		buffered := a.pending[rec.TxnID]
		delete(a.pending, rec.TxnID)
		for i := range buffered {
			buffered[i].LSN = rec.LSN // every op in a transaction shares the commit's LSN as its seq
		}
		return buffered

	case RecordTxnAbort:
		delete(a.pending, rec.TxnID) // discarded, never applied
		return nil

	default:
		return nil
	}
}

// Pending reports how many transactions currently have buffered,
// not-yet-committed-or-aborted ops — used by Replay to decide whether
// the WAL ended mid-transaction (Truncated).
func (a *Applier) Pending() int { return len(a.pending) }

// replaySegment decodes every record in one segment (up to the first
// torn/corrupt one, as determined by scanSegment — reused rather than
// reimplemented so replay's corruption detection can never diverge
// from Open's own reopen-time truncation logic) and feeds each one
// through the transaction-aware state machine described in Replay's
// doc comment (now factored out as Applier.Feed). applier is shared
// and mutated across calls (one per segment) so a transaction can
// straddle a segment boundary.
func replaySegment(path string, info *ReplayInfo, applier *Applier, fn func(Record) error) (truncated bool, err error) {
	_, _, truncateAt, scanErr := scanSegment(path)
	if scanErr != nil {
		return false, scanErr
	}

	data, err := readSegmentData(path)
	if err != nil {
		return false, err
	}
	if len(data) < 1 {
		return truncateAt == 0, nil
	}

	limit := len(data)
	if truncateAt >= 0 {
		limit = truncateAt
	}

	pos := 1 // skip 1-byte segment header
	for pos < limit {
		rec, n, err := decodeRecord(data[pos:limit])
		if err != nil {
			// Should not happen: scanSegment already determined where
			// the valid prefix ends. Treat defensively as "stop here".
			return true, nil
		}
		pos += n

		applied := applier.Feed(rec)
		for _, appliedRec := range applied {
			if err := fn(appliedRec); err != nil {
				return false, err
			}
			info.RecordCount++
		}
		switch rec.Type {
		case RecordPut, RecordDelete:
			if rec.TxnID == 0 {
				info.LastLSN = rec.LSN
			}
		case RecordTxnCommit, RecordTxnAbort:
			info.LastLSN = rec.LSN
		}
	}
	return truncateAt >= 0, nil
}
