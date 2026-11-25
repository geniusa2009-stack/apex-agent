"""Static validation for supported languages.

Python is validated in-process with the AST module (parsing never executes code).
Other languages are checked with their own toolchains in syntax-only mode, inside the sandbox.
"""
from __future__ import annotations

import ast
import os
import re
import sqlite3
import tempfile
from html.parser import HTMLParser

from .sandbox import run_isolated, which

RISKY_CALLS = {
    "eval", "exec", "compile", "__import__", "os.system", "os.popen", "os.remove", "os.unlink", "os.rmdir",
    "shutil.rmtree", "subprocess.run", "subprocess.call", "subprocess.Popen", "subprocess.check_output",
    "socket.socket", "urllib.request.urlopen", "requests.get", "requests.post",
}
RISKY_MODULES = {"subprocess", "socket", "ctypes", "multiprocessing", "requests", "urllib", "http", "ftplib", "smtplib"}


def _dotted(node: ast.AST) -> str:
    if isinstance(node, ast.Name):
        return node.id
    if isinstance(node, ast.Attribute):
        base = _dotted(node.value)
        return f"{base}.{node.attr}" if base else node.attr
    return ""


def validate_python(code: str) -> dict:
    try:
        tree = ast.parse(code, filename="<input>", mode="exec")
    except SyntaxError as e:
        return {
            "ok": False, "language": "python", "method": "ast.parse",
            "errors": [{"line": e.lineno, "col": e.offset, "message": e.msg, "text": (e.text or "").rstrip("\n")}],
        }
    try:
        compile(tree, "<input>", "exec")
    except SyntaxError as e:  # e.g. 'return' outside function, nonlocal misuse
        return {
            "ok": False, "language": "python", "method": "compile",
            "errors": [{"line": e.lineno, "col": e.offset, "message": e.msg, "text": (e.text or "").rstrip("\n")}],
        }
    imports, calls, functions, classes = set(), set(), [], []
    writes_files = False
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            imports.update(a.name.split(".")[0] for a in node.names)
        elif isinstance(node, ast.ImportFrom) and node.module:
            imports.add(node.module.split(".")[0])
        elif isinstance(node, ast.Call):
            name = _dotted(node.func)
            if name in RISKY_CALLS:
                calls.add(name)
            if name == "open" and len(node.args) >= 2 and isinstance(node.args[1], ast.Constant) and any(c in str(node.args[1].value) for c in "wax+"):
                writes_files = True
        elif isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            functions.append(node.name)
        elif isinstance(node, ast.ClassDef):
            classes.append(node.name)
    return {
        "ok": True, "language": "python", "method": "ast.parse+compile", "errors": [],
        "imports": sorted(imports), "risky_calls": sorted(calls),
        "risky_modules": sorted(imports & RISKY_MODULES), "writes_files": writes_files,
        "functions": functions, "classes": classes,
    }


VOID = {"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr", "!doctype"}
OPTIONAL_CLOSE = {"p", "li", "td", "th", "tr", "option", "thead", "tbody", "tfoot", "dt", "dd", "html", "head", "body", "colgroup"}


class _HTMLCheck(HTMLParser):
    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.stack: list[tuple[str, int]] = []
        self.errors: list[dict] = []

    def handle_starttag(self, tag, attrs):
        if tag not in VOID:
            self.stack.append((tag, self.getpos()[0]))

    def handle_startendtag(self, tag, attrs):
        pass

    def handle_endtag(self, tag):
        if tag in VOID:
            return
        for i in range(len(self.stack) - 1, -1, -1):
            if self.stack[i][0] == tag:
                for t, line in self.stack[i + 1:]:
                    if t not in OPTIONAL_CLOSE:
                        self.errors.append({"line": line, "message": f"<{t}> not closed before </{tag}>"})
                del self.stack[i:]
                return
        self.errors.append({"line": self.getpos()[0], "message": f"unexpected closing tag </{tag}>"})


def validate_html(code: str) -> dict:
    p = _HTMLCheck()
    p.feed(code)
    p.close()
    errs = p.errors + [{"line": line, "message": f"<{t}> never closed"} for t, line in p.stack if t not in OPTIONAL_CLOSE]
    return {"ok": not errs, "language": "html", "method": "html.parser tag balance", "errors": errs}


def validate_css(code: str) -> dict:
    stripped = re.sub(r"/\*.*?\*/", "", code, flags=re.S)
    errs, depth = [], 0
    for lineno, line in enumerate(stripped.splitlines(), 1):
        for ch in line:
            if ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth < 0:
                    errs.append({"line": lineno, "message": "unexpected '}'"})
                    depth = 0
    if depth > 0:
        errs.append({"line": None, "message": f"{depth} unclosed '{{' block(s)"})
    for m in re.finditer(r"\{([^{}]*)\}", stripped):
        for decl in m.group(1).split(";"):
            d = decl.strip()
            if d and ":" not in d:
                errs.append({"line": stripped[: m.start()].count("\n") + 1, "message": f"declaration missing ':' → {d[:40]}"})
    return {"ok": not errs, "language": "css", "method": "brace/declaration check", "errors": errs}


