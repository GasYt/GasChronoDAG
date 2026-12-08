"""Typed Python wrapper around the native `chronodag` Go CLI binary."""

from __future__ import annotations

import json
import os
import shutil
import signal
import socket
import subprocess
import sys
import time
from pathlib import Path
from typing import Any, Dict, List, Optional, Sequence, Union

from .models import MutationSpec


class ChronoCLIError(RuntimeError):
    """Raised when a `chronodag` CLI invocation exits with a non-zero status."""

    def __init__(self, args: Sequence[str], returncode: int, stdout: str, stderr: str) -> None:
        self.args_list = list(args)
        self.returncode = returncode
        self.stdout = stdout
        self.stderr = stderr
        msg = (
            f"chronodag command failed (exit={returncode}): {' '.join(args)}\n"
            f"stderr: {stderr.strip()}\nstdout: {stdout.strip()}"
        )
        super().__init__(msg)


def find_free_port(host: str = "127.0.0.1") -> int:
    """Allocate an ephemeral localhost TCP port."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind((host, 0))
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        return int(sock.getsockname()[1])


def wait_for_tcp_port(host: str, port: int, timeout: float = 10.0) -> None:
    """Block until `(host, port)` accepts a TCP connection or raise `TimeoutError`."""
    deadline = time.perf_counter() + timeout
    last_err: Optional[Exception] = None
    while time.perf_counter() < deadline:
        try:
            with socket.create_connection((host, port), timeout=0.25):
                return
        except OSError as exc:
            last_err = exc
            time.sleep(0.04)
    raise TimeoutError(f"Timed out waiting for ChronoDAG proxy on {host}:{port} ({last_err})")


def find_chronodag_binary(explicit_path: Optional[Union[str, Path]] = None) -> Path:
    """Locate the compiled `chronodag` / `chronodag.exe` executable."""
    candidates: List[Path] = []
    if explicit_path:
        candidates.append(Path(explicit_path))

    env_bin = os.environ.get("CHRONODAG_BIN")
    if env_bin:
        candidates.append(Path(env_bin))

    exe_names = ["chronodag.exe", "chronodag"] if os.name == "nt" else ["chronodag", "chronodag.exe"]

    # Check relative to repository root (sdk/python/chronodag/cli.py -> ../../../bin/)
    repo_root = Path(__file__).resolve().parents[3]
    cwd = Path.cwd()
    for root in (repo_root, cwd):
        for name in exe_names:
            candidates.append(root / "bin" / name)

    for candidate in candidates:
        if candidate.is_file():
            return candidate.resolve()

    which_hit = shutil.which("chronodag")
    if which_hit:
        return Path(which_hit).resolve()

    raise FileNotFoundError(
        "Could not locate `chronodag` binary. Build it via `scripts/build.ps1` or "
        "`cd core && go build -o ../bin/chronodag ./cmd/chronodag`, or set CHRONODAG_BIN."
    )


def _extract_json_payload(text: str) -> Any:
    """Parse JSON output from CLI stdout, tolerating leading banner/log lines if present."""
    stripped = text.strip()
    if not stripped:
        return {}
    try:
        return json.loads(stripped)
    except json.JSONDecodeError:
        for idx, ch in enumerate(stripped):
            if ch in ("{", "["):
                try:
                    return json.loads(stripped[idx:])
                except json.JSONDecodeError:
                    continue
        raise


class ChronoCLI:
    """High-level programmatic interface to `chronodag` CLI subcommands."""

    def __init__(self, binary_path: Optional[Union[str, Path]] = None) -> None:
        self.binary_path = find_chronodag_binary(binary_path)

    def run(
        self,
        subcommand_args: Sequence[str],
        *,
        cwd: Optional[Union[str, Path]] = None,
        timeout: float = 60.0,
        check: bool = True,
        parse_json: bool = False,
        env: Optional[Dict[str, str]] = None,
    ) -> Any:
        cmd = [str(self.binary_path), *[str(a) for a in subcommand_args]]
        merged_env = os.environ.copy()
        if env:
            merged_env.update(env)

        proc = subprocess.run(
            cmd,
            cwd=str(cwd) if cwd else None,
            env=merged_env,
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=timeout,
        )
        if check and proc.returncode != 0:
            raise ChronoCLIError(cmd, proc.returncode, proc.stdout, proc.stderr)
        if parse_json:
            return _extract_json_payload(proc.stdout)
        return proc

    def demo(self, *, extra_args: Optional[Sequence[str]] = None) -> subprocess.CompletedProcess[str]:
        args = ["demo"]
        if extra_args:
            args.extend(extra_args)
        return self.run(args)

    def xray(
        self,
        capsule_path: Union[str, Path],
        *,
        branch: str = "main",
        backend: str = "anthropic",
        as_json: bool = True,
        extra_args: Optional[Sequence[str]] = None,
    ) -> Any:
        args: List[str] = ["xray", "-branch", branch, "-backend", backend]
        if as_json:
            args.append("-json")
        if extra_args:
            args.extend(extra_args)
        args.append(str(capsule_path))
        return self.run(args, parse_json=as_json)

    def compile(
        self,
        capsule_path: Union[str, Path],
        *,
        opt_level: str = "O2",
        branch: str = "main",
        backend: str = "anthropic",
        as_json: bool = True,
        extra_args: Optional[Sequence[str]] = None,
    ) -> Any:
        norm_level = opt_level.upper().lstrip("-")
        if not norm_level.startswith("O"):
            norm_level = f"O{norm_level}"
        args: List[str] = ["compile", f"-{norm_level}", "-branch", branch, "-backend", backend]
        if as_json:
            args.append("-json")
        if extra_args:
            args.extend(extra_args)
        args.append(str(capsule_path))
        return self.run(args, parse_json=as_json)

    def bisect(
        self,
        capsule_path: Union[str, Path],
        *,
        branch: str = "",
        command: str = "",
        as_json: bool = True,
        extra_args: Optional[Sequence[str]] = None,
    ) -> Any:
        args: List[str] = ["bisect"]
        if branch:
            args.extend(["-branch", branch])
        if command:
            args.extend(["-cmd", command])
        if as_json:
            args.append("-json")
        if extra_args:
            args.extend(extra_args)
        args.append(str(capsule_path))
        return self.run(args, parse_json=as_json)

    def diff(
        self,
        capsule_path: Union[str, Path],
        *,
        node_a: str = "",
        node_b: str = "",
        as_json: bool = True,
        extra_args: Optional[Sequence[str]] = None,
    ) -> Any:
        args: List[str] = ["diff"]
        if node_a:
            args.extend(["-from", node_a])
        if node_b:
            args.extend(["-to", node_b])
        if as_json:
            args.append("-json")
        if extra_args:
            args.extend(extra_args)
        args.append(str(capsule_path))
        return self.run(args, parse_json=as_json)

    def fork(
        self,
        capsule_path: Union[str, Path],
        *,
        from_node: str,
        new_branch: str,
        mutation: Optional[Union[MutationSpec, Dict[str, Any]]] = None,
        out_path: Optional[Union[str, Path]] = None,
        as_json: bool = False,
        extra_args: Optional[Sequence[str]] = None,
    ) -> Any:
        args: List[str] = [
            "fork",
            "-from",
            from_node,
            "-branch",
            new_branch,
        ]
        if mutation is not None:
            mut_dict = mutation.to_dict() if isinstance(mutation, MutationSpec) else dict(mutation)
            args.extend(["-mutation", json.dumps(mut_dict, ensure_ascii=False)])
        if out_path is not None:
            args.extend(["-out", str(out_path)])
        if as_json:
            args.append("-json")
        if extra_args:
            args.extend(extra_args)
        args.append(str(capsule_path))
        return self.run(args, parse_json=as_json)

    def spawn_proxy_process(
        self,
        subcommand_args: Sequence[str],
        *,
        host: str = "127.0.0.1",
        port: int,
        cwd: Optional[Union[str, Path]] = None,
        startup_timeout: float = 10.0,
    ) -> subprocess.Popen[str]:
        """Spawn a background `chronodag` proxy daemon and wait until TCP `host:port` is live."""
        cmd = [str(self.binary_path), *[str(a) for a in subcommand_args]]
        creationflags = 0
        if sys.platform == "win32":
            creationflags = getattr(subprocess, "CREATE_NEW_PROCESS_GROUP", 0)

        proc = subprocess.Popen(
            cmd,
            cwd=str(cwd) if cwd else None,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            encoding="utf-8",
            errors="replace",
            creationflags=creationflags,
        )
        try:
            wait_for_tcp_port(host, port, timeout=startup_timeout)
        except Exception:
            if proc.poll() is None:
                proc.kill()
            out, err = proc.communicate(timeout=3)
            raise RuntimeError(
                f"Failed to start ChronoDAG proxy ({' '.join(cmd)}):\nstdout={out}\nstderr={err}"
            )
        return proc

    @staticmethod
    def stop_proxy_process(
        proc: subprocess.Popen[str],
        *,
        shutdown_timeout: float = 8.0,
    ) -> tuple[str, str]:
        """Gracefully signal a `chronodag` proxy process so it flushes `.atrace` to disk."""
        if proc.poll() is None:
            try:
                if sys.platform == "win32":
                    ctrl_break = getattr(signal, "CTRL_BREAK_EVENT", None)
                    if ctrl_break is not None:
                        proc.send_signal(ctrl_break)
                    else:
                        proc.terminate()
                else:
                    proc.send_signal(signal.SIGINT)
            except OSError:
                proc.terminate()

            try:
                out, err = proc.communicate(timeout=shutdown_timeout)
                return out, err
            except subprocess.TimeoutExpired:
                proc.terminate()
                try:
                    out, err = proc.communicate(timeout=2.0)
                    return out, err
                except subprocess.TimeoutExpired:
                    proc.kill()
                    return proc.communicate()
        return proc.communicate()
