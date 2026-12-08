#!/usr/bin/env python3
"""Remove GORM-specific effect types from the application facade."""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
ADAPTER = "plugins/storage/gorm"
def read(p):
    return (ROOT / p).read_text(encoding="utf-8")
def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()
def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)
def require(ok, msg):
    if not ok:
        raise RuntimeError(msg)

def main():
    require(sys.version_info >= (3, 10), "Use Python 3.11")
    require(MODULE in read("go.mod"), "Not StepHarbor")
    require(output("git", "branch", "--show-current") not in ("", "main", "master"), "Use feature branch")
    require(not (ROOT / "submission_effect.go").exists(), "Already migrated")
    old = read("sql_submission.go")
    require("sqlWrite func(*gorm.DB) error" in old, "Unexpected submission API")
    edits = {"submission_effect.go": """package stepharbor

import (
    "errors"
    "github.com/liangyt123/stepharbor/src/queue"
)

// SubmitOption configures atomic admission without changing business input.
type SubmitOption struct {
    write func(queue.Transaction) error
}

// WithWrite enlists a storage-specific write in the admission transaction.
// The callback must not commit, reenter the application or perform external
// effects. It must reject an incompatible transaction before doing work.
func WithWrite(write func(queue.Transaction) error) SubmitOption {
    return SubmitOption{write: write}
}

func submissionEffect(options []SubmitOption) (func(queue.Transaction) error, error) {
    if len(options) == 0 { return nil, nil }
    if len(options) != 1 || options[0].write == nil {
        return nil, errors.New("stepharbor: exactly one nonnil transaction write required")
    }
    return options[0].write, nil
}
"""}
    require("func SQLEffect" in read("sql_effect.go"), "Unexpected grouped effect API")
    edits[ADAPTER + "/application_effects.go"] = """package gorm

import (
    "errors"
    "gorm.io/gorm"
    "github.com/liangyt123/stepharbor/src/queue"
)

// Write adapts a typed GORM callback to a generic transaction write.
// It never invokes the callback on an incompatible transaction.
func Write(write func(*gorm.DB) error) func(queue.Transaction) error {
    if write == nil { return nil }
    return func(tx queue.Transaction) error {
        db, ok := tx.(*gorm.DB)
        if !ok || db == nil {
            return errors.New("gorm storage: write requires a GORM transaction")
        }
        return write(db)
    }
}

// Effect groups GORM writes into the enclosing durable transition.
func Effect[T any](write func(*gorm.DB, []T) error) func(T) *queue.GroupedEffect {
    if write == nil { panic("gorm storage: nil effect") }
    return queue.NewEffectGroup(func(tx queue.Transaction, rows []T) error {
        return Write(func(db *gorm.DB) error { return write(db, rows) })(tx)
    })
}
"""
    dag = read("dag_sql_submission.go")
    require("CreateWithEffect(context.Context" in dag, "Unexpected graph effect API")
    # Name the optional capability at its consumer-neutral boundary.
    edits["src/dag/store.go"] = read("src/dag/store.go").replace(
        'import "github.com/liangyt123/stepharbor/src/dag/model"',
        'import (\n"context"\n"github.com/liangyt123/stepharbor/src/dag/model"\n"github.com/liangyt123/stepharbor/src/queue"\n)') + """
// EffectStore supports atomic graph admission and an adapter-specific effect.
type EffectStore interface {
    Store
    CreateWithEffect(context.Context, GraphSpec, []NodeSpec, func(queue.Transaction) error) error
}
"""
    dag = re.sub(r"h\.store\.\(interface \{\s*CreateWithEffect\(context\.Context, dag\.GraphSpec, \[\]dag\.NodeSpec, func\(queue\.Transaction\) error\) error\s*\}\)", "h.store.(dag.EffectStore)", dag)
    require("h.store.(dag.EffectStore)" in dag, "Graph capability substitution failed")
    edits["dag_submission_effect.go"] = dag.replace("does not support SQL submission", "does not support transactional submission")
    edits["dag.go"] = read("dag.go").replace("SQL write requires sealed graph admission", "transaction write requires sealed graph admission")
    removed = {"sql_submission.go", "sql_effect.go", "dag_sql_submission.go"}
    paths = output("git", "ls-files").splitlines()
    # Use a Go AST to rewrite call expressions, including nested callbacks,
    # generic instantiations, and multi-line argument lists.
    import tempfile
    helper = r'''
package main
import ("go/ast"; "go/parser"; "go/token"; "go/format"; "os"; "fmt"; "bytes"; "strconv")
func main() {
    p := os.Args[1]
    fs := token.NewFileSet()
    f, err := parser.ParseFile(fs,p,nil,parser.ParseComments); if err != nil { panic(err) }
    root := "github.com/liangyt123/stepharbor"
    aliases := map[string]bool{}
    gormAlias := ""
    for _, imp := range f.Imports {
        path, _ := strconv.Unquote(imp.Path.Value)
        if path == root {
            alias := "stepharbor"; if imp.Name != nil { alias = imp.Name.Name }; aliases[alias] = true
        }
        if path == root+"/plugins/storage/gorm" {
            gormAlias = "gorm"; if imp.Name != nil { gormAlias = imp.Name.Name }
        }
    }
    addImport := gormAlias == ""
    if addImport { gormAlias = "gormeffects" }
    if gormAlias == "." || gormAlias == "_" { panic("unsupported GORM adapter import") }
    changed := false
    ast.Inspect(f,func(n ast.Node) bool {
        call, ok := n.(*ast.CallExpr); if !ok { return true }
        fun := call.Fun
        switch x := fun.(type) {
        case *ast.IndexExpr: fun = x.X
        case *ast.IndexListExpr: fun = x.X
        }
        var name string
        switch x := fun.(type) {
        case *ast.SelectorExpr:
            id, ok := x.X.(*ast.Ident); if !ok || !aliases[id.Name] { return true }; name=x.Sel.Name
        case *ast.Ident:
            if f.Name.Name != "stepharbor" { return true }; name=x.Name
        }
        if name != "WithSQLWrite" && name != "SQLEffect" { return true }
        if len(call.Args)!=1 { panic("unexpected effect arity") }
        if name=="WithSQLWrite" {
            switch x:=fun.(type) {case *ast.SelectorExpr: x.Sel.Name="WithWrite"; case *ast.Ident: x.Name="WithWrite"}
            // Allocate a new argument slice: reusing call.Args creates an AST cycle.
            original := call.Args[0]
            call.Args[0]=&ast.CallExpr{Fun:&ast.SelectorExpr{X:ast.NewIdent(gormAlias),Sel:ast.NewIdent("Write")},Args:[]ast.Expr{original}}
        } else {
            replacement:=&ast.SelectorExpr{X:ast.NewIdent(gormAlias),Sel:ast.NewIdent("Effect")}
            switch x:=call.Fun.(type) {case *ast.IndexExpr:x.X=replacement;case *ast.IndexListExpr:x.X=replacement;default:call.Fun=replacement}
        }
        changed=true
        return true
    })
    if !changed { raw,_:=os.ReadFile(p);fmt.Print(string(raw));return }
    if addImport {
        decl:=&ast.GenDecl{Tok:token.IMPORT,Specs:[]ast.Spec{&ast.ImportSpec{Name:ast.NewIdent(gormAlias),Path:&ast.BasicLit{Kind:token.STRING,Value:strconv.Quote(root+"/plugins/storage/gorm")}}}}
        f.Decls=append([]ast.Decl{decl},f.Decls...)
    }
    // Remove the root import if replacing SQLEffect removed its last use.
    used:=map[string]bool{}
    ast.Inspect(f,func(n ast.Node)bool{if x,ok:=n.(*ast.SelectorExpr);ok{if id,ok:=x.X.(*ast.Ident);ok{used[id.Name]=true}};return true})
    for _, decl:=range f.Decls {
        g,ok:=decl.(*ast.GenDecl);if !ok||g.Tok!=token.IMPORT{continue}
        keep:=g.Specs[:0]
        for _,spec:=range g.Specs{
            i:=spec.(*ast.ImportSpec);path,_:=strconv.Unquote(i.Path.Value)
            alias:="stepharbor";if i.Name!=nil{alias=i.Name.Name}
            if path==root&&!used[alias]&&alias!="."&&alias!="_"{continue}
            keep=append(keep,spec)
        }
        g.Specs=keep
    }
    keep:=f.Decls[:0];for _,d:=range f.Decls{if g,ok:=d.(*ast.GenDecl);ok&&g.Tok==token.IMPORT&&len(g.Specs)==0{continue};keep=append(keep,d)};f.Decls=keep
    var buf bytes.Buffer
    if err:=format.Node(&buf,fs,f);err!=nil{panic(err)}
    fmt.Print(buf.String())
}
'''
    with tempfile.TemporaryDirectory() as d:
        h=Path(d)/"main.go"
        h.write_text(helper, encoding="utf-8")
        binary=Path(d)/"rewrite"
        run("go","build","-o",str(binary),str(h))
        for p in paths:
            if p in removed or not p.endswith(".go"):
                continue
            s=edits.get(p,read(p))
            if not re.search(r"\b(?:WithSQLWrite|SQLEffect)\b",s):
                continue
            file=Path(d)/"input.go"
            file.write_text(s,encoding="utf-8")
            print("Rewriting:", p, flush=True)
            try:
                changed=subprocess.check_output([str(binary),str(file)],text=True)
            except subprocess.CalledProcessError as exc:
                raise RuntimeError("AST rewrite failed for " + p) from exc
            require(not re.search(r"\b(?:WithSQLWrite|SQLEffect)\b", re.sub(r"(?m)//.*$", "", changed)),
                    "Review non-call legacy API reference: "+p)
            if changed!=s:
                require(not (p.startswith(("src/","internal/")) or "/" not in p) or p.endswith("_test.go"),
                        "Concrete storage coupling in core: "+p)
                edits[p]=changed
    # Keep documentation references truthful; show explicit adapter use.
    for p in paths:
        if not p.endswith(".md"):
            continue
        s=read(p)
        changed=s.replace("stepharbor.SQLEffect", "gormqueue.Effect")
        changed=changed.replace("stepharbor.WithSQLWrite", "stepharbor.WithWrite")
        if changed!=s:
            # Old callback examples may require manual wrapping, do not
            # silently publish invalid snippets.
            print("Review documentation after migration:",p)
    core=json.loads(read("src/capabilities.json"))
    for entry in core["core"]:
        if entry["package"]==".":
            entry["sources"]=[p for p in entry["sources"] if p not in removed]
            for p in ("submission_effect.go","dag_submission_effect.go"):
                if p not in entry["sources"]:entry["sources"].append(p)
            entry["apis"]=[a for a in entry["apis"] if a not in ("WithSQLWrite","SQLEffect")]
            if "WithWrite" not in entry["apis"]:entry["apis"].append("WithWrite")
    edits["src/capabilities.json"]=json.dumps(core,ensure_ascii=False,indent=2)+"\n"
    edits[ADAPTER+"/application_effects_test.go"] = """package gorm

import (
    "testing"
    "gorm.io/gorm"
)

func TestWriteRejectsForeignTransaction(t *testing.T) {
    called := false
    write := Write(func(*gorm.DB) error { called = true; return nil })
    if err := write(nil); err == nil || called { t.Fatal("foreign transaction accepted") }
    var db *gorm.DB
    if err := write(db); err == nil || called { t.Fatal("nil GORM transaction accepted") }
    if Write(nil) != nil { t.Fatal("nil callback accepted") }
}
"""
    print("Updates:\n"+"\n".join(sorted(edits)))
    if "--inspect" in sys.argv:return
    require(not output("git","status","--porcelain"),"Use clean worktree")
    for p,s in edits.items():
        dest=ROOT/p
        dest.parent.mkdir(parents=True,exist_ok=True)
        dest.write_text(s,encoding="utf-8")
    for p in removed:(ROOT/p).unlink()
    run("gofmt","-w",*[p for p in edits if p.endswith(".go")])
    run(sys.executable,"scripts/plugin_catalog.py","--write")
    run("go","test","-run","^$","./...")
    run("go","test","-count=1",".","./plugins/storage/gorm/...","./src/dag/...")
    run("git","diff","--check")
    run("git","status","--short")

if __name__=="__main__":main()
