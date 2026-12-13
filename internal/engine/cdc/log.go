package cdc

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"veyra/internal/engine/storage"
)

// ErrCheckpointTooOld is returned by Scan when afterSeq names a
// resume position whose events have already been pruned by retention
// (retention.go) — docs/CDC_AND_REPLICATION.md §5's "checkpoint too
// old" error, distinct from silently resuming from a later point so a
// consumer can detect it needs a full resync instead of missing
// events without knowing it.
var ErrCheckpointTooOld = errors.New("cdc: checkpoint seq has been pruned by retention; full resync required")

// Scan replays the change log: every event with seq > afterSeq (0
// scans from the very first event), in ascending seq order, optionally
// filtered to a single collection (""= every collection). This is a
// plain scan of the change-log keyspace — the "IndexScanOp-style range
// iterator" docs/CDC_AND_REPLICATION.md §5 calls for — reusing
// storage.Storage's existing full-keyspace Scanner the same way
// engine/collection's own collection-scan fallback does, rather than
// a bespoke replay mechanism.
//
// A limit <= 0 means unlimited.
func Scan(ctx context.Context, store *storage.Storage, afterSeq uint64, collection string, limit int) ([]Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if tooOld, err := isCheckpointTooOld(ctx, store, afterSeq); err != nil {
		return nil, err
	} else if tooOld {
		return nil, ErrCheckpointTooOld
	}

	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return nil, err
	}
	prefix := changeLogPrefix()

	var events []Event
	for scanner.Next() {
		if limit > 0 && len(events) >= limit {
			break
		}
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		seq, ok := seqFromChangeLogKey(e.Key)
		if !ok || seq <= afterSeq {
			continue
		}
		evt, err := decode(seq, e.Value)
		if err != nil {
			return nil, fmt.Errorf("cdc: decoding change event at seq %d: %w", seq, err)
		}
		if collection != "" && evt.Collection != collection {
			continue
		}
		events = append(events, evt)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return events, nil
}
