# Veyra — Frontend Design (Veyra Cloud Dashboard)

Status: Draft v1

## 1. Design Direction

A developer-infrastructure product (think the tone of a focused database/API
console, not a generic admin template): dense but legible data tables,
monospace for identifiers/queries/connection strings, dark-mode-first,
Tailwind + shadcn/ui components, Recharts for all time-series, Monaco for
query/pipeline editing, React Flow only for the Replication topology view.

**Every number on screen comes from a real backend API response.** No page
ships with hardcoded sample metrics in a production build; where no data
exists yet (new instance, no queries run yet), the UI shows an explicit empty
state, not a plausible-looking fake chart.

## 2. Information Architecture / Navigation

```
Organization
 └── Project
      ├── Overview
      ├── Databases
      │    └── [database] → Connection / Instance Config
      ├── Collections
      │    └── [collection] → Document Explorer
      ├── Query Explorer
      ├── Indexes
      ├── Change Streams
      ├── Replication
      ├── Performance
      ├── Security
      ├── Backups
      └── Settings
```

Project is the pivot of the left nav (matches the control-plane domain model
in `CLOUD_PLATFORM_DESIGN.md` §2); switching projects/orgs is a header-level
switcher, not nested inside each page.

## 3. Page Specifications

### 3.1 Overview
- **Purpose**: at-a-glance project health.
- **Content**: project summary card; per-database cluster health badges
  (`Running`/`Stopped`/`Provisioning`/`Failed`, from the lifecycle state in
  `CLOUD_PLATFORM_DESIGN.md` §3.2); storage usage and ops/sec sparklines per
  database; recent events feed (provisioning transitions, backup
  completions, replication state changes — sourced from the control plane's
  instance history, §3.2 of the cloud design doc).
- **Loading state**: skeleton cards per database.
- **Error state**: per-card retry affordance if that database's metrics
  endpoint is unreachable, rest of the page still renders.

### 3.2 Databases
- **List**: name, region, tier, status badge, created date.
- **Create flow**: name → region → instance tier → review → submit,
  mirroring `CLOUD_PLATFORM_DESIGN.md` §3.1 exactly; submit shows the
  `Pending → Provisioning` progression live (polling or server-sent
  updates) rather than a static spinner, with the actual state-machine
  value displayed.
- **Detail**: instance configuration (tier, region, resource limits),
  connection info tab (endpoint, TLS cert fingerprint, credential
  reveal-once/regenerate UI per §4.2 of the cloud design doc — regenerating
  requires a confirmation dialog, since it's a hard-to-reverse action for
  any connected application using the old credential after the grace
  period).

### 3.3 Collections
- **Collection browser**: list with document counts and approximate size
  (from index/collection statistics, `INDEXING_AND_AGGREGATION.md` §7);
  create/delete collection (delete requires typed confirmation of the
  collection name — destructive action).
