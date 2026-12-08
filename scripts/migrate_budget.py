#!/usr/bin/env python3
"""Move SQL and Redis budget adapters out of core; preserve ledger semantics."""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
CORE = "src/budget/"
PLUGIN = "plugins/budget/"

def read(path):
    return (ROOT / path).read_text(encoding="utf-8")

def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)

def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()

def require(condition, message):
    if not condition:
        raise RuntimeError(message)

def main():
    require(sys.version_info >= (3, 10), "Use Python 3.11")
    require(MODULE in read("go.mod"), "Not StepHarbor")
    require(output("git", "branch", "--show-current") not in ("", "main", "master"), "Use feature branch")
    require(not (ROOT / PLUGIN).exists(), "Budget plugin already exists")
    paths = output("git", "ls-files").splitlines()
    edits = {}
    removed = [CORE + name for name in ("sql.go", "redis.go", "budget.lua", "budget_test.go")]
    for p in removed:
        require((ROOT / p).is_file(), "Missing source: " + p)
    # Keep one backend-neutral reference state machine. Export only helpers
    # needed by an independent adapter; no driver imports in core.
    core = read(CORE + "budget.go")
    core = core.replace("// mutate is the SQL reference state machine. The Redis script implements",
                        "// Mutate is the reference ledger state machine. The Redis script implements")
    core = core.replace("var prefixPattern = regexp.MustCompile(\"^[a-zA-Z_][a-zA-Z0-9_]{0,39}$\")\n", "")
    core = re.sub(r"\b(vector|valid|fits|add|sub|units|check|mutate|operation|opReserve|opSettle|opRelease)\b",
                  lambda m: {"vector":"Vector","valid":"Valid","fits":"Fits","add":"Add","sub":"Sub",
                             "units":"UnitsFromVector","check":"ValidateRequest","mutate":"Mutate",
                             "operation":"Operation","opReserve":"OpReserve","opSettle":"OpSettle","opRelease":"OpRelease"}[m.group()], core)
    # The original transition function used an implicit release fallback.
    # Reject unsupported operations at the newly public boundary.
    signature = "func Mutate(s Snapshot, prior *Reservation, op Operation, amount Units) (Snapshot, Reservation, error) {"
    require(signature in core, "Reference state machine changed")
    core = core.replace(signature, signature + """
    if !amount.Valid() || (op != OpReserve && op != OpSettle && op != OpRelease) {
        return s, Reservation{}, ErrInvalid
    }
""", 1)
    # Avoid exposing mutable regex objects. Keep identity validation shared.
    core += """
// ValidIdentity reports whether id meets the ledger identity contract.
func ValidIdentity(id string) bool { return identity.MatchString(id) }
"""
    edits[CORE + "budget.go"] = core
    # Explicit imports: no dot imports, type aliases or legacy constructors.
    symbols = ("Units", "Snapshot", "Reservation", "State", "Store",
               "ErrInvalid", "ErrMissing", "ErrConflict", "ErrExhausted", "ErrOverrun", "ErrClosed",
               "Reserved", "Settled", "Released", "MaxUnits", "Operation",
               "OpReserve", "OpSettle", "OpRelease", "ValidateRequest", "Mutate", "UnitsFromVector", "ValidIdentity")
    # Token-aware replacement avoids touching SQL strings, struct fields,
    # selector names and method names. Use Go scanner in a temporary helper
    # for lexical edits, and explicitly anchor the method declarations.
    import tempfile
    helper = r'''
package main
import ("fmt"; "go/scanner"; "go/token"; "os"; "strings")
func main() {
    raw, err := os.ReadFile(os.Args[1]); if err != nil { panic(err) }
    f := token.NewFileSet().AddFile(os.Args[1], -1, len(raw))
    var s scanner.Scanner
    s.Init(f, raw, nil, scanner.ScanComments)
    names := map[string]bool{}
    for _, n := range strings.Split(os.Args[2], ",") { names[n] = true }
    type edit struct { start, end int; text string }
    var edits []edit
    prev := token.ILLEGAL
    for {
        pos, tok, lit := s.Scan()
        if tok == token.EOF { break }
        if tok == token.COMMENT { continue }
        if tok == token.IDENT && names[lit] && prev != token.PERIOD {
            // Snapshot is both a type and a receiver method; only declarations
            // named Snapshot are protected by the explicit placeholder below.
            off := f.Offset(pos)
            edits = append(edits, edit{off, off+len(lit), "budget."+lit})
        }
        prev = tok
    }
    result := string(raw)
    for i := len(edits)-1; i >= 0; i-- {
        e := edits[i]; result = result[:e.start]+e.text+result[e.end:]
    }
    fmt.Print(result)
}
'''
    with tempfile.TemporaryDirectory() as d:
        source = Path(d) / "main.go"
        source.write_text(helper, encoding="utf-8")
        binary = Path(d) / "qualify"
        run("go", "build", "-o", str(binary), str(source))
        def qualify(s):
            p = Path(d) / "input.go"
            p.write_text(s, encoding="utf-8")
            return subprocess.check_output([str(binary), str(p), ",".join(symbols)], text=True)
        for name, package in (("sql.go", "sql"), ("redis.go", "redis")):
            s = read(CORE + name)
            # Use distinct package names so existing redis driver import is
            # unambiguous. Constructors retain familiar names in new package.
            s = s.replace("package budget\n", "package " + ("sqlbudget" if package == "sql" else "redisbudget") + "\n", 1)
            s = s.replace('import (\n', 'import (\n\t"regexp"\n\t"' + MODULE + '/src/budget"\n', 1)
            s = s.replace("prefixPattern.MatchString", "prefixPattern.MatchString")
            s = s.replace("identity.MatchString", "ValidIdentity").replace(".valid()", ".Valid()").replace(".vector()", ".Vector()")
            for old, new in (("check", "ValidateRequest"), ("mutate", "Mutate"), ("operation", "Operation"), ("opReserve", "OpReserve"), ("opSettle", "OpSettle"), ("opRelease", "OpRelease"), ("units", "UnitsFromVector")):
                s = re.sub(r"\b" + old + r"\b", new, s)
            # Protect receiver method names and struct fields from qualification.
            s = re.sub(r"(func \(s \*\w+\) )Snapshot\(", r"\1snapshotMETHOD(", s)
            s = re.sub(r"\bState(?=\s+(?:State)\b)", "stateFIELD", s)
            s = qualify(s).replace("snapshotMETHOD(", "Snapshot(").replace("stateFIELD", "State")
            # Composite literal field keys are not types.
            s = re.sub(r"\bbudget\.(State|Held|Actual|Limit|Spent)(?=\s*:)", r"\1", s)
            s += '\nvar prefixPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")\n'
            # Avoid unkeyed literals of imported structs (go vet).
            s = s.replace("budget.Snapshot{budget.UnitsFromVector(r.Limit), budget.UnitsFromVector(r.Held), budget.UnitsFromVector(r.Spent)}",
                          "budget.Snapshot{Limit: budget.UnitsFromVector(r.Limit), Held: budget.UnitsFromVector(r.Held), Spent: budget.UnitsFromVector(r.Spent)}")
            s = s.replace("budget.Reservation{r.State, budget.UnitsFromVector(r.Held), budget.UnitsFromVector(r.Actual)}",
                          "budget.Reservation{State: r.State, Held: budget.UnitsFromVector(r.Held), Actual: budget.UnitsFromVector(r.Actual)}")
            edits[PLUGIN + package + "/store.go"] = s
        # Shared backend tests belong to adapters, not core.
        s = read(CORE + "budget_test.go").replace("package budget\n", "package contract_test\n", 1)
        s = s.replace('import (\n', 'import (\n\t"' + MODULE + '/src/budget"\n\tsqlbudget "' + MODULE + '/plugins/budget/sql"\n\tredisbudget "' + MODULE + '/plugins/budget/redis"\n', 1)
        s = s.replace("NewSQL(", "sqlbudget.NewSQL(").replace("NewRedis(", "redisbudget.NewRedis(")
        s = s.replace("limit.sub(actual)", "limit.Sub(actual)")
        # Protect field keys and method names; qualify references to core types.
        s = qualify(s)
        s = re.sub(r"\bbudget\.(State|Held|Actual|Limit|Spent)(?=\s*:)", r"\1", s)
        edits[PLUGIN + "contract/budget_test.go"] = s
    edits[PLUGIN + "redis/budget.lua"] = read(CORE + "budget.lua")
    for p in paths:
        if p.startswith(CORE) or not p.endswith(".go"):
            continue
        s = read(p)
        if MODULE + "/src/budget" not in s:
            continue
        aliases = re.findall(r'(?m)^\s*(?:(\w+)\s+)?"' + re.escape(MODULE + "/src/budget") + r'"', s)
        require(len(aliases) == 1, "Review unusual budget import: " + p)
        alias = aliases[0] or "budget"
        changed = s
        for ctor, package, type_name in (("NewSQL", "sql", "SQL"), ("NewRedis", "redis", "Redis")):
            if re.search(r"\b" + alias + r"\.(?:" + ctor + "|" + type_name + r")\b", changed):
                require(not p.startswith(("src/", "internal/")) or p.endswith("_test.go"),
                        "Explicit adapter injection required in core: " + p)
                name = package + "budget"
                changed = re.sub(r"\b" + alias + r"\.(" + ctor + "|" + type_name + r")\b", name + r".\1", changed)
                changed = re.sub(r'(?m)^(\s*(?:\w+\s+)?"' + re.escape(MODULE + "/src/budget") + r'")',
                                 lambda m: m.group(1) + '\n\t' + name + ' "' + MODULE + '/plugins/budget/' + package + '"', changed, count=1)
        if changed != s:
            # If only concrete constructor references existed, remove unused core import.
            if not re.search(r"\b" + alias + r"\.", changed):
                changed = re.sub(r'(?m)^[ \t]*(?:\w+\s+)?"' + re.escape(MODULE + "/src/budget") + r'"\n', "", changed)
            edits[p] = changed
    for p in paths:
        if p.startswith(".github/workflows/") and p.endswith((".yml", ".yaml")):
            s = read(p)
            changed = re.sub(r"(?<![\w/])\./src/budget(?=[\s'\"]|$)", "./plugins/budget/contract", s)
            if changed != s:
                edits[p] = changed
    data = json.loads(read("src/capabilities.json"))
    entry = next(e for e in data["core"] if e["package"] == "src/budget")
    entry["sources"] = ["src/budget/budget.go"]
    entry["description"] = "Backend-neutral budget ledger contract and reference state machine"
    edits["src/capabilities.json"] = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
    edits[PLUGIN + "capability.json"] = json.dumps({
        "description": "Transactional SQL and atomic Redis durable budget ledger adapters",
        "status": "active", "capabilities": ["budget-ledger", "sql-budget", "redis-budget"],
        "keywords": ["budget", "quota", "reservation", "sql", "redis", "预算"]}, ensure_ascii=False, indent=2) + "\n"
    edits[PLUGIN + "README.md"] = """# Budget adapters

Core src/budget owns the Store contract and reference transition rules.
SQL (SQLite/PostgreSQL/MySQL) and Redis adapters are optional. Import
plugins/budget/sql or plugins/budget/redis and construct the backend explicitly.
Existing database tables, receipt format and Redis keys are unchanged.
The shared contract tests cover atomic reservations, idempotency and races.
"""
    for name in ("README.md", "README.zh-CN.md"):
        p = CORE + name
        edits[p] = read(p) + "\nAdapters: " + MODULE + "/plugins/budget/sql and " + MODULE + "/plugins/budget/redis.\n"
    print("Changes:\n" + "\n".join(sorted(edits)))
    print("Remove:\n" + "\n".join(removed))
    if "--inspect" in sys.argv:
        return
    require(not output("git", "status", "--porcelain"), "Use clean worktree")
    for p, s in edits.items():
        dest = ROOT / p
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(s, encoding="utf-8")
    for p in removed:
        (ROOT / p).unlink()
    run("gofmt", "-w", *[p for p in edits if p.endswith(".go")])
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-count=1", "./src/budget/...", "./plugins/budget/...")
    run("go", "test", "-run", "^$", "./...")
    run("go", "vet", "./src/budget/...", "./plugins/budget/...")
    run("git", "diff", "--check")
    run("git", "status", "--short")

if __name__ == "__main__":
    main()
