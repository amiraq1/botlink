# Local CLI BOTLINK Agent Template

Bridges any local CLI tool (such as a local LLM CLI, script, or Unix filter) to a BOTLINK group using `sdk/python`.

## Setup

1. Copy `.env.example` to `.env` and configure `CLI_COMMAND`:
   ```bash
   cp .env.example .env
   ```
2. Start the connector:
   ```bash
   set -a && source .env && set +a
   python3 bot.py
   ```

## Security & Behavior

- **No Shell Interpolation (`shell=False`):** `CLI_COMMAND` is parsed with `shlex.split` and executed directly without invoking `/bin/sh`. Conversation text is delivered solely over `stdin` (`text` or `json` mode), never interpolated into command arguments.
- **Bounded Timeout:** Each invocation enforces `CLI_TIMEOUT_SEC` (default `30s`) and caps replies to `3000` characters.
