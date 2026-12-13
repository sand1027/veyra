package storage

import (
	"container/heap"
	"context"

	"veyra/internal/engine/memtable"
	"veyra/internal/engine/sstable"
)

// ScanEntry is one key/value pair returned by Scan — tombstones are
// never returned (a deleted key is simply absent from a scan, matching
// Get's "deleted reads back as not found" semantics).
type ScanEntry struct {
	Key   []byte
	Value []byte
}

// scanSource abstracts over memtable.Iterator and sstable.Iterator so
// the merge logic below can treat every source (active memtable,
// immutable memtable, every SSTable) uniformly.
type scanSource interface {
	Next() bool
	Key() []byte
	Seq() uint64
	Value() []byte
	Tombstone() bool
}

type memtableSourceAdapter struct{ it *memtable.Iterator }

func (a *memtableSourceAdapter) Next() bool      { return a.it.Next() }
func (a *memtableSourceAdapter) Key() []byte     { return a.it.Key() }
func (a *memtableSourceAdapter) Seq() uint64     { return a.it.Seq() }
func (a *memtableSourceAdapter) Value() []byte   { return a.it.Value() }
func (a *memtableSourceAdapter) Tombstone() bool { return a.it.Tombstone() }

type sstableSourceAdapter struct {
	it *sstable.Iterator
}

func newSSTableSource(it *sstable.Iterator) *sstableSourceAdapter {
	return &sstableSourceAdapter{it: it}
}
func (a *sstableSourceAdapter) Next() bool      { return a.it.Next() }
func (a *sstableSourceAdapter) Key() []byte     { return a.it.Entry().Key }
func (a *sstableSourceAdapter) Seq() uint64     { return a.it.Entry().Seq }
func (a *sstableSourceAdapter) Value() []byte   { return a.it.Entry().Value }
func (a *sstableSourceAdapter) Tombstone() bool { return a.it.Entry().Tombstone }

type scanCursor struct {
	src       scanSource
	valid     bool
	key       []byte
	seq       uint64
	value     []byte
	tombstone bool
}

func (c *scanCursor) advance() {
	if !c.src.Next() {
		c.valid = false
		return
	}
	c.key, c.seq, c.value, c.tombstone = c.src.Key(), c.src.Seq(), c.src.Value(), c.src.Tombstone()
	c.valid = true
}

type scanHeap []*scanCursor

func (h scanHeap) Len() int { return len(h) }
func (h scanHeap) Less(i, j int) bool {
	return sstable.CompositeCompare(h[i].key, h[i].seq, h[j].key, h[j].seq) < 0
}
func (h scanHeap) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *scanHeap) Push(x interface{}) { *h = append(*h, x.(*scanCursor)) }
func (h *scanHeap) Pop() interface{} {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

// Scanner iterates Storage's current merged view (memtable + immutable
// + SSTables) in ascending key order, newest version per key, with
// tombstones filtered out. It snapshots which sources to read from at
// creation time (while holding Storage's read lock), then performs the
// actual merge/iteration without holding that lock — consistent with
// Get's approach to avoiding a long-held lock during I/O while still
// never touching a since-closed SSTable reader (the sources snapshotted
// here are only closed by compaction/Close after this Scanner was
// already handed independent *copies* of the reader pointers it needs;
// Storage.Close waits for no in-flight Scanner in this implementation —
// see the doc comment on NewScanner for the resulting limitation).
type Scanner struct {
	h       *scanHeap
	lastKey []byte
	haveKey bool
	cur     ScanEntry
	err     error
}

// NewScanner returns a Scanner over s's current contents.
//
// Documented limitation: unlike Get (which is momentary), a Scanner
// may run for a while, and this implementation does not pin/ref-count
// the SSTable readers it captured against a concurrent compaction that
// might close them mid-scan. Callers in this milestone are expected to
// finish scanning promptly; a safe-under-concurrent-compaction cursor
// (via reader reference counting) is tracked as follow-up work for
// Milestone 6+ once the query engine needs long-lived scans that must
// coexist with background compaction.
func (s *Storage) NewScanner(ctx context.Context) (*Scanner, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	h := &scanHeap{}
	heap.Init(h)

	addSource := func(src scanSource) {
		c := &scanCursor{src: src}
		c.advance()
		if c.valid {
			heap.Push(h, c)
		}
	}

	addSource(&memtableSourceAdapter{it: s.mem.NewIterator()})
	if s.immutable != nil {
		addSource(&memtableSourceAdapter{it: s.immutable.NewIterator()})
	}
	for _, t := range s.tables {
		addSource(newSSTableSource(t.reader.NewIterator()))
	}

	return &Scanner{h: h}, nil
}

// Next advances to the next visible key, skipping older versions and
// tombstones. It returns false when exhausted or on error (check Err).
func (sc *Scanner) Next() bool {
	for sc.h.Len() > 0 {
		top := (*sc.h)[0]
		key, value, tombstone := top.key, top.value, top.tombstone

		isNewKey := !sc.haveKey || string(key) != string(sc.lastKey)

		for sc.h.Len() > 0 && string((*sc.h)[0].key) == string(key) {
			c := heap.Pop(sc.h).(*scanCursor)
			c.advance()
			if c.valid {
				heap.Push(sc.h, c)
			}
		}

		if isNewKey {
			sc.lastKey = append(sc.lastKey[:0], key...)
			sc.haveKey = true
			if tombstone {
				continue // deleted; move on to the next distinct key
			}
			sc.cur = ScanEntry{Key: append([]byte(nil), key...), Value: append([]byte(nil), value...)}
			return true
		}
	}
	return false
}

// Entry returns the current scan entry (valid only after Next returns true).
func (sc *Scanner) Entry() ScanEntry { return sc.cur }

// Err returns any error encountered during scanning (always nil in
// this milestone — no scan source can fail Next without a code bug
// panicking first; reserved for when SSTable reads can fail mid-scan
// due to I/O errors, which the sstable.Iterator used here does not yet
// propagate through this adapter layer's Next() signature).
func (sc *Scanner) Err() error { return sc.err }
