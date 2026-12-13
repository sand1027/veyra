# Veyra — System Architecture

Status: Draft v1

This document describes the complete system architecture: components, module
boundaries, and the data/control flows that tie them together. Detailed designs
for each subsystem live in their own documents (`STORAGE_ENGINE_DESIGN.md`,
`QUERY_ENGINE_DESIGN.md`, etc.); this document is the map between them.

## 1. High-Level Architecture

Veyra has three deployable programs sharing internal packages:

- `veyra-server` — the database node. Runs the storage engine, query engine,
  transaction manager, CDC, and replication. Exposes a gRPC data-plane API.
- `veyra-cloud` — the control plane. Manages accounts, projects, provisioning,
  and orchestrates `veyra-server` instances. Exposes a REST/HTTP management API
  consumed by the dashboard.
- `veyra-cli` — operator/developer CLI for local use, self-hosted administration,
  and scripting against either a `veyra-server` or `veyra-cloud` API.

```mermaid
graph TB
    subgraph Client Side
        SDK[Go SDK]
        Dash[Next.js Dashboard]
        CLI[veyra-cli]
    end

    subgraph Veyra Cloud Control Plane
        API[Control Plane REST API]
        PROV[Provisioning Service]
        AUTH[Auth / Account Service]
        BILL[Usage & Billing Ledger]
        MON[Monitoring Aggregator]
        CPSTORE[(Control Plane Metadata<br/>stored in a Veyra system database)]
    end

    subgraph Veyra Data Plane - one cluster
        PRIMARY[veyra-server: Primary Node]
        REPLICA1[veyra-server: Replica Node]
        REPLICA2[veyra-server: Replica Node]
    end

    SDK -- gRPC data protocol --> PRIMARY
    SDK -- gRPC data protocol / read replicas --> REPLICA1
    Dash -- REST/HTTPS --> API
    CLI -- REST/HTTPS --> API
    CLI -- gRPC data protocol --> PRIMARY

    API --> PROV
    API --> AUTH
    API --> MON
    API --> BILL
    PROV --> CPSTORE
    AUTH --> CPSTORE
    BILL --> CPSTORE

    PROV -- lifecycle control (start/stop/health) --> PRIMARY
    PROV -- lifecycle control --> REPLICA1
    PROV -- lifecycle control --> REPLICA2
    MON -- scrapes Prometheus metrics --> PRIMARY
    MON -- scrapes Prometheus metrics --> REPLICA1
    MON -- scrapes Prometheus metrics --> REPLICA2

    PRIMARY -- WAL streaming replication --> REPLICA1
    PRIMARY -- WAL streaming replication --> REPLICA2
```

Veyra Cloud's own metadata (accounts, projects, instance records) is stored in a
dedicated Veyra database instance ("system database"), not an external RDBMS —
see ADR-0008. This is a deliberate dogfooding decision with trade-offs recorded
in the ADR.

## 2. Component Responsibilities

### 2.1 `internal/engine` (the database engine — core of the project)

| Package | Responsibility |
|---|---|
| `engine/storage` | Top-level storage façade: owns one keyspace's WAL, memtable, SSTables, manifest; coordinates flush/compaction; exposes `Get`/`Put`/`Delete`/`Scan` to the rest of the engine. |
| `engine/wal` | Write-ahead log: append, fsync, segment rotation, checksum, replay. |
| `engine/memtable` | In-memory sorted structure (skip list) buffering recent writes; immutable once handed to flush. |
| `engine/sstable` | On-disk immutable sorted table format: writer, reader, block index, bloom filter, block cache integration. |
| `engine/compaction` | Background compaction strategy (leveled), tombstone collection, manifest updates. |
| `engine/indexing` | Secondary/compound/unique index maintenance and lookup, built on the same storage primitives as collection data. |
| `engine/query` | Parser, logical plan, planner/optimizer, physical operators, `EXPLAIN`. |
| `engine/aggregation` | Pipeline stage execution engine. |
| `engine/transaction` | MVCC timestamp allocation, snapshot isolation, OCC commit validation, rollback. |
| `engine/cdc` | Change event generation from committed writes, durable change log, consumer checkpoints. |
| `engine/replication` | Primary/replica roles, WAL streaming, replica catch-up, replication position tracking. |

### 2.2 `internal/server`

Hosts the gRPC data-plane service, wraps the engine per-database, manages
client sessions/cursors, enforces per-connection auth and quotas.

### 2.3 `internal/protocol`

Wire protocol definitions (protobuf), connection URL parsing, versioning and
compatibility negotiation shared by server and SDK.

### 2.4 `internal/auth`

Credential verification, RBAC policy evaluation, API key issuance/verification;
used by both `veyra-server` (data-plane auth) and `veyra-cloud` (control-plane
auth), as a shared library, not a shared running service.

### 2.5 `internal/controlplane`

Account/org/project/instance domain model and REST handlers for `veyra-cloud`.

