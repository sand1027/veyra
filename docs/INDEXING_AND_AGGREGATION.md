# Veyra — Indexing and Aggregation Design

Status: Draft v1

## 1. Index Model

All indexes are implemented using the same storage primitives as collection
data (`STORAGE_ENGINE_DESIGN.md` §1.2): an index is a sorted keyspace
`I/<indexID>/<encoded field values>/<_id>`. There is no separate index storage
engine — this keeps index writes crash-consistent with document writes
because both go through the same WAL record set within one transaction
(§5 below).

### 1.1 Primary index

Every collection has an implicit primary index on `_id`, which **is** the
collection's data keyspace (`C/<collectionID>/<_id>`) — not a separate
structure. Lookups by `_id` are direct keyspace gets, not index-then-fetch.

### 1.2 Secondary indexes

A secondary index on field `f` stores entries `I/<indexID>/<encode(doc[f])>/
<_id> -> ∅` (or a small pointer value). A query matching `f` resolves matching
entries then fetches full documents from the primary keyspace by `_id`.

### 1.3 Unique indexes

A unique index additionally enforces, at write time (within the same
transaction that writes the document), that no other live (non-tombstoned)
entry exists for the same encoded field value with a different `_id`. The
check-then-write must happen under the same OCC/locking discipline as the
rest of the transaction (`TRANSACTIONS_AND_CONCURRENCY.md` §"Unique Index
Enforcement") to avoid a race between two concurrent inserts both passing the
uniqueness check.

### 1.4 Compound indexes

A compound index on `(f1, f2, ..., fn)` stores entries keyed by the
concatenation `encode(doc[f1])/encode(doc[f2])/.../encode(doc[fn])/<_id>`.
Field value encoding (§1.5) preserves correct sort order across types so
range scans on a prefix of fields behave as expected.

### 1.5 Field value encoding

Index keys use an order-preserving binary encoding per BSON-like type:
- Numbers: a type tag plus a big-endian, sign-and-exponent-adjusted encoding
  so numeric order matches byte order (same technique used by most LSM-based
  databases for order-preserving numeric keys).
- Strings: UTF-8 bytes with a length-prefix/terminator scheme that preserves
  lexicographic order.
- Booleans, null: single-byte tags, defined ordering `null < false < true`.
- Missing field: a dedicated low sentinel tag, so documents missing an
  indexed field still get a deterministic, sorted index entry (consistent
  with `$lt`/`$exists`-style semantics later).

## 2. Index Creation and Deletion

- `CreateIndex` is itself a transaction: it scans the collection at a
  snapshot timestamp, writes all resulting index entries via normal WAL-logged
  `INDEX_UPDATE` records, then flips the index's catalog entry (in the `M/`
  metadata keyspace) from `Building` to `Ready`. Writes that occur concurrently
  with the backfill are captured because every write path checks the
  catalog for indexes in `Building` state too and maintains them
  incrementally in addition to the backfill scan (standard online-index-build
  technique: backfill + concurrent maintenance, with the backfill cursor
  position used to decide whether a given document still needs to be covered
  by the scan or was already covered by concurrent maintenance).
- `DropIndex` flips the catalog entry to `Dropping`, stops maintenance writes
  for it, and schedules background deletion of its keyspace range; the range
  delete is itself tombstone-based and cleaned up by normal compaction
  (§`STORAGE_ENGINE_DESIGN.md` §8.2).
- Index catalog entries are versioned metadata documents in the `M/` keyspace,
  replicated and recovered exactly like any other write (no special-cased
  index bootstrap format).

## 3. Index Persistence

Index entries live in the same SSTables/manifest/compaction lifecycle as
collection data (§1). There is no separate flush or compaction schedule for
indexes — a side effect of the unified keyspace design that also means index
entries benefit from the same bloom filters and block cache as document data.

## 4. Index Maintenance

On every `Insert`/`Update`/`Delete`, within the same transaction as the
document write:
1. Compute the set of indexes defined on the collection whose indexed fields
   are present in the document's old and/or new state.
2. For an insert: write new index entries for the new field values.
3. For an update: if an indexed field's value changed, delete the old index
   entry (tombstone) and write the new one; unchanged indexed fields are left
   alone.
4. For a delete: tombstone all index entries for the document's current field
   values.

All of this is logged in the same WAL transaction as the document mutation
(`INDEX_UPDATE` records alongside the `PUT`/`DELETE` record, under one
`TXN_BEGIN`/`TXN_COMMIT` pair even for a "single" logical write), so recovery
either applies the whole set or none of it — indexes cannot be left
inconsistent with data by a crash.

## 5. Index Rebuilding

`veyra-cli index rebuild <collection> <index>` re-runs the `CreateIndex`
backfill (§2) against the current data without dropping the index's
visibility to queries until the rebuild completes (build into a shadow
index ID, then atomically swap the catalog pointer) — used after suspected
corruption or a format upgrade that changes field encoding (§1.5 versioning,
tracked the same way as SSTable format versioning in
`STORAGE_ENGINE_DESIGN.md` §10).

## 6. Index Consistency

