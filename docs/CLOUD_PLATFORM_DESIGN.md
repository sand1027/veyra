# Veyra — Cloud Platform Design

Status: Draft v1

## 1. Control Plane / Data Plane Separation

- **Control plane** (`veyra-cloud`): owns accounts, organizations, projects,
  instance lifecycle metadata, credentials, policies, usage, and backup
  scheduling. Stateless HTTP service(s) backed by its own metadata store.
- **Data plane**: one or more `veyra-server` processes per provisioned
  instance, doing the actual database work. The data plane has no knowledge
  of accounts/billing — it only knows about databases, collections, and the
  credentials/roles granted on them (pushed to it by the control plane at
  provisioning/update time).

This mirrors the boundary already drawn in `SYSTEM_ARCHITECTURE.md` §3: the
control plane only ever talks to a `veyra-server` instance over the same
gRPC data-plane API any other client uses, plus a narrow administrative gRPC
surface for lifecycle control (start/stop/health/credential-push), defined in
`internal/provisioning`'s driver interface.

### 1.1 Control plane metadata storage

The control plane stores its own metadata (accounts, orgs, projects,
instance records, usage counters, backup records) in a dedicated Veyra
"system" database instance rather than an external RDBMS. This is a
deliberate dogfooding decision — see ADR-0008 for the full trade-off
analysis, including the bootstrapping risk it introduces (the control plane
depends on the thing it provisions) and the mitigation (the system database
runs as a manually-provisioned, highly available, directly-monitored instance
outside the self-service provisioning path, with its own dedicated backup
schedule).

## 2. Account Management

- **Accounts**: email + password (hashed with a strong KDF, e.g. bcrypt/
  argon2) or future SSO; email verification required before provisioning
  access.
- **Organizations**: top-level billing/ownership boundary; an account can
  belong to multiple organizations with different roles.
- **Projects**: a grouping of database instances within an organization
  (e.g. "production", "staging"), the unit most RBAC policies and API keys
  are scoped to.
- **API keys**: project-scoped, created/revoked from the dashboard, used for
  programmatic control-plane access (not for data-plane connections, which
  use database credentials — see §4).
- **RBAC roles** (control-plane scope): `Owner`, `Admin`, `Developer`,
  `ReadOnly`, applied at the organization or project level; evaluated by the
  shared `internal/auth` policy engine (`SYSTEM_ARCHITECTURE.md` §2.4), the
  same engine the data plane uses for database-level RBAC
  (`DEPLOYMENT_AND_SECURITY.md` §"Authorization").

## 3. Database Provisioning

### 3.1 User flow

1. Create a project.
2. Choose a database name (unique within the project).
3. Choose a deployment region (from regions the provisioning backend
   supports — initially one AWS region, more added as infra is validated).
4. Choose an instance configuration (CPU/memory/storage tier; MVP offers a
   small fixed set of tiers rather than arbitrary sizing).
5. Submit — control plane creates an instance record in `Pending` and
   enqueues a provisioning job.
6. On success, the user receives connection credentials (§4) and the
   instance transitions to `Running`.
7. The user connects with the Go SDK using the issued `veyra://` URL.

### 3.2 Lifecycle state machine

```mermaid
stateDiagram-v2
    [*] --> Pending
    Pending --> Provisioning
    Provisioning --> Running
    Provisioning --> Failed
    Failed --> Provisioning: retry (bounded attempts, backoff)
    Failed --> Deleting: user cancels after exhausted retries
    Running --> Stopped: user stop
    Stopped --> Running: user start
    Running --> Deleting: user delete
    Stopped --> Deleting: user delete
    Deleting --> [*]
```

Each transition is a recorded, timestamped event in the instance's history
(visible in the dashboard's instance detail view), not just a mutable status
field, so provisioning failures and retries are auditable.

### 3.3 Provisioning backend

`internal/provisioning` defines a `Driver` interface
(`Create`, `Start`, `Stop`, `Delete`, `HealthCheck`) with two implementations:
- **Docker driver** (used for self-hosted "cloud-like" setups and for local
  development/testing of the control plane itself): runs `veyra-server` as a
  Docker container with a dedicated volume.
- **AWS driver** (production Veyra Cloud): provisions a `veyra-server`
  instance via ECS/Fargate (or EC2, decision left to the implementation
  milestone based on cost/operational-simplicity trade-off) with an
  EBS-backed data volume, a security group scoped to the instance, and
  registers it with the control plane's health-check loop.

Retries on `Failed` are bounded (default 3 attempts, exponential backoff);
exhausting retries surfaces a clear, actionable error to the user rather than
leaving the instance stuck in `Provisioning`.

## 4. Connection Management

### 4.1 Endpoint format

```
veyra://<cluster-id>.<region>.veyra.example:7000/<database>
```

Issued at provisioning time, unique per instance, resolvable via DNS to the
instance's current network location (so the backing node can move — e.g.
after a restart on new infrastructure — without changing the connection
string).

### 4.2 Credentials

- Generated at provisioning time: a database-scoped username/password pair,
  shown to the user exactly once in the dashboard (standard "reveal once"
  secret pattern) and available for regeneration (not re-display) afterward.
- TLS is mandatory on all cloud endpoints; the connection URL's TLS
  parameters and the server's certificate are provided through the
  dashboard's "Connection" tab, never embedded in a plain-text log.
