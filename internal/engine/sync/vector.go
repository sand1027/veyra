// Package sync implements Veyra's local-first/offline synchronization
// (docs/CDC_AND_REPLICATION.md §10): bidirectional reconciliation
// between two independent, full Veyra instances (e.g. an offline
// mobile node and a central instance), each with its own writes,
// built on top of the Milestone 10 change log as the sync transport —
// not on Milestone 11's physical WAL replication, which assumes a
// single writer and byte-for-byte convergence. This package is
// explicitly the "multiple writers, logical-level, conflicts
// possible" side of the distinction §11's comparison table draws; see
// replication's own package doc comment for the other side.
package sync

// VersionVector maps a node ID to how many writes that node has made
// to the document this vector belongs to, per
// docs/CDC_AND_REPLICATION.md §10.2. A nil/empty VersionVector means
// "never tracked" — not the same as "tracked at zero" for any
// purpose this package cares about (Dominates/Compare treat a nil
// vector identically to an all-zero one, since a missing entry and an
// explicit zero mean the same thing: that node has never written
// this document).
type VersionVector map[string]uint64

// Clone returns an independent copy, safe to mutate without affecting v.
func (v VersionVector) Clone() VersionVector {
	out := make(VersionVector, len(v))
	for k, val := range v {
		out[k] = val
	}
	return out
}

// Increment returns a clone of v with nodeID's counter advanced by one.
func (v VersionVector) Increment(nodeID string) VersionVector {
	out := v.Clone()
	out[nodeID] = out[nodeID] + 1
	return out
}

// get returns v[node], treating a nil v the same as an empty map.
func (v VersionVector) get(node string) uint64 {
	if v == nil {
		return 0
	}
	return v[node]
}

// Relation classifies how two version vectors compare, per
// docs/CDC_AND_REPLICATION.md §10.2.
type Relation int

const (
	// Equal: every entry matches.
	Equal Relation = iota
	// ADominates: a's view is a causal superset of b's (every entry in
	// a is >= the matching entry in b, and at least one is strictly
	// greater) — a is causally newer.
	ADominates
	// BDominates: the mirror of ADominates.
	BDominates
	// Concurrent: neither dominates — a genuine conflict, concurrent
	// edits on different nodes since their last sync.
	Concurrent
)

// Compare classifies the relationship between a and b.
func Compare(a, b VersionVector) Relation {
	aGreater, bGreater := false, false
	seen := make(map[string]struct{}, len(a)+len(b))
	for node := range a {
		seen[node] = struct{}{}
	}
	for node := range b {
		seen[node] = struct{}{}
	}
	for node := range seen {
		av, bv := a.get(node), b.get(node)
		switch {
		case av > bv:
			aGreater = true
		case bv > av:
			bGreater = true
		}
	}
	switch {
	case aGreater && bGreater:
		return Concurrent
	case aGreater:
		return ADominates
	case bGreater:
		return BDominates
	default:
		return Equal
	}
}

// Merge returns the element-wise maximum of a and b — the vector that
// dominates (or equals) both, used once a conflict has been resolved:
// whichever side's content wins, the resulting vector must still
// reflect that both sides' prior knowledge is now accounted for, so a
// future comparison against either original vector correctly reports
// "already seen" rather than re-flagging the same conflict.
func Merge(a, b VersionVector) VersionVector {
	out := make(VersionVector, len(a)+len(b))
	for node, v := range a {
		out[node] = v
	}
	for node, v := range b {
		if v > out[node] {
			out[node] = v
		}
	}
	return out
}
