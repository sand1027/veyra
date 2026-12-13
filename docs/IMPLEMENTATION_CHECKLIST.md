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

## Milestone 2 — Document Model and Serialization ✅ Complete

(This entry was completed in an earlier session alongside Milestone
3's WAL — commit `dbeb4eb` — but never marked done here until this
pass; the code, and every item below, has been in place and covered
by the full-repo test suite throughout this document's later
milestones.)

- [x] Document type (`internal/engine/document`): `Value` (null/bool/
      int64/float64/string/array/object, keeping int64 and float64
      distinct rather than collapsing to one numeric type), `Object`
      (ordered fields, key validation — rejects empty/NUL/`$`-prefixed
      keys so the reserved-operator namespace later milestones rely on
      is enforced from the start), `Document` (requires a string `_id`),
      `ID` (ULID-like, sortable, embeds a timestamp).
- [x] Versioned binary serialization (`codec.go`): `Marshal`/
      `Unmarshal`, `MarshalDocument`/`UnmarshalDocument`, a format
      version byte for future evolution, fuzz-tested
      (`codec_fuzz_test.go`) for decode-side panics/crashes on
      arbitrary input, not just valid round-trips.
- [x] Document validation: key rules (`Object.ValidateKey`), depth
      limits (`checkDepth`), `_id` presence/type.
- [x] `FromGo`/`ToGo`/`FromGoDocument`/`ToGoDocument` (`convert.go`):
      the bridge every later milestone's map-based CRUD API
      (`engine/collection`, the gRPC server's loose conversions,
      `sdk/go`) builds on.
- **Tests**: round-trip (`codec_test.go`), nested structures/arrays
  (`document_test.go`, `object_test.go`), ID ordering/parsing
  (`id_test.go`), value-kind edge cases (`value_test.go`), Go-value
  conversion (`convert_test.go`), and a Go fuzz target for the decoder.
  All green under `go test -race`, exercised continuously by every
  later milestone's own tests building on this package.

## Milestone 3 — Storage Engine ✅ Complete (benchmarks pending)

- [x] WAL (`internal/engine/wal`): append, fsync-per-commit, segment
      rotation, CRC32C per record, replay with torn-tail truncation on
      reopen.
- [x] Memtable (`internal/engine/memtable`): skip list keyed by (key
      asc, sequence desc), `RWMutex`-guarded (documented deviation from
      the design doc's lock-free aspiration — see the package doc
      comment).
- [x] SSTable (`internal/engine/sstable`): writer/reader, 4 KiB data
      blocks with per-block CRC32C, index block, Bloom filter
      (from-scratch, double-hashing), whole-file footer checksum, LRU
      block cache.
- [x] Manifest (`internal/engine/storage/manifest.go`): checksummed
      append-only edit log, `CURRENT` pointer updated via
      write-temp-then-rename (atomic), size-bounded rewrite/compaction
      of the edit log itself.
- [x] Flush (background goroutine per flush, with backpressure via
      `sync.Cond` once both the active and one in-flight immutable
      memtable are full) and compaction (full-merge of all live tables
      once a count threshold is hit — **documented simplification**:
      not true multi-level leveled compaction yet; see
      `compaction.go`'s doc comment and `STORAGE_ENGINE_DESIGN.md`'s
      ADR-0001 revisit criteria).
- [x] Tombstones: recorded as versioned delete markers; physically
      dropped during full-merge compaction (safe at this milestone
      because no concurrent MVCC snapshot reader exists yet — revisit
      when Milestone 8 adds snapshot reads that might span a
      compaction).
- [x] Crash recovery: manifest replay → open referenced SSTables →
      replay only WAL records newer than the manifest's checkpoint.
- [x] Format versioning: WAL segment header, SSTable footer, and
      manifest file each carry their own version byte.
- [x] Checksums: CRC32C per WAL record, per SSTable data block (checked
      on every read, not just at open), and whole-file for the SSTable
      footer and manifest edits.
- [x] Concurrency: `Storage` is `RWMutex`-guarded; writes serialize,
      reads run concurrently; flush/compaction only take the exclusive
      lock for their brief metadata-commit step, not for the actual
      merge/flush I/O.

**Tests** (all passing under `go test -race`, including repeated-fresh-run
flake checks — 25/25 clean after the fix below):
- `internal/engine/wal`: round-trip, segment rotation, checksum
  corruption detection, torn-tail truncation + continued use,
  concurrent-append LSN uniqueness, and a **real OS-level crash test**
  (`crash_test.go`: execs the test binary as a subprocess, SIGKILLs it
  mid-write, verifies recovery in the parent process).
- `internal/engine/memtable`: ordering, snapshot (`GetAtOrBelow`)
  visibility, concurrent put/get under `-race`, and a randomized
  model-based property test (`TestMemtable_RandomizedModelCheck`)
  checking 5,000 random operations against a reference map.
- `internal/engine/sstable`: round-trip, out-of-order-write rejection,
  multi-block iteration, whole-file corruption detection, per-block
  corruption detection, Bloom filter false-negative/false-positive-rate
  checks, block cache hit/eviction behavior.
- `internal/engine/storage`: basic CRUD, flush-then-read, clean-restart
  recovery (both from-SSTable and from-unflushed-WAL paths), compaction
  correctness (including tombstone collapse), concurrent read/write
  under `-race`, corrupted-SSTable detection at `Open`, corrupted-WAL-tail
  recovery, and a **real OS-level crash test** through the full
  `Storage` API (not just the WAL layer in isolation).
- `internal/engine/document`'s codec also has a native Go fuzz target
  (`FuzzUnmarshal`), run for 30s (10.7M executions, zero panics) as part
  of this milestone's verification, since the storage layer's recovery
  path depends on that codec never panicking on malformed bytes.

