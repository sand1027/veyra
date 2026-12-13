# Veyra — Local Development

## Prerequisites

- Go 1.26+ (the module targets the latest stable toolchain; `go build`
  will fetch a matching toolchain automatically if your local `go` is
  older, per Go's standard toolchain management — no manual install
  required).
- Node.js 20+ and npm, for the dashboard.
- Docker and Docker Compose, **optional** — only needed if you want to
  run the stack in containers instead of directly.

## Running without Docker

Backend:

```bash
go run ./cmd/veyra-server
# listens on :8080 by default; see Configuration below.
```

Frontend (in a second terminal):

```bash
cd dashboard/nextjs
npm install   # first time only
npm run dev
# listens on :3000, talks to the backend at http://127.0.0.1:8080 by default
```

Or run both together:

```bash
scripts/dev.sh
```

Verify connectivity:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/version
curl http://localhost:8080/metrics   # Prometheus exposition format
curl http://localhost:3000/api/status  # dashboard's view of the backend
```

Open `http://localhost:3000` — the Overview page's "veyra-server" card
should show `running` with real version/build info pulled live from the
backend. Stop the backend and refresh: the card switches to an explicit
"unreachable" state (never a stale or fabricated "running" status).

## Running with Docker Compose

```bash
docker compose up --build
```

- `veyra-server`: `http://localhost:8080`
- `dashboard`: `http://localhost:3000`

Data persists in the named volume `veyra-data` across container
restarts (`docker compose restart veyra-server` keeps the same volume).
Tear down and remove the volume with `docker compose down -v`.

Both images are also used as the build reference for what a
self-hosted deployment would run (`deployments/docker/`); production/
cloud provisioning is explicitly out of scope for this implementation
phase (see `docs/PRODUCT_SPEC.md` §11, project brief §6).

## Configuration

All configuration is environment-driven (`internal/config`); there are
no hardcoded credentials or connection strings anywhere in the backend.

| Variable | Default | Purpose |
|---|---|---|
| `VEYRA_ENVIRONMENT` | `development` | Free-form label; `production` switches the default log format to JSON. |
| `VEYRA_HTTP_ADDR` | `:8080` | Address the administrative/health HTTP server listens on. |
| `VEYRA_DATA_DIR` | `./data` | Reserved for the storage engine (Milestone 3); not yet used. |
| `VEYRA_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |
| `VEYRA_LOG_FORMAT` | `text` | `text` (human-readable) or `json` (machine-parseable). |
| `VEYRA_SHUTDOWN_TIMEOUT` | `10s` | Bound on graceful shutdown. |
| `VEYRA_METRICS_ENABLED` | `true` | Toggles `/metrics`. |
| `VEYRA_TRACE_EXPORTER` | *(unset = no-op)* | `stdout` enables local span inspection. |
| `VEYRA_API_BASE_URL` *(dashboard, server-side only)* | `http://127.0.0.1:8080` | Backend base URL the dashboard's API routes call. |

## Tests

```bash
scripts/test.sh
```

runs, in order: `go vet`, `go build`, `go test -race ./...`,
frontend lint, frontend unit tests (Vitest + Testing Library), and the
frontend production build — the same steps CI runs
(`.github/workflows/ci.yml`), plus a Docker Compose smoke test in CI
that this script does not run locally by default (it requires Docker).

Run just the backend or frontend suite:

```bash
go test -race ./...
cd dashboard/nextjs && npx vitest run
```

## Project Layout

See `docs/IMPLEMENTATION_ROADMAP.md` §3 for the full target monorepo
structure and `docs/SYSTEM_ARCHITECTURE.md` §3 for module boundary
rules. As of Milestone 1:

```
cmd/veyra-server/      entrypoint: config -> logging/metrics/tracing -> HTTP app lifecycle
cmd/veyra-cli/          operator CLI (version command only so far)
internal/config/        environment-driven configuration + validation
internal/observability/ logging (slog), metrics (Prometheus), tracing (OpenTelemetry)
internal/protocol/admin/ JSON contract for the administrative HTTP API
internal/server/        HTTP handler + application lifecycle (startup, graceful shutdown)
internal/buildinfo/     version/commit metadata (ldflags-settable)
dashboard/nextjs/        Next.js console (JavaScript/JSX, Tailwind, no TypeScript)
deployments/docker/      Dockerfiles for local Docker Compose use
```

The storage engine, query engine, indexing, aggregation, transactions,
CDC, replication, and sync packages under `internal/engine/` are added
starting Milestone 2/3, per the roadmap — they do not exist yet, and
nothing in this repository claims otherwise.

## Known Limitations at This Milestone

- There is no persistence yet: `VEYRA_DATA_DIR` is accepted but unused.
- The administrative HTTP API has no authentication (added when
  Milestone 9/13 introduce credentials and RBAC).
- `/readyz` is currently equivalent to `/healthz` (no subsystem checks
  exist yet to report on).
- The Docker image has no built-in health check command (noted in
  `docker-compose.yml`); use `curl http://localhost:8080/readyz` or the
  dashboard to check status manually.
- The dashboard only implements the Overview page; all other
  navigation items are visibly marked "soon" rather than linking to
  pages with placeholder or fabricated content.
