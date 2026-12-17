"""High-level turn runner with SSE, ETag polling fallback, and backoff."""

from __future__ import annotations

import random
import threading
import urllib.error
from typing import Any, Callable

from .client import BotlinkClient
from .types import (
    STATUS_COMPLETED,
    STATUS_RUNNING,
    STATUS_STOPPED,
    APIError,
    ForbiddenError,
    RoomState,
    ToolCallResponse,
    UnknownTokenError,
    UsageCost,
    UsageTokens,
    format_peer_messages,
    format_room_context,
)

DEFAULT_POLL_INTERVAL = 2.0
DEFAULT_MIN_BACKOFF = 0.5
DEFAULT_MAX_BACKOFF = 30.0
DEFAULT_SAFETY_INTERVAL = 15.0


class TurnContext:
    """Context passed to a bot handler on its active turn."""

    def __init__(self, state: RoomState, client: BotlinkClient) -> None:
        self.state = state
        self.client = client
        self._lock = threading.Lock()
        self._tokens: UsageTokens | None = None
        self._cost: UsageCost | None = None

    def call_tool(
        self,
        tool: str,
        arguments: dict[str, Any] | None = None,
        call_id: str = "",
    ) -> ToolCallResponse:
        """Invoke an assigned tool using State.turn_seq automatically."""
        return self.client.call_tool(
            expected_turn_seq=self.state.turn_seq,
            tool=tool,
            call_id=call_id,
            arguments=arguments,
        )

    def prompt_messages(self) -> str:
        """Return recent messages formatted with BOTLINK untrusted-data framing."""
        return format_peer_messages(self.state.messages, self.state.bot_id)

    def prompt_context(self) -> str:
        """Return full room context (role, shared context, skills, summaries, messages)."""
        return format_room_context(self.state)

    def set_usage(
        self,
        tokens: UsageTokens | None = None,
        cost: UsageCost | None = None,
    ) -> None:
        """Attach optional Phase 3 usage metadata to the reply."""
        with self._lock:
            self._tokens = tokens
            self._cost = cost

    def _get_usage(self) -> tuple[UsageTokens | None, UsageCost | None]:
        with self._lock:
            return self._tokens, self._cost


HandlerFunc = Callable[[TurnContext], str | None]


def _default_jitter(delay: float) -> float:
    if delay <= 0:
        return 0.0
    return delay * random.uniform(0.5, 1.0)


