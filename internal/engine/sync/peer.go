package sync

import (
	"context"
	"fmt"
	"time"

	"veyra/internal/engine/cdc"
	"veyra/internal/engine/collection"
	"veyra/internal/engine/document"
	"veyra/internal/engine/storage"
)

// Peer bundles one node's full local engine stack (its own storage
// and CRUD layer) with the Tracker that derives version vectors from
// its change log — everything SyncOnce needs to treat this node as
// one side of a sync pass.
type Peer struct {
	NodeID      string
	Store       *storage.Storage
	Collections *collection.Collections
	Tracker     *Tracker
	// Resolver decides concurrent-edit conflicts; LWWResolver{} if nil.
	Resolver ConflictResolver
}

// NewPeer returns a Peer for nodeID, backed by store/collections.
func NewPeer(nodeID string, store *storage.Storage, collections *collection.Collections) *Peer {
	return &Peer{NodeID: nodeID, Store: store, Collections: collections, Tracker: NewTracker(store, nodeID), Resolver: LWWResolver{}}
}

func (p *Peer) resolver() ConflictResolver {
	if p.Resolver == nil {
		return LWWResolver{}
	}
	return p.Resolver
}

// Status reports this node's sync relationship with peerID, per
// docs/CDC_AND_REPLICATION.md §10.4.
type Status struct {
	PeerID              string
	LastSyncAt          time.Time // zero if never synced
	PendingLocalChanges int       // local events not yet pushed to this peer
}

// Status computes the current Status for peerID. It does not itself
// perform any sync I/O against the peer — it only reads this node's
// own local state (its own cdc log and its own persisted PeerState).
func (p *Peer) Status(ctx context.Context, peerID string) (Status, error) {
	state, err := p.Tracker.PeerStateFor(ctx, peerID)
	if err != nil {
		return Status{}, err
	}
	pending, err := cdc.Scan(ctx, p.Store, state.LastPushedSeq, "", 0)
	if err != nil {
		return Status{}, err
	}
	status := Status{PeerID: peerID, PendingLocalChanges: len(pending)}
	if state.LastSyncAtMillis > 0 {
		status.LastSyncAt = time.UnixMilli(state.LastSyncAtMillis)
	}
	return status, nil
}

// Result reports what one SyncOnce call actually did.
type Result struct {
	AppliedFromAToB int
	AppliedFromBToA int
	Conflicts       int
}

// SyncOnce runs one bidirectional sync pass between a and b: each
// side's new local changes (since the other's last-recorded
// checkpoint) are pulled and applied to the other, with concurrent
// edits to the same document resolved via the destination's
// ConflictResolver (default LWWResolver). It is idempotent — calling
// it again immediately with no new local writes on either side
// applies nothing and returns a zero Result — and safe to call
// repeatedly across a real reconnect, since every checkpoint it
// advances is durably persisted.
//
// SyncOnce assumes no *other* writer is concurrently mutating either
// side's Collections for the documents being synced while this call
// runs (a real deployment would serialize a sync pass against local
// write bursts, or shard sync by document, which this milestone's
// scope does not need to implement — see Peer's package doc comment).
func SyncOnce(ctx context.Context, a, b *Peer) (Result, error) {
	if _, err := a.Tracker.ObserveLocal(ctx); err != nil {
		return Result{}, fmt.Errorf("sync: observing %s's local changes: %w", a.NodeID, err)
	}
	if _, err := b.Tracker.ObserveLocal(ctx); err != nil {
		return Result{}, fmt.Errorf("sync: observing %s's local changes: %w", b.NodeID, err)
	}

	var result Result

	appliedAB, conflictsAB, err := syncDirection(ctx, a, b)
	if err != nil {
		return result, fmt.Errorf("sync: %s -> %s: %w", a.NodeID, b.NodeID, err)
	}
	result.AppliedFromAToB = appliedAB
	result.Conflicts += conflictsAB

	appliedBA, conflictsBA, err := syncDirection(ctx, b, a)
	if err != nil {
		return result, fmt.Errorf("sync: %s -> %s: %w", b.NodeID, a.NodeID, err)
	}
	result.AppliedFromBToA = appliedBA
	result.Conflicts += conflictsBA

	return result, nil
}

