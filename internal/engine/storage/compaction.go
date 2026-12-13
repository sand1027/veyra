package storage

import (
	"container/heap"
	"fmt"
	"os"
	"sort"

	"veyra/internal/engine/sstable"
)

// compact merges every currently live SSTable into a single new one.
//
// Documented simplification vs. the full leveled-compaction design in
// docs/STORAGE_ENGINE_DESIGN.md §8.1: this implementation does not yet
// have multiple levels — every flushed table is effectively "L0", and
// "compaction" here means "merge all of them into one new table"
// whenever the live table count reaches the configured threshold,
// rather than selectively compacting overlapping ranges between
// adjacent levels. This keeps the compaction logic simple and correct
// for Milestone 3 while still exercising and testing every property
// that matters (merge correctness, tombstone handling, atomic manifest
// update, old-file cleanup); true leveled compaction with partial,
// range-targeted merges is tracked as follow-up work once multi-level
// read/write amplification needs tuning.
//
// Because Milestone 3 has no concept of an open MVCC snapshot yet (that
// arrives in Milestone 8), this full merge always collapses each key to
// only its newest version and drops tombstones entirely — safe here
// specifically because nothing could still need an older version. That
// condition must be re-examined when Milestone 8 introduces snapshot
// reads that might span a compaction.
func (s *Storage) compact() {
	defer s.flushWG.Done()
	defer s.clearCompactingFlag()

	s.mu.RLock()
	if s.closed || len(s.tables) < 2 {
		s.mu.RUnlock()
		return
	}
	toMerge := append([]*tableHandle(nil), s.tables...)
	s.mu.RUnlock()

	s.mu.Lock()
	fileID := s.nextFileID
	s.nextFileID++
	s.mu.Unlock()

	path := sstablePath(s.sstDir, fileID)
	if err := mergeTables(toMerge, path); err != nil {
		s.recordFlushFailure(fmt.Errorf("storage: compaction merge failed: %w", err))
		os.Remove(path)
		return
	}

	reader, err := sstable.Open(path, sstable.OpenOptions{Cache: s.cache})
	if err != nil {
		s.recordFlushFailure(fmt.Errorf("storage: reopening compacted sstable: %w", err))
		return
	}

	s.mu.Lock()
	// Remove exactly the tables we merged (by fileID), in case a flush
	// raced with this compaction and added a newer table in the
	// meantime — that newer table must survive, uncompacted, to be
	// picked up by a future compaction.
	mergedIDs := make(map[uint64]bool, len(toMerge))
	for _, h := range toMerge {
		mergedIDs[h.fileID] = true
	}
	var remaining []*tableHandle
	var toClose []*tableHandle
	for _, h := range s.tables {
		if mergedIDs[h.fileID] {
			toClose = append(toClose, h)
		} else {
			remaining = append(remaining, h)
		}
	}
	remaining = append(remaining, &tableHandle{fileID: fileID, reader: reader})
	sort.Slice(remaining, func(i, j int) bool { return remaining[i].fileID < remaining[j].fileID })
	s.tables = remaining

	var manifestErr error
	for _, h := range toClose {
		if err := s.manifest.removeTable(h.fileID); err != nil && manifestErr == nil {
			manifestErr = err
		}
	}
	if manifestErr == nil {
		manifestErr = s.manifest.addTable(tableMeta{FileID: fileID})
	}
	s.cond.Broadcast()
	s.mu.Unlock()

	for _, h := range toClose {
		h.reader.Close()
		os.Remove(sstablePath(s.sstDir, h.fileID))
	}

	if manifestErr != nil {
		s.recordFlushFailure(fmt.Errorf("storage: committing compaction to manifest: %w", manifestErr))
	}
}

func (s *Storage) clearCompactingFlag() {
	s.mu.Lock()
	s.compacting = false
	s.mu.Unlock()
}

// mergeCursor wraps one table's iterator for the k-way merge below.
type mergeCursor struct {
	it        *sstable.Iterator
	valid     bool
	key       []byte
	seq       uint64
	value     []byte
	tombstone bool
}

func (c *mergeCursor) advance() {
	if !c.it.Next() {
		c.valid = false
		return
	}
	e := c.it.Entry()
	c.key, c.seq, c.value, c.tombstone = e.Key, e.Seq, e.Value, e.Tombstone
	c.valid = true
}

// cursorHeap orders cursors by (key asc, seq desc) — the same
// composite order as everywhere else in the engine — so the minimum is
// always the globally next entry to consider, and among entries for
// the same key, the one with the highest sequence number (newest)
// comes first.
type cursorHeap []*mergeCursor

func (h cursorHeap) Len() int { return len(h) }
func (h cursorHeap) Less(i, j int) bool {
	return sstable.CompositeCompare(h[i].key, h[i].seq, h[j].key, h[j].seq) < 0
}
func (h cursorHeap) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *cursorHeap) Push(x interface{}) { *h = append(*h, x.(*mergeCursor)) }
func (h *cursorHeap) Pop() interface{} {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

// mergeTables performs a k-way merge of every table in tables (oldest
// to newest), keeping only the newest version of each distinct key and
// dropping tombstones (see compact's doc comment for why that's safe
// at this milestone), and writes the result to a new SSTable at path.
func mergeTables(tables []*tableHandle, path string) error {
	h := &cursorHeap{}
	heap.Init(h)
	for _, t := range tables {
		c := &mergeCursor{it: t.reader.NewIterator()}
		c.advance()
		if c.valid {
			heap.Push(h, c)
		}
	}

	w, err := sstable.NewWriter(path)
	if err != nil {
		return fmt.Errorf("creating writer: %w", err)
	}

	var lastKey []byte
	haveLast := false

	for h.Len() > 0 {
		top := (*h)[0]
		key, seq, value, tombstone := top.key, top.seq, top.value, top.tombstone

		isNewKey := !haveLast || string(key) != string(lastKey)
		if isNewKey {
			if !tombstone {
				// Preserve the winning version's *original* sequence
				// number (ultimately a WAL LSN, globally unique and
				// monotonically increasing for the lifetime of the
				// engine) rather than inventing a new one. This matters
				// correctness-wise, not just cosmetically: a table that
				// has already been through one compaction still needs
				// its entries' recency to compare meaningfully against
				// a freshly flushed table's entries the *next* time
				// compaction runs. Re-numbering with a fresh local
				// counter on every compaction (an earlier version of
				// this function did that) breaks that comparison across
				// more than one compaction generation — found via a
				// real concurrent-compaction race in testing, not just
				// reasoned about in the abstract.
				if err := w.Add(key, seq, value, false); err != nil {
					return fmt.Errorf("writing merged entry: %w", err)
				}
			}
			lastKey = append(lastKey[:0], key...)
			haveLast = true
		}
		// Any further entries (from other cursors) sharing this exact
		// key are older versions or duplicates; skip them by advancing
		// past every cursor currently at this key.
		for h.Len() > 0 && string((*h)[0].key) == string(key) {
			c := heap.Pop(h).(*mergeCursor)
			c.advance()
			if c.valid {
				heap.Push(h, c)
			}
		}
	}

	if _, err := w.Finish(); err != nil {
		return fmt.Errorf("finishing merged sstable: %w", err)
	}
	return nil
}
