// Package replication implements Veyra's primary-to-replica physical
// WAL streaming (docs/CDC_AND_REPLICATION.md §9): a replica converges
// to the exact same state as its primary by receiving and applying
// the primary's own raw WAL records, in order, reusing
// internal/engine/wal/internal/engine/storage's existing
// ReadWALFrom/ApplyReplicatedRecord primitives rather than a separate
// logical-replay implementation (§9.1's "why physical, not CDC-event,
// replication").
//
// This package is transport-agnostic: StreamToReplica and
// ApplyFromPrimary take plain send/recv/ack callbacks, so the actual
// wire protocol (a gRPC bidirectional stream, internal/server's
// GRPCReplicationServer) is a thin adapter around them — exactly the
// same split Milestone 10's cdc.Broadcaster/Follow made between the
// durable mechanism and its eventual transport.
package replication

import (
	"context"
	"time"

	"veyra/internal/engine/storage"
	"veyra/internal/engine/wal"
)

// DefaultPollInterval is how often StreamToReplica checks the
// primary's WAL for new records when it has already caught up and is
// waiting for new writes — a plain poll, not an event-driven push.
// Polling the WAL directly (rather than building a second broadcaster
// alongside cdc's) keeps catch-up and live-tailing a single code path
// through ReadWALFrom, at the cost of up to one interval's extra
// latency before a replica sees a very recent write; given
// replication is for availability/read-scaling, not synchronous
// durability, this trade-off is stated plainly rather than hidden.
const DefaultPollInterval = 200 * time.Millisecond

// Health reports a replica's position relative to its primary, per
// docs/CDC_AND_REPLICATION.md §9.4.
type Health struct {
	PrimaryLSN uint64
	ReplicaLSN uint64
	// LagLSN is PrimaryLSN-ReplicaLSN, floored at 0 (a replica that has
	// caught all the way up, or whose report raced ahead of a stale
	// PrimaryLSN snapshot, never reports negative lag).
	LagLSN uint64
}

// ComputeHealth builds a Health from the two raw LSNs.
func ComputeHealth(primaryLSN, replicaLSN uint64) Health {
	var lag uint64
	if primaryLSN > replicaLSN {
		lag = primaryLSN - replicaLSN
	}
	return Health{PrimaryLSN: primaryLSN, ReplicaLSN: replicaLSN, LagLSN: lag}
}

// StreamToReplica drives the primary side of one replica connection:
// starting just after fromLSN (the replica's own reported resume
// position — "registration" and "initial sync" are both just this
// call starting from 0 or from wherever the replica last got to),
// it repeatedly reads newly available WAL records
// (primary.ReadWALFrom) and hands each non-empty batch to send, until
// ctx is canceled (the connection is going away) or send itself
// returns an error (the transport broke). When there is nothing new,
// it waits up to pollInterval (DefaultPollInterval if <= 0) before
// checking again, rather than busy-polling.
//
// Returns wal.ErrResyncRequired verbatim if fromLSN has already fallen
// out of retention (ReadWALFrom's own detection — see its doc
// comment on why this essentially never triggers today, with no WAL
// GC implemented yet, but is real and tested).
func StreamToReplica(ctx context.Context, primary *storage.Storage, fromLSN uint64, pollInterval time.Duration, send func([]wal.Record) error) error {
	if pollInterval <= 0 {
		pollInterval = DefaultPollInterval
	}
	lastSent := fromLSN
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		records, err := primary.ReadWALFrom(ctx, lastSent)
		if err != nil {
			return err
		}
		if len(records) > 0 {
			if err := send(records); err != nil {
				return err
			}
			lastSent = records[len(records)-1].LSN
			continue // check again immediately: there may be more backlog
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// ApplyFromPrimary drives the replica side: it repeatedly calls recv
// for the next batch of records (however the transport delivers one —
// a gRPC stream Recv, a test's in-memory channel, ...), applies each
// record in order via replica.ApplyReplicatedRecord, and calls ack
// with the new last-applied LSN (replica.CurrentSeq(), which — because
// physical replication writes the primary's own LSNs verbatim — is
// already exactly the right durable resume position with no separate
// persisted checkpoint needed; see ApplyReplicatedRecord's doc
// comment on why a restart self-heals through this same mechanism).
// It returns whatever error recv, apply, or ack produces, or ctx's
// error once canceled.
func ApplyFromPrimary(ctx context.Context, replica *storage.Storage, recv func() ([]wal.Record, error), ack func(lastAppliedLSN uint64) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		records, err := recv()
		if err != nil {
			return err
		}
		for _, rec := range records {
			if err := replica.ApplyReplicatedRecord(ctx, rec); err != nil {
				return err
			}
		}
		if len(records) > 0 {
			if err := ack(replica.CurrentSeq()); err != nil {
				return err
			}
		}
	}
}
