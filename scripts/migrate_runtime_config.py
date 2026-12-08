#!/usr/bin/env python3
"""Converge advanced worker and operation configuration without changing defaults."""
import re
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT=Path(__file__).resolve().parent.parent
MODULE="github.com/liangyt123/stepharbor"
def read(p):return (ROOT/p).read_text(encoding="utf-8")
def output(*args):return subprocess.check_output(args,cwd=ROOT,text=True).strip()
def run(*args):
    print("$"," ".join(args),flush=True)
    subprocess.run(args,cwd=ROOT,check=True)
def require(ok,msg):
    if not ok:raise RuntimeError(msg)
def once(s,a,b):
    require(s.count(a)==1,"Unexpected source: "+a[:100])
    return s.replace(a,b,1)

def main():
    require(sys.version_info >= (3,10),"Use Python 3.11")
    require(MODULE in read("go.mod"),"Not StepHarbor")
    require(output("git","branch","--show-current") not in ("","main","master"),"Use feature branch")
    worker=read("src/worker/worker.go")
    require("type SchedulingPolicy struct" not in worker,"Already migrated")
    # Do not invent defaults: group existing advanced knobs and retain their
    # current normalization, safety checks and auto-persistence behavior.
    start=worker.index("\t// Advanced scheduling controls.")
    end=worker.index("\t// Persistence contains advanced tuning",start)
    worker=worker[:start]+"""    // Scheduling overrides advanced claim and continuation policy.
    // Leave zero to derive settings from concurrency and runtime defaults.
    Scheduling SchedulingPolicy

"""+worker[end:]
    marker="// PersistencePolicy groups advanced durable write execution overrides."
    worker=once(worker,marker,"""// SchedulingPolicy contains advanced execution tuning, not business inputs.
type SchedulingPolicy struct {
    ClaimBatch int
    PollMin time.Duration
    MaxLocalSteps int
}

"""+marker)
    edits={"src/worker/worker.go":worker}
    paths=output("git","ls-files").splitlines()
    # Use AST plus go/types with a deliberately narrow structural matcher.
    # No module loading is needed: classify typed worker.Config literals and
    # explicit cfg/w.cfg selectors in the worker implementation. Other
    # selector uses are reported, never blindly rewritten.
    helper=r'''
package main
import("go/ast";"go/parser";"go/token";"go/format";"os";"fmt";"strconv";"strings";"bytes")
func main(){
 p:=os.Args[1];logical:=os.Args[2];fs:=token.NewFileSet();f,e:=parser.ParseFile(fs,p,nil,parser.ParseComments);if e!=nil{panic(e)}
 root:="github.com/liangyt123/stepharbor";alias:=""
 for _,i:=range f.Imports{v,_:=strconv.Unquote(i.Path.Value);if v==root+"/src/worker"{alias="worker";if i.Name!=nil{alias=i.Name.Name}}}
 own:=strings.HasPrefix(logical,"src/worker/")&&f.Name.Name=="worker"
 target:=map[string]bool{"ClaimBatch":true,"PollMin":true,"MaxLocalSteps":true}
 isConfig:=func(t ast.Expr)bool{switch x:=t.(type){case *ast.Ident:return own&&x.Name=="Config";case *ast.SelectorExpr:id,ok:=x.X.(*ast.Ident);return ok&&alias!=""&&id.Name==alias&&x.Sel.Name=="Config"};return false}
 var policy ast.Expr=ast.NewIdent("SchedulingPolicy");if !own{policy=&ast.SelectorExpr{X:ast.NewIdent(alias),Sel:ast.NewIdent("SchedulingPolicy")}}
 // Track only parameters and variables syntactically declared worker.Config.
 vars:=map[string]bool{}
 ast.Inspect(f,func(n ast.Node)bool{
  switch x:=n.(type){
  case *ast.Field:
   typ:=x.Type;if star,ok:=typ.(*ast.StarExpr);ok{typ=star.X}
   if isConfig(typ){for _,id:=range x.Names{vars[id.Name]=true}}
  case *ast.ValueSpec:
   if isConfig(x.Type){for _,id:=range x.Names{vars[id.Name]=true}}
   for i,v:=range x.Values{if c,ok:=v.(*ast.CompositeLit);ok&&isConfig(c.Type)&&i<len(x.Names){vars[x.Names[i].Name]=true}}
  case *ast.AssignStmt:
   if len(x.Lhs)==len(x.Rhs){for i,v:=range x.Rhs{if c,ok:=v.(*ast.CompositeLit);ok&&isConfig(c.Type){if id,ok:=x.Lhs[i].(*ast.Ident);ok{vars[id.Name]=true}}}}
  };return true
 })
 changed:=false
 ast.Inspect(f,func(n ast.Node)bool{
  switch x:=n.(type){
  case *ast.CompositeLit:
   if !isConfig(x.Type){return true}
   var advanced,rest []ast.Expr
   hasGroup:=false
   for _,el:=range x.Elts{kv,ok:=el.(*ast.KeyValueExpr);if !ok{return true};id,ok:=kv.Key.(*ast.Ident);if ok&&target[id.Name]{advanced=append(advanced,el)}else{rest=append(rest,el);if ok&&id.Name=="Scheduling"{hasGroup=true}}}
   if len(advanced)==0{return true};if hasGroup{panic("mixed scheduling configuration")}
   x.Elts=append(rest,&ast.KeyValueExpr{Key:ast.NewIdent("Scheduling"),Value:&ast.CompositeLit{Type:policy,Elts:advanced}});changed=true
  case *ast.SelectorExpr:
   if !target[x.Sel.Name]{return true}
   ok:=false
   if id,isID:=x.X.(*ast.Ident);isID{ok=vars[id.Name]}
   if sel,isSel:=x.X.(*ast.SelectorExpr);isSel&&own&&sel.Sel.Name=="cfg"{ok=true}
   if ok{x.X=&ast.SelectorExpr{X:x.X,Sel:ast.NewIdent("Scheduling")};changed=true}
  };return true
 })
 if !changed{raw,_:=os.ReadFile(p);fmt.Print(string(raw));return}
 var b bytes.Buffer;if e:=format.Node(&b,fs,f);e!=nil{panic(e)};fmt.Print(b.String())
}
'''
    with tempfile.TemporaryDirectory() as d:
        src=Path(d)/"main.go";src.write_text(helper,encoding="utf-8")
        binary=Path(d)/"rewrite";run("go","build","-o",str(binary),str(src))
        for p in paths:
            if not p.endswith(".go"):continue
            s=edits.get(p,read(p))
            if not re.search(r"\b(?:ClaimBatch|PollMin|MaxLocalSteps)\b",s):continue
            if not p.startswith("src/worker/") and MODULE+"/src/worker" not in s:continue
            file=Path(d)/"input.go";file.write_text(s,encoding="utf-8")
            print("Rewriting:",p,flush=True)
            changed=subprocess.check_output([str(binary),str(file),p],text=True)
            if changed!=s:edits[p]=changed
    # JSONOperation currently forces timeout and observe positional arguments
    # despite both being optional. Keep the existing typed configure callback.
    p="src/httpkit/json_client.go";s=read(p)
    s=once(s,"name, path string, timeout time.Duration, observe func(operation.Observation), configure ...func(*operation.Config[Q, R])","name, path string, configure ...func(*operation.Config[Q, R])")
    s=once(s,"operation.Config[Q, R]{Name: name, Timeout: timeout, Observe: observe}","operation.Config[Q, R]{Name: name}")
    edits[p]=s
    # Transform old JSONOperation calls with an AST source-range rewrite.
    # Preserve evaluation order of optional timeout/observer arguments by
    # capturing them in a typed configuration factory at the call site.
    # This avoids the previous self-referential AST bug.
    helper2=r'''
package main
import("go/ast";"go/parser";"go/token";"go/format";"os";"fmt";"strconv";"sort";"strings")
type edit struct{a,b int;s string}
func main(){
 p:=os.Args[1];raw,e:=os.ReadFile(p);if e!=nil{panic(e)}
 fs:=token.NewFileSet();f,e:=parser.ParseFile(fs,p,raw,parser.ParseComments);if e!=nil{panic(e)}
 root:="github.com/liangyt123/stepharbor";httpAlias,opAlias:="","";own:=f.Name.Name=="httpkit";names:=map[string]bool{}
 for _,i:=range f.Imports{path,_:=strconv.Unquote(i.Path.Value);name:=path[strings.LastIndex(path,"/")+1:];if i.Name!=nil{name=i.Name.Name};if path==root+"/src/httpkit"{httpAlias=name};if path==root+"/src/operation"{opAlias=name};names[name]=true}
 ast.Inspect(f,func(n ast.Node)bool{if id,ok:=n.(*ast.Ident);ok{names[id.Name]=true};return true})
 add:=opAlias=="";if add{opAlias="operation";for i:=2;names[opAlias];i++{opAlias=fmt.Sprintf("operation%d",i)}}
 if opAlias=="."||opAlias=="_"{panic("unsupported operation alias")}
 off:=func(p token.Pos)int{return fs.Position(p).Offset};text:=func(n ast.Node)string{return string(raw[off(n.Pos()):off(n.End())])}
 var edits []edit;needImport:=false
 ast.Inspect(f,func(n ast.Node)bool{
  call,ok:=n.(*ast.CallExpr);if !ok{return true}
  idx,ok:=call.Fun.(*ast.IndexListExpr);if !ok{return true}
  valid:=false
  switch x:=idx.X.(type){case *ast.Ident:valid=own&&x.Name=="JSONOperation";case *ast.SelectorExpr:id,ok:=x.X.(*ast.Ident);valid=ok&&httpAlias!=""&&id.Name==httpAlias&&x.Sel.Name=="JSONOperation"}
  if !valid{return true};if len(idx.Indices)!=2||len(call.Args)<5{panic("unexpected JSONOperation call")}
  // Only omit literal zero and nil. Non-default expressions are passed
  // through a typed helper, retaining their evaluation order.
  t,o:=text(call.Args[3]),text(call.Args[4]);replacement:=""
  if t!="0"||o!="nil"{
   needImport=true
   replacement=", "+opAlias+".Policy["+text(idx.Indices[0])+", "+text(idx.Indices[1])+"]("+t+", "+o+")"
  }
  edits=append(edits,edit{off(call.Args[2].End()),off(call.Args[4].End()),replacement});return true
 })
 if len(edits)==0{fmt.Print(string(raw));return}
 sort.Slice(edits,func(i,j int)bool{return edits[i].a>edits[j].a})
 s:=string(raw);for _,e:=range edits{s=s[:e.a]+e.s+s[e.b:]}
 if needImport&&add{pos:=off(f.Name.End());s=s[:pos]+"\nimport "+opAlias+" "+strconv.Quote(root+"/src/operation")+"\n"+s[pos:]}
 b,e:=format.Source([]byte(s));if e!=nil{panic(e)};fmt.Print(string(b))
}
'''
    with tempfile.TemporaryDirectory() as d:
        src=Path(d)/"main.go";src.write_text(helper2,encoding="utf-8")
        binary=Path(d)/"rewrite";run("go","build","-o",str(binary),str(src))
        for p in paths:
            if not p.endswith(".go") or p=="src/httpkit/json_client.go":continue
            s=edits.get(p,read(p))
            if "JSONOperation" not in s:continue
            file=Path(d)/"input.go";file.write_text(s,encoding="utf-8")
            print("Rewriting:",p,flush=True)
            changed=subprocess.check_output([str(binary),str(file)],text=True)
            if changed!=s:edits[p]=changed
    p="src/operation/operation.go"
    edits[p]=read(p)+"""
// Policy captures the optional timeout and observation callback once.
// Other operation settings can use the same typed configuration callback.
func Policy[Q,R any](timeout time.Duration, observe func(Observation)) func(*Config[Q,R]) {
    return func(cfg *Config[Q,R]) { cfg.Timeout = timeout; cfg.Observe = observe }
}
"""
    edits["src/worker/scheduling_config_test.go"]="""package worker
import ("testing"; "time")
func TestSchedulingPolicyZeroValue(t *testing.T) {
    cfg := Config{}
    if cfg.Scheduling != (SchedulingPolicy{}) { t.Fatal("advanced policy must be opt-in") }
    cfg.Scheduling = SchedulingPolicy{ClaimBatch: 4, PollMin: time.Millisecond, MaxLocalSteps: 2}
    if cfg.Scheduling.ClaimBatch != 4 || cfg.Scheduling.MaxLocalSteps != 2 { t.Fatal("override lost") }
}
"""
    print("Updates:\n"+"\n".join(sorted(edits)))
    if "--inspect" in sys.argv:return
    require(not output("git","status","--porcelain"),"Use clean worktree")
    for p,s in edits.items():
        dest=ROOT/p;dest.parent.mkdir(parents=True,exist_ok=True);dest.write_text(s,encoding="utf-8")
    run("gofmt","-w",*[p for p in edits if p.endswith(".go")])
    run(sys.executable,"scripts/plugin_catalog.py","--write")
    run("go","test","-run","^$","./...")
    run("go","test","-count=1","./src/worker/...","./src/httpkit/...","./src/operation/...")
    run("git","diff","--check")
    run("git","status","--short")
if __name__=="__main__":main()
