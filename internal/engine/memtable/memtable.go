package memtable

import "sync/atomic"

// Entry is one versioned value as stored in a Memtable.
type Entry struct {
	Seq       uint64
	Value     []byte
	Tombstone bool
}

// Memtable is Veyra's in-memory write buffer: a sorted, versioned,
// concurrency-safe map from key to value, backed by a skip list. Keys
// may have multiple versions (one per Put/Delete at a distinct
// sequence number); Get always returns the newest version.
//
// A Memtable is created fresh for each "generation" of writes; once it
// reaches its configured size threshold, the owning storage layer
// (engine/storage, built on top of this package) marks it immutable by
// simply no longer calling Put/Delete on it and handing it to the
// flush path — Memtable itself has no "freeze" method because nothing
// about its internals needs to change to stop being written to.
type Memtable struct {
	list        *skipList
	approxBytes int64 // atomic
}

// New creates an empty Memtable.
func New() *Memtable {
	return &Memtable{list: newSkipList()}
}

// Put records value for key at sequence number seq (the caller is
// responsible for assigning seq, typically the WAL LSN of the record
// this Put corresponds to — see docs/STORAGE_ENGINE_DESIGN.md §9.3 on
// using write sequence/MVCC timestamps as the memtable's version key).
func (m *Memtable) Put(key, value []byte, seq uint64) {
	n := m.list.upsert(compositeKey{key: cloneBytes(key), seq: seq}, cloneBytes(value), false)
	atomic.AddInt64(&m.approxBytes, int64(n))
}

// Delete records a tombstone for key at sequence number seq.
func (m *Memtable) Delete(key []byte, seq uint64) {
	n := m.list.upsert(compositeKey{key: cloneBytes(key), seq: seq}, nil, true)
	atomic.AddInt64(&m.approxBytes, int64(n))
}

// Get returns the newest recorded entry for key (which may be a
// tombstone — callers must check Entry.Tombstone, Get does not hide
// deleted keys the way a higher-level "is this key present" API
// would), and whether any entry exists for key at all.
func (m *Memtable) Get(key []byte) (Entry, bool) {
	n := m.list.seekFirstForKey(key)
	if n == nil {
		return Entry{}, false
	}
	return Entry{Seq: n.ck.seq, Value: n.value, Tombstone: n.tombstone}, true
}

// GetAtOrBelow returns the newest entry for key with sequence number
// <= maxSeq — the value visible to a reader holding a snapshot at
// maxSeq. Reserved for Milestone 8's snapshot-isolation reads; Get
// above is what Milestones 3-7 use.
func (m *Memtable) GetAtOrBelow(key []byte, maxSeq uint64) (Entry, bool) {
	n := m.list.seekFirstForKeyAtOrBelow(key, maxSeq)
	if n == nil {
		return Entry{}, false
	}
	return Entry{Seq: n.ck.seq, Value: n.value, Tombstone: n.tombstone}, true
}

// Len returns the number of versioned entries (not distinct keys) in
// the Memtable.
func (m *Memtable) Len() int {
	return m.list.len()
}

// ApproximateSize estimates the Memtable's heap footprint in bytes
// (sum of key+value lengths actually inserted; does not account for
// skip-list node/pointer overhead), used by the storage layer to
// decide when to flush.
func (m *Memtable) ApproximateSize() int64 {
	return atomic.LoadInt64(&m.approxBytes)
}

func cloneBytes(b []byte) []byte {
	if b == nil {
		return nil
	}
	cp := make([]byte, len(b))
	copy(cp, b)
	return cp
}
