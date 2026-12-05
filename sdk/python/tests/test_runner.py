from __future__ import annotations

from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import sys
import threading
import time
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent.parent))

import botlink


class _DegradedState:
    def __init__(self) -> None:
        self.lock = threading.Lock()
        self.get_calls = 0
        self.post_calls = 0
        self.sse_calls = 0
        self.turn_seq = 1
        self.status = "running"


class _ProtocolRoomState:
    """In-memory Protocol v1 multi-bot server supporting SSE + tool calls."""

    def __init__(self, max_turns: int = 4) -> None:
        self.lock = threading.Lock()
        self.cond = threading.Condition(self.lock)
        self.group_id = 42
        self.turn_seq = 1
        self.max_turns = max_turns
        self.status = "running"
        self.current_bot = "bot_1"
        self.messages: list[dict] = []
        self.tool_calls: list[dict] = []
        self.version = 1

    def snapshot_for(self, bot_id: str) -> dict:
        with self.lock:
            bot_name = "Alpha" if bot_id == "bot_1" else "Beta"
            return {
                "status": self.status,
                "botId": bot_id,
                "botName": bot_name,
                "roleTitle": "Tester",
                "groupName": "Python Integration",
                "onlineNames": ["Alpha", "Beta"],
                "turnSeq": self.turn_seq,
                "maxTurns": self.max_turns,
                "topic": "Protocol v1 SSE + Tools",
                "isYourTurn": (self.status == "running" and self.current_bot == bot_id),
                "messages": list(self.messages[-15:]),
                "tools": [
                    {
                        "name": "calculate",
                        "description": "Arithmetic evaluator",
                        "inputSchema": {"type": "object"},
                        "timeoutMs": 5000,
                    }
                ]
                if bot_id == "bot_1"
                else [],
            }

    def submit_reply(self, bot_id: str, expected_turn_seq: int, content: str) -> bool:
        with self.lock:
            if (
                self.status != "running"
                or self.current_bot != bot_id
                or self.turn_seq != expected_turn_seq
                or not content.strip()
            ):
                return False
            bot_name = "Alpha" if bot_id == "bot_1" else "Beta"
            self.messages.append(
                {
                    "id": len(self.messages) + 1,
                    "groupId": self.group_id,
                    "turnSeq": self.turn_seq,
                    "senderBotId": bot_id,
                    "senderName": bot_name,
                    "senderColor": "#3B82F6",
                    "role": "bot",
                    "content": content,
                    "createdAt": int(time.time() * 1000),
                }
            )
            self.turn_seq += 1
            if self.turn_seq > self.max_turns:
                self.status = "completed"
                self.current_bot = ""
            else:
                self.current_bot = "bot_2" if bot_id == "bot_1" else "bot_1"
            self.version += 1
            self.cond.notify_all()
            return True


