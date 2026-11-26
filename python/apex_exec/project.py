"""Run a project's build/test command inside the sandbox on a temporary COPY of the workspace.

The original workspace is never written by the command (caches, build outputs and test artefacts land in the copy).
Only whitelisted programs may be run.
"""
from __future__ import annotations

import os
import shutil
import subprocess
import tempfile
import time

from .sandbox import run_isolated, which

ALLOWED = {"go", "python3", "python", "node", "npm", "dart", "make", "cargo", "gcc", "clang", "g++", "clang++", "bash", "sh"}
SKIP = {".git", "node_modules", "__pycache__", ".venv", "venv", "dist", "build", ".dart_tool", "target", ".pytest_cache"}
MAX_BYTES = 60 * 1024 * 1024


def _size(path: str) -> int:
    total = 0
    for root, dirs, files in os.walk(path):
        dirs[:] = [d for d in dirs if d not in SKIP]
        for f in files:
            try:
                total += os.path.getsize(os.path.join(root, f))
            except OSError:
                pass
    return total


def run_project(path: str, argv: list[str], timeout_s: float = 120, memory_mb: int = 2048) -> dict:
    if not argv or os.path.basename(argv[0]) not in ALLOWED:
        return {"ok": False, "error": f"command not allowed: {argv[:1]}"}
    path = os.path.realpath(path)
    if not os.path.isdir(path):
        return {"ok": False, "error": "workspace path is not a directory"}
    if _size(path) > MAX_BYTES:
        return {"ok": False, "error": "workspace too large to copy into the sandbox"}
    start = time.monotonic()
    with tempfile.TemporaryDirectory(prefix="apex-proj-") as tmp:
        tmp = os.path.realpath(tmp)
        work = os.path.join(tmp, "w")
        shutil.copytree(path, work, ignore=shutil.ignore_patterns(*SKIP), symlinks=True)
        nm = os.path.join(path, "node_modules")
        if os.path.isdir(nm):
            os.symlink(nm, os.path.join(work, "node_modules"))  # read-only use; writes are denied by the sandbox profile
        tmpdir = os.path.join(tmp, "tmp")
        os.makedirs(tmpdir)
        extra_writable, env = [], {"GOTOOLCHAIN": "local", "GOFLAGS": "-mod=mod", "GOPATH": os.path.join(tmp, "gopath"), "CI": "1",
                                   "TMPDIR": tmpdir, "HOME": tmp}
        if which("go"):
            try:
                cache = subprocess.run(["go", "env", "GOCACHE"], capture_output=True, text=True, timeout=10).stdout.strip()
                modcache = subprocess.run(["go", "env", "GOMODCACHE"], capture_output=True, text=True, timeout=10).stdout.strip()
                if cache:
                    extra_writable.append(cache)
                    env["GOCACHE"] = cache
                if modcache:
                    env["GOMODCACHE"] = modcache  # read-only: modules must already be downloaded (no network in the sandbox)
                    env["GOFLAGS"] = "-mod=mod"
            except Exception:
                pass
        r = run_isolated(argv, tmp, cwd=work, timeout_s=timeout_s, memory_mb=memory_mb, output_cap=128 * 1024, extra_writable=extra_writable, env_extra=env)
    return {"ok": r.exit_code == 0 and not r.timed_out, "exit_code": r.exit_code, "stdout": r.stdout, "stderr": r.stderr, "timed_out": r.timed_out,
            "memory_exceeded": r.memory_exceeded, "duration_ms": round((time.monotonic() - start) * 1000, 1), "sandbox": r.sandbox, "argv": argv}
