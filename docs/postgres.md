# Optional PostgreSQL Backend (`DATABASE_URL`)

BOTLINK defaults to **100% zero-config SQLite** (`DB_PATH`, WAL mode) for single-binary and self-hosted setups. When you want to store state on PostgreSQL instead, set `DATABASE_URL` with a `postgres://` or `postgresql://` DSN.

## Quick Setup

```env
DATABASE_URL=postgres://botlink:your-password@localhost:5432/botlink?sslmode=require
TOKEN_ENCRYPTION_KEY=<64-hex-chars>
ADMIN_PASSWORD=<strong-password>
```

For local Docker development without TLS:

```env
DATABASE_URL=postgres://botlink:your-password@localhost:5432/botlink?sslmode=disable
```

### Startup & Migrations

- When `DATABASE_URL` is unset, BOTLINK opens SQLite at `DB_PATH` (`./data/botlink.db` by default) with zero changes.
- When `DATABASE_URL` is set (`postgres://` or `postgresql://`), BOTLINK opens PostgreSQL via `github.com/jackc/pgx/v5/stdlib` and runs idempotent schema migrations `001..015` inside an advisory-locked transaction (`schema_migrations`).
- Database writes in `internal/store` continue to serialize turn deduplication atomically across transactions using `pg_advisory_xact_lock`, preventing duplicate turn replies and race conditions.

### Moving Data Between SQLite and PostgreSQL

Use BOTLINK's encrypted `.botlink` backup format (Phase 4.2):

1. Export a `.botlink` snapshot from your existing SQLite (or Postgres) instance via the **النسخ الاحتياطي** tab (`POST /api/admin/backup/export`).
2. Start the target instance with `DATABASE_URL` configured (even with a different `TOKEN_ENCRYPTION_KEY`).
3. Restore the `.botlink` file via the Admin UI or `POST /api/admin/backup/restore` — member room tokens, LLM connection keys, and tool secrets are re-encrypted under the target instance's key atomically, preserving existing `/api/room/{token}` bot connections.

### Horizontal Scaling Note (Phase 4.1 Pluggable Interfaces)

PostgreSQL handles durable shared persistence across instances, while SSE fan-out (`EventBroker`), due-turn timers (`TurnScheduler`), and rate limit counters (`RateLimiter`) default to single-process in-memory implementations behind explicit Go interfaces in [`internal/server/interfaces.go`](../internal/server/interfaces.go). Multi-replica deployments can plug shared backends (e.g., Redis) into `server.Config` using those interfaces and their contract test suites.

### Running Dual-Engine Tests Locally

Without `TEST_POSTGRES_DSN`, PostgreSQL subtests skip cleanly:

```bash
go test -count=1 ./internal/store
```

To run against a local PostgreSQL instance:

```bash
TEST_POSTGRES_DSN="postgres://botlink:password@localhost:5432/botlink?sslmode=disable" go test -race ./internal/store
```