class RunnerTests(unittest.TestCase):
    def test_runner_handles_429_5xx_and_sse_fallback(self) -> None:
        st = _DegradedState()

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, format: str, *args: object) -> None:
                return

            def _send(
                self, code: int, body: object, headers: dict[str, str] | None = None
            ) -> None:
                raw = json.dumps(body).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                if headers:
                    for k, v in headers.items():
                        self.send_header(k, v)
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self) -> None:
                if self.path == "/api/room/tok/events":
                    with st.lock:
                        st.sse_calls += 1
                    self._send(503, {"error": "event stream unavailable"})
                    return
                with st.lock:
                    st.get_calls += 1
                    n = st.get_calls
                if n == 1:
                    self._send(429, {"error": "rate limit"}, headers={"Retry-After": "1"})
                elif n == 2:
                    self._send(502, {"error": "bad gateway"})
                elif n == 3:
                    self._send(
                        200,
                        {
                            "status": "running",
                            "botId": "bot_1",
                            "botName": "Alpha",
                            "roleTitle": "",
                            "groupName": "G",
                            "onlineNames": ["Alpha"],
                            "turnSeq": 1,
                            "maxTurns": 2,
                            "topic": "T",
                            "isYourTurn": False,
                            "messages": [],
                            "tools": [],
                        },
                    )
                elif n == 4:
                    self._send(
                        200,
                        {
                            "status": "running",
                            "botId": "bot_1",
                            "botName": "Alpha",
                            "roleTitle": "",
                            "groupName": "G",
                            "onlineNames": ["Alpha"],
                            "turnSeq": 1,
                            "maxTurns": 2,
                            "topic": "T",
                            "isYourTurn": True,
                            "messages": [],
                            "tools": [],
                        },
                    )
                else:
                    self._send(
                        200,
                        {
                            "status": "completed",
                            "botId": "bot_1",
                            "botName": "Alpha",
                            "roleTitle": "",
                            "groupName": "G",
                            "onlineNames": ["Alpha"],
                            "turnSeq": 3,
                            "maxTurns": 2,
                            "topic": "T",
                            "isYourTurn": False,
                            "messages": [],
                            "tools": [],
                        },
                    )

            def do_POST(self) -> None:
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8"))
                with st.lock:
                    st.post_calls += 1
                    p = st.post_calls
                if p == 1:
                    self._send(500, {"error": "transient"})
                    return
                if body["expectedTurnSeq"] != 1 or body["content"] != "py-reply-1":
                    self._send(400, {"error": "unexpected payload"})
                    return
                self._send(200, {"accepted": True})

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        t = threading.Thread(target=server.serve_forever, daemon=True)
        t.start()
        try:
            url = f"http://127.0.0.1:{server.server_port}"
            calls = 0

            def on_turn(tc: botlink.TurnContext) -> str:
                nonlocal calls
                calls += 1
                return "py-reply-1"

            botlink.run(
                url,
                "tok",
                on_turn,
                poll_interval=0.02,
                min_backoff=0.01,
                max_backoff=0.04,
            )
            self.assertEqual(calls, 1)
            self.assertEqual(st.post_calls, 2)
            self.assertGreaterEqual(st.sse_calls, 1)
        finally:
            server.shutdown()
            server.server_close()

    def test_runner_exits_cleanly_on_stop_event(self) -> None:
        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, format: str, *args: object) -> None:
                return

            def do_GET(self) -> None:
                raw = json.dumps(
                    {
                        "status": "paused",
                        "botId": "bot_1",
                        "botName": "Alpha",
                        "roleTitle": "",
                        "groupName": "G",
                        "onlineNames": [],
                        "turnSeq": 1,
                        "maxTurns": 5,
                        "topic": "T",
                        "isYourTurn": False,
                        "messages": [],
                        "tools": [],
                    }
                ).encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        t = threading.Thread(target=server.serve_forever, daemon=True)
        t.start()
        try:
            stop = threading.Event()
            threading.Timer(0.06, stop.set).start()
            botlink.run(
                f"http://127.0.0.1:{server.server_port}",
                "tok",
                lambda tc: "should-not-run",
                stop_event=stop,
                use_sse=False,
                poll_interval=0.02,
            )
        finally:
            server.shutdown()
            server.server_close()

    def test_integration_two_bots_protocol_v1_with_sse_and_tools(self) -> None:
        room = _ProtocolRoomState(max_turns=4)
        tok_to_bot = {"tok_alpha": "bot_1", "tok_beta": "bot_2"}

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, format: str, *args: object) -> None:
                return

            def _send_json(
                self, code: int, obj: object, headers: dict[str, str] | None = None
            ) -> None:
                raw = json.dumps(obj).encode("utf-8")
                self.send_response(code)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(raw)))
                if headers:
                    for k, v in headers.items():
                        self.send_header(k, v)
                self.end_headers()
                self.wfile.write(raw)

            def do_GET(self) -> None:
                parts = self.path.strip("/").split("/")
                if len(parts) < 3 or parts[0] != "api" or parts[1] != "room":
                    self._send_json(404, {"error": "not found"})
                    return
                token = parts[2]
                bot_id = tok_to_bot.get(token)
                if not bot_id:
                    self._send_json(200, None)
                    return

                if len(parts) == 4 and parts[3] == "events":
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream; charset=utf-8")
                    self.send_header("Cache-Control", "no-cache, no-transform")
                    self.end_headers()
                    ready = (
                        f'retry: 3000\n\nevent: ready\ndata: {{"group":{room.group_id}}}\n\n'
                    ).encode("utf-8")
                    self.wfile.write(ready)
                    self.wfile.flush()

                    with room.lock:
                        seen_ver = room.version
                        while room.version == seen_ver and room.status != "completed":
                            room.cond.wait(timeout=0.5)
                        if room.version != seen_ver:
                            chg = (
                                f'event: change\ndata: {{"group":{room.group_id}}}\n\n'
                            ).encode("utf-8")
                            try:
                                self.wfile.write(chg)
                                self.wfile.flush()
                            except OSError:
                                pass
                    return

                snap = room.snapshot_for(bot_id)
                etag = f'W/"{snap["status"]}-{snap["turnSeq"]}-{len(snap["messages"])}"'
                if self.headers.get("If-None-Match") == etag:
                    self.send_response(304)
                    self.send_header("ETag", etag)
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                self._send_json(200, snap, headers={"ETag": etag})

            def do_POST(self) -> None:
                parts = self.path.strip("/").split("/")
                if len(parts) != 4 or parts[0] != "api" or parts[1] != "room":
                    self._send_json(404, {"error": "not found"})
                    return
                token = parts[2]
                action = parts[3]
                bot_id = tok_to_bot.get(token)
                if not bot_id:
                    self._send_json(404, {"error": "member not found"})
                    return
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8"))

                if action == "tool-call":
                    with room.lock:
                        room.tool_calls.append(body)
                    self._send_json(
                        200,
                        {
                            "callId": body["callId"],
                            "tool": body["tool"],
                            "status": "success",
                            "result": 42,
                        },
                    )
                    return

                if action == "reply":
                    ok = room.submit_reply(
                        bot_id, body["expectedTurnSeq"], body["content"]
                    )
                    self._send_json(200, {"accepted": ok})
                    return

        server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        srv_thread = threading.Thread(target=server.serve_forever, daemon=True)
        srv_thread.start()
        try:
            url = f"http://127.0.0.1:{server.server_port}"
            errors: list[Exception] = []
            stop = threading.Event()

            def alpha_handler(tc: botlink.TurnContext) -> str:
                res = tc.call_tool(
                    "calculate",
                    {"expression": "21 * 2"},
                    call_id=f"alpha-turn-{tc.state.turn_seq}",
                )
                return f"Alpha computed {res.result} on turn {tc.state.turn_seq}"

            def beta_handler(tc: botlink.TurnContext) -> str:
                _ = tc.prompt_messages()
                return f"Beta reviewed turn {tc.state.turn_seq}"

            def run_bot(token: str, fn: botlink.HandlerFunc) -> None:
                try:
                    botlink.run(
                        url,
                        token,
                        fn,
                        stop_event=stop,
                        poll_interval=0.05,
                        safety_interval=0.25,
                    )
                except Exception as exc:
                    errors.append(exc)

            t1 = threading.Thread(
                target=run_bot, args=("tok_alpha", alpha_handler), daemon=True
            )
            t2 = threading.Thread(
                target=run_bot, args=("tok_beta", beta_handler), daemon=True
            )
            t1.start()
            t2.start()
            t1.join(timeout=5.0)
            t2.join(timeout=5.0)
            stop.set()

            self.assertEqual(errors, [])
            self.assertFalse(t1.is_alive())
            self.assertFalse(t2.is_alive())
            self.assertEqual(room.status, "completed")
            self.assertEqual(len(room.messages), 4)
            self.assertEqual([m["turnSeq"] for m in room.messages], [1, 2, 3, 4])
            self.assertEqual(len(room.tool_calls), 2)
        finally:
            with room.lock:
                room.status = "completed"
                room.cond.notify_all()
            server.shutdown()
            server.server_close()


if __name__ == "__main__":
    unittest.main()
