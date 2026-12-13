package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"veyra/internal/engine/memtable"
	"veyra/internal/engine/sstable"
	"veyra/internal/engine/wal"
)

// DefaultMemtableThreshold matches docs/STORAGE_ENGINE_DESIGN.md §3's
// 32 MiB default.
const DefaultMemtableThreshold int64 = 32 * 1024 * 1024

// DefaultL0CompactionThreshold matches docs/STORAGE_ENGINE_DESIGN.md
// §8.1's "L0 file count exceeds 4" trigger. This implementation does
// not yet have true multi-level compaction (see compaction.go's doc
// comment for the documented simplification); it uses this threshold
// to trigger a single full merge of all live tables.
const DefaultL0CompactionThreshold = 4

// Options configures Open.
type Options struct {
	MemtableThreshold     int64
	L0CompactionThreshold int
	BlockCacheBytes       int64
	WALSegmentSize        int64
}

func (o Options) withDefaults() Options {
	if o.MemtableThreshold <= 0 {
		o.MemtableThreshold = DefaultMemtableThreshold
	}
	if o.L0CompactionThreshold <= 0 {
		o.L0CompactionThreshold = DefaultL0CompactionThreshold
	}
	if o.BlockCacheBytes <= 0 {
		o.BlockCacheBytes = sstable.DefaultBlockCacheBytes
	}
	return o
}

// Storage is one keyspace's complete LSM storage engine: WAL +
// memtable + SSTables + manifest, coordinating flush and compaction
// between them. A Storage is safe for concurrent use by multiple
// goroutines.
type Storage struct {
	mu   sync.RWMutex
	cond *sync.Cond

	dir    string
	walDir string
	sstDir string

	w         *wal.WAL
	mem       *memtable.Memtable
	immutable *memtable.Memtable
	manifest  *manifest
	tables    []*tableHandle // ascending by fileID (oldest to newest)
	cache     *sstable.BlockCache

	nextFileID  uint64
	memThresh   int64
	l0Threshold int

	// applier buffers not-yet-committed transactional ops arriving via
	// ApplyReplicatedRecord, exactly like wal.Replay's own (separate,
	// ephemeral) Applier does during Open's crash recovery — see
	// ApplyReplicatedRecord's doc comment. Only ever used by a replica
	// role; a Storage never driving replication simply never calls
	// ApplyReplicatedRecord, and this stays empty.
	applier *wal.Applier

	closed     bool
	compacting bool // guards against spawning overlapping full-merge compactions
	flushWG    sync.WaitGroup
	bgErr      backgroundErrorHolder
}

// Open opens (creating if necessary) a storage directory at dir,
// performing crash recovery per docs/STORAGE_ENGINE_DESIGN.md §11:
// load the manifest, open the SSTables it references, then replay only
// the WAL records newer than the manifest's flush checkpoint into a
// fresh memtable.
func Open(ctx context.Context, dir string, opts Options) (*Storage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	opts = opts.withDefaults()

	walDir := filepath.Join(dir, "wal")
	sstDir := filepath.Join(dir, "sst")
	if err := os.MkdirAll(sstDir, 0o755); err != nil {
		return nil, fmt.Errorf("storage: creating sst directory: %w", err)
	}

	mf, err := openManifest(dir)
	if err != nil {
		return nil, fmt.Errorf("storage: opening manifest: %w", err)
	}

	cache := sstable.NewBlockCache(opts.BlockCacheBytes)

	var tables []*tableHandle
	var maxFileID uint64
	for _, t := range mf.state.tables {
		r, err := sstable.Open(sstablePath(sstDir, t.FileID), sstable.OpenOptions{Cache: cache})
		if err != nil {
			closeAll(tables)
			mf.close()
			return nil, fmt.Errorf("storage: opening sstable %d: %w", t.FileID, err)
		}
		tables = append(tables, &tableHandle{fileID: t.FileID, reader: r})
		if t.FileID > maxFileID {
			maxFileID = t.FileID
		}
	}

	w, err := wal.Open(ctx, walDir, wal.Options{SegmentSize: opts.WALSegmentSize})
	if err != nil {
		closeAll(tables)
		mf.close()
		return nil, fmt.Errorf("storage: opening WAL: %w", err)
	}

	mem := memtable.New()
	checkpoint := mf.state.checkpoint
	_, err = wal.Replay(ctx, walDir, func(rec wal.Record) error {
		if rec.LSN <= checkpoint {
			return nil // already durably reflected in the opened SSTables
		}
		switch rec.Type {
		case wal.RecordPut:
			mem.Put(rec.Key, rec.Value, rec.LSN)
		case wal.RecordDelete:
			mem.Delete(rec.Key, rec.LSN)
		}
		return nil
	})
	if err != nil {
		w.Close()
		closeAll(tables)
		mf.close()
		return nil, fmt.Errorf("storage: replaying WAL during recovery: %w", err)
	}

	s := &Storage{
		dir:         dir,
		walDir:      walDir,
		sstDir:      sstDir,
		w:           w,
		mem:         mem,
		manifest:    mf,
		tables:      tables,
		cache:       cache,
		nextFileID:  maxFileID + 1,
		memThresh:   opts.MemtableThreshold,
		l0Threshold: opts.L0CompactionThreshold,
		applier:     wal.NewApplier(),
	}
	s.cond = sync.NewCond(&s.mu)
	return s, nil
}

