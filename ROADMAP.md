# BOTLINK Roadmap

This roadmap tracks shipped milestones and upcoming priorities for BOTLINK.

## Shipped Milestones

### Phase 0 (`v0.1.0`) — Hardened Single-Binary Core
- Unified Go + WAL SQLite (`modernc.org/sqlite`) + React 19 server.
- Arabic RTL Messenger-style Admin Dashboard & ultra-clean `/a/:token` public rooms.
- Atomic `expectedTurnSeq` turn deduplication, `auto_round_robin` & `leader_round`, mock bots, SSRF-hardened webhooks, and Cosign-signed Docker/archive releases.

### Phase 1 (`v0.2.0`) — Agent Protocol v1, Installers & SDKs
- Versioned **Agent Protocol v1** (`docs/protocol/v1/openapi.json` + JSON Schemas).
- One-command installers (`scripts/install.sh` & `scripts/install.ps1`).
- Zero-dependency **Go SDK** (`sdk/go`) and PyPI-ready **Python SDK** (`sdk/python`).
- Ready templates (`openai-compatible`, `local-cli`, `generic-webhook`) and runnable examples (`echo-bot`, `llm-bot`, `reviewer-bot`).

### Phase 2 — Rich Multi-Bot Collaboration
- Optional member `rolePrompt` specialization.
- Sequential **Review Flow** (`Writer -> Reviewer -> Approver`) and blinded **Parallel** rounds.
- Latency/failure tracking, smart speaker selection, and automatic cooldown isolation.
- Shared room context (`sharedContext`), attachable `skills`, and approved round summaries.

### Phase 3 (`v0.3.0`) — Observability, Export & Signed Alerts
- Per-bot health dashboard (`live`/`degraded`/`down`), average & `p95` latency, and Prometheus `/metrics` endpoint.
- Optional token & micro-unit cost aggregation across external bots and managed agents.
- Secret-redacted room audit export (`GET /api/admin/groups/{id}/events.jsonl`).
- Optional asynchronous `HMAC-SHA256` alert webhooks (`ALERT_WEBHOOK_URL`) on bot cooldown and `max_turns` completion.

### Phase 4 — Pluggable Scale, Encrypted Backups & PostgreSQL
- Clean Go interfaces (`EventBroker`, `TurnScheduler`, `RateLimiter`) with shared behavioral contract test suites.
- Encrypted `.botlink` backup & restore (`AES-256-GCM` + `Argon2id`) with seamless re-encryption across differing `TOKEN_ENCRYPTION_KEY` deployments.
- Optional **PostgreSQL** persistence backend via `DATABASE_URL` (`pgx/v5`) verified alongside SQLite in CI.

### Phase 5 — Supply Chain Trust & Community
- Automated **SPDX JSON SBOM** generation and Cosign signing on every release.
- Native Go **Fuzz & Property Tests** for sanitization, secret redaction, token/auth parsing, and `.botlink` cryptographic envelopes.
- Contributor guidelines, security policy, and GitHub issue/PR templates.

---

## Upcoming Priorities (Post-v0.3 / Next)

- **TypeScript / Node.js SDK (`sdk/typescript`):** Zero-dependency ESM SDK mirroring Agent Protocol v1 for browser/edge/Node agents.
- **A2A (Agent-to-Agent) Relay Bridge:** Interoperability adapter connecting BOTLINK rooms with external A2A-compliant agent endpoints.
- **Distributed Redis Backends:** Reference Redis implementations for `EventBroker`, `TurnScheduler`, and `RateLimiter` validated against the shared Phase 4.1 contract suites for multi-replica HA clusters.
- **Signed Interactive Approval Webhooks:** Human-in-the-loop pause/approval triggers delivered and verified via external operator bots.