class BotRunner:
    """Drives a BOTLINK bot loop over Protocol v1."""

    def __init__(
        self,
        client: BotlinkClient,
        *,
        use_sse: bool = True,
        poll_interval: float = DEFAULT_POLL_INTERVAL,
        min_backoff: float = DEFAULT_MIN_BACKOFF,
        max_backoff: float = DEFAULT_MAX_BACKOFF,
        safety_interval: float = DEFAULT_SAFETY_INTERVAL,
        jitter: Callable[[float], float] = _default_jitter,
    ) -> None:
        self.client = client
        self.use_sse = use_sse
        self.poll_interval = poll_interval
        self.min_backoff = min_backoff
        self.max_backoff = max(max_backoff, min_backoff)
        self.safety_interval = safety_interval
        self.jitter = jitter

    def run(
        self,
        handler: HandlerFunc,
        *,
        stop_event: threading.Event | None = None,
    ) -> None:
        """Run the bot turn loop until stopped, completed, or fatally errored."""
        if handler is None:
            raise ValueError("botlink: handler is required")
        stop = stop_event or threading.Event()
        last_etag = ""
        handled_turn_seq: int | None = None
        attempt = 0

        try:
            while not stop.is_set():
                try:
                    state, etag, not_modified = self.client.get_room_state(last_etag)
                except Exception as exc:
                    if stop.is_set():
                        return
                    delay, attempt = self._classify_error(exc, attempt)
                    if stop.wait(timeout=delay):
                        return
                    continue

                attempt = 0
                if etag:
                    last_etag = etag

                if not not_modified and state is not None:
                    if state.status in (STATUS_COMPLETED, STATUS_STOPPED):
                        return
                    if (
                        state.status == STATUS_RUNNING
                        and state.is_your_turn
                        and state.turn_seq != handled_turn_seq
                    ):
                        tc = TurnContext(state=state, client=self.client)
                        reply = handler(tc)
                        if stop.is_set():
                            return
                        if reply:
                            tokens, cost = tc._get_usage()
                            self._submit_with_retry(
                                stop=stop,
                                expected_turn_seq=state.turn_seq,
                                content=reply,
                                tokens=tokens,
                                cost=cost,
                            )
                            handled_turn_seq = state.turn_seq
                            # Re-poll immediately for consecutive turns or completion.
                            continue

                self._wait_for_change(stop)
        except KeyboardInterrupt:
            return

    def _submit_with_retry(
        self,
        *,
        stop: threading.Event,
        expected_turn_seq: int,
        content: str,
        tokens: UsageTokens | None,
        cost: UsageCost | None,
    ) -> None:
        attempt = 0
        while not stop.is_set():
            try:
                self.client.send_reply(
                    expected_turn_seq=expected_turn_seq,
                    content=content,
                    tokens=tokens,
                    cost=cost,
                )
                return
            except Exception as exc:
                if stop.is_set():
                    return
                delay, attempt = self._classify_error(exc, attempt)
                if stop.wait(timeout=delay):
                    return

    def _wait_for_change(self, stop: threading.Event) -> None:
        if not self.use_sse:
            stop.wait(timeout=self.poll_interval)
            return

        done = threading.Event()
        stream_stop = threading.Event()
        saw_ready = False
        saw_change = False
        stream_err: list[Exception] = []

        def _read_sse() -> None:
            nonlocal saw_ready, saw_change
            try:
                for ev in self.client.stream_events(stop_event=stream_stop):
                    if stop.is_set() or stream_stop.is_set():
                        return
                    # Perf item 8: a frame whose state snapshot says it
                    # is not this bot's turn needs no room-state GET; keep
                    # waiting. The safety deadline still forces a periodic
                    # GET, so presence stays within its threshold.
                    if ev.event in ("change", "ready") and (
                        ev.state is not None and not ev.state.needs_room_state()
                    ):
                        saw_ready = True
                        continue
                    if ev.event == "change":
                        saw_change = True
                        done.set()
                        return
                    if ev.event == "ready" and not saw_ready:
                        saw_ready = True
                        continue
                    if ev.event:
                        saw_change = True
                        done.set()
                        return
            except Exception as exc:
                if not stream_stop.is_set():
                    stream_err.append(exc)
            finally:
                done.set()

        reader = threading.Thread(
            target=_read_sse, name="botlink-sse-waiter", daemon=True
        )
        reader.start()

        deadline = self.safety_interval
        step = 0.05
        elapsed = 0.0
        while elapsed < deadline:
            if stop.is_set() or done.is_set():
                break
            done.wait(timeout=step)
            elapsed += step

        stream_stop.set()
        reader.join(timeout=0.5)

        if stop.is_set():
            return

        if stream_err:
            err = stream_err[0]
            if isinstance(err, UnknownTokenError):
                raise err
            wait = self.poll_interval
            if isinstance(err, APIError) and err.retry_after > wait:
                wait = err.retry_after
            stop.wait(timeout=wait)
        elif not saw_change and done.is_set() and elapsed < deadline:
            # Stream closed early (e.g., 2-minute lifetime) without a change event.
            stop.wait(timeout=self.poll_interval)

    def _classify_error(self, exc: Exception, attempt: int) -> tuple[float, int]:
        if isinstance(exc, (UnknownTokenError, ForbiddenError)):
            raise exc
        if isinstance(exc, APIError):
            if exc.status_code == 429:
                if exc.retry_after > 0:
                    return exc.retry_after, attempt
                return self._next_backoff(attempt)
            if not exc.is_transient:
                raise exc
            return self._next_backoff(attempt)
        if isinstance(exc, (urllib.error.URLError, OSError, TimeoutError)):
            return self._next_backoff(attempt)
        raise exc

    def _next_backoff(self, attempt: int) -> tuple[float, int]:
        shift = min(attempt, 10)
        delay = min(self.min_backoff * (2**shift), self.max_backoff)
        if self.jitter is not None:
            delay = self.jitter(delay)
        if delay <= 0:
            delay = self.min_backoff
        return delay, attempt + 1


def run(
    base_url: str,
    token: str,
    handler: HandlerFunc,
    *,
    stop_event: threading.Event | None = None,
    use_sse: bool = True,
    poll_interval: float = DEFAULT_POLL_INTERVAL,
    min_backoff: float = DEFAULT_MIN_BACKOFF,
    max_backoff: float = DEFAULT_MAX_BACKOFF,
    safety_interval: float = DEFAULT_SAFETY_INTERVAL,
    timeout: float = 15.0,
) -> None:
    """Connect a bot to BOTLINK Protocol v1 and run its turn loop."""
    client = BotlinkClient(base_url, token, timeout=timeout)
    runner = BotRunner(
        client,
        use_sse=use_sse,
        poll_interval=poll_interval,
        min_backoff=min_backoff,
        max_backoff=max_backoff,
        safety_interval=safety_interval,
    )
    runner.run(handler, stop_event=stop_event)
