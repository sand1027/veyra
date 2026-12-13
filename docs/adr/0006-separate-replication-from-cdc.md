# ADR-0006: Separate Physical Replication from Logical CDC

Status: Accepted
Date: Stage A planning

## Context

Both replica catch-up (within a cluster) and offline synchronization (across
intermittently connected peers) need some form of "stream of changes." A
single mechanism could in principle serve both: replay the logical CDC
change log to replicas instead of building a second, WAL-based replication
protocol.

## Decision

Keep two distinct mechanisms, per `CDC_AND_REPLICATION.md` §9.1 and §11:
- **Replication** (primary → replica, within a cluster): physical, ships
  raw WAL records, reusing the exact WAL-apply code path already proven by
  crash recovery (`STORAGE_ENGINE_DESIGN.md` §11).
- **CDC** (consumer-facing change streams, and the transport for offline
  sync): logical, derived per-mutation events, independently retained and
  filterable.

## Alternatives Considered

1. **Single mechanism: replicate via CDC events for everything, including
   intra-cluster replicas.**
   - Pros: one code path to build and test instead of two.
   - Cons: CDC events are a derived, potentially-filtered/reshaped
     representation (`CDC_AND_REPLICATION.md` §1) not guaranteed to carry
     everything needed to reconstruct exact internal state (e.g. index
     entries, tombstone metadata, compaction-relevant details) — using it
     as the mechanism that must produce byte-for-byte consistent replicas
     would either force CDC events to carry low-level internal detail they
     shouldn't (coupling a consumer-facing format to internal storage
     representation) or require inferring index updates from CDC events on
     the replica side (duplicating the index-maintenance logic in a second
     place, risking divergence from `engine/indexing`'s canonical
     implementation).
2. **Single mechanism: use WAL streaming for offline sync too.**
   - Pros: avoids a second mechanism in the other direction.
   - Cons: offline sync peers are not guaranteed to share WAL history
     (different nodes, different uptimes, may have been offline across
     primary restarts/compactions) — WAL streaming assumes a shared,
     continuous LSN space between a specific primary and its replicas,
     which does not hold for arbitrary peer-to-peer sync
     (`CDC_AND_REPLICATION.md` §10.1).

## Consequences

- Two code paths to build and test (`engine/replication` and `engine/cdc`),
  explicitly scheduled as separate roadmap milestones (M9, M10) rather than
  conflated into one.
- Replication gets the strongest possible consistency guarantee (identical
  state via identical WAL application) appropriate for its single-writer,
  same-cluster use case.
- CDC/offline sync gets the flexibility (filtering, replay from arbitrary
  retained checkpoints, cross-peer applicability) appropriate for its
  multi-writer, intermittent-connectivity use case, at the cost of a
  weaker consistency guarantee (LWW-based convergence, not exact-state
  replication) — an explicit, accepted trade-off, not an oversight
  (`CDC_AND_REPLICATION.md` §11's comparison table).

## Revisit Criteria

Not expected to be revisited — the two use cases have fundamentally
different consistency requirements (single-writer exact replication vs
multi-writer eventual convergence), so unifying them would mean weakening
one guarantee to match the other, which is not an improvement for either
use case.
