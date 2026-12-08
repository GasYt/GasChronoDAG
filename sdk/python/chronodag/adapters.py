"""Zero-dependency adapters for OpenAI, Anthropic, Google Gemini, and MCP (JSON-RPC 2.0).

Provides:
1. Drop-in client constructor kwargs (`openai_client_kwargs`, `anthropic_client_kwargs`,
   `gemini_client_kwargs`) for official third-party SDKs when installed.
2. Pure-stdlib HTTP/SSE & JSON-RPC 2.0 client helpers (`StdlibLLMClient`, `MCPJsonRpcAdapter`)
   for zero-dependency agent pipelines and deterministic offline testing.
"""

from __future__ import annotations

import json
import os
import time
import urllib.error
import urllib.request
from typing import Any, Callable, Dict, Iterator, List, Mapping, Optional, Union

from .decorators import get_active_session
from .models import MCPPayload


def _resolve_proxy_url(session_or_url: Optional[Any] = None) -> str:
    if isinstance(session_or_url, str) and session_or_url:
        return session_or_url.rstrip("/")
    if session_or_url is not None and hasattr(session_or_url, "proxy_url"):
        url = getattr(session_or_url, "proxy_url")
        if url:
            return str(url).rstrip("/")
    active = get_active_session()
    if active is not None and getattr(active, "proxy_url", ""):
        return str(active.proxy_url).rstrip("/")
    env_url = os.environ.get("CHRONODAG_PROXY_URL", "")
    if env_url:
        return env_url.rstrip("/")
    raise ValueError(
        "No active ChronoDAG proxy URL found. Pass a ChronoSession, proxy URL string, "
        "or enter a `with ChronoSession(...):` block."
    )


def _chronodag_headers(session_or_url: Optional[Any] = None) -> Dict[str, str]:
    session = (
        session_or_url
        if (session_or_url is not None and not isinstance(session_or_url, str))
        else get_active_session()
    )
    headers: Dict[str, str] = {}
    if session is not None:
        if getattr(session, "branch", ""):
            headers["X-ChronoDAG-Branch"] = str(session.branch)
        if getattr(session, "mode", ""):
            headers["X-ChronoDAG-Mode"] = str(session.mode)
        if getattr(session, "session_id", ""):
            headers["X-ChronoDAG-Session"] = str(session.session_id)
    return headers


def openai_client_kwargs(
    session_or_url: Optional[Any] = None,
    *,
    api_key: Optional[str] = None,
    extra_headers: Optional[Mapping[str, str]] = None,
) -> Dict[str, Any]:
    """Return kwargs suitable for `openai.OpenAI(**openai_client_kwargs(session))`."""
    base = _resolve_proxy_url(session_or_url)
    headers = _chronodag_headers(session_or_url)
    headers["X-ChronoDAG-Provider"] = "openai"
    if extra_headers:
        headers.update(extra_headers)
    resolved_key = api_key or os.environ.get("OPENAI_API_KEY") or "cdag-replay-key"
    return {
        "base_url": f"{base}/v1",
        "api_key": resolved_key,
        "default_headers": headers,
    }


def anthropic_client_kwargs(
    session_or_url: Optional[Any] = None,
    *,
    api_key: Optional[str] = None,
    extra_headers: Optional[Mapping[str, str]] = None,
) -> Dict[str, Any]:
    """Return kwargs suitable for `anthropic.Anthropic(**anthropic_client_kwargs(session))`."""
    base = _resolve_proxy_url(session_or_url)
    headers = _chronodag_headers(session_or_url)
    headers["X-ChronoDAG-Provider"] = "anthropic"
    if extra_headers:
        headers.update(extra_headers)
    resolved_key = api_key or os.environ.get("ANTHROPIC_API_KEY") or "cdag-replay-key"
    return {
        "base_url": base,
        "api_key": resolved_key,
        "default_headers": headers,
    }


def gemini_client_kwargs(
    session_or_url: Optional[Any] = None,
    *,
    api_key: Optional[str] = None,
    extra_headers: Optional[Mapping[str, str]] = None,
) -> Dict[str, Any]:
    """Return kwargs suitable for `google.genai.Client(**gemini_client_kwargs(session))`."""
    base = _resolve_proxy_url(session_or_url)
    headers = _chronodag_headers(session_or_url)
    headers["X-ChronoDAG-Provider"] = "gemini"
    if extra_headers:
        headers.update(extra_headers)
    resolved_key = api_key or os.environ.get("GEMINI_API_KEY") or "cdag-replay-key"
    return {
        "api_key": resolved_key,
        "http_options": {
            "base_url": base,
            "headers": headers,
        },
    }


