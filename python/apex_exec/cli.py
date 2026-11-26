"""JSON stdin/stdout entry point used by the Go core.

Run with:  python3 -I python/apex_exec/cli.py  < request.json
Request: {"op": "validate"|"run"|"runtimes", "language": "...", "code": "...", "stdin": "", "timeout_s": 10, "memory_mb": 512}
"""
import json
import os
import sys

# -I (isolated mode) drops the script directory from sys.path; add the package root explicitly.
sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from apex_exec import project, runner, validate  # noqa: E402
from apex_exec.sandbox import sandbox_available, which  # noqa: E402

MAX_CODE = 200_000


def main() -> int:
    try:
        req = json.loads(sys.stdin.read() or "{}")
    except json.JSONDecodeError as e:
        print(json.dumps({"ok": False, "error": f"invalid request JSON: {e}"}))
        return 2
    op = req.get("op")
    code = req.get("code", "")
    if not isinstance(code, str) or len(code) > MAX_CODE:
        print(json.dumps({"ok": False, "error": "code must be a string under 200k characters"}))
        return 2
    if op == "validate":
        out = validate.validate(req.get("language", "python"), code)
    elif op == "run":
        timeout = float(min(max(req.get("timeout_s", 10), 0.5), 120))
        mem = int(min(max(req.get("memory_mb", 512), 32), 4096))
        out = runner.run(req.get("language", "python"), code, stdin=req.get("stdin", "") or "", timeout_s=timeout, memory_mb=mem,
                         validate_first=req.get("validate_first", True))
    elif op == "project_run":
        argv = req.get("argv") or []
        if not isinstance(argv, list) or not all(isinstance(a, str) for a in argv):
            out = {"ok": False, "error": "argv must be a list of strings"}
        else:
            out = project.run_project(req.get("path", ""), argv, timeout_s=float(min(max(req.get("timeout_s", 120), 1), 900)))
    elif op == "runtimes":
        out = {"ok": True, "sandbox": "sandbox-exec" if sandbox_available() else "rlimits-only",
               "runtimes": {n: bool(which(b)) for n, b in [("python", "python3"), ("javascript", "node"), ("typescript", "node"), ("bash", "bash"),
                                                           ("c", "clang"), ("cpp", "clang++"), ("go", "go"), ("dart", "dart"), ("sql", "python3")]}}
    else:
        out = {"ok": False, "error": f"unknown op {op!r}"}
    sys.stdout.write(json.dumps(out, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main())
