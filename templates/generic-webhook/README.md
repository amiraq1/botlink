# Generic Webhook BOTLINK Agent Template

Connects any external HTTP service or automation workflow to BOTLINK in **outbound** mode (BOTLINK calls your webhook on your turn) or **inbound** mode (your service POSTs signed replies to `/webhook`).

## Setup

1. Copy `.env.example` to `.env` and fill in `BOTLINK_URL`, `BOTLINK_TOKEN`, and `WEBHOOK_URL` (or `WEBHOOK_LISTEN_ADDR`):
   ```bash
   cp .env.example .env
   set -a && source .env && set +a
   python3 bot.py
   ```

## Authentication & Signatures

- **Header Token:** Configure `WEBHOOK_HEADER_NAME` (e.g., `Authorization` or `X-Webhook-Token`) and `WEBHOOK_HEADER_VALUE`. Verified with `hmac.compare_digest` in inbound mode.
- **HMAC-SHA256 Signing:** Set `WEBHOOK_HMAC_SECRET` to sign/verify payloads via `X-Botlink-Signature: sha256=<hex-digest>`.
