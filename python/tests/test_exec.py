"""Tests for AST validation and sandboxed execution (real processes, no mocks).

Run: python3 -m unittest discover -s python/tests -v   (from the repo root)
"""
import json
import os
import subprocess
import sys
import unittest

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
sys.path.insert(0, ROOT)

from apex_exec import runner, validate  # noqa: E402
from apex_exec.sandbox import sandbox_available, which  # noqa: E402

CLI = os.path.join(ROOT, "apex_exec", "cli.py")


def cli(req: dict) -> dict:
    p = subprocess.run([sys.executable, "-I", CLI], input=json.dumps(req), capture_output=True, text=True, timeout=120)
    return json.loads(p.stdout)


class TestPythonValidation(unittest.TestCase):
    def test_valid(self):
        r = validate.validate_python("import os\ndef f(x):\n    return x * 2\n")
        self.assertTrue(r["ok"])
        self.assertIn("f", r["functions"])
        self.assertIn("os", r["imports"])

    def test_syntax_error_location(self):
        r = validate.validate_python("def f(:\n    pass\n")
        self.assertFalse(r["ok"])
        self.assertEqual(r["errors"][0]["line"], 1)

    def test_compile_stage_error(self):
        r = validate.validate_python("return 5\n")
        self.assertFalse(r["ok"])
        self.assertEqual(r["method"], "compile")

    def test_risky_calls_flagged(self):
        r = validate.validate_python("import subprocess\nsubprocess.run(['ls'])\neval('1')\n")
        self.assertTrue(r["ok"])
        self.assertIn("subprocess.run", r["risky_calls"])
        self.assertIn("eval", r["risky_calls"])
        self.assertIn("subprocess", r["risky_modules"])

    def test_parsing_never_executes(self):
        marker = os.path.join(ROOT, "should_not_exist.txt")
        validate.validate_python(f"open({marker!r}, 'w').write('x')\n")
        self.assertFalse(os.path.exists(marker))

    def test_arabic_identifiers_and_strings(self):
        r = validate.validate_python("رسالة = 'مرحبا'\nprint(رسالة)\n")
        self.assertTrue(r["ok"])


class TestOtherValidators(unittest.TestCase):
    def test_html(self):
        self.assertTrue(validate.validate_html("<div><p>hi</p><br></div>")["ok"])
        self.assertFalse(validate.validate_html("<div><span>x</div>")["ok"])

    def test_css(self):
        self.assertTrue(validate.validate_css("a { color: red; }")["ok"])
        self.assertFalse(validate.validate_css("a { color red; ")["ok"])

    def test_sql(self):
        self.assertTrue(validate.validate_sql("create table t(a int); select * from t;")["ok"])
        self.assertFalse(validate.validate_sql("selec * frm t;")["ok"])

    @unittest.skipUnless(which("node"), "node not installed")
    def test_javascript(self):
        self.assertTrue(validate.validate("js", "const a = [1,2].map(x => x+1);")["ok"])
        self.assertFalse(validate.validate("js", "function( {")["ok"])

    @unittest.skipUnless(which("bash"), "bash missing")
    def test_bash(self):
        self.assertFalse(validate.validate("bash", "if then fi")["ok"])


@unittest.skipUnless(sandbox_available(), "sandbox-exec not available")
class TestSandboxedExecution(unittest.TestCase):
    def test_stdout_and_exit_code(self):
        r = runner.run("python", "import sys\nprint('hello')\nsys.exit(3)")
        self.assertEqual(r["stdout"], "hello\n")
        self.assertEqual(r["exit_code"], 3)
        self.assertFalse(r["ok"])
        self.assertEqual(r["sandbox"], "sandbox-exec")

    def test_stderr_captured(self):
        r = runner.run("python", "raise ValueError('boom')")
        self.assertIn("ValueError: boom", r["stderr"])

    def test_stdin(self):
        r = runner.run("python", "print(input()[::-1])", stdin="abc\n")
        self.assertEqual(r["stdout"].strip(), "cba")

    def test_timeout(self):
        r = runner.run("python", "while True:\n    pass", timeout_s=1)
        self.assertTrue(r["timed_out"])
        self.assertFalse(r["ok"])
        self.assertLess(r["duration_ms"], 5000)

    def test_memory_limit(self):
        code = "x = bytearray(600*1024*1024)\nx[::4096] = b'a' * len(x[::4096])\nimport time\ntime.sleep(5)"
        r = runner.run("python", code, memory_mb=128, timeout_s=8)
        self.assertTrue(r["memory_exceeded"] or r["exit_code"] != 0)
        self.assertFalse(r["ok"])

    def test_network_blocked(self):
        r = runner.run("python", "import socket\nsocket.create_connection(('1.1.1.1', 80), 2)\nprint('connected')")
        self.assertNotIn("connected", r["stdout"])
        self.assertFalse(r["ok"])

    def test_write_outside_workdir_blocked(self):
        target = os.path.expanduser("~/apex_sandbox_probe.txt")
        r = runner.run("python", f"open({target!r}, 'w').write('x')")
        self.assertFalse(os.path.exists(target))
        self.assertFalse(r["ok"])

    def test_write_inside_workdir_allowed(self):
        r = runner.run("python", "open('out.txt','w').write('ok')\nprint(open('out.txt').read())")
        self.assertEqual(r["stdout"].strip(), "ok")

    def test_ssh_dir_unreadable(self):
        r = runner.run("python", "import os\nprint(os.listdir(os.path.expanduser('/Users/' + os.environ.get('USER','x') + '/.ssh')))")
        self.assertFalse(r["ok"])

    def test_output_cap(self):
        r = runner.run("python", "import sys\nfor i in range(10**7): sys.stdout.write('x'*100)", timeout_s=5)
        self.assertTrue(r["output_truncated"])
        self.assertLessEqual(len(r["stdout"]), 64 * 1024)

    def test_validation_blocks_run(self):
        r = runner.run("python", "def broken(:\n  pass")
        self.assertEqual(r["stage"], "validation")

    @unittest.skipUnless(which("node"), "node missing")
    def test_javascript(self):
        self.assertEqual(runner.run("javascript", "console.log(6*7)")["stdout"].strip(), "42")

    @unittest.skipUnless(which("clang"), "clang missing")
    def test_c(self):
        r = runner.run("c", '#include <stdio.h>\nint main(){printf("%d\\n", 7*6);return 0;}')
        self.assertEqual(r["stdout"].strip(), "42")

    def test_sql(self):
        r = runner.run("sql", "create table t(a int); insert into t values (1),(2),(3); select sum(a) from t;")
        self.assertIn("6", r["stdout"])

    def test_cli_roundtrip(self):
        r = cli({"op": "run", "language": "python", "code": "print('عربي')"})
        self.assertEqual(r["stdout"].strip(), "عربي")
        self.assertTrue(r["ok"])


if __name__ == "__main__":
    unittest.main()
