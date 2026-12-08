#!/usr/bin/env python3
"""Extract the durable record codec and inject it into workflow plans.

Run on a clean PR 43 feature branch with Python >= 3.9 and Go installed.
The Go AST migration uses only the standard library. No commit/push/staging.
If validation fails, preserve the working tree and review the diagnostics.
"""
import json
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
CORE = MODULE + "/src/codec"
RECORD = MODULE + "/plugins/codec/record"

AST_HELPER = r'''
package main

import (
    "bytes"
    "fmt"
    "go/ast"
    "go/format"
    "go/parser"
    "go/token"
    "os"
    "path/filepath"
    "strconv"
    "strings"
)

const module = "github.com/liangyt123/stepharbor"
const rec = module + "/plugins/codec/record"

func base(e ast.Expr) ast.Expr {
    switch x := e.(type) {
    case *ast.IndexExpr: return base(x.X)
    case *ast.IndexListExpr: return base(x.X)
    }
    return e
}

func main() {
    for _, path := range os.Args[1:] {
        if err := migrate(path); err != nil {
            fmt.Fprintln(os.Stderr, path, err)
            os.Exit(1)
        }
    }
}

func migrate(path string) error {
    fs := token.NewFileSet()
    f, err := parser.ParseFile(fs, path, nil, parser.ParseComments)
    if err != nil { return err }
    slash := filepath.ToSlash(path)
    core := strings.HasPrefix(slash, "src/") || strings.HasPrefix(slash, "internal/")
    test := strings.HasSuffix(path, "_test.go")
    root := !strings.Contains(slash, "/")
    own := strings.HasPrefix(slash, "src/workflow/") && f.Name.Name == "workflow"
    workflowAlias, recordAlias := "", ""
    usedNames := map[string]bool{}
    ast.Inspect(f, func(n ast.Node) bool {
        if i, ok := n.(*ast.Ident); ok { usedNames[i.Name] = true }
        return true
    })
    for _, imp := range f.Imports {
        p, _ := strconv.Unquote(imp.Path.Value)
        name := filepath.Base(p)
        if imp.Name != nil { name = imp.Name.Name }
        if p == module+"/src/workflow" { workflowAlias = name }
        if p == rec { recordAlias = name }
    }
    if workflowAlias == "." { return fmt.Errorf("dot-imported workflow needs review") }
    alias := recordAlias
    if alias == "" {
        alias = "recordcodec"
        for usedNames[alias] { alias += "x" }
    }
    changed, needImport := false, false
    defaultExpr := func() ast.Expr {
        if root && !test {
            return &ast.CallExpr{Fun: ast.NewIdent("defaultRecordCodec")}
        }
        needImport = true
        return &ast.CompositeLit{Type: &ast.SelectorExpr{X: ast.NewIdent(alias), Sel: ast.NewIdent("RecordOptions")}}
    }
    isWorkflow := func(e ast.Expr, name string) bool {
        switch x := base(e).(type) {
        case *ast.Ident:
            return own && x.Name == name
        case *ast.SelectorExpr:
            i, ok := x.X.(*ast.Ident)
            return ok && workflowAlias != "" && i.Name == workflowAlias && x.Sel.Name == name
        }
        return false
    }
    var blocked error
    ast.Inspect(f, func(n ast.Node) bool {
        switch x := n.(type) {
        case *ast.FuncDecl:
            // Every ResultReader fake/adapter must implement the decoder-aware
            // contract too. Test doubles may intentionally ignore the decoder.
            if x.Name.Name == "LoadResult" && x.Type.Params != nil {
                count := 0
                for _, field := range x.Type.Params.List { count += len(field.Names); if len(field.Names) == 0 { count++ } }
                if count == 3 {
                    typ, err := parser.ParseExpr("func([]byte, any) error")
                    if err != nil { blocked = err; return false }
                    x.Type.Params.List = append(x.Type.Params.List, &ast.Field{
                        Names: []*ast.Ident{ast.NewIdent("_")},
                        Type: typ,
                    })
                    changed = true
                }
            }
        case *ast.CompositeLit:
            if !isWorkflow(x.Type, "Spec") { return true }
            for _, elt := range x.Elts {
                kv, ok := elt.(*ast.KeyValueExpr)
                if !ok { blocked = fmt.Errorf("unkeyed workflow.Spec requires review"); return false }
                key, ok := kv.Key.(*ast.Ident)
                if ok && key.Name == "Encoding" {
                    key.Name = "Codec"
                    changed = true
                    return true
                }
                if ok && key.Name == "Codec" { return true }
            }
            if core && !test {
                blocked = fmt.Errorf("core workflow.Spec requires explicit codec injection")
                return false
            }
            x.Elts = append([]ast.Expr{&ast.KeyValueExpr{Key: ast.NewIdent("Codec"), Value: defaultExpr()}}, x.Elts...)
            changed = true
        case *ast.CallExpr:
            if isWorkflow(x.Fun, "Flow") {
                if core && !test {
                    blocked = fmt.Errorf("core workflow.Flow requires explicit codec injection")
                    return false
                }
                x.Args = append([]ast.Expr{defaultExpr()}, x.Args...)
                changed = true
            }
            // Low-level result reads use a destination pointer. Typed plan
            // LoadResult calls take a string job ID instead and remain unchanged.
            sel, ok := x.Fun.(*ast.SelectorExpr)
            if !ok || sel.Sel.Name != "LoadResult" || len(x.Args) != 3 { return true }
            arg, ok := x.Args[2].(*ast.UnaryExpr)
            if !ok || arg.Op != token.AND { return true }
            if core && !test {
                blocked = fmt.Errorf("core low-level result read requires explicit decoder")
                return false
            }
            var decoder ast.Expr
            if root && !test {
                decoder = &ast.SelectorExpr{X: &ast.CallExpr{Fun: ast.NewIdent("defaultRecordCodec")}, Sel: ast.NewIdent("Unmarshal")}
            } else {
                needImport = true
                decoder = &ast.SelectorExpr{X: ast.NewIdent(alias), Sel: ast.NewIdent("UnmarshalRecord")}
            }
            x.Args = append(x.Args, decoder)
            changed = true
        }
        return true
    })
    if blocked != nil { return blocked }
    if !changed { return nil }
    if needImport && recordAlias == "" {
        imp := &ast.ImportSpec{Name: ast.NewIdent(alias), Path: &ast.BasicLit{Kind: token.STRING, Value: strconv.Quote(rec)}}
        var decl *ast.GenDecl
        for _, d := range f.Decls {
            if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
                decl = g
                break
            }
        }
        if decl != nil {
            decl.Specs = append(decl.Specs, imp)
            if !decl.Lparen.IsValid() { decl.Lparen = decl.Pos() }
        } else {
            f.Decls = append([]ast.Decl{&ast.GenDecl{Tok: token.IMPORT, Specs: []ast.Spec{imp}}}, f.Decls...)
        }
    }
    var buf bytes.Buffer
    if err := format.Node(&buf, fs, f); err != nil { return err }
    return os.WriteFile(path, buf.Bytes(), 0644)
}
'''


