"""Full end-to-end integration tests driving the real compiled `chronodag` CLI transparent proxy.

Verifies the complete closed loop offline (zero external API keys, zero internet access):
  Record (HTTP + SSE + Merkle workspace) -> Export self-verifying .atrace ->
  Zero-Token Deterministic Replay (upstream dead / 0 hits) ->
  Counterfactual Fork -> KV-Cache X-Ray & ContextCC Compile -> Causal Bisect.
"""

from __future__ import annotations

import os
from pathlib import Path

import pytest

from chronodag import (
    MAGIC_V1,
    MUTATION_PROMPT_EDIT,
    ChronoCLI,
    ChronoSession,
    MutationSpec,
    find_chronodag_binary,
    load_atrace,
    trace,
)
from mock_llm_server import MockLLMServer


REPO_ROOT = Path(__file__).resolve().parents[3]
FIXTURES_DIR = REPO_ROOT / "core" / "examples" / "fixtures"


@pytest.fixture(scope="module")
def chronodag_bin() -> Path:
    return find_chronodag_binary()


def test_e2e_record_export_replay_fork_xray_closed_loop(
    tmp_path: Path,
    chronodag_bin: Path,
) -> None:
    """Prove the full Record -> .atrace -> 0-Token Replay -> Fork -> X-Ray/Compile loop."""
    workspace = tmp_path / "agent_repo"
    (workspace / "auth").mkdir(parents=True)
    (workspace / "config").mkdir(parents=True)
    jwt_file = workspace / "auth" / "jwt.go"
    cfg_file = workspace / "config" / "jwt.yaml"
    jwt_file.write_text(
        "package auth\n\nconst ClockSkewSec = 300\n\nfunc Verify() bool { return ClockSkewSec <= 30 }\n",
        encoding="utf-8",
    )
    cfg_file.write_text("clock_skew_sec: 300\nlegacy_mode: true\n", encoding="utf-8")

    capsule_path = tmp_path / "e2e_session.atrace"

    @trace(name="apply_jwt_patch", kind="tool_call")
    def apply_patch(skew: int) -> str:
        jwt_file.write_text(
            f"package auth\n\nconst ClockSkewSec = {skew}\n\nfunc Verify() bool {{ return ClockSkewSec <= 30 }}\n",
            encoding="utf-8",
        )
        return f"updated ClockSkewSec={skew}"

    # ------------------------------------------------------------------
    # Phase 1: Transparent RECORD against offline Mock LLM Server
    # ------------------------------------------------------------------
    with MockLLMServer() as mock_llm:
        with ChronoSession(
            capsule_path,
            mode="record",
            branch="main",
            upstream_url=mock_llm.base_url,
            workspace=workspace,
            binary_path=chronodag_bin,
        ) as rec_sess:
            assert os.environ["OPENAI_BASE_URL"].startswith(rec_sess.proxy_url)
            assert os.environ["ANTHROPIC_BASE_URL"] == rec_sess.proxy_url

            client = rec_sess.client()

            # Static policy preamble > 1024 tokens so Anthropic KV-Cache threshold activates
            static_policy = "security policy rule audit verification token " * 260

            # Turn 1: OpenAI JSON request with dynamic timestamp in system prompt (triggers bust later)
            r1 = client.openai_chat(
                model="gpt-4o-mini",
                messages=[
                    {
                        "role": "system",
                        "content": f"Security agent. Current timestamp: 2026-12-08T01:00:01Z. {static_policy}",
                    },
                    {"role": "user", "content": "Inspect auth/jwt.go clock skew."},
                ],
            )
            reply_1 = r1["choices"][0]["message"]["content"]
            assert "mock-turn-1" in reply_1

            # Mutate workspace file between turns so Merkle CoW records a real file diff
            patch_msg = apply_patch(30)
            assert "ClockSkewSec=30" in patch_msg

            # Turn 2: OpenAI JSON request with mutated timestamp in system prompt -> real KV bust
            r2 = client.openai_chat(
                model="gpt-4o-mini",
                messages=[
                    {
                        "role": "system",
                        "content": f"Security agent. Current timestamp: 2026-12-08T01:00:45Z. {static_policy}",
                    },
                    {"role": "user", "content": "Inspect auth/jwt.go clock skew."},
                    {"role": "assistant", "content": reply_1},
                    {"role": "user", "content": "Verify patched ClockSkewSec=30."},
                ],
            )
            reply_2 = r2["choices"][0]["message"]["content"]
            assert "mock-turn-2" in reply_2

            # Turn 3: Streaming SSE request through transparent proxy
            sse_frames = list(
                client.stream_sse(
                    "/v1/chat/completions",
                    {
                        "model": "gpt-4o-mini",
                        "messages": [
                            {
                                "role": "system",
                                "content": f"Security agent. Current timestamp: 2026-12-08T01:01:12Z. {static_policy}",
                            },
                            {"role": "user", "content": "Summarize final security check."},
                        ],
                    },
                )
            )
            reply_3 = "".join(
                f["choices"][0].get("delta", {}).get("content", "")
                for f in sse_frames
                if f.get("choices")
            )
            assert "mock-turn-3" in reply_3

            assert mock_llm.hit_count == 3
            assert len(rec_sess.events) == 1
            assert rec_sess.events[0].name == "apply_jwt_patch"

    # MockLLMServer is now completely SHUT DOWN!
    # ------------------------------------------------------------------
    # Phase 2: Verify exported .atrace binary wire compatibility & integrity
    # ------------------------------------------------------------------
    assert capsule_path.is_file()
    raw_bytes = capsule_path.read_bytes()
    assert raw_bytes[:5] == MAGIC_V1

    capsule, blobs = load_atrace(capsule_path)
    assert "main" in capsule.branches
    assert len(capsule.nodes) >= 3
    assert len(blobs) > 0  # Merkle workspace blobs captured automatically!

    ordered_nodes = sorted(capsule.nodes.values(), key=lambda n: n.step)
    first_node = ordered_nodes[0]
    last_node = ordered_nodes[-1]
    assert first_node.fs_tree_hash != ""
    assert last_node.fs_tree_hash != ""
    assert first_node.fs_tree_hash != last_node.fs_tree_hash

    # ------------------------------------------------------------------
    # Phase 3: ZERO-TOKEN Deterministic Replay (completely air-gapped!)
    # ------------------------------------------------------------------
    with ChronoSession(
        capsule_path,
        mode="replay",
        branch="main",
        binary_path=chronodag_bin,
    ) as replay_sess:
        r_client = replay_sess.client()
        rep_1 = r_client.openai_chat(
            model="gpt-4o-mini",
            messages=[
                {
                    "role": "system",
                    "content": f"Security agent. Current timestamp: 2026-12-08T01:00:01Z. {static_policy}",
                },
                {"role": "user", "content": "Inspect auth/jwt.go clock skew."},
            ],
        )
        rep_2 = r_client.openai_chat(
            model="gpt-4o-mini",
            messages=[
                {
                    "role": "system",
                    "content": f"Security agent. Current timestamp: 2026-12-08T01:00:45Z. {static_policy}",
                },
                {"role": "user", "content": "Inspect auth/jwt.go clock skew."},
                {"role": "assistant", "content": reply_1},
                {"role": "user", "content": "Verify patched ClockSkewSec=30."},
            ],
        )
        assert rep_1["choices"][0]["message"]["content"] == reply_1
        assert rep_2["choices"][0]["message"]["content"] == reply_2

    # ------------------------------------------------------------------
    # Phase 4: Counterfactual Fork + Merkle Diff
    # ------------------------------------------------------------------
    cli = ChronoCLI(chronodag_bin)
    forked_path = tmp_path / "e2e_forked.atrace"
    fork_res = cli.fork(
        capsule_path,
        from_node=first_node.id,
        new_branch="fix/strict-jwt-skew",
        mutation=MutationSpec(
            kind=MUTATION_PROMPT_EDIT,
            target="systemPrompt",
            before="2026-12-08T01:00:01Z",
            after="<STATIC_TIMESTAMP>",
            note="Freeze system prompt timestamp to eliminate KV bust",
        ),
        out_path=forked_path,
        as_json=True,
    )
    assert fork_res["branch"]["name"] == "fix/strict-jwt-skew"
    assert fork_res["derivedNodes"] >= 1
    assert forked_path.is_file()

    forked_cap, _ = load_atrace(forked_path)
    assert "fix/strict-jwt-skew" in forked_cap.branches

    # Verify Merkle line-level Unified Diff between step 1 and step 3 captures ClockSkewSec change
    fs_diff = cli.diff(capsule_path, node_a=first_node.id, node_b=last_node.id, as_json=True)
    assert isinstance(fs_diff, list)
    assert any(entry["path"] == "auth/jwt.go" and "ClockSkewSec = 30" in entry["unifiedDiff"] for entry in fs_diff)

    # ------------------------------------------------------------------
    # Phase 5: KV-Cache X-Ray & ContextCC -O1/-O2 Compile Report
    # ------------------------------------------------------------------
    xray = cli.xray(capsule_path, branch="main", backend="anthropic", as_json=True)
    assert xray["totalSteps"] == 3
    assert xray["totalInputTokens"] > 0
    assert len(xray["bustEvents"]) >= 1
    assert any(ev["rootCause"] == "DYNAMIC_TIMESTAMP" for ev in xray["bustEvents"])

    compiled_o1 = cli.compile(capsule_path, opt_level="O1", backend="anthropic", as_json=True)
    assert compiled_o1["optLevel"] == "O1"
    assert "CanonicalPrefixHoist" in compiled_o1["passesApplied"]
    assert compiled_o1["afterCacheHitRate"] > compiled_o1["beforeCacheHitRate"]
    assert compiled_o1["afterCostUSD"] < compiled_o1["beforeCostUSD"]


