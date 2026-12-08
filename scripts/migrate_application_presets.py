#!/usr/bin/env python3
"""Install presets after application storage migration; safe on repeat runs."""
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT=Path(__file__).resolve().parent.parent
MODULE="github.com/liangyt123/stepharbor"
PLUGIN="plugins/storage/application"
def read(p):return (ROOT/p).read_text(encoding="utf-8")
def output(*args):return subprocess.check_output(args,cwd=ROOT,text=True).strip()
def run(*args):
    print("$"," ".join(args),flush=True)
    subprocess.run(args,cwd=ROOT,check=True)
def require(ok,msg):
    if not ok:raise RuntimeError(msg)
def main():
    require(sys.version_info >= (3,10),"Use Python 3.11")
    require(MODULE in read("go.mod"),"Not StepHarbor")
    require(output("git","branch","--show-current") not in ("","main","master"),"Use feature branch")
    require((ROOT/PLUGIN/"storage.go").is_file(),"Run application storage migration first")
    require("RecordCodec" in read("app.go"),"Application codec injection missing")
    if (ROOT/"plugins/storage/preset/preset.go").is_file():
        print("Preset already installed; no changes.")
        return
    paths=output("git","ls-files").splitlines()
    edits={}
    # Presets are composition, not core defaults. Keep one generic escape
    # hatch rather than exposing an option for every field in Config.
    edits["plugins/storage/preset/preset.go"]="""// Package preset provides ready-to-use application configurations.
package preset

import (
    "github.com/liangyt123/stepharbor"
    "github.com/liangyt123/stepharbor/src/codec"
    "github.com/liangyt123/stepharbor/plugins/codec/record"
    appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"
    gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
    redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
)

// Option modifies the application configuration before Open.
type Option func(*stepharbor.Config)

// Configure fills the default codec only if the caller did not supply one.
// It does not replace storage, workers or any explicitly selected policy.
func Configure(cfg stepharbor.Config, options ...Option) stepharbor.Config {
    if cfg.RecordCodec == nil {
        cfg.RecordCodec = record.RecordOptions{}
    }
    for _, option := range options {
        if option != nil { option(&cfg) }
    }
    return cfg
}

// Custom composes any storage adapter, including third-party implementations.
func Custom(storage stepharbor.Storage, options ...Option) stepharbor.Config {
    return Configure(stepharbor.Config{Storage: storage}, options...)
}

func Memory(options ...Option) stepharbor.Config {
    return Custom(appstorage.Memory(), options...)
}

func SQLite(path string, options ...Option) stepharbor.Config {
    return Custom(appstorage.SQLite(path), options...)
}

func SQL(adapter gormqueue.Store, prefix string, options ...Option) stepharbor.Config {
    return Custom(appstorage.SQL(adapter, prefix), options...)
}

func Redis(adapter redisqueue.Store, options ...Option) stepharbor.Config {
    return Custom(appstorage.Redis(adapter), options...)
}

func WithWorkers(n int) Option {
    return func(cfg *stepharbor.Config) { cfg.Workers = n }
}

func WithCodec(value codec.RecordCodec) Option {
    return func(cfg *stepharbor.Config) { cfg.RecordCodec = value }
}
"""
    edits["plugins/storage/preset/preset_test.go"]="""package preset

import (
    "context"
    "testing"
    "time"
    "github.com/liangyt123/stepharbor"
    "github.com/liangyt123/stepharbor/plugins/codec/record"
)

func TestPresetOptions(t *testing.T) {
    custom := record.RecordOptions{Encoding: record.JSON, Compression: record.None}
    cfg := Memory(WithWorkers(12), WithCodec(custom), func(c *stepharbor.Config) {
        c.ShutdownTimeout = time.Second
    })
    if cfg.Workers != 12 || cfg.RecordCodec != custom || cfg.ShutdownTimeout != time.Second {
        t.Fatal("configuration override lost")
    }
    if Memory().RecordCodec == nil { t.Fatal("missing default codec") }
    if Configure(cfg).RecordCodec != custom { t.Fatal("explicit codec replaced") }
}

func TestMemoryPreset(t *testing.T) {
    ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
    defer cancel()
    app, err := stepharbor.Open(ctx, Memory())
    if err != nil { t.Fatal(err) }
    defer app.Close()
    h, err := stepharbor.BindTask(app, "preset", "1", func(_ context.Context, n int)(int,error){return n*2,nil})
    if err != nil { t.Fatal(err) }
    if err := app.Start(ctx); err != nil { t.Fatal(err) }
    got, err := h.Run(ctx,"job",21)
    if err != nil || got != 42 { t.Fatalf("got %d, error %v",got,err) }
}
"""
    edits["plugins/storage/preset/README.md"]="""# Application presets

Start with stepharbor.Open(ctx, preset.Memory()) or
stepharbor.Open(ctx, preset.SQLite(path)). Use preset.WithWorkers or
preset.WithCodec for common overrides. Other options can be ordinary
func(*stepharbor.Config) callbacks, without adding another public API.
Third-party storage uses preset.Custom(storage, options...).
The core stays independent of all concrete codecs and storage plugins.
Memory is process-local and loses records on restart.
"""
    # The existing AST migration inserts explicit default codec fields.
    # Simplify common literals afterwards using a second AST pass. Only
    # generated default options are removed, never user-specified codecs.
    simplify=r'''
package main
import("go/ast";"go/parser";"go/token";"go/format";"os";"fmt";"strconv";"sort";"strings")
type edit struct{start,end int;text string}
func main(){
 p:=os.Args[1];raw,e:=os.ReadFile(p);if e!=nil{panic(e)}
 fs:=token.NewFileSet();f,e:=parser.ParseFile(fs,p,raw,parser.ParseComments);if e!=nil{panic(e)}
 root:="github.com/liangyt123/stepharbor";names:=map[string]string{};used:=map[string]bool{}
 for _,i:=range f.Imports{path,_:=strconv.Unquote(i.Path.Value);name:=path[strings.LastIndex(path,"/")+1:];if path==root+"/plugins/storage/application"{name="appstorage"};if i.Name!=nil{name=i.Name.Name};names[path]=name;used[name]=true}
 ast.Inspect(f,func(n ast.Node)bool{if x,ok:=n.(*ast.Ident);ok{used[x.Name]=true};return true})
 alias:=names[root+"/plugins/storage/preset"];add:=alias==""
 if add{alias="preset";for i:=2;used[alias];i++{alias=fmt.Sprintf("preset%d",i)}}
 if alias=="."||alias=="_"{panic("unsupported preset import")}
 offset:=func(p token.Pos)int{return fs.Position(p).Offset}
 var changes []edit
 isSel:=func(x ast.Expr,pkg,name string)bool{y,ok:=x.(*ast.SelectorExpr);if !ok{return false};id,ok:=y.X.(*ast.Ident);return ok&&id.Name==names[pkg]&&y.Sel.Name==name}
 ast.Inspect(f,func(n ast.Node)bool{
  x,ok:=n.(*ast.CompositeLit);if !ok||!isSel(x.Type,root,"Config"){return true}
  var storage *ast.CallExpr;codecDefault:=false;var workers ast.Expr
  for _,el:=range x.Elts{
   kv,ok:=el.(*ast.KeyValueExpr);if !ok{return true};id,ok:=kv.Key.(*ast.Ident);if !ok{return true}
   switch id.Name{
   case "Storage":storage,_=kv.Value.(*ast.CallExpr)
   case "RecordCodec":cl,ok:=kv.Value.(*ast.CompositeLit);codecDefault=ok&&len(cl.Elts)==0&&isSel(cl.Type,root+"/plugins/codec/record","RecordOptions")
   case "Workers":workers=kv.Value
   default:return true
   }
  }
  if storage==nil||!codecDefault{return true}
  var name string;for _,s:=range []string{"Memory","SQLite","SQL","Redis"}{if isSel(storage.Fun,root+"/plugins/storage/application",s){name=s;break}}
  if name==""{return true}
  // Skip comments inside the literal rather than discarding them.
  a,b:=offset(x.Pos()),offset(x.End());for _,c:=range f.Comments{if offset(c.Pos())>=a&&offset(c.End())<=b{return true}}
  args:=[]string{};for _,arg:=range storage.Args{args=append(args,string(raw[offset(arg.Pos()):offset(arg.End())]))}
  if workers!=nil{args=append(args,alias+".WithWorkers("+string(raw[offset(workers.Pos()):offset(workers.End())])+")")}
  changes=append(changes,edit{a,b,alias+"."+name+"("+strings.Join(args,", ")+")"});return false
 })
 if len(changes)==0{fmt.Print(string(raw));return}
 sort.Slice(changes,func(i,j int)bool{return changes[i].start>changes[j].start})
 s:=string(raw);for _,c:=range changes{s=s[:c.start]+c.text+s[c.end:]}
 if add{pos:=offset(f.Name.End());s=s[:pos]+"\nimport "+alias+" "+strconv.Quote(root+"/plugins/storage/preset")+"\n"+s[pos:]}
 // Reparse to remove imports that only served the simplified literals.
 fs=token.NewFileSet();f,e=parser.ParseFile(fs,p,s,parser.ParseComments);if e!=nil{panic(e)}
 used=map[string]bool{};ast.Inspect(f,func(n ast.Node)bool{if x,ok:=n.(*ast.SelectorExpr);ok{if id,ok:=x.X.(*ast.Ident);ok{used[id.Name]=true}};return true})
 keep:=f.Decls[:0]
 for _,d:=range f.Decls{
  if g,ok:=d.(*ast.GenDecl);ok&&g.Tok==token.IMPORT{specs:=g.Specs[:0];for _,sp:=range g.Specs{i:=sp.(*ast.ImportSpec);path,_:=strconv.Unquote(i.Path.Value);name:=names[path];if (path==root+"/plugins/storage/application"||path==root+"/plugins/codec/record")&&!used[name]&&name!="."&&name!="_"{continue};specs=append(specs,sp)};g.Specs=specs;if len(specs)==0{continue}}
  keep=append(keep,d)
 };f.Decls=keep
 if e:=format.Node(os.Stdout,fs,f);e!=nil{panic(e)}
}
'''
    with tempfile.TemporaryDirectory() as d:
        src=Path(d)/"simplify.go";src.write_text(simplify,encoding="utf-8")
        binary=Path(d)/"simplify";run("go","build","-o",str(binary),str(src))
        for p in paths:
            if not p.endswith(".go") or p.startswith("plugins/storage/"):
                continue
            s=read(p)
            if MODULE+'"' not in s or MODULE+"/plugins/storage/application" not in s:
                continue
            file=Path(d)/"input.go";file.write_text(s,encoding="utf-8")
            print("Simplifying:",p,flush=True)
            changed=subprocess.check_output([str(binary),str(file)],text=True)
            if changed!=s: edits[p]=changed

    print("Updates:\n"+"\n".join(sorted(edits)))
    if "--inspect" in sys.argv:return
    require(not output("git","status","--porcelain"),"Commit local migration changes first")
    for p,s in edits.items():
        dest=ROOT/p;dest.parent.mkdir(parents=True,exist_ok=True);dest.write_text(s,encoding="utf-8")
    run("gofmt","-w",*[p for p in edits if p.endswith(".go")])
    run(sys.executable,"scripts/plugin_catalog.py","--write")
    run("go","test","-count=1","./plugins/storage/preset/...")
    run("go","test","-run","^$","./...")
    run("git","diff","--check")
    run("git","status","--short")
if __name__=="__main__":main()
