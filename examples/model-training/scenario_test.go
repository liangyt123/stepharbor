// Model training demonstrates remote, long-running jobs and weighted
// admission using a trusted deterministic simulator, not a GPU runtime.
package training

import(
 "bytes"
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "sync"
 "testing"
 "time"

 "stepharbor/examples/internal/exampletest"
 "stepharbor/src/artifact"
 "stepharbor/src/queue"
 "stepharbor/src/resource"
 "stepharbor/src/workflow"
)
type config struct{ID string;Memory int64;Rate int}
type receipt struct{ID string;Loss int;Output artifact.Ref}
type trainingState struct{Config config;Result receipt;Status string}
type request struct{Job,Key string;Config config}
type provider struct{requests map[string]request}
func(p *provider)submit(_ context.Context,info workflow.StepContext,s trainingState,key string)error{
 req:=request{info.JobID,key,s.Config}
 if old,ok:=p.requests[key];ok&&old!=req{return errors.New("conflicting training submission")}
 p.requests[key]=req
 return nil
}
func plan(p *provider)(*workflow.Plan[trainingState,trainingState],error){
 return workflow.Build(workflow.Spec[trainingState,trainingState]{Name:"training",Version:"1",Start:"train",Result:func(s trainingState)trainingState{return s},Steps:map[string]workflow.Step[trainingState]{
 "train":{Async:&workflow.Async[trainingState]{
 Timeout:time.Minute,Start:p.submit,
 OnEvent:func(_ context.Context,_ workflow.StepContext,s trainingState,payload []byte)(workflow.Outcome[trainingState],error){
  if err:=json.Unmarshal(payload,&s.Result);err!=nil{return workflow.Outcome[trainingState]{},err}
  if s.Result.ID!=s.Config.ID||s.Result.Output.Validate()!=nil{return workflow.Outcome[trainingState]{},errors.New("invalid training receipt")}
  s.Status="completed";return workflow.Complete(s),nil
 },
 OnTimeout:func(_ context.Context,_ workflow.StepContext,s trainingState)(workflow.Outcome[trainingState],error){s.Status="timeout";return workflow.Complete(s),nil},
 }},
 }})
}
func TestModelTrainingScenario(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 f:=exampletest.Open(t,ctx,"sqlite","model_training")
 remote:=&provider{requests:map[string]request{}}
 p,err:=plan(remote);exampletest.Must(t,err)
 blobs,err:=artifact.NewFilesystem(t.TempDir(),1<<20);exampletest.Must(t,err)
 // This budget estimates concurrent GPU memory, not actual GPU allocation.
 const gib=int64(1<<30)
 capacity,err:=resource.NewBudget(8*gib);exampletest.Must(t,err)
 configs:=[]config{{"a",4*gib,1},{"b",4*gib,2},{"c",4*gib,3},{"d",4*gib,4}}
 for _,v:=range configs{exampletest.Submit(t,ctx,f.Base,p,v.ID,trainingState{Config:v})}
 h,err:=p.Handler(f.Base);exampletest.Must(t,err)
 // Drive submissions one at a time and persist all four waits before
 // completing any of them. Recreate the worker plan afterwards.
 for range configs{
  jobs,err:=f.Base.Claim(ctx,"training.*","1",1,time.Minute);exampletest.Must(t,err);if len(jobs)!=1{t.Fatal(jobs)}
  a,err:=h(ctx,jobs[0]);exampletest.Must(t,err)
  b,err:=h(ctx,jobs[0]);exampletest.Must(t,err)
  if a.Wait==nil||b.Wait==nil||a.Wait.Key!=b.Wait.Key{t.Fatal("unstable submission key")}
  exampletest.Must(t,f.Base.Apply(ctx,jobs[0],a))
 }
 if len(remote.requests)!=len(configs){t.Fatal("duplicate submission",len(remote.requests))}
 if jobs,err:=f.Base.Claim(ctx,"training.*","1",1,time.Minute);len(jobs)!=0||(err!=nil&&!errors.Is(err,queue.ErrNoJobs)){t.Fatal("remote work should be waiting",jobs,err)}
 p,err=plan(remote);exampletest.Must(t,err)
 // Simulated remote jobs compete for estimated memory. Hold the first two
 // permits until both have arrived, making overlap deterministic.
 acquired:=make(chan struct{},len(configs))
 release:=make(chan struct{})
 var wg sync.WaitGroup
 errs:=make(chan error,len(configs))
 for _,req:=range remote.requests{wg.Add(1);go func(req request){
  defer wg.Done()
  err:=func()error{
   free,err:=capacity.Acquire(ctx,req.Config.Memory);if err!=nil{return err};defer free()
   acquired<-struct{}{}
   select{case <-release:case <-ctx.Done():return ctx.Err()}
   payload:=[]byte(fmt.Sprintf("simulated checkpoint %s",req.Config.ID))
   ref,err:=blobs.Put(ctx,bytes.NewReader(payload),"application/octet-stream");if err!=nil{return err}
   out:=receipt{ID:req.Config.ID,Loss:(req.Config.Rate-3)*(req.Config.Rate-3),Output:ref}
   event,err:=json.Marshal(out);if err!=nil{return err}
   for range 2{if err:=f.Base.Transact(ctx,func(tx queue.Transaction)error{return f.Base.EmitEvent(ctx,tx,req.Job,req.Key,event)});err!=nil{return err}}
   return nil
  }()
  errs<-err
 }(req)}
 defer wg.Wait()
 for range 2{select{case <-acquired:case <-ctx.Done():t.Fatal(ctx.Err())}}
 used,limit:=capacity.Stats()
 if used!=8*gib||limit!=8*gib{close(release);t.Fatal("weighted capacity",used,limit)}
 select{case <-acquired:close(release);t.Fatal("third job exceeded capacity");default:}
 close(release)
 wg.Wait()
 for range configs{exampletest.Must(t,<-errs)}
 if used,_:=capacity.Stats();used!=0{t.Fatal("resource permit leaked")}
 w,err:=p.NewWorker(f.Base,f.Base,exampletest.Config(t,1));exampletest.Must(t,err)
 stop:=exampletest.Start(t,ctx,w);defer stop()
 best:=""
 bestLoss:=100
 for _,v:=range configs{
  got:=exampletest.Await(t,ctx,f.Base,p,v.ID)
  if got.Status!="completed"||got.Result.ID!=v.ID{t.Fatal(got)}
  r,err:=blobs.Open(ctx,got.Result.Output);exampletest.Must(t,err);r.Close()
  if got.Result.Loss<bestLoss{best,bestLoss=v.ID,got.Result.Loss}
 }
 if best!="c"||bestLoss!=0{t.Fatal(best,bestLoss)}
 t.Logf("SCENARIO_REPORT scenario=model-training jobs=%d submissions=%d peak_estimated_gib=8 best=%s",len(configs),len(remote.requests),best)
}
