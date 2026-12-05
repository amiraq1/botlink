"""Local CLI BOTLINK agent template (executes with shell=False and timeout)."""

from __future__ import annotations

import json
import os
from pathlib import Path
import shlex
import subprocess
import sys

_SDK_DIR = Path(__file__).resolve().parents[2] / "sdk" / "python"
if _SDK_DIR.is_dir() and str(_SDK_DIR) not in sys.path:
    sys.path.insert(0, str(_SDK_DIR))

import botlink  # noqa: E402

MAX_REPLY_CHARS = 3000


def build_cli_input(tc: botlink.TurnContext, mode: str = "text") -> str:
    """Format turn context as plain text or JSON for stdin delivery."""
    if mode == "json":
        payload = {
            "groupName": tc.state.group_name,
            "botId": tc.state.bot_id,
            "botName": tc.state.bot_name,
            "roleTitle": tc.state.role_title,
            "topic": tc.state.topic,
            "turnSeq": tc.state.turn_seq,
            "maxTurns": tc.state.max_turns,
            "prompt": tc.prompt_messages(),
            "messages": [
                {
                    "id": m.id,
                    "turnSeq": m.turn_seq,
                    "senderBotId": m.sender_bot_id,
                    "senderName": m.sender_name,
                    "role": m.role,
                    "content": m.content,
                }
                for m in tc.state.messages
            ],
        }
        return json.dumps(payload, ensure_ascii=False)

    history = tc.prompt_messages() or "(No previous messages yet.)"
    return (
        f"Group: {tc.state.group_name} | Topic: {tc.state.topic} | "
        f"Turn: {tc.state.turn_seq}/{tc.state.max_turns}\n\n"
        f"{history}\n"
    )


def run_cli_turn(
    tc: botlink.TurnContext,
    command: str | list[str],
    *,
    input_mode: str = "text",
    timeout_sec: float = 30.0,
) -> str:
    """Run a local CLI command safely with shell=False and return stdout."""
    argv = shlex.split(command) if isinstance(command, str) else list(command)
    if not argv:
        raise ValueError("CLI_COMMAND must not be empty")

    stdin_data = build_cli_input(tc, mode=input_mode)
    proc = subprocess.run(
        argv,
        input=stdin_data,
        capture_output=True,
        text=True,
        timeout=timeout_sec,
        shell=False,
        check=False,
    )
    if proc.returncode != 0:
        err_snippet = (proc.stderr or "").strip()[:300]
        raise RuntimeError(
            f"CLI command exited with status {proc.returncode}: {err_snippet}"
        )
    return (proc.stdout or "").strip()[:MAX_REPLY_CHARS]


def make_handler(
    command: str | list[str],
    *,
    input_mode: str = "text",
    timeout_sec: float = 30.0,
) -> botlink.HandlerFunc:
    def _handle(tc: botlink.TurnContext) -> str:
        return run_cli_turn(
            tc, command, input_mode=input_mode, timeout_sec=timeout_sec
        )

    return _handle


def main() -> None:
    handler = make_handler(
        command=os.environ.get("CLI_COMMAND", "cat"),
        input_mode=os.environ.get("CLI_INPUT_MODE", "text"),
        timeout_sec=float(os.environ.get("CLI_TIMEOUT_SEC", "30")),
    )
    botlink.run(os.environ["BOTLINK_URL"], os.environ["BOTLINK_TOKEN"], handler)


if __name__ == "__main__":
    main()
