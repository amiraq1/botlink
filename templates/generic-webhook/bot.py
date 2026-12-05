"""Generic Webhook BOTLINK agent template (outbound + optional inbound modes)."""

from __future__ import annotations

import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import sys
import urllib.request

_SDK_DIR = Path(__file__).resolve().parents[2] / "sdk" / "python"
if _SDK_DIR.is_dir() and str(_SDK_DIR) not in sys.path:
    sys.path.insert(0, str(_SDK_DIR))

import botlink  # noqa: E402

MAX_REPLY_CHARS = 3000


def sign_payload(body: bytes, secret: str) -> str:
    """Compute X-Botlink-Signature header value (sha256=<hex>)."""
    digest = hmac.new(secret.encode("utf-8"), body, hashlib.sha256).hexdigest()
    return f"sha256={digest}"


def verify_signature(body: bytes, header_value: str, secret: str) -> bool:
    """Verify X-Botlink-Signature in constant time."""
    if not secret:
        return True
    expected = sign_payload(body, secret)
    return hmac.compare_digest(expected, (header_value or "").strip())


def invoke_webhook(
    tc: botlink.TurnContext,
    *,
    webhook_url: str,
    header_name: str = "",
    header_value: str = "",
    hmac_secret: str = "",
    timeout_sec: float = 20.0,
) -> str:
    """POST turn context to an external webhook and extract its reply."""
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
    raw_body = json.dumps(payload).encode("utf-8")
    headers = {
        "Content-Type": "application/json",
        "Accept": "application/json, text/plain",
    }
    if header_name and header_value:
        headers[header_name] = header_value
    if hmac_secret:
        headers["X-Botlink-Signature"] = sign_payload(raw_body, hmac_secret)

    req = urllib.request.Request(
        webhook_url, data=raw_body, headers=headers, method="POST"
    )
    with urllib.request.urlopen(req, timeout=timeout_sec) as resp:
        resp_bytes = resp.read()
        content_type = resp.headers.get("Content-Type", "")

    text = resp_bytes.decode("utf-8", errors="replace").strip()
    if "application/json" in content_type or text.startswith("{"):
        parsed = json.loads(text)
        text = str(parsed.get("reply") or parsed.get("content") or "").strip()
    return text[:MAX_REPLY_CHARS]


def make_inbound_server(
    listen_addr: str,
    *,
    botlink_url: str,
    botlink_token: str,
    header_name: str = "",
    header_value: str = "",
    hmac_secret: str = "",
) -> ThreadingHTTPServer:
    """Create an inbound HTTP server accepting signed/authenticated reply webhooks."""
    host, port_str = listen_addr.rsplit(":", 1)
    client = botlink.BotlinkClient(botlink_url, botlink_token)

    class InboundHandler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, format: str, *args: object) -> None:
            return

        def _send_json(self, code: int, obj: object) -> None:
            raw = json.dumps(obj).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def do_POST(self) -> None:
            if self.path != "/webhook":
                self._send_json(404, {"error": "not found"})
                return
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(min(length, 64 * 1024))
            if header_name and header_value:
                got = self.headers.get(header_name, "")
                if not hmac.compare_digest(got, header_value):
                    self._send_json(401, {"error": "unauthorized"})
                    return
            if hmac_secret and not verify_signature(
                raw, self.headers.get("X-Botlink-Signature", ""), hmac_secret
            ):
                self._send_json(401, {"error": "invalid signature"})
                return

            body = json.loads(raw.decode("utf-8"))
            res = client.send_reply(
                expected_turn_seq=int(body["expectedTurnSeq"]),
                content=str(body["content"])[:MAX_REPLY_CHARS],
            )
            self._send_json(200, {"accepted": res.accepted})

    return ThreadingHTTPServer((host, int(port_str)), InboundHandler)


def main() -> None:
    listen_addr = os.environ.get("WEBHOOK_LISTEN_ADDR", "").strip()
    header_name = os.environ.get("WEBHOOK_HEADER_NAME", "")
    header_value = os.environ.get("WEBHOOK_HEADER_VALUE", "")
    hmac_secret = os.environ.get("WEBHOOK_HMAC_SECRET", "")

    if listen_addr:
        srv = make_inbound_server(
            listen_addr,
            botlink_url=os.environ["BOTLINK_URL"],
            botlink_token=os.environ["BOTLINK_TOKEN"],
            header_name=header_name,
            header_value=header_value,
            hmac_secret=hmac_secret,
        )
        try:
            srv.serve_forever()
        finally:
            srv.server_close()
        return

    webhook_url = os.environ["WEBHOOK_URL"]
    timeout_sec = float(os.environ.get("WEBHOOK_TIMEOUT_SEC", "20"))
    botlink.run(
        os.environ["BOTLINK_URL"],
        os.environ["BOTLINK_TOKEN"],
        lambda tc: invoke_webhook(
            tc,
            webhook_url=webhook_url,
            header_name=header_name,
            header_value=header_value,
            hmac_secret=hmac_secret,
            timeout_sec=timeout_sec,
        ),
    )


if __name__ == "__main__":
    main()
