package wal

import (
	"context"
	"fmt"
)

// ReplayInfo summarizes a replay pass.
type ReplayInfo struct {
	// LastLSN is the highest LSN successfully replayed (0 if none).
	LastLSN uint64
	// RecordCount is how many records were replayed.
	RecordCount int
	// Truncated reports whether replay stopped before the physical end
	// of the WAL directory's data because a torn/corrupt record was
	// encountered — informational for callers that want to log/alert on
	// it; it is not itself an error, since this is the expected
	// behavior after an unclean shutdown (docs/STORAGE_ENGINE_DESIGN.md §8).
	Truncated bool
}

// Replay reads every segment in dir in order and calls fn once per
// valid record, stopping (without error) at the first torn or
// corrupted record per the recovery semantics in
// docs/STORAGE_ENGINE_DESIGN.md §8. fn's error, if any, aborts replay
// and is returned to the caller — a bug in the caller's apply logic
// should not be silently swallowed the way a storage-level torn tail
// is.
func Replay(ctx context.Context, dir string, fn func(Record) error) (ReplayInfo, error) {
	ids, err := listSegments(dir)
	if err != nil {
		return ReplayInfo{}, err
	}

	var info ReplayInfo
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		truncated, err := replaySegment(segmentPath(dir, id), &info, fn)
		if err != nil {
			return info, fmt.Errorf("wal: replaying segment %d: %w", id, err)
		}
		if truncated {
			info.Truncated = true
			// A torn/corrupt record can only legitimately occur in the
			// most recently written segment (earlier segments were
			// sealed only once fully durable); stop replay entirely
			// rather than continuing into a later segment whose own
			// validity we can no longer reason about relative to a
			// truncated predecessor.
			break
		}
	}
	return info, nil
}

// ReplayAll is a convenience wrapper over Replay that collects every
// valid record into a slice. Intended for tests and small WALs; the
// callback form (Replay) is what production code (engine/storage's
// future recovery path) should use to avoid materializing an entire
// WAL in memory.
func ReplayAll(ctx context.Context, dir string) ([]Record, ReplayInfo, error) {
	var records []Record
	info, err := Replay(ctx, dir, func(r Record) error {
		records = append(records, r)
		return nil
	})
	return records, info, err
}

func replaySegment(path string, info *ReplayInfo, fn func(Record) error) (truncated bool, err error) {
	scanInfo, _, truncateAt, scanErr := scanSegment(path)
	_ = scanInfo
	if scanErr != nil {
		return false, scanErr
	}

	data, err := readSegmentData(path)
	if err != nil {
		return false, err
	}
	if len(data) < 1 {
		return truncateAt == 0, nil
	}

	limit := len(data)
	if truncateAt >= 0 {
		limit = truncateAt
	}

	pos := 1 // skip 1-byte segment header
	for pos < limit {
		rec, n, err := decodeRecord(data[pos:limit])
		if err != nil {
			// Should not happen: scanSegment already determined where
			// the valid prefix ends. Treat defensively as "stop here".
			return true, nil
		}
		if err := fn(rec); err != nil {
			return false, err
		}
		info.LastLSN = rec.LSN
		info.RecordCount++
		pos += n
	}
	return truncateAt >= 0, nil
}
