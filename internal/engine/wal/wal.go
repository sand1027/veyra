// Package wal implements Veyra's write-ahead log: the durability
// primitive every other part of the storage engine builds on. See
// docs/STORAGE_ENGINE_DESIGN.md §2 for the design this implements:
// fixed-header, checksummed, length-prefixed records; append-only
// segment files; crash recovery that discards a torn/corrupted tail
// rather than trusting it.
package wal

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// FormatVersion is written as the first byte of every segment file.
// Bumped to 2 in Milestone 8 when the record body gained a TxnID
// field (see record.go's RecordType doc comment) — a breaking change
// to the body layout, not an additive one, so old (version 1) WAL
// directories are rejected outright rather than silently
// misinterpreted.
const FormatVersion byte = 2

// DefaultSegmentSize is the size threshold (in bytes of record data,
// not counting the 1-byte segment header) at which a segment is sealed
// and a new one started, matching the 64 MiB default in
// docs/STORAGE_ENGINE_DESIGN.md §2.4.
const DefaultSegmentSize int64 = 64 * 1024 * 1024

const segmentFileExt = ".wal"

// Options configures Open.
type Options struct {
	// SegmentSize is the rotation threshold. Zero means DefaultSegmentSize.
	SegmentSize int64
}

// WAL is a durable, append-only write-ahead log directory. A WAL value
// is safe for concurrent use by multiple goroutines: Append serializes
// internally.
type WAL struct {
	mu          sync.Mutex
	dir         string
	segmentSize int64

	file      *os.File
	segmentID uint64
	curSize   int64
	nextLSN   uint64
	closed    bool
}

// Open opens (creating if necessary) a WAL directory for writing. If
// segments already exist, Open scans them to determine the next LSN to
// assign and to detect and truncate a torn/corrupted tail in the most
// recent segment — this is where "recovery after restart" and "WAL
// truncation and recovery" actually happen for the WAL layer itself;
// engine/storage (Milestone 3's next layer) is responsible for
// replaying the (now-clean) WAL contents into the memtable.
func Open(ctx context.Context, dir string, opts Options) (*WAL, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	segmentSize := opts.SegmentSize
	if segmentSize <= 0 {
		segmentSize = DefaultSegmentSize
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("wal: creating directory %s: %w", dir, err)
	}

	segments, err := listSegments(dir)
	if err != nil {
		return nil, err
	}

	w := &WAL{dir: dir, segmentSize: segmentSize, nextLSN: 1}

	if len(segments) == 0 {
		if err := w.createSegment(1); err != nil {
			return nil, err
		}
		return w, nil
	}

	// Validate every segment up to the last one must already be fully
	// valid (they were sealed only after being fully written); only the
	// last segment can have a torn tail from an unclean shutdown.
	lastID := segments[len(segments)-1]
	for _, id := range segments {
		path := segmentPath(dir, id)
		info, lastValidLSN, truncateAt, err := scanSegment(path)
		if err != nil {
			return nil, fmt.Errorf("wal: scanning segment %d: %w", id, err)
		}
		if lastValidLSN+1 > w.nextLSN {
			w.nextLSN = lastValidLSN + 1
		}
		if id == lastID {
			if truncateAt >= 0 {
				if err := os.Truncate(path, int64(truncateAt)); err != nil {
					return nil, fmt.Errorf("wal: truncating torn tail of segment %d: %w", id, err)
				}
			}
			f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
			if err != nil {
				return nil, fmt.Errorf("wal: reopening last segment %d: %w", id, err)
			}
			w.file = f
			w.segmentID = id
			if truncateAt >= 0 {
				w.curSize = int64(truncateAt) - 1 // minus the 1-byte header
			} else {
				w.curSize = info.size - 1
			}
		}
	}

	return w, nil
}

// NextLSN reports the LSN that will be assigned to the next appended
// record, without mutating state. Exposed primarily for tests and for
// higher layers that want to log/display the current log position.
func (w *WAL) NextLSN() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.nextLSN
}

// Append encodes and durably writes one record, returning the LSN
// assigned to it. Every append is fsync'd before returning (no
// group-commit batching in this implementation — see
// docs/STORAGE_ENGINE_DESIGN.md §2.3's documented default), so a
// successful return guarantees the record survives a crash.
func (w *WAL) Append(ctx context.Context, recType RecordType, key, value []byte) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, fmt.Errorf("wal: append on closed WAL")
	}
	return w.appendLocked(0, recType, key, value)
}

// TxnOp is one Put/Delete operation within a multi-op transaction
// appended via AppendTxn.
type TxnOp struct {
	Type  RecordType // RecordPut or RecordDelete
	Key   []byte
	Value []byte
}