**A real bug found and fixed during testing** (documented here per the
brief's "if an implementation reveals a design flaw, document the
issue" instruction — this was an implementation bug, not a fundamental
architecture change, so no ADR was needed): the first version of
compaction re-numbered each surviving key's sequence number with a
fresh local counter on every compaction pass. This silently broke
cross-generation recency comparison — a key's version from an earlier
compaction (small renumbered sequence) could incorrectly "win" over a
genuinely newer, not-yet-compacted version (large real WAL-LSN-derived
sequence) the *next* time compaction ran. It surfaced as a real,
intermittent (~1-in-8 runs) test failure under `-race`, not a
hypothetical. Root-caused via repeated fresh test runs (`-count=1`) and
fixed by (1) always preserving a surviving version's *original*
sequence number through any number of compactions instead of
re-numbering, and (2) removing `Storage.Get`'s unsafe assumption that
"the last table in the slice is the newest" (a related issue: a
compaction's output can be assigned a smaller file ID than a table a
concurrent flush added that it didn't include) — `Get` now compares
actual sequence numbers across every source that has the key, never
infers recency from table position. 25/25 fresh test runs passed after
the fix; 0/15 passed reliably before it.

**Benchmarks**: not yet run — tracked as the remaining open item for
this milestone (sequential/random writes, point reads, range scans,
per `docs/PRODUCT_SPEC.md` §8/§10 methodology). No performance numbers
are claimed anywhere until they exist.

**Known limitations carried forward**:
- Compaction is single-level full-merge, not leveled (see above).
- No background retry if a flush/compaction fails
  (`Storage.LastBackgroundError` surfaces it; recovery is "restart the
  process," which replays the WAL fresh).
- `Scanner` (full/range scan) does not yet pin SSTable readers against
  a concurrent compaction closing them mid-scan; safe for the
  short-lived scans used in tests and this milestone, documented as a
  follow-up for when the query engine (Milestone 5) needs long-lived
  cursors.
- Memtable concurrency uses a plain `RWMutex`, not the lock-free
  atomic-pointer design `STORAGE_ENGINE_DESIGN.md` describes
  aspirationally (see that package's doc comment).

**Gate satisfied**: storage correctness demonstrated per the tests
above, including two real crash tests and a real concurrency bug found
and fixed — proceeding to Milestone 4.

## Milestone 4 — CRUD Operations ✅ Complete

- [x] `internal/engine/collection`: a keyspace-encoding layer
      (`varint(len(name)) | name | ...`, documented in `keys.go`) on top
      of `engine/storage`'s raw byte keyspace, giving each collection
      (and the collection catalog itself) a contiguous, prefix-scannable
      region without needing a separate numeric collection ID.
- [x] `InsertOne`/`InsertMany`/`Find`/`FindOne`/`UpdateOne`/`UpdateMany`/
      `DeleteOne`/`DeleteMany`/`ReplaceOne`/`BulkWrite`, all going
      through the real `Storage.Put`/`Get`/`Delete`/`NewScanner` — no
      in-memory-only shortcut; every CRUD test opens a real
      `storage.Storage` against a temp directory.
- [x] Collection creation/deletion/listing, with implicit
      collection-creation on first `InsertOne` (documented as matching
      common document-database convention and the SDK usage already
      specified in `API_AND_SDK_SPEC.md` §7).
- [x] `_id` generation (reuses `document.NewID` from Milestone 2) when
      not supplied, and uniqueness enforcement (`ErrDuplicateKey` via a
      `Get`-before-`Put` check — full OCC/transactional uniqueness
      enforcement under true concurrency is Milestone 8's job; this is
      correct for Milestone 4's single-writer-per-call-path scope).
- [x] A minimal `Filter` (equality-only, dot-path nested fields) and
      `Update` (`$set`/`$unset`, top-level fields only) — explicitly
      documented in both files' doc comments as Milestone 4 placeholders
      that Milestone 5's real query engine supersedes, not something to
      extend in place.
- [x] Context cancellation checked at the start of every public method;
      `BulkWrite`/`InsertMany` also check between operations.
- [x] Ordered vs. unordered batch semantics for `InsertMany` and
      `BulkWrite`, matching `TRANSACTIONS_AND_CONCURRENCY.md` §2's
      "independent per-operation writes, not one all-or-nothing
      transaction" model.

**Tests** (31 cases, all passing under `go test -race`, 10/10 fresh
reruns clean): collection create/list/drop (including that drop
removes every document, not just the catalog entry), implicit
creation, duplicate-key rejection, ordered/unordered
insert-many/bulk-write error handling, equality and nested-path
filtering, update-one-vs-many scoping, `$set`/`$unset` application
(including rejecting `_id` mutation), delete-one-vs-many, replace
preserving `_id` while dropping old fields, and — importantly — a test
that closes and reopens the underlying `Storage` to confirm collection
catalog entries and documents both survive a real restart through this
layer, not just at the raw storage layer tested in Milestone 3.

**Known limitations carried forward**: `Filter`/`Update` are
intentionally minimal (equality-only / top-level-only); `Find` fully
materializes results rather than streaming (acceptable for this
in-process milestone, revisited when Milestone 9's wire protocol needs
real cursors); every `Find`/`Update`/`Delete` is a full collection scan
(no indexes exist until Milestone 6).

## Milestone 5 — Query Engine ✅ Complete

- [x] `internal/engine/query`: structured filter grammar (`M`/`Parse`),
      validation (unknown operators, empty `$and`/`$or`, mixed
      operator/plain keys all rejected), `Expr` AST, `Evaluate`,
      `LogicalPlan`/`Compile`, physical operators
      (`scanOp`/`filterOp`/`sortOp`/`skipOp`/`limitOp`/`projectOp`),
      `plan` (the planner — see below), `Execute`/`Cursor`/`Stats`,
      and `Explain` (with and without `Analyze`).
- [x] Every required operator: `$eq`, `$ne`, `$gt`, `$gte`, `$lt`,
      `$lte`, `$in`, `$nin`, `$and`, `$or`, `$not` (plus implicit AND
      via multiple top-level keys), nested dot-path field access
      (reuses `document.Document.Get` from Milestone 2 directly — no
      separate path-resolution logic to keep in sync), array
      element-match semantics for `$eq`/`$in`/`$nin`, sort
      (ascending/descending, missing-field-sorts-first/last documented
      behavior), projection (inclusion and exclusion, `_id` always
      kept), limit, skip, and cursor-based pagination via
      `ResumeAfterID` (distinct from plain `Skip` — resumes without
      recomputing an offset).
- [x] Planner: always selects `COLLECTION_SCAN` (`AccessPathCollectionScan`)
      since no index exists yet — the planner's access-path decision
      point (`plan` in `planner.go`) is structured as the single hook
      Milestone 6 extends with real index selection, not something that
      needs restructuring later.
- [x] Query cancellation: every physical operator checks `ctx.Err()` on
      each `Next` call; verified with a real mid-iteration cancellation
      test, not just at the start.
- [x] Memory limits: `sortOp` tracks buffered bytes against a
      configurable budget and returns `ErrMemoryLimitExceeded` rather
      than buffering unbounded — **documented simplification**:
      returns an error instead of spilling to disk (spilling is
      `QUERY_ENGINE_DESIGN.md` §13's longer-term plan, not implemented
      here).
- [x] **Integration with the real engine, not just slice fixtures**:
      `internal/engine/collection/scan_source.go` adapts a real,
      prefix-filtered `storage.Scanner` into a `query.DocumentSource`,
      and `Collections.Query`/`Collections.Explain` wire the two
      together — `TestQueryEngine_EndToEnd` runs the full
      storage→collection→query stack against real on-disk data,
      independently verifying both the result set and the execution
      statistics.

**Tests** (83 cases across the two packages, all passing under
`go test -race`, 10/10 fresh reruns clean): every comparison and
logical operator checked against an independently reasoned expected
result (not derived from the implementation) per the project's testing
standard; invalid-filter rejection; nested-field and array-matching
correctness; sort (both directions, including a documented
missing-field tie-break rule); skip/limit; resume-after-ID pagination;
inclusion/exclusion projection; real mid-scan context cancellation;
sort memory-budget enforcement; `EXPLAIN` both with and without
`Analyze`; cursor `Close` idempotency and post-close behavior; a
combined filter+sort+skip+limit+project pipeline checked against a
by-hand-computed expected result; and the end-to-end real-storage
integration test above.

**A design choice worth flagging explicitly**: `internal/engine/query`
never imports `internal/engine/collection` or `internal/engine/storage`
— it only knows about the generic `DocumentSource` interface. This
means the exact same query engine will run unchanged against an index
scan once Milestone 6 adds one; only `collection`'s scan-source
adapter and the planner's access-path hook need to change, matching
`SYSTEM_ARCHITECTURE.md` §3's module-boundary rules.

**Known limitations carried forward**: `$or` branches are not
independently index-planned (no indexes exist yet, so moot for now —
revisit when Milestone 6 lands, per `QUERY_ENGINE_DESIGN.md` §6.3);
memory-limit handling fails clearly rather than spilling to disk;
Milestone 4's `collection.Filter`/`Update` types are intentionally left
as-is (not refactored to route through this query engine) to avoid an
unrequested, destabilizing change to already-tested M4 code — new
code (and the future SDK/dashboard) should prefer `Collections.Query`
over the M4 `Filter` type going forward.

## Milestone 6 — Indexing Engine ✅ Complete

- [x] `internal/engine/indexing`: order-preserving field-value encoding
      (missing < null < bool < number < string, matching
      `docs/INDEXING_AND_AGGREGATION.md` §1.5), compound-key support
      (ascending-only — see "Known limitations" below), a catalog
      (`IndexDef`, `CreateIndex`/`DropIndex`/`ListIndexes`/
      `RebuildIndex`), synchronous write-path maintenance
      (`MaintainOnWrite`), unique-index enforcement, and an index-scan
      `query.DocumentSource` (`NewIndexScanSource`) — all built on the
      same raw storage keyspace as collection data, per
      `docs/STORAGE_ENGINE_DESIGN.md` §1.2, not a separate index store.
- [x] Primary index: already is the collection's `_id`-keyed data
      keyspace from Milestone 4 — nothing new needed here, as designed.
- [x] Secondary, compound, and unique indexes; `CreateIndex` backfills
      from existing documents and marks the index `Building` until
      backfill completes, `Ready` afterward; `ListIndexes`/`GetIndex`
      for introspection; `RebuildIndex` (drop + recreate, a documented
      simplification vs. a shadow-index swap — see the function's doc
      comment).
- [x] Index consistency: every `InsertOne`/`UpdateOne`/`UpdateMany`/
      `DeleteOne`/`DeleteMany`/`ReplaceOne` call in `engine/collection`
      now calls `indexing.MaintainOnWrite` — synchronously, in the same
      call, before the document's own data key is written (so a unique
      violation blocks the write before it takes visible effect; the
      remaining documented gap is a crash in the narrow window between
      that call succeeding and the data-key write, pending Milestone
      8's transaction manager).
- [x] Planner integration: `Collections.Query`/`Collections.Explain`
      (`engine/collection/index.go`) select the Ready index with the
      longest equality-matched field prefix, falling back to
      `COLLECTION_SCAN` when no index helps (including for `$or`/`$not`
      filters, a documented, always-correct simplification per
      `QUERY_ENGINE_DESIGN.md` §6.3) — `internal/engine/query` itself
      still knows nothing about indexes, exactly as Milestone 5
      designed it to allow.

**Tests** (44 new cases across `indexing` and `collection`, all passing
under `go test -race`, repeated fresh-run flake checks clean — 15/15
for `indexing`, included in 5/5 full-repo runs): order-preserving
encoding verified both by targeted cases and a 2,000-sample randomized
property test; cross-type ordering; compound-key ordering; catalog
validation/duplicate rejection/backfill/drop/list/rebuild; maintenance
consistency on insert/update (including a no-op case when the indexed
field doesn't change)/delete; a Building index correctly ignored by
maintenance; **and the explicitly required comparison test**
(`TestIndexedQuery_MatchesCollectionScanResults`) that runs the same
filter with and without an index and asserts byte-for-byte identical
result sets, not just "looks similar."

**Two real bugs found and fixed during this milestone, not glossed
over:**
1. **Unique-index TOCTOU race.** The first version of
   `MaintainOnWrite` checked uniqueness and wrote the index entry as
   two separate `Storage` calls, which is not atomic — a concurrent
   test (`TestUniqueIndex_ConcurrentInsertsOnlyOneSucceeds`) caught two
   racing inserts both passing the uniqueness check, failing 3-in-5
   fresh runs. Fixed with a process-wide mutex serializing the whole
   check-then-write sequence (`maintainMu` in `maintain.go`), with the
   real fix (atomic multi-key commit) deferred to Milestone 8 as
   documented in the code.
2. **Test bug masquerading as a maintenance bug**, caught while
   investigating the fix above:
   `TestMaintainOnWrite_UpdatesEntryWhenIndexedFieldChanges` called
   `MaintainOnWrite` directly without ever writing the document's own
   data key, so `NewIndexScanSource`'s doc-resolution step correctly
   treated the (actually-correct) index entry as stale and skipped it.
   Diagnosed by directly inspecting the raw stored keys/values rather
   than assuming the production code was at fault — the index entry
   was right all along. Fixed the test, not the index logic.

**A real, honest benchmark finding** (`docs/benchmarks/milestone6-indexing.md`):
indexed lookups are correctly selective and measurably faster
(~1.6-2.4x across 100/1,000/10,000-document datasets) but **not**
sublinear, because `engine/storage.Scanner` has no seek-to-key
primitive yet — both a collection scan and an index scan currently
walk the entire engine linearly; the index scan just avoids
unmarshaling/evaluating non-matching documents. Recorded as follow-up
work (give the storage layer a real seek operation) rather than
quietly accepted or hidden.

**Known limitations carried forward**:
- Compound indexes are ascending-only (no per-field sort direction);
  documented as an explicit Milestone 6 scope decision in `keys.go`.
- `RebuildIndex` is drop-then-recreate, not an atomic shadow-index
  swap — the index is briefly unavailable to the planner mid-rebuild.
- Index statistics (`EntryCount`) are a best-effort running counter,
  not reconciled against drift from a crash between an index-entry
  write and its catalog-count update.
- No seek-based range scanning yet (see the benchmark finding above) —
  index scans are correct and somewhat faster, not yet the
  order-of-magnitude win a real index should eventually provide.

## Milestone 7 — Aggregation Engine ✅ Complete

- [x] `internal/engine/aggregation`: a composable `Stage` interface
      (`Open(ctx, query.DocumentSource) (query.DocumentSource, error)`)
      — the exact extensibility shape
      `docs/INDEXING_AND_AGGREGATION.md` §9.2 calls for, reusing
      `query.DocumentSource` (not a parallel iterator type) as the
      concrete integration with Milestone 5's query engine.
- [x] All required stages: `$match` (reuses `query.Parse`/`Evaluate`
      verbatim — the same filter grammar as `Find`), `$project`
      (include/exclude/rename, consistently-one-mode-only, validated
      at compile time), `$sort` (single- or ordered-multi-field),
      `$limit`/`$skip`, `$count`, `$sum`/`$avg`/`$min`/`$max`
      accumulators inside `$group`, `$unwind`.
- [x] `$match` pushdown: `Collections.Aggregate`
      (`engine/collection/aggregate.go`) uses a leading `$match`
      stage's filter to select an index-accelerated source via the
      same `selectSource` Milestone 6 built for `Find` — verified
      end-to-end (`TestAggregate_EndToEnd_WithMatchPushdown` checks
      both the aggregation result *and* that `Explain` reports the
      index was actually used, not just that the answer happened to
      be right).
- [x] Pipeline validation at compile time (`Compile`): unknown stage
      names, unknown accumulators, missing `$group._id`, mixed
      `$project` inclusion/exclusion, and an explicitly-rejected
      ambiguous multi-key `$sort` map (see below) all fail before
      execution starts, with a clear error.
- [x] Memory limits: `$sort` (exact byte tracking, reusing the same
      approach as the query engine's `SortOp`) and `$group`
      (approximate, per-distinct-group accounting) both return
      `ErrMemoryLimitExceeded` rather than growing unbounded —
      **documented simplification**: fails clearly instead of
      spilling to disk, the same trade-off already made and disclosed
      for Milestone 5's query engine.
- [x] Query cancellation: checked in every stage's per-document loop,
      including during `$group`/`$count`/`$sort`'s eager consumption
      inside `Open` (verified by a test that cancels before `Open` is
      even called and confirms it fails immediately, not just on a
      later `Next`).

**Tests** (25 cases in `aggregation`, all passing under
`go test -race`, plus the collection-layer integration test): every
stage tested independently against an independently-reasoned expected
result, representative multi-stage pipelines
(`$match`+`$group`+`$sort`, `$sort`+`$skip`+`$limit`), accumulator
edge cases (`$sum` of the literal `1` acting as a per-group counter,
`$group` with a `nil` key producing one group over everything,
`$avg`/`$min`/`$max` correctness), `$unwind`'s documented
missing/non-array-skips-the-document behavior, and compile-time
validation for every rejected case.

**A real design/consistency bug found and fixed while writing
`$group`'s implementation**: `$sort`'s original design accepted a
plain `map[string]interface{}` for multi-field specs
(`{"a": 1, "b": -1}`), but Go map iteration order is randomized —
silently iterating it would have made multi-field sort precedence
non-deterministic across runs, a correctness bug that would not show
up as a test failure most of the time (exactly the dangerous kind).
Caught during implementation, not by a flaky test this time: fixed by
requiring multi-field sorts to use an ordered list of single-key
documents (`[{"a":1},{"b":-1}]`) and rejecting an ambiguous multi-key
map outright (`TestSortStage_RejectsAmbiguousMultiKeyMap`) rather than
silently accepting non-deterministic input.

**Known limitations carried forward**:
- `$project` cannot drop `"_id"` from aggregation output — reusing
  `engine/document.Document`, which requires a non-empty string `_id`
  (Milestone 2's invariant), was judged not worth relaxing for this
  one feature; documented in `project.go` rather than worked around.
- `$group`'s output `"_id"` is always a string: a non-string group key
  (a number, bool, or null) is stringified for the output document's
  `_id`, for the same `Document` invariant reason. A consumer needing
  the original typed key back must parse the string.
- `$project`/`$group`/`$unwind` expressions are field-references or
  literals only — no computed/arithmetic expressions, exactly the
  scope `INDEXING_AND_AGGREGATION.md` §9.2 documents as MVP.
- `$unwind` only supports a top-level field path, not a dotted one
  (the same constraint `engine/document.Object.With` already has).

## Milestone 8 — Transaction and Concurrency Engine ✅ Complete

This milestone required extending three lower layers before the
transaction manager itself could be built, since Milestone 3's WAL and
SSTable code had only single-key, latest-version-only operations:

- [x] **WAL format v2** (`internal/engine/wal`): added
      `RecordTxnBegin`/`RecordTxnCommit`/`RecordTxnAbort` and a `TxnID`
      field on every record — anticipated by Milestone 3's own doc
      comments, implemented now. `AppendTxn` writes a whole multi-op
      transaction (begin + ops + commit) under one hold of the WAL's
      lock, so no other append can interleave into the middle of it.
      `Replay` is now transaction-aware: a transaction's ops are
      buffered until its `TXN_COMMIT` is seen (then applied with the
      commit record's LSN as their shared seq) or discarded entirely
      if the WAL ends, is torn, or an explicit `TXN_ABORT` appears
      first — verified by dedicated tests including one that forces a
      transaction to straddle a segment-rotation boundary. This is a
      **breaking format change** (`FormatVersion` 1 → 2, not additive)
      — documented in `record.go`, old WAL directories are rejected
      outright rather than silently misread, consistent with
      `STORAGE_ENGINE_DESIGN.md` §10's "explicit migration, never
      silent reinterpretation" rule. All of Milestone 3's original WAL
      tests still pass unchanged against the new format.
- [x] **Storage-layer support** (`internal/engine/storage`):
      `WriteTxn` (atomic multi-key commit built on `wal.AppendTxn`),
      `GetWithSeq` (exposes the seq a value was last written at, for
      OCC), `GetAtSnapshot`/`CurrentSeq` (snapshot-isolated reads bound
      to a fixed seq, verified to survive a flush happening *after*
      the snapshot was taken — the case most likely to silently break
      this). `sstable.Reader` gained the matching `GetAtOrBelow`.
- [x] **Transaction manager** (`internal/engine/transaction`):
      `Manager.Begin` fixes a snapshot at the current seq;
      `Transaction.Get`/`Put`/`Delete` buffer reads/writes in memory
      (read-your-own-writes, nothing touches the WAL until commit);
      `Commit` validates every written key's *current* seq against the
      snapshot (one `GetWithSeq` call per key correctly catches both a
      concurrent update *and* a concurrent delete of that key, since
      `GetWithSeq` reports the real seq of a tombstone too, not just
      "not found") and, if clean, commits everything via one
      `WriteTxn` call; `Abort` just discards the buffer (nothing was
      ever durable, so there is nothing to undo).
- [x] Bounded size (`MaxKeys`, default 1,000 — updating an
      already-written key doesn't count twice) and duration
      (`MaxDuration`, default 10s), both enforced on every operation,
      not just at commit.
- [x] `WithRetry`: the engine-level retry primitive
      (`docs/API_AND_SDK_SPEC.md` §7's future SDK `WithTransaction`
      will call into this) — retries only `ErrConflict`, passes any
      application error straight through unretried.

**Tests** (19 cases in `transaction`, plus the new WAL/storage/sstable
tests noted above, all passing under `go test -race`; the transaction
suite specifically re-run fresh 20/20 times given this milestone's
history of real concurrency bugs in earlier milestones): basic
commit, read-your-own-writes, snapshot isolation (including across a
flush), abort leaving no trace, operations correctly rejected after
close, an empty commit being a harmless no-op, conflict detection for
both a concurrent update *and* a concurrent delete, no false conflict
across disjoint keys, all-or-nothing visibility (a failed transaction
never partially applies even its non-conflicting keys), bound
enforcement, crash-recovery-then-restart for a committed transaction,
`WithRetry`'s retry/non-retry/exhaustion behavior, and a genuine
concurrent-goroutines test (10 transactions racing on one key) that
asserts the only two things actually guaranteed — at least one commits,
and the stored result is exactly one writer's value, never a
corrupted mix — rather than a specific count.

**Guarantees, stated precisely, per this milestone's own package doc
comment**: Snapshot Isolation, not serializability — write skew is
possible and not prevented. Single-node only — no cross-node two-phase
commit (sharding/multi-node transactions don't exist yet). OCC
validates the write set only, not the read set. These are exactly
ADR-0005's documented scope, not something this implementation quietly
falls short of without saying so.

**Known limitations / explicitly deferred (per the roadmap's own
"Future Work" list, not newly discovered gaps)**:
- No serializable isolation (would need read-set tracking and
  validation).
- No cross-node distributed transactions.
- No synchronous/semi-sync replication interaction (replication
  doesn't exist yet — Milestone 11).
- No pessimistic locking mode as an OCC alternative.
- **Not yet wired into `engine/collection`**: this is a raw
  key-value transaction manager. A collection-level
  `Collections.WithTransaction` that lets application code edit
  multiple *documents* (with index maintenance) inside one
  transaction is natural follow-up integration work, not attempted in
  this pass — Milestone 8's brief and
  `TRANSACTIONS_AND_CONCURRENCY.md` scope the deliverable at the
  engine level, and `engine/collection`'s existing single-document
  writes already get real atomicity from `engine/storage.Put`/`Delete`
  without needing this package.

## Milestone 9 — Database Server and Protocol ✅ Complete

- [x] Versioned gRPC data-plane protocol (`internal/protocol/veyra.proto`
      → generated `internal/protocol/veyrapb`), per
      `docs/API_AND_SDK_SPEC.md`. Custom `DocumentValue`/`DocumentObject`
      (oneof-based, not `google.protobuf.Struct`) preserve int64 vs
      float64 and field order, matching `engine/document.Value`
      losslessly. `internal/protocol/convert.go` is the non-generated
      conversion layer: `ValueToProto`/`ObjectToProto`/`DocumentToProto`
      and their reverse, plus a deliberately loose, non-validating
      encode/decode pair (`GoToProto`/`GoMapToObjectProto` and
      `ValueToGo`/`ObjectToGo`/`FilterFromProto`) used for filters
      (which legitimately carry `$`-prefixed operator keys that
      `document.Object.ValidateKey` would reject) and for documents on
      their way into/out of `engine/collection`'s map-based CRUD API.
- [x] Connection lifecycle: `Handshake` (protocol version negotiation)
      → `Authenticate` (per-database `database`+`username`+`password`,
      backed by `internal/auth`'s argon2id-hashed credential store) →
      session token (`internal/auth.SessionManager`, in-memory,
      TTL-based) carried as `veyra-session-token` gRPC metadata on every
      subsequent call. A session is scoped to the database it
      authenticated against; using it against a different database is
      rejected (`PermissionDenied`).
- [x] `internal/server/grpc_server.go` + `grpc_crud.go` +
      `grpc_aggregate.go` + `grpc_index.go` + `grpc_txn.go`: full
      `GRPCServer` implementing every RPC in the `VeyraData` service —
      collection management, CRUD (including streaming `Find`),
      `Aggregate` (streaming) and `Explain`, index management, and a
      **raw key-value transaction subset** (`BeginTransaction`/
      `CommitTransaction`/`AbortTransaction`/`TxnInsertOne`/
      `TxnFindByID`/`TxnUpdateByID`/`TxnDeleteByID`), each operation
      addressed by `_id` rather than an arbitrary filter — this is
      narrower than a full filter-matched transactional `UpdateMany`
      because Milestone 8's `engine/transaction` was deliberately not
      wired into `engine/collection`/indexing; that integration remains
      future work, tracked in Milestone 8's own notes above.
- [x] Request validation, timeouts (`grpc.ChainUnaryInterceptor`/
      `ChainStreamInterceptor` enforcing a 30s default deadline, skipped
      when the client already supplied one), and connection limits
      (`golang.org/x/net/netutil.LimitListener`, default 1000), wired
      into `internal/server/app.go`'s `App`, which now runs both the
      HTTP admin server (Milestone 1) and this gRPC server side by
      side, with graceful shutdown (`GracefulStop` bounded by a
      force-`Stop()` watchdog).
- [x] Go SDK (`sdk/go`, package `veyra`): `Connect`/`WithCredentials`,
      `Client.Database`/`Close`, `Database.Collection` plus
      `CreateCollection`/`DropCollection`/`ListCollections`,
      `Collection.InsertOne`/`InsertMany`/`Find`/`FindOne`/`UpdateOne`/
      `UpdateMany`/`DeleteOne`/`DeleteMany`/`ReplaceOne`/`Aggregate`/
      `Explain`, `Collection.Indexes()` (`Create`/`Drop`/`List`), a
      `Cursor` wrapping the gRPC server-streaming client, `Filter`/`M`/
      `Set`/`Unset`/`Pipeline` plus operator constructors (`Gt`, `In`,
      `And`, ...) matching `docs/API_AND_SDK_SPEC.md` §7's example
      syntax, and `*veyra.Error` with stable `Code` values (§10) via
      `translateGRPCError`. Every method takes `context.Context` first
      and propagates cancellation through the gRPC call.
  - `Database.WithTransaction(ctx, func(ctx, *Txn) error) error` plus
    `Txn.InsertOne`/`FindByID`/`UpdateByID`/`DeleteByID`, scoped to one
    document per call via `_id` — a narrower surface than
    `API_AND_SDK_SPEC.md`'s abbreviated example (which reuses
    `Collection.UpdateOne` inside the callback), chosen to match what
    the server's raw-kv transaction RPCs actually support rather than
    promise a filter-based transactional write the engine can't yet
    do. Retries automatically on `CodeTransactionConflict`, up to 10
    attempts, in a fresh transaction each time.
  - `sdk/go` depends only on `internal/protocol` (generated types +
    conversion helpers), `internal/auth`/`internal/server` types in its
    *tests* (to stand up a real server), and the standard library plus
    grpc-go — never on `internal/engine` directly, so the SDK is
    exercised exactly the way an external client of `veyra-server`
    would use it.
- [x] Tests: `internal/server/grpc_integration_test.go` (13 tests, real
      TCP listener + real `grpc.Server`, no in-process shortcut) covers
      handshake, auth, session-database-scoping, full CRUD, ordered
      `InsertMany` failure-stop, index management + `Explain`
      access-path verification, `Aggregate`, and the full transaction
      lifecycle including conflict-driven abort and request-timeout
      enforcement. `sdk/go/sdk_test.go` (8 tests) repeats this at the
      SDK's own public-API surface: connect-with-bad-credentials,
      insert/find/update/delete, index creation + unique-violation +
      `Explain`, aggregation (`$group`+`$sum`+`$sort`), a committing
      transaction, an aborting transaction (verifying the rollback),
      and context-cancellation. Both suites run clean under `go test
      -race` across repeated fresh runs.
- **Real bugs found and fixed this milestone:**
  1. `FilterFromProto` originally reused `ObjectFromProto`+
     `document.ToGo`, which silently turned any `$`-prefixed operator
     clause into an empty object (`document.Object.ValidateKey`
     rejects `$`-prefixed keys, correctly, for *stored* documents, but
     a filter legitimately consists of them). Fixed with a dedicated
     loose conversion (`filterObjectFromProto`/`filterValueFromProto`)
     that never constructs a `document.Object`.
  2. `GoToProto`'s encode-side type switch only matched the exact type
     `map[string]interface{}`, not any type merely *defined as* that
     shape — so every nested `veyra.M` built by the SDK's own operator
     constructors (`Gt`, `In`, `$group` specs, ...) was rejected as an
     "unsupported Go type", found by `sdk/go`'s own
     `TestSDK_InsertFindUpdateDelete`/`TestSDK_Aggregate` tests, not
     anticipated during design. Fixed with a `reflect`-based fallback
     in `internal/protocol.GoToProto` that handles any map/slice-kind
     value generically, not just the SDK's specific named types.
- **Known limitations carried forward:**
  - TLS is not implemented server-side yet (`grpc.NewServer()` with no
    transport credentials); `sdk/go`'s `Connect` already negotiates TLS
    client-side when the connection URL's host isn't loopback, so
    enabling it server-side is additive, not a protocol change.
  - Transactions are raw-key-value and `_id`-scoped only (see above);
    `Watch`/change-stream and node-to-node replication RPCs from
    `API_AND_SDK_SPEC.md` §1 are Milestone 10/11 work and not yet in
    `veyra.proto`.
  - `$sum`/`$avg` always produce a `float64` result regardless of
    whether the summed values were all integers (an
    `engine/aggregation` Milestone 7 simplification, not new to this
    milestone) — `sdk/go` callers decoding aggregation output should
    expect `float64`, not `int64`, for these fields.

## Milestone 10 — CDC Engine ✅ Complete

This milestone required one lower-layer extension before the change
log itself could be built atomically: a change-log entry's key embeds
the seq of the mutation it describes, but a seq doesn't exist until
the WAL assigns it at append time, which is also when a `[]wal.TxnOp`'s
keys are already fixed.

- [x] **`storage.WriteTxnFunc`** (`internal/engine/storage`): like
      `WriteTxn`, but `ops` is produced by a callback that receives the
      seq the transaction's WAL begin-record is about to be assigned —
      the earliest point that seq is knowable — before any op is
      written anywhere. `WriteTxn` itself is now a thin wrapper around
      it. Correctness (the peeked seq always matches what the WAL
      actually assigns) relies on `storage.mu` being held for the
      whole peek-to-append span, which it already was for `WriteTxn`;
      verified by a dedicated test asserting the key the callback
      built from the peeked seq is genuinely where the value landed,
      plus a test that a rejected (empty-ops) call burns no LSN.
- [x] **Change event model** (`internal/engine/cdc`): `Event`
      (`Seq`/`Collection`/`Op`/`DocumentID`/`Before`/`After`/
      `CommitTimestamp`/`TxnID`, per `docs/CDC_AND_REPLICATION.md` §1),
      a compact binary codec reusing `document.MarshalDocument` for the
      before/after images, and a dedicated keyspace (`$cdc` + an
      8-byte big-endian seq, so ascending key order is exactly
      ascending seq order with no secondary sort).
  - `CommitTimestamp.Physical` is plain wall-clock time, `Logical` is
    always 0 — Veyra has no real Hybrid Logical Clock yet (unchanged
    from Milestone 8's own scope notes); this only matters for
    cross-node causal ordering, which doesn't exist until Milestone
    11/12, so nothing today relies on it.
  - `Op` covers insert/update/delete; a full-document `ReplaceOne` is
    published as an "update" (both images present), not a fourth kind
    of event, since `docs/CDC_AND_REPLICATION.md`'s own event model
    only has those three.
- [x] **Atomic, durable publish** (`internal/engine/collection`):
      `Collections.writeWithChangeEvent` commits the document's own
      Put/Delete and its change-log entry in one `storage.WriteTxnFunc`
      call, wired into `InsertOne`/`UpdateOne`/`UpdateMany`/
      `DeleteOne`/`DeleteMany`/`ReplaceOne` in place of their previous
      bare `store.Put`/`store.Delete` calls — `docs/CDC_AND_REPLICATION.md`
      §3's "a change event exists if and only if its mutation
      committed" guarantee enforced by the WAL itself, not by ordering
      two separate writes and hoping nothing crashes in between (the
      same class of gap Milestone 6's index maintenance still has,
      documented there, deliberately not repeated here).
  - The event's exposed `Seq` is the transaction's WAL begin-record LSN
    (what `WriteTxnFunc`'s callback is given), not storage's own
    internal MVCC commit seq for the data key (a few LSNs later, the
    shared commit record for the mutation+event pair) — both are real,
    unique, monotonically increasing WAL LSNs; CDC consistently uses
    the former everywhere (the key, `Event.Seq`, `Scan`'s ordering) so
    they never disagree with each other for the same event.
- [x] **Replay** (`cdc.Scan`): a plain scan of the change-log keyspace
      (reusing `storage.Storage`'s existing full-keyspace `Scanner`,
      the same fallback access path `engine/collection`'s own
      collection-scan already uses — not a bespoke mechanism),
      returning events with `seq > afterSeq` in ascending order,
      optionally filtered to one collection, optionally limited.
- [x] **Checkpoints and retention** (`cdc.PruneOlderThan`/`Retention`):
      age-based pruning (default 24h, matching
      `docs/CDC_AND_REPLICATION.md` §3) that deletes aged-out entries
      and advances a persisted watermark; `Scan`/`Follow` return the
      distinct `ErrCheckpointTooOld` (§5) when resuming from a
      checkpoint whose next event has already been pruned — but never
      for the "start from the very beginning" sentinel (`afterSeq==0`,
      which can't have been pruned since seq is never actually 0), and
      never for a checkpoint that happens to equal the newest pruned
      event (nothing the consumer hasn't seen is actually missing in
      that case) — a real bug, caught by the first version of this
      test asserting the wrong thing, not a hypothetical one.
- [x] **Live delivery and backpressure** (`cdc.Broadcaster`/
      `Subscriber`): a bounded per-subscriber channel (default 1,000,
      per `docs/CDC_AND_REPLICATION.md` §8); `Publish` never blocks a
      writer on a slow subscriber — a full buffer just stops receiving
      new live events (durably unaffected: they're still in the log,
      recoverable via `Scan`) — and a subscriber whose buffer has
      stayed full past a pause threshold (default 30s) is disconnected
      with `ErrSlowConsumer`, forcing a reconnect-and-resume exactly
      like any other disconnect.
  - `cdc.Follow` combines a durable backlog (`Scan` from a checkpoint)
    with the live feed, subscribing *before* scanning the backlog and
    deduplicating by seq, so no event can be missed in the gap between
    "backlog scan takes its snapshot" and "live subscription starts" —
    the naive subscribe-after-scan ordering would have exactly that
    gap.
- [x] Guarantee: only committed mutations are published — verified
      directly (a write with an already-canceled context produces no
      change event) rather than merely implied by the atomic-commit
      design above.
- **Tests**: `internal/engine/cdc` (28 cases: codec round-trips
  including a truncated-payload rejection; key encoding/ordering;
  `Scan` replay ordering, resume-without-replaying-seen-events,
  collection filtering, limits, and the committed-only guarantee;
  retention pruning by age, idempotency, and `ErrCheckpointTooOld`;
  `Broadcaster` collection filtering, plain unsubscribe, slow-consumer
  disconnect, recovery before the threshold, and never blocking a
  publisher; `Follow`'s backlog-then-live ordering, no-duplicate
  dedup, `ErrCheckpointTooOld`, and double-`Close` safety) plus 5
  `engine/collection` integration tests (`InsertOne`/`UpdateOne`/
  `DeleteOne`/`ReplaceOne` each produce the right event shape through
  the real CRUD path, and a live subscriber actually receives one).
  All green under `go test -race`, re-run fresh 10x for `cdc`+
  `collection`+`storage` together given this project's track record of
  concurrency bugs surfacing only on a fresh run; full repo suite green
  across 3 fresh full runs.
- **Real bugs found and fixed this milestone:**
  1. The first version of `isCheckpointTooOld` flagged *any* resume
     from a seq below the watermark as too old, including resuming
     from seq 0 (a brand-new consumer that has never processed
     anything, which can't have a "gap" relative to its own
     nonexistent history) and resuming from exactly the newest pruned
     event's own seq (nothing beyond it is actually missing). Both
     were caught by test assertions that turned out to encode the
     wrong expectation once checked against the actual (correct)
     semantics of "gap" — fixed by only flagging a real unseen-and-now-
     pruned event between the checkpoint and the watermark.
- **Known limitations:**
  - No wire-level `Watch` RPC yet — `internal/protocol/veyra.proto`
    (Milestone 9) doesn't define it, and `API_AND_SDK_SPEC.md` §1's
    abbreviated service listing does. `cdc.Broadcaster`/`Follow` are
    deliberately transport-agnostic so a future `Watch` handler can be
    built directly on top of them without this package changing; wiring
    it into the gRPC server and `sdk/go` is tracked as follow-up, not
    attempted here to keep this milestone's scope at the engine level
    matching its own checklist bullets.
  - Retention is age-based only (no size-based policy, though
    `docs/CDC_AND_REPLICATION.md` §3 mentions one as a possibility);
    pruning is an explicit call (`PruneOlderThan`), not a background
    scheduler — a server-level periodic trigger is follow-up wiring,
    not an engine-level gap.
  - As with Milestone 6's index maintenance, the change-log write for
    index-maintained collections still happens in a separate
    `storage.WriteTxnFunc` call from `indexing.MaintainOnWrite`'s own
    unique-index writes — the data+event atomicity guarantee is solid,
    but the already-documented index-vs-data crash window from
    Milestone 6 is unchanged by this milestone, not newly introduced by
    it.

## Milestone 11 — Replication ✅ Complete

This milestone needed two WAL-layer primitives before physical
replication could be built at all: a way for a primary to read its
own raw record history (framing included, not CDC's commit-collapsed
view), and a way for a replica to write records at an *externally
supplied* LSN rather than always generating its own.

- [x] **`wal.AppendRaw`** (`internal/engine/wal`): durably writes a
      `Record` verbatim — preserving its LSN, Type, TxnID, Key, Value —
      after verifying the LSN is exactly the next one expected (no
      gaps). Factored `Append`/`AppendTxn`'s shared encode-and-write
      core into `writeRecordLocked` so `AppendRaw` reuses it rather than
      duplicating the fsync/rotation logic.
- [x] **`wal.ReadRaw`** (`internal/engine/wal`): returns every record
      (any `RecordType`, transaction framing included) with
      `LSN > afterLSN`, reusing `scanSegment`'s torn-tail detection.
      Detects a genuine gap (the requested position's *next* event has
      already been pruned — not merely resuming from the newest-pruned
      event's own seq, and never for the `afterLSN==0` "never connected
      before" sentinel, mirroring Milestone 10's `isCheckpointTooOld`
      fix exactly) and returns `wal.ErrResyncRequired`. Since Milestone
      3 never implemented WAL segment GC, this is essentially
      unreachable through normal operation today — tested directly by
      removing segment files out from under a live WAL directory, so
      the mechanism is real and ready rather than a TODO.
- [x] **`wal.Applier`**: the transaction-buffering state machine
      (`TXN_BEGIN` opens a buffer, a transactional op buffers, a
      `TXN_COMMIT` flushes the buffer stamped with the commit's LSN, a
      `TXN_ABORT` discards it) factored out of `replaySegment`'s inline
      switch into its own reusable type, fed one record at a time —
      `wal.Replay` (crash recovery) and the new
      `storage.ApplyReplicatedRecord` (replica apply) now share this
      *one* implementation instead of two that could silently drift
      apart, which is `docs/CDC_AND_REPLICATION.md` §9.1's "reuses the
      WAL-apply code path" requirement made literally true in code, not
      just in intent.
- [x] **`storage.ReadWALFrom`/`ApplyReplicatedRecord`**
      (`internal/engine/storage`): thin wrappers tying the above into
      `Storage` — `ApplyReplicatedRecord` appends via `AppendRaw` then
      feeds the record through a persistent `*wal.Applier`, applying
      whatever comes back to the memtable exactly like `write` does.
  - **No separate persisted "last applied LSN" checkpoint was built**,
    despite §9.3 describing one: because physical replication writes
    the primary's own LSNs verbatim, `storage.CurrentSeq()` (derived
    purely from the WAL's own LSN continuity, independent of
    transaction completion) is *already* exactly the right durable
    resume position — including after a replica process restart
    mid-transaction, which self-heals for free (verified directly by a
    test that restarts a replica's storage mid-stream). Not a shortcut;
    recording a second position would be redundant with what the WAL
    already durably encodes.
- [x] **`internal/engine/replication`**: transport-agnostic
      `StreamToReplica`/`ApplyFromPrimary` (plain send/recv/ack
      callbacks) plus `ComputeHealth`/`Health` for lag reporting — the
      primary side polls `ReadWALFrom` (`DefaultPollInterval` 200ms;
      catch-up and live-tailing are the same code path, a deliberate
      simplification over a second push-broadcaster, stated plainly as
      "up to one interval of extra latency" rather than hidden) and the
      replica side applies and acknowledges. Proven end to end with an
      in-memory fake transport before any gRPC was involved.
- [x] **Wire protocol** (`internal/protocol/veyra.proto`): a new
      `VeyraReplication` service (`rpc Replicate(stream ReplicaPosition)
      returns (stream ReplicationMessage)`), explicitly node-to-node
      only per `docs/API_AND_SDK_SPEC.md` §1 — `sdk/go` never touches
      it. `WalRecordMsg` is a direct field-for-field mirror of
      `wal.Record` (no document-model conversion needed, it's already
      just bytes); `ReplicationMessage` is a oneof of a record, a
      health heartbeat, or a resync-required signal.
- [x] **`internal/server`**: `GRPCReplicationServer.Replicate` — reads
      the replica's initial `ReplicaPosition` (registration/initial
      sync), authenticates it against the *same*
      `*auth.SessionManager` `GRPCServer.Authenticate` issues tokens
      from (no separate replication credential scheme), then drives
      `replication.StreamToReplica` over the stream while a second
      goroutine keeps receiving the replica's position
      acknowledgements/heartbeats and a third periodically sends a
      `ReplicationHealthMsg` (every 5s) computed from them — all
      `stream.Send` calls serialized through one mutex, since a gRPC
      stream isn't safe for concurrent sends. `RunReplica`
      (`internal/server/replica_client.go`) is the client-side
      counterpart, built directly on `replication.ApplyFromPrimary`;
      reusable by a future replica-mode CLI entry point, not just
      tests.
- **Tests**: `internal/engine/wal` (9 new cases: `AppendRaw`
  verbatim-write/out-of-order-rejection/raw-txn-framing, `ReadRaw`
  framing/resume/empty-WAL/gap-detection via a real deleted segment
  file in both directions of the boundary, `Applier`'s buffer/commit/
  abort/independent-transactions behavior) plus 4 in
  `internal/engine/storage` (two real `*Storage` instances converging
  through `ReadWALFrom`/`ApplyReplicatedRecord` directly: simple
  writes, deletes, a multi-op transaction landing at one shared seq,
  and an aborted transaction never applying) plus 5 in
  `internal/engine/replication` (end-to-end convergence through a fake
  transport, reconnect resuming from exactly the replica's last
  applied LSN with no re-replay, a replica process restart surviving
  and resuming correctly with no separate checkpoint, gap-handling
  propagation, and `ComputeHealth`'s floor-at-zero) plus 5 real two-
  gRPC-server integration tests in `internal/server` (initial sync +
  incremental streaming, reconnect without replaying everything,
  authentication required, a session scoped to a different database
  rejected, and a multi-op transaction replicating atomically at one
  shared seq) — all passing on first real end-to-end attempt once the
  lower layers were in place, and green under `go test -race` across
  10 fresh runs of `wal`+`storage`+`replication`+`server` together and
  3 fresh full-repo runs.
- **Known limitations:**
  - No WAL segment GC/retention exists yet (a Milestone 3 gap, not new
    here), so `wal.ErrResyncRequired`'s production trigger doesn't
    exist in practice — the detection logic itself is implemented and
    directly tested, ready for when retention lands.
  - No CLI/ops wiring to actually launch a node in "replica mode" yet
    (`cmd/veyra-server` has no replica flag) — `RunReplica` is a
    reusable building block for that, matching how Milestone 10 left
    `cdc.Broadcaster`/`Follow` ready for a future `Watch` RPC without
    wiring one itself; this milestone's own checklist bullets are
    about the replication mechanism and protocol existing and being
    tested, not ops ergonomics.
  - No automatic primary failover (explicitly out of scope per
    `docs/CDC_AND_REPLICATION.md` §9.5/§12 — would need correct
    fencing/quorum election to claim safely, and claiming it without
    that would overstate readiness).
  - Health reporting uses raw LSN lag only, no wall-clock lag estimate
    — Milestone 8/10's "no real HLC yet" limitation applies here too;
    adding a wall-clock estimate without a real HLC would be a fragile
    guess dressed up as a number.

## Milestone 12 — Local-First Synchronization ✅ Complete

- [x] **Local persistence/offline writes/change tracking**: free by
      construction — a "local" node in this design is just an
      ordinary `engine/collection.Collections` over an ordinary
      `engine/storage.Storage`; offline writes are simply writes made
      while nothing happens to be syncing, already fully durable and
      already producing Milestone 10 change events with no code
      change needed. `docs/CDC_AND_REPLICATION.md` §10.1's point that
      sync should be "built on top of CDC as its transport" is true
      literally, not just in spirit: `internal/engine/sync.Tracker`
      only ever reads the existing change log (`cdc.Scan`), and never
      requires touching `engine/collection`'s CRUD internals at all
      (unlike Milestone 10 itself, which did).
- [x] **Version vectors** (`internal/engine/sync.VersionVector`):
      `map[string]uint64`, `Compare` (`Equal`/`ADominates`/
      `BDominates`/`Concurrent`), `Merge` (element-wise max), per
      `docs/CDC_AND_REPLICATION.md` §10.2. `Tracker.ObserveLocal`
      derives each document's vector incrementally from that node's
      own local change log — a genuinely new local write increments
      that node's own counter — resumable via its own durably
      persisted cursor (survives a restart, verified directly).
- [x] **Deterministic conflict resolution** (`internal/engine/sync.
      ConflictResolver`/`LWWResolver`): a pluggable interface per
      §10.3, with the documented default — last-writer-wins on
      `(Timestamp, NodeID)`, explicitly not a CRDT merge and not
      guaranteed to preserve both concurrent edits, stated as plainly
      as the design doc states it. `Timestamp` is plain wall-clock
      time (the same "no real HLC yet" limitation as Milestones 8/10;
      only matters for cross-node ordering, which this resolver's
      tiebreak rule is explicitly built to not need to get perfectly
      right under clock skew — it only needs to be deterministic).
- [x] **Idempotent sync and sync status** (`internal/engine/sync.
      Peer`/`SyncOnce`/`Status`): `SyncOnce(ctx, a, b)` pulls each
      side's new local changes (since the other's own durably
      persisted `PeerState` checkpoint) and applies them to the other,
      resolving same-document conflicts via the destination's
      resolver; calling it again with nothing new applies nothing
      (every checkpoint it advances is durable). `Peer.Status` reports
      `LastSyncAt` and `PendingLocalChanges` (§10.4) purely from this
      node's own local state, no round-trip to the peer required.
- [x] **Explicit distinction from replication** maintained in code,
      not just prose: `internal/engine/sync`'s own package doc comment
      states it directly, `SyncOnce` never touches `wal.Record`/
      `storage.WriteTxnFunc`/`ApplyReplicatedRecord` at all — it only
      ever calls ordinary `Collections.InsertOne`/`UpdateOne`/
      `DeleteOne`, ordinary multi-writer CRUD, ordinary conflicts
      possible — ordinary single-writer-converges-exactly physical
      WAL streaming from Milestone 11.
- **Tests** (26 cases): version-vector comparison/merge exhaustively;
  `LWWResolver`'s tie-break and orientation-independence; `Tracker`'s
  increment-per-write, idempotence, and restart-survival; `SyncOnce`
  propagating inserts/updates/deletes both ways, being idempotent, a
  causal (non-conflicting) update applying cleanly, concurrent edits
  to the *same* document being detected and resolved by LWW with the
  later write winning on both sides regardless of which side initiated
  sync, and — the checklist's own required case — the same fixed
  concurrent-edit scenario converging to the identical final value
  across 6 runs with randomized pairwise sync ordering and round
  counts; `Peer.Status` reflecting pending/synced state correctly.
  All green under `go test -race`, re-run fresh 8x for `sync` alone and
  3 fresh full-repo runs.
- **Real bug found and fixed:** `syncDirection`'s first version applied
  *every* pulled event for a document in a batch, one at a time,
  comparing each against the sender's CURRENT (latest) tracked
  vector/timestamp — not "as of that specific historical event." A
  stale intermediate event could therefore be compared using a
  timestamp/vector that belonged to a *later* edit, letting it win a
  conflict it shouldn't have and then making the actually-latest event
  in the same batch look like a no-op ("already equal, nothing new"),
  silently freezing the destination on stale content. Caught by the
  randomized-sync-ordering determinism test itself failing on the
  first real run. Fixed by collapsing a pulled batch to the single
  latest event per document before applying anything — the sender's
  current vector/timestamp is only ever meaningful against its current
  (i.e. latest) content.
- **Known limitations:**
  - `SyncOnce` assumes no *other* writer concurrently mutates the
    destination's `Collections` for the same documents while a sync
    pass is applying remote changes to it — stated directly in
    `SyncOnce`'s doc comment, not hidden. A real deployment would
    serialize sync passes against local write bursts (or shard sync
    per-document); this milestone's tests exercise concurrent *offline*
    edits (before reconnection), which is the scenario the checklist
    actually calls for, not a live writer racing an in-progress sync.
  - No wire protocol for sync exists yet (no gRPC service analogous to
    Milestone 11's `VeyraReplication`) — `SyncOnce`/`Peer` are
    transport-agnostic by construction (they only read/write local
    storage directly), matching Milestone 10's and 11's own precedent
    of leaving the wire-level piece for whenever a concrete consumer
    (mobile SDK, dashboard) needs it, which this milestone's checklist
    bullets don't themselves require.
  - Only whole-document LWW is implemented, not field-level merging —
    `docs/CDC_AND_REPLICATION.md` §10.3 lists CRDT-based field-level
    resolution as explicit future work, not MVP scope.

## Milestone 13 — Administrative API ✅ Complete (API only — see note on dashboard pages below)

- [x] **Database/collection management** (`GET /admin/v1/databases`,
      `GET`/`POST /admin/v1/databases/{db}/collections`,
      `DELETE /admin/v1/databases/{db}/collections/{name}`):
      `DatabaseSet.ListNames` lists every database directory on disk
      (not just ones opened this process, since `Get` opens lazily),
      new for this milestone; collection management itself is a thin
      wrapper over `engine/collection.Collections`, already built in
      Milestone 4.
- [x] **Storage/index/connection statistics**
      (`GET /admin/v1/databases/{db}/stats`,
      `GET /admin/v1/databases/{db}/indexes`,
      `GET /admin/v1/connections`): `storage.Storage.Stats()`
      (Milestone 3) and `indexing.ListIndexes` (Milestone 6) exposed
      over HTTP essentially as-is; `connectionTracker.Active()`
      (already added in Milestone 9, with a doc comment anticipating
      exactly this use) exposed server-wide. "Query statistics" from
      the checklist's own wording is covered by `Explain`
      (Milestone 5/9's existing per-query access-path/cost reporting)
      rather than a new always-on aggregate counter, which nothing in
      this milestone's own bullets specifically calls for beyond what
      `Explain` already gives per request.
- [x] **CDC/replication status** (`GET /admin/v1/databases/{db}/cdc`,
      `GET /admin/v1/databases/{db}/replication`): two small, real
      additions exposing existing state —
      `cdc.Watermark`/`Broadcaster.SubscriberCount` (Milestone 10) and
      a new `GRPCReplicationServer` in-memory session registry
      (Milestone 11) tracking each currently-connected replica's
      remote address, connect time, and live LSN/lag, updated by the
      same health-reporting goroutine that already computed that
      data for the replication stream itself.
- [x] **Config inspection** (`GET /admin/v1/config`): every
      non-secret field of the running `config.Config`, through a
      dedicated `admin.ConfigResponse` DTO (not `config.Config`
      directly) so an engine-internal config field rename never
      becomes an administrative API break — there are currently no
      secret-shaped fields in `config.Config` to redact, noted
      explicitly in the DTO's own doc comment as a deliberate point to
      revisit if one is ever added.
- [x] **Authorization on administrative operations**
      (`internal/server/admin_http.go`): every `/admin/v1/*` route
      requires a valid session token (the *same* session mechanism the
      gRPC data plane already uses — `Authorization: Bearer <token>`,
      validated against the identical `*auth.SessionManager`) whose
      role is the new `auth.RoleDBAdmin` constant, per
      `docs/DEPLOYMENT_AND_SECURITY.md` §7's RBAC model. This is the
      **first place in the codebase that actually enforces a role**
      rather than merely recording and returning one — Milestone 9's
      `Authenticate` resolved and returned a role string but nothing
      ever gated on it until now. Database-scoped routes additionally
      require the session's own database to match the path's `{db}`,
      mirroring `resolveSessionFor`'s existing data-plane scoping rule.
      Authentication (401, no/invalid token) and authorization (403,
      valid token/wrong role or wrong database) are kept as distinct
      checks/status codes rather than collapsed into one, matching
      ordinary REST convention — a real adjustment made after a test
      asserting 403 for a valid-but-wrong-role token initially got 401
      from a first version that conflated the two checks.
- **New small primitives added to support this**: `auth.RoleDBAdmin`/
  `RoleReadWrite`/`RoleReadOnly` constants (the role model existed only
  as an untyped free-form string before — these are the first role
  values anything in the codebase actually branches on);
  `cdc.Watermark` (exported wrapper over the existing unexported
  helper); `cdc.Broadcaster.SubscriberCount`; `DatabaseSet.ListNames`;
  `GRPCReplicationServer.ActiveSessions` plus its session registry.
- **Tests**: 14 real end-to-end HTTP tests in
  `internal/server/admin_http_test.go`, driving a fully running `App`
  (real HTTP *and* gRPC listeners) exactly the way an operator or
  `veyra-cli` would — provisioning users and obtaining session tokens
  through the real `Authenticate` RPC, then calling `/admin/v1/*` with
  real `Authorization` headers over real HTTP, including one that
  stands up a real connected replica (`RunReplica`, Milestone 11) and
  confirms `GET .../replication` reports it. All green under
  `go test -race`, re-run fresh 8x; full repo suite green across 3
  fresh full runs.
- **Known limitations / deferred:**
  - Dashboard pages (Query Explorer, Index Management, Aggregation
    Explorer, Change Streams, Replication, Performance, Settings/
    Security) are **not** wired in this milestone — per this project's
    own plan, dashboard wiring for every completed engineering
    milestone's API happens as one dedicated follow-up phase after all
    13 engineering milestones are done, not milestone-by-milestone;
    the backing APIs these pages need (this one included) now all
    exist. Listed here, not silently dropped.
  - No per-database "server health" subsystem checks were added to
    `/readyz` (still Milestone 1's liveness-only behavior) — this
    milestone's own per-database health is better expressed as
    `GET /admin/v1/databases/{db}/stats`/`/cdc`/`/replication` (a
    specific database can be unavailable while the process itself is
    live), which those routes already cover; redesigning the
    process-wide `/readyz` shape around multiple lazily-opened
    databases was judged not to add anything those routes don't
    already provide.
  - No index recount/repair operation was added despite
    `indexing.IndexDef.EntryCount`'s own doc comment flagging this
    milestone as a natural place for one — nothing surfaced a concrete
    need for it; adding it speculatively would be scope beyond what
    was asked.

## Frontend Pages by Milestone (tracking, not a separate checklist)

All 14 dashboard-wiring tasks below are done: every nav item in
`dashboard/nextjs/components/AppShell.jsx` links to a real page, each
backed by the admin HTTP API (extended where the browser-facing gap
required it — login/logout, document CRUD, aggregate/explain, SSE
watch, and user management were all added as part of this wiring
work, on top of engine functionality each milestone below already
implemented). See the "Dashboard wiring (N/N)" commits for the
page-by-page detail, including exactly which design-doc sub-sections
(`docs/FRONTEND_DESIGN.md`) have no backend yet and are labeled "not
yet available" in the UI rather than faked: Replication's
synchronization-status/conflict-inspection sections (§3.7, no
`internal/engine/sync` HTTP exposure), Performance's throughput/
latency charts and slow-queries table (§3.8, no per-query execution
statistics), Security's API keys and IP allowlisting (§3.9, no
backend concept at all in this self-hosted implementation), and
Settings' project/resource-tier/region/TLS/idle-timeout sections
(§3.11, cloud-control-plane concepts out of this implementation's
scope).

| Dashboard page | Unlocked by | Status |
|---|---|---|
| Overview (server status) | Milestone 1 ✅ | Done |
| Overview (storage/ops/connections/events) | Milestones 3–4, 10 | Not started (Overview still shows only server status; storage/ops/connections/events cards are a follow-up, not covered by the 14 wiring tasks above) |
| Login / session | — | Done |
| Collections / Document Explorer | Milestone 4 | Done |
| Query Explorer | Milestone 5 | Done |
| Indexes | Milestone 6 | Done |
| Aggregation Explorer | Milestone 7 | Done |
| Change Streams | Milestone 10 | Done |
| Replication | Milestone 11 | Done (topology/health real; sync/conflict sections labeled not yet available) |
| Performance | Milestones 5, 6, 9 (execution/index stats, connection metrics) | Done (storage/connection metrics real; throughput/latency/slow-queries labeled not yet available) |
| Security | Milestone 13 | Done (users/roles real; API keys/IP allowlisting labeled not yet available) |
| Settings | Milestone 13 | Done (instance config real; project/tier/region/TLS/idle-timeout labeled not yet available) |
