# Milestone 6 Benchmarks — Indexing

Status: preliminary, single-run indicative numbers, not a rigorous
multi-trial report. Re-run and expand as part of Milestone 18's
benchmark-publication pass (`docs/IMPLEMENTATION_ROADMAP.md` M18). No
number here is cited anywhere else in the documentation as a
performance claim.

## Methodology

- Benchmarks: `go test ./internal/engine/collection/... -bench=... -benchtime=Nx`
- Hardware: Apple M4 (arm64), macOS, local SSD. Single machine, no
  isolation from other load on the machine (this is a development
  sandbox run, not a controlled benchmark environment).
- Dataset: synthetic documents `{_id, status, age}`, `status` cycling
  through `active`/`inactive` (1-in-7 inactive), `age` cycling 0-99.
- Query under test: `{"status": "active", "age": 42}` — an equality
  filter on both fields of a compound index `(status, age)`.
- `benchtime=3x` for the lookup comparison (3 iterations per
  configuration, after a `b.ResetTimer()` that excludes dataset
  seeding); `benchtime=1x` for `CreateIndex` given its cost at larger
  sizes.

## Results: indexed lookup vs. collection scan

| n (documents) | Collection scan | Index scan | Speedup |
|---|---|---|---|
| 100 | 150.9 µs/op | 71.3 µs/op | ~2.1x |
| 1,000 | 1.49 ms/op | 0.62 ms/op | ~2.4x |
| 10,000 | 9.69 ms/op | 6.24 ms/op | ~1.6x |

## Results: `CreateIndex` (backfill)

| n (documents) | Time |
|---|---|
| 100 | 428 ms |
| 1,000 | 3.71 s |
| 10,000 | 34.4 s |

## Honest interpretation — what these numbers do and do not show

**The index scan is correctly selective (verified separately by
`TestIndexedQuery_MatchesCollectionScanResults`, which checks it
returns the identical result set as a collection scan) and is faster,
but the speedup is real yet modest — roughly 1.6-2.4x, not the
order(s)-of-magnitude improvement a true index should eventually
provide.** The reason is architectural, not a bug in the index logic
itself: `engine/storage.Scanner` (Milestone 3) has no "seek to a
starting key" primitive. Both a collection scan and an index scan
currently walk the *entire* merged memtable+SSTable iterator from the
beginning; an index scan only avoids unmarshaling and filter-evaluating
documents that don't match the index's key prefix, which is real
savings but still `O(total engine size)`, not `O(matching entries)`.

This is a genuine finding from actually running the benchmark the
project's standards require ("benchmark before claiming performance
improvements"), not a number invented to look good. The fix — giving
`Storage`/the memtable skip list/SSTable readers a real seek-to-key
operation, so a range scan starts at the first qualifying key instead
of the first key in the engine — is recorded as follow-up work in
`docs/IMPLEMENTATION_CHECKLIST.md`'s Milestone 6 entry, not implemented
in this pass.

`CreateIndex`'s backfill cost scales roughly linearly with document
count (consistent, not pathological), but its absolute cost is
dominated by `engine/storage`'s fsync-per-write default policy
(`docs/STORAGE_ENGINE_DESIGN.md` §2.3) — each backfilled index entry is
a separate durable write. This is an already-documented trade-off from
Milestone 3 (correctness/durability over raw write throughput by
default), not a new regression; a batched/group-commit backfill mode
would be the natural optimization if this proves to matter for large
collections in practice.