- **Credential rotation**: issuing a new credential invalidates the old one
  after a configurable grace period (default 24h) to allow a running
  application to roll over without downtime; both credentials are valid
  during the grace period.
- **Connection limits**: a configurable max-concurrent-connections per
  instance, enforced by `veyra-server` itself (not just the control plane),
  with the current count exposed as a metric.
- **IP allowlisting**: project- or instance-level CIDR allowlist, enforced
  at the network layer (security group/firewall rule pushed by the
  provisioning driver) and re-checked at the application layer on connect as
  defense in depth.
- Credentials and connection secrets are never written to control-plane
  request logs, dashboard browser console logs, or the connection URL's
  query string (they're exchanged via the authentication handshake, not the
  URL — see `API_AND_SDK_SPEC.md` §"Authentication Protocol").

### 4.3 Connection health

The control plane's monitoring aggregator (§6) tracks per-instance active
connection count, recent connection failures, and TLS handshake errors,
surfaced in the dashboard's Overview and Security views.

## 5. Database Management (dashboard-facing control-plane APIs)

The control plane exposes REST endpoints that proxy to the target
`veyra-server` instance's data-plane gRPC API (collection CRUD, document
CRUD, query, index management) using control-plane-issued, project-scoped
credentials — so the dashboard never needs the end-user's own database
credentials, and all actions taken from the dashboard are additionally
authorized against the user's control-plane RBAC role (§2) before being
proxied. This is the mechanism behind every "Collections", "Query Explorer",
and "Indexes" dashboard page described in `FRONTEND_DESIGN.md`.

## 6. Monitoring

The monitoring aggregator scrapes each instance's Prometheus `/metrics`
endpoint (`internal/observability`) on an interval (default 15s) and:
- Stores recent time-series data (short retention, e.g. 7 days, in the
  system database per §1.1) for dashboard charts.
- Forwards/exposes the same metrics for a longer-retention, operator-managed
  Prometheus + Grafana stack (`DEPLOYMENT_AND_SECURITY.md`,
  self-hosted/cloud infra), so the dashboard's own charts and an
  operator's Grafana dashboards are reading the same underlying numbers —
  no separate, divergent metrics pipeline.

Metrics surfaced (full list and sourcing in `FRONTEND_DESIGN.md` §Performance
and §Overview): ops/sec, read/write throughput, query latency percentiles,
storage utilization, memory usage, active connections, slow queries, index
usage, WAL size, compaction status, replication lag, CDC consumer status —
all sourced from the running instance's real metrics, never fabricated
(engineering standard #2).

## 7. Usage Tracking and Resource Quotas

- Usage counters (storage bytes, document count, data-plane requests,
  CDC/replication bandwidth) are accumulated per instance from the same
  metrics stream (§6) and attributed to the owning project/organization for
  the usage dashboard and (future) billing.
- Resource quotas (max storage, max connections, max instances per project)
  are enforced at two points: the control plane rejects actions that would
  exceed a quota (e.g. "create instance" when at the project's instance
  limit), and `veyra-server` itself enforces hard connection/storage limits
  pushed to it at provisioning time, so quota enforcement doesn't depend
  solely on well-behaved control-plane callers.

## 8. Billing Architecture (future-ready, not charging anyone yet)

- Usage counters (§7) are the metering substrate billing would consume.
- The control plane's domain model includes a `BillingAccount` entity
  (payment method reference, plan tier) and an append-only `UsageLedger`
  per instance, designed now so that wiring in an actual payment processor
  (e.g. Stripe) later is an additive integration, not a data-model rework.
- No payment collection, invoicing, or plan enforcement is implemented in
  MVP — explicitly out of scope per `PRODUCT_SPEC.md` §11.

## 9. Backups (control-plane orchestration; mechanism in `DEPLOYMENT_AND_SECURITY.md`)

- The control plane schedules backups (manual, on-demand via dashboard, or a
  per-instance cron-like schedule) by calling the target instance's backup
  API (`internal/backup`, `API_AND_SDK_SPEC.md` §"Administrative APIs").
- Backup records (location, size, checksum, status) are stored in the
  control plane's metadata store (§1.1) and surfaced in the dashboard's
  Backups view, with restore initiated the same way (control plane calls the
  instance's restore API, or provisions a new instance from a backup).

## 10. Instance Registration, Authentication, and Health (control plane ↔ data plane)

1. On provisioning, the driver (§3.3) starts a `veyra-server` process
   configured with a control-plane-issued **instance token** (via
   environment variable / mounted secret, never baked into an image).
2. The instance registers itself with the control plane's registration
   endpoint using that token, which the control plane validates against the
   instance record it created — establishing mutual trust without the
   instance needing long-lived control-plane credentials beyond the
   single-use registration token (replaced with a rotating session
   credential after registration).
3. The instance then responds to control-plane health checks (gRPC) and
   periodically reports metrics (§6) and replication/CDC status.
4. If an instance fails health checks beyond a threshold, the control plane
   marks it unhealthy in the dashboard and, depending on the failure mode,
   either restarts it (driver-level) or surfaces it for operator
   intervention — automatic recovery scope is intentionally limited in MVP
   (restart-on-crash only; no automatic re-provisioning of a instance with
   corrupted storage, which requires a human decision about backup restore).
