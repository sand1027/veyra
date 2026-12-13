# Veyra — Storage Engine Design

Status: Draft v1

## 1. Architecture Choice: LSM-Tree

Veyra's storage engine is a **Log-Structured Merge Tree (LSM)**: a Write-Ahead
Log (WAL) for durability, an in-memory sorted **memtable** for recent writes, and
immutable on-disk **SSTables** produced by flushing the memtable, periodically
merged by **compaction**.

### 1.1 Why LSM instead of a B-tree

| Dimension | LSM-Tree | B-tree (e.g. in-place pages) |
|---|---|---|
| Write path | Sequential append (WAL) + in-memory insert; O(1) amortized, no random disk I/O on the write path | In-place page writes; random I/O, write amplification from page splits |
| Implementation complexity (from scratch) | Lower: append-only files, simpler crash recovery, no in-place page mutation/WAL-for-pages needed | Higher: requires careful page-level WAL, free-space management, in-place mutation safety |
| Read path | May require checking memtable + multiple SSTables (mitigated by bloom filters + block cache) | Single tree traversal, generally fewer seeks per read |
| Compaction/maintenance | Background compaction required, with tunable write amplification | No separate compaction process, but requires page defragmentation over time |
| Crash consistency | Append-only files + checksums make torn-write detection straightforward | Requires careful page checksums and often double-write buffers |
| Fit for document workloads with secondary indexes | Good: indexes are just more sorted key ranges in the same engine | Good, but same complexity cost as above applies to every index |

Given this project implements the engine from scratch in Go, the LSM design is
chosen primarily because **its crash-recovery and write-path correctness are
easier to get right and to verify** (append-only WAL + immutable SSTables +
checksums), and because it gives a natural, incremental path to compaction and
indexing using the same primitives. The read-amplification downside is
mitigated with bloom filters and a block cache (§6, §7). This decision is
recorded in ADR-0001 along with revisit criteria (e.g., if point-read latency
under production load cannot meet targets even with tuning, a B-tree or hybrid
design would be reconsidered for the primary key path only).

### 1.2 Keyspace model

Veyra does not implement separate storage "engines" per collection. Instead,
every collection and every index is a **keyspace**: a sorted byte-string key
range within one logical LSM instance per database, using key prefixing:

```
<keyspace-id>/<key> -> value
```

- Collection data keyspace: `C/<collectionID>/<_id>` → serialized document
  (at a given MVCC version, see §9).
- Index keyspace: `I/<indexID>/<encoded-field-values>/<_id>` → empty value or
  pointer (see `INDEXING_AND_AGGREGATION.md`).
- CDC change log keyspace: `X/<collectionID>/<LSN>` → change event.
- System metadata keyspace: `M/<key>` → database/collection/index catalog
  entries.

This keeps one WAL, one memtable, one SSTable set, and one compaction process
per database, instead of N independent engines — simpler operationally, and it
is how indexes stay crash-consistent with data (same WAL record covers both,
see §9.3).

## 2. Write-Ahead Log (WAL)

### 2.1 Purpose

Every mutation (including index updates belonging to the same logical write) is
appended to the WAL and fsync'd before the write is acknowledged. The WAL is
the single source of truth for durability; the memtable and SSTables are a
performance-oriented cache of WAL content.

### 2.2 On-disk format

WAL is a sequence of fixed-size-header, variable-length-body records, split
into segment files `wal-<segment-id>.log`, each capped at a configurable size
(default 64 MiB).

Record layout (little-endian):

```
+----------------+----------------+----------------+-----------------+----------+
| LSN (8 bytes)  | Length (4B)    | CRC32C (4B)     | RecordType (1B) | Payload  |
+----------------+----------------+----------------+-----------------+----------+
```

- `LSN`: monotonically increasing 64-bit sequence number, unique per node,
  assigned at append time. Also used as the CDC sequence number for events
  derived from this record.
- `CRC32C`: checksum over `RecordType + Payload`, verified on every read/replay.
- `RecordType`: `PUT`, `DELETE` (tombstone), `TXN_BEGIN`, `TXN_COMMIT`,
  `TXN_ABORT`, `INDEX_UPDATE`, `MANIFEST_CHECKPOINT`.
- `Payload`: for `PUT`/`DELETE`, contains keyspace key, MVCC commit timestamp
  (HLC), and (for `PUT`) the serialized document/value.

Multi-key transactions are represented as a `TXN_BEGIN` record, N `PUT`/
`DELETE` records tagged with the same transaction ID, and a single
`TXN_COMMIT` record. Recovery only applies records belonging to a transaction
whose `TXN_COMMIT` record is present and checksum-valid; an incomplete
transaction (no commit record, or truncated tail) is discarded entirely — see
§5.

### 2.3 Fsync policy

