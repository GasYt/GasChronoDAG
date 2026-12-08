"""Unit tests for ChronoDAG Python SDK core components (zero external dependencies)."""

from __future__ import annotations

import asyncio
import json
import os
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from typing import Any, Dict

import pytest

from chronodag import (
    AtraceFormatError,
    BRANCH_STATUS_PASSED,
    MUTATION_PROMPT_EDIT,
    NODE_KIND_LLM_RESPONSE,
    NODE_KIND_TOOL_CALL,
    PROVIDER_ANTHROPIC,
    Branch,
    Capsule,
    ChronoSession,
    ExecutionNode,
    LLMSnapshot,
    MCPJsonRpcAdapter,
    Message,
    MutationSpec,
    ToolCall,
    ToolDef,
    anthropic_client_kwargs,
    decode_atrace,
    encode_atrace,
    gemini_client_kwargs,
    get_active_session,
    inject_proxy_env,
    openai_client_kwargs,
    trace,
)


def test_schema_roundtrip_matches_go_json_tags() -> None:
    node = ExecutionNode(
        id="node-01",
        parent_id="node-00",
        branch="main",
        step=1,
        kind=NODE_KIND_LLM_RESPONSE,
        label="Verify JWT Claims",
        fs_tree_hash="sha256:abcdef123456",
        llm=LLMSnapshot(
            provider=PROVIDER_ANTHROPIC,
            model="claude-3-7-sonnet",
            system_prompt="You are a security engineer.",
            tools=[ToolDef(name="read_file", description="Read workspace file", schema={"type": "object"})],
            messages=[Message(role="user", content="Inspect auth/jwt.go")],
            response_text="Checking clock skew tolerance.",
            tool_calls=[ToolCall(id="call_1", name="read_file", arguments='{"path":"auth/jwt.go"}')],
            input_tokens=2048,
            output_tokens=128,
            cached_tokens=1536,
            latency_ms=420,
            ttft_ms=85,
            cost_usd=0.0042,
        ),
    )
    branch = Branch(
        name="fix/clock-skew",
        head_node_id="node-01",
        parent_branch="main",
        forked_from_node_id="node-00",
        status=BRANCH_STATUS_PASSED,
        mutation=MutationSpec(
            kind=MUTATION_PROMPT_EDIT,
            target="systemPrompt",
            before="Old prompt",
            after="Enforce UTC clock skew <= 30s",
        ),
    )
    capsule = Capsule(
        id="cap-jwt",
        name="JWT Regression",
        description="Auth regression trace",
        root_node_id="node-00",
        default_branch="main",
        branches={"fix/clock-skew": branch},
        nodes={"node-01": node},
    )

    raw = capsule.to_dict()
    assert raw["rootNodeID"] == "node-00"
    assert raw["defaultBranch"] == "main"
    assert raw["branches"]["fix/clock-skew"]["headNodeID"] == "node-01"
    assert raw["branches"]["fix/clock-skew"]["forkedFromNodeID"] == "node-00"
    assert raw["nodes"]["node-01"]["parentID"] == "node-00"
    assert raw["nodes"]["node-01"]["fsTreeHash"] == "sha256:abcdef123456"
    assert raw["nodes"]["node-01"]["llm"]["inputTokens"] == 2048
    assert raw["nodes"]["node-01"]["llm"]["ttftMs"] == 85
    assert raw["nodes"]["node-01"]["llm"]["costUSD"] == pytest.approx(0.0042)

    restored = Capsule.from_dict(json.loads(json.dumps(raw)))
    assert restored.id == "cap-jwt"
    assert restored.total_cost_usd == pytest.approx(0.0042)
    assert restored.nodes["node-01"].llm is not None
    assert restored.nodes["node-01"].llm.tool_calls[0].name == "read_file"


