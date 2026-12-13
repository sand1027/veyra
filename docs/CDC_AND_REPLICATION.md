# Veyra — CDC, Replication, and Offline Synchronization

Status: Draft v1

This document covers three related but distinct mechanisms, kept explicitly
separate per ADR-0006:

1. **CDC (Change Data Capture)** — logical, per-mutation change events for
   external consumers (dashboard change-stream viewer, future integrations,
   offline sync transport).
2. **Replication** — physical, WAL-record streaming from primary to replica
   nodes within one cluster, for availability and read scaling.
3. **Offline Synchronization** — reconciliation between an intermittently
   connected local/embedded instance and a central instance, built on top of
   CDC as its transport, with its own conflict-resolution layer.

## 1. Change Event Format

```json
{
  "seq": 193841,
  "collection": "users",
  "op": "update",
  "documentId": "650f...e3",
  "before": { "...": "previous document state, if available" },
  "after": { "...": "new document state" },
  "commitTimestamp": { "physical": 1732999999123, "logical": 4 },
  "txnId": "a1b2c3"
}
```

- `seq`: the WAL LSN of the record that produced this event — globally
  ordered per node, used as the durable offset for checkpointing (§4).
- `op`: `insert` | `update` | `delete`.
- `before`/`after`: `before` is omitted for `insert`, `after` is omitted for
  `delete`. Included when the server is configured to retain pre-images
  (default on; can be disabled per collection to save space, documented
  trade-off: disabling pre-images removes the ability to diff updates in
  consumers).
- `commitTimestamp`: the transaction's HLC timestamp (§"Event Sequence
  Numbers").
- `txnId`: groups events from the same multi-document transaction
  (`TRANSACTIONS_AND_CONCURRENCY.md` §3.6).

## 2. Event Sequence Numbers

CDC events are ordered by WAL LSN (§1), which is strictly increasing per node
and assigned at WAL append time — the same LSN used for WAL segment retention
and replication position tracking (`STORAGE_ENGINE_DESIGN.md` §2). This gives
CDC a single, simple, totally-ordered-per-node sequence space rather than a
separate counter that could drift from the WAL's own ordering.

The HLC `commitTimestamp` is carried alongside `seq` because it is what
cross-node causal ordering (offline sync, §9) and MVCC snapshot reads rely
on; `seq` alone is only meaningful within one node.

## 3. Durable Change Streams

The change log is a keyspace (`X/<collectionID>/<LSN>`, per
`STORAGE_ENGINE_DESIGN.md` §1.2) populated in the same WAL transaction as the
mutation it describes (`TRANSACTIONS_AND_CONCURRENCY.md` §3.6 step 5) — so a
change event exists if and only if its mutation committed, with no separate
at-most-once/best-effort publish step that could drop an event on crash.

Change events are retained according to a configurable retention policy
(time-based, default 24h, or size-based), independent of WAL segment
retention (§1 of `STORAGE_ENGINE_DESIGN.md`'s WAL lifecycle governs raw WAL
segments; the change log keyspace has its own compaction-driven retention,
since it lives in the same LSM engine and old entries are simply allowed to
be compacted away once older than the retention policy, same tombstone-GC
mechanism as regular data).

## 4. Consumer Checkpoints

A subscriber (dashboard, SDK change-stream client, offline-sync peer)
maintains a **checkpoint**: the last `seq` it has durably processed. The
server does not track consumer checkpoints by default for ad hoc
subscriptions (the consumer owns its checkpoint and passes it back as the
resume position); for named, registered consumers (e.g. a durable
integration), the server persists the checkpoint in the `M/` metadata
keyspace so a consumer can resume after its own restart without
externally-stored state.

## 5. Event Replay

Resuming a change stream from a given `seq` is a range scan of the change log
keyspace starting just after that `seq` — the same `IndexScanOp`-style range
iterator used elsewhere in the engine (`QUERY_ENGINE_DESIGN.md` §7), not a
bespoke replay mechanism. If the requested `seq` has already been compacted
away past the retention window (§3), the server returns a distinct
"checkpoint too old" error rather than silently resuming from an arbitrary
later point, so a consumer can detect it needs to fall back to a full
resync.

## 6. At-Least-Once Delivery and Duplicate Handling

Veyra's CDC delivery guarantee is **at-least-once**, not exactly-once:
- A consumer's connection can drop after the server has sent an event but
  before the consumer durably records the checkpoint past that event's
  `seq`; on reconnect, replay (§5) resumes from the consumer's last
  checkpoint, which may re-deliver that event.
