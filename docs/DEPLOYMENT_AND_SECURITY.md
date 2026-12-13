# Veyra — Deployment and Security

Status: Draft v1

## 1. Local Deployment

`veyra-server` run directly (`go run ./cmd/veyra-server` or the built
binary) with a local data directory, listening on `localhost:7000` by
default. TLS is off by default for loopback-only listeners (explicit opt-in
to enable it even locally), to keep local development frictionless without
weakening the "no plaintext on non-loopback" rule in §4.

## 2. Docker Deployment

A reference `docker-compose.yml` runs:
- One `veyra-server` primary with a named volume for its data directory.
- Optionally N `veyra-server` replicas (profile-gated, off by default).
- A Prometheus container scraping the server(s)' `/metrics`.
- A Grafana container with a pre-provisioned Veyra dashboard
  (`deployments/grafana/`).

This is the same image used by the AWS driver in Veyra Cloud
(`CLOUD_PLATFORM_DESIGN.md` §3.3), so local Docker behavior is representative
of cloud behavior, not a separate code path.

## 3. Self-Hosted Deployment

Operators run `veyra-server` directly on their own hosts/VMs (systemd unit
provided in `deployments/systemd/`) or via the Docker Compose reference
(§2) adapted to their infrastructure. Self-hosted operators are responsible
for their own TLS certificates, backup scheduling (via `veyra-cli backup`,
cron-driven), and monitoring (bring their own Prometheus/Grafana, scraping
the same `/metrics` endpoint cloud uses).

## 4. AWS Deployment (Veyra Cloud)

Per `CLOUD_PLATFORM_DESIGN.md` §3.3's AWS driver: `veyra-server` instances
run on ECS/Fargate (or EC2; finalized at implementation time) with
per-instance EBS volumes, in a VPC with security groups scoped per instance
and per project's IP allowlist. The `veyra-cloud` control plane itself runs
as its own AWS service (ECS/Fargate), fronted by a load balancer terminating
TLS for the dashboard/REST API.

## 5. TLS

- **Data plane**: TLS mandatory for any non-loopback listener. Certificates
  are operator-provided for self-hosted deployments; cloud-issued
  certificates are provisioned automatically per instance (ACM-issued or
  equivalent) and rotated before expiry without requiring a connection
  string change (SNI-based routing to the current certificate).
- **Control plane**: TLS mandatory for all deployments (dashboard and REST
  API are never served over plaintext outside local development of the
  control plane itself).
- **Node-to-node (replication)**: TLS mandatory between primary and replica
  once either is non-loopback, using the same certificate infrastructure as
  client connections.

## 6. Authentication

- **Data plane**: per-database username/password credentials (§3 of
  `API_AND_SDK_SPEC.md`), stored as salted, strongly-hashed secrets
  (argon2id) in the database's own `M/` metadata keyspace — credentials for
  a self-hosted database are *not* stored in any external system, so a
  self-hosted deployment has no control-plane dependency for auth.
- **Control plane**: account password hashing (argon2id) plus API keys
  (random high-entropy tokens, stored hashed, shown once at creation).

## 7. Authorization (RBAC)

A single role model, evaluated by the shared `internal/auth` policy engine
(`SYSTEM_ARCHITECTURE.md` §2.4), applied at two scopes:
- **Control-plane scope** (org/project): `Owner`, `Admin`, `Developer`,
  `ReadOnly` (`CLOUD_PLATFORM_DESIGN.md` §2).
- **Data-plane scope** (database/collection): `DBAdmin` (schema/index/user
  management), `ReadWrite`, `ReadOnly`, each grantable per-database or
  per-collection.

A cloud database's data-plane roles are provisioned by the control plane
based on the project's RBAC (§`CLOUD_PLATFORM_DESIGN.md` §5); a self-hosted
database's roles are managed directly via `veyra-cli` / the data-plane admin
API, with no control-plane involvement.

## 8. Credential Rotation

Covered operationally in `CLOUD_PLATFORM_DESIGN.md` §4.2 (cloud). For
self-hosted, `veyra-cli user rotate-password <user>` issues a new credential
with the same grace-period-overlap behavior, implemented identically in
`internal/auth` so cloud and self-hosted share one rotation implementation.

## 9. Network Access Controls

