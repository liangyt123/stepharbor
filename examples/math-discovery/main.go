package main

import (
 "bytes"
 "context"
 "encoding/json"
 "flag"
 "fmt"
 "io"
 "log"
 "net/http"
 "strings"
 "time"

 "stepharbor"
 "stepharbor/src/workflow"
)

// Candidate represents two integer polynomials, coefficients in ascending degree.
type Candidate struct {
 Left []int64
 Right []int64
}
type State struct {
 Candidates []Candidate
 Accepted int
 Rejected int
 Duplicates int
 Invalid int
}

func verify(c Candidate) (bool, bool) {
 if len(c.Left)==0 || len(c.Right)==0 || len(c.Left)>9 || len(c.Right)>9 { return false,false }
 for _, side := range [][]int64{c.Left,c.Right} {
  for _, v := range side { if v < -1000 || v > 1000 { return false,false } }
 }
 for i:=0;i<9;i++ {
  var a,b int64
  if i<len(c.Left) { a=c.Left[i] }
  if i<len(c.Right) { b=c.Right[i] }
  if a!=b { return false,true }
 }
 return true,true
}

// candidateKey normalizes trailing zero coefficients and symmetric equality.
func candidateKey(c Candidate) string {
 normalize:=func(a []int64) string {
  for len(a)>1 && a[len(a)-1]==0 { a=a[:len(a)-1] }
  raw,_:=json.Marshal(a)
  return string(raw)
 }
 a,b:=normalize(c.Left),normalize(c.Right)
 if a>b { a,b=b,a }
 return a+"="+b
}

func evaluate(_ context.Context, s State) (State,error) {
 seen:=map[string]bool{}
 s.Accepted,s.Rejected,s.Duplicates,s.Invalid=0,0,0,0
 for _, c:=range s.Candidates {
  equal,valid:=verify(c)
  if !valid { s.Invalid++; continue }
  key:=candidateKey(c)
  if seen[key] { s.Duplicates++; continue }
  seen[key]=true
  if equal { s.Accepted++ } else { s.Rejected++ }
 }
 return s,nil
}

func generate(ctx context.Context, model string) (State,error) {
 request:=map[string]any{"model":model,"stream":false,"format":"json","options":map[string]any{"num_ctx":2048,"num_predict":1024},"prompt":"Return a JSON object with Candidates, an array of at most 8 pairs of integer polynomial coefficient arrays Left and Right in ascending degree. Use degree at most 8 and coefficients between -1000 and 1000. Include both equal and unequal examples. No code."}
 raw,err:=json.Marshal(request);if err!=nil{return State{},err}
 req,err:=http.NewRequestWithContext(ctx,http.MethodPost,"http://127.0.0.1:11434/api/generate",bytes.NewReader(raw));if err!=nil{return State{},err}
 req.Header.Set("Content-Type","application/json")
 client:=&http.Client{Timeout:90*time.Second,CheckRedirect:func(*http.Request,[]*http.Request)error{return http.ErrUseLastResponse}}
 res,err:=client.Do(req);if err!=nil{return State{},err};defer res.Body.Close()
 if res.StatusCode!=200{return State{},fmt.Errorf("ollama status %d",res.StatusCode)}
 var response struct{Response string}
 if err=json.NewDecoder(io.LimitReader(res.Body,1<<20)).Decode(&response);err!=nil{return State{},err}
 var payload struct { Candidates []Candidate }
 d:=json.NewDecoder(strings.NewReader(response.Response));d.DisallowUnknownFields()
 if err=d.Decode(&payload);err!=nil{return State{},err}
 if err=d.Decode(new(any));err!=io.EOF{return State{},fmt.Errorf("unexpected trailing JSON")}
 if len(payload.Candidates)==0 || len(payload.Candidates)>8{return State{},fmt.Errorf("candidate count must be 1–8")}
 return State{Candidates:payload.Candidates},nil
}

func run() error {
 model:=flag.String("model","phi4-mini-reasoning","local Ollama model")
 db:=flag.String("db","math-discovery.db","SQLite checkpoint database")
 id:=flag.String("id","math-demo-001","durable workflow ID; use a new ID for a new run")
 offline:=flag.Bool("offline",false,"use deterministic fixture without Ollama")
 flag.Parse()
 ctx,cancel:=context.WithTimeout(context.Background(),2*time.Minute);defer cancel()
 plan,err:=workflow.Flow("math-discovery","1",func(s State)State{return s},
  workflow.Transform("generate",func(ctx context.Context,s State)(State,error){
   if *offline{return State{Candidates:[]Candidate{{[]int64{1,2},[]int64{1,2,0}},{[]int64{1},[]int64{2}}}},nil}
   return generate(ctx,*model)
  }),
  workflow.Transform("verify",evaluate),
 )
 if err!=nil{return err}
 result,err:=stepharbor.RunFlow(ctx,stepharbor.Config{Storage:stepharbor.SQLite(*db)},plan,*id,State{})
 if err!=nil{return err}
 return json.NewEncoder(log.Writer()).Encode(result)
}
func main(){if err:=run();err!=nil{log.Fatal(err)}}
