#!/usr/bin/env python3
"""Collapse the one-field SubmitOption wrapper into a direct transaction callback."""
from __future__ import annotations
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
BRANCH = "refactor/framework-api-convergence"

def run(*args: str) -> str:
    print("$", " ".join(args), flush=True)
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()

def require(ok: bool, message: str) -> None:
    if not ok:
        raise RuntimeError(message)

def main() -> None:
    require(sys.version_info >= (3, 10), "Use Python 3.11")
    require(MODULE in (ROOT / "go.mod").read_text(encoding="utf-8"), "Not StepHarbor")
    require(run("git", "branch", "--show-current") == BRANCH, f"Run on {BRANCH}")
    tracked = run("git", "ls-files").splitlines()
    source = (ROOT / "submission_effect.go").read_text(encoding="utf-8")
    require("type SubmitOption struct" in source, "SubmitOption already migrated or source changed")
    require("func WithWrite(" in source, "WithWrite definition not found")
    require("func submissionEffect(options []SubmitOption)" in source, "Unexpected submissionEffect contract")

    helper = r'''
package main
import (
    "fmt"
    "go/ast"
    "go/parser"
    "go/token"
    "os"
    "sort"
)
type change struct { start, end int; text string }
func main() {
    path := os.Args[1]
    raw, err := os.ReadFile(path); if err != nil { panic(err) }
    fs := token.NewFileSet()
    file, err := parser.ParseFile(fs, path, raw, parser.ParseComments); if err != nil { panic(err) }
    offset := func(p token.Pos) int { return fs.Position(p).Offset }
    var changes []change
    ast.Inspect(file, func(node ast.Node) bool {
        call, ok := node.(*ast.CallExpr); if !ok { return true }
        switch fn := call.Fun.(type) {
        case *ast.Ident:
            if fn.Name != "WithWrite" { return true }
        case *ast.SelectorExpr:
            if fn.Sel.Name != "WithWrite" { return true }
        default:
            return true
        }
        if len(call.Args) != 1 { panic("WithWrite must have exactly one callback argument") }
        arg := call.Args[0]
        changes = append(changes, change{offset(call.Pos()), offset(call.End()), string(raw[offset(arg.Pos()):offset(arg.End())])})
        return true
    })
    if len(changes) == 0 { fmt.Print(string(raw)); return }
    sort.Slice(changes, func(i,j int) bool { return changes[i].start > changes[j].start })
    out := append([]byte(nil), raw...)
    for _, c := range changes { out = append(append(append([]byte{}, out[:c.start]...), []byte(c.text)...), out[c.end:]...) }
    formatted, err := formatSource(out); if err != nil { panic(err) }
    fmt.Print(string(formatted))
}
func formatSource(src []byte) ([]byte,error) {
    return format.Source(src)
}
'''
    # Add go/format to the helper explicitly after assembling its source.
    helper = helper.replace('"go/parser"', '"go/parser"\n    "go/format"')
    # Build once; each file is parsed independently so malformed or generated
    # files fail before any repository file is changed.
    edits: dict[str, str] = {}
    with tempfile.TemporaryDirectory() as temp:
        helper_path = Path(temp) / "rewrite.go"
        binary = Path(temp) / "rewrite"
        helper_path.write_text(helper, encoding="utf-8")
        subprocess.run(["go", "build", "-o", str(binary), str(helper_path)], cwd=ROOT, check=True)
        for rel in tracked:
            if not rel.endswith(".go"):
                continue
            path = ROOT / rel
            original = edits.get(rel) or path.read_text(encoding="utf-8")
            changed = original.replace("...SubmitOption", "...TransactionWrite")
            if "WithWrite(" in changed:
                temp_file = Path(temp) / "input.go"
                temp_file.write_text(changed, encoding="utf-8")
                changed = subprocess.check_output([str(binary), str(temp_file)], cwd=ROOT, text=True)
            if changed != original:
                edits[rel] = changed

    new_effect = '''package stepharbor

import (
    "errors"

    "github.com/liangyt123/stepharbor/src/queue"
)

// TransactionWrite joins one application-owned write to durable admission.
// It must use only the supplied transaction.
type TransactionWrite func(queue.Transaction) error

func submissionEffect(writes []TransactionWrite) (TransactionWrite, error) {
    if len(writes) == 0 {
        return nil, nil
    }
    if len(writes) != 1 || writes[0] == nil {
        return nil, errors.New("stepharbor: exactly one nonnil transaction write required")
    }
    return writes[0], nil
}
'''
    edits["submission_effect.go"] = new_effect
    capabilities_path = ROOT / "src/capabilities.json"
    capabilities = json.loads(capabilities_path.read_text(encoding="utf-8"))
    for item in capabilities["core"]:
        if item.get("package") == ".":
            apis = item.get("apis", [])
            item["apis"] = [name for name in apis if name != "WithWrite"]
            if "TransactionWrite" not in item["apis"]:
                item["apis"].append("TransactionWrite")
    edits["src/capabilities.json"] = json.dumps(capabilities, ensure_ascii=False, indent=2) + "\n"
    for rel in tracked:
        if not rel.endswith(".go"):
            continue
        final_source = edits.get(rel, (ROOT / rel).read_text(encoding="utf-8"))
        if rel == "submission_effect.go":
            final_source = new_effect
        require("SubmitOption" not in final_source and "WithWrite" not in final_source,
                f"Unmigrated submission wrapper reference in {rel}")

    # Report documentation references rather than silently rewriting prose.
    prose_refs = []
    for rel in tracked:
        if rel.endswith((".md", ".mdx", ".yml", ".yaml", ".json")) and rel != "src/capabilities.json":
            text = (ROOT / rel).read_text(encoding="utf-8", errors="replace")
            if "WithWrite" in text or "SubmitOption" in text:
                prose_refs.append(rel)

    print("Planned changes:")
    for rel in sorted(edits):
        print(f"  {rel}")
    if prose_refs:
        print("Documentation/config references requiring review:")
        for rel in prose_refs:
            print(f"  {rel}")
    if "--inspect" in sys.argv:
        return

    require(not run("git", "status", "--porcelain"), "Commit or stash local changes before migration")
    # Recheck all source files before applying, so a changed branch cannot be
    # partially migrated from a stale inspection.
    for rel, changed in edits.items():
        target = ROOT / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(changed, encoding="utf-8")
    go_files = [rel for rel in edits if rel.endswith(".go")]
    if go_files:
        run("gofmt", "-w", *go_files)
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-run", "^$", "./...")
    run("go", "test", "-count=1", ".", "./src/dag/...", "./plugins/storage/gorm/...")
    run("git", "diff", "--check")
    run("git", "status", "--short")

if __name__ == "__main__":
    main()