def test_e2e_official_capsules_cli_and_python_decoder_interop(chronodag_bin: Path) -> None:
    """Verify all 3 official Go-generated .atrace capsules decode in Python and pass CLI diagnostics."""
    cli = ChronoCLI(chronodag_bin)
    expected = {
        "auth-jwt-regression.atrace": {"min_steps": 30, "culprit_step": 19},
        "kv-cache-avalanche.atrace": {"min_steps": 25, "min_busts": 5},
        "infinite-test-loop.atrace": {"min_steps": 20, "min_o2_reduction": 30.0},
    }

    for filename, checks in expected.items():
        cap_file = FIXTURES_DIR / filename
        assert cap_file.is_file(), f"Missing official fixture: {cap_file}"

        # 1. Pure-Python binary decoder must cryptographically verify Go-encoded .atrace
        cap, blobs = load_atrace(cap_file)
        assert len(cap.nodes) >= checks["min_steps"]
        assert len(cap.branches) >= 1
        assert len(blobs) >= 1

        # 2. X-Ray via CLI
        xray = cli.xray(cap_file, backend="anthropic", as_json=True)
        assert xray["totalSteps"] > 0
        if "min_busts" in checks:
            assert len(xray["bustEvents"]) >= checks["min_busts"]

        # 3. ContextCC -O2 via CLI
        comp = cli.compile(cap_file, opt_level="O2", backend="anthropic", as_json=True)
        assert comp["optLevel"] == "O2"
        if "min_o2_reduction" in checks:
            assert comp["reductionPct"] >= checks["min_o2_reduction"]

        # 4. Causal Bisect via CLI
        bis = cli.bisect(cap_file, as_json=True)
        assert len(bis["searchSteps"]) >= 4
        assert len(bis["minimalPoisonBlocks"]) >= 1
        if "culprit_step" in checks:
            assert bis["culpritStep"] == checks["culprit_step"]
