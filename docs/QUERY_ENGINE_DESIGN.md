# Veyra — Query Engine Design

Status: Draft v1

## 1. Query API

Queries are expressed as structured documents (filter trees), not a textual
query language — matching the Go SDK usage style shown in
`API_AND_SDK_SPEC.md` (`veyra.Filter{"age": veyra.Gt(20)}`). The wire protocol
carries the filter, projection, sort, limit/skip, and pagination cursor as a
single `Query` protobuf message (defined in `internal/protocol`). The Query
Explorer in the dashboard provides a JSON-based textual surface over the same
structure (Monaco editor), not a separate language, so there is exactly one
query semantics to implement and test.

## 2. Query Syntax (filter document grammar)

A filter is a document whose keys are either field paths or logical operators:

```
{
  "$and": [
    { "status": { "$eq": "active" } },
    { "age": { "$gte": 18, "$lt": 65 } },
    { "$or": [ { "tags": { "$in": ["vip"] } }, { "tier": "gold" } ] },
    { "profile.country": { "$ne": "XX" } }
  ]
}
```

- Field path keys use dot notation for nested objects (`profile.country`).
- Array fields support `$in`/`$nin` against the array's elements and
  element-match semantics (`tags: "vip"` matches if `"vip"` is an element).
- A bare value (`{"status": "active"}`) is sugar for `{"status": {"$eq":
  "active"}}`.
- Supported operators: `$eq`, `$ne`, `$gt`, `$gte`, `$lt`, `$lte`, `$in`,
  `$nin`, `$and`, `$or`, `$not`.

## 3. Query Validation

Before planning, every query is validated:
- Operators are applied to type-compatible literal values (e.g. `$gt` against
  a string vs number is allowed per-document at execution time per Veyra's
  dynamic schema, but malformed operator documents — wrong shape, unknown
  operator key, empty `$and`/`$or` array — are rejected at validation time
  with a structured error, not at execution time).
- Field paths are syntactically valid (no empty segments).
- Projection and sort specifications reference valid field paths and don't
  conflict (e.g. inclusion and exclusion projection mixed, except for `_id`).
- Limit/skip are non-negative; limit has a server-enforced maximum unless an
  explicit streaming cursor mode is requested.

## 4. Query Parser

The wire protocol already delivers a structured filter (§2), so "parsing" is:
1. Decode the protobuf `Query` message.
2. Walk the filter document into the internal **Expression AST** (`query.Expr`
   types: `AndExpr`, `OrExpr`, `NotExpr`, `ComparisonExpr{Field, Op, Value}`).
3. Validate (§3) during this walk, failing fast with field-path context in the
   error.

The dashboard's Monaco-based JSON input goes through the same decode path
after JSON→protobuf conversion at the API boundary — there is no separate
textual grammar/parser to maintain.

## 5. Logical Query Representation

A logical plan is a small relational-algebra-style tree:

```
Limit(n)
  Skip(m)
    Sort(keys)
      Project(fields)
        Filter(expr)
          Scan(collection)
```

Built directly from the validated AST plus the request's projection/sort/
limit/skip, before any access-path decision is made. This separation (logical
plan independent of physical access path) is what allows the planner (§6) to
swap `Scan` for `IndexScan` without changing the rest of the tree.

## 6. Query Planner

### 6.1 Index selection

For each collection referenced by the query:
1. Collect the set of top-level `AND`-ed equality/range predicates from the
   filter (predicates nested under `$or` are not eligible for single-index
   selection in MVP — each `$or` branch is planned independently and results
   unioned, see §6.3).
2. Look up available indexes for the collection (`engine/indexing`'s catalog)
   and compute, for each index, how many leading index fields are "satisfied"
   by an equality predicate, plus whether the next field has a usable range
   predicate (standard compound-index prefix-matching rule, detailed in
   `INDEXING_AND_AGGREGATION.md` §"Index Selection").
3. Choose the index covering the longest usable prefix; ties broken by
   estimated selectivity from index statistics (`INDEXING_AND_AGGREGATION.md`
   §"Index Statistics"). If no index satisfies even one predicate, plan a
   `CollectionScan`.
4. Any predicate not satisfied by the chosen index is kept as a residual
   `Filter` applied after the scan (an index narrows candidates; it does not
   have to fully decide the result).

### 6.2 Sort pushdown

If the chosen index's key order already satisfies the requested sort (same
fields, compatible direction), the `Sort` node is elided — the index scan
naturally produces sorted output. Otherwise an explicit in-memory sort
operator runs after filtering, bounded by the aggregation memory limit
(§"Memory Management" below and `INDEXING_AND_AGGREGATION.md`).

### 6.3 `$or` handling

Each branch of a top-level `$or` is planned independently (its own index
choice or collection scan); results are merged with duplicate-`_id`
suppression. This is simpler and more predictable than attempting a unified
multi-index merge-intersection planner in MVP, at the cost of potentially
re-scanning overlapping ranges — an explicit, documented trade-off, revisited
if `EXPLAIN` data from real workloads shows it matters.

