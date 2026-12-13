// Package cdc implements Veyra's change-data-capture log: a durable,
// ordered record of every committed mutation, used by change-stream
// consumers (dashboard, SDK, offline sync — see
// docs/CDC_AND_REPLICATION.md). Change events live in the same LSM
// engine as regular data (internal/engine/storage), in their own
// keyspace, written atomically with the mutation they describe via
// storage.WriteTxnFunc — see writer.go's doc comment for how that
// atomicity is achieved despite the change-log key itself depending on
// a seq number the WAL only assigns at append time.
package cdc

import "veyra/internal/engine/document"

// Op identifies what kind of mutation a change event describes.
type Op string

const (
	OpInsert Op = "insert"
	OpUpdate Op = "update"
	OpDelete Op = "delete"
)

// CommitTimestamp is docs/CDC_AND_REPLICATION.md §1's commitTimestamp
// field.
//
// Veyra does not implement a true Hybrid Logical Clock yet — that is
// explicitly future work (docs/TRANSACTIONS_AND_CONCURRENCY.md's own
// scope notes, and the roadmap's "Future Work" list), and Milestone
// 8's transaction manager already uses the WAL's own seq/LSN for OCC
// instead of an HLC value. Physical is therefore plain wall-clock time
// (milliseconds since epoch) captured when the event is produced, and
// Logical is always 0, not a real HLC logical counter. This is fine
// for everything this milestone actually needs — ordering within one
// node uses Seq, never CommitTimestamp — but CommitTimestamp must not
// be relied on for cross-node causal ordering (replication,
// Milestone 11; offline sync, Milestone 12) until a real HLC exists.
type CommitTimestamp struct {
	Physical int64
	Logical  uint32
}

// Event is one entry in the change log, per
// docs/CDC_AND_REPLICATION.md §1.
type Event struct {
	// Seq is the WAL seq (LSN) of the mutation this event describes —
	// the durable offset consumers checkpoint against (§2, §4).
	Seq uint64

	Collection string
	Op         Op
	DocumentID string

	// Before is nil for OpInsert; After is nil for OpDelete. Both are
	// non-nil for OpUpdate (this implementation always retains
	// pre-images; docs/CDC_AND_REPLICATION.md §1 documents per-collection
	// pre-image disabling as a future option, not implemented here).
	Before *document.Document
	After  *document.Document

	CommitTimestamp CommitTimestamp

	// TxnID groups events from the same multi-document transaction
	// (0 means "not part of one"). Milestone 9's raw-kv transactions
	// are the only transactional writes that exist today; single-op
	// CRUD (InsertOne, UpdateOne, ...) always uses TxnID 0.
	TxnID uint64
}
