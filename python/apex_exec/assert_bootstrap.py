"""Run main.py with assertion introspection.

Every `assert <comparison>` is rewritten (via the AST, preserving line numbers) so a failure reports the
evaluated operands, e.g. `AssertionError: assert reverse("abc") == "cbx" failed: left='cba' right='cbx'`.
Semantics are unchanged: operands are evaluated once, in the original order.
"""
import ast
import sys


class _AssertRewriter(ast.NodeTransformer):
    def __init__(self, source: str):
        self.source = source

    def visit_Assert(self, node: ast.Assert):
        test = node.test
        if not (isinstance(test, ast.Compare) and len(test.ops) == 1 and len(test.comparators) == 1):
            return node
        src = ast.get_source_segment(self.source, test) or "assertion"
        op = type(test.ops[0]).__name__
        call = ast.Call(
            func=ast.Name(id="__apex_cmp", ctx=ast.Load()),
            args=[test.left, test.comparators[0], ast.Constant(op), ast.Constant(src), node.msg or ast.Constant(None)],
            keywords=[],
        )
        new = ast.Expr(value=call)
        return ast.copy_location(new, node)


_OPS = {
    "Eq": lambda a, b: a == b, "NotEq": lambda a, b: a != b, "Lt": lambda a, b: a < b, "LtE": lambda a, b: a <= b,
    "Gt": lambda a, b: a > b, "GtE": lambda a, b: a >= b, "Is": lambda a, b: a is b, "IsNot": lambda a, b: a is not b,
    "In": lambda a, b: a in b, "NotIn": lambda a, b: a not in b,
}


def __apex_cmp(left, right, op, src, msg):
    if not _OPS[op](left, right):
        detail = f"assert {src} failed: left={left!r:.300} right={right!r:.300}"
        raise AssertionError(f"{msg} | {detail}" if msg is not None else detail)


def main():
    path = sys.argv[1] if len(sys.argv) > 1 else "main.py"
    with open(path, encoding="utf-8") as f:
        source = f.read()
    tree = ast.parse(source, filename=path)
    if not __debug__:
        tree = tree  # asserts disabled: nothing to rewrite
    tree = _AssertRewriter(source).visit(tree)
    ast.fix_missing_locations(tree)
    code = compile(tree, path, "exec")
    g = {"__name__": "__main__", "__file__": path, "__builtins__": __builtins__, "__apex_cmp": __apex_cmp}
    sys.argv = [path] + sys.argv[2:]
    exec(code, g)


if __name__ == "__main__":
    main()
