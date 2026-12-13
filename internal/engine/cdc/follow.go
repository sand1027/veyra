package cdc

import (
	"context"

	"veyra/internal/engine/storage"
)

// Cursor delivers a consumer every change event with seq > afterSeq,
// starting with a durable backlog (via Scan) and continuing with live
// events from a Broadcaster, deduplicated against the backlog by seq
// — combining them naively (subscribe, then separately Scan) would
// have a gap: any event committed after Scan reads its snapshot but
// before the live subscription is registered would never be seen.
// Follow closes that gap by subscribing FIRST, buffering whatever
// arrives live during the backlog scan, and only afterward replaying
// the backlog followed by the buffered-and-deduplicated live events —
// so a Cursor from Follow genuinely never misses a committed event
// once it is positioned at a given seq, matching
// docs/CDC_AND_REPLICATION.md §5's replay guarantee combined with live
// tailing.
type Cursor struct {
	store       *storage.Storage
	broadcaster *Broadcaster
	sub         *Subscriber
	lastSeq     uint64

	backlog []Event
	cur     Event
	err     error
	closed  bool
}

// Follow starts a Cursor over every event after afterSeq, optionally
// filtered to one collection. Returns ErrCheckpointTooOld if afterSeq
// has already been pruned by retention.
func Follow(ctx context.Context, store *storage.Storage, broadcaster *Broadcaster, afterSeq uint64, collection string) (*Cursor, error) {
	sub := broadcaster.Subscribe(collection)

	backlog, err := Scan(ctx, store, afterSeq, collection, 0)
	if err != nil {
		broadcaster.Unsubscribe(sub)
		return nil, err
	}

	lastSeq := afterSeq
	if len(backlog) > 0 {
		lastSeq = backlog[len(backlog)-1].Seq
	}

	return &Cursor{store: store, broadcaster: broadcaster, sub: sub, lastSeq: lastSeq, backlog: backlog}, nil
}

// Next advances to the next event, blocking (respecting ctx) if
// nothing is available yet. Returns false when the cursor is closed
// or ctx is done; check Err to tell which (ctx.Err() either way if
// that's what stopped it).
func (c *Cursor) Next(ctx context.Context) bool {
	if c.closed {
		return false
	}
	for {
		if len(c.backlog) > 0 {
			c.cur, c.backlog = c.backlog[0], c.backlog[1:]
			if c.cur.Seq > c.lastSeq {
				c.lastSeq = c.cur.Seq
			}
			return true
		}
		select {
		case <-ctx.Done():
			c.err = ctx.Err()
			return false
		case evt, ok := <-c.sub.Events():
			if !ok {
				c.err = c.sub.Err()
				return false
			}
			if evt.Seq <= c.lastSeq {
				continue // already delivered via the backlog scan
			}
			c.cur = evt
			c.lastSeq = evt.Seq
			return true
		}
	}
}

// Event returns the current event (valid only after Next returns true).
func (c *Cursor) Event() Event { return c.cur }

// Err returns the error, if any, that stopped Next. A plain Close
// (not a slow-consumer disconnect or ctx cancellation) leaves this nil.
func (c *Cursor) Err() error { return c.err }

// LastSeq returns the seq of the last event delivered (or afterSeq if
// none yet) — a consumer's checkpoint to persist and resume from.
func (c *Cursor) LastSeq() uint64 { return c.lastSeq }

// Close unsubscribes the cursor from live events. Safe to call more
// than once.
func (c *Cursor) Close() {
	if c.closed {
		return
	}
	c.closed = true
	c.broadcaster.Unsubscribe(c.sub)
}