func sstablePath(sstDir string, fileID uint64) string {
	return filepath.Join(sstDir, fmt.Sprintf("%020d.sst", fileID))
}

// tableHandle pairs an open SSTable reader with the file ID the
// manifest tracks it under (needed for compaction to know which
// manifest entries to remove once a merge replaces them).
type tableHandle struct {
	fileID uint64
	reader *sstable.Reader
}

func closeAll(handles []*tableHandle) {
	for _, h := range handles {
		h.reader.Close()
	}
}

// Close waits for any in-flight flush/compaction to finish, then
// closes the WAL, every open SSTable, and the manifest.
func (s *Storage) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cond.Broadcast()
	s.mu.Unlock()

	s.flushWG.Wait()

	s.mu.Lock()
	defer s.mu.Unlock()

	var firstErr error
	if err := s.w.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	for _, t := range s.tables {
		if err := t.reader.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := s.manifest.close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// Put durably writes key -> value.
func (s *Storage) Put(ctx context.Context, key, value []byte) error {
	return s.write(ctx, wal.RecordPut, key, value)
}

// Delete durably records a tombstone for key.
func (s *Storage) Delete(ctx context.Context, key []byte) error {
	return s.write(ctx, wal.RecordDelete, key, nil)
}

func (s *Storage) write(ctx context.Context, recType wal.RecordType, key, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for !s.closed && s.immutable != nil && s.mem.ApproximateSize() >= s.memThresh {
		s.cond.Wait() // backpressure: both the active and the one in-flight flush are full
	}
	if s.closed {
		return fmt.Errorf("storage: write on closed storage")
	}

	lsn, err := s.w.Append(ctx, recType, key, value)
	if err != nil {
		return fmt.Errorf("storage: WAL append: %w", err)
	}

	switch recType {
	case wal.RecordPut:
		s.mem.Put(key, value, lsn)
	case wal.RecordDelete:
		s.mem.Delete(key, lsn)
	}

	if s.immutable == nil && s.mem.ApproximateSize() >= s.memThresh {
		s.triggerFlushLocked()
	}
	return nil
}

// WriteTxn durably commits every op in ops as a single atomic
// transaction (via wal.WAL.AppendTxn) and applies them all to the
// active memtable under the SAME commit sequence number, which this
// method returns. Either every op becomes visible or none do: if
// AppendTxn fails, nothing has been applied to the memtable yet (the
// WAL append happens first), and if the WAL append succeeds, the
// in-memory apply loop below cannot itself fail (Memtable.Put/Delete
// have no error return) — so there is no window where some but not
// all ops are visible in memory. This is what
// docs/TRANSACTIONS_AND_CONCURRENCY.md §3.6 calls the commit
// protocol's single atomicity point.
func (s *Storage) WriteTxn(ctx context.Context, ops []wal.TxnOp) (uint64, error) {
	return s.WriteTxnFunc(ctx, func(uint64) []wal.TxnOp { return ops })
}

// WriteTxnFunc is WriteTxn, except ops is produced by opsFn, which
// receives the seq the transaction's WAL begin-record is about to be
// assigned — before any of ops exists anywhere, which is the earliest
// point at which that seq is knowable. This lets a caller build a key
// that embeds that seq, something a fixed-ops-slice WriteTxn cannot
// support: the seq isn't allocated until the WAL append happens, by
// which point a plain []wal.TxnOp's keys are already fixed.
//
// internal/engine/cdc is the motivating caller: a change-log entry's
// key is exactly "the seq of the mutation it describes", and it must
// land in the *same* WriteTxn call as that mutation for
// docs/CDC_AND_REPLICATION.md §3's guarantee ("a change event exists
// if and only if its mutation committed") to hold — two separate
// WriteTxn/Put calls would leave a crash window where the mutation
// commits but its change event is never appended.
//
// Correctness of the peek below relies on s.mu being held for the
// whole peek-to-append span: every WAL-mutating path (write,
// WriteTxnFunc) requires s.mu first, so no other call can advance the
// WAL's nextLSN between the peek and the actual AppendTxn a few lines
// later — beginSeq always ends up identical to what AppendTxn's
// TXN_BEGIN record is actually assigned (wal.AppendTxn/appendLocked
// assigns LSNs strictly sequentially, never skipping one, including
// across a segment rotation).
func (s *Storage) WriteTxnFunc(ctx context.Context, opsFn func(beginSeq uint64) []wal.TxnOp) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for !s.closed && s.immutable != nil && s.mem.ApproximateSize() >= s.memThresh {
		s.cond.Wait()
	}
	if s.closed {
		return 0, fmt.Errorf("storage: write on closed storage")
	}

	beginSeq := s.w.NextLSN()
	ops := opsFn(beginSeq)
	if len(ops) == 0 {
		return 0, fmt.Errorf("storage: WriteTxn requires at least one operation")
	}

	commitSeq, err := s.w.AppendTxn(ctx, ops)
	if err != nil {
		return 0, fmt.Errorf("storage: WAL AppendTxn: %w", err)
	}

	for _, op := range ops {
		switch op.Type {
		case wal.RecordPut:
			s.mem.Put(op.Key, op.Value, commitSeq)
		case wal.RecordDelete:
			s.mem.Delete(op.Key, commitSeq)
		}
	}

	if s.immutable == nil && s.mem.ApproximateSize() >= s.memThresh {
		s.triggerFlushLocked()
	}
	return commitSeq, nil
}

