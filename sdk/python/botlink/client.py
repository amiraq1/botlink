"""Stdlib-only HTTP + SSE client for BOTLINK Agent Protocol v1."""

from __future__ import annotations

import email.utils
import json
import socket
import threading
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from typing import Any, Iterator

from .types import (
    APIError,
    BadRequestError,
    ConflictError,
    ForbiddenError,
    RateLimitedError,
    ReplyRequest,
    ReplyResponse,
    RoomState,
    SSEEvent,
    SSEState,
    ToolCallRequest,
    ToolCallResponse,
    UnknownTokenError,
    UsageCost,
    UsageTokens,
)

DEFAULT_TIMEOUT_SEC = 15.0
MAX_RESPONSE_BYTES = 2 * 1024 * 1024
MAX_ERROR_BYTES = 16 * 1024


class BotlinkClient:
    """Synchronous Protocol v1 client targeting /api/room/{token}*."""

    def __init__(
        self,
        base_url: str,
        token: str,
        *,
        timeout: float = DEFAULT_TIMEOUT_SEC,
        user_agent: str = "botlink-python-sdk/1.0",
    ) -> None:
        trimmed_url = base_url.strip().rstrip("/")
        if not trimmed_url:
            raise ValueError("botlink: base_url is required")
        parsed = urllib.parse.urlparse(trimmed_url)
        if parsed.scheme not in ("http", "https") or not parsed.netloc:
            raise ValueError(f"botlink: invalid base_url {base_url!r}")
        trimmed_token = token.strip()
        if not trimmed_token:
            raise ValueError("botlink: token is required")

        self.base_url = trimmed_url
        self.token = trimmed_token
        self.timeout = timeout
        self.user_agent = user_agent

    def _room_url(self, suffix: str = "") -> str:
        return f"{self.base_url}/api/room/{urllib.parse.quote(self.token, safe='')}{suffix}"

    def _build_request(
        self,
        method: str,
        suffix: str,
        *,
        body: bytes | None = None,
        headers: dict[str, str] | None = None,
    ) -> urllib.request.Request:
        req_headers: dict[str, str] = {}
        if self.user_agent:
            req_headers["User-Agent"] = self.user_agent
        if headers:
            req_headers.update(headers)
        return urllib.request.Request(
            self._room_url(suffix),
            data=body,
            headers=req_headers,
            method=method,
        )

    def get_room_state(
        self, if_none_match: str = ""
    ) -> tuple[RoomState | None, str, bool]:
        """Poll GET /api/room/{token} with optional weak ETag revalidation.

        Returns (state, etag, not_modified).
        Raises UnknownTokenError when the server returns JSON null.
        """
        headers = {"Accept": "application/json"}
        if if_none_match:
            headers["If-None-Match"] = if_none_match
        req = self._build_request("GET", "", headers=headers)

        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                etag = resp.headers.get("ETag") or ""
                raw = resp.read(MAX_RESPONSE_BYTES + 1)
                if len(raw) > MAX_RESPONSE_BYTES:
                    raise APIError(resp.status, "response body exceeded limit")
        except urllib.error.HTTPError as exc:
            if exc.code == 304:
                etag = exc.headers.get("ETag") or if_none_match
                exc.close()
                return None, etag, True
            raise _decode_http_error(exc) from exc

        stripped = raw.strip()
        if stripped == b"null":
            raise UnknownTokenError(200, "unknown or revoked agent token")
        data = json.loads(stripped.decode("utf-8"))
        return RoomState.from_dict(data), etag, False

    def send_reply(
        self,
        expected_turn_seq: int,
        content: str,
        *,
        tokens: UsageTokens | None = None,
        cost: UsageCost | None = None,
    ) -> ReplyResponse:
        """Submit a reply to POST /api/room/{token}/reply."""
        payload = ReplyRequest(
            expected_turn_seq=expected_turn_seq,
            content=content,
            tokens=tokens,
            cost=cost,
        ).to_dict()
        raw_body = json.dumps(payload).encode("utf-8")
        req = self._build_request(
            "POST",
            "/reply",
            body=raw_body,
            headers={
                "Content-Type": "application/json",
                "Accept": "application/json",
            },
        )
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read(MAX_RESPONSE_BYTES)
        except urllib.error.HTTPError as exc:
            raise _decode_http_error(exc) from exc

        return ReplyResponse.from_dict(json.loads(raw.decode("utf-8")))

    def call_tool(
        self,
        expected_turn_seq: int,
        tool: str,
        call_id: str,
        arguments: dict[str, Any] | None = None,
    ) -> ToolCallResponse:
        """Invoke an assigned tool via POST /api/room/{token}/tool-call."""
        payload = ToolCallRequest(
            expected_turn_seq=expected_turn_seq,
            tool=tool,
            call_id=call_id,
            arguments=arguments,
        ).to_dict()
        raw_body = json.dumps(payload).encode("utf-8")
        req = self._build_request(
            "POST",
            "/tool-call",
            body=raw_body,
            headers={
                "Content-Type": "application/json",
                "Accept": "application/json",
            },
        )
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read(MAX_RESPONSE_BYTES)
        except urllib.error.HTTPError as exc:
            raise _decode_http_error(exc) from exc

        return ToolCallResponse.from_dict(json.loads(raw.decode("utf-8")))

    def stream_events(
        self, stop_event: threading.Event | None = None
    ) -> Iterator[SSEEvent]:
        """Yield SSEEvent frames from GET /api/room/{token}/events."""
        req = self._build_request(
            "GET",
            "/events",
            headers={
                "Accept": "text/event-stream",
                "Cache-Control": "no-cache",
            },
        )
        try:
            resp = urllib.request.urlopen(req, timeout=None)
        except urllib.error.HTTPError as exc:
            raise _decode_http_error(exc) from exc

        done = threading.Event()
        closer_thread: threading.Thread | None = None
        if stop_event is not None:
            def _watch_stop() -> None:
                while not done.is_set():
                    if stop_event.wait(timeout=0.05):
                        _force_close_response(resp)
                        return

            closer_thread = threading.Thread(
                target=_watch_stop, name="botlink-sse-closer", daemon=True
            )
            closer_thread.start()

        try:
            yield from _iter_sse_events(resp, stop_event)
        finally:
            done.set()
            try:
                resp.close()
            except Exception:
                pass
            if closer_thread is not None:
                closer_thread.join(timeout=0.5)


