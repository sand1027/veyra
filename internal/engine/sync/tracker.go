package sync

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"

	"veyra/internal/engine/cdc"
	"veyra/internal/engine/storage"
)

// vectorNamespace and cursorNamespace are Tracker's reserved keyspace
// prefixes, following the same encodeNamePrefix convention
// engine/collection, engine/indexing, and internal/auth each already
// use for their own reserved namespaces.
const (
	vectorNamespace = "$sync_vv"
	cursorKey       = "$sync_cursor"
	peerNamespace   = "$sync_peer"
)

func encodeNamePrefix(name string) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(name)))
	return append(buf, name...)
}

func docStateKey(collection, documentID string) []byte {
	key := encodeNamePrefix(vectorNamespace)
	key = append(key, encodeNamePrefix(collection)...)
	return append(key, documentID...)
}

func peerStateKey(peerID string) []byte {
	return append(encodeNamePrefix(peerNamespace), peerID...)
}

type storedDocState struct {
	Vector    VersionVector `json:"vector"`
	NodeID    string        `json:"node_id"`
	Timestamp int64         `json:"timestamp"`
	Deleted   bool          `json:"deleted"`
}

// Tracker maintains per-document VersionVectors for one node, derived
// incrementally from that node's own local change log
// (internal/engine/cdc) — per docs/CDC_AND_REPLICATION.md §10.1, sync
// "must operate at the logical (document-level) layer, which is
// exactly what CDC events already represent," so a Tracker never
// needs engine/collection's CRUD paths to be changed at all; it just
// consumes their already-existing change events.
//
// A Tracker's own progress (ObserveLocal's cursor) is itself durably
// persisted in store, so it survives a process restart exactly the
// way any other cdc consumer's checkpoint would.
type Tracker struct {
	store  *storage.Storage
	nodeID string
}

// NewTracker returns a Tracker for nodeID, backed by store.
func NewTracker(store *storage.Storage, nodeID string) *Tracker {
	return &Tracker{store: store, nodeID: nodeID}
}

// NodeID returns the node ID this Tracker increments on local writes.
func (t *Tracker) NodeID() string { return t.nodeID }

// VectorFor returns the current DocState for (collection, documentID),
// or found=false if this document has never been tracked (no local or
// applied-remote write has touched it since this Tracker started
// observing).
func (t *Tracker) VectorFor(ctx context.Context, collection, documentID string) (DocState, bool, error) {
	raw, found, err := t.store.Get(ctx, docStateKey(collection, documentID))
	if err != nil || !found {
		return DocState{}, false, err
	}
	var stored storedDocState
	if err := json.Unmarshal(raw, &stored); err != nil {
		return DocState{}, false, fmt.Errorf("sync: decoding doc state for %s/%s: %w", collection, documentID, err)
	}
	return DocState{
		Collection: collection,
		DocumentID: documentID,
		Vector:     stored.Vector,
		NodeID:     stored.NodeID,
		Timestamp:  stored.Timestamp,
		Deleted:    stored.Deleted,
	}, true, nil
}

// SetVector durably overwrites the tracked DocState for state's
// (Collection, DocumentID) — used both by ObserveLocal (recording a
// local edit) and by the sync engine (peer.go) when adopting a
// resolved/merged vector after applying or acknowledging a remote
// change, which must NOT go through the "increment nodeID" path
// ObserveLocal uses for a genuinely new local edit.
func (t *Tracker) SetVector(ctx context.Context, state DocState) error {
	stored := storedDocState{Vector: state.Vector, NodeID: state.NodeID, Timestamp: state.Timestamp, Deleted: state.Deleted}
	raw, err := json.Marshal(stored)
	if err != nil {
		return fmt.Errorf("sync: encoding doc state: %w", err)
	}
	return t.store.Put(ctx, docStateKey(state.Collection, state.DocumentID), raw)
}

// cursor returns the seq of the last local cdc event ObserveLocal has
// already accounted for (0 if none yet).
func (t *Tracker) cursor(ctx context.Context) (uint64, error) {
	raw, found, err := t.store.Get(ctx, []byte(cursorKey))
	if err != nil || !found || len(raw) != 8 {
		return 0, err
	}
	return binary.BigEndian.Uint64(raw), nil
}