def run(*args):
    print("$", " ".join(map(str, args)), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def read(path):
    return (ROOT / path).read_text(encoding="utf-8")


def write(path, value):
    p = ROOT / path
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(value, encoding="utf-8")


def replace(path, old, new):
    text = read(path)
    if text.count(old) != 1:
        raise RuntimeError("Unexpected source at {}: {}".format(path, old[:100]))
    write(path, text.replace(old, new, 1))


def gofiles():
    raw = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
        cwd=ROOT,
    )
    return sorted({n for n in raw.decode().split("\0")
                   if n.endswith(".go") and (ROOT / n).is_file()})


def check():
    if sys.version_info < (3, 9):
        raise RuntimeError("Activate Python 3.11 first")
    if MODULE not in read("go.mod"):
        raise RuntimeError("Not StepHarbor")
    if output("git", "branch", "--show-current") in ("main", "master", ""):
        raise RuntimeError("Use feature branch")
    if output("git", "status", "--porcelain"):
        raise RuntimeError("Use clean worktree")
    for tool in ("go", "gofmt"):
        if not shutil.which(tool):
            raise RuntimeError("Missing " + tool)
    if (ROOT / "plugins/codec/record").exists():
        raise RuntimeError("Record codec destination already exists")
    if not (ROOT / "plugins/codec/vector/float32.go").is_file():
        raise RuntimeError("Complete vector phase first")


