"""Sandboxed multi-language code execution."""
from __future__ import annotations

import os
import subprocess
import sys
import tempfile
import time
from dataclasses import asdict

from .sandbox import run_isolated, which
from .validate import normalize_language, validate

SQL_RUNNER = r'''
import sqlite3, sys
con = sqlite3.connect(":memory:")
src = open("main.sql", encoding="utf-8").read()
buf = ""
for piece in src.split(";"):
    buf += piece + ";"
    if sqlite3.complete_statement(buf):
        if not buf.strip().rstrip(";").strip():
            buf = ""
            continue
        cur = con.execute(buf.strip()) if buf.strip().upper().startswith(("SELECT", "WITH", "PRAGMA", "VALUES")) else None
        if cur is None:
            con.executescript(buf)
        else:
            cols = [d[0] for d in cur.description or []]
            if cols:
                print(" | ".join(cols))
            for row in cur.fetchall():
                print(" | ".join("NULL" if v is None else str(v) for v in row))
        buf = ""
'''

_go_cache: str | None = None


def _go_cache_dir() -> str | None:
    global _go_cache
    if _go_cache is None and which("go"):
        try:
            _go_cache = subprocess.run(["go", "env", "GOCACHE"], capture_output=True, text=True, timeout=10).stdout.strip()
        except Exception:
            _go_cache = ""
    return _go_cache or None


def _runtime_versions(language: str) -> dict:
    cmds = {"python": [sys.executable, "--version"], "javascript": ["node", "--version"], "typescript": ["node", "--version"],
            "bash": ["bash", "--version"], "c": ["clang", "--version"], "cpp": ["clang++", "--version"], "go": ["go", "version"],
            "dart": ["dart", "--version"], "sql": [sys.executable, "-c", "import sqlite3;print('sqlite', sqlite3.sqlite_version)"]}
    argv = cmds.get(language)
    if not argv:
        return {}
    try:
        p = subprocess.run(argv, capture_output=True, text=True, timeout=10)
        return {"runtime": (p.stdout or p.stderr).strip().splitlines()[0][:120]}
    except Exception:
        return {}


def run(language: str, code: str, stdin: str = "", timeout_s: float = 10.0, memory_mb: int = 512, validate_first: bool = True) -> dict:
    language = normalize_language(language)
    started = time.monotonic()
    result: dict = {"language": language}
    if validate_first and language in {"python", "javascript", "typescript", "bash", "go", "sql"}:
        v = validate(language, code)
        result["validation"] = v
        if v.get("ok") is False:
            result.update({"ok": False, "stage": "validation", "exit_code": None, "stdout": "", "stderr": "",
                           "timed_out": False, "duration_ms": round((time.monotonic() - started) * 1000, 2)})
            return result
    with tempfile.TemporaryDirectory(prefix="apex-run-") as d:
        d = os.path.realpath(d)
        extra_writable: list[str] = []
        env_extra: dict = {}
        if language == "python":
            # Assertion introspection: failing `assert a == b` reports the actual operand values.
            import shutil as _sh
            _sh.copy(os.path.join(os.path.dirname(os.path.abspath(__file__)), "assert_bootstrap.py"), os.path.join(d, "_apex_bootstrap.py"))
            src, argv = "main.py", [sys.executable, "-I", "_apex_bootstrap.py", "main.py"]
        elif language == "javascript":
            src, argv = "main.js", ["node", "main.js"]
        elif language == "typescript":
            src, argv = "main.ts", ["node", "--experimental-strip-types", "--no-warnings", "main.ts"]
        elif language == "bash":
            src, argv = "main.sh", ["bash", "main.sh"]
        elif language in ("c", "cpp"):
            src = "main.c" if language == "c" else "main.cpp"
            cc = ["clang", "-O1", "-o", "main", src, "-lm"] if language == "c" else ["clang++", "-std=c++17", "-O1", "-o", "main", src]
            with open(os.path.join(d, src), "w", encoding="utf-8") as f:
                f.write(code)
            comp = run_isolated(cc, d, timeout_s=60, memory_mb=2048)
            result["compile"] = {"exit_code": comp.exit_code, "stderr": comp.stderr[:4000], "duration_ms": comp.duration_ms}
            if comp.exit_code != 0:
                result.update({"ok": False, "stage": "compile", "exit_code": comp.exit_code, "stdout": "", "stderr": comp.stderr,
                               "timed_out": comp.timed_out, "sandbox": comp.sandbox,
                               "duration_ms": round((time.monotonic() - started) * 1000, 2)})
                return result
            argv = ["./main"]
            src = None
        elif language == "go":
            src, argv = "main.go", ["go", "run", "main.go"]
            cache = _go_cache_dir()
            if cache:
                extra_writable.append(cache)
                env_extra["GOCACHE"] = cache
            env_extra.update({"GOTOOLCHAIN": "local", "GOFLAGS": "-mod=mod", "GOPATH": os.path.join(d, "gopath"), "GO111MODULE": "off"})
        elif language == "dart":
            src, argv = "main.dart", ["dart", "run", "main.dart"]
        elif language == "sql":
            with open(os.path.join(d, "runner.py"), "w") as f:
                f.write(SQL_RUNNER)
            src, argv = "main.sql", [sys.executable, "-I", "runner.py"]
        else:
            return {"ok": False, "language": language, "stage": "unsupported", "error": f"execution not supported for '{language}'"}
        if src:
            with open(os.path.join(d, src), "w", encoding="utf-8") as f:
                f.write(code)
        if argv[0] not in ("./main",) and not os.path.isabs(argv[0]) and not which(argv[0]):
            return {"ok": False, "language": language, "stage": "runtime", "error": f"{argv[0]} is not installed"}
        r = run_isolated(argv, d, stdin=stdin, timeout_s=timeout_s if language != "go" else max(timeout_s, 30),
                         memory_mb=memory_mb, extra_writable=extra_writable, env_extra=env_extra)
    out = asdict(r)
    out.pop("extra", None)
    result.update(out)
    result["stage"] = "run"
    result["ok"] = r.exit_code == 0 and not r.timed_out and not r.memory_exceeded
    result["context"] = _runtime_versions(language)
    result["total_ms"] = round((time.monotonic() - started) * 1000, 2)
    return result