- Consumers must treat processing as idempotent, keyed by `seq` (or
  `documentId` + `commitTimestamp` where `seq` isn't naturally available,
  e.g. after translation into another system). This requirement is stated
  explicitly in `API_AND_SDK_SPEC.md`'s change-stream API documentation.
- Exactly-once delivery is **not** claimed anywhere in Veyra's documentation
  or dashboard copy, per the engineering standards — achieving it would
  require end-to-end transactional coordination with each consumer's own
  storage, which is outside what Veyra controls.

## 7. Ordering Guarantees

- Events for a single collection on a single node are delivered in strictly
  increasing `seq` order.
- Events across different collections on the same node are also totally
  ordered by `seq` if a consumer subscribes to multiple collections,
  because `seq` is a single per-node sequence, not per-collection.
- No cross-node total order is guaranteed in MVP (each node has its own LSN
  space) — causal relationships across nodes are tracked via HLC
  `commitTimestamp`, not via `seq` comparison across nodes.

## 8. Backpressure

Each subscriber has a bounded server-side delivery buffer (default 1,000
events or a configurable byte size). If a slow consumer causes the buffer to
fill:
1. The server pauses sending new events to that subscriber (does not drop
   events or grow the buffer unboundedly).
2. If the pause exceeds a configured threshold (default 30s), the server
   closes that subscriber's stream with a "slow consumer" error, requiring
   the consumer to reconnect and resume from its last checkpoint (§5) — this
   bounds the server-side memory a single slow consumer can hold, at the
   cost of forcing a resume gap for that consumer, which replay (§5) covers
   as long as retention (§3) hasn't elapsed.
3. Backpressure state (buffer occupancy, pause events) is exposed as metrics
   and in the dashboard's change-stream view (`FRONTEND_DESIGN.md`).

## 9. Replication (Primary → Replica)

### 9.1 Mechanism: physical WAL streaming

A replica connects to its primary over a gRPC bidirectional stream, sends its
last-applied LSN, and receives WAL records from that point forward
(`SYSTEM_ARCHITECTURE.md` §10 diagram). The replica applies each record to
its own memtable/index structures exactly as the primary's own recovery path
would (`STORAGE_ENGINE_DESIGN.md` §11) — replication reuses the WAL-apply
code path, not a separate logical-replay implementation, so primary and
replica are guaranteed to converge to identical state given the same WAL
prefix.

**Why physical (WAL) replication instead of replaying CDC events**: CDC
events are a derived, consumer-facing representation (§1) that can be
filtered, batched, or reshaped by future features; using them as the
mechanism that keeps a replica byte-for-byte consistent with its primary
would couple two concerns that need to evolve independently. WAL streaming
reuses the exact bytes and apply logic already proven correct for crash
recovery. See ADR-0006.

### 9.2 Replica Reconnect and Missing-Event Recovery

On reconnect, a replica presents its last-applied LSN. If that LSN's WAL
segment is still retained by the primary (§`STORAGE_ENGINE_DESIGN.md` §2.4 —
retention explicitly accounts for connected/recently-disconnected replicas),
streaming resumes from exactly that point — no full resync. If the segment
has already been garbage-collected (replica was disconnected longer than the
retention window), the primary responds with a "resync required" status and
the replica falls back to a full snapshot transfer (streaming the primary's
current SSTables + manifest, then resuming WAL streaming from the snapshot's
LSN) — functionally the same mechanism as backup/restore
(`DEPLOYMENT_AND_SECURITY.md` §"Backup and Restore"), reused rather than
reimplemented.

### 9.3 Durable Replication Positions

Each replica persists its last-applied LSN durably (in its own `M/` metadata
keyspace, written in the same transaction as the WAL records it applies) so
that a replica restart does not lose track of its position and re-request
already-applied records from the primary (which would be handled safely
anyway, since WAL application is idempotent per §`STORAGE_ENGINE_DESIGN.md`
§9.3's MVCC-timestamp-keyed upsert semantics, but tracking the position
precisely avoids unnecessary re-transfer).

### 9.4 Replica Health

A replica reports, via its own Prometheus metrics and a periodic health
message on the replication stream: current applied LSN, lag (primary's
current LSN minus replica's applied LSN, both in LSN count and estimated
wall-clock time from HLC timestamps), and connection status. The
provisioning/monitoring layer (`CLOUD_PLATFORM_DESIGN.md`) surfaces this as
"replication lag" in the dashboard.

### 9.5 Failure Recovery

- **Replica failure**: primary continues serving; replica is marked
  unhealthy once its health heartbeat (§9.4) is missed beyond a threshold;
  operator/control-plane can restart it, triggering reconnect (§9.2).