// syncDirection pulls from's new events (since to's persisted
// checkpoint for from) and applies each to to, returning how many
// were actually applied (as opposed to found already-dominated/equal
// and skipped) and how many were genuine conflicts.
func syncDirection(ctx context.Context, from, to *Peer) (applied int, conflicts int, err error) {
	state, err := to.Tracker.PeerStateFor(ctx, from.NodeID)
	if err != nil {
		return 0, 0, err
	}

	events, err := cdc.Scan(ctx, from.Store, state.LastPulledSeq, "", 0)
	if err != nil {
		return 0, 0, err
	}

	// Collapse to the single latest event per document: from.Tracker's
	// VectorFor always reports from's CURRENT (latest) vector/timestamp
	// for a document, never "as of this specific older event" — so
	// processing a stale intermediate event in this batch would
	// compare today's vector/timestamp against yesterday's content,
	// which can let a stale version win a conflict it shouldn't (found
	// by exactly that happening in this package's own determinism
	// test, not anticipated in advance). Only the last event per
	// document in a pulled batch is ever meaningful to apply.
	latestPerDoc := make(map[string]cdc.Event, len(events))
	var order []string
	for _, evt := range events {
		key := evt.Collection + "\x00" + evt.DocumentID
		if _, seen := latestPerDoc[key]; !seen {
			order = append(order, key)
		}
		latestPerDoc[key] = evt
	}

	for _, key := range order {
		evt := latestPerDoc[key]
		remoteState, found, err := from.Tracker.VectorFor(ctx, evt.Collection, evt.DocumentID)
		if err != nil {
			return applied, conflicts, err
		}
		if !found {
			// from's own Tracker hasn't recorded this document yet —
			// should not happen since ObserveLocal just ran above, but
			// fall back to a synthesized single-write vector rather
			// than erroring on what would otherwise be a transient
			// ordering hiccup.
			remoteState = DocState{
				Collection: evt.Collection, DocumentID: evt.DocumentID,
				Vector: VersionVector{from.NodeID: 1}, NodeID: from.NodeID,
				Timestamp: evt.CommitTimestamp.Physical, Deleted: evt.Op == cdc.OpDelete,
			}
		}

		wasConflict, wasApplied, err := applyRemoteEvent(ctx, to, evt, remoteState)
		if err != nil {
			return applied, conflicts, err
		}
		if wasConflict {
			conflicts++
		}
		if wasApplied {
			applied++
		}
	}

	if len(events) > 0 {
		state.LastPulledSeq = events[len(events)-1].Seq
	}
	state.LastSyncAtMillis = time.Now().UnixMilli()
	if err := to.Tracker.SetPeerStateFor(ctx, from.NodeID, state); err != nil {
		return applied, conflicts, err
	}

	// Record, from the SOURCE side, how far it has successfully pushed
	// to the destination — symmetric bookkeeping for Status's "pending
	// local changes" to be accurate from from's point of view too.
	fromState, err := from.Tracker.PeerStateFor(ctx, to.NodeID)
	if err != nil {
		return applied, conflicts, err
	}
	if len(events) > 0 {
		fromState.LastPushedSeq = events[len(events)-1].Seq
	}
	if err := from.Tracker.SetPeerStateFor(ctx, to.NodeID, fromState); err != nil {
		return applied, conflicts, err
	}

	return applied, conflicts, nil
}

// applyRemoteEvent decides, by comparing version vectors, whether evt
// (from a peer, with remote's reported DocState) should be applied to
// dest, resolving a genuine conflict via dest's ConflictResolver if
// neither side's vector dominates the other.
func applyRemoteEvent(ctx context.Context, dest *Peer, evt cdc.Event, remote DocState) (wasConflict, wasApplied bool, err error) {
	local, found, err := dest.Tracker.VectorFor(ctx, evt.Collection, evt.DocumentID)
	if err != nil {
		return false, false, err
	}
	if !found {
		if err := applyDocumentContent(ctx, dest, evt); err != nil {
			return false, false, err
		}
		if err := dest.Tracker.SetVector(ctx, remote); err != nil {
			return false, false, err
		}
		return false, true, nil
	}

	switch Compare(remote.Vector, local.Vector) {
	case ADominates:
		if err := applyDocumentContent(ctx, dest, evt); err != nil {
			return false, false, err
		}
		if err := dest.Tracker.SetVector(ctx, remote); err != nil {
			return false, false, err
		}
		return false, true, nil

	case BDominates, Equal:
		// Local already has this version (or something strictly
		// newer): nothing to apply.
		return false, false, nil

	default: // Concurrent: a genuine conflict.
		decision, err := dest.resolver().Resolve(ctx, ResolveInput{Local: local, Remote: remote})
		if err != nil {
			return true, false, err
		}
		merged := Merge(local.Vector, remote.Vector)
		if decision == KeepLocal {
			if err := dest.Tracker.SetVector(ctx, DocState{
				Collection: local.Collection, DocumentID: local.DocumentID,
				Vector: merged, NodeID: local.NodeID, Timestamp: local.Timestamp, Deleted: local.Deleted,
			}); err != nil {
				return true, false, err
			}
			return true, false, nil
		}
		if err := applyDocumentContent(ctx, dest, evt); err != nil {
			return true, false, err
		}
		if err := dest.Tracker.SetVector(ctx, DocState{
			Collection: remote.Collection, DocumentID: remote.DocumentID,
			Vector: merged, NodeID: remote.NodeID, Timestamp: remote.Timestamp, Deleted: remote.Deleted,
		}); err != nil {
			return true, false, err
		}
		return true, true, nil
	}
}

// applyDocumentContent writes evt's resulting content into dest's
// Collections (an upsert-by-_id for insert/update, a delete for
// delete), then marks dest.Tracker's cursor past whatever new local
// cdc event that write itself produced — critical: that new event
// must NOT be picked up by a later ObserveLocal and counted as an
// independent local edit, since the caller (applyRemoteEvent) already
// recorded the correct adopted-from-remote (or merged) vector for it
// directly via SetVector.
func applyDocumentContent(ctx context.Context, dest *Peer, evt cdc.Event) error {
	switch evt.Op {
	case cdc.OpDelete:
		if _, err := dest.Collections.DeleteOne(ctx, evt.Collection, collection.Filter{"_id": evt.DocumentID}); err != nil {
			return err
		}
	default:
		if evt.After == nil {
			return fmt.Errorf("sync: %s event for %s/%s has no after-image", evt.Op, evt.Collection, evt.DocumentID)
		}
		fields := document.ToGoDocument(*evt.After)
		delete(fields, "_id")
		res, err := dest.Collections.UpdateOne(ctx, evt.Collection, collection.Filter{"_id": evt.DocumentID}, collection.Update{Set: fields})
		if err != nil {
			return err
		}
		if res.MatchedCount == 0 {
			fields["_id"] = evt.DocumentID
			if _, err := dest.Collections.InsertOne(ctx, evt.Collection, fields); err != nil {
				return err
			}
		}
	}
	return dest.Tracker.MarkProcessed(ctx, dest.Store.CurrentSeq())
}