### 6.4 Physical plan

The logical plan becomes a tree of physical operators (§7), each an iterator
with `Open(ctx)`, `Next() (Document, error)`, `Close()`. Operators are
composed exactly as the logical tree indicates, with `Scan` replaced by
`CollectionScanOp` or `IndexScanOp` per §6.1.

## 7. Physical Execution Operators

| Operator | Semantics |
|---|---|
| `CollectionScanOp` | Iterates the collection's primary keyspace in `_id` order at the query's MVCC snapshot, applying tombstone/visibility rules. |
| `IndexScanOp` | Iterates an index keyspace range derived from the matched predicate prefix, resolving each entry to its document via the primary keyspace. |
| `FilterOp` | Evaluates residual predicate(s) per document, passing through matches. |
| `ProjectOp` | Produces a new document containing only requested fields (inclusion) or all but excluded fields (exclusion). |
| `SortOp` | Buffers and sorts input (bounded, see Memory Management) when sort pushdown (§6.2) isn't possible. |
| `SkipOp` / `LimitOp` | Standard counting pass-through/truncation. |
| `MergeOp` | Used for `$or` branch result merging (§6.3), dedupes by `_id`. |

All operators execute against a fixed MVCC snapshot timestamp established at
query start, so a long-running scan sees a consistent view even while
concurrent writes continue (snapshot isolation at the read path, consistent
with `TRANSACTIONS_AND_CONCURRENCY.md`).

## 8. Index Selection (cross-reference)

Full index-selection and statistics design lives in
`INDEXING_AND_AGGREGATION.md`; this document only specifies the planner's
decision procedure (§6.1) that consumes those statistics.

## 9. Query Optimization

MVP optimization scope is intentionally narrow and rule-based (no
cost-based optimizer with cardinality estimation beyond the simple statistics
in §6.1):

- Predicate pushdown into the chosen scan (index range bounds, §6.1).
- Sort pushdown (§6.2).
- Projection pushdown is **not** performed below the storage layer in MVP
  (documents are fully deserialized, then projected) — a documented future
  optimization once the serialization format (`STORAGE_ENGINE_DESIGN.md`,
  document model) supports partial decode.
- Limit pushdown into scans (stop iterating once `limit + skip` matching rows
  are produced, when no sort reordering is needed after the scan).

## 10. Execution Statistics

Every executed query returns (and logs, structured) an execution statistics
record:
- Access path used (collection scan vs index name).
- Documents examined vs documents returned.
- Index entries examined (for index scans).
- Wall-clock execution time, broken down by operator (via OpenTelemetry spans
  per operator `Open`/`Next` cycle).
- Whether an in-memory sort was required.

These statistics back both `EXPLAIN` (§11) and the dashboard's slow-query and
performance views (`FRONTEND_DESIGN.md`, `CLOUD_PLATFORM_DESIGN.md`).

## 11. EXPLAIN Support

`EXPLAIN` executes the full planning phase (§6) without running the physical
plan, returning the logical plan, the chosen physical plan tree, and
estimated selectivity per step from index statistics. An `EXPLAIN(analyze:
true)` mode additionally executes the plan and attaches the real execution
statistics from §10 (documents examined, time per operator), analogous to
`EXPLAIN ANALYZE` in SQL systems. Output is a structured document (not just
text), so the dashboard's EXPLAIN viewer can render it as a tree.

## 12. Query Cancellation

Every query executes with a `context.Context` derived from the request's
deadline/cancellation, threaded through every operator's `Next(ctx)` call.
Cancellation is checked at each operator boundary (not just at scan start), so
a client-cancelled or timed-out query releases its MVCC snapshot pin and
storage iterators promptly rather than running to completion. Long-running
aggregation stages (`$group`, `$sort`) check the context between batches, not
just between documents, to bound cancellation latency without adding overhead
to the hot per-document loop.

## 13. Memory Management

- Each query execution is assigned a memory budget (server-configured
  default, overridable per-request up to a server-enforced cap) tracked by a
  per-query accountant shared with `engine/aggregation` (see
  `INDEXING_AND_AGGREGATION.md` §"Aggregation Memory Limits" — the same
  accountant is used by `SortOp` and aggregation's `$group`/`$sort` stages).
- Operators that buffer (`SortOp`, `MergeOp` for large `$or` fan-out) report
  their estimated buffered byte size to the accountant on each growth; if the
  budget is exceeded, the operator spills to a temporary on-disk run (merge
  sort via `engine/sstable`'s writer/reader primitives reused for this
  purpose) rather than failing the query outright, with spilling noted in the
  execution statistics (§10) so it's visible as a performance signal.
- Cursor results are streamed to the client in bounded-size batches rather
  than materializing the full result set server-side, regardless of `limit`.