- **Primary failure (MVP)**: no automatic failover. A replica can be
  manually promoted (`veyra-cli promote`) to accept writes, after which
  other replicas must be repointed to it. Automatic leader election/failover
  is explicitly **future work** (§"Future Work") — claiming automatic
  failover without a correct fencing mechanism (preventing a recovered old
  primary from accepting writes again, "split brain") would violate the
  engineering standard against overstating readiness.

### 9.6 Replication Topology (MVP)

Single primary, N replicas, star topology (all replicas stream directly from
the primary; no cascading replica-of-replica in MVP, though the WAL-streaming
protocol does not preclude it later).

## 10. Offline Synchronization

### 10.1 Model

A local/embedded Veyra instance (e.g., on a mobile device) is a full node
with its own WAL, storage, and CDC log, operating independently while
offline. When connectivity is available, it synchronizes bidirectionally with
a designated central instance, exchanging CDC events each has not yet seen
from the other, rather than using the primary/replica physical replication
protocol (§9) — offline peers are not guaranteed to share a WAL history (they
may have been offline across primary restarts, compactions, etc.), so sync
must operate at the logical (document-level) layer, which is exactly what
CDC events already represent (§1).

### 10.2 Version Vectors

Each document carries a version vector: a map of `{nodeId: counter}`
incremented by the node that last wrote that document. On sync, two nodes
compare version vectors for a document:
- If one vector dominates the other (every entry ≥, at least one >), the
  dominating side's version is causally newer — applied without conflict.
- If neither dominates (concurrent edits on different nodes since their last
  sync), it's a **detected conflict**, resolved per §10.3.

### 10.3 Conflict Resolution

Default strategy: **deterministic Last-Writer-Wins** using the document's HLC
`commitTimestamp` (§2), with node ID as a tiebreak for equal timestamps
(simple, total-order tiebreak: higher `(timestamp, nodeId)` wins) — chosen
because it is simple to implement correctly, deterministic across all nodes
without coordination, and sufficient for use cases where losing a concurrent
edit to a later one is an acceptable, explainable outcome (e.g. "last edit on
this profile field wins").

This is **not** a CRDT-style automatic merge (no field-level or
structure-aware merging in MVP) and is **not** guaranteed to preserve both
concurrent edits — stated explicitly so it isn't mistaken for a
conflict-free replicated data type.

A pluggable `ConflictResolver` interface is defined so applications with
different needs (e.g. field-level merge for specific collections) can supply
their own resolution function; LWW is the built-in default, not the only
option.

Evaluated and deferred alternatives:
- **Full CRDTs** (e.g. per-field LWW-registers, OR-sets for arrays): more
  automatic merge quality, significantly higher implementation and
  serialization-format complexity; deferred as future work once LWW's
  limitations are observed against real usage.
- **Version vectors alone without a resolution policy** (surface conflicts
  to the application always): simplest to implement correctly but pushes all
  conflict handling to every application; rejected as the default (still
  available implicitly, since an app can supply a `ConflictResolver` that
  just reports and refuses to pick).

### 10.4 Synchronization Status

Each syncing node tracks, per peer: last successful sync timestamp, pending
local changes not yet acknowledged by the peer, and a count of conflicts
detected/resolved in the last sync session — surfaced in the dashboard's
replication/sync view for cloud-connected deployments, and via the SDK for
embedded use.

## 11. Explicit Separation of Guarantees

| | Replication (§9) | Offline Sync (§10) |
|---|---|---|
| Mechanism | Physical WAL streaming | Logical CDC event exchange |
| Consistency model | Replica converges to exact primary state | Last-writer-wins convergence, conflicts possible |
| Writers | Single writer (primary) | Multiple writers (any peer can write offline) |
| Failure handling | Manual failover (MVP), no auto-promotion | Peers independently available; no single point of failure by design |
| Use case | Read scaling, availability within a cluster | Disconnected/edge clients reconciling with a central store |

## 12. Future Work

- Automatic primary failover with correct fencing (quorum-based leader
  election, e.g. Raft) — not implemented; would change the replication
  protocol materially, tracked as a distinct future milestone.
- Synchronous (semi-sync or full-sync) replication mode for stronger
  durability guarantees under primary failure.
- CRDT-based field-level conflict resolution for offline sync.
- Cascading/multi-level replication topologies.
- Exactly-once CDC delivery is not planned; at-least-once with idempotent
  consumers is treated as the long-term model, matching industry-standard
  practice for comparable systems.
