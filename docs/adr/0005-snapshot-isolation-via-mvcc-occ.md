# ADR-0005: Snapshot Isolation via MVCC + Optimistic Concurrency Control

Status: Accepted
Date: Stage A planning

## Context

Veyra needs a concurrency-control and isolation model for single-node
multi-document transactions: locking (pessimistic) vs optimistic (OCC), and
what isolation level to target (serializable vs snapshot vs weaker).

## Decision

Multi-Version Concurrency Control (every write tagged with an HLC commit
timestamp) providing Snapshot Isolation, validated at commit time via
Optimistic Concurrency Control on the transaction's write set (no locks held
during execution). Full detail in `TRANSACTIONS_AND_CONCURRENCY.md` §3.

## Alternatives Considered

1. **Pessimistic locking (two-phase locking).**
   - Pros: can achieve full serializability; no wasted work from aborted
     transactions under contention.
   - Cons: requires deadlock detection/prevention machinery (lock
     ordering, timeout-based detection) that OCC avoids entirely by
     construction (`TRANSACTIONS_AND_CONCURRENCY.md` §3.5); holds
     resources (locks) across potentially slow client-driven transaction
     bodies, which is a poor fit for a transaction API that lets
     application code run arbitrary logic between operations
     (`API_AND_SDK_SPEC.md` §7's `WithTransaction` callback).
2. **Full serializable snapshot isolation (SSI, tracking read sets too).**
   - Pros: prevents write-skew anomalies that plain snapshot isolation
     allows.
   - Cons: materially more implementation complexity (read-set tracking
     and validation) for a guarantee not required by the stated
     MVP scope; explicitly deferred as future work
     (`TRANSACTIONS_AND_CONCURRENCY.md` §4) rather than attempted and
     under-tested.
3. **No multi-document transactions at all (single-document atomicity
   only).**
   - Pros: simplest possible model.
   - Cons: fails the explicit requirement to "progressively introduce
     multi-document transactions" (`PRODUCT_SPEC.md` §5.5).

## Consequences

- Write-skew anomalies are possible and are documented as a known,
  accepted limitation (`TRANSACTIONS_AND_CONCURRENCY.md` §3.3), not hidden
  or glossed over.
- Every write (including single-document writes) carries an HLC timestamp,
  which also directly serves CDC ordering (`CDC_AND_REPLICATION.md` §2) and
  offline-sync version vectors (`CDC_AND_REPLICATION.md` §10.2) — one
  timestamp mechanism serving three subsystems, rather than three separate
  clocks that would need to be reconciled.
- Conflict aborts are client-retryable by design; the SDK bakes in bounded
  automatic retry (`TRANSACTIONS_AND_CONCURRENCY.md` §3.4) so this
  trade-off is mostly invisible to well-behaved application code.
- Under high contention on the same document(s), OCC can retry-storm;
  flagged as a monitored risk (`IMPLEMENTATION_ROADMAP.md` §4) with a
  pessimistic mode as documented future work if benchmarks show it's a
  real problem.

## Revisit Criteria

Revisit toward full SSI if application use cases emerge that are
demonstrably broken by write-skew (not just theoretically possible);
revisit toward a pessimistic mode if M8's contention benchmark shows retry
rates that make OCC impractical for realistic workloads.