def validate_sql(code: str) -> dict:
    con = sqlite3.connect(":memory:")
    errs, stmts, buf = [], 0, ""
    for piece in code.split(";"):
        buf += piece + ";"
        if sqlite3.complete_statement(buf):
            if not buf.strip().rstrip(";").strip():
                buf = ""
                continue
            stmts += 1
            try:
                con.execute("EXPLAIN " + buf.strip().rstrip(";")) if buf.strip().upper().startswith(("SELECT", "WITH")) else con.executescript(buf)
            except sqlite3.Error as e:
                msg = str(e)
                if "syntax error" in msg or "incomplete input" in msg or "unrecognized token" in msg:
                    errs.append({"line": code[: code.find(buf)].count("\n") + 1 if buf in code else None, "message": msg})
            buf = ""
    if buf.strip().rstrip(";").strip():
        errs.append({"line": None, "message": "incomplete statement"})
    return {"ok": not errs, "language": "sql", "method": "sqlite3 (dialect: SQLite)", "statements": stmts, "errors": errs}


TOOLCHAIN = {
    "javascript": ("main.js", lambda f: ["node", "--check", f]),
    "bash": ("main.sh", lambda f: ["bash", "-n", f]),
    "c": ("main.c", lambda f: ["clang", "-fsyntax-only", "-Wall", f]),
    "cpp": ("main.cpp", lambda f: ["clang++", "-std=c++17", "-fsyntax-only", "-Wall", f]),
    "go": ("main.go", lambda f: ["gofmt", "-e", "-l", f]),
    "dart": ("main.dart", lambda f: ["dart", "analyze", "--no-fatal-warnings", f]),
}

TS_STRIP = r"""
const fs = require('node:fs'); const m = require('node:module');
try {
  const out = m.stripTypeScriptTypes(fs.readFileSync('main.ts', 'utf8'), { mode: 'strip' });
  fs.writeFileSync('main.stripped.mjs', out);
} catch (e) { console.error('main.ts:' + (e.line || '') + ': ' + (e.message || String(e)).split('\n')[0]); process.exit(1); }
"""


def validate_typescript(code: str) -> dict:
    if not which("node"):
        return {"ok": None, "language": "typescript", "method": "unavailable", "errors": [], "note": "node not installed"}
    with tempfile.TemporaryDirectory(prefix="apex-val-") as d:
        d = os.path.realpath(d)
        with open(os.path.join(d, "main.ts"), "w", encoding="utf-8") as f:
            f.write(code)
        with open(os.path.join(d, "strip.cjs"), "w", encoding="utf-8") as f:
            f.write(TS_STRIP)
        r = run_isolated(["node", "strip.cjs"], d, timeout_s=20, memory_mb=1024)
        if r.exit_code == 0:
            r = run_isolated(["node", "--check", "main.stripped.mjs"], d, timeout_s=20, memory_mb=1024)
    ok = r.exit_code == 0
    errors = [] if ok else _node_errors(r.stderr)
    return {"ok": ok, "language": "typescript", "method": "node type-stripping + --check (syntax only, no type checking)", "errors": errors, "sandbox": r.sandbox}


def _node_errors(text: str) -> list[dict]:
    line = None
    m = re.search(r"main\.(?:js|ts|stripped\.mjs):(\d+)", text)
    if m:
        line = int(m.group(1))
    msg = next((l.strip() for l in text.splitlines() if "Error" in l), text.strip()[:300])
    return [{"line": line, "message": msg[:300]}]


_LOC = re.compile(r"(?:^|[\s/])main\.\w+:(\d+)(?::(\d+))?:?\s*(?:error:)?\s*(.*)")


def validate_toolchain(language: str, code: str) -> dict:
    fname, argv_fn = TOOLCHAIN[language]
    argv = argv_fn(fname)
    if not which(argv[0]):
        return {"ok": None, "language": language, "method": "unavailable", "errors": [], "note": f"{argv[0]} not installed; syntax not checked"}
    with tempfile.TemporaryDirectory(prefix="apex-val-") as d:
        d = os.path.realpath(d)
        with open(os.path.join(d, fname), "w", encoding="utf-8") as f:
            f.write(code)
        r = run_isolated(argv, d, timeout_s=30, memory_mb=1024)
    text = (r.stderr + "\n" + r.stdout).strip()
    ok = r.exit_code == 0 and not r.timed_out
    if language == "go" and ok and "expected" in text:
        ok = False
    if language == "dart" and ok and " error " in text:
        ok = False
    errors = []
    if not ok and language == "javascript":
        errors = _node_errors(text)
    elif not ok:
        for line in text.splitlines():
            m = _LOC.search(line)
            if m:
                errors.append({"line": int(m.group(1)), "col": int(m.group(2)) if m.group(2) else None, "message": m.group(3).strip()[:300]})
        if not errors:
            errors.append({"line": None, "message": text[:600] or f"exit code {r.exit_code}"})
    return {"ok": ok, "language": language, "method": " ".join(argv[:2]), "errors": errors, "sandbox": r.sandbox}


def validate(language: str, code: str) -> dict:
    language = normalize_language(language)
    if language == "python":
        return validate_python(code)
    if language == "html":
        return validate_html(code)
    if language == "css":
        return validate_css(code)
    if language == "sql":
        return validate_sql(code)
    if language == "typescript":
        return validate_typescript(code)
    if language in TOOLCHAIN:
        return validate_toolchain(language, code)
    return {"ok": None, "language": language, "method": "unsupported", "errors": [], "note": "no validator for this language"}


ALIASES = {"py": "python", "python3": "python", "js": "javascript", "node": "javascript", "ts": "typescript",
           "sh": "bash", "shell": "bash", "zsh": "bash", "c++": "cpp", "cxx": "cpp", "golang": "go", "sqlite": "sql"}


def normalize_language(lang: str) -> str:
    lang = (lang or "").strip().lower()
    return ALIASES.get(lang, lang)