### 2.6 `internal/provisioning`

Instance lifecycle orchestration: `Pending → Provisioning → Running → Stopped →
Deleting`, talks to the deployment backend (Docker locally/self-hosted
reference implementation; AWS ECS/EC2 driver for cloud).

### 2.7 `internal/observability`

Structured logging setup, Prometheus metric registries, OpenTelemetry tracer
providers — imported by every binary.

### 2.8 `internal/backup`

Snapshot creation (consistent SSTable + manifest + WAL-position snapshot),
backup manifest format, restore procedure, integrity verification.

### 2.9 `sdk/go`

Public Go client library implementing the wire protocol described in
`API_AND_SDK_SPEC.md`.

### 2.10 `dashboard/nextjs`

Operator/developer-facing web UI, described in `FRONTEND_DESIGN.md`.

## 3. Module Boundaries

```mermaid
graph LR
    query --> storage
    query --> indexing
    aggregation --> query
    transaction --> storage
    transaction --> wal
    cdc --> wal
    cdc --> transaction
    replication --> wal
    replication --> storage
    indexing --> storage
    storage --> wal
    storage --> memtable
    storage --> sstable
    storage --> compaction
    server --> query
    server --> transaction
    server --> cdc
    server --> replication
    server --> auth
    controlplane --> provisioning
    controlplane --> auth
    provisioning -. manages .-> server
```

Rules enforced by this boundary (checked in CI via a dependency-direction
lint, see `IMPLEMENTATION_ROADMAP.md`):

- `engine/*` packages never import `server`, `controlplane`, or `provisioning`.
- `controlplane`/`provisioning` never import `engine/*` directly; they talk to
  `veyra-server` only over the network (gRPC), the same path any other client
  uses. This keeps the control plane a true client of the data plane.
- `sdk/go` depends only on `internal/protocol` (generated/shared types) and
  standard library — it must be usable outside this repo in principle.

## 4. Data Flow

### 4.1 Write path (logical overview)

```mermaid
sequenceDiagram
    participant C as Client (SDK)
    participant S as server
    participant T as transaction
    participant W as wal
    participant M as memtable
    participant I as indexing
    participant CDC as cdc

    C->>S: InsertOne(doc)
    S->>T: Begin (implicit single-op txn)
    T->>T: allocate HLC commit timestamp
    T->>W: append WAL record (versioned doc)
    W-->>T: fsync ack
    T->>M: apply to memtable (keyed by _id@ts)
    T->>I: update secondary indexes
    T->>CDC: emit change event (seq = WAL LSN)
    T-->>S: commit success
    S-->>C: ack (with new _id)
```

### 4.2 Read path (logical overview)

```mermaid
sequenceDiagram
    participant C as Client (SDK)
    participant S as server
    participant Q as query
    participant PL as planner
    participant IX as indexing
    participant ST as storage

    C->>S: Find(filter, sort, limit)
    S->>Q: parse + validate query
    Q->>PL: build logical plan
    PL->>PL: choose index or collection scan
    PL->>IX: IndexScan(range) [if index selected]
    IX->>ST: resolve doc keys -> fetch documents
    PL->>ST: CollectionScan(prefix) [if no index]
    ST-->>PL: candidate documents (MVCC-visible snapshot)
    PL->>PL: apply remaining filter/sort/limit/skip
    PL-->>S: result cursor
    S-->>C: documents (paged)
```

## 5. Query Execution Flow

See `QUERY_ENGINE_DESIGN.md` for full detail. Summary: parse → validate →
logical plan (relational-algebra-like tree of Filter/Project/Sort/Limit over a
Scan) → planner chooses an access path (index scan vs collection scan) per
collection using index statistics → physical operator tree executes using a
pull-based (Volcano-style) iterator model against a consistent MVCC snapshot →
results streamed back to the client as a cursor.

## 6. Write Execution Flow

Summary: client request → server validates and opens a transaction context
(even for a single-document write, which is modeled as a one-operation
transaction) → transaction manager allocates an HLC commit timestamp → WAL
record(s) written and fsync'd → applied to memtable and index structures →
CDC event appended → commit acknowledged. See `TRANSACTIONS_AND_CONCURRENCY.md`
and `STORAGE_ENGINE_DESIGN.md`.

## 7. WAL Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Active: segment created
    Active --> Active: append record (checksummed)
    Active --> Sealed: size/time threshold reached
    Sealed --> Flushed: corresponding memtable flushed to SSTable
    Flushed --> Archived: retained for replica catch-up window
    Archived --> Deleted: retention window elapsed AND no replica needs it
    Deleted --> [*]
