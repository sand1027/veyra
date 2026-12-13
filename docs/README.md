# Veyra — Architecture & Planning Documents

Stage A/B deliverables: the complete technical specification for Veyra,
written before any application code. Read in this order:

1. [PRODUCT_SPEC.md](PRODUCT_SPEC.md) — vision, users, use cases, modes,
   requirements, performance targets, guarantees, security, out-of-scope.
2. [SYSTEM_ARCHITECTURE.md](SYSTEM_ARCHITECTURE.md) — components, module
   boundaries, data/write/query flows, WAL/recovery/CDC/replication/sync/
   provisioning/connection lifecycles (Mermaid diagrams).
3. [STORAGE_ENGINE_DESIGN.md](STORAGE_ENGINE_DESIGN.md) — LSM-tree engine:
   WAL, memtable, SSTables, bloom filters, block cache, manifest,
   compaction, tombstones, checksums, recovery, format versioning.
4. [QUERY_ENGINE_DESIGN.md](QUERY_ENGINE_DESIGN.md) — query API/syntax,
   parser, planner, physical operators, EXPLAIN, cancellation, memory
   management.
5. [INDEXING_AND_AGGREGATION.md](INDEXING_AND_AGGREGATION.md) — index types,
   persistence, maintenance, rebuilding, statistics; aggregation pipeline
   execution and memory limits.
6. [TRANSACTIONS_AND_CONCURRENCY.md](TRANSACTIONS_AND_CONCURRENCY.md) —
   atomic writes, batch ops, multi-document transactions, snapshot
   isolation, OCC, commit/rollback, recovery; explicit future work.
7. [CDC_AND_REPLICATION.md](CDC_AND_REPLICATION.md) — change events,
   sequencing, checkpoints, replay, at-least-once delivery, backpressure,
   primary/replica replication, offline sync and conflict resolution.
8. [CLOUD_PLATFORM_DESIGN.md](CLOUD_PLATFORM_DESIGN.md) — control plane vs
   data plane, accounts/projects, provisioning lifecycle, connections,
   monitoring, quotas, billing architecture, backups, instance
   registration/health.
9. [API_AND_SDK_SPEC.md](API_AND_SDK_SPEC.md) — wire protocol, connection
   URL, auth protocol, all APIs, Go SDK, error codes, versioning.
10. [DEPLOYMENT_AND_SECURITY.md](DEPLOYMENT_AND_SECURITY.md) — local/Docker/
    self-hosted/AWS deployment, TLS, authN/authZ, RBAC, rotation, network
    controls, tenant isolation, quotas, backup/restore, secrets, DR.
11. [FRONTEND_DESIGN.md](FRONTEND_DESIGN.md) — dashboard IA, every page's
    content/loading/error states, reusable components, frontend/backend
    integration.
12. [IMPLEMENTATION_ROADMAP.md](IMPLEMENTATION_ROADMAP.md) — 19 milestones
    (M0–M18) with scope/dependencies/deliverables/acceptance
    criteria/tests/performance validation/completion conditions, final
    monorepo structure, dependency graph, risk register.
13. [adr/](adr/) — 8 Architecture Decision Records for the major
    cross-cutting decisions referenced throughout the above.

## Status

All documents are Draft v1, produced during Stage A (Research and
Planning) per the project's execution rules. No application code,
frontend pages, database implementation, or deployment artifacts have been
generated yet. Implementation begins only after Stage B (architecture
review) is complete and milestones in `IMPLEMENTATION_ROADMAP.md` are
approved, starting at M0.