**Guarantee**: an index is consistent with its collection's data at every
point a transaction has committed, because index maintenance is part of the
same WAL transaction (§4). There is no "eventually consistent" or
asynchronous index maintenance in MVP. The only transient inconsistency
window is during `CreateIndex` backfill (§2), explicitly modeled via the
`Building` state, during which the index is not yet used by the query planner
(`QUERY_ENGINE_DESIGN.md` §6.1 only considers indexes in `Ready` state).

## 7. Index Statistics

Maintained incrementally per index (not recomputed by full scan on every
query):
- Approximate entry count (incremented/decremented on maintenance writes,
  periodically reconciled by compaction's merge pass, which naturally visits
  every entry).
- Approximate distinct-value count per leading field (a simple bounded
  sketch, e.g. a fixed-size HyperLogLog-style counter) used for selectivity
  estimates in planner tie-breaking (`QUERY_ENGINE_DESIGN.md` §6.1).
- Last-used timestamp and use count, for the dashboard's "index usage" view
  (`FRONTEND_DESIGN.md`).

Exact cardinality estimation (e.g. histogram-based) is out of scope for MVP;
the above bounded approximations are explicitly documented as such wherever
surfaced (dashboard, `EXPLAIN` output).

## 8. Fallback to Collection Scan

If no index covers any predicate in the query (per
`QUERY_ENGINE_DESIGN.md` §6.1), the planner selects `CollectionScanOp`
unconditionally — there is no attempt to avoid a full scan via cost-based
reasoning across non-indexed alternatives in MVP, since there are none to
choose between. This fallback is always correct (a full scan examines every
document) but is reported clearly in `EXPLAIN` and counted in execution
statistics so a missing index shows up as a clear signal, not a silent
slowdown.

## 9. Aggregation Pipeline Execution

### 9.1 Model

An aggregation pipeline is an ordered list of stages, each consuming an
input document stream and producing an output document stream — the same
pull-based iterator model as query operators (`QUERY_ENGINE_DESIGN.md` §7),
so a pipeline is literally a chain of operators with the first stage's input
being a `CollectionScanOp`/`IndexScanOp` chosen by the same planner logic
when the pipeline's leading `$match` stage has an index-eligible predicate
(`$match` pushdown, §9.3).

### 9.2 Supported stages (MVP)

| Stage | Semantics |
|---|---|
| `$match` | Filters documents using the same filter grammar as `Find` (`QUERY_ENGINE_DESIGN.md` §2). |
| `$project` | Reshapes documents: include/exclude/compute fields (MVP: include/exclude and simple field renames; computed expressions beyond field references are a documented future extension). |
| `$group` | Groups by a key expression, applying accumulators (`$sum`, `$avg`, `$min`, `$max`, plus `$count` as pipeline-level sugar for `$group` + count accumulator) per group. |
| `$sort` | Orders the stream; same `SortOp` as the query engine, same memory-budget spilling behavior (§9.5). |
| `$limit` / `$skip` | Same semantics as the query engine's operators. |
| `$unwind` | Expands an array field into one output document per element, copying other fields. |

Each stage is implemented as a Go type satisfying a small `Stage` interface
(`Open(ctx, input Iterator) (Iterator, error)`), so adding a new stage (e.g. a
future `$lookup`) means adding one new type, not modifying a monolithic
executor — the extensibility requirement from `PRODUCT_SPEC.md` §5.4.

### 9.3 `$match` pushdown

If `$match` is the pipeline's first stage, its predicate is planned exactly
like a `Find` filter (index selection, `QUERY_ENGINE_DESIGN.md` §6.1) rather
than running as a post-scan filter — this is the primary performance lever
for aggregation and is always attempted before falling back to a collection
scan + in-pipeline filter.

### 9.4 Grouping and sorting strategy

- `$group` builds an in-memory hash map keyed by the group-key expression's
  encoded value, updating accumulator state per incoming document
  (single-pass, streaming accumulation — no need to buffer all input
  documents, only one accumulator state per distinct key).
- If the number of distinct groups grows beyond the memory budget (§9.5), the
  hash map spills: partially-aggregated group state is flushed to a temporary
  sorted run and merged in a second pass (external aggregation), the same
  spill mechanism `SortOp` uses, reusing `engine/sstable`'s writer/reader as
  the temporary run format.
- `$sort` uses the query engine's `SortOp` directly.

### 9.5 Aggregation Memory Limits

Every pipeline execution shares one per-query memory accountant with the
query engine (`QUERY_ENGINE_DESIGN.md` §13). `$group`'s hash map and `$sort`'s
buffer both report their estimated size to the same accountant; exceeding the
budget triggers spilling (§9.4), not query failure. The accountant's current
usage and any spill events are included in the pipeline's execution
statistics, surfaced identically to query statistics
(`QUERY_ENGINE_DESIGN.md` §10) so the dashboard's aggregation pipeline editor
can show when a pipeline spilled to disk.

## 10. Index Selection for Aggregation (cross-reference)

Index selection for an aggregation's leading `$match` reuses
`QUERY_ENGINE_DESIGN.md` §6.1 verbatim — there is exactly one index-selection
implementation shared by `Find` and aggregation, to avoid the two ever
disagreeing about what "uses an index" means (a direct requirement from the
need for one `EXPLAIN` model across both).
