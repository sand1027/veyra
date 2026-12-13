# Veyra — Implementation Roadmap

Status: Draft v1

This roadmap sequences implementation so the database engine is proven before
cloud/dashboard work begins (Stage D/E rule in the project brief: "Do not
skip ahead to cloud features before the underlying database engine works").
Each milestone is independently testable and ends with a verification step,
not just "code written."

## 0. Scope Tiers

- **MVP**: required for a usable local/self-hosted single-primary database
  with the features in `PRODUCT_SPEC.md` §5.
- **Advanced**: multi-document transactions, replication, CDC, cloud
  platform — still in scope for this project, built after MVP engine
  milestones.
- **Future**: explicitly deferred items already called out per-document
  (automatic failover, CRDTs, serializable isolation, sharding, billing
  charge collection, non-Go SDKs) — tracked here only as a list, not
  scheduled.

## 1. Milestones

### M0 — Repository Scaffolding and CI
- **Scope**: monorepo skeleton (§3 below), Go module setup, `golangci-lint`,
  `go test -race` in CI, `internal/observability` base (structured logging,
  Prometheus registry, OTel tracer provider wiring with no-op exporters by
  default).
- **Dependencies**: none.
- **Components**: `cmd/*` stub binaries, `internal/observability`, CI
  workflow (GitHub Actions).
- **Deliverables**: buildable, lintable, empty-but-structured repo; CI green
  on an empty test suite.
- **Acceptance criteria**: `go build ./...`, `go vet ./...`,
  `golangci-lint run`, `go test -race ./...` all pass in CI on every PR.
- **Tests**: a trivial smoke test per stub binary.
- **Performance validation**: n/a.
- **Completion condition**: CI pipeline green on `main`.

### M1 — WAL and Crash Recovery Primitive
- **Scope**: `engine/wal` append/fsync/segment rotation/checksum/replay, per
  `STORAGE_ENGINE_DESIGN.md` §2.
- **Dependencies**: M0.
- **Components**: `engine/wal`.
- **Deliverables**: WAL writer, reader/replayer, segment rotation.
- **Acceptance criteria**: append → crash (simulated process kill) → reopen
  → replay reproduces exactly the appended records up to the last
  checksum-valid one; a deliberately truncated/corrupted tail record is
  discarded, not applied.
- **Tests**: unit tests for checksum validation and torn-write detection;
  a crash-recovery test that kills the process mid-write (via a fork/exec
  harness) and verifies replay correctness.
- **Performance validation**: sequential append throughput benchmark
  (`benchmarks/wal`), published per `PRODUCT_SPEC.md` §8 methodology once
  measured — no number claimed before this milestone runs.
- **Completion condition**: crash-recovery test passes under `-race`
  repeatedly (e.g. 100 iterations) with no flake.

### M2 — Memtable + SSTable + Manifest + Flush
- **Scope**: `engine/memtable` (skip list), `engine/sstable` (writer/reader,
  block index, footer), manifest (`STORAGE_ENGINE_DESIGN.md` §5), flush
  path.
- **Dependencies**: M1.
- **Components**: `engine/memtable`, `engine/sstable`, `engine/storage`
  (manifest + flush orchestration).
- **Deliverables**: `Put`/`Get`/`Delete`/`Scan` through memtable, flush to
  SSTable, manifest tracking, recovery across the manifest + WAL tail
  (`STORAGE_ENGINE_DESIGN.md` §11).
- **Acceptance criteria**: data written, flushed, process restarted, data
  still readable, reads correctly merge memtable + SSTable + tombstone
  visibility.
- **Tests**: unit tests per package; integration test covering
  write→flush→restart→read; property-based test (`testing/quick` or a
  property-testing library) for sorted-order and MVCC-visibility invariants
  across random operation sequences.
- **Performance validation**: point-read and sequential-write benchmarks
  (cold vs warm).
- **Completion condition**: integration + property tests pass under
  `-race`.

### M3 — Compaction, Bloom Filters, Block Cache
- **Scope**: leveled compaction, tombstone GC rules, bloom filters per
  SSTable, LRU block cache (`STORAGE_ENGINE_DESIGN.md` §6–§8).
- **Dependencies**: M2.
- **Components**: `engine/compaction`, bloom filter + block cache additions
  to `engine/sstable`/`engine/storage`.
- **Deliverables**: background compaction workers, bloom-filter-skipped
  lookups, cached block reads.
- **Acceptance criteria**: a workload that writes >> memtable size produces
  multiple levels, compaction reduces file count/overlap over time,
  tombstones are eventually physically removed once safe
  (`STORAGE_ENGINE_DESIGN.md` §8.2), bloom filter false-positive rate stays
  near target under test.
- **Tests**: compaction correctness test (post-compaction read results
  identical to pre-compaction), tombstone-GC-safety test, bloom filter FP
  rate test, block cache hit-rate test.
- **Performance validation**: random-write and range-scan benchmarks before
  vs after compaction; write amplification measurement.
- **Completion condition**: no data loss/incorrect read across randomized
  compaction stress test (`-race`, repeated runs).

### M4 — Document Model, Server Shell, Basic CRUD
- **Scope**: versioned document serialization (`PRODUCT_SPEC.md` §4.1),
  `internal/protocol` gRPC definitions (§1 of `API_AND_SDK_SPEC.md`),
  `internal/server` connection/session handling, `InsertOne`/`FindOne` by
  `_id`/`DeleteOne` end-to-end.
- **Dependencies**: M3.
- **Components**: `internal/protocol`, `internal/server`, document codec in
  `engine/storage`.
- **Deliverables**: a running `veyra-server` a client can connect to and
  perform basic CRUD against over gRPC.
- **Acceptance criteria**: SDK (minimal client stub) can InsertOne then
  FindOne the same document across a process restart.
- **Tests**: integration test spinning up a real server process/listener;
  wire-format round-trip tests for the document codec.
- **Performance validation**: none new (covered by M1-M3 benchmarks at the
  storage layer; this milestone adds serialization overhead measurement).
- **Completion condition**: end-to-end integration test passes.

### M5 — Query Engine (Filter, Collection Scan, Sort/Limit/Skip/Projection)
- **Scope**: `engine/query` per `QUERY_ENGINE_DESIGN.md` §2–§7 (minus index
  selection, which needs M6), `Find`/`EXPLAIN` RPCs.
- **Dependencies**: M4.
- **Components**: `engine/query`, `internal/server` RPC wiring.
- **Deliverables**: full filter grammar, collection-scan-based execution,
  cursor pagination, `EXPLAIN` (collection-scan-only plans).
- **Acceptance criteria**: query correctness test suite covering every
  operator in `PRODUCT_SPEC.md` §4.4 against hand-verified expected results.
- **Tests**: query correctness tests (table-driven, one case per operator
  and combination), cancellation test (context deadline mid-scan releases
  resources).
- **Performance validation**: full collection scan benchmark at several
  collection sizes.
- **Completion condition**: correctness suite green; cancellation test
  proves no leaked goroutines/snapshots (checked via goroutine-leak
  detector in tests).

### M6 — Indexing and Index-Aware Planning
- **Scope**: `engine/indexing` per `INDEXING_AND_AGGREGATION.md` §1–§8;
  planner index selection (`QUERY_ENGINE_DESIGN.md` §6).
- **Dependencies**: M5.
- **Components**: `engine/indexing`, planner updates in `engine/query`.
- **Deliverables**: create/drop/list index RPCs, secondary/unique/compound
  indexes, index-aware `EXPLAIN`.
- **Acceptance criteria**: a query with a matching index reports an index
  scan in `EXPLAIN` and examines materially fewer documents than a
  collection scan on the same data; unique index violation rejected at
  write time and at concurrent-insert race (§1.3 of the indexing doc).
- **Tests**: index consistency tests (crash during index maintenance
  leaves index consistent with data, per the same-WAL-transaction
  guarantee), concurrent unique-insert race test, index rebuild test.
- **Performance validation**: indexed point/range query benchmark vs
  collection scan baseline from M5, documenting the improvement.
- **Completion condition**: index consistency test passes under `-race`
  with injected crash points.

### M7 — Aggregation Pipeline
- **Scope**: `engine/aggregation` per `INDEXING_AND_AGGREGATION.md` §9,
  `Aggregate` RPC, `$match` pushdown reusing M6's planner.
- **Dependencies**: M6.
- **Components**: `engine/aggregation`.
- **Deliverables**: all MVP stages (`$match`, `$group`, `$project`, `$sort`,
  `$limit`, `$skip`, `$count`, accumulators, `$unwind`), spill-to-disk for
  `$group`/`$sort` under memory pressure.
- **Acceptance criteria**: correctness suite per stage and common
  multi-stage pipelines; spill triggers correctly under a constrained
  memory budget in test and still produces correct results.
- **Tests**: stage-by-stage correctness tests, spill-path correctness test
  (small memory budget forcing spill, result compared to no-spill
  execution on the same data).
- **Performance validation**: aggregation throughput benchmark, with and
  without spill.
- **Completion condition**: correctness suite green including spill path.

### M8 — Transactions (MVCC, OCC, Multi-Document)
- **Scope**: `engine/transaction` per `TRANSACTIONS_AND_CONCURRENCY.md`,
  HLC implementation, `BeginTransaction`/`CommitTransaction`/
  `AbortTransaction` RPCs, SDK `WithTransaction`.
- **Dependencies**: M7 (built after the read paths it must remain
  consistent with are stable).
- **Components**: `engine/transaction`, HLC utility (likely
  `internal/clock` or within `engine/transaction`).
- **Deliverables**: snapshot-isolated reads, OCC commit validation, bounded
  transaction size/duration enforcement, retryable conflict errors.
- **Acceptance criteria**: concurrent-write conflict test demonstrates OCC
  correctly aborts exactly the conflicting transaction(s); snapshot
  isolation verified (a transaction's reads are unaffected by a
  concurrently committing transaction); write-skew anomaly is
  reproducible in a test and documented as expected/known (not a bug),
  matching §3.3's explicit guarantee.
- **Tests**: concurrent-write stress test (`-race`), snapshot isolation
  test, bounded-size/duration enforcement test, crash-during-commit
  recovery test (verifies §3.9's all-or-nothing recovery).
- **Performance validation**: transaction throughput under contention
  (varying conflict rate) benchmark.
- **Completion condition**: all transaction tests pass under `-race`; no
  false-positive conflict aborts in the no-contention control case.

### M9 — CDC (Change Streams)
- **Scope**: `engine/cdc` per `CDC_AND_REPLICATION.md` §1–§8, `Watch` RPC.
- **Dependencies**: M8 (events must carry transaction commit timestamps).
- **Components**: `engine/cdc`.
- **Deliverables**: durable change log, checkpointed subscriptions, replay,
  backpressure handling, filtering.
- **Acceptance criteria**: every committed mutation produces exactly one
  event; replay from a checkpoint reproduces events deterministically;
  `CodeCheckpointTooOld` returned correctly once retention elapses; slow
  consumer triggers backpressure pause then disconnect per
  `CDC_AND_REPLICATION.md` §8, not unbounded memory growth.
- **Tests**: CDC replay test, at-least-once/duplicate-handling test
  (simulated consumer disconnect mid-stream), backpressure test with a
  deliberately slow consumer and memory-growth assertion.
- **Performance validation**: CDC throughput benchmark (events/sec,
  commit-to-delivery latency distribution).
- **Completion condition**: replay and backpressure tests pass
  deterministically.

### M10 — Replication (Primary → Replica)
- **Scope**: `engine/replication` per `CDC_AND_REPLICATION.md` §9,
  `ReplicationStream` RPC, `veyra-cli promote`.
- **Dependencies**: M9 (reuses WAL-apply and LSN tracking proven by now;
  independent of CDC's own log but easier to validate once CDC's
  LSN-based tooling exists).
- **Components**: `engine/replication`.
- **Deliverables**: replica bootstrap (full snapshot transfer), WAL
  streaming, reconnect/catch-up, replica health reporting, manual
  promotion.
- **Acceptance criteria**: replica converges to identical state as primary
  under concurrent writes; replica disconnect-then-reconnect within
  retention window resumes without full resync; disconnect beyond
  retention triggers full resync correctly; promoted replica accepts
  writes.
- **Tests**: replication convergence test, reconnect/gap-recovery test
  (both within and beyond retention), network-partition simulation test
  (replica loses connectivity mid-stream, recovers).
- **Performance validation**: replication throughput and steady-state lag
  benchmark.
- **Completion condition**: convergence and gap-recovery tests pass
  repeatedly without flake.

### M11 — Go SDK Hardening and Versioning
- **Scope**: finalize `sdk/go` public API surface per
  `API_AND_SDK_SPEC.md` §7, protocol version negotiation (§9), documented
  error codes (§10).
- **Dependencies**: M10 (SDK surface should reflect the full feature set).
- **Components**: `sdk/go`.
- **Deliverables**: idiomatic, documented (godoc), semver-tagged SDK module.
- **Acceptance criteria**: SDK usage examples in `API_AND_SDK_SPEC.md` §7
  compile and run against a live server in CI (treated as executable
  documentation, not just prose).
- **Tests**: SDK integration test suite covering every public method
  against a real server; a version-skew test (server N vs SDK N-1 protocol
  minor version) per §9's compatibility guarantee.
- **Performance validation**: none new.
- **Completion condition**: SDK example tests and version-skew test pass in
  CI.

### M12 — Security and Backup/Restore
- **Scope**: `internal/auth` (RBAC, credential storage/rotation), TLS
  wiring for data-plane/node-to-node, `internal/backup` per
  `DEPLOYMENT_AND_SECURITY.md` §12.
- **Dependencies**: M11.
- **Components**: `internal/auth`, `internal/backup`.
- **Deliverables**: authenticated, TLS-capable server; backup
  create/verify/restore CLI and API; scripted restore drill.
- **Acceptance criteria**: unauthenticated non-loopback connection
  rejected; RBAC-denied operation returns `CodeUnauthorized`; backup →
  verify → restore-into-new-directory → data matches source on a non-trivial
  dataset.
- **Tests**: auth/RBAC test matrix (role × operation), TLS handshake test,
  backup/restore round-trip test, restore-drill script test.
- **Performance validation**: backup creation time vs data size (so backup
  windows are a known, not assumed, quantity).
- **Completion condition**: restore-drill test passes against a
  multi-gigabyte synthetic dataset.

### M13 — Local and Self-Hosted Deployment
- **Scope**: Docker image, `docker-compose.yml`, systemd unit, operator
  documentation, Prometheus/Grafana reference setup.
- **Dependencies**: M12.
- **Components**: `deployments/`, `scripts/`.
- **Deliverables**: `docker compose up` brings up a working primary (+
  optional replicas) with metrics visible in the bundled Grafana dashboard.
- **Acceptance criteria**: a fresh clone + `docker compose up` +
  SDK-connect-and-CRUD succeeds with no manual steps beyond documented
  configuration.
- **Tests**: a CI job that actually runs the compose stack and executes a
  smoke test against it (not just "the YAML is valid").
- **Performance validation**: none new.
- **Completion condition**: compose smoke-test CI job green.

### M14 — Cloud Control Plane (Accounts, Projects, Provisioning via Docker Driver)
- **Scope**: `internal/controlplane`, `internal/provisioning` (Docker
  driver first, per `CLOUD_PLATFORM_DESIGN.md` §3.3), control-plane REST
  API, system-database bootstrapping (§1.1 of the cloud design doc).
- **Dependencies**: M13 (needs a trustworthy deployable `veyra-server` to
  provision).
- **Components**: `internal/controlplane`, `internal/provisioning`,
  `cmd/veyra-cloud`.
- **Deliverables**: account signup/login, org/project CRUD, instance
  provisioning lifecycle (`Pending→Provisioning→Running→Stopped→Deleting`)
  against the Docker driver, credential issuance.
- **Acceptance criteria**: full provisioning lifecycle test creates an
  instance, connects with issued credentials via the real SDK, deletes it,
  confirming resource cleanup.
- **Tests**: control-plane domain model unit tests, provisioning lifecycle
  integration test (including induced failure → retry → eventual
  success/exhausted-retry paths), RBAC test matrix at control-plane scope.
- **Performance validation**: provisioning latency (Pending→Running) under
  the Docker driver.
- **Completion condition**: provisioning lifecycle integration test green,
  including failure/retry paths.

### M15 — Cloud Dashboard (Next.js)
- **Scope**: all pages in `FRONTEND_DESIGN.md` §3, wired to the M14 control
  plane; no page ships with fabricated data.
- **Dependencies**: M14.
- **Components**: `dashboard/nextjs`.
- **Deliverables**: working dashboard covering Overview, Databases,
  Collections, Query Explorer, Indexes, Change Streams, Replication,
  Performance, Security, Backups, Settings.
- **Acceptance criteria**: a manual end-to-end walkthrough (signup → create
  project → provision database → run query in Query Explorer → see it in
  Performance's slow-query/latency view) succeeds using only the UI.
- **Tests**: component tests for shared components (§4 of the frontend
  doc); a Playwright/Cypress end-to-end test covering the walkthrough
  above, run in CI against the M14 control plane + a provisioned Docker
  instance.
- **Performance validation**: none new (frontend is not on the database
  performance-critical path).
- **Completion condition**: end-to-end test green in CI.

### M16 — AWS Provisioning Driver and Production Cloud Deployment
- **Scope**: AWS driver for `internal/provisioning` per
  `CLOUD_PLATFORM_DESIGN.md` §3.3, TLS certificate automation, IP
  allowlisting enforced via security groups, control plane deployed on AWS.
- **Dependencies**: M15.
- **Components**: `internal/provisioning` (AWS driver), `deployments/aws/`.
- **Deliverables**: real external connectivity to a cloud-provisioned
  instance from outside AWS, with TLS and IP allowlisting enforced.
- **Acceptance criteria**: an external client (not inside the AWS VPC)
  connects over TLS to a provisioned instance's public endpoint, is
  rejected when its IP isn't allowlisted and succeeds once it is — verified
  against real AWS resources, not mocked, per the project's explicit
  instruction to verify actual external connectivity before declaring
  cloud hosting operational.
- **Tests**: a manual/scripted verification checklist (external
  connectivity, TLS validity, allowlist enforcement, tenant isolation
  between two provisioned instances) run against a real AWS staging
  environment; this milestone's acceptance is explicitly not satisfied by
  unit/integration tests alone.
- **Performance validation**: provisioning latency and connection setup
  latency against real AWS infrastructure.
- **Completion condition**: verification checklist signed off against a
  real staging deployment.

### M17 — Offline Synchronization
- **Scope**: version vectors, LWW conflict resolution, `ConflictResolver`
  interface, sync protocol over CDC exchange, per
  `CDC_AND_REPLICATION.md` §10.
- **Dependencies**: M16 (built after cloud connectivity exists, since the
  primary use case is edge-to-cloud sync; also valid self-hosted-only, but
  sequenced last among engine features since it's the least proven
  technique here).
- **Components**: new `engine/sync` package (or a subpackage of
  `engine/replication`/`engine/cdc` — finalized at implementation time
  based on actual code-sharing needs).
- **Deliverables**: two local Veyra instances reconcile after a simulated
  offline period, with concurrent edits resolved deterministically.
- **Acceptance criteria**: concurrent-edit test on the same document from
  two offline peers resolves identically regardless of sync order
  (determinism property, not just "a plausible result").
- **Tests**: determinism property test (randomized sync ordering, same
  final state every time), pluggable-resolver test (custom resolver
  overrides default LWW correctly).
- **Performance validation**: sync throughput/latency for a bounded change
  set after a simulated offline period.
- **Completion condition**: determinism property test passes across many
  randomized orderings.

### M18 — Benchmarking Suite, Load Testing, Documentation Pass
- **Scope**: complete `benchmarks/` suite per `PRODUCT_SPEC.md` §8/§10,
  load tests, final pass on all design docs to mark guarantees as
  verified (with linked benchmark reports) vs still aspirational.
- **Dependencies**: all prior milestones.
- **Components**: `benchmarks/`, `tests/load/`, `docs/`.
- **Deliverables**: published benchmark methodology + results (hardware
  spec, dataset sizes, numbers) for every operation listed in
  `PRODUCT_SPEC.md` §10; load test reports for concurrent read/write mix.
- **Acceptance criteria**: every performance number appearing in any design
  doc or dashboard marketing copy traces to a benchmark report in
  `docs/benchmarks/`.
- **Tests**: benchmark reproducibility (same methodology, consistent
  results within noise across repeated runs).
- **Performance validation**: this milestone **is** the performance
  validation step for the whole project.
- **Completion condition**: benchmark reports published and cross-linked
  from `PRODUCT_SPEC.md` §8.

## 2. Dependency Graph

```mermaid
graph TD
    M0 --> M1 --> M2 --> M3 --> M4 --> M5 --> M6 --> M7 --> M8 --> M9 --> M10 --> M11 --> M12 --> M13 --> M14 --> M15 --> M16 --> M17 --> M18
```

The roadmap is intentionally linear: each milestone's acceptance criteria
assume the prior ones are genuinely done, per the project's "no disconnected
or superficial implementations" goal. Parallelization is possible within a
milestone (e.g. SSTable writer and reader in M2 can be built concurrently by
different contributors) but milestones themselves are not parallelized
across the engine→cloud boundary in this roadmap.

## 3. Final Proposed Monorepo Structure

```
veyra/
├── cmd/
│   ├── veyra-server/        # data-plane node binary
│   ├── veyra-cloud/         # control-plane binary
│   └── veyra-cli/           # operator/dev CLI (local admin, backup, promote, migrate)
│
├── internal/
│   ├── engine/
│   │   ├── storage/         # keyspace façade, manifest, flush/compaction orchestration
│   │   ├── wal/
│   │   ├── memtable/
│   │   ├── sstable/
│   │   ├── compaction/
│   │   ├── indexing/
│   │   ├── query/
│   │   ├── aggregation/
│   │   ├── transaction/     # MVCC, HLC, OCC
│   │   ├── cdc/
│   │   ├── replication/
│   │   └── sync/            # offline sync (M17)
│   │
│   ├── server/              # gRPC data-plane service, session/cursor management
│   ├── protocol/            # shared protobuf-generated types, connection URL parsing
│   ├── auth/                # credential storage, RBAC policy engine (shared by server + controlplane)
│   ├── controlplane/        # accounts/orgs/projects/instances domain + REST handlers
│   ├── provisioning/        # Driver interface + docker/aws drivers
│   ├── observability/       # logging, metrics, tracing setup
│   └── backup/              # snapshot/restore/verify
│
├── sdk/
│   └── go/                  # public Go SDK (depends only on internal/protocol + stdlib)
│
├── dashboard/
│   └── nextjs/              # Next.js/React/Tailwind/shadcn dashboard
│
├── docs/
│   ├── adr/
│   └── *.md                 # this document set
│
├── deployments/
│   ├── docker/
│   ├── systemd/
│   ├── grafana/
│   └── aws/
│
├── benchmarks/
├── tests/
│   ├── integration/
│   └── load/
├── scripts/
├── docker-compose.yml
└── README.md
```

Refinements from the initial proposal in the project brief: `engine/sync`
added explicitly (offline sync is architecturally distinct from
`replication`, per `CDC_AND_REPLICATION.md` §11, so it gets its own package
rather than living inside `replication`); `tests/` split into
`integration/` and `load/` to match the testing strategy's distinct tooling
needs; `deployments/` broken out by target (`docker/`, `systemd/`,
`grafana/`, `aws/`) since each has a different owner/lifecycle during
implementation.

## 4. Technical Risks and Mitigations

| Risk | Impact | Mitigation |
|---|---|---|
| LSM compaction correctness bugs causing silent data loss | High | Property-based + randomized stress tests in M3; compaction never deletes a source file until the new manifest state is durably committed (atomic swap, §`STORAGE_ENGINE_DESIGN.md` §9.2). |
| OCC retry storms under high write contention on hot documents | Medium | Benchmarked explicitly in M8; pessimistic-locking mode listed as documented future work if observed in practice. |
| Replica resync storms (many replicas needing full resync simultaneously, e.g. after a long network partition) | Medium | WAL retention window sized generously by default; full-resync path (M10) reuses backup/restore machinery (M12) rather than a separate bespoke path, reducing the amount of new code that can fail under load. |
| Control plane's dependency on its own system database (bootstrapping risk, ADR-0008) | Medium | System database provisioned/monitored outside the self-service path (§1.1 of `CLOUD_PLATFORM_DESIGN.md`); disaster-recovery runbook explicitly covers this case (`DEPLOYMENT_AND_SECURITY.md` §14). |
| AWS driver complexity delaying M16 | Medium | Docker driver (M14) de-risks the provisioning *domain model* independently of AWS specifics; AWS driver only has to satisfy the same `Driver` interface already tested against Docker. |
| Scope creep into SQL/sharding/multi-region before the single-node engine is solid | High | Explicit out-of-scope list in `PRODUCT_SPEC.md` §11; linear milestone dependency graph (§2) structurally prevents starting cloud/advanced work before engine milestones complete. |
| Dashboard shipping fabricated metrics under deadline pressure | Medium | Explicit engineering standard (#2) and M15 acceptance criteria requiring every number traces to a real API call; end-to-end test in M15 exercises real data, not fixtures that could mask a fallback-to-fake-data code path. |
| Benchmark numbers published without real measurement (scope creep into "claims") | Medium | M18 is the only milestone authorized to produce numbers cited elsewhere in the docs; earlier docs explicitly label targets as targets, not results, per `PRODUCT_SPEC.md` §8. |

## 5. Milestone Acceptance Criteria Summary Table

| Milestone | Primary Verification |
|---|---|
| M0 | CI green |
| M1 | Crash-recovery replay test |
| M2 | Write/flush/restart/read integration test |
| M3 | Compaction correctness + tombstone-GC-safety stress test |
| M4 | End-to-end CRUD integration test |
| M5 | Query correctness suite + cancellation test |
| M6 | Index consistency test under injected crash points |
| M7 | Aggregation correctness suite incl. spill path |
| M8 | Concurrent-write OCC + snapshot isolation tests |
| M9 | CDC replay + backpressure tests |
| M10 | Replication convergence + gap-recovery tests |
| M11 | SDK example tests + version-skew test |
| M12 | Restore-drill test against multi-GB dataset |
| M13 | Compose smoke-test CI job |
| M14 | Provisioning lifecycle integration test incl. failure/retry |
| M15 | End-to-end dashboard walkthrough test |
| M16 | Real-AWS external connectivity/TLS/allowlist verification checklist |
| M17 | Sync determinism property test |
| M18 | Published, reproducible benchmark reports |
