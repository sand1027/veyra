package sync

import "context"

// DocState is one document's sync metadata as tracked by a Tracker:
// its version vector, which node most recently wrote the version this
// state describes, when (wall-clock; see CommitTimestamp's doc
// comment in internal/engine/cdc for why this isn't a real HLC yet),
// and whether that version is a delete.
type DocState struct {
	Collection string
	DocumentID string
	Vector     VersionVector
	NodeID     string
	Timestamp  int64
	Deleted    bool
}

// ResolveInput carries both sides of a detected conflict (Compare
// returned Concurrent) for a ConflictResolver to decide between.
type ResolveInput struct {
	Local  DocState
	Remote DocState
}

// ResolveDecision is a ConflictResolver's verdict: which side's
// document content should end up as the merged result.
type ResolveDecision int

const (
	KeepLocal ResolveDecision = iota
	KeepRemote
)

// ConflictResolver decides how to resolve a detected conflict, per
// docs/CDC_AND_REPLICATION.md §10.3: "A pluggable ConflictResolver
// interface is defined so applications with different needs ... can
// supply their own resolution function; LWW is the built-in default,
// not the only option."
type ConflictResolver interface {
	Resolve(ctx context.Context, in ResolveInput) (ResolveDecision, error)
}

// LWWResolver is the default resolver: deterministic last-writer-wins
// using (Timestamp, NodeID) as a total-order tiebreak (higher wins),
// per docs/CDC_AND_REPLICATION.md §10.3. This is explicitly not a
// CRDT-style merge and does not guarantee preserving both concurrent
// edits — stated here exactly as plainly as the design doc states it,
// not papered over.
type LWWResolver struct{}

func (LWWResolver) Resolve(_ context.Context, in ResolveInput) (ResolveDecision, error) {
	if in.Remote.Timestamp != in.Local.Timestamp {
		if in.Remote.Timestamp > in.Local.Timestamp {
			return KeepRemote, nil
		}
		return KeepLocal, nil
	}
	// Equal timestamps (including the common case of both being 0 in a
	// test that never set one): break the tie on NodeID, per the
	// design doc's "higher (timestamp, nodeId) wins" rule.
	if in.Remote.NodeID > in.Local.NodeID {
		return KeepRemote, nil
	}
	return KeepLocal, nil
}
