package wal

import (
	"context"
	"errors"
	"fmt"
)

// ErrResyncRequired is returned by ReadRaw when afterLSN names a
// resume position older than the oldest record this WAL directory can
// still produce — docs/CDC_AND_REPLICATION.md §9.2's "resync required"
// case for a reconnecting replica. No WAL segment GC exists yet in
// this implementation (Milestone 3 never added it — see
// STORAGE_ENGINE_DESIGN.md §2.4's documented gap), so in practice
// every segment ever written is still present and this is never
// reachable through normal operation; it is nonetheless implemented
// and tested directly (by removing a segment file head-on in a test)
// so the mechanism is real and ready for whenever retention/GC does
// land, rather than a TODO.
var ErrResyncRequired = errors.New("wal: requested resume position is older than the oldest retained record; full resync required")

// ReadRaw returns every record (of any RecordType, including
// TXN_BEGIN/TXN_COMMIT/TXN_ABORT framing — unlike Replay, which
// interprets and collapses those) with LSN > afterLSN, in LSN order,
// from dir. This is the primitive internal/engine/replication's
// primary side builds its WAL streaming on: a replica must receive
// the exact same record sequence the primary itself wrote, framing
// included, so that applying it (via Applier/AppendRaw) reproduces
// the primary's WAL byte-for-byte, not just an equivalent-looking set
// of mutations — see docs/CDC_AND_REPLICATION.md §9.1 on why physical
// (not logical/CDC-event) replication is used for this.
func ReadRaw(ctx context.Context, dir string, afterLSN uint64) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids, err := listSegments(dir)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}

	earliest, err := firstRecordLSN(segmentPath(dir, ids[0]))
	if err != nil {
		return nil, err
	}
	if earliest != 0 && afterLSN != 0 && afterLSN+1 < earliest {
		return nil, ErrResyncRequired
	}

	var records []Record
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		recs, truncated, err := readSegmentRaw(segmentPath(dir, id), afterLSN)
		if err != nil {
			return nil, fmt.Errorf("wal: reading segment %d: %w", id, err)
		}
		records = append(records, recs...)
		if truncated {
			break
		}
	}
	return records, nil
}

// firstRecordLSN returns the LSN of the first record in the segment
// at path, or 0 if the segment is empty/header-only/immediately torn
// (treated as "no information," never as a resync trigger by itself).
func firstRecordLSN(path string) (uint64, error) {
	data, err := readSegmentData(path)
	if err != nil {
		return 0, err
	}
	if len(data) < 1 {
		return 0, nil
	}
	if data[0] != FormatVersion {
		return 0, fmt.Errorf("wal: unsupported WAL format version %d", data[0])
	}
	if len(data) <= 1 {
		return 0, nil
	}
	rec, _, err := decodeRecord(data[1:])
	if err != nil {
		return 0, nil
	}
	return rec.LSN, nil
}

// readSegmentRaw decodes every record in one segment (up to the first
// torn/corrupt one, exactly as scanSegment determines for crash
// recovery — reused, not reimplemented), returning those with
// LSN > afterLSN, unfiltered by type.
func readSegmentRaw(path string, afterLSN uint64) (records []Record, truncated bool, err error) {
	_, _, truncateAt, scanErr := scanSegment(path)
	if scanErr != nil {
		return nil, false, scanErr
	}

	data, err := readSegmentData(path)
	if err != nil {
		return nil, false, err
	}
	if len(data) < 1 {
		return nil, truncateAt == 0, nil
	}

	limit := len(data)
	if truncateAt >= 0 {
		limit = truncateAt
	}

	pos := 1
	for pos < limit {
		rec, n, err := decodeRecord(data[pos:limit])
		if err != nil {
			return records, true, nil
		}
		pos += n
		if rec.LSN > afterLSN {
			records = append(records, rec)
		}
	}
	return records, truncateAt >= 0, nil
}
