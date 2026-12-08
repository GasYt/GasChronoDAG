"""Cross-host plugin installer, MCP stdio client, and host environment bridge for ChronoDAG."""

from __future__ import annotations

import json
import subprocess
from pathlib import Path
from typing import Any, Dict, List, Mapping, Optional, Union

from .cli import ChronoCLI, find_chronodag_binary
from .env import build_proxy_env


HOST_DEFAULT_UPSTREAMS: Dict[str, str] = {
    "openai": "https://api.openai.com",
    "codex": "https://api.openai.com",
    "anthropic": "https://api.anthropic.com",
    "claude": "https://api.anthropic.com",
    "claude-code": "https://api.anthropic.com",
    "claude-desktop": "https://api.anthropic.com",
    "deepseek": "https://api.deepseek.com",
    "gemini": "https://generativelanguage.googleapis.com",
    "antigravity": "https://generativelanguage.googleapis.com",
    "hermes": "https://api.openai.com",
    "generic": "https://api.openai.com",
}


class ChronoDAGPlugin:
    """High-level plugin controller for installing ChronoDAG across agent hosts & calling MCP tools."""

    def __init__(self, binary_path: Optional[Union[str, Path]] = None) -> None:
        self._explicit_binary = binary_path
        self._cli: Optional[ChronoCLI] = None

    @property
    def cli(self) -> ChronoCLI:
        if self._cli is None:
            self._cli = ChronoCLI(self._explicit_binary)
        return self._cli

    def resolve_binary(self, binary_path: Optional[Union[str, Path]] = None) -> str:
        if binary_path:
            return str(Path(binary_path).resolve())
        try:
            return str(find_chronodag_binary(self._explicit_binary))
        except FileNotFoundError:
            return "chronodag"

    def install(
        self,
        host: str = "all",
        *,
        dry_run: bool = False,
        print_only: bool = False,
        config_dir: str = "",
        binary_path: str = "",
    ) -> subprocess.CompletedProcess[str]:
        """Run `chronodag install <host>` with optional dry-run / print / config-dir overrides."""
        args: List[str] = ["install"]
        if dry_run:
            args.append("--dry-run")
        if print_only:
            args.append("--print")
        if binary_path:
            args.extend(["--binary", binary_path])
        if config_dir:
            args.extend(["--config-dir", config_dir])
        args.append(host)
        return self.cli.run(args)

    def uninstall(
        self,
        host: str,
        *,
        dry_run: bool = False,
        config_dir: str = "",
    ) -> subprocess.CompletedProcess[str]:
        """Run `chronodag uninstall <host>` cleanly rolling back installed configs."""
        args: List[str] = ["uninstall"]
        if dry_run:
            args.append("--dry-run")
        if config_dir:
            args.extend(["--config-dir", config_dir])
        args.append(host)
        return self.cli.run(args)

    def mcp_config(
        self,
        host: str = "generic",
        *,
        binary_path: Optional[Union[str, Path]] = None,
    ) -> Dict[str, Any]:
        """Return the canonical MCP configuration payload for the requested host."""
        cmd = self.resolve_binary(binary_path)
        norm = host.strip().lower()

        if norm == "antigravity":
            return {
                "mcpServers": {
                    "chronodag_mcp": {
                        "command": cmd,
                        "args": ["mcp-serve"],
                    }
                }
            }

        if norm == "codex":
            escaped_cmd = cmd.replace("\\", "\\\\")
            toml_block = (
                "[mcp_servers.chronodag]\n"
                f'command = "{escaped_cmd}"\n'
                'args = ["mcp-serve"]\n'
                "startup_timeout_sec = 15\n"
                "tool_timeout_sec = 60\n"
            )
            return {
                "format": "toml",
                "section": "mcp_servers.chronodag",
                "command": cmd,
                "args": ["mcp-serve"],
                "toml": toml_block,
            }

        return {
            "mcpServers": {
                "chronodag": {
                    "command": cmd,
                    "args": ["mcp-serve"],
                }
            }
        }

    def env_for(
        self,
        host: str,
        *,
        proxy_url: str = "http://127.0.0.1:8787",
        mode: str = "record",
        branch: str = "main",
        capsule_path: str = "",
    ) -> Dict[str, str]:
        """Return host-tailored transparent proxy environment variables."""
        norm = host.strip().lower()
        base = proxy_url.rstrip("/")
        env = build_proxy_env(base, mode=mode, branch=branch, capsule_path=capsule_path)

        if norm == "deepseek":
            env["DEEPSEEK_BASE_URL"] = f"{base}/v1"
            env["OPENAI_BASE_URL"] = f"{base}/v1"
            env["CHRONODAG_PROVIDER"] = "deepseek"
        elif norm in ("claude", "claude-code", "claude-desktop", "anthropic"):
            env["ANTHROPIC_BASE_URL"] = base
            env["CHRONODAG_PROVIDER"] = "anthropic"
        elif norm in ("codex", "openai"):
            env["OPENAI_BASE_URL"] = f"{base}/v1"
            env["CHRONODAG_PROVIDER"] = "openai"
        elif norm in ("gemini", "antigravity"):
            env["GOOGLE_GEMINI_BASE_URL"] = base
            env["GEMINI_API_BASE"] = base
            env["CHRONODAG_PROVIDER"] = "gemini"
        else:
            env["CHRONODAG_PROVIDER"] = "openai"

        if norm in HOST_DEFAULT_UPSTREAMS:
            env["CHRONODAG_DEFAULT_UPSTREAM"] = HOST_DEFAULT_UPSTREAMS[norm]
        return env

    def _run_mcp_exchange(
        self,
        requests: List[Dict[str, Any]],
        *,
        timeout: float = 30.0,
    ) -> List[Dict[str, Any]]:
        """Execute a deterministic stdio JSON-RPC 2.0 session against `chronodag mcp-serve`."""
        binary = str(self.cli.binary_path)
        wire_lines = [
            json.dumps(
                {
                    "jsonrpc": "2.0",
                    "id": 1,
                    "method": "initialize",
                    "params": {
                        "protocolVersion": "2024-11-05",
                        "capabilities": {},
                        "clientInfo": {"name": "chronodag-python-sdk", "version": "0.2.0"},
                    },
                }
            ),
            json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized", "params": {}}),
        ]
        for req in requests:
            wire_lines.append(json.dumps(req, ensure_ascii=False))

        stdin_payload = "\n".join(wire_lines) + "\n"
        proc = subprocess.run(
            [binary, "mcp-serve"],
            input=stdin_payload,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
            check=False,
        )
        if proc.returncode != 0:
            raise RuntimeError(
                f"chronodag mcp-serve exited with {proc.returncode}: {proc.stderr.strip()}"
            )

        responses: List[Dict[str, Any]] = []
        for raw_line in proc.stdout.splitlines():
            line = raw_line.strip()
            if not line:
                continue
            responses.append(json.loads(line))
        return responses

    def mcp_list_tools(self, *, timeout: float = 30.0) -> List[Dict[str, Any]]:
        """List all tools registered by `chronodag mcp-serve` over stdio JSON-RPC 2.0."""
        responses = self._run_mcp_exchange(
            [{"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}}],
            timeout=timeout,
        )
        by_id = {r.get("id"): r for r in responses}
        resp = by_id.get(2)
        if not resp:
            raise RuntimeError("No response received for MCP tools/list")
        if "error" in resp and resp["error"]:
            raise RuntimeError(f"MCP tools/list failed: {resp['error']}")
        return list((resp.get("result") or {}).get("tools") or [])

    def mcp_call(
        self,
        tool: str,
        args: Optional[Mapping[str, Any]] = None,
        *,
        timeout: float = 60.0,
    ) -> Any:
        """Invoke a ChronoDAG native MCP tool over stdio JSON-RPC 2.0 and return parsed data."""
        responses = self._run_mcp_exchange(
            [
                {
                    "jsonrpc": "2.0",
                    "id": 2,
                    "method": "tools/call",
                    "params": {"name": tool, "arguments": dict(args or {})},
                }
            ],
            timeout=timeout,
        )
        by_id = {r.get("id"): r for r in responses}
        resp = by_id.get(2)
        if not resp:
            raise RuntimeError(f"No response received for MCP tool '{tool}'")
        if "error" in resp and resp["error"]:
            raise RuntimeError(f"MCP tool '{tool}' JSON-RPC error: {resp['error']}")

        result = resp.get("result") or {}
        if result.get("isError"):
            text = "\n".join(c.get("text", "") for c in (result.get("content") or []))
            raise RuntimeError(f"MCP tool '{tool}' returned error: {text}")

        if "structuredContent" in result and result["structuredContent"] is not None:
            return result["structuredContent"]

        for item in result.get("content") or []:
            if item.get("type") == "text" and isinstance(item.get("text"), str):
                try:
                    return json.loads(item["text"])
                except json.JSONDecodeError:
                    return item["text"]
        return result