- IP allowlisting (CIDR-based) enforced at both the network layer (security
  group / firewall rule, cloud only) and the application layer (checked on
  every new connection by `veyra-server`, both cloud and self-hosted) —
  defense in depth, and the only layer available to self-hosted operators
  without cloud-managed security groups.
- Per-instance connection limits enforced by `veyra-server` regardless of
  deployment mode (§`CLOUD_PLATFORM_DESIGN.md` §4.2).

## 10. Tenant Isolation (Cloud)

- Each provisioned instance runs in its own container/process with its own
  data volume — no shared mutable state between tenants' instances (no
  shared database process, no shared filesystem).
- The control plane's proxied dashboard actions (`CLOUD_PLATFORM_DESIGN.md`
  §5) always resolve to the authenticated user's own project's instances;
  cross-tenant access is prevented by the same RBAC check used for direct
  API calls, not a separate dashboard-only check (one authorization path,
  not two that could drift).
- Network isolation: per-instance security groups restrict inbound traffic
  to the instance's own allowlist; instances cannot reach each other's data
  ports by default.

## 11. Resource Quotas

Covered in `CLOUD_PLATFORM_DESIGN.md` §7. Enforced at both control-plane
(provisioning-time checks) and data-plane (`veyra-server` hard limits)
layers.

## 12. Backup and Restore

### 12.1 Backup

A backup is a consistent point-in-time snapshot: the manifest's current
SSTable set plus the WAL position at snapshot time
(`STORAGE_ENGINE_DESIGN.md` §5), copied to durable storage (S3 for cloud,
operator-chosen target for self-hosted) along with a backup manifest file
recording: snapshot LSN/HLC timestamp, list of included files with their
checksums, format version, and a checksum of the manifest itself.

- **Manual backups**: triggered via dashboard or `veyra-cli backup create`.
- **Scheduled backups**: control-plane-driven cron-like schedule per
  instance (cloud); `veyra-cli`-driven cron job for self-hosted.
- Taking a backup does not block writes: it uses the same manifest-snapshot
  + "files referenced by this manifest version" mechanism that normal
  compaction already maintains, so a backup is a consistent read of
  already-immutable files, not a stop-the-world copy.

### 12.2 Restore

Restoring creates a **new** data directory (or new instance, in cloud) from
a backup manifest: copy the referenced files, then replay any WAL segments
newer than the backup's snapshot LSN if they were also captured (continuous
backup mode — a documented future enhancement; MVP backups are
snapshot-only, restore returns to exactly the snapshot's point in time, not
to "now").

### 12.3 Backup Integrity Verification

`veyra-cli backup verify <backup-id>` re-checksums every file against the
backup manifest and confirms the manifest's own checksum, without needing a
full restore — run automatically after every backup completes, with failures
surfaced immediately (a backup that fails verification is flagged, not
silently trusted).

### 12.4 Recovery Testing

A scripted, repeatable "restore drill" (`scripts/restore-drill.sh`) restores
the most recent backup into a scratch directory and runs a basic data
integrity check (document count, sample checksum comparison against the
source) — intended to be run on a schedule (cloud: control-plane-triggered;
self-hosted: operator cron) so restore correctness is continuously validated
rather than assumed.

## 13. Secrets Management

- Server-side secrets (TLS private keys, instance registration tokens,
  control-plane database credentials to its own system database) are
  supplied via environment variables or mounted files, never committed to
  the repository or baked into container images.
- Cloud: secrets are stored in AWS Secrets Manager (or equivalent) and
  injected into the running instance's environment at start time by the
  provisioning driver.
- No secret is ever written to a log line, metric label, or trace attribute
  — enforced by a lint/review checklist item and, where feasible, a
  structured-logging helper that redacts known secret-shaped fields by
  construction.

## 14. Disaster Recovery

- **Cloud**: control-plane metadata (§1 of `CLOUD_PLATFORM_DESIGN.md`) is
  itself backed up on the same schedule/mechanism as any other instance
  (§12), stored in a different availability zone/region from the primary
  system database. A full region loss recovery procedure is documented
  (restore control-plane system database in a new region, re-provision
  data-plane instances from their own latest backups) but is **not** an
  automated one-click operation in MVP — stated explicitly rather than
  implied.
- **Self-hosted**: disaster recovery is the operator's responsibility,
  supported by the backup/restore and verification tooling in §12, with a
  documented runbook (`docs/runbooks/disaster-recovery.md`, to be written
  during the implementation phase covering backups) rather than an
  automated system.
