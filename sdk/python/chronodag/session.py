"""`ChronoSession` context manager orchestrating transparent proxy lifecycle & trace spans."""

from __future__ import annotations

import subprocess
import threading
import urllib.error
import urllib.request
import uuid
from pathlib import Path
from typing import Any, Dict, List, Mapping, Optional, Sequence, Union

from .adapters import StdlibLLMClient
from .cli import ChronoCLI, find_free_port
from .decorators import TraceEvent, _reset_active_session, _set_active_session
from .env import inject_proxy_env
from .models import MCPPayload, MutationSpec


class ChronoSession:
    """Manage a ChronoDAG recording, zero-token replay, or counterfactual fork session.

    Usage:
        with ChronoSession("trace.atrace", mode="record", upstream_url="http://127.0.0.1:9000") as sess:
            resp = sess.client().openai_chat(
                model="gpt-4o",
                messages=[{"role": "user", "content": "Diagnose JWT clock skew"}],
            )
    """

    def __init__(
        self,
        capsule_path: Optional[Union[str, Path]] = None,
        *,
        mode: str = "record",
        branch: str = "main",
        upstream_url: str = "",
        proxy_url: str = "",
        host: str = "127.0.0.1",
        port: int = 0,
        workspace: Optional[Union[str, Path]] = None,
        from_node: str = "",
        mutation: Optional[Union[MutationSpec, Dict[str, Any]]] = None,
        binary_path: Optional[Union[str, Path]] = None,
        start_proxy: Optional[bool] = None,
        inject_env: bool = True,
        proxy_extra_args: Optional[Sequence[str]] = None,
    ) -> None:
        if mode not in ("record", "replay", "fork"):
            raise ValueError(f"Unsupported ChronoSession mode '{mode}'; expected record|replay|fork")

        self.capsule_path: Optional[Path] = Path(capsule_path).resolve() if capsule_path else None
        self.mode = mode
        self.branch = branch
        self.upstream_url = upstream_url.rstrip("/") if upstream_url else ""
        self.host = host
        self.port = port
        self.workspace: Optional[Path] = Path(workspace).resolve() if workspace else None
        self.from_node = from_node
        self.mutation = mutation
        self.binary_path = binary_path
        self.inject_env = inject_env
        self.proxy_extra_args = list(proxy_extra_args or [])

        # Auto-determine whether to spawn native proxy daemon:
        # If explicit proxy_url is given, connect to it without spawning a subprocess.
        # Otherwise, if start_proxy is None, spawn proxy when capsule_path is provided and
        # either upstream_url is configured (record/fork) or mode == "replay".
        self._external_proxy_url = proxy_url.rstrip("/") if proxy_url else ""
        if start_proxy is None:
            self._should_spawn_proxy = bool(
                not self._external_proxy_url
                and self.capsule_path is not None
                and (bool(self.upstream_url) or self.mode == "replay")
            )
        else:
            self._should_spawn_proxy = bool(start_proxy)

        self.session_id = f"cdag-{uuid.uuid4().hex[:12]}"
        self.events: List[TraceEvent] = []
        self.mcp_calls: List[MCPPayload] = []

        self._lock = threading.Lock()
        self._step_counter = 0
        self._ctx_token: Optional[Any] = None
        self._env_cm: Optional[Any] = None
        self._cli: Optional[ChronoCLI] = None
        self._proxy_proc: Optional[subprocess.Popen[str]] = None
        self._active_proxy_url: str = self._external_proxy_url
        self.proxy_stdout: str = ""
        self.proxy_stderr: str = ""

    @property
    def proxy_url(self) -> str:
        return self._active_proxy_url

    @property
    def cli(self) -> ChronoCLI:
        if self._cli is None:
            self._cli = ChronoCLI(self.binary_path)
        return self._cli

    def client(self, *, api_key: str = "cdag-local-key", timeout: float = 30.0) -> StdlibLLMClient:
        """Return a zero-dependency HTTP/SSE LLM client pre-configured for this session."""
        return StdlibLLMClient(self, api_key=api_key, timeout=timeout)

    def _allocate_span_id(self) -> tuple[int, str]:
        with self._lock:
            self._step_counter += 1
            step = self._step_counter
            return step, f"span-{step:04d}"

    def _record_trace_event(self, event: TraceEvent) -> None:
        with self._lock:
            self.events.append(event)

    def _record_mcp_payload(self, payload: MCPPayload) -> None:
        with self._lock:
            self.mcp_calls.append(payload)

    def _build_proxy_cli_args(self, listen_addr: str) -> List[str]:
        """Build CLI arguments to start `chronodag` proxy daemon in record/replay/fork mode."""
        if self.capsule_path is None:
            raise ValueError("capsule_path is required when spawning ChronoDAG proxy daemon")

        if self.mode == "replay":
            args = [
                "replay",
                "-listen",
                listen_addr,
                "-branch",
                self.branch,
            ]
            if self.proxy_extra_args:
                args.extend(self.proxy_extra_args)
            args.append(str(self.capsule_path))
            return args

        # Record or live-fork proxy server via `serve`
        args = [
            "serve",
            "-mode",
            self.mode,
            "-listen",
            listen_addr,
            "-out",
            str(self.capsule_path),
            "-branch",
            self.branch,
        ]
        if self.upstream_url:
            args.extend(["-upstream", self.upstream_url])
        if self.workspace is not None:
            args.extend(["-workspace", str(self.workspace)])
        if self.from_node:
            args.extend(["-from", self.from_node])
        if self.mutation is not None:
            import json

            mut_dict = (
                self.mutation.to_dict()
                if isinstance(self.mutation, MutationSpec)
                else dict(self.mutation)
            )
            args.extend(["-mutation", json.dumps(mut_dict, ensure_ascii=False)])
        if self.proxy_extra_args:
            args.extend(self.proxy_extra_args)
        return args

    def _request_graceful_http_flush(self) -> None:
        """Attempt clean HTTP control shutdown/flush endpoint if exposed by proxy before signaling."""
        if not self._active_proxy_url:
            return
        for endpoint in ("/__chronodag/shutdown", "/__chronodag/flush"):
            try:
                req = urllib.request.Request(
                    f"{self._active_proxy_url}{endpoint}",
                    data=b"{}",
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                with urllib.request.urlopen(req, timeout=1.5):
                    return
            except Exception:
                continue

    def __enter__(self) -> "ChronoSession":
        if self._should_spawn_proxy:
            if self.port <= 0:
                self.port = find_free_port(self.host)
            listen_addr = f"{self.host}:{self.port}"
            if self.capsule_path is not None:
                self.capsule_path.parent.mkdir(parents=True, exist_ok=True)
            proxy_args = self._build_proxy_cli_args(listen_addr)
            self._proxy_proc = self.cli.spawn_proxy_process(
                proxy_args,
                host=self.host,
                port=self.port,
                cwd=self.workspace,
            )
            self._active_proxy_url = f"http://{listen_addr}"

        if self.inject_env and self._active_proxy_url:
            self._env_cm = inject_proxy_env(
                self._active_proxy_url,
                mode=self.mode,
                branch=self.branch,
                capsule_path=str(self.capsule_path) if self.capsule_path else "",
            )
            self._env_cm.__enter__()

        self._ctx_token = _set_active_session(self)
        return self

    def __exit__(self, exc_type: Any, exc_val: Any, exc_tb: Any) -> None:
        if self._ctx_token is not None:
            _reset_active_session(self._ctx_token)
            self._ctx_token = None

        if self._env_cm is not None:
            self._env_cm.__exit__(exc_type, exc_val, exc_tb)
            self._env_cm = None

        if self._proxy_proc is not None:
            self._request_graceful_http_flush()
            out, err = self.cli.stop_proxy_process(self._proxy_proc)
            self.proxy_stdout = out
            self.proxy_stderr = err
            self._proxy_proc = None

    def xray(self, *, backend: str = "anthropic", branch: Optional[str] = None) -> Any:
        if self.capsule_path is None:
            raise ValueError("Cannot run xray without a capsule_path")
        return self.cli.xray(
            self.capsule_path,
            branch=branch or self.branch,
            backend=backend,
            as_json=True,
        )

    def compile(
        self,
        *,
        opt_level: str = "O2",
        backend: str = "anthropic",
        branch: Optional[str] = None,
    ) -> Any:
        if self.capsule_path is None:
            raise ValueError("Cannot run compile without a capsule_path")
        return self.cli.compile(
            self.capsule_path,
            opt_level=opt_level,
            branch=branch or self.branch,
            backend=backend,
            as_json=True,
        )

    def bisect(self, *, branch: Optional[str] = None, command: str = "") -> Any:
        if self.capsule_path is None:
            raise ValueError("Cannot run bisect without a capsule_path")
        return self.cli.bisect(
            self.capsule_path,
            branch=branch or self.branch,
            command=command,
            as_json=True,
        )

    def fork(
        self,
        *,
        from_node: str,
        new_branch: str,
        mutation: Optional[Union[MutationSpec, Mapping[str, Any]]] = None,
        out_path: Optional[Union[str, Path]] = None,
    ) -> Any:
        if self.capsule_path is None:
            raise ValueError("Cannot fork without a capsule_path")
        return self.cli.fork(
            self.capsule_path,
            from_node=from_node,
            new_branch=new_branch,
            mutation=dict(mutation) if isinstance(mutation, Mapping) else mutation,
            out_path=out_path,
        )