// ReadWALFrom returns every raw WAL record (any RecordType, including
// transaction framing) with LSN > afterLSN that this Storage has
// durably written — the primitive a replication primary streams to a
// replica. See wal.ReadRaw's doc comment for why this is "raw" rather
// than the commit-collapsed view wal.Replay gives: a replica must
// reproduce the primary's WAL byte-for-byte, not just an
// equivalent-looking set of applied mutations.
func (s *Storage) ReadWALFrom(ctx context.Context, afterLSN uint64) ([]wal.Record, error) {
	return wal.ReadRaw(ctx, s.walDir, afterLSN)
}

// ApplyReplicatedRecord durably applies rec — a raw WAL record
// received from a replication primary, preserving its exact LSN — to
// this Storage's own WAL and memtable, as the replica side of physical
// WAL replication (docs/CDC_AND_REPLICATION.md §9.1). rec.LSN must be
// exactly the next LSN this Storage's WAL expects; wal.WAL.AppendRaw
// enforces that and returns an error otherwise, which the caller
// (internal/engine/replication) treats as "this connection is out of
// sync, resync from scratch" rather than retrying.
//
// Transaction framing (TXN_BEGIN/COMMIT/ABORT) is durably appended but
// produces no direct memtable mutation by itself; a transactional
// Put/Delete is buffered until its TXN_COMMIT arrives, then applied
// under that commit's LSN — governed by s.applier (a wal.Applier),
// the exact same state machine wal.Replay uses for crash recovery, so
// a replica's logic can never silently drift from the primary's own
// recovery semantics. A transaction left incomplete by a replica
// process restart mid-stream self-heals correctly without any special
// case here: wal.Open's own LSN-continuity scan (independent of
// transaction completion) sets nextLSN past whatever was durably
// fsynced regardless of commit status, so replication resumes from
// exactly the point needed to complete (or never complete, if the
// primary itself aborted it) that transaction.
func (s *Storage) ApplyReplicatedRecord(ctx context.Context, rec wal.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for !s.closed && s.immutable != nil && s.mem.ApproximateSize() >= s.memThresh {
		s.cond.Wait()
	}
	if s.closed {
		return fmt.Errorf("storage: write on closed storage")
	}

	if err := s.w.AppendRaw(ctx, rec); err != nil {
		return fmt.Errorf("storage: WAL AppendRaw: %w", err)
	}

	for _, applied := range s.applier.Feed(rec) {
		switch applied.Type {
		case wal.RecordPut:
			s.mem.Put(applied.Key, applied.Value, applied.LSN)
		case wal.RecordDelete:
			s.mem.Delete(applied.Key, applied.LSN)
		}
	}

	if s.immutable == nil && s.mem.ApproximateSize() >= s.memThresh {
		s.triggerFlushLocked()
	}
	return nil
}