Default: fsync on every committing write (`TXN_COMMIT`/single-op `PUT`
record), prioritizing correctness. A configurable group-commit window (e.g.
1–5 ms) may batch concurrent commits into a single fsync for throughput; this
is a documented, opt-in trade-off (durability window equals the batching
window) and is off by default.

### 2.4 Segment rotation and retention

A segment is sealed when it reaches its size threshold; writes continue in a
new segment. A sealed segment may be deleted once:
1. All its records are reflected in a flushed SSTable referenced by the
   current manifest, **and**
2. No connected or recently-disconnected replica (within the configured
   replica retention window) still needs records in that segment.

## 3. Memtable

- Implemented as a **concurrent skip list** keyed by `(keyspace key, MVCC
  commit timestamp descending)`, allowing multi-version entries to coexist and
  the newest version to be found first.
- Writes acquire a lightweight latch only for the skip-list insert; readers are
  lock-free via the skip list's atomic pointer design (Go: implemented with
  `sync/atomic` pointers per node, not a global mutex around reads).
- Once a memtable reaches its size threshold (default 32 MiB), it is marked
  **immutable**, a new mutable memtable is swapped in atomically, and the
  immutable one is handed to the flush path.
- Up to one immutable memtable may be flushing while new writes go to the
  active memtable; a second immutable memtable queued beyond that causes
  writers to stall briefly (backpressure) until flush completes, bounding
  memory growth.

## 4. SSTables (Immutable Sorted Files)

### 4.1 File layout

An SSTable file (`*.sst`) is organized as:

```
[ Data Block 0 ][ Data Block 1 ] ... [ Data Block N ]
[ Bloom Filter Block ]
[ Index Block (block offsets + first key per block) ]
[ Footer (fixed size: index block offset/len, bloom block offset/len, format version, checksum) ]
```

- **Data block**: sorted run of key-value entries, each entry
  `varint(keyLen) | key | varint(valueLen) | value | MVCC timestamp`, compressed
  (optional, Snappy-compatible algorithm via Go's `compress/flate` or a
  dedicated block compressor — decision deferred to implementation milestone,
  default off for MVP to keep the format simple and auditable).
- **Bloom filter block**: one bloom filter per SSTable (or per data block for
  large tables), used to skip SSTables that cannot contain a given key (§6).
- **Index block**: binary-searchable list of `(first key of block, block
  offset, block length)` used to locate the data block for a key without
  scanning the whole file.
- **Footer**: fixed 64-byte trailer with offsets, a format version number, and
  a whole-file checksum, enabling format evolution (§10).

### 4.2 Flush

Flushing an immutable memtable writes a new SSTable (level 0) containing all
its entries in sorted key order, writes the bloom filter and index blocks,
fsyncs the file, then atomically updates the **manifest** to reference the new
SSTable and to record the WAL LSN up to which this flush is durable (the flush
checkpoint). Only after the manifest update is durable can the corresponding
WAL segments become eligible for deletion (§2.4).

## 5. Manifest

The manifest is the catalog of "what SSTables exist, at what level, and what
WAL LSN has been durably flushed." It is itself a small append-only log of
manifest edit records (`AddTable`, `RemoveTable`, `SetFlushCheckpoint`),
periodically compacted into a snapshot (`MANIFEST-<seq>`) plus a `CURRENT` file
pointing at the latest snapshot — analogous to RocksDB's `MANIFEST`/`CURRENT`
mechanism, reimplemented directly in Go for Veyra rather than reused.

Recovery (§8) reads `CURRENT` → loads the referenced manifest snapshot → opens
the SSTables it lists → replays WAL from the recorded flush checkpoint LSN
forward.

## 6. Bloom Filters

Each SSTable carries a bloom filter over all keys it contains (target false
positive rate 1%, sized at build time from the known key count). On a point
lookup, the engine checks the bloom filter before opening/seeking into an
SSTable's data blocks; a negative result guarantees the key is absent from
that table, letting most lookups skip most SSTables entirely. This is the
primary mitigation for LSM's read-amplification downside (§1.1).

## 7. Block Cache

An in-process LRU cache (sized in bytes, default proportional to configured
memory budget) keyed by `(file ID, block offset)` holding decompressed data
blocks. Hot data blocks (e.g., the upper levels of frequently queried indexes)
stay resident, keeping point-read latency close to the "cached" target in
`PRODUCT_SPEC.md` §8. Cache eviction is standard LRU; a future improvement
(not MVP) is a clock or LFU variant if benchmarks show LRU thrashing under
scan-heavy workloads.

## 8. Compaction

### 8.1 Strategy: Leveled compaction

Levels `L0..Ln`. `L0` holds flush output directly (files may have overlapping
key ranges, since each comes from a full memtable). `L1` and deeper levels hold
non-overlapping, sorted, size-bounded runs (each level target size is a fixed
multiple, default 10x, of the previous level).

