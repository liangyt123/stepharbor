#!/usr/bin/env python3
"""Extract application storage assembly and explicitly inject the record codec."""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
PLUGIN = "plugins/storage/application"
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
def once(s, old, new):
    require(s.count(old)==1, "Unexpected source: "+old[:100])
    return s.replace(old,new,1)

def main():
    require(sys.version_info >= (3,10), "Use Python 3.11")
    require(MODULE in read("go.mod"), "Not StepHarbor")
    require(output("git","branch","--show-current") not in ("","main","master"),"Use feature branch")
    require(not (ROOT/PLUGIN).exists(),"Already migrated")
    require((ROOT/"submission_effect.go").is_file(),"Run application effects migration first")
    source=read("storage.go")
    boundary=source.index("// SQLite opens")
    core=source[:boundary]
    core=core[:core.index("import (")]+'''import (
    "context"
    "errors"
    "github.com/liangyt123/stepharbor/src/dag"
    "github.com/liangyt123/stepharbor/src/orchestration"
    "github.com/liangyt123/stepharbor/src/queue"
)
'''+core[core.index("// Storage describes"):]
    core=once(core,"Graph dag.Store\n\tClose func() error","Graph dag.Store\n\tOpenGraph func(context.Context) (dag.Store, error)\n\tClose func() error")
    core=once(core,"if adapter.Graph != nil {","if adapter.Graph != nil && adapter.OpenGraph != nil {\n            err := errors.New(\"stepharbor: choose Graph or OpenGraph, not both\")\n            if adapter.Close != nil { err = errors.Join(err, adapter.Close()) }\n            return backend{}, err\n        }\n        b.graph = adapter.OpenGraph\n        if adapter.Graph != nil {")
    edits={"storage.go":core}
    # Storage assembly depends on the facade, never the reverse.
    # Public openers return adapters so SQLite can reuse SQL assembly without
    # accessing private Storage.open or initializing DAG tables early.
    adapter=source[boundary:source.index("func defaultRecordCodec()")]
    adapter=adapter.replace("func SQLite(path string) Storage {","func SQLite(path string) stepharbor.Storage {")
    adapter=adapter.replace("func Memory() Storage {","func Memory() stepharbor.Storage {")
    adapter=adapter.replace("func SQL(adapter gormqueue.Store, prefix string) Storage {","func SQL(adapter gormqueue.Store, prefix string) stepharbor.Storage {\n    return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) { return openSQL(ctx, adapter, prefix) })\n}\n\nfunc openSQL(ctx context.Context, adapter gormqueue.Store, prefix string) (stepharbor.StorageAdapter, error) {")
    # SQL opener previously contained a private Storage closure.
    adapter=once(adapter,"func openSQL(ctx context.Context, adapter gormqueue.Store, prefix string) (stepharbor.StorageAdapter, error) {\n\treturn Storage{open: func(ctx context.Context) (backend, error) {","func openSQL(ctx context.Context, adapter gormqueue.Store, prefix string) (stepharbor.StorageAdapter, error) {")
    adapter=once(adapter,"return backend{base: base, child: join.ChildStore(), join: join, tree: join, graph: graph}, nil\n\t}}\n}\n\n// Redis","return stepharbor.StorageAdapter{Base: base, Child: join.ChildStore(), Join: join, Tree: join, OpenGraph: graph}, nil\n}\n\n// Redis")
    adapter=adapter.replace("func Redis(adapter redisqueue.Store) Storage {","func Redis(adapter redisqueue.Store) stepharbor.Storage {")
    adapter=adapter.replace("return Storage{open: func(ctx context.Context) (backend, error) {","return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {")
    adapter=adapter.replace("return CustomStorage(func(ctx context.Context) (StorageAdapter, error) {","return stepharbor.CustomStorage(func(ctx context.Context) (stepharbor.StorageAdapter, error) {")
    adapter=adapter.replace("return backend{},","return stepharbor.StorageAdapter{},")
    adapter=adapter.replace("return StorageAdapter{},","return stepharbor.StorageAdapter{},")
    adapter=adapter.replace("return StorageAdapter{Base:","return stepharbor.StorageAdapter{Base:")
    adapter=adapter.replace("func openOwnedSQLite(ctx context.Context, dsn string) (backend, error) {","func openOwnedSQLite(ctx context.Context, dsn string) (stepharbor.StorageAdapter, error) {")
    adapter=once(adapter,'SQL(gormqueue.Store{DB: db}, "application").open(ctx)','openSQL(ctx, gormqueue.Store{DB: db}, "application")')
    adapter=adapter.replace("b.close = closeDB","b.Close = closeDB")
    adapter=adapter.replace("return backend{base: base, child: join.ChildStore(), join: join, tree: join, graph: graph}, nil","return stepharbor.StorageAdapter{Base: base, Child: join.ChildStore(), Join: join, Tree: join, OpenGraph: graph}, nil")
    adapter=adapter.replace("\n\t}}\n}","\n\t})\n}")
    imports=source[source.index("import ("):source.index("// Storage describes")]
    imports=re.sub(r'(?m)^\s*recordcodec "[^"]+"\n',"",imports)
    imports=re.sub(r'(?m)^\s*"[^"]+/src/orchestration"\n',"",imports)
    imports=imports.replace("import (\n",'import (\n    "'+MODULE+'"\n',1)
    edits[PLUGIN+"/storage.go"]="package appstorage\n\n"+imports+adapter
    require("backend{" not in adapter and "Storage{open:" not in adapter,"Private backend reference survived")
    edits[PLUGIN+"/storage_close_test.go"]=once(read("storage_close_test.go"),"package stepharbor\n","package appstorage\n")
    # Keep codec selection explicit. Only BindTask needs an application-level
    # codec; bound workflow plans retain their own codecs.
    app=read("app.go")
    app=once(app,'import (\n','import (\n    "'+MODULE+'/src/codec"\n')
    app=once(app,"Storage     Storage","Storage     Storage\n    RecordCodec codec.RecordCodec")
    edits["app.go"]=app
    handle=read("handle.go")
    handle=once(handle,"if fn == nil {","if a == nil || a.cfg.RecordCodec == nil {\n        return nil, errors.New(\"stepharbor: BindTask requires Config.RecordCodec\")\n    }\n    if fn == nil {")
    edits["handle.go"]=once(handle,"defaultRecordCodec()","a.cfg.RecordCodec")
    # Migrate constructor calls and Config literals using an AST, not a
    # parenthesis-matching regex. Fresh nodes never reuse argument slices.
    import tempfile
    helper=r'''
package main
import("go/ast";"go/parser";"go/token";"go/format";"os";"fmt";"bytes";"strconv")
func main(){
 p:=os.Args[1];fs:=token.NewFileSet();f,e:=parser.ParseFile(fs,p,nil,parser.ParseComments);if e!=nil{panic(e)}
 root:="github.com/liangyt123/stepharbor"
 aliases:=map[string]bool{}; names:=map[string]bool{}
 storage,record:="",""
 for _,i:=range f.Imports{
  path,_:=strconv.Unquote(i.Path.Value);name:=""
  if i.Name!=nil{name=i.Name.Name}
  if path==root{if name==""{name="stepharbor"};aliases[name]=true}
  if path==root+"/plugins/storage/application"{if name==""{name="appstorage"};storage=name}
  if path==root+"/plugins/codec/record"{if name==""{name="record"};record=name}
  if name!=""{names[name]=true}
 }
 ast.Inspect(f,func(n ast.Node)bool{if x,ok:=n.(*ast.Ident);ok{names[x.Name]=true};return true})
 fresh:=func(base string)string{v:=base;for i:=2;names[v];i++{v=fmt.Sprintf("%s%d",base,i)};names[v]=true;return v}
 addStorage,addRecord:=storage=="",record==""
 if addStorage{storage=fresh("appstorage")};if addRecord{record=fresh("recordcodec")}
 if storage=="."||storage=="_"||record=="."||record=="_"{panic("unsupported adapter import")}
 useStorage,useRecord:=false,false
 own:=f.Name.Name=="stepharbor"
 isRoot:=func(x ast.Expr,name string)bool{switch y:=x.(type){case *ast.Ident:return own&&y.Name==name;case *ast.SelectorExpr:id,ok:=y.X.(*ast.Ident);return ok&&aliases[id.Name]&&y.Sel.Name==name};return false}
 ast.Inspect(f,func(n ast.Node)bool{
  switch x:=n.(type){
  case *ast.CallExpr:
   for _,name:=range []string{"SQLite","SQL","Redis","Memory"}{if isRoot(x.Fun,name){x.Fun=&ast.SelectorExpr{X:ast.NewIdent(storage),Sel:ast.NewIdent(name)};useStorage=true;break}}
  case *ast.CompositeLit:
   if !isRoot(x.Type,"Config"){return true}
   for _,el:=range x.Elts{kv,ok:=el.(*ast.KeyValueExpr);if !ok{panic("unkeyed application Config literal")};if id,ok:=kv.Key.(*ast.Ident);ok&&id.Name=="RecordCodec"{return true}}
   x.Elts=append(x.Elts,&ast.KeyValueExpr{Key:ast.NewIdent("RecordCodec"),Value:&ast.CompositeLit{Type:&ast.SelectorExpr{X:ast.NewIdent(record),Sel:ast.NewIdent("RecordOptions")}}});useRecord=true
  };return true
 })
 if !useStorage&&!useRecord{raw,_:=os.ReadFile(p);fmt.Print(string(raw));return}
 add:=func(alias,path string){f.Decls=append([]ast.Decl{&ast.GenDecl{Tok:token.IMPORT,Specs:[]ast.Spec{&ast.ImportSpec{Name:ast.NewIdent(alias),Path:&ast.BasicLit{Kind:token.STRING,Value:strconv.Quote(path)}}}}},f.Decls...)}
 if useStorage&&addStorage{add(storage,root+"/plugins/storage/application")}
 if useRecord&&addRecord{add(record,root+"/plugins/codec/record")}
 used:=map[string]bool{}
 ast.Inspect(f,func(n ast.Node)bool{if x,ok:=n.(*ast.SelectorExpr);ok{if id,ok:=x.X.(*ast.Ident);ok{used[id.Name]=true}};return true})
 keep:=f.Decls[:0]
 for _,d:=range f.Decls{
  if g,ok:=d.(*ast.GenDecl);ok&&g.Tok==token.IMPORT{
   specs:=g.Specs[:0];for _,sp:=range g.Specs{i:=sp.(*ast.ImportSpec);path,_:=strconv.Unquote(i.Path.Value);name:="stepharbor";if i.Name!=nil{name=i.Name.Name};if path==root&&!used[name]&&name!="."&&name!="_"{continue};specs=append(specs,sp)};g.Specs=specs;if len(specs)==0{continue}
  };keep=append(keep,d)
 };f.Decls=keep
 var b bytes.Buffer;if e:=format.Node(&b,fs,f);e!=nil{panic(e)};fmt.Print(b.String())
}
'''
    paths=output("git","ls-files").splitlines()
    with tempfile.TemporaryDirectory() as d:
        src=Path(d)/"main.go";src.write_text(helper,encoding="utf-8")
        binary=Path(d)/"rewrite"
        run("go","build","-o",str(binary),str(src))
        for p in paths:
            if not p.endswith(".go") or p in ("storage.go","storage_close_test.go","app.go","handle.go"):
                continue
            s=read(p)
            if MODULE+'"' not in s and not ("/" not in p and re.search(r"\b(?:SQLite|SQL|Redis|Memory|Config)\s*[\(\{]",s)):
                continue
            file=Path(d)/"input.go";file.write_text(s,encoding="utf-8")
            print("Rewriting:",p,flush=True)
            changed=subprocess.check_output([str(binary),str(file)],text=True)
            if changed!=s:
                require(not (p.startswith(("src/","internal/")) or "/" not in p) or p.endswith("_test.go"),"Core adapter import: "+p)
                # Internal facade tests cannot import a plugin that imports
                # the facade. Fail before editing rather than creating cycles.
                require(not ("/" not in p and re.search(r"(?m)^package stepharbor$",s)),"Move internal application test to external package: "+p)
                edits[p]=changed
    ci=read(".github/workflows/ci.yml")
    edits[".github/workflows/ci.yml"]=ci.replace(" ':(exclude)storage.go'","")
    data=json.loads(read("src/capabilities.json"))
    for e in data["core"]:
        if e["package"]==".":
            if "storage.go" not in e["sources"]:e["sources"].append("storage.go")
            e["apis"]=[a for a in e["apis"] if a not in ("SQLite","SQL","Redis","Memory")]
            if "CustomStorage" not in e["apis"]:e["apis"].append("CustomStorage")
    edits["src/capabilities.json"]=json.dumps(data,ensure_ascii=False,indent=2)+"\n"
    edits[PLUGIN+"/README.md"]="""# Application storage assembly

Explicit built-in factories SQLite, Memory, SQL and Redis return
stepharbor.Storage via CustomStorage. The facade imports no backend.
The factories preserve ownership, lazy graph initialization and connection
cleanup semantics. Set Config.RecordCodec for BindTask, for example
record.RecordOptions{}. Other bound plans use their own codec.
"""
    for p in paths:
        if p.endswith(".md") and re.search(r"stepharbor\.(SQLite|SQL|Redis|Memory)\(",read(p)):
            print("Review documentation constructor/codec examples:",p)
    print("Updates:\n"+"\n".join(sorted(edits)))
    if "--inspect" in sys.argv:return
    require(not output("git","status","--porcelain"),"Use clean worktree")
    for p,s in edits.items():
        dest=ROOT/p;dest.parent.mkdir(parents=True,exist_ok=True);dest.write_text(s,encoding="utf-8")
    (ROOT/"storage_close_test.go").unlink()
    run("gofmt","-w",*[p for p in edits if p.endswith(".go")])
    run(sys.executable,"scripts/plugin_catalog.py","--write")
    run("go","test","-run","^$","./...")
    run("go","test","-count=1",".","./"+PLUGIN+"/...")
    run("git","diff","--check")
    run("git","status","--short")
if __name__=="__main__":main()
