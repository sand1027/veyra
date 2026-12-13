package storage

import (
	"fmt"
	"sync"

	"veyra/internal/engine/memtable"
	"veyra/internal/engine/sstable"
)

// backgroundErrorHolder is a tiny concurrency-safe holder for the most
// recent background (flush/compaction) error, exposed via
// Storage.LastBackgroundError for tests and future health/status
// reporting (Milestone 13). It deliberately does not retry or crash
// the process — see flushMemtable's doc comment for the documented
// trade-off.
type backgroundErrorHolder struct {
	mu  sync.Mutex
	err error
}

func (h *backgroundErrorHolder) set(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.err = err
}

func (h *backgroundErrorHolder) get() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err
}

// triggerFlushLocked must be called with s.mu held (write lock). It
// freezes the active memtable as immutable, starts a fresh active
// memtable, and spawns a background goroutine to flush the frozen one
// to a new SSTable — the "dedicated flush worker" from
// docs/STORAGE_ENGINE_DESIGN.md §12's background maintenance table,
// implemented as a spawned goroutine per flush rather than a
// persistent worker loop (simpler, and flush events are infrequent
// enough that goroutine spawn cost is not a concern).
func (s *Storage) triggerFlushLocked() {
	immut := s.mem
	checkpoint := s.w.NextLSN() - 1 // highest LSN already applied to immut

	s.mem = memtable.New()
	s.immutable = immut

	s.flushWG.Add(1)
	go s.flushMemtable(immut, checkpoint)
}

// flushMemtable writes immut's full contents (every version, not just
// the latest per key — see docs/STORAGE_ENGINE_DESIGN.md §9.3 on
// multi-version storage, which Milestone 8's snapshot reads will rely
// on) to a new SSTable, then durably records it in the manifest.
//
// Error handling trade-off (documented limitation): if the flush
// fails partway (disk full, I/O error, ...), this function does NOT
// clear s.immutable — doing so would make that generation's data
// invisible to Get/Scan while it still exists nowhere else durable
// enough to serve reads from (it IS durable in the WAL, but WAL replay
// only happens on restart, not live). Instead the error is recorded
// (LastBackgroundError) and s.immutable is left in place, so reads
// still see it and writers experience backpressure if the active
// memtable also fills up. Recovery from a persistently failing flush
// in this implementation is "restart the process" (which replays the
// WAL fresh); automatic retry is tracked as future work, not
// implemented here.
func (s *Storage) flushMemtable(immut *memtable.Memtable, checkpoint uint64) {
	defer s.flushWG.Done()

	s.mu.Lock()
	fileID := s.nextFileID
	s.nextFileID++
	s.mu.Unlock()

	path := sstablePath(s.sstDir, fileID)
	w, err := sstable.NewWriter(path)
	if err != nil {
		s.recordFlushFailure(fmt.Errorf("storage: creating sstable writer: %w", err))
		return
	}

	it := immut.NewIterator()
	for it.Next() {
		if err := w.Add(it.Key(), it.Seq(), it.Value(), it.Tombstone()); err != nil {
			w.Abort()
			s.recordFlushFailure(fmt.Errorf("storage: writing sstable entry: %w", err))
			return
		}
	}

	entryCount, err := w.Finish()
	if err != nil {
		s.recordFlushFailure(fmt.Errorf("storage: finishing sstable: %w", err))
		return
	}

	reader, err := sstable.Open(path, sstable.OpenOptions{Cache: s.cache})
	if err != nil {
		s.recordFlushFailure(fmt.Errorf("storage: reopening flushed sstable: %w", err))
		return
	}

	s.mu.Lock()
	s.tables = append(s.tables, &tableHandle{fileID: fileID, reader: reader})
	addErr := s.manifest.addTable(tableMeta{FileID: fileID, EntryCount: entryCount})
	var checkpointErr error
	if addErr == nil {
		checkpointErr = s.manifest.setCheckpoint(checkpoint)
	}
	s.immutable = nil
	needCompaction := len(s.tables) >= s.l0Threshold && !s.compacting
	if needCompaction {
		s.compacting = true
	}
	s.cond.Broadcast()
	s.mu.Unlock()

	if addErr != nil || checkpointErr != nil {
		s.recordFlushFailure(fmt.Errorf("storage: committing flush to manifest: addTable=%v setCheckpoint=%v", addErr, checkpointErr))
		return
	}

	if needCompaction {
		s.flushWG.Add(1)
		go s.compact()
	}
}

func (s *Storage) recordFlushFailure(err error) {
	s.bgErr.set(err)
	s.mu.Lock()
	s.cond.Broadcast() // wake any writer waiting on backpressure so it can re-check (see doc comment above)
	s.mu.Unlock()
}

// LastBackgroundError returns the most recent flush/compaction error,
// if any, or nil if every background operation so far has succeeded.
func (s *Storage) LastBackgroundError() error {
	return s.bgErr.get()
}