def test_inject_proxy_env_scopes_and_restores_cleanly(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("OPENAI_BASE_URL", "https://api.openai.com/v1")
    monkeypatch.delenv("ANTHROPIC_BASE_URL", raising=False)
    monkeypatch.delenv("OPENAI_API_KEY", raising=False)

    with inject_proxy_env("http://127.0.0.1:19876", mode="replay", branch="fork-a"):
        assert os.environ["OPENAI_BASE_URL"] == "http://127.0.0.1:19876/v1"
        assert os.environ["ANTHROPIC_BASE_URL"] == "http://127.0.0.1:19876"
        assert os.environ["GEMINI_API_BASE"] == "http://127.0.0.1:19876"
        assert os.environ["CHRONODAG_MODE"] == "replay"
        assert os.environ["CHRONODAG_BRANCH"] == "fork-a"
        assert os.environ["OPENAI_API_KEY"] == "cdag-deterministic-replay-key"

    assert os.environ["OPENAI_BASE_URL"] == "https://api.openai.com/v1"
    assert "ANTHROPIC_BASE_URL" not in os.environ
    assert "OPENAI_API_KEY" not in os.environ


def test_trace_decorator_sync_async_nesting_and_errors() -> None:
    @trace(name="inner_tool", kind=NODE_KIND_TOOL_CALL)
    def inner_tool(x: int) -> int:
        return x * 3

    @trace(name="outer_agent")
    def outer_agent(v: int) -> Dict[str, int]:
        return {"value": inner_tool(v) + 1}

    @trace(name="async_planner")
    async def async_planner(topic: str) -> str:
        await asyncio.sleep(0.005)
        return f"plan:{topic}"

    @trace(name="failing_step")
    def failing_step() -> None:
        raise ValueError("stale config token")

    # Outside a session, @trace is a zero-overhead pass-through
    assert outer_agent(4) == {"value": 13}
    assert get_active_session() is None

    with ChronoSession(proxy_url="http://127.0.0.1:19999", start_proxy=False) as sess:
        assert get_active_session() is sess
        assert outer_agent(5) == {"value": 16}
        res = asyncio.run(async_planner("jwt"))
        assert res == "plan:jwt"
        with pytest.raises(ValueError, match="stale config token"):
            failing_step()

    assert get_active_session() is None
    assert len(sess.events) == 4

    by_name = {e.name: e for e in sess.events}
    assert by_name["inner_tool"].parent_span_id == by_name["outer_agent"].span_id
    assert by_name["outer_agent"].parent_span_id == ""
    assert '"value": 16' in by_name["outer_agent"].output
    assert "plan:jwt" in by_name["async_planner"].output
    assert "ValueError: stale config token" in by_name["failing_step"].error


def test_provider_kwargs_and_mcp_adapter_with_counterfactual_override() -> None:
    def fake_mcp_server(req: Dict[str, Any]) -> Dict[str, Any]:
        params = req.get("params") or {}
        return {
            "jsonrpc": "2.0",
            "id": req["id"],
            "result": {"tool": params.get("name"), "content": "live_db_value"},
        }

    mcp = MCPJsonRpcAdapter(fake_mcp_server)

    with ChronoSession(
        proxy_url="http://127.0.0.1:18888",
        mode="fork",
        branch="exp/mock-mcp",
        start_proxy=False,
    ) as sess:
        oa = openai_client_kwargs(sess)
        assert oa["base_url"] == "http://127.0.0.1:18888/v1"
        assert oa["default_headers"]["X-ChronoDAG-Branch"] == "exp/mock-mcp"
        assert oa["default_headers"]["X-ChronoDAG-Provider"] == "openai"

        an = anthropic_client_kwargs(sess)
        assert an["base_url"] == "http://127.0.0.1:18888"
        assert an["default_headers"]["X-ChronoDAG-Provider"] == "anthropic"

        gm = gemini_client_kwargs(sess)
        assert gm["http_options"]["base_url"] == "http://127.0.0.1:18888"
        assert gm["http_options"]["headers"]["X-ChronoDAG-Provider"] == "gemini"

        live_out = mcp.call_tool("query_config", {"key": "jwt_ttl"})
        assert live_out["content"] == "live_db_value"

        # Apply counterfactual override
        mcp.override_tool("query_config", {"tool": "query_config", "content": "3600s_fixed"})
        fork_out = mcp.call_tool("query_config", {"key": "jwt_ttl"})
        assert fork_out["content"] == "3600s_fixed"

    assert len(sess.mcp_calls) == 2
    assert sess.mcp_calls[0].tool_name == "query_config"
    assert "live_db_value" in sess.mcp_calls[0].result
    assert "3600s_fixed" in sess.mcp_calls[1].result


def test_stdlib_llm_client_http_and_sse_streaming() -> None:
    class MockHandler(BaseHTTPRequestHandler):
        def log_message(self, fmt: str, *args: Any) -> None:
            return

        def do_POST(self) -> None:
            length = int(self.headers.get("Content-Length", "0"))
            body = json.loads(self.rfile.read(length).decode("utf-8"))
            if body.get("stream"):
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                chunks = [
                    {"id": "1", "choices": [{"delta": {"content": "Chrono"}}]},
                    {"id": "1", "choices": [{"delta": {"content": "DAG"}}]},
                ]
                for c in chunks:
                    self.wfile.write(f"data: {json.dumps(c)}\n\n".encode("utf-8"))
                self.wfile.write(b"data: [DONE]\n\n")
                self.wfile.flush()
                return

            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            resp = {
                "path": self.path,
                "provider_header": self.headers.get("X-ChronoDAG-Provider"),
                "branch_header": self.headers.get("X-ChronoDAG-Branch"),
                "choices": [{"message": {"role": "assistant", "content": "OK"}}],
            }
            self.wfile.write(json.dumps(resp).encode("utf-8"))

    server = ThreadingHTTPServer(("127.0.0.1", 0), MockHandler)
    port = server.server_address[1]
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()

    try:
        with ChronoSession(
            proxy_url=f"http://127.0.0.1:{port}",
            branch="main",
            start_proxy=False,
        ) as sess:
            client = sess.client()
            chat_resp = client.openai_chat(
                model="gpt-4o-mini",
                messages=[{"role": "user", "content": "ping"}],
            )
            assert chat_resp["path"] == "/v1/chat/completions"
            assert chat_resp["provider_header"] == "openai"
            assert chat_resp["branch_header"] == "main"

            frames = list(
                client.stream_sse(
                    "/v1/chat/completions",
                    {"model": "gpt-4o-mini", "messages": [{"role": "user", "content": "stream"}]},
                )
            )
            joined = "".join(f["choices"][0]["delta"]["content"] for f in frames)
            assert joined == "ChronoDAG"
    finally:
        server.shutdown()
        server.server_close()


def test_atrace_binary_codec_roundtrip_and_tamper_detection() -> None:
    import hashlib

    blob_content = b"package auth\nfunc VerifyJWT() bool { return true }\n"
    blob_hash = hashlib.sha256(blob_content).hexdigest()
    capsule = Capsule(
        id="cap-bin-01",
        name="Binary Codec Roundtrip",
        description="Verify CDAG\\x01 wire compatibility with Go atrace package",
        root_node_id="n1",
        default_branch="main",
        branches={"main": Branch(name="main", head_node_id="n1", status=BRANCH_STATUS_PASSED)},
        nodes={
            "n1": ExecutionNode(
                id="n1",
                branch="main",
                step=1,
                kind=NODE_KIND_TOOL_CALL,
                label="Init Workspace",
                fs_tree_hash=blob_hash,
            )
        },
    )

    encoded = encode_atrace(capsule, {blob_hash: blob_content})
    assert encoded[:5] == b"CDAG\x01"
    assert len(encoded) >= 48

    decoded_cap, decoded_blobs = decode_atrace(encoded)
    assert decoded_cap.id == "cap-bin-01"
    assert decoded_cap.branches["main"].head_node_id == "n1"
    assert decoded_blobs[blob_hash] == blob_content

    # Flip a byte inside the archive body -> SHA-256 trailer must reject
    tampered = bytearray(encoded)
    tampered[12] ^= 0xFF
    with pytest.raises(AtraceFormatError, match="checksum mismatch"):
        decode_atrace(bytes(tampered))

    # Corrupt magic header -> must reject
    bad_magic = b"NOPE\x01" + encoded[5:]
    with pytest.raises(AtraceFormatError, match="magic"):
        decode_atrace(bad_magic)