// Entry mirrors memtable.Entry for callers outside the engine package.
type Entry struct {
	Value     []byte
	Tombstone bool
}

// Get returns the newest value for key, or found=false if key has
// never been written or its newest entry is a tombstone (a deleted key
// reads back as "not found", not as an error).
func (s *Storage) Get(ctx context.Context, key []byte) ([]byte, bool, error) {
	value, _, tombstone, found, err := s.getLatest(ctx, key)
	if err != nil || !found {
		return nil, false, err
	}
	return entryResult(value, tombstone)
}

// GetWithSeq returns the same thing as Get, plus the sequence number
// (ultimately a WAL LSN, or a transaction's shared commit LSN — see
// engine/wal's AppendTxn) the returned value was written at. This is
// what Milestone 8's transaction manager uses for OCC conflict
// detection at commit time
// (docs/TRANSACTIONS_AND_CONCURRENCY.md §3.4): "has anyone committed a
// newer version of this key since my snapshot?" is exactly "is the
// current seq greater than my snapshot seq?", and this is the only
// way to ask that question from outside this package.
func (s *Storage) GetWithSeq(ctx context.Context, key []byte) (value []byte, seq uint64, found bool, err error) {
	value, seq, tombstone, found, err := s.getLatest(ctx, key)
	if err != nil {
		return nil, 0, false, err
	}
	if !found || tombstone {
		return nil, seq, false, nil
	}
	return value, seq, true, nil
}

