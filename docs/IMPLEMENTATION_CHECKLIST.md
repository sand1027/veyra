# Veyra — Implementation Checklist

Tracks the 13 engineering-phase milestones against the approved planning
documents. Each item is marked complete only after its code is written,
tested (including `-race` where concurrency is involved), and verified
running — not when a stub exists. This checklist is updated at the end of
every milestone; see each milestone's entry for what was actually verified
and what remains a known limitation.

Cross-reference: `docs/IMPLEMENTATION_ROADMAP.md` (original planning-phase
roadmap, M0–M18) maps approximately as M0→Milestone 1, M1–M3→Milestone 3,
M4→Milestone 4, M5–M6→Milestones 5–6, M7→Milestone 7, M8→Milestone 8,
M9→Milestone 9, M10→Milestone 10, M11→Milestone 11, M17→Milestone 12,
M13(local-scope subset)→Milestone 13. Cloud milestones (M14–M16) are out of
scope for this engineering-implementation phase per the brief.

## Milestone 1 — Project Foundation ✅ Complete

- [x] Go module (`veyra`), directory skeleton per the roadmap's monorepo
      structure (engine packages deferred to Milestone 2+).
- [x] Environment-driven configuration (`internal/config`), validated,
      no hardcoded credentials.
- [x] Structured logging (`internal/observability/logging`, `log/slog`,
      JSON/text).
- [x] Prometheus metrics registry (`internal/observability/metrics`),
      `/metrics` endpoint.
- [x] OpenTelemetry tracing scaffold (`internal/observability/tracing`,
      no-op by default, stdout exporter for local debugging).
- [x] Application lifecycle + graceful shutdown (`internal/server.App`):
      verified SIGTERM drains and stops the HTTP server within the
      configured timeout, verified port-in-use is reported as a startup
      error, not a silent hang.
- [x] Health (`/healthz`) and readiness (`/readyz`) endpoints, versioned
      JSON contract (`internal/protocol/admin`).
- [x] `cmd/veyra-server` runs standalone (`go run ./cmd/veyra-server`),
      no Docker required.
- [x] `cmd/veyra-cli` skeleton (`version` command).
- [x] Next.js dashboard (JavaScript/JSX, Tailwind, no TypeScript):
      Overview page with a live, polling server-status card sourced from
      a real backend call (`/api/status` → backend `/healthz`,
      `/readyz`, `/version`); unreachable/loading/error states verified
      by killing the backend while the dashboard was running.
- [x] Dockerfiles for both services + `docker-compose.yml`; verified
      with a real `docker compose up --build`: both containers started,
      cross-container DNS resolution (`veyra-server:8080`) worked, the
      dashboard correctly reported `"reachable":true` with live version
      data, a container restart preserved the named data volume, and
      `docker compose down -v` tore down cleanly.
- [x] GitHub Actions CI (`backend`, `frontend`, and a Compose smoke-test
      job).
- [x] Tests: `internal/config` (8 cases), `internal/observability/logging`
      (5), `internal/observability/metrics` (3), `internal/observability/tracing`
      (4), `internal/server` (7, including real listen/serve/shutdown and
      port-conflict cases) — all passing under `go test -race ./...`.
      Frontend: 12 Vitest/Testing Library cases (`StatusBadge`,
      `ServerStatusCard` loading/loaded/unreachable/error states,
      `lib/api.fetchBackend` success/4xx/network-failure/timeout) — all
      passing; `next lint` and `next build` clean.
- [x] `docs/DEVELOPMENT.md` — setup, configuration reference, test
      commands, known limitations.

**Acceptance criteria status**: backend starts/stops cleanly (verified via
test and manual SIGTERM); frontend communicates with backend (verified via
`docker compose` cross-container test and local manual test); configuration
is environment-driven (`internal/config`, no file-based secrets); no
hardcoded credentials anywhere in the codebase (there are none to hardcode
yet — auth arrives in Milestone 9/13).

**Known limitations carried forward**: no persistence (`VEYRA_DATA_DIR`
unused), no auth on the admin API, `/readyz` not yet distinct from
`/healthz` (no subsystems to check), no Docker-native healthcheck command.

## Milestone 2 — Document Model and Serialization ☐ Not started

- [ ] Document type: unique IDs, nested objects/arrays, strings, int64/
      float64, booleans, null.
- [ ] Versioned binary serialization format + reader/writer.
- [ ] Document validation.
- [ ] Tests: round-trip, nested structures, large documents, invalid
      documents, format-version compatibility.

## Milestone 3 — Storage Engine ☐ Not started

- [ ] WAL (append, fsync, segment rotation, checksum, replay).
- [ ] Memtable (concurrent skip list).
- [ ] SSTable (writer/reader, block format, block index, bloom filter).
- [ ] Manifest (atomic metadata updates, `CURRENT` pointer).
- [ ] Flush, leveled compaction, tombstone handling.
- [ ] Crash recovery from WAL + manifest.
- [ ] Format versioning on every persistent structure.
- [ ] Tests: crash-during-write recovery, corrupted-file handling,
      concurrent read/write (`-race`), compaction correctness, tombstone
      GC safety, WAL truncation/recovery.
- [ ] Benchmarks: sequential/random writes, point reads, range scans.

**Gate**: do not proceed to Milestone 4 until storage correctness is
demonstrated per the tests above, per the brief's explicit instruction.

