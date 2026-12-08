"""Unit and E2E tests for DeepSeekAdapter and ChronoDAGPlugin (including live `mcp-serve` RPC)."""

from __future__ import annotations

from pathlib import Path

import pytest

from chronodag import (
    PROVIDER_DEEPSEEK,
    ChronoDAGPlugin,
    ChronoSession,
    DeepSeekAdapter,
    deepseek_client_kwargs,
    find_chronodag_binary,
)
from mock_llm_server import MockLLMServer


REPO_ROOT = Path(__file__).resolve().parents[3]
FIXTURES_DIR = REPO_ROOT / "core" / "examples" / "fixtures"
AUTH_CAPSULE = FIXTURES_DIR / "auth-jwt-regression.atrace"
KV_CAPSULE = FIXTURES_DIR / "kv-cache-avalanche.atrace"


def test_deepseek_adapter_unit_and_env_resolution(monkeypatch: pytest.MonkeyPatch) -> None:
    assert PROVIDER_DEEPSEEK == "deepseek"
    monkeypatch.setenv("DEEPSEEK_BASE_URL", "http://127.0.0.1:19876/v1")
    monkeypatch.setenv("DEEPSEEK_API_KEY", "sk-ds-unit-test")

    adapter = DeepSeekAdapter()
    assert adapter.base_url == "http://127.0.0.1:19876"
    kw = adapter.client_kwargs()
    assert kw["base_url"] == "http://127.0.0.1:19876/v1"
    assert kw["api_key"] == "sk-ds-unit-test"
    assert kw["default_headers"]["X-ChronoDAG-Provider"] == "deepseek"

    direct_kw = deepseek_client_kwargs("http://127.0.0.1:19876", api_key="sk-direct")
    assert direct_kw["base_url"] == "http://127.0.0.1:19876/v1"
    assert direct_kw["default_headers"]["X-ChronoDAG-Provider"] == "deepseek"


def test_deepseek_adapter_chat_reasoner_and_sse_against_mock() -> None:
    with MockLLMServer() as mock_llm:
        adapter = DeepSeekAdapter(mock_llm.base_url, api_key="sk-ds-mock")

        chat_resp = adapter.chat(
            [{"role": "user", "content": "Inspect KV cache hit rate on DeepSeek."}]
        )
        assert "mock-turn-1" in chat_resp["choices"][0]["message"]["content"]
        assert mock_llm.received_requests[-1]["payload"]["model"] == "deepseek-chat"

        reason_resp = adapter.reason(
            [{"role": "user", "content": "Prove Merkle subtree pruning complexity."}]
        )
        assert "mock-turn-2" in reason_resp["choices"][0]["message"]["content"]
        assert mock_llm.received_requests[-1]["payload"]["model"] == "deepseek-reasoner"

        frames = list(
            adapter.stream_chat(
                [{"role": "user", "content": "Stream DeepSeek response."}],
                model="deepseek-chat",
            )
        )
        joined = "".join(
            f["choices"][0].get("delta", {}).get("content", "")
            for f in frames
            if f.get("choices")
        )
        assert "mock-turn-3" in joined


def test_plugin_mcp_config_and_env_for_hosts() -> None:
    plugin = ChronoDAGPlugin()

    ag_cfg = plugin.mcp_config("antigravity", binary_path="chronodag")
    assert "chronodag_mcp" in ag_cfg["mcpServers"]
    assert ag_cfg["mcpServers"]["chronodag_mcp"]["args"] == ["mcp-serve"]

    codex_cfg = plugin.mcp_config("codex", binary_path="chronodag")
    assert codex_cfg["format"] == "toml"
    assert "[mcp_servers.chronodag]" in codex_cfg["toml"]

    cursor_cfg = plugin.mcp_config("cursor", binary_path="chronodag")
    assert "chronodag" in cursor_cfg["mcpServers"]

    ds_env = plugin.env_for("deepseek", proxy_url="http://127.0.0.1:8787")
    assert ds_env["DEEPSEEK_BASE_URL"] == "http://127.0.0.1:8787/v1"
    assert ds_env["CHRONODAG_PROVIDER"] == "deepseek"

    claude_env = plugin.env_for("claude-code", proxy_url="http://127.0.0.1:8787")
    assert claude_env["ANTHROPIC_BASE_URL"] == "http://127.0.0.1:8787"
    assert claude_env["CHRONODAG_PROVIDER"] == "anthropic"


def test_e2e_plugin_mcp_serve_and_install_dry_run(tmp_path: Path) -> None:
    """Verify real `chronodag mcp-serve` stdio JSON-RPC 2.0 tools & `install` dry-run/temp install."""
    bin_path = find_chronodag_binary()
    plugin = ChronoDAGPlugin(binary_path=bin_path)

    # 1. List all 8 native MCP tools over real stdio JSON-RPC 2.0
    tools = plugin.mcp_list_tools()
    tool_names = {t["name"] for t in tools}
    assert len(tools) == 8
    assert {
        "chronodag_xray",
        "chronodag_compile",
        "chronodag_bisect",
        "chronodag_fork",
        "chronodag_diff",
        "chronodag_inspect",
        "chronodag_snapshot",
        "chronodag_demo",
    }.issubset(tool_names)

    # 2. Invoke chronodag_xray with new DeepSeek 64-token 90%-discount policy
    ds_xray = plugin.mcp_call(
        "chronodag_xray",
        {"capsule_path": str(KV_CAPSULE), "backend": "deepseek"},
    )
    assert ds_xray["backend"] == "deepseek"
    assert ds_xray["policy"]["blockSizeTokens"] == 64

    # 3. Invoke chronodag_compile (-O1) on DeepSeek
    ds_comp = plugin.mcp_call(
        "chronodag_compile",
        {"capsule_path": str(KV_CAPSULE), "opt_level": "O1", "backend": "deepseek"},
    )
    assert ds_comp["backend"] == "deepseek"
    assert ds_comp["afterCacheHitRate"] > ds_comp["beforeCacheHitRate"]
    assert ds_comp["savingsPct"] > 50.0

    # 4. Invoke chronodag_bisect on auth-jwt-regression
    bisect_res = plugin.mcp_call("chronodag_bisect", {"capsule_path": str(AUTH_CAPSULE)})
    assert bisect_res["culpritStep"] == 19

    # 5. Verify `chronodag install all --dry-run` + real isolated Antigravity bundle install/uninstall
    dry = plugin.install("all", dry_run=True, print_only=True)
    assert dry.returncode == 0
    assert "antigravity" in dry.stdout.lower()

    ag_target = tmp_path / "ag_plugins"
    inst = plugin.install("antigravity", config_dir=str(ag_target))
    assert inst.returncode == 0
    assert (ag_target / "chronodag" / "plugin.json").is_file() or (ag_target / "plugin.json").is_file()

    uninst = plugin.uninstall("antigravity", config_dir=str(ag_target))
    assert uninst.returncode == 0
