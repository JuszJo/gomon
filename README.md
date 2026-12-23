# Gomon — Distributed API & Uptime Monitor

Gomon is a self-hostable API reliability and uptime monitoring backend written in Go. It schedules HTTP/HTTPS health checks on configurable intervals and collects uptime timelines, latency percentiles, and status history per project and monitor.

<!-- TODO: Add a dashboard/UI screenshot here, e.g. ![Gomon Dashboard](docs/screenshot.png) -->

![Monitor dashboard](https://api-reliability-frontend.vercel.app/hero.png)

### Features

- **Project & Monitor Management** — Organize monitors under projects with custom headers, query parameters, expected status codes, timeouts, and per-project limits.
- **Transactional Outbox Scheduling** — Monitor changes are atomically persisted in PostgreSQL (`outbox_jobs`) and dispatched via `LISTEN/NOTIFY` with retry and stale-lock recovery.
- **Distributed Worker Execution** — Concurrent BullMQ workers execute checks, follow safe same-host redirects, and categorize DNS, TLS, timeout, and network errors.
- **Analytics & Uptime Timelines** — Built-in endpoints for window stats (`p50`/`p95`/`p99`, uptime %), time-series charts, and bucketed uptime status (`up`, `down`, `degraded`, `no_data`).
- **SSRF Protection** — Dial-time IP validation blocks private, loopback, link-local, CGNAT, and reserved ranges across both initial requests and redirect hops.

---

## Architecture

```
Frontend / Client ──▶ API (:8080) ──▶ PostgreSQL (app + outbox_jobs)
                                              │
                                    LISTEN/NOTIFY + poll
                                              ▼
                       Workers (Runner) ◀── BullMQ (Postgres backend) ◀── Outbox Dispatcher
```

- **Frontend / Client** — Consumes the REST API using Bearer JWT authentication (`24h` token TTL).
- **API (`cmd/api`)** — Handles auth, project/monitor CRUD, analytics queries, and transactional outbox writes.
- **PostgreSQL** — Stores users, projects, monitors, check results, `outbox_jobs`, and BullMQ queue state (`bullmq` schema).
- **Outbox Dispatcher (`cmd/outbox`)** — Listens for `outbox_jobs` inserts (`LISTEN/NOTIFY` + 30s fallback poll) and syncs BullMQ repeat schedulers.
- **Queue (BullMQ on Postgres)** — Manages repeatable monitor schedules and job distribution.
- **Workers (`cmd/runner`)** — Pulls jobs from BullMQ (default concurrency `10`), runs HTTP checks, and writes `check_results`.

---

## Quick Start

### Prerequisites

- **Go** `1.27+`
- **PostgreSQL** `18+` (uses `uuidv7()` in migrations)
- **[Goose](https://github.com/pressly/goose)** (for running database migrations)

<!-- TODO: Add a docker-compose.yml to the repo root so users can start Postgres + API + Outbox + Runner with `docker compose up`. -->

### Run Locally

1. **Configure environment variables:**

   ```bash
   cp .env.example .env
   # Edit .env with your PostgreSQL connection string and a strong JWT_SECRET
   ```

2. **Apply database migrations:**

   ```bash
   export GOOSE_DRIVER="postgres"
   export GOOSE_MIGRATION_DIR="db/migrations"
   export GOOSE_DBSTRING="postgresql://postgres:postgres@localhost:5432/test_db"
   goose up
   ```

3. **Start all three services** (in separate terminals):

   ```bash
   go run ./cmd/api      # HTTP API on :8080
   go run ./cmd/outbox   # Outbox dispatcher
   go run ./cmd/runner   # Check runner worker
   ```

4. **Verify the API is up:**

   ```bash
   curl http://localhost:8080/healthz
   # ok
   ```

---

## Configuration

All three binaries read from `.env` (via `godotenv`) or process environment variables. See [`.env.example`](.env.example).

> **Note:** Every variable in the table below is currently required at startup by `cmd/config/config.go` (`log.Panicf` if empty).

| Variable | Description | Required | Example |
| :--- | :--- | :--- | :--- |
| `DATABASE_URL` | PostgreSQL connection string for queries and BullMQ | Yes | `postgresql://postgres:postgres@localhost:5432/test_db` |
| `DATABASE_LISTENER_URL` | Direct PostgreSQL connection string for `LISTEN/NOTIFY` (avoid transaction poolers here) | Yes | `postgresql://postgres:postgres@localhost:5432/test_db` |
| `JWT_SECRET` | Secret key used to sign and verify Bearer JWTs | Yes | `replace-with-32+-byte-random-secret` |
| `APP_ENV` | Runtime mode; `development` enables `POST /test/outbox` | Yes | `development` |
| `PG_PROVIDER` | Set to `supabase` to use `pgx.QueryExecModeExec` for Supavisor compatibility; otherwise `local` | Yes | `local` |
| `LISTENER_TABLE` | Postgres `LISTEN` channel name for outbox notifications | Yes | `outbox_jobs` |
| `WORKER_QUEUE_NAME` | BullMQ queue name consumed by `cmd/runner` (`monitor` or `outbox_test`) | Yes | `monitor` |
| `SERVER_MODE` | Set to `"true"` to expose `:3000/healthz` on `outbox` and `runner` | Yes | `false` |

---

## Self-Hosting in Production

- **Migrations:** Run `goose up` against your production database before rolling out new binaries.
- **HTTPS:** Terminate TLS in front of `cmd/api` (`:8080`) using a reverse proxy (Caddy, Nginx, Traefik, or a cloud load balancer).
- **JWT Secret:** Generate a high-entropy secret (at least 32 random bytes):
  ```bash
  openssl rand -base64 32
  ```
- **Environment Mode:** Set `APP_ENV=production` so dev-only test routes (`/test/outbox`) are disabled. Set `SERVER_MODE=true` on `outbox` and `runner` if your orchestrator needs HTTP `/healthz` probes on `:3000`.
- **Backups:** Schedule regular `pg_dump` or managed snapshots of PostgreSQL (note that `check_results` grows continuously with monitor frequency).
- **Upgrading:** Build new binaries (`./build-prod.sh`, `./build-outbox.sh`, `./build-worker.sh`), run `goose up`, and restart `api`, `outbox`, and `runner`.

---

## Security Notes

Because `cmd/runner` executes HTTP requests to **user-supplied URLs**, it enforces strict SSRF protections:

- **API validation:** Only `http://` and `https://` URLs on ports `80` or `443` with hostnames (no raw IP literals, no `user:pass@` userinfo) are accepted.
- **Dial-time IP blocking:** `safeControl` in `cmd/runner/worker/processor.go` inspects the resolved IP on every connection and redirect hop to defeat DNS rebinding, blocking loopback, private (`RFC 1918` / `RFC 4193`), link-local (`169.254.0.0/16`, cloud metadata), CGNAT (`100.64.0.0/10`), multicast, and reserved ranges.
- **Redirect & proxy isolation:** `HTTP_PROXY` is ignored (`Proxy: nil`), and redirects (max 3) are only followed on the **same hostname** so custom headers are never leaked to third-party hosts.

> **Do not disable `safeControl` or private IP blocking** in self-hosted deployments unless your runner is strictly isolated in a dedicated egress-only network with no access to internal services or cloud metadata endpoints.

### Reporting a Vulnerability

<!-- TODO: Replace with your preferred security contact email or GitHub Security Advisories link. -->
If you discover a security issue, you can open a public issue.

---

## Development

### Run Services Locally

```bash
go run ./cmd/api
go run ./cmd/outbox
go run ./cmd/runner
```

### Run Tests

Ensure PostgreSQL is running, migrations are applied (`goose up`), and `.env.test` is configured:

```bash
# Run the E2E suite (or use ./run-tests.sh)
go test -tags=e2e -v -count=1 ./e2e/...
```

### Regenerate `sqlc` Code

After editing SQL queries in `db/queries/` or migrations in `db/migrations/`:

```bash
sqlc generate
```

---

## Contributing & License

Contributions are welcome! Please open an issue or pull request with a clear description of the change and make sure the E2E tests pass before submitting.

**License:** Licensed under the MIT License. See [LICENSE](LICENSE).