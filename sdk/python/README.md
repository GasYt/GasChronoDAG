# ChronoDAG Python SDK

Zero-dependency Python SDK for **ChronoDAG** — record deterministic `.atrace` agent execution capsules, replay multi-turn LLM & MCP workflows with **zero upstream token cost**, fork counterfactual timelines, and audit KV-Cache prefix busts via `ContextCC`.

## Features

- **Zero Mandatory External Dependencies**: Built strictly on the Python 3.10+ standard library (`urllib`, `contextvars`, `dataclasses`, `subprocess`, `json`). Zero version conflicts with `openai`, `anthropic`, `google-genai`, `pydantic`, or `httpx`.
- **`ChronoSession` Context Manager**: Automatically spawns and tears down the native `chronodag` transparent HTTP/SSE proxy in `record`, `replay`, or `fork` mode while scoping proxy environment variables cleanly.
- **`@trace` Decorator**: Works transparently on both synchronous (`def`) and asynchronous (`async def`) agent functions and tool handlers, tracking execution steps via `contextvars`.
- **Provider & MCP Convenience Adapters**: Drop-in configuration helpers and stdlib HTTP/JSON-RPC adapters for **OpenAI**, **Anthropic**, **Google Gemini**, and **Model Context Protocol (MCP)**.
- **Typed CLI Bridge (`ChronoCLI`)**: Programmatic access to `xray`, `compile` (`-O0`..`-O3`), `bisect`, `fork`, `diff`, and `replay`.

## Quickstart

```python
from chronodag import ChronoSession, trace, openai_client_kwargs

@trace(kind="tool_call", name="verify_jwt_signature")
def verify_jwt(token: str) -> dict:
    return {"valid": True, "sub": "user_42"}

with ChronoSession("incident.atrace", mode="record", upstream_url="https://api.openai.com") as session:
    # Automatically injects OPENAI_BASE_URL / ANTHROPIC_BASE_URL -> local ChronoDAG proxy
    kwargs = openai_client_kwargs(session)
    result = verify_jwt("eyJhbGciOiJIUzI1NiIs...")

# Inspect KV-Cache busts and compile context at -O2
xray_report = session.xray(backend="anthropic")
opt_report = session.compile(opt_level="O2", backend="anthropic")
```

## Running Tests

```bash
cd sdk/python
python -m pytest -v
```