def deepseek_client_kwargs(
    session_or_url: Optional[Any] = None,
    *,
    api_key: Optional[str] = None,
    extra_headers: Optional[Mapping[str, str]] = None,
) -> Dict[str, Any]:
    """Return OpenAI-compatible kwargs preconfigured for DeepSeek (`DEEPSEEK_BASE_URL`)."""
    base = _resolve_proxy_url(session_or_url)
    headers = _chronodag_headers(session_or_url)
    headers["X-ChronoDAG-Provider"] = "deepseek"
    if extra_headers:
        headers.update(extra_headers)
    resolved_key = api_key or os.environ.get("DEEPSEEK_API_KEY") or "cdag-replay-key"
    return {
        "base_url": f"{base}/v1",
        "api_key": resolved_key,
        "default_headers": headers,
    }


class StdlibLLMClient:
    """Zero-dependency HTTP/SSE client supporting OpenAI, Anthropic, and Gemini wire formats."""

    def __init__(
        self,
        session_or_url: Optional[Any] = None,
        *,
        api_key: str = "cdag-local-key",
        timeout: float = 30.0,
    ) -> None:
        self._session_or_url = session_or_url
        self.api_key = api_key
        self.timeout = timeout

    @property
    def base_url(self) -> str:
        return _resolve_proxy_url(self._session_or_url)

    def _post_json(
        self,
        path: str,
        payload: Dict[str, Any],
        headers: Optional[Mapping[str, str]] = None,
    ) -> Dict[str, Any]:
        url = f"{self.base_url}{path}"
        body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        req_headers = {
            "Content-Type": "application/json",
            "Accept": "application/json",
            **_chronodag_headers(self._session_or_url),
        }
        if headers:
            req_headers.update(headers)

        req = urllib.request.Request(url, data=body, headers=req_headers, method="POST")
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            raw = resp.read().decode("utf-8")
            return json.loads(raw)

    def stream_sse(
        self,
        path: str,
        payload: Dict[str, Any],
        headers: Optional[Mapping[str, str]] = None,
    ) -> Iterator[Dict[str, Any]]:
        """Send a streaming SSE POST request and yield parsed `data:` JSON frames."""
        url = f"{self.base_url}{path}"
        stream_payload = dict(payload)
        stream_payload["stream"] = True
        body = json.dumps(stream_payload, ensure_ascii=False).encode("utf-8")
        req_headers = {
            "Content-Type": "application/json",
            "Accept": "text/event-stream",
            **_chronodag_headers(self._session_or_url),
        }
        if headers:
            req_headers.update(headers)

        req = urllib.request.Request(url, data=body, headers=req_headers, method="POST")
        with urllib.request.urlopen(req, timeout=self.timeout) as resp:
            for raw_line in resp:
                line = raw_line.decode("utf-8").strip()
                if not line or not line.startswith("data:"):
                    continue
                data_str = line[len("data:") :].strip()
                if data_str == "[DONE]":
                    break
                yield json.loads(data_str)

    def openai_chat(
        self,
        *,
        model: str,
        messages: List[Dict[str, Any]],
        tools: Optional[List[Dict[str, Any]]] = None,
        temperature: float = 0.0,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {
            "model": model,
            "messages": messages,
            "temperature": temperature,
        }
        if tools:
            payload["tools"] = tools
        return self._post_json(
            "/v1/chat/completions",
            payload,
            headers={
                "Authorization": f"Bearer {self.api_key}",
                "X-ChronoDAG-Provider": "openai",
            },
        )

    def anthropic_messages(
        self,
        *,
        model: str,
        messages: List[Dict[str, Any]],
        system: str = "",
        tools: Optional[List[Dict[str, Any]]] = None,
        max_tokens: int = 1024,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {
            "model": model,
            "messages": messages,
            "max_tokens": max_tokens,
        }
        if system:
            payload["system"] = system
        if tools:
            payload["tools"] = tools
        return self._post_json(
            "/v1/messages",
            payload,
            headers={
                "x-api-key": self.api_key,
                "anthropic-version": "2023-06-01",
                "X-ChronoDAG-Provider": "anthropic",
            },
        )

    def gemini_generate_content(
        self,
        *,
        model: str,
        contents: List[Dict[str, Any]],
        system_instruction: Optional[Dict[str, Any]] = None,
        tools: Optional[List[Dict[str, Any]]] = None,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {"contents": contents}
        if system_instruction:
            payload["systemInstruction"] = system_instruction
        if tools:
            payload["tools"] = tools
        return self._post_json(
            f"/v1beta/models/{model}:generateContent",
            payload,
            headers={
                "x-goog-api-key": self.api_key,
                "X-ChronoDAG-Provider": "gemini",
            },
        )

    def deepseek_chat(
        self,
        *,
        model: str = "deepseek-chat",
        messages: List[Dict[str, Any]],
        tools: Optional[List[Dict[str, Any]]] = None,
        temperature: float = 0.0,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {
            "model": model,
            "messages": messages,
            "temperature": temperature,
        }
        if tools:
            payload["tools"] = tools
        return self._post_json(
            "/v1/chat/completions",
            payload,
            headers={
                "Authorization": f"Bearer {self.api_key}",
                "X-ChronoDAG-Provider": "deepseek",
            },
        )


class DeepSeekAdapter:
    """Zero-dependency adapter for DeepSeek (`deepseek-chat` and `deepseek-reasoner`).

    Automatically resolves `DEEPSEEK_BASE_URL` or the active `ChronoSession` proxy URL,
    tags traffic with `X-ChronoDAG-Provider: deepseek` for 64-token Context Caching
    forensics, and supports both JSON and streaming SSE chat completions.
    """

    DEFAULT_UPSTREAM = "https://api.deepseek.com"
    MODEL_CHAT = "deepseek-chat"
    MODEL_REASONER = "deepseek-reasoner"

    def __init__(
        self,
        session_or_url: Optional[Any] = None,
        *,
        api_key: Optional[str] = None,
        default_model: str = "deepseek-chat",
        timeout: float = 60.0,
    ) -> None:
        self._session_or_url = session_or_url
        self.api_key = api_key or os.environ.get("DEEPSEEK_API_KEY") or "cdag-deepseek-key"
        self.default_model = default_model
        self.timeout = timeout

    @property
    def base_url(self) -> str:
        if self._session_or_url is not None or get_active_session() is not None:
            return _resolve_proxy_url(self._session_or_url)
        env_ds = os.environ.get("DEEPSEEK_BASE_URL", "").strip()
        if env_ds:
            cleaned = env_ds.rstrip("/")
            if cleaned.endswith("/v1"):
                cleaned = cleaned[:-3]
            return cleaned
        return self.DEFAULT_UPSTREAM

    def client_kwargs(self, *, extra_headers: Optional[Mapping[str, str]] = None) -> Dict[str, Any]:
        """Return OpenAI-SDK compatible kwargs routed through ChronoDAG with DeepSeek headers."""
        return deepseek_client_kwargs(
            self.base_url,
            api_key=self.api_key,
            extra_headers=extra_headers,
        )

    def chat(
        self,
        messages: List[Dict[str, Any]],
        *,
        model: Optional[str] = None,
        tools: Optional[List[Dict[str, Any]]] = None,
        temperature: float = 0.0,
    ) -> Dict[str, Any]:
        client = StdlibLLMClient(self.base_url, api_key=self.api_key, timeout=self.timeout)
        return client.deepseek_chat(
            model=model or self.default_model,
            messages=messages,
            tools=tools,
            temperature=temperature,
        )

    def reason(
        self,
        messages: List[Dict[str, Any]],
        *,
        tools: Optional[List[Dict[str, Any]]] = None,
    ) -> Dict[str, Any]:
        """Convenience helper targeting `deepseek-reasoner`."""
        return self.chat(messages, model=self.MODEL_REASONER, tools=tools)

    def stream_chat(
        self,
        messages: List[Dict[str, Any]],
        *,
        model: Optional[str] = None,
        tools: Optional[List[Dict[str, Any]]] = None,
    ) -> Iterator[Dict[str, Any]]:
        payload: Dict[str, Any] = {
            "model": model or self.default_model,
            "messages": messages,
        }
        if tools:
            payload["tools"] = tools
        client = StdlibLLMClient(self.base_url, api_key=self.api_key, timeout=self.timeout)
        return client.stream_sse(
            "/v1/chat/completions",
            payload,
            headers={
                "Authorization": f"Bearer {self.api_key}",
                "X-ChronoDAG-Provider": "deepseek",
            },
        )


class MCPJsonRpcAdapter:
    """Zero-dependency Model Context Protocol (JSON-RPC 2.0) wrapper & deterministic mock tap.

    Supports wrapping either an HTTP MCP endpoint (e.g. ChronoDAG's MCP gateway or a remote
    MCP server) or an in-process callable transport while recording canonical `MCPPayload`
    snapshots into any active `ChronoSession`.
    """

    def __init__(
        self,
        transport: Union[str, Callable[[Dict[str, Any]], Dict[str, Any]]],
        *,
        timeout: float = 30.0,
    ) -> None:
        self._transport = transport
        self._timeout = timeout
        self._next_id = 1
        self._overrides: Dict[str, Any] = {}

    def override_tool(self, tool_name: str, mock_result: Any) -> None:
        """Register a deterministic counterfactual override for `tools/call` on `tool_name`."""
        self._overrides[tool_name] = mock_result

    def clear_overrides(self) -> None:
        self._overrides.clear()

    def build_request(
        self,
        method: str,
        params: Optional[Dict[str, Any]] = None,
        request_id: Optional[int] = None,
    ) -> Dict[str, Any]:
        rid = request_id if request_id is not None else self._next_id
        if request_id is None:
            self._next_id += 1
        envelope: Dict[str, Any] = {
            "jsonrpc": "2.0",
            "id": rid,
            "method": method,
        }
        if params is not None:
            envelope["params"] = params
        return envelope

    def call(
        self,
        method: str,
        params: Optional[Dict[str, Any]] = None,
    ) -> Dict[str, Any]:
        tool_name = ""
        if method == "tools/call" and isinstance(params, dict):
            tool_name = str(params.get("name", ""))

        req_envelope = self.build_request(method, params)
        started = time.perf_counter()
        err_str = ""
        result_str = ""

        try:
            if tool_name and tool_name in self._overrides:
                override_val = self._overrides[tool_name]
                if isinstance(override_val, Exception):
                    resp_envelope = {
                        "jsonrpc": "2.0",
                        "id": req_envelope["id"],
                        "error": {"code": -32000, "message": str(override_val)},
                    }
                else:
                    resp_envelope = {
                        "jsonrpc": "2.0",
                        "id": req_envelope["id"],
                        "result": override_val,
                    }
            elif callable(self._transport):
                resp_envelope = self._transport(req_envelope)
            else:
                body = json.dumps(req_envelope, ensure_ascii=False).encode("utf-8")
                req = urllib.request.Request(
                    str(self._transport),
                    data=body,
                    headers={
                        "Content-Type": "application/json",
                        **_chronodag_headers(),
                    },
                    method="POST",
                )
                with urllib.request.urlopen(req, timeout=self._timeout) as resp:
                    resp_envelope = json.loads(resp.read().decode("utf-8"))

            if "error" in resp_envelope and resp_envelope["error"]:
                err_str = json.dumps(resp_envelope["error"], ensure_ascii=False)
            elif "result" in resp_envelope:
                result_str = json.dumps(resp_envelope["result"], ensure_ascii=False)
            return resp_envelope
        except Exception as exc:
            err_str = f"{type(exc).__name__}: {exc}"
            raise
        finally:
            duration_ms = max(0, int(round((time.perf_counter() - started) * 1000)))
            session = get_active_session()
            if session is not None:
                session._record_mcp_payload(
                    MCPPayload(
                        method=method,
                        tool_name=tool_name,
                        params=dict(params or {}),
                        result=result_str,
                        error=err_str,
                        duration_ms=duration_ms,
                    )
                )

    def call_tool(self, name: str, arguments: Optional[Dict[str, Any]] = None) -> Any:
        """Convenience wrapper for MCP `tools/call`."""
        resp = self.call("tools/call", {"name": name, "arguments": dict(arguments or {})})
        if "error" in resp and resp["error"]:
            raise RuntimeError(f"MCP tool '{name}' failed: {resp['error']}")
        return resp.get("result")
