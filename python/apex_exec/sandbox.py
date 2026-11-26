"""Process isolation helpers for running untrusted code.

Isolation layers (macOS):
  1. A separate process group (never inside the agent process).
  2. sandbox-exec profile: no network, writes only to the per-run temp dir
     (plus explicitly allowed tool caches), reads of credential stores denied.
  3. rlimits: CPU seconds, file size, open files.
  4. Wall-clock timeout and a polling RSS watchdog (macOS does not enforce RLIMIT_AS).
  5. Output caps with draining reader threads.
"""
from __future__ import annotations

import os
import resource
import shutil
import signal
import subprocess
import threading
import time
from dataclasses import dataclass, field

SANDBOX_EXEC = "/usr/bin/sandbox-exec"
HOME = os.path.expanduser("~")

# Read access to these is denied inside the sandbox (defence in depth).
SENSITIVE_READ_PATHS = [
    f"{HOME}/.ssh",
    f"{HOME}/.aws",
    f"{HOME}/.gnupg",
    f"{HOME}/.config/gh",
    f"{HOME}/.netrc",
    f"{HOME}/Library/Keychains",
    f"{HOME}/Library/Cookies",
    f"{HOME}/Library/Application Support/Google/Chrome",
    f"{HOME}/Library/Application Support/Firefox",
    f"{HOME}/Library/Safari",
]


def _sb_quote(p: str) -> str:
    return '"' + p.replace("\\", "\\\\").replace('"', '\\"') + '"'


def build_profile(workdir: str, extra_writable: list[str], extra_denied_reads: list[str]) -> str:
    writable = [workdir] + [p for p in extra_writable if p]
    denied = SENSITIVE_READ_PATHS + [p for p in extra_denied_reads if p]
    lines = [
        "(version 1)",
        "(allow default)",
        "(deny network*)",
        "(deny file-write*)",
        "(allow file-write* "
        + " ".join(f"(subpath {_sb_quote(os.path.realpath(p))})" for p in writable)
        + ' (literal "/dev/null") (literal "/dev/zero") (subpath "/dev/fd") (literal "/dev/tty") (literal "/dev/dtracehelper"))',
        # Apple toolchain shims (clang/git via xcrun) write a lookup cache in the per-user temp dir.
        '(allow file-write* (regex #"^/private/var/folders/[^/]+/[^/]+/T/xcrun_db"))',
    ]
    for p in denied:
        rp = os.path.realpath(p)
        lines.append(f"(deny file-read* (subpath {_sb_quote(rp)}))")
    return "\n".join(lines)


def sandbox_available() -> bool:
    return os.path.exists(SANDBOX_EXEC) and os.environ.get("APEX_DISABLE_SANDBOX_EXEC") != "1"


@dataclass
class ProcResult:
    exit_code: int | None = None
    stdout: str = ""
    stderr: str = ""
    timed_out: bool = False
    memory_exceeded: bool = False
    output_truncated: bool = False
    duration_ms: float = 0.0
    peak_rss_kb: int = 0
    sandbox: str = "none"
    signal: str | None = None
    extra: dict = field(default_factory=dict)


def _group_rss_kb(pgid: int) -> int:
    try:
        out = subprocess.run(["ps", "-A", "-o", "pgid=,rss="], capture_output=True, text=True, timeout=2).stdout
    except Exception:
        return 0
    total = 0
    for line in out.splitlines():
        parts = line.split()
        if len(parts) == 2 and parts[0] == str(pgid):
            try:
                total += int(parts[1])
            except ValueError:
                pass
    return total


class _Drain(threading.Thread):
    def __init__(self, stream, cap: int, hard_cap: int, on_overflow):
        super().__init__(daemon=True)
        self.stream, self.cap, self.hard_cap, self.on_overflow = stream, cap, hard_cap, on_overflow
        self.buf = bytearray()
        self.total = 0

    def run(self):
        while True:
            chunk = self.stream.read(8192)
            if not chunk:
                break
            self.total += len(chunk)
            if len(self.buf) < self.cap:
                self.buf.extend(chunk[: self.cap - len(self.buf)])
            if self.total > self.hard_cap:
                self.on_overflow()
                break


