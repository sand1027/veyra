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

// Entry mirrors memtable.Entry for callers outside the engine package.
type Entry struct {
	Value     []byte
	Tombstone bool
}

// Get returns the newest value for key, or found=false if key has
// never been written or its newest entry is a tombstone (a deleted key
// reads back as "not found", not as an error).
func (s *Storage) Get(ctx context.Context, key []byte) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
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
			return nil, false, fmt.Errorf("storage: reading sstable: %w", err)
		}
		consider(entry.Seq, entry.Value, entry.Tombstone, found)
	}

	if !haveBest {
		return nil, false, nil
	}
	return entryResult(bestValue, bestTomb)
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
