# Veyra — Product Specification

Status: Draft v1 (Stage A — Architecture & Planning)
Owner: Veyra Core Team

## 1. Vision

Veyra is a distributed, local-first document database with a storage engine, query
processor, indexing system, aggregation engine, transaction manager, change data
capture (CDC), replication, and offline synchronization — all built from scratch in
Go — plus a managed cloud platform for provisioning and operating it.

Veyra is designed to be used in three modes without changing the data model or
client API:

1. **Local** — an embedded or single-process instance on a developer machine.
2. **Self-hosted** — operator-run clusters on the operator's own infrastructure
   (bare metal, VMs, Kubernetes, Docker Compose).
3. **Cloud (Veyra Cloud)** — a managed control plane provisions, operates, and
   monitors clusters on behalf of the user.

Veyra is a real database, not a wrapper around an existing one. The storage engine,
query engine, and transaction manager are original implementations. External
infrastructure (AWS, Prometheus/Grafana, GitHub Actions) is used for hosting and
operating Veyra, never for storing primary application data.

## 2. Target Users

- **Application developers** building services that need a document database with
  predictable latency, strong local-dev ergonomics, and a path to managed hosting
  without changing client code.
- **Backend / platform engineers** operating self-hosted deployments who need
  observability, backup/restore, and replication control.
- **Mobile / edge / offline-first application developers** who need a local store
  that reconciles with a central database when connectivity returns.
- **Systems engineers and students** studying database internals — Veyra's design
  docs and ADRs are written to be read, not just the code.

Veyra is **not** initially targeting: multi-region active-active writes, SQL
compatibility, petabyte-scale analytical workloads, or full serializable
distributed transactions. See Out of Scope.

## 3. Core Use Cases

1. Run `veyra-server` locally, connect with the Go SDK, and build an application
   against a persistent document store with no external dependencies.
2. Deploy Veyra via Docker Compose on a single host or VM for a small production
   workload with WAL durability and daily backups.
3. Provision a managed Veyra cluster through Veyra Cloud, obtain a `veyra://`
   connection string, and connect from an application.
4. Define indexes (single-field, compound, unique) and run filtered, sorted,
   paginated queries that use those indexes, with `EXPLAIN` to verify index usage.
5. Run aggregation pipelines (`$match`, `$group`, `$project`, `$sort`, ...) for
   reporting and analytics over collections.
6. Perform atomic single-document writes and, for a bounded set of documents,
   multi-document transactions with snapshot-isolation guarantees.
7. Subscribe to a durable change stream for a collection to build read models,
   search indexes, or integrations, with replay from a checkpoint.
8. Run a primary plus one or more replicas; replicas catch up after disconnection
   without a full resync as long as WAL retention covers the gap.
9. Run an embedded/local Veyra instance on a mobile or edge device, make writes
   while offline, and synchronize with a central instance when connectivity
   returns, with deterministic conflict resolution.
10. Operate a cluster from the Veyra Cloud dashboard: monitor throughput and
    latency, inspect slow queries, manage indexes, and run backups.

## 4. Modes of Operation

| Mode | Process topology | Control plane | Networking | Primary audience |
|---|---|---|---|---|
| Local | single `veyra-server`, single node | none | loopback | development |
| Self-hosted | 1..N `veyra-server` nodes, operator-managed | none (operator uses CLI + metrics) | operator's network, TLS optional but recommended | ops teams, on-prem |
| Cloud | 1..N `veyra-server` nodes per cluster, provisioned by Veyra Cloud control plane | Veyra Cloud control plane (`veyra-cloud`) | public TLS endpoint, IP allowlisting | SaaS users |

All three modes share the same `veyra-server` binary, wire protocol, and SDK. Cloud
and self-hosted differ only in who provisions, patches, and monitors the nodes.

## 5. Feature Requirements

### 5.1 Data model and CRUD
- JSON-like documents: objects, arrays, strings, numbers (int64/float64),
  booleans, null, nested objects/arrays, with a unique `_id` per document.
