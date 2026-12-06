"""Independent mathematics report checks shared by both example implementations."""
import hashlib
import re

def require(condition, message):
    if not condition:
        raise ValueError(message)


def polynomial(values):
    require(isinstance(values, list) and 1 <= len(values) <= 9,
            "invalid coefficient array")
    require(all(type(v) is int and abs(v) <= 1000 for v in values),
            "invalid coefficient")
    values = list(values)
    while len(values) > 1 and values[-1] == 0:
        values.pop()
    return values


def check_formalization(report):
    require(report["ProofStatus"] == "unverified", "draft cannot certify a theorem")
    require(report["Status"] in ("needs-review", "unsupported"), "invalid draft status")
    require(isinstance(report["Topic"], str) and 1 <= len(report["Topic"]) <= 1000, "invalid question")
    draft = report["Draft"]
    require(isinstance(draft["Explanation"], str) and 1 <= len(draft["Explanation"]) <= 1500, "invalid explanation")
    for field in ("Assumptions", "Limitations"):
        values = draft.get(field) or []
        require(isinstance(values, list) and len(values) <= 8 and all(isinstance(v, str) and 1 <= len(v) <= 300 for v in values), "invalid draft metadata")
    statement = draft["Statement"]
    if report["Status"] == "needs-review":
        require(isinstance(statement, str) and 1 <= len(statement.encode()) <= 4096 and "\n" not in statement and "\r" not in statement, "invalid candidate")
        require(hashlib.sha256(statement.encode()).hexdigest() == report["StatementSHA256"], "candidate hash mismatch")
    else:
        require(statement == "" and report["StatementSHA256"] == "", "unsupported draft contains candidate")
    return {"kind": report["Kind"], "status": report["Status"], "proof_status": report["ProofStatus"]}


def check_arithmetic_counterexample(proposal, witness):
    # Independent exact evaluator for the bounded expression grammar.
    import ast
    require(proposal["Domain"] in ("Int", "Nat"), "invalid domain")
    x, y = witness["X"], witness["Y"]
    require(type(x) is int and type(y) is int and abs(x) <= 5 and abs(y) <= 5, "invalid witness")
    nat = proposal["Domain"] == "Nat"
    require(not nat or min(x, y) >= 0, "negative Nat witness")
    def evaluate(node):
        if isinstance(node, ast.Name) and node.id in ("x", "y"):
            return x if node.id == "x" else y
        if isinstance(node, ast.Constant) and type(node.value) is int and 0 <= node.value <= 1000:
            return node.value
        if isinstance(node, ast.BinOp) and isinstance(node.op, (ast.Add, ast.Sub, ast.Mult)):
            a, b = evaluate(node.left), evaluate(node.right)
            result = a + b if isinstance(node.op, ast.Add) else a * b if isinstance(node.op, ast.Mult) else max(0, a-b) if nat else a-b
        elif isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id == "pow" and len(node.args) == 2 and not node.keywords:
            require(isinstance(node.args[1], ast.Constant) and type(node.args[1].value) is int and 0 <= node.args[1].value <= 8, "invalid power")
            base, exponent = evaluate(node.args[0]), node.args[1].value
            require(base.bit_length() * exponent <= 4096, "oversized witness")
            result = base ** exponent
        else:
            raise ValueError("unsupported arithmetic witness")
        require(result.bit_length() <= 4096, "oversized witness")
        return result
    # Go accepts decimal literals with leading zeros which it renders
    # using decimal values. Normalize them for Python's AST parser.
    def expression(text):
        require(isinstance(text, str) and len(text) <= 200, "invalid expression")
        normalized = re.sub(r"\b0+(\d+)\b", lambda m: str(int(m.group(0))), text)
        return evaluate(ast.parse(normalized.strip(), mode="eval").body)
    a, b = expression(proposal["Left"]), expression(proposal["Right"])
    require(a != b and str(a) == witness["Left"] and str(b) == witness["Right"], "incorrect counterexample")