- **Document explorer**: paginated document table (cursor-based, matching
  the wire protocol's pagination, `API_AND_SDK_SPEC.md` §6) with a JSON
  document editor (Monaco) for insert/edit; delete requires confirmation.
- **Loading/error states**: table skeleton rows; inline error banner with
  the server's structured error code/message (`API_AND_SDK_SPEC.md` §10) on
  failed fetch/write, not a generic "something went wrong."

### 3.4 Query Explorer
- Monaco editor for the JSON filter/aggregation input described in
  `QUERY_ENGINE_DESIGN.md` §2 and `INDEXING_AND_AGGREGATION.md` §9.
- Run button executes `Find` or `Aggregate`; results viewer (table + raw
  JSON toggle), execution time, and an **EXPLAIN** panel rendering the
  structured plan tree from `QUERY_ENGINE_DESIGN.md` §11 (access path,
  documents examined vs returned, per-operator timing) — rendered as a
  tree, not just dumped JSON.
- Query history: last N executed queries (client-side, per browser session
  initially; a persisted, per-project history is a documented future
  enhancement, not MVP).
- Aggregation pipeline editor: a stage-by-stage builder (add/remove/reorder
  `$match`/`$group`/... stages) that serializes to the same pipeline JSON
  Monaco edits directly — both views stay in sync against one underlying
  pipeline document.
- Error display: structured error code + message + (for query errors) the
  offending field path from validation (`QUERY_ENGINE_DESIGN.md` §3).

### 3.5 Indexes
- List: name, keys (field + direction, compound shown as ordered chips),
  unique flag, status (`Building`/`Ready`/`Dropping` per
  `INDEXING_AND_AGGREGATION.md` §2), usage count and last-used time (§7 of
  the same doc).
- Create index: field picker supporting compound key ordering, unique
  toggle; shows `Building` progress (document count processed vs
  collection total) rather than a blocking spinner, since backfill can take
  time on large collections.
- Delete index: confirmation dialog, explains the index will stop being
  used immediately and its data reclaimed in the background.

### 3.6 Change Streams
- Live event feed (via the dashboard's own change-stream subscription
  proxied through the control plane, `CLOUD_PLATFORM_DESIGN.md` §5): each
  event shows op type, collection, document ID, timestamp, and
  before/after diff (collapsed by default, expandable) per the event format
  in `CDC_AND_REPLICATION.md` §1.
- Filters: by collection, by op type.
- Checkpoint status: shows the dashboard's own subscription checkpoint
  (`seq`) and lets the user "replay from here" (re-subscribe with
  `ResumeAfter`) — a direct UI for `CDC_AND_REPLICATION.md` §5, with a
  clear error state if the requested checkpoint is outside retention
  (`CodeCheckpointTooOld`).
- Backpressure indicator: if the dashboard's own subscription is paused per
  `CDC_AND_REPLICATION.md` §8, show that explicitly rather than just
  appearing to stop updating.

### 3.7 Replication
- **Topology view** (React Flow): primary node with edges to each replica,
  edge label showing current lag (from `CDC_AND_REPLICATION.md` §9.4);
  node color reflects health status.
- Replica health table: applied LSN, lag (count + estimated time), connection
  status, last health heartbeat.
- Synchronization status (for offline-sync-enabled deployments): per-peer
  last sync time, pending local changes, conflict count
  (`CDC_AND_REPLICATION.md` §10.4).
- Conflict inspection: list of recently resolved conflicts (document ID,
  both versions' timestamps/node IDs, which one won) — read-only visibility
  into the LWW resolver's decisions, not a merge UI (MVP has no manual
  merge resolution, matching the documented default-LWW-only scope).

### 3.8 Performance
- Throughput charts (ops/sec, read vs write) and query latency charts
  (p50/p95/p99) — Recharts time series, time-range selector.
- Slow queries table: sourced from execution statistics
  (`QUERY_ENGINE_DESIGN.md` §10) above a configurable threshold, with a
  link into Query Explorer pre-filled with that query for re-running with
  EXPLAIN.
- Storage metrics: data size, WAL size, compaction status (active/idle,
  recent compaction throughput) from `STORAGE_ENGINE_DESIGN.md` §8/§12.
- Connection metrics: active connections, connection limit, recent
  rejections (quota/allowlist).

### 3.9 Security
- Users (data-plane credentials) and Roles (RBAC grants, §7 of
  `DEPLOYMENT_AND_SECURITY.md`); API keys (control-plane scope, §2 of the
  cloud design doc) listed separately from database users to avoid
  conflating the two credential types.
- Credentials: reveal-once/regenerate UI (shared component with the
  Databases → Connection tab, §3.2).
- IP allowlisting: CIDR list editor with validation; a "will this lock me
  out" warning if the current user's detected IP isn't covered.
- Access policies: a read-only summary of effective RBAC grants per
  project member — editing roles happens on the member/invite management
  page, not duplicated here.

### 3.10 Backups
- Backup history: timestamp, size, status (`Pending`/`Verified`/`Failed`),
  snapshot LSN/HLC timestamp.
- Create backup: manual trigger button; schedule editor (cron-like) for
  automatic backups.
- Restore: select a backup → confirm (destructive-adjacent action: clearly
  states whether restore targets a new instance or overwrites the current
  one, per `DEPLOYMENT_AND_SECURITY.md` §12.2) → progress tracking.
- Backup status surfaces the integrity verification result (§12.3 of the
  deployment doc) explicitly, not just "backup complete."

### 3.11 Settings
- Project settings (name, members/invites).
- Database configuration (resource tier change — a provisioning-driven
  action, shows the same lifecycle progress UX as creation).
- Region (display only post-creation; region is not changeable in MVP,
  stated explicitly rather than offering a control that would fail).
- Connection settings (TLS requirements, connection limit, idle timeout).

## 4. Reusable Components

- `StatusBadge` (lifecycle/health states, one shared color/label mapping
  used everywhere a state machine value is shown — Databases list,
  Overview, Replication health, Backup status).
- `MetricChart` (Recharts wrapper: consistent axis formatting, time-range
  selector, loading/empty/error states built in once).
- `JsonEditor` (Monaco wrapper used by Document Explorer, Query Explorer,
  Pipeline Editor).
- `ConfirmDestructiveAction` dialog (typed-confirmation pattern for delete
  collection/index/instance, credential regeneration, restore-over-existing).
- `CursorPaginatedTable` (shared pagination logic matching the wire
  protocol's cursor tokens, used by Document Explorer and any future
  listing view).
- `CodeMirrorConnectionString` (read-only, redaction-aware display of
  connection URLs — never renders a raw credential inline, matching
  `API_AND_SDK_SPEC.md` §2's redaction rule in the UI layer too).

## 5. Loading and Error State Conventions

- **Loading**: skeleton components matching the eventual content's shape
  (not a generic spinner for anything that renders a table/chart/list).
- **Empty**: distinct from loading and error — e.g. "No slow queries in
  this range" vs a failed fetch; empty states include the relevant
  next-action link (e.g. "Create your first index" on an empty Indexes
  page).
- **Error**: every API error surfaces its structured code
  (`API_AND_SDK_SPEC.md` §10) and message; retryable errors
  (`CodeUnavailable`) show a retry button, non-retryable ones
  (`CodeUnauthorized`) show the appropriate next step (e.g. "contact your
  project admin").

## 6. Frontend/Backend Integration

- All dashboard data flows through the `veyra-cloud` REST API (§5 of
  `CLOUD_PLATFORM_DESIGN.md`), never directly to a `veyra-server` data-plane
  gRPC endpoint from the browser — keeping one authorization path
  (`DEPLOYMENT_AND_SECURITY.md` §10) and one place to redact/secure
  credentials.
- Live views (Change Streams, Overview's recent events, Replication lag)
  use a streaming transport (Server-Sent Events or a WebSocket bridge over
  the REST API) rather than polling where the underlying data is itself a
  stream (`Watch`, replication health heartbeats) — polling is used only for
  state that is genuinely poll-appropriate (provisioning status during
  create flow, §3.2).
- API client code is generated/shared from the same `internal/protocol`
  definitions where practical (e.g. a generated TypeScript-free JS client
  from the REST OpenAPI spec the control plane exposes), avoiding hand-kept
  duplicate request/response shapes between Go and the dashboard.
