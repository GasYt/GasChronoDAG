"""`@trace` execution decorator and `contextvars`-backed active session propagation."""

from __future__ import annotations

import contextvars
import functools
import inspect
import json
import time
from dataclasses import dataclass, field
from typing import Any, Callable, Dict, List, Optional, TypeVar, overload

from .models import NODE_KIND_TOOL_CALL, utc_now_iso

F = TypeVar("F", bound=Callable[..., Any])

_ACTIVE_SESSION: contextvars.ContextVar[Optional[Any]] = contextvars.ContextVar(
    "chronodag_active_session", default=None
)
_SPAN_STACK: contextvars.ContextVar[tuple[str, ...]] = contextvars.ContextVar(
    "chronodag_span_stack", default=()
)


@dataclass
class TraceEvent:
    """In-memory span record captured by `@trace` inside a `ChronoSession`."""

    span_id: str
    parent_span_id: str
    name: str
    kind: str
    step: int
    timestamp: str
    duration_ms: int
    inputs: str
    output: str = ""
    error: str = ""
    metadata: Dict[str, Any] = field(default_factory=dict)

    def to_dict(self) -> Dict[str, Any]:
        out: Dict[str, Any] = {
            "spanID": self.span_id,
            "name": self.name,
            "kind": self.kind,
            "step": self.step,
            "timestamp": self.timestamp,
            "durationMs": self.duration_ms,
            "inputs": self.inputs,
        }
        if self.parent_span_id:
            out["parentSpanID"] = self.parent_span_id
        if self.output:
            out["output"] = self.output
        if self.error:
            out["error"] = self.error
        if self.metadata:
            out["metadata"] = self.metadata
        return out


def get_active_session() -> Optional[Any]:
    """Return the active `ChronoSession` bound to the current thread or asyncio task, if any."""
    return _ACTIVE_SESSION.get()


def _set_active_session(session: Optional[Any]) -> contextvars.Token[Optional[Any]]:
    return _ACTIVE_SESSION.set(session)


def _reset_active_session(token: contextvars.Token[Optional[Any]]) -> None:
    _ACTIVE_SESSION.reset(token)


def _safe_serialize(value: Any, max_chars: int = 8192) -> str:
    try:
        rendered = json.dumps(value, ensure_ascii=False, default=str, sort_keys=True)
    except Exception:
        rendered = repr(value)
    if len(rendered) > max_chars:
        return rendered[: max_chars - 16] + "...<truncated>"
    return rendered


@overload
def trace(func: F) -> F: ...


@overload
def trace(
    *,
    name: Optional[str] = None,
    kind: str = NODE_KIND_TOOL_CALL,
    capture_args: bool = True,
    capture_result: bool = True,
    metadata: Optional[Dict[str, Any]] = None,
) -> Callable[[F], F]: ...


def trace(
    func: Optional[F] = None,
    *,
    name: Optional[str] = None,
    kind: str = NODE_KIND_TOOL_CALL,
    capture_args: bool = True,
    capture_result: bool = True,
    metadata: Optional[Dict[str, Any]] = None,
) -> Any:
    """Instrument a synchronous or asynchronous agent step, tool handler, or MCP call.

    Can be used bare (`@trace`) or parameterized (`@trace(name="read_config", kind="tool_call")`).
    When executed inside an active `ChronoSession`, each invocation automatically records
    a structured `TraceEvent` with parent-child span lineage and wall-clock latency.
    """

    def decorator(target: F) -> F:
        span_name = name or target.__qualname__
        static_meta = dict(metadata or {})

        if inspect.iscoroutinefunction(target):

            @functools.wraps(target)
            async def async_wrapper(*args: Any, **kwargs: Any) -> Any:
                session = get_active_session()
                if session is None:
                    return await target(*args, **kwargs)

                stack = _SPAN_STACK.get()
                parent_id = stack[-1] if stack else ""
                step_num, span_id = session._allocate_span_id()
                inputs_str = (
                    _safe_serialize({"args": args, "kwargs": kwargs}) if capture_args else "{}"
                )
                ts = utc_now_iso()
                started = time.perf_counter()
                tok = _SPAN_STACK.set(stack + (span_id,))
                err_text = ""
                output_str = ""
                try:
                    result = await target(*args, **kwargs)
                    if capture_result:
                        output_str = _safe_serialize(result)
                    return result
                except BaseException as exc:
                    err_text = f"{type(exc).__name__}: {exc}"
                    raise
                finally:
                    _SPAN_STACK.reset(tok)
                    elapsed_ms = max(0, int(round((time.perf_counter() - started) * 1000)))
                    session._record_trace_event(
                        TraceEvent(
                            span_id=span_id,
                            parent_span_id=parent_id,
                            name=span_name,
                            kind=kind,
                            step=step_num,
                            timestamp=ts,
                            duration_ms=elapsed_ms,
                            inputs=inputs_str,
                            output=output_str,
                            error=err_text,
                            metadata=dict(static_meta),
                        )
                    )

            return async_wrapper  # type: ignore[return-value]

        @functools.wraps(target)
        def sync_wrapper(*args: Any, **kwargs: Any) -> Any:
            session = get_active_session()
            if session is None:
                return target(*args, **kwargs)

            stack = _SPAN_STACK.get()
            parent_id = stack[-1] if stack else ""
            step_num, span_id = session._allocate_span_id()
            inputs_str = (
                _safe_serialize({"args": args, "kwargs": kwargs}) if capture_args else "{}"
            )
            ts = utc_now_iso()
            started = time.perf_counter()
            tok = _SPAN_STACK.set(stack + (span_id,))
            err_text = ""
            output_str = ""
            try:
                result = target(*args, **kwargs)
                if capture_result:
                    output_str = _safe_serialize(result)
                return result
            except BaseException as exc:
                err_text = f"{type(exc).__name__}: {exc}"
                raise
            finally:
                _SPAN_STACK.reset(tok)
                elapsed_ms = max(0, int(round((time.perf_counter() - started) * 1000)))
                session._record_trace_event(
                    TraceEvent(
                        span_id=span_id,
                        parent_span_id=parent_id,
                        name=span_name,
                        kind=kind,
                        step=step_num,
                        timestamp=ts,
                        duration_ms=elapsed_ms,
                        inputs=inputs_str,
                        output=output_str,
                        error=err_text,
                        metadata=dict(static_meta),
                    )
                )

        return sync_wrapper  # type: ignore[return-value]

    if func is not None:
        return decorator(func)
    return decorator
