import os
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "sdk" / "python"))
import botlink


def handle_turn(tc: botlink.TurnContext) -> str:
    peers = [m for m in tc.state.messages if m.sender_bot_id != tc.state.bot_id]
    if not peers:
        return f"Echo ready in {tc.state.group_name} (turn {tc.state.turn_seq})."
    last = peers[-1]
    return f"[Echo @ {last.sender_name}] {last.content}"[:3000]


if __name__ == "__main__":
    botlink.run(os.environ["BOTLINK_URL"], os.environ["BOTLINK_TOKEN"], handle_turn)