- `InsertOne`, `InsertMany`, `Find`, `FindOne`, `UpdateOne`, `UpdateMany`,
  `DeleteOne`, `DeleteMany`, `ReplaceOne`, `BulkWrite`.

### 5.2 Query
- Comparison operators (`eq`, `ne`, `gt`, `gte`, `lt`, `lte`, `in`, `nin`),
  logical composition (`and`, `or`, `not`), nested-field and array queries,
  sort, projection, limit/skip, cursor-based pagination, `EXPLAIN`.

### 5.3 Indexing
- Primary (on `_id`), secondary, unique, and compound indexes. Persistent,
  rebuildable, with usage statistics and an index-selection explain path.

### 5.4 Aggregation
- Pipeline model: `$match`, `$group`, `$project`, `$sort`, `$limit`, `$skip`,
  `$count`, `$sum`, `$avg`, `$min`, `$max`, `$unwind`, extensible to future
  stages without rewriting the executor.

### 5.5 Transactions
- Atomic single-document writes (always). Multi-document transactions with
  snapshot-isolation guarantees and optimistic conflict detection, bounded in
  scope (single node, bounded document/key count, bounded duration).

### 5.6 CDC
- Every committed mutation produces a durable, ordered change event with a
  monotonic sequence number, consumable via checkpointed subscriptions with
  replay and filtering.

### 5.7 Replication & sync
- Primary-to-replica physical replication with reconnect and gap recovery.
- Offline-first local writes with version-vector-based conflict detection and a
  default deterministic conflict resolution strategy (see
  `CDC_AND_REPLICATION.md`).

### 5.8 Cloud platform
- Accounts, organizations, projects, database provisioning lifecycle,
  connection credential management, usage dashboards, backup/restore.

### 5.9 SDK
- Idiomatic, versioned Go SDK implementing the above over the wire protocol.

## 6. Functional Requirements

- FR-1: A client can connect to a `veyra-server` using a `veyra://` connection
  URL and credential-based authentication.
- FR-2: All write operations are durable once acknowledged (fsync'd WAL record)
  before the client receives success.
- FR-3: Query results for an indexed predicate must come from an index scan when
  a usable index exists; `EXPLAIN` must report which path was used.
- FR-4: A crashed node must recover to its last durable state on restart with no
  silent data loss within the durability guarantee in §8.
- FR-5: A replica that reconnects within the primary's WAL retention window must
  catch up without a full snapshot transfer.
- FR-6: Every insert/update/delete that commits must produce exactly one logical
  CDC event, delivered at-least-once to subscribers.
- FR-7: Cloud users can provision, connect to, monitor, and delete a database
  instance entirely through the dashboard and REST API.
- FR-8: Dashboard metrics must be sourced from the running system's own
  Prometheus metrics / control-plane state, never hardcoded or simulated in a
  production build.

## 7. Non-Functional Requirements

- **Observability**: structured logs (JSON), Prometheus metrics, OpenTelemetry
  tracing for query execution and replication paths.
- **Testability**: every internal module (`storage`, `wal`, `memtable`,
  `sstable`, `query`, `aggregation`, `transaction`, `cdc`, `replication`) is
  independently unit-testable without standing up a full server.
- **Portability**: single static Go binary per component, Linux/macOS supported
  for development; Linux required for production deployment.
- **Operability**: graceful shutdown, context-aware cancellation on all
  network and long-running calls, configuration via file + environment
  variables.
- **Concurrency safety**: race-detector-clean (`go test -race`) across all
  packages that touch shared state.

## 8. Performance Expectations (targets, not guarantees until benchmarked)

These are **design targets** for the MVP milestones on commodity hardware
(e.g., 4 vCPU / 16 GB RAM / NVMe SSD), to be validated and published per
`IMPLEMENTATION_ROADMAP.md` and `docs/benchmarks/`. No number here is a claim
until a benchmark report with methodology and hardware spec backs it.

| Operation | Target (p50) | Target (p99) | Notes |
|---|---|---|---|
| Point read (indexed, cached) | < 1 ms | < 5 ms | block cache hit |
| Point read (indexed, cold) | < 5 ms | < 20 ms | SSTable seek |
| Indexed range scan (1k docs) | < 10 ms | < 40 ms | |
| Single-document write (fsync) | < 5 ms | < 20 ms | WAL fsync dominates |
| Full collection scan (1M docs) | best-effort | — | measured, not bounded |
| CDC event delivery latency | < 100 ms | < 500 ms | commit to consumer delivery |
| Replica apply lag (steady state) | < 1 s | < 5 s | async replication |

These targets apply to the MVP single-node and single-primary/single-replica
configurations. Targets will be revisited once compaction and multi-tenant
cloud workloads are benchmarked.

## 9. Reliability and Durability Guarantees

- **Durability**: a write acknowledged to the client has been written to the WAL
  and fsync'd (or fsync'd in a batched group-commit window, configurable, with
  the default being fsync-per-commit for correctness-first behavior). A
  committed write survives process crash and OS reboot, barring physical media
  failure.
