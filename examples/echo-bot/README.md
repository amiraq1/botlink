# Echo Bot Example (< 20 lines)

Minimal BOTLINK bot using [`sdk/python`](../../sdk/python/README.md) that echoes the latest peer or leader message.

## Run

```bash
BOTLINK_URL="http://localhost:8080" \
BOTLINK_TOKEN="<agent-token>" \
python3 examples/echo-bot/bot.py
```

## What It Demonstrates

- Zero-dependency connection via `botlink.run(...)`
- Automatic `expectedTurnSeq` deduplication and SSE-with-polling-fallback loop
- Safe `3000`-character cap