## Milestone 4 — CRUD Operations ☐ Not started

- [ ] InsertOne/InsertMany/Find/FindOne/UpdateOne/UpdateMany/DeleteOne/
      DeleteMany/ReplaceOne/BulkWrite, all backed by the real storage
      engine (no in-memory-only shortcut).
- [ ] Collection creation/deletion, `_id` generation and uniqueness.
- [ ] Input validation, structured errors, context cancellation, batch
      processing.
- [ ] Tests covering every operation against the real engine.

## Milestone 5 — Query Engine ☐ Not started

- [ ] Query API/validation/parser/logical plan/planner/physical
      operators/executor/EXPLAIN, per `docs/QUERY_ENGINE_DESIGN.md`.
- [ ] All comparison/logical operators, nested fields, array matching,
      sort/projection/limit/skip, cursor pagination.
- [ ] Query cancellation, memory limits.
- [ ] Tests: correctness against independently computed expected
      results for every operator and combination.

## Milestone 6 — Indexing Engine ☐ Not started

- [ ] Primary/secondary/unique/compound indexes, persistent metadata,
      rebuild, consistency verification, statistics.
- [ ] Planner uses real index selection (collection scan vs index scan)
      based on actually registered indexes.
- [ ] Tests: indexed-query results compared against collection-scan
      results on the same data; crash-during-index-maintenance
      consistency; concurrent unique-insert race.
- [ ] Benchmarks at progressively larger dataset sizes.

## Milestone 7 — Aggregation Engine ☐ Not started

- [ ] Composable pipeline framework; `$match`/`$group`/`$project`/
      `$sort`/`$limit`/`$skip`/`$count`/`$sum`/`$avg`/`$min`/`$max`/
      `$unwind`.
- [ ] `$match` pushdown into the query engine's index selection.
- [ ] Memory limits with spill-to-disk.
- [ ] Tests: every operator independently and in representative
      multi-stage pipelines.

## Milestone 8 — Transaction and Concurrency Engine ☐ Not started

- [ ] Atomic writes/batches, multi-document transactions, MVCC/HLC,
      snapshot isolation, OCC commit validation, bounded size/duration.
- [ ] WAL integration: all-or-nothing commit/rollback, recovery of
      incomplete transactions.
- [ ] Tests: concurrent-write conflict correctness (`-race`), snapshot
      isolation verification, crash-during-commit recovery.
- [ ] Documented guarantees limited to what's implemented (snapshot
      isolation, not serializability) — no overstatement.

## Milestone 9 — Database Server and Protocol ☐ Not started

- [ ] Versioned gRPC data-plane protocol (`internal/protocol`), per
      `docs/API_AND_SDK_SPEC.md`.
- [ ] Connection lifecycle, authentication, request validation,
      timeouts, connection limits.
- [ ] Go SDK (`sdk/go`): Connect/Disconnect/Database/Collection/CRUD/
      index/aggregation/transaction methods, all context-aware, talking
      to the real server over the real protocol (no in-process shortcut).
- [ ] Tests: SDK integration tests against a live server process.

## Milestone 10 — CDC Engine ☐ Not started

- [ ] WAL-derived change events (INSERT/UPDATE/DELETE/REPLACE), durable
      offsets, ordering, checkpoints, replay, filtering, backpressure.
- [ ] Guarantee: only committed mutations are published.
- [ ] Tests: replay correctness, duplicate/at-least-once handling,
      backpressure under a deliberately slow consumer.

## Milestone 11 — Replication ☐ Not started

- [ ] Primary-to-replica: registration, initial sync, incremental WAL
      streaming, acknowledgements, checkpoints, reconnect, gap recovery,
      health, lag reporting.
- [ ] Tests: replica disconnect/reconnect, primary restart, replica
      restart, duplicate-event handling, network interruption, recovery
      from a missing position (within and beyond retention).

## Milestone 12 — Local-First Synchronization ☐ Not started

- [ ] Local persistence/offline writes/change tracking/sync queue,
      version vectors, deterministic conflict resolution (documented),
      idempotent sync, sync status.
- [ ] Explicit distinction maintained between replication (Milestone 11)
      and multi-writer sync (this milestone).
- [ ] Tests: concurrent offline edits + reconnection, determinism across
      randomized sync ordering.

## Milestone 13 — Administrative API ☐ Not started

- [ ] Database/collection management, server health, storage/index/
      query/connection statistics, CDC/replication status, config
      inspection — for the locally running instance only (no remote
      cloud provisioning).
- [ ] Authorization on administrative operations.
- [ ] Dashboard: Query Explorer, Index Management, Aggregation Explorer,
      Change Streams, Replication, Performance, Settings/Security pages
      — each enabled only once its backing milestone's API exists.

## Frontend Pages by Milestone (tracking, not a separate checklist)

| Dashboard page | Unlocked by |
|---|---|
| Overview (server status) | Milestone 1 ✅ |
| Overview (storage/ops/connections/events) | Milestones 3–4, 10 |
| Collections / Document Explorer | Milestone 4 |
| Query Explorer | Milestone 5 |
| Indexes | Milestone 6 |
| Aggregation Explorer | Milestone 7 |
| Change Streams | Milestone 10 |
| Replication | Milestone 11 |
| Performance | Milestones 5, 6, 9 (execution/index stats, connection metrics) |
| Security / Settings | Milestones 9, 13 |