// GetAtSnapshot returns the newest value for key with sequence number
// <= snapshotSeq, or found=false if no such version exists (either
// the key never existed by then, or its newest version at-or-below
// the snapshot was a tombstone). This is Milestone 8's
// snapshot-isolated read: every source (active memtable, immutable
// memtable, every SSTable) is checked with the same seq bound,
// exactly mirroring Get's "never infer recency from table position"
// discipline (see getLatest's doc comment) but filtered to the
// snapshot instead of "latest overall".
func (s *Storage) GetAtSnapshot(ctx context.Context, key []byte, snapshotSeq uint64) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	var (
		haveBest  bool
		bestSeq   uint64
		bestValue []byte
		bestTomb  bool
	)
	consider := func(seq uint64, value []byte, tomb bool, found bool) {
		if found && (!haveBest || seq > bestSeq) {
			haveBest, bestSeq, bestValue, bestTomb = true, seq, value, tomb
		}
	}

	if e, ok := s.mem.GetAtOrBelow(key, snapshotSeq); ok {
		consider(e.Seq, e.Value, e.Tombstone, true)
	}
	if s.immutable != nil {
		if e, ok := s.immutable.GetAtOrBelow(key, snapshotSeq); ok {
			consider(e.Seq, e.Value, e.Tombstone, true)
		}
	}
	for _, t := range s.tables {
		if !t.reader.MayContainKey(key) {
			continue
		}
		entry, found, err := t.reader.GetAtOrBelow(key, snapshotSeq)
		if err != nil {
			return nil, false, fmt.Errorf("storage: reading sstable: %w", err)
		}
		consider(entry.Seq, entry.Value, entry.Tombstone, found)
	}

	if !haveBest {
		return nil, false, nil
	}
	return entryResult(bestValue, bestTomb)
}

// CurrentSeq returns the highest sequence number assigned so far —
// used as a new transaction's snapshot boundary at Begin time
// (docs/TRANSACTIONS_AND_CONCURRENCY.md §3.3).
func (s *Storage) CurrentSeq() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.w.NextLSN() == 0 {
		return 0
	}
	return s.w.NextLSN() - 1
}

// getLatest is Get/GetWithSeq's shared core.
func (s *Storage) getLatest(ctx context.Context, key []byte) (value []byte, seq uint64, tombstone bool, found bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, false, false, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	// Recency is never inferred from table position/order — only from
	// comparing actual sequence numbers (ultimately WAL LSNs, preserved
	// as-is through compaction). Relying on "last table in the slice is
	// newest" is unsafe: a compaction's merged output can be assigned a
	// smaller file ID than a table added concurrently by a racing flush
	// that it didn't include, which would otherwise make Get stop at a
	// *positionally* later but actually *older* table and miss the
	// genuinely newest value (found via a real concurrency race in
	// testing, not just reasoned about in the abstract — see
	// docs/IMPLEMENTATION_CHECKLIST.md's Milestone 3 notes). So every
	// source that has the key is checked, and the entry with the
	// highest sequence number wins, full stop.
	var (
		haveBest  bool
		bestSeq   uint64
		bestValue []byte
		bestTomb  bool
	)
	consider := func(seq uint64, value []byte, tomb bool, found bool) {
		if found && (!haveBest || seq > bestSeq) {
			haveBest, bestSeq, bestValue, bestTomb = true, seq, value, tomb
		}
	}

	if e, ok := s.mem.Get(key); ok {
		consider(e.Seq, e.Value, e.Tombstone, true)
	}
	if s.immutable != nil {
		if e, ok := s.immutable.Get(key); ok {
			consider(e.Seq, e.Value, e.Tombstone, true)
		}
	}
	for _, t := range s.tables {
		if !t.reader.MayContainKey(key) {
			continue
		}
		entry, found, err := t.reader.Get(key)
		if err != nil {
			return nil, 0, false, false, fmt.Errorf("storage: reading sstable: %w", err)
		}
		consider(entry.Seq, entry.Value, entry.Tombstone, found)
	}

	if !haveBest {
		return nil, 0, false, false, nil
	}
	return bestValue, bestSeq, bestTomb, true, nil
}

func entryResult(value []byte, tombstone bool) ([]byte, bool, error) {
	if tombstone {
		return nil, false, nil
	}
	return value, true, nil
}

// Stats summarizes the current state of the engine, for tests and
// future administrative/metrics surfaces (Milestone 13).
type Stats struct {
	MemtableBytes    int64
	MemtableEntries  int
	ImmutablePending bool
	TableCount       int
	NextWALLSN       uint64
}

func (s *Storage) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Stats{
		MemtableBytes:    s.mem.ApproximateSize(),
		MemtableEntries:  s.mem.Len(),
		ImmutablePending: s.immutable != nil,
		TableCount:       len(s.tables),
		NextWALLSN:       s.w.NextLSN(),
	}
}
