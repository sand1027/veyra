package cdc

import (
	"fmt"
	"time"

	"veyra/internal/engine/wal"
)

// Now returns the CommitTimestamp a newly produced event should carry
// — see CommitTimestamp's doc comment on why this is plain wall-clock
// time, not a real HLC value.
func Now() CommitTimestamp {
	return CommitTimestamp{Physical: time.Now().UnixMilli()}
}

// PreparedEvent is evt, pre-encoded and ready to be placed at
// whichever seq Op is later given. Preparing up front means building
// the wal.TxnOp inside a storage.WriteTxnFunc callback (which cannot
// itself return an error — see that method's signature) can never
// fail: any failure that could occur (encoding Before/After) already
// happened in Prepare, before the WAL append even starts.
type PreparedEvent struct {
	payload []byte
}

// Prepare encodes evt. evt.Seq is ignored (and may be left zero) —
// Op(seq) is what actually assigns the event its seq, since that's
// not knowable until the caller is inside its WriteTxnFunc callback.
func Prepare(evt Event) (PreparedEvent, error) {
	payload, err := encode(evt)
	if err != nil {
		return PreparedEvent{}, fmt.Errorf("cdc: building change event: %w", err)
	}
	return PreparedEvent{payload: payload}, nil
}

// Op builds the wal.TxnOp that writes p into the change log at seq,
// for a caller (engine/collection) to include alongside its own
// data-key op(s) in the SAME storage.WriteTxnFunc call. seq must be
// the beginSeq that call's opsFn callback was itself given — using
// any other value would write the event under a key that doesn't
// match the seq the caller reports for this event elsewhere (e.g. when
// Publish-ing it live, or when a later Scan decodes it back), breaking
// docs/CDC_AND_REPLICATION.md §2's ordering guarantee.
//
// This two-step shape (Prepare, then Op once a seq exists) is what
// lets engine/collection's CRUD paths commit the data mutation and its
// change event in one atomic WAL transaction despite the change-log
// key depending on a seq the WAL only assigns at append time — see
// storage.WriteTxnFunc's own doc comment for why that's otherwise a
// chicken-and-egg problem.
func (p PreparedEvent) Op(seq uint64) wal.TxnOp {
	return wal.TxnOp{Type: wal.RecordPut, Key: changeLogKey(seq), Value: p.payload}
}