```

A WAL segment cannot be deleted while (a) its records are not yet reflected in
a flushed SSTable + updated manifest, or (b) a connected or recently-connected
replica's acknowledged position still falls within it. See
`STORAGE_ENGINE_DESIGN.md` §WAL and `CDC_AND_REPLICATION.md` §Replication.

## 8. Recovery Process

```mermaid
flowchart TD
    A[Process start] --> B[Load latest valid MANIFEST]
    B --> C[Open SSTables referenced by manifest]
    C --> D[Scan WAL segments newer than manifest checkpoint LSN]
    D --> E{Record checksum valid?}
    E -- no --> F[Truncate at first invalid record, stop replay]
    E -- yes --> G[Apply record to in-memory memtable + indexes]
    G --> D
    F --> H[Engine ready, resume normal operation]
    D -- no more segments --> H
```

Recovery is deterministic and idempotent: replaying the same WAL tail twice
produces the same state because records are keyed by `(_id, commit timestamp)`
and application is a last-write-wins-by-timestamp upsert into the memtable.

## 9. CDC Event Lifecycle

```mermaid
flowchart LR
    Commit[Transaction commits] --> Append[Append change event to durable change log<br/>seq = monotonic LSN]
    Append --> Notify[Notify active subscribers]
    Notify --> Deliver[Deliver event to each subscriber stream]
    Deliver --> Ack[Consumer checkpoints last processed seq]
    Append -. retained for replay window .-> Replay[Replay from checkpoint on reconnect]
    Replay --> Deliver
```

Full detail, including backpressure and at-least-once semantics, in
`CDC_AND_REPLICATION.md`.

## 10. Replication Architecture

```mermaid
flowchart TB
    subgraph Primary Node
        PW[WAL writer]
        PR[Replication Sender]
    end
    subgraph Replica Node
        RR[Replication Receiver]
        RW[WAL applier]
        RS[Local storage]
    end
    PW --> PR
    PR -- gRPC stream: WAL records from replica's last acked LSN --> RR
    RR --> RW
    RW --> RS
    RS -- periodic ack of applied LSN --> PR
```

Primary-to-replica replication ships WAL records (physical replication), not
logical CDC events — see ADR-0006 for why these are kept as two distinct
mechanisms. Full detail in `CDC_AND_REPLICATION.md`.

## 11. Offline Synchronization

A local/embedded Veyra instance (e.g., on a mobile device) operates fully
offline, accumulating writes in its own WAL. When connectivity is available, it
synchronizes with a central instance via a CDC-based exchange in both
directions, using version vectors to detect concurrent edits and a default
deterministic conflict resolver (HLC timestamp, then node ID, as tiebreak).
Full detail, including the conflict model and its limits, in
`CDC_AND_REPLICATION.md` §Offline Synchronization.

## 12. Cloud Provisioning Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Pending: user submits create-instance request
    Pending --> Provisioning: provisioning service accepts job
    Provisioning --> Running: node(s) healthy, credentials issued
    Provisioning --> Failed: deployment or health-check error
    Failed --> Provisioning: retry (bounded attempts)
    Running --> Stopped: user stops instance
    Stopped --> Running: user starts instance
    Running --> Deleting: user deletes instance
    Stopped --> Deleting: user deletes instance
    Deleting --> [*]: resources released, metadata archived
```

Full detail in `CLOUD_PLATFORM_DESIGN.md`.

## 13. Client Connection Lifecycle

```mermaid
sequenceDiagram
    participant SDK
    participant DNS as Endpoint resolution
    participant Node as veyra-server
    participant Auth as auth

    SDK->>SDK: parse veyra:// URL (host, port, db, params)
    SDK->>DNS: resolve cluster endpoint (cloud: control-plane-issued host)
    SDK->>Node: open TLS connection
    SDK->>Node: Hello/Handshake (protocol version, client info)
    Node->>Node: negotiate protocol version
    SDK->>Auth: Authenticate (credentials or API key)
    Auth-->>SDK: session token / failure
    SDK->>Node: subsequent requests carry session token
    Node-->>SDK: responses / streamed cursors
    SDK->>Node: Close (graceful) or connection drop
    Node->>Node: release session resources, cancel in-flight server-side contexts
```

## 14. Deployment Topologies (preview — full detail in `DEPLOYMENT_AND_SECURITY.md`)

- **Local**: one `veyra-server` process, one data directory, loopback TCP/Unix
  socket.
- **Self-hosted**: `docker-compose.yml` running one primary and N replicas,
  operator-managed TLS certs and backups, Prometheus/Grafana sidecar containers.
- **Cloud**: `veyra-cloud` control plane (itself deployed on AWS, e.g.
  ECS/Fargate) provisions per-tenant `veyra-server` containers/instances, each
  with its own EBS-backed volume, behind a TLS-terminating network endpoint.

## 15. Why a Modular Monolith (summary; full reasoning in ADR-0003)

All engine, server, and control-plane code ships as a small number of Go
binaries with enforced internal package boundaries (§3), not as independently
deployed microservices. This keeps operational complexity low while the core
database semantics are still being proven out, while leaving a clean seam
(`controlplane`/`provisioning` talk to `server` only over gRPC) to extract the
control plane into its own deployable unit later without a rewrite.