// MarkProcessed advances the cursor to at least seq, without touching
// any document's vector — used by the sync engine right after it
// applies a remote change through the normal collection CRUD path
// (which produces its own new local cdc event): that event must be
// skipped by a later ObserveLocal, not accounted for as an
// independent local edit (SetVector already recorded the correct,
// merged vector for it directly).
func (t *Tracker) MarkProcessed(ctx context.Context, seq uint64) error {
	current, err := t.cursor(ctx)
	if err != nil {
		return err
	}
	if seq <= current {
		return nil
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, seq)
	return t.store.Put(ctx, []byte(cursorKey), buf)
}

// ObserveLocal advances past any new local cdc events (since this
// Tracker's own durable cursor) and, for each one, increments nodeID's
// counter on that document's version vector — the mechanism by which
// a genuinely new local write becomes visible as "this node's clock
// advanced" to a peer during the next sync pass. Safe to call
// repeatedly (idempotent: a second call with no new events does
// nothing) and safe to call after a restart.
func (t *Tracker) ObserveLocal(ctx context.Context) (processed int, err error) {
	cursor, err := t.cursor(ctx)
	if err != nil {
		return 0, err
	}
	events, err := cdc.Scan(ctx, t.store, cursor, "", 0)
	if err != nil {
		return 0, err
	}
	for _, evt := range events {
		existing, _, err := t.VectorFor(ctx, evt.Collection, evt.DocumentID)
		if err != nil {
			return processed, err
		}
		newState := DocState{
			Collection: evt.Collection,
			DocumentID: evt.DocumentID,
			Vector:     existing.Vector.Increment(t.nodeID),
			NodeID:     t.nodeID,
			Timestamp:  evt.CommitTimestamp.Physical,
			Deleted:    evt.Op == cdc.OpDelete,
		}
		if err := t.SetVector(ctx, newState); err != nil {
			return processed, err
		}
		processed++
	}
	if len(events) > 0 {
		if err := t.MarkProcessed(ctx, events[len(events)-1].Seq); err != nil {
			return processed, err
		}
	}
	return processed, nil
}

// PeerState is one peer's persisted sync progress, from this node's
// point of view — docs/CDC_AND_REPLICATION.md §10.4's "last successful
// sync timestamp" and the bookkeeping needed for "pending local
// changes not yet acknowledged by the peer."
type PeerState struct {
	// LastPulledSeq is the highest seq pulled from this peer and
	// applied (or already known-dominated/equal — see peer.go) locally.
	LastPulledSeq uint64
	// LastPushedSeq is the highest LOCAL seq this node has successfully
	// pushed to this peer.
	LastPushedSeq uint64
	// LastSyncAtMillis is when a sync pass with this peer last
	// completed (wall-clock, Unix millis; 0 if never).
	LastSyncAtMillis int64
}

type storedPeerState struct {
	LastPulledSeq    uint64 `json:"last_pulled_seq"`
	LastPushedSeq    uint64 `json:"last_pushed_seq"`
	LastSyncAtMillis int64  `json:"last_sync_at_millis"`
}

// PeerStateFor returns the persisted PeerState for peerID, or a zero
// PeerState if this node has never synced with it.
func (t *Tracker) PeerStateFor(ctx context.Context, peerID string) (PeerState, error) {
	raw, found, err := t.store.Get(ctx, peerStateKey(peerID))
	if err != nil || !found {
		return PeerState{}, err
	}
	var stored storedPeerState
	if err := json.Unmarshal(raw, &stored); err != nil {
		return PeerState{}, fmt.Errorf("sync: decoding peer state for %q: %w", peerID, err)
	}
	return PeerState{LastPulledSeq: stored.LastPulledSeq, LastPushedSeq: stored.LastPushedSeq, LastSyncAtMillis: stored.LastSyncAtMillis}, nil
}

// SetPeerStateFor durably persists state for peerID.
func (t *Tracker) SetPeerStateFor(ctx context.Context, peerID string, state PeerState) error {
	stored := storedPeerState{LastPulledSeq: state.LastPulledSeq, LastPushedSeq: state.LastPushedSeq, LastSyncAtMillis: state.LastSyncAtMillis}
	raw, err := json.Marshal(stored)
	if err != nil {
		return fmt.Errorf("sync: encoding peer state: %w", err)
	}
	return t.store.Put(ctx, peerStateKey(peerID), raw)
}