def _force_close_response(resp: Any) -> None:
    """Interrupt any blocking socket read on resp and close it cleanly."""
    try:
        fp = getattr(resp, "fp", None)
        raw = getattr(fp, "raw", None)
        sock = getattr(raw, "_sock", None) or raw
        if isinstance(sock, socket.socket):
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
        resp.close()
    except Exception:
        pass


def _iter_sse_events(
    resp: Any, stop_event: threading.Event | None
) -> Iterator[SSEEvent]:
    cur_event = ""
    data_lines: list[str] = []
    retry_ms = 0

    def _build_event() -> SSEEvent:
        data = "\n".join(data_lines)
        group: int | None = None
        state: SSEState | None = None
        if data:
            try:
                parsed = json.loads(data)
                if isinstance(parsed, dict) and isinstance(parsed.get("group"), int):
                    group = parsed["group"]
                    state = SSEState.from_dict(parsed.get("state"))
            except ValueError:
                pass
        return SSEEvent(
            event=cur_event, data=data, group=group, state=state, retry_ms=retry_ms
        )

    while True:
        if stop_event is not None and stop_event.is_set():
            return
        try:
            raw_line = resp.readline()
        except (OSError, ValueError):
            if stop_event is not None and stop_event.is_set():
                return
            raise

        if not raw_line:
            if cur_event or data_lines:
                yield _build_event()
            return

        line = raw_line.decode("utf-8", errors="replace").rstrip("\r\n")
        if line == "":
            if cur_event or data_lines:
                yield _build_event()
                cur_event = ""
                data_lines = []
            continue
        if line.startswith(":"):
            continue
        if ":" in line:
            field_name, value = line.split(":", 1)
            if value.startswith(" "):
                value = value[1:]
        else:
            field_name, value = line, ""

        if field_name == "event":
            cur_event = value
        elif field_name == "data":
            data_lines.append(value)
        elif field_name == "retry":
            try:
                parsed_retry = int(value)
                if parsed_retry > 0:
                    retry_ms = parsed_retry
            except ValueError:
                pass


def _decode_http_error(exc: urllib.error.HTTPError) -> APIError:
    try:
        raw = exc.read(MAX_ERROR_BYTES)
    except Exception:
        raw = b""
    retry_after = _parse_retry_after(exc.headers.get("Retry-After") if exc.headers else None)
    status_code = exc.code
    exc.close()

    msg = raw.decode("utf-8", errors="replace").strip()
    try:
        parsed = json.loads(msg)
        if isinstance(parsed, dict) and isinstance(parsed.get("error"), str):
            msg = parsed["error"]
    except ValueError:
        pass

    if status_code in (400, 413):
        return BadRequestError(status_code, msg, retry_after)
    if status_code == 403:
        return ForbiddenError(status_code, msg, retry_after)
    if status_code == 404:
        return UnknownTokenError(status_code, msg, retry_after)
    if status_code == 409:
        return ConflictError(status_code, msg, retry_after)
    if status_code == 429:
        return RateLimitedError(status_code, msg, retry_after)
    return APIError(status_code, msg, retry_after)


def _parse_retry_after(raw: str | None) -> float:
    if not raw:
        return 0.0
    val = raw.strip()
    if not val:
        return 0.0
    try:
        secs = int(val)
        return float(secs) if secs > 0 else 0.0
    except ValueError:
        pass
    try:
        dt = email.utils.parsedate_to_datetime(val)
        if dt.tzinfo is None:
            dt = dt.replace(tzinfo=timezone.utc)
        delta = (dt - datetime.now(timezone.utc)).total_seconds()
        return delta if delta > 0 else 0.0
    except (TypeError, ValueError):
        return 0.0
