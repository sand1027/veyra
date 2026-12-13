# ADR-0001: Use an LSM-Tree Storage Engine (Not a B-Tree)

Status: Accepted
Date: Stage A planning

## Context

Veyra needs an from-scratch storage engine supporting durable writes, point
reads, range scans, and secondary indexes, implemented in Go. Two
well-established families of design exist: B-tree-based (in-place page
mutation, e.g. classic relational engines) and LSM-tree-based (append-only
WAL + memtable + immutable sorted files, e.g. RocksDB/LevelDB-style).

## Decision

Use a Log-Structured Merge Tree: WAL, memtable (skip list), immutable
SSTables, manifest, leveled compaction, bloom filters, block cache. See
`STORAGE_ENGINE_DESIGN.md` for the full design.

## Alternatives Considered

1. **B-tree with in-place page mutation.**
   - Pros: fewer files to check per read (single tree traversal); mature,
     well-understood model; typically lower read amplification.
   - Cons: requires a page-level WAL/double-write scheme to make in-place
     mutation crash-safe, which is materially more code and more subtle
     failure modes to get right from scratch; write path involves random
     I/O (page writes) rather than sequential append; free-space/page-split
     management adds complexity with no corresponding simplicity benefit
     for a project where correctness-under-crash is a primary evaluation
     criterion.
2. **Hybrid (e.g. B-tree for primary key, LSM for secondary indexes).**
   - Pros: could tune read-heavy primary-key access while keeping LSM's
     write-friendly properties for indexes.
   - Cons: two storage engines to implement, test, and keep crash-consistent
     with each other instead of one; rejected for MVP as unnecessary
     complexity; revisit only if benchmarking (M18) shows LSM point-read
     latency on the primary key path cannot meet targets even after bloom
     filter + block cache tuning.
3. **Pure in-memory with periodic snapshot (no WAL-based durability).**
   - Pros: simplest possible write path.
   - Cons: fails the durability guarantee in `PRODUCT_SPEC.md` §9 (a
     committed write must survive a crash); rejected outright, not
     seriously considered as viable.

## Consequences

- Read amplification (checking memtable + multiple SSTables) must be
  actively mitigated (bloom filters, block cache, leveled compaction) —
  accepted as a known, measured trade-off rather than ignored.
- Compaction is a required, nontrivial background process; its correctness
  is the single highest-risk area of the engine (see
  `IMPLEMENTATION_ROADMAP.md` §4 risk table) and gets dedicated
  property-based/stress testing (M3).
- Write amplification from leveled compaction is higher than size-tiered
  compaction would produce; accepted because it bounds read amplification
  more predictably, matching Veyra's read-latency-sensitive targets
  (`PRODUCT_SPEC.md` §8).
- Because every collection and index lives in the same keyspace model
  (`STORAGE_ENGINE_DESIGN.md` §1.2), there is exactly one storage engine
  implementation to get right, not N.

## Revisit Criteria

Revisit this decision only with benchmark evidence (M18) that LSM
point-read latency, after tuning bloom filters and block cache sizing,
cannot meet the targets in `PRODUCT_SPEC.md` §8 for the primary-key access
path specifically — and even then, prefer a targeted hybrid (alternative 2)
over abandoning the LSM design wholesale, given the sunk cost in compaction/
indexing/replication code that already assumes this keyspace model.