def main():
    check()
    # Move the actual implementation without changing the SHRv1 envelope.
    for name in ("record.go", "record_test.go"):
        old = ROOT / "src/codec" / name
        write("plugins/codec/record/" + name,
              read(old).replace("package codec\n", "package record\n", 1))
        old.unlink()
    p = "plugins/codec/record/record.go"
    write(p, read(p) + """
// Unmarshal decodes a record using its own versioned format header.
func (o RecordOptions) Unmarshal(data []byte, target any) error {
    return UnmarshalRecord(data, target)
}
""")
    p = "src/codec/codec.go"
    write(p, read(p) + """
// RecordCodec serializes heterogeneous workflow state and results.
// Implementations must be safe for concurrent use by workers.
type RecordCodec interface {
    Marshal(any) ([]byte, error)
    Unmarshal([]byte, any) error
}
""")
    # Configure a plan explicitly rather than installing a mutable global.
    p = "src/workflow/spec.go"
    replace(p, "Encoding       codec.RecordOptions", "Codec          codec.RecordCodec")
    replace(p, "encoding             codec.RecordOptions", "encoding             codec.RecordCodec")
    replace(p, "if err := spec.Encoding.Validate(); err != nil {\n\t\treturn nil, err\n\t}",
            """if spec.Codec == nil {
        return nil, errors.New("workflow: record codec is required")
    }
    if validator, ok := spec.Codec.(interface{ Validate() error }); ok {
        if err := validator.Validate(); err != nil {
            return nil, err
        }
    }""")
    replace(p, "encoding: spec.Encoding", "encoding: spec.Codec")
    write(p, read(p) + """
// RecordCodec returns the immutable codec selected for this plan.
func (p *Plan[S, R]) RecordCodec() codec.RecordCodec { return p.encoding }
""")
    p = "src/workflow/flow.go"
    replace(p, '"fmt"\n', '"fmt"\n\n\t"' + CORE + '"\n')
    replace(p, "](name, version string, result func(S) R, stages ...Stage[S])",
            "](recordCodec codec.RecordCodec, name, version string, result func(S) R, stages ...Stage[S])")
    replace(p, "Spec[S, R]{Name: name", "Spec[S, R]{Codec: recordCodec, Name: name")
    p = "src/workflow/runtime.go"
    replace(p, '\t"' + CORE + '"\n', "")
    replace(p, "codec.UnmarshalRecord(job.Payload, &state)", "p.encoding.Unmarshal(job.Payload, &state)")
    replace(p, "store.LoadResult(ctx, jobID, &result)",
            "store.LoadResult(ctx, jobID, &result, p.encoding.Unmarshal)")
    p = "src/search/search.go"
    replace(p, '\t"' + CORE + '"\n', "")
    replace(p, "codec.UnmarshalRecord(row.Payload, &e.Value)",
            "child.RecordCodec().Unmarshal(row.Payload, &e.Value)")
    replace(p, "workflow.Spec[checkpoint, checkpoint]{",
            "workflow.Spec[checkpoint, checkpoint]{Codec: child.RecordCodec(),")
    # Storage readers receive the decoder for this call. No codec fields,
    # global registration, or hidden default in the storage contract.
    p = "src/queue/queue.go"
    replace(p, "LoadResult(context.Context, string, any) error",
            "LoadResult(context.Context, string, any, func([]byte, any) error) error")
    for kind, payload in (("gorm", "row.Payload"), ("redis", "payload"), ("memory", "r.Result")):
        p = "plugins/storage/" + kind + "/store.go"
        replace(p, '\t"' + CORE + '"\n', "")
        replace(p, "target any) error {", "target any, decode func([]byte, any) error) error {")
        replace(p, "return codec.UnmarshalRecord(" + payload + ", target)",
                "return decode(" + payload + ", target)")
        if kind != "memory":
            replace(p, "target == nil {", "target == nil || decode == nil {")
        else:
            replace(p, "decode func([]byte, any) error) error {\n\tr, err := s.read(ctx, id)",
                    """decode func([]byte, any) error) error {
    if target == nil || decode == nil {
        return errors.New("queue memory: invalid result lookup")
    }
    r, err := s.read(ctx, id)""")
    p = "src/workflow/await_test.go"
    replace(p, "target any) error {", "target any, decode func([]byte, any) error) error {")
    replace(p, "*target.(*int) = 42\n\t\treturn nil", 'return decode([]byte("42"), target)')
    # Existing record-specific consumers import the plugin, including tests.
    # The root application default is composed in storage.go (existing boundary).
    for p in gofiles():
        if p in ("src/workflow/spec.go", "src/workflow/flow.go", "src/codec/codec.go"):
            continue
        text = read(p)
        if '"' + CORE + '"' not in text:
            continue
        # Preserve the old local import alias only, not an old public API.
        text = re.sub(r'(?m)^(\s*)"' + re.escape(CORE) + r'"',
                      lambda m: m.group(1) + 'codec "' + RECORD + '"', text)
        text = text.replace('"' + CORE + '"', '"' + RECORD + '"')
        write(p, text)
    p = "storage.go"
    replace(p, 'import (\n', 'import (\n\trecordcodec "' + RECORD + '"\n')
    write(p, read(p) + """
func defaultRecordCodec() recordcodec.RecordOptions { return recordcodec.RecordOptions{} }
""")
    # Use AST rewriting for all ordinary workflow builders and pointer-target
    # result calls. Core production calls must be explicitly injected above.
    skip = {"src/workflow/flow.go", "src/search/search.go", "src/workflow/runtime.go"}
    with tempfile.TemporaryDirectory() as tmp:
        source = Path(tmp) / "main.go"
        source.write_text(AST_HELPER, encoding="utf-8")
        binary = Path(tmp) / "migrate"
        run("go", "build", "-o", str(binary), str(source))
        paths = [p for p in gofiles() if p not in skip]
        for i in range(0, len(paths), 75):
            run(str(binary), *paths[i:i+75])

    # Production boundary stays strict. Core tests may integrate plugins
    # without making any production package depend on them.
    p = ".github/workflows/ci.yml"
    replace(p, "'internal/**' ':(exclude)storage.go'; then",
            "'internal/**' ':(exclude)storage.go' ':(exclude,glob)**/*_test.go'; then")
    p = "src/capabilities.json"
    data = json.loads(read(p))
    def visit(node):
        if isinstance(node, dict):
            if node.get("package") == "src/codec":
                node["description"] = "Typed and heterogeneous record codec contracts"
                node["sources"] = ["src/codec/codec.go"]
            for value in node.values(): visit(value)
        elif isinstance(node, list):
            for value in node: visit(value)
    visit(data)
    write(p, json.dumps(data, ensure_ascii=False, indent=2) + "\n")
    p = "plugins/codec/capability.json"
    manifest = json.loads(read(p))
    manifest["description"] = "Versioned durable records and float32 vector serialization"
    manifest["capabilities"] += ["record-encoding", "json", "messagepack", "zstd", "gzip"]
    manifest["keywords"] += ["record", "messagepack", "compression"]
    write(p, json.dumps(manifest, ensure_ascii=False, indent=2) + "\n")
    write("plugins/codec/README.md", """# Codec adapters

The record adapter implements the existing SHRv1 envelope with JSON or
MessagePack and adaptive Zstd, Gzip or no compression. Bare JSON reads remain
supported. Workflow builders explicitly receive a record codec; result readers
receive the plan's decoder per call. No global codec registration is used.

The vector adapter provides little-endian Float32, Base64 and compact
dense/sparse encoding. Both existing wire formats are unchanged.
""")
    for p in gofiles():
        if p.endswith("_test.go") or p == "storage.go":
            continue
        if (p.startswith(("src/", "internal/")) or "/" not in p) and MODULE + "/plugins/" in read(p):
            raise RuntimeError("Production plugin dependency: " + p)
    paths = gofiles()
    for i in range(0, len(paths), 100):
        run("gofmt", "-w", *paths[i:i+100])
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-run", "^$", "./...")
    run("go", "test", "-short", "./...")
    run("go", "vet", "./...")
    run("git", "diff", "--check")
    run("git", "status", "--short")
    print("Review all changes and docs, then stage and run catalog --check.")
    print("No commit or push performed.")


if __name__ == "__main__":
    main()
