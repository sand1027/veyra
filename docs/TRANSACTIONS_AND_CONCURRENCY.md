# Veyra — Transactions and Concurrency

Status: Draft v1

This document specifies what Veyra guarantees **today** (MVP scope) and what
is explicitly deferred. Where a guarantee is aspirational rather than
implemented, it is labeled **(future)**.

## 1. Atomic Writes

Every write operation — including a single `InsertOne` — is modeled internally
as a transaction: `TXN_BEGIN`, one or more `PUT`/`DELETE`/`INDEX_UPDATE`
WAL records, `TXN_COMMIT`. A single-document write is therefore atomic with
respect to its own index maintenance (`INDEXING_AND_AGGREGATION.md` §4) by
construction, not as a special case.

## 2. Batch Operations

`InsertMany`, `UpdateMany`, `DeleteMany`, and `BulkWrite` execute as a
**sequence of independent per-document transactions** by default (each
document's write commits on its own), not as one all-or-nothing transaction —
matching common document-database semantics where a batch call is a
convenience over many atomic operations, and avoiding unbounded transaction
size. `BulkWrite` reports per-operation success/failure so partial failure in
a batch is visible to the caller. An **ordered** bulk write (default) stops at
the first failure; an **unordered** bulk write (opt-in) continues and reports
all results. A caller that needs true all-or-nothing semantics across
multiple documents uses an explicit multi-document transaction (§4).

## 3. Multi-Document Transactions

### 3.1 API shape

A transaction is started explicitly (`client.WithTransaction(ctx, fn)` in the
Go SDK, `API_AND_SDK_SPEC.md`), grouping an arbitrary sequence of reads and
writes across one or more collections within one database, committed or
rolled back as a unit.

### 3.2 Scope and bounds (MVP)

- **Single node only.** A transaction's reads and writes all go to the
  primary node of one database; there is no cross-shard/cross-node
  distributed transaction in MVP (no two-phase commit across nodes).
- **Bounded size and duration**: a server-configured maximum number of
  mutated keys (default 1,000) and maximum wall-clock duration (default 10s)
  per transaction, enforced by aborting the transaction with a clear error if
  exceeded — this bounds the memory and conflict-window cost of OCC
  validation (§3.4) and keeps the WAL transaction record size bounded.

### 3.3 Isolation: Snapshot Isolation (SI)

- A transaction reads from a single MVCC snapshot timestamp (an HLC value)
  fixed at transaction start; all reads within it see a consistent view
  unaffected by concurrently committing transactions.
- This is **snapshot isolation, not serializability**: write skew anomalies
  (two transactions each read disjoint data and write based on it, producing
  a combined result neither could have produced serially) are possible and
  are **not** prevented in MVP. This is stated explicitly rather than
  claiming serializability.
- Within a transaction, a write makes its own prior writes visible to
  subsequent reads in the same transaction (read-your-own-writes).

### 3.4 Concurrency control: Optimistic (OCC)

- No locks are held during a transaction's execution. At commit time, the
  transaction manager validates that every key the transaction **wrote**
  has not been committed with a newer version by another transaction since
  this transaction's snapshot timestamp (a write-write conflict check; MVP
  does not implement full serializable validation of the read set, only the
  write set, consistent with Snapshot Isolation per §3.3).
- Unique-index enforcement (`INDEXING_AND_AGGREGATION.md` §1.3) is validated
  as part of the same commit-time check: inserting/updating into a unique
  index re-checks for a conflicting live entry at commit, not only at the
  time the operation was issued within the transaction.
- On conflict, the transaction aborts with a retryable error; the Go SDK's
  `WithTransaction` helper retries the user function a bounded number of
  times (default 3) with backoff, matching common client-side transaction
  retry patterns.

### 3.5 Deadlock prevention

Because Veyra uses OCC with no held locks during execution, there are no
lock-ordering deadlocks to detect or prevent for document-level operations.
The only in-process mutual exclusion is the short-lived latch each write
takes on the memtable skip list (`STORAGE_ENGINE_DESIGN.md` §3), held for a
single insert operation, never across a network round-trip, which cannot
deadlock by construction (single resource, bounded hold time, no nested
acquisition across memtable latches).

### 3.6 Commit protocol

1. Validate write-set (§3.4).
2. Allocate the transaction's commit HLC timestamp (guaranteed greater than
   the snapshot timestamp and than any timestamp this node has previously
   issued).
3. Append `TXN_COMMIT` plus all buffered `PUT`/`DELETE`/`INDEX_UPDATE`
   records as one WAL append, fsync.
4. Apply to memtable and index structures.
5. Emit one CDC event per logical mutation in the transaction, all carrying
   the same commit timestamp so consumers can group them as one transaction
   if desired (`CDC_AND_REPLICATION.md` §"Change Event Format").
6. Acknowledge success to the client.

If step 3's fsync or step 1's validation fails, nothing in the transaction is
applied — the WAL append is the single durability/visibility point, so a
crash between step 1 and step 3 leaves no trace of the transaction at all.

### 3.7 Rollback

An explicit `Abort`/context cancellation before commit simply discards the
transaction's buffered writes client-side and server-side — nothing was ever
written to the WAL, so there is no on-disk undo required. A commit-time
validation failure (§3.4) is reported as an abort for the same reason: no WAL
record was written.

### 3.8 WAL integration

Transactions are first-class in the WAL format
(`STORAGE_ENGINE_DESIGN.md` §2.2: `TXN_BEGIN`/`TXN_COMMIT`/`TXN_ABORT` record
types). An explicit `TXN_ABORT` record is written only if the transaction had
already caused any record to be durably appended before deciding to abort —
in the OCC design (§3.4, §3.7) this should not normally happen (validation
happens before any append), but the record type exists to make recovery
robust against future transaction modes that may buffer intermediate state to
the WAL (e.g. very large transactions that spill before commit — not
implemented in MVP, reserved).

### 3.9 Recovery of incomplete transactions

On WAL replay (`STORAGE_ENGINE_DESIGN.md` §11), a transaction's records are
only applied if a checksum-valid `TXN_COMMIT` record for that transaction ID
is found; any transaction whose commit record is missing (crash before
commit) or whose commit record is itself checksum-invalid (torn write) is
discarded in full, including any of its records that did get written and
checksummed before the crash. This makes recovery of incomplete transactions
a strict all-or-nothing operation, mirroring the commit protocol's
all-or-nothing property.

## 4. Future Work (explicitly not implemented in MVP)

- **Serializable isolation** (full read-set validation) — would require
  tracking each transaction's read set and validating it at commit, a planned
  but not yet implemented extension to §3.4.
- **Cross-node distributed transactions** (e.g. via two-phase commit) once
  sharding/multi-primary exists.
- **Synchronous (wait-for-replica) commit** for stronger durability under
  primary failure — see `CDC_AND_REPLICATION.md` §"Future Work".
- **Pessimistic locking mode** as an opt-in alternative to OCC for
  high-contention workloads, if benchmarks show retry storms under OCC are a
  practical problem.

These are listed so the gap between "implemented" and "aspirational" is
explicit, per the engineering standards' prohibition on overstating
production-readiness.
