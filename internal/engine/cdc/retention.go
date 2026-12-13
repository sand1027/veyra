package cdc

import (
	"bytes"
	"context"
	"encoding/binary"
	"time"

	"veyra/internal/engine/storage"
)

// Retention configures PruneOlderThan. Per
// docs/CDC_AND_REPLICATION.md §3, retention is independent of WAL
// segment retention and just governs how long change-log entries stay
// queryable before being allowed to disappear.
type Retention struct {
	// MaxAge is how long an event is kept, measured against its
	// CommitTimestamp.Physical (wall-clock time) and the current time
	// at the moment PruneOlderThan runs. Zero means "no age-based
	// pruning" (MaxAge is the only policy this implementation
	// supports today; a size-based policy is documented as a
	// possibility in CDC_AND_REPLICATION.md §3 but not implemented).
	MaxAge time.Duration
}

// DefaultRetention matches docs/CDC_AND_REPLICATION.md §3's default
// (24 hours).
var DefaultRetention = Retention{MaxAge: 24 * time.Hour}

// PruneOlderThan deletes every change-log entry older than r.MaxAge
// (as of now) and advances the retention watermark (watermarkKey) past
// the newest entry it removed, so a later Scan can tell whether a
// requested resume position still has its events available (see
// isCheckpointTooOld). It returns the number of entries removed.
//
// Unlike regular document deletes, pruned change-log entries are
// deleted outright (Storage.Delete), not retained as a before-image
// anywhere — once pruned, an event is really gone, exactly like
// docs/CDC_AND_REPLICATION.md §3 describes ("old entries are simply
// allowed to be compacted away once older than the retention
// policy"); this call issues the deletes, and the engine's existing
// compaction (internal/engine/storage's single-level full merge)
// reclaims the space the same way it reclaims any other deleted key.
func PruneOlderThan(ctx context.Context, store *storage.Storage, r Retention, now time.Time) (removed int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if r.MaxAge <= 0 {
		return 0, nil
	}
	cutoff := now.Add(-r.MaxAge).UnixMilli()

	scanner, err := store.NewScanner(ctx)
	if err != nil {
		return 0, err
	}
	prefix := changeLogPrefix()

	var newWatermark uint64
	var haveNewWatermark bool
	var toDelete [][]byte
	for scanner.Next() {
		e := scanner.Entry()
		if !bytes.HasPrefix(e.Key, prefix) {
			continue
		}
		seq, ok := seqFromChangeLogKey(e.Key)
		if !ok {
			continue
		}
		evt, err := decode(seq, e.Value)
		if err != nil {
			return removed, err
		}
		if evt.CommitTimestamp.Physical >= cutoff {
			continue // not old enough to prune
		}
		toDelete = append(toDelete, append([]byte(nil), e.Key...))
		if !haveNewWatermark || seq >= newWatermark {
			newWatermark = seq + 1
			haveNewWatermark = true
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}

	for _, key := range toDelete {
		if err := store.Delete(ctx, key); err != nil {
			return removed, err
		}
		removed++
	}
	if haveNewWatermark {
		if err := setWatermark(ctx, store, newWatermark); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// watermark returns the oldest seq still guaranteed present in the
// log (events at or above this seq have not been pruned; events below
// it may have been). A log that has never been pruned has watermark 0
// — every seq is still available.
// Watermark exposes the current retention watermark (the oldest seq
// still guaranteed present; 0 if nothing has ever been pruned) — used
// by Milestone 13's admin API to report CDC retention status.
func Watermark(ctx context.Context, store *storage.Storage) (uint64, error) {
	return watermark(ctx, store)
}

func watermark(ctx context.Context, store *storage.Storage) (uint64, error) {
	raw, found, err := store.Get(ctx, watermarkKey())
	if err != nil {
		return 0, err
	}
	if !found || len(raw) != 8 {
		return 0, nil
	}
	return binary.BigEndian.Uint64(raw), nil
}

func setWatermark(ctx context.Context, store *storage.Storage, seq uint64) error {
	current, err := watermark(ctx, store)
	if err != nil {
		return err
	}
	if seq <= current {
		return nil // watermark only ever moves forward
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint64(buf, seq)
	return store.Put(ctx, watermarkKey(), buf)
}

// isCheckpointTooOld reports whether afterSeq names a resume position
// whose events may already have been pruned: true whenever the
// watermark has advanced past afterSeq+1, i.e. events immediately
// after afterSeq are no longer guaranteed present.
//
// afterSeq == 0 (Scan/Follow's "start from the very beginning"
// sentinel — seq is never actually 0, since WAL LSNs start at 1) is
// always safe regardless of the watermark: a brand-new consumer that
// has never processed anything cannot have a "gap" relative to its
// own (nonexistent) history, even if everything before the watermark
// has already been pruned. Only a consumer resuming from a checkpoint
// it genuinely reached (afterSeq > 0) can be told it's too old.
func isCheckpointTooOld(ctx context.Context, store *storage.Storage, afterSeq uint64) (bool, error) {
	if afterSeq == 0 {
		return false, nil
	}
	wm, err := watermark(ctx, store)
	if err != nil {
		return false, err
	}
	if wm == 0 {
		return false, nil
	}
	return afterSeq+1 < wm, nil
}