// AppendTxn durably writes a whole multi-document transaction as one
// contiguous, atomic-from-the-WAL's-perspective sequence: a
// TXN_BEGIN record, one record per op (each tagged with the
// transaction's ID), and a TXN_COMMIT record — all under a single
// hold of the WAL's lock, so no other Append/AppendTxn call can
// interleave a record in the middle of it. It returns the commit
// record's LSN, which the caller (engine/storage) uses as the single
// MVCC sequence number for every op in the transaction — see
// docs/TRANSACTIONS_AND_CONCURRENCY.md §3.6 step 5: every mutation in
// one transaction shares one commit timestamp.
//
// ops must be non-empty (an empty transaction has nothing to commit
// and is rejected rather than silently writing an empty
// begin/commit pair).
func (w *WAL) AppendTxn(ctx context.Context, ops []TxnOp) (commitLSN uint64, err error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(ops) == 0 {
		return 0, fmt.Errorf("wal: AppendTxn requires at least one operation")
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	if w.closed {
		return 0, fmt.Errorf("wal: append on closed WAL")
	}

	txnID, err := w.appendLocked(0, RecordTxnBegin, nil, nil)
	if err != nil {
		return 0, fmt.Errorf("wal: writing TXN_BEGIN: %w", err)
	}

	for i, op := range ops {
		if _, err := w.appendLocked(txnID, op.Type, op.Key, op.Value); err != nil {
			return 0, fmt.Errorf("wal: writing txn op %d: %w", i, err)
		}
	}

	commitLSN, err = w.appendLocked(txnID, RecordTxnCommit, nil, nil)
	if err != nil {
		return 0, fmt.Errorf("wal: writing TXN_COMMIT: %w", err)
	}
	return commitLSN, nil
}

// appendLocked is Append/AppendTxn's shared core; the caller must
// already hold w.mu.
func (w *WAL) appendLocked(txnID uint64, recType RecordType, key, value []byte) (uint64, error) {
	rec := Record{LSN: w.nextLSN, Type: recType, TxnID: txnID, Key: key, Value: value}
	if err := w.writeRecordLocked(rec); err != nil {
		return 0, err
	}
	w.nextLSN++
	return rec.LSN, nil
}

// AppendRaw durably writes rec verbatim — preserving its LSN, Type,
// TxnID, Key, and Value exactly as given, rather than assigning a new
// LSN the way Append/AppendTxn do — after verifying rec.LSN is
// exactly the next one this WAL expects (no gaps, no replays out of
// order). This is the primitive internal/engine/replication's replica
// side builds on: a replica's WAL must end up byte-for-byte equivalent
// to the matching prefix of its primary's WAL, which requires writing
// the primary's own LSNs, not locally generated ones.
func (w *WAL) AppendRaw(ctx context.Context, rec Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return fmt.Errorf("wal: append on closed WAL")
	}
	if rec.LSN != w.nextLSN {
		return fmt.Errorf("wal: AppendRaw out of order: got LSN %d, want %d", rec.LSN, w.nextLSN)
	}
	if err := w.writeRecordLocked(rec); err != nil {
		return err
	}
	w.nextLSN++
	return nil
}

// writeRecordLocked encodes and durably writes rec exactly as given
// (including its LSN), without touching w.nextLSN — callers decide
// whether/how nextLSN advances. Must be called with w.mu held.
func (w *WAL) writeRecordLocked(rec Record) error {
	encoded, err := encodeRecord(rec)
	if err != nil {
		return fmt.Errorf("wal: encoding record: %w", err)
	}

	if w.curSize > 0 && w.curSize+int64(len(encoded)) > w.segmentSize {
		if err := w.rotateLocked(); err != nil {
			return err
		}
	}

	if _, err := w.file.Write(encoded); err != nil {
		return fmt.Errorf("wal: writing record: %w", err)
	}
	if err := w.file.Sync(); err != nil {
		return fmt.Errorf("wal: fsync: %w", err)
	}

	w.curSize += int64(len(encoded))
	return nil
}

// Close fsyncs and closes the active segment. Close is idempotent.
func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.file == nil {
		return nil
	}
	if err := w.file.Sync(); err != nil {
		w.file.Close()
		return fmt.Errorf("wal: fsync on close: %w", err)
	}
	return w.file.Close()
}

func (w *WAL) rotateLocked() error {
	if w.file != nil {
		if err := w.file.Sync(); err != nil {
			return fmt.Errorf("wal: fsync before rotation: %w", err)
		}
		if err := w.file.Close(); err != nil {
			return fmt.Errorf("wal: closing segment before rotation: %w", err)
		}
	}
	return w.createSegment(w.segmentID + 1)
}

func (w *WAL) createSegment(id uint64) error {
	path := segmentPath(w.dir, id)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("wal: creating segment %d: %w", id, err)
	}
	if _, err := f.Write([]byte{FormatVersion}); err != nil {
		f.Close()
		return fmt.Errorf("wal: writing segment header: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("wal: fsync segment header: %w", err)
	}
	w.file = f
	w.segmentID = id
	w.curSize = 0
	return nil
}

func segmentPath(dir string, id uint64) string {
	return filepath.Join(dir, fmt.Sprintf("%020d%s", id, segmentFileExt))
}

// listSegments returns every segment ID found in dir, sorted ascending.
func listSegments(dir string) ([]uint64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("wal: reading directory %s: %w", dir, err)
	}
	var ids []uint64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), segmentFileExt) {
			continue
		}
		idStr := strings.TrimSuffix(e.Name(), segmentFileExt)
		id, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil {
			continue // not one of our segment files; ignore
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}