- **Crash consistency**: on restart, the engine replays the WAL from the last
  durable manifest checkpoint; partially written WAL records (torn writes) are
  detected via checksums and discarded, not applied.
- **Replication**: asynchronous by default (primary acknowledges before
  replicas apply). Synchronous (wait-for-replica-ack) replication is a
  documented future option, not implemented in MVP — see
  `CDC_AND_REPLICATION.md` §"Future Work".
- **CDC delivery**: at-least-once. Consumers must handle duplicate delivery
  using the event's sequence number for idempotency. Exactly-once is explicitly
  not claimed (see engineering standard #3 in `ENGINEERING_STANDARDS`).
- **Backups**: point-in-time snapshot backups with integrity verification
  (checksum of the backup manifest and contained files) and a documented
  restore procedure validated by a scripted restore test.

## 10. Security Requirements

- All cloud and self-hosted network listeners support TLS; cloud listeners
  require TLS.
- Authentication is credential-based (username/password or API key) at the
  wire-protocol layer; no anonymous writes on non-local listeners.
- Role-based access control scoped to organization → project → database →
  collection for cloud; self-hosted supports the same model, operator-configured.
- Secrets (credentials, TLS keys, API keys) are never logged, never embedded in
  connection-string query parameters in logs, and are stored encrypted at rest
  in the control plane.
- Tenant isolation in cloud: each provisioned database instance runs in its own
  process/container with its own data volume; no cross-tenant shared mutable
  state.
- Network restrictions: IP allowlisting and connection-limit enforcement at the
  control plane and at each node.

## 11. Explicit Out of Scope (MVP and near-term roadmap)

- SQL query language / relational joins.
- Multi-region, multi-writer, active-active replication with automatic
  conflict-free merge beyond the offline-sync conflict model.
- Fully serializable distributed transactions across multiple nodes/shards.
- Automatic horizontal sharding/partitioning of a single collection (single
  writer per collection shard in MVP; sharding is future work).
- Kubernetes operator (Docker Compose and plain systemd/binary deployment only
  for the scope covered by these documents; Kubernetes is future work, not
  blocked by this architecture).
- Billing charge collection (billing **architecture** is designed to be
  future-ready; actual payment processing integration is out of scope).
- Non-Go SDKs (Python/JS/etc. clients) — only the Go SDK is in scope now; the
  wire protocol is designed to allow other SDKs later.
- Exactly-once CDC delivery semantics.

## 12. Glossary

- **Node**: one running `veyra-server` process, owning one data directory.
- **Cluster**: one primary node plus zero or more replica nodes serving the
  same set of databases.
- **Instance** (cloud term): a provisioned cluster, user-facing unit of
  billing/monitoring.
- **LSN**: Log Sequence Number, a monotonically increasing per-node WAL
  position.
- **HLC**: Hybrid Logical Clock, a (physical-time, logical-counter) pair used
  for causal ordering of transactions and CDC events across nodes.