- **L0 → L1 compaction** triggers when the number of L0 files exceeds a
  threshold (default 4), merging them with overlapping L1 files.
- **Ln → Ln+1 compaction** triggers when a level exceeds its size budget,
  picking one file (round-robin or least-recently-compacted) and merging it
  with overlapping files in the next level.
- Compaction is a background goroutine pool (bounded concurrency, default 1-2
  concurrent compactions) that merges sorted input files, drops obsolete
  versions and tombstones per §8.2, and writes new SSTables, followed by an
  atomic manifest update that adds the new files and removes the old ones.

Leveled compaction is chosen over size-tiered because it bounds read
amplification more predictably (fewer, non-overlapping files per level to
check) at the cost of higher write amplification, which fits Veyra's
read-sensitive targets in `PRODUCT_SPEC.md` §8. This trade-off is recorded in
ADR-0001.

### 8.2 Tombstones

A `DELETE` is stored as a tombstone entry (key + MVCC timestamp + a tombstone
marker, no value) rather than an immediate physical removal, so that:
- Older SSTable versions of the key are correctly shadowed during reads
  (newest version wins, including tombstones).
- The CDC log can distinguish "deleted" from "never existed" without a secondary
  lookup.

A tombstone is **physically dropped** during compaction only when it reaches
the bottommost level it could possibly shadow data in (i.e., no older version
of that key can survive below it) **and** it is older than the oldest open
MVCC snapshot/replication cursor that might still need to observe it (a
configurable safety margin, default matching the WAL replica-retention window).

## 9. Checksums, Crash Consistency, and MVCC Versioning

### 9.1 Checksums

- WAL records: CRC32C per record (§2.2).
- SSTable data blocks: CRC32C per block, verified on every block read, not
  just at open time.
- SSTable footer: whole-file checksum, verified at open.
- Manifest records: CRC32C per record, same torn-write handling as WAL.

### 9.2 Crash consistency

Because SSTables are immutable and only become visible via an atomic manifest
update, and the WAL is append-only with per-record checksums, there is no
window in which a crash can leave a *partially visible* SSTable or a
*partially applied* manifest edit: either the manifest update's record is
fully written and checksummed (then it's applied on recovery) or it isn't
(then it's ignored, and the pre-crash state — defined by the previous manifest
snapshot plus WAL replay — is reconstructed exactly). See §1.1 for why this
property drove the LSM choice over in-place B-tree pages.

### 9.3 MVCC versioning

Every stored key carries the HLC commit timestamp of the transaction that
wrote it (`engine/transaction`, see `TRANSACTIONS_AND_CONCURRENCY.md`).
Multiple versions of the same logical key can coexist across the memtable and
SSTables; reads at a given snapshot timestamp select the newest version with
`commit timestamp <= snapshot timestamp`. This is what allows index updates
and document updates in the same transaction to be WAL-logged and recovered
together with correct visibility, and is the same mechanism offline-sync
version vectors build on (`CDC_AND_REPLICATION.md`).

## 10. On-Disk Format Versioning

Every persistent file format (WAL record header, SSTable footer, manifest
record) carries an explicit format version number:

- WAL segment: a 1-byte version field in a small segment header at the start
  of each `wal-*.log` file.
- SSTable: version field in the fixed footer (§4.1).
- Manifest: version field in each manifest snapshot file.

`veyra-server` refuses to open a data directory containing a format version
newer than it understands, and supports reading (not necessarily writing) at
least one prior major format version to allow rolling upgrades. Format changes
that are not purely additive require an explicit offline migration tool
(`veyra-cli migrate`), documented per change — no silent in-place reinterpretation
of old bytes under a new format.

## 11. Recovery (cross-reference)

Full flow diagram in `SYSTEM_ARCHITECTURE.md` §8. Summary: load `CURRENT` →
open manifest snapshot → open referenced SSTables → replay WAL from the
manifest's recorded flush checkpoint LSN, verifying each record's checksum and
discarding anything from the first invalid/truncated record onward → engine
ready.

## 12. Background Maintenance Summary

| Task | Trigger | Goroutine pool |
|---|---|---|
| Memtable flush | Memtable size threshold | Dedicated flush worker (1) |
| L0→L1 / Ln→Ln+1 compaction | Level size/file-count threshold | Bounded compaction pool (default 2) |
| WAL segment GC | Flush checkpoint advances + replica retention satisfied | Runs inline after manifest update |
| Tombstone GC | During compaction, subject to §8.2 conditions | Part of compaction worker |
| Manifest snapshot/compaction | Manifest edit log size threshold | Dedicated manifest worker (1) |

All background workers are started and stopped with the owning database's
lifecycle and must respect `context.Context` cancellation on shutdown,
per the engineering standards.