def run_isolated(
    argv: list[str],
    workdir: str,
    *,
    stdin: str = "",
    timeout_s: float = 10.0,
    memory_mb: int = 512,
    output_cap: int = 64 * 1024,
    extra_writable: list[str] | None = None,
    extra_denied_reads: list[str] | None = None,
    env_extra: dict | None = None,
    cwd: str | None = None,
) -> ProcResult:
    res = ProcResult()
    env = {
        "PATH": _search_path(),
        "HOME": workdir,
        "TMPDIR": workdir,
        "LANG": "en_US.UTF-8",
        "LC_ALL": "en_US.UTF-8",
        "PYTHONDONTWRITEBYTECODE": "1",
        "PYTHONIOENCODING": "utf-8",
        "NO_COLOR": "1",
    }
    if env_extra:
        env.update(env_extra)
    cmd = list(argv)
    if not os.path.isabs(cmd[0]) and not cmd[0].startswith("./"):
        resolved = which(cmd[0])
        if resolved:
            cmd[0] = resolved
    if sandbox_available():
        profile = build_profile(workdir, extra_writable or [], extra_denied_reads or [])
        cmd = [SANDBOX_EXEC, "-p", profile] + cmd
        res.sandbox = "sandbox-exec"
    else:
        res.sandbox = "rlimits-only"

    cpu = max(1, int(timeout_s) + 1)

    def preexec():
        resource.setrlimit(resource.RLIMIT_CPU, (cpu, cpu + 1))
        resource.setrlimit(resource.RLIMIT_FSIZE, (20 * 1024 * 1024, 20 * 1024 * 1024))
        try:
            resource.setrlimit(resource.RLIMIT_NOFILE, (256, 256))
        except (ValueError, OSError):
            pass
        try:  # enforced on Linux; macOS usually rejects it, hence the watchdog below
            resource.setrlimit(resource.RLIMIT_AS, (memory_mb * 1024 * 1024, memory_mb * 1024 * 1024))
        except (ValueError, OSError):
            pass

    start = time.monotonic()
    try:
        proc = subprocess.Popen(
            cmd, cwd=cwd or workdir, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
            preexec_fn=preexec, start_new_session=True,
        )
    except FileNotFoundError as e:
        res.exit_code = 127
        res.stderr = f"runtime not found: {e.filename}"
        return res

    killed = threading.Event()

    def kill_group():
        if killed.is_set():
            return
        killed.set()
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except (ProcessLookupError, PermissionError):
            pass

    overflow = {"hit": False}

    def on_overflow():
        overflow["hit"] = True
        kill_group()

    hard = output_cap * 64
    out_t = _Drain(proc.stdout, output_cap, hard, on_overflow)
    err_t = _Drain(proc.stderr, output_cap, hard, on_overflow)
    out_t.start()
    err_t.start()
    try:
        if stdin:
            proc.stdin.write(stdin.encode())
        proc.stdin.close()
    except (BrokenPipeError, OSError):
        pass

    deadline = start + timeout_s
    limit_kb = memory_mb * 1024
    while True:
        try:
            proc.wait(timeout=0.05)
            break
        except subprocess.TimeoutExpired:
            pass
        rss = _group_rss_kb(proc.pid)
        res.peak_rss_kb = max(res.peak_rss_kb, rss)
        if rss > limit_kb:
            res.memory_exceeded = True
            kill_group()
        if time.monotonic() > deadline:
            res.timed_out = True
            kill_group()
    out_t.join(2)
    err_t.join(2)
    for stream in (proc.stdout, proc.stderr):
        try:
            stream.close()
        except OSError:
            pass
    res.duration_ms = round((time.monotonic() - start) * 1000, 2)
    res.exit_code = proc.returncode
    if proc.returncode is not None and proc.returncode < 0:
        try:
            res.signal = signal.Signals(-proc.returncode).name
        except ValueError:
            res.signal = str(-proc.returncode)
        if res.signal == "SIGXCPU":
            res.timed_out = True
    res.stdout = out_t.buf.decode("utf-8", "replace")
    res.stderr = err_t.buf.decode("utf-8", "replace")
    res.output_truncated = overflow["hit"] or out_t.total > output_cap or err_t.total > output_cap
    return res


def _search_path() -> str:
    # The caller's PATH first (so the same runtimes the user selected are used), then common locations.
    parts = [p for p in os.environ.get("PATH", "").split(":") if p]
    for extra in ("/usr/bin", "/bin", "/usr/sbin", "/sbin", "/opt/homebrew/bin", "/usr/local/bin"):
        if extra not in parts:
            parts.append(extra)
    return ":".join(parts)


def which(name: str) -> str | None:
    found = shutil.which(name, path=_search_path())
    if found and name == "dart":
        # Flutter's `dart` is a wrapper script that self-updates (writes outside the sandbox).
        # Use the bundled SDK binary directly when present.
        sdk = os.path.join(os.path.dirname(os.path.realpath(found)), "cache", "dart-sdk", "bin", "dart")
        if os.path.exists(sdk):
            return sdk
    return found
