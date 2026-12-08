"""Environment variable injection and scoped restoration for ChronoDAG transparent proxy."""

from __future__ import annotations

import os
from contextlib import contextmanager
from typing import Dict, Iterator, Mapping, Optional


# Standard upstream SDK environment variables recognized across Python LLM ecosystems:
# - OpenAI Python SDK v1+: OPENAI_BASE_URL (and legacy OPENAI_API_BASE)
# - Anthropic Python SDK:  ANTHROPIC_BASE_URL
# - Google GenAI / Gemini: GOOGLE_GEMINI_BASE_URL, GEMINI_API_BASE
PROXY_ENV_KEYS = (
    "OPENAI_BASE_URL",
    "OPENAI_API_BASE",
    "ANTHROPIC_BASE_URL",
    "DEEPSEEK_BASE_URL",
    "GOOGLE_GEMINI_BASE_URL",
    "GEMINI_API_BASE",
    "CHRONODAG_PROXY_URL",
    "CHRONODAG_MODE",
    "CHRONODAG_BRANCH",
    "CHRONODAG_CAPSULE",
)


def build_proxy_env(
    proxy_url: str,
    *,
    mode: str = "record",
    branch: str = "main",
    capsule_path: str = "",
    openai_path_suffix: str = "/v1",
    include_placeholder_keys: bool = True,
) -> Dict[str, str]:
    """Construct the environment variable dictionary pointing LLM SDKs at ChronoDAG's proxy.

    Note:
        OpenAI's official SDK appends `/chat/completions` to `OPENAI_BASE_URL`, so its base URL
        conventionally ends with `/v1` (e.g. `http://127.0.0.1:18080/v1`).
        Anthropic's official SDK appends `/v1/messages` to `ANTHROPIC_BASE_URL`, so its base URL
        is the root origin (`http://127.0.0.1:18080`).
    """
    base = proxy_url.rstrip("/")
    openai_base = f"{base}{openai_path_suffix}" if openai_path_suffix else base

    env: Dict[str, str] = {
        "OPENAI_BASE_URL": openai_base,
        "OPENAI_API_BASE": openai_base,
        "ANTHROPIC_BASE_URL": base,
        "DEEPSEEK_BASE_URL": openai_base,
        "GOOGLE_GEMINI_BASE_URL": base,
        "GEMINI_API_BASE": base,
        "CHRONODAG_PROXY_URL": base,
        "CHRONODAG_MODE": mode,
        "CHRONODAG_BRANCH": branch,
    }
    if capsule_path:
        env["CHRONODAG_CAPSULE"] = str(capsule_path)

    # In zero-token replay mode, official SDKs still check that API key env vars are non-empty
    # before sending HTTP requests to localhost. Inject harmless replay placeholders only if unset.
    if include_placeholder_keys and mode in ("replay", "fork"):
        if not os.environ.get("OPENAI_API_KEY"):
            env["OPENAI_API_KEY"] = "cdag-deterministic-replay-key"
        if not os.environ.get("ANTHROPIC_API_KEY"):
            env["ANTHROPIC_API_KEY"] = "cdag-deterministic-replay-key"
        if not os.environ.get("GEMINI_API_KEY"):
            env["GEMINI_API_KEY"] = "cdag-deterministic-replay-key"
        if not os.environ.get("DEEPSEEK_API_KEY"):
            env["DEEPSEEK_API_KEY"] = "cdag-deterministic-replay-key"

    return env


@contextmanager
def inject_proxy_env(
    proxy_url: str,
    *,
    mode: str = "record",
    branch: str = "main",
    capsule_path: str = "",
    extra_env: Optional[Mapping[str, str]] = None,
) -> Iterator[Dict[str, str]]:
    """Temporarily inject ChronoDAG proxy environment variables and restore `os.environ` on exit."""
    target_env = build_proxy_env(
        proxy_url,
        mode=mode,
        branch=branch,
        capsule_path=capsule_path,
    )
    if extra_env:
        target_env.update(extra_env)

    previous: Dict[str, Optional[str]] = {}
    for key, value in target_env.items():
        previous[key] = os.environ.get(key)
        os.environ[key] = value

    try:
        yield target_env
    finally:
        for key, old_val in previous.items():
            if old_val is None:
                os.environ.pop(key, None)
            else:
                os.environ[key] = old_val
