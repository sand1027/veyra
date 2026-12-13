package memtable

import "bytes"

// Iterator walks a Memtable's entries in (key ascending, sequence
// descending) order — i.e. for a given key, its newest version is
// visited first, exactly as stored. It is a point-in-time snapshot of
// the skip list's chain as of when each step is taken; concurrent
// Puts/Deletes during iteration may or may not be observed (no
// stronger guarantee is made or needed at this milestone — true
// snapshot isolation is Milestone 8's job, built on sequence-number
// filtering, not on iterator semantics).
type Iterator struct {
	list    *skipList
	cur     *node
	started bool
}

// NewIterator returns an Iterator positioned before the first entry;
// call Next to advance to the first entry.
func (m *Memtable) NewIterator() *Iterator {
	return &Iterator{list: m.list}
}

// Next advances the iterator and reports whether a new entry is
// available.
func (it *Iterator) Next() bool {
	if !it.started {
		it.started = true
		it.cur = it.list.firstNode()
	} else if it.cur != nil {
		it.cur = it.list.nextNode(it.cur)
	}
	return it.cur != nil
}

// Key returns the current entry's key.
func (it *Iterator) Key() []byte { return it.cur.ck.key }

// Seq returns the current entry's sequence number.
func (it *Iterator) Seq() uint64 { return it.cur.ck.seq }

// Value returns the current entry's value (meaningless if Tombstone()
// is true).
func (it *Iterator) Value() []byte { return it.cur.value }

// Tombstone reports whether the current entry is a deletion marker.
func (it *Iterator) Tombstone() bool { return it.cur.tombstone }

// LatestIterator walks only the newest version of each distinct key
// (still ascending by key), skipping older versions — a convenience
// for callers that just want "the current state of this memtable",
// such as a straightforward full scan before any merge-with-SSTables
// logic (engine/storage) is involved.
type LatestIterator struct {
	inner   *Iterator
	lastKey []byte
	first   bool
}

// NewLatestIterator returns a LatestIterator over m.
func (m *Memtable) NewLatestIterator() *LatestIterator {
	return &LatestIterator{inner: m.NewIterator(), first: true}
}

// Next advances to the next distinct key's newest version.
func (it *LatestIterator) Next() bool {
	for it.inner.Next() {
		if it.first || !bytes.Equal(it.inner.Key(), it.lastKey) {
			it.first = false
			it.lastKey = append(it.lastKey[:0], it.inner.Key()...)
			return true
		}
	}
	return false
}

func (it *LatestIterator) Key() []byte     { return it.inner.Key() }
func (it *LatestIterator) Seq() uint64     { return it.inner.Seq() }
func (it *LatestIterator) Value() []byte   { return it.inner.Value() }
func (it *LatestIterator) Tombstone() bool { return it.inner.Tombstone() }
