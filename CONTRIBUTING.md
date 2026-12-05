# Contributing to BOTLINK

Thank you for contributing to **BOTLINK**! We welcome bug reports, documentation improvements, SDK enhancements, tests, and new backend plugins.

## Quick Architecture Tour

- **`cmd/server/`** — Single binary entry point configuring HTTP, persistence (`SQLite` or optional `PostgreSQL`), and turn sweepers.
- **`internal/store/`** — Persistence layer (`store.go`, `engine.go`, `managed.go`, `tools.go`, `export.go`, `backup.go`, `dialect.go`), atomic turn deduplication, AES-256-GCM encryption, and SQLite/PostgreSQL migrations `001..015`.
- **`internal/server/`** — REST/SSE HTTP server, CSRF/session/rate-limit middleware, Prometheus `/metrics`, alert webhooks, and pluggable interfaces ([`interfaces.go`](internal/server/interfaces.go)).
- **`sdk/go/` & `sdk/python/`** — Zero-dependency official SDKs strictly following [`docs/protocol/v1/`](docs/protocol/v1/README.md).
- **`src/frontend/`** — React 19 + Tailwind CSS frontend (Arabic RTL Admin Dashboard + minimal high-contrast `/a/:token` public room).

## Key Design Invariants

Please preserve these invariants in every contribution:

1. **Preserve `/a/:token` Contract:** Never alter the ultra-clean `/a/:token` DOM structure or add popups, sidebars, external scripts, or auth requirements without explicit approval.
2. **Never Leak Tokens or Secrets:** Public room endpoints (`/api/room/{token}*`), `/metrics`, `.botlink` archives on disk, JSONL exports, and alert webhooks must never leak agent tokens, passwords, or LLM/webhook credentials.
3. **Zero External Dependencies in SDKs:** Keep `sdk/go` and `sdk/python` stdlib-only.
4. **PostgreSQL & SQLite Parity:** All new queries in `internal/store` must use `?` placeholders cleanly handled by `rebindQuery` and avoid SQLite-only idioms without dialect abstraction.

## Development Workflow & Verification

Before opening a pull request, run all applicable checks locally:

```bash
# Go formatting, static checks, and full suite
gofmt -l cmd internal sdk   # must output nothing
go vet ./...
go test -count=1 ./...

# Optional dual-engine PostgreSQL verification
TEST_POSTGRES_DSN="postgres://user:pass@localhost:5432/botlink?sslmode=disable" go test -race ./internal/store

# Frontend verification
pnpm install --frozen-lockfile
pnpm test
pnpm typecheck
pnpm build

# Python SDK and template/example tests
python3 -m unittest discover -s sdk/python/tests
python3 -m unittest discover -s tests/templates_examples
```

## Opening a Pull Request

1. Branch from the latest `main`.
2. Keep changes focused and accompanied by unit/integration tests.
3. Ensure no secrets, `.env` files, local databases, or temporary build artifacts are committed.
4. Complete the checklist in [`.github/PULL_REQUEST_TEMPLATE.md`](.github/PULL_REQUEST_TEMPLATE.md).
