# ADR-0007: Persist Indexes as Keyspaces in the Same LSM Engine (Not a Separate Index Store)

Status: Accepted
Date: Stage A planning

## Context

Secondary/compound/unique indexes need persistent storage. One option is a
dedicated index data structure (e.g. a separate B-tree-per-index file
format); another is to represent index entries as ordinary sorted key-value
pairs within the same LSM engine already built for document data.

## Decision

Represent every index as a keyspace (`I/<indexID>/<encoded fields>/<_id>`)
within the same per-database LSM instance used for collection data, per
`STORAGE_ENGINE_DESIGN.md` §1.2 and `INDEXING_AND_AGGREGATION.md` §1–§3. No
separate index storage engine is built.

## Alternatives Considered

1. **Dedicated index file format (e.g. a standalone B-tree per index).**
   - Pros: could be tuned independently of document storage (e.g.
     different block size, different compaction policy).
   - Cons: a second storage engine implementation to design, test, and keep
     crash-consistent with document data — specifically, index updates
     would need their own WAL integration separate from document WAL
     records, reintroducing exactly the cross-structure consistency problem
     (`TRANSACTIONS_AND_CONCURRENCY.md` §3.6, "index maintenance within the
     same WAL transaction as the document write") that the unified keyspace
     model avoids by construction.
2. **In-memory-only indexes rebuilt on startup.**
   - Pros: no persistence format to design at all.
   - Cons: fails the explicit requirement for persistent indexes
     (`PRODUCT_SPEC.md` §4.5); would make startup time scale with
     collection size for every index, unacceptable for the
     recovery-time expectations implicit in the reliability guarantees
     (`PRODUCT_SPEC.md` §9).

## Consequences

- Index entries automatically benefit from the same bloom filters, block
  cache, and compaction/tombstone-GC machinery already built for document
  data (`STORAGE_ENGINE_DESIGN.md` §3 of `INDEXING_AND_AGGREGATION.md`) —
  no duplicated implementation of any of those mechanisms for indexes.
- Index consistency with data is a direct corollary of WAL-transaction
  atomicity (`INDEXING_AND_AGGREGATION.md` §6), not a separately-engineered
  guarantee.
- Index backfill (`CreateIndex`) and rebuild use the same scan/write
  primitives (`CollectionScanOp`-equivalent, `PUT`-equivalent) as any other
  engine code, rather than bespoke tooling.
- Trade-off: indexes cannot be tuned with storage parameters independent of
  document data (e.g. a different compaction cadence) in MVP — accepted as
  a reasonable simplification; revisit only if a specific index workload
  pattern is shown (via benchmarking, M18) to need different tuning than
  document data benefits from.

## Revisit Criteria

Revisit if index write amplification from shared compaction becomes a
measured bottleneck distinct from document-data compaction load — at that
point, a per-keyspace-prefix compaction policy within the same engine (not
a separate engine) would likely be the first thing tried before building a
wholly separate index storage engine.
