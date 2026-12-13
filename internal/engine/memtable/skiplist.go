// Package memtable implements Veyra's in-memory, sorted write buffer:
// a skip list keyed by (user key ascending, sequence number
// descending), so the newest version of a key is always the first one
// encountered when seeking to it. See docs/STORAGE_ENGINE_DESIGN.md §3.
//
// Implementation note (documented deviation from the design doc's
// aspirational phrasing): the design doc describes "lock-free reads"
// via atomic pointers. This implementation instead guards the skip
// list with a single sync.RWMutex (readers take RLock, writers take
// Lock). A true lock-free skip list is a meaningfully harder piece of
// concurrent code to get right, and correctness is prioritized over
// that optimization for this milestone; it is tracked as explicit
// future work rather than attempted and under-verified. Concurrent
// correctness of the RWMutex-based design is covered by this package's
// -race-clean concurrent tests.
package memtable

import (
	"bytes"
	"math/rand"
	"sync"
)

const (
	maxHeight   = 16
	probability = 0.25
)

// compositeKey is the skip list's actual sort key: a user key plus a
// sequence number, ordered (key asc, seq desc).
type compositeKey struct {
	key []byte
	seq uint64
}

// compare returns -1, 0, or 1 as a < b, a == b, a > b under the
// (key asc, seq desc) ordering.
func compare(a, b compositeKey) int {
	if c := bytes.Compare(a.key, b.key); c != 0 {
		return c
	}
	switch {
	case a.seq > b.seq:
		return -1
	case a.seq < b.seq:
		return 1
	default:
		return 0
	}
}

type node struct {
	ck        compositeKey
	value     []byte
	tombstone bool
	next      []*node
}

type skipList struct {
	mu     sync.RWMutex
	head   *node
	height int
	rng    *rand.Rand
	length int
}

func newSkipList() *skipList {
	return &skipList{
		head:   &node{next: make([]*node, maxHeight)},
		height: 1,
		rng:    rand.New(rand.NewSource(1)), //nolint:gosec // level selection only; not security-sensitive
	}
}

func (s *skipList) randomHeight() int {
	h := 1
	for h < maxHeight && s.rng.Float64() < probability {
		h++
	}
	return h
}

// findPredecessors locates, for each level, the last node whose key is
// strictly less than target, and returns the first node at level 0
// whose key is >= target (or nil if none). Caller must hold s.mu.
func (s *skipList) findPredecessors(target compositeKey) (preds [maxHeight]*node, found *node) {
	cur := s.head
	for level := s.height - 1; level >= 0; level-- {
		for cur.next[level] != nil && compare(cur.next[level].ck, target) < 0 {
			cur = cur.next[level]
		}
		preds[level] = cur
	}
	found = cur.next[0]
	return preds, found
}

// upsert inserts a new (key, seq) -> value/tombstone entry, or updates
// an existing node with the exact same (key, seq) in place (idempotent
// re-application, e.g. if a WAL record were ever replayed twice).
// Returns the number of bytes newly accounted for (0 if this was an
// in-place update of an existing node's value).
func (s *skipList) upsert(ck compositeKey, value []byte, tombstone bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	preds, existing := s.findPredecessors(ck)
	if existing != nil && compare(existing.ck, ck) == 0 {
		existing.value = value
		existing.tombstone = tombstone
		return 0
	}

	height := s.randomHeight()
	if height > s.height {
		for level := s.height; level < height; level++ {
			preds[level] = s.head
		}
		s.height = height
	}

	n := &node{ck: ck, value: value, tombstone: tombstone, next: make([]*node, height)}
	for level := 0; level < height; level++ {
		n.next[level] = preds[level].next[level]
		preds[level].next[level] = n
	}
	s.length++
	return len(ck.key) + len(value)
}

// seekFirstForKey returns the first node whose key equals key (which,
// by construction, is the node with the highest sequence number for
// that key — the latest version), or nil if key has no entries.
func (s *skipList) seekFirstForKey(key []byte) *node {
	s.mu.RLock()
	defer s.mu.RUnlock()

	target := compositeKey{key: key, seq: ^uint64(0)} // highest possible seq sorts first within the key group
	_, found := s.findPredecessors(target)
	if found == nil || !bytes.Equal(found.ck.key, key) {
		return nil
	}
	return found
}

// seekFirstForKeyAtOrBelow returns the first node for key whose
// sequence number is <= maxSeq (the newest version visible at a given
// MVCC/read snapshot), or nil if none qualifies. Exposed for the
// future snapshot-read path (Milestone 8); Milestone 3's Memtable.Get
// uses seekFirstForKey (always "latest") since there is no snapshot
// concept yet at this milestone.
func (s *skipList) seekFirstForKeyAtOrBelow(key []byte, maxSeq uint64) *node {
	s.mu.RLock()
	defer s.mu.RUnlock()

	target := compositeKey{key: key, seq: maxSeq}
	_, found := s.findPredecessors(target)
	for found != nil && bytes.Equal(found.ck.key, key) && found.ck.seq > maxSeq {
		found = found.next[0]
	}
	if found == nil || !bytes.Equal(found.ck.key, key) {
		return nil
	}
	return found
}

func (s *skipList) len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.length
}

// firstNode returns the lowest-order node (for forward iteration),
// holding RLock for the duration of the caller-supplied walk is the
// iterator's responsibility, not this snapshot accessor's — see
// iterator.go, which takes its own consistent view by locking per-step.
func (s *skipList) firstNode() *node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.head.next[0]
}

func (s *skipList) nextNode(n *node) *node {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return n.next[0]
}
