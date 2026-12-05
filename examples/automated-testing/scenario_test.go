package autotest

import(
 "context"
 "testing"
 "time"

 "stepharbor/examples/internal/exampletest"
 "stepharbor/src/queue"
 "stepharbor/src/search"
 "stepharbor/src/workflow"
)

func TestAutomatedTestingScenario(t *testing.T){
 for _,backend:=range []string{"sqlite","postgres","mysql","redis"}{t.Run(backend,func(t *testing.T){
  ctx,cancel:=context.WithTimeout(context.Background(),time.Minute);defer cancel()
  f:=exampletest.Open(t,ctx,backend,"automated_tests")
  check:=func(ctx context.Context,c TestCase,n int)(Outcome,string,error){
   if c.ID=="transient"&&n==1{return InfrastructureFailure,"simulated unavailable test service",nil}
   if c.ID=="unavailable"{return InfrastructureFailure,"simulated persistent outage",nil}
   return ParseCheck(ctx,c,n)
  }
  build:=func()(*workflow.Plan[search.State[Report,Attempt],search.State[Report,Attempt]],*workflow.Plan[Attempt,TestResult]){
   child,err:=Child(check);exampletest.Must(t,err)
   p,err:=search.Build("suite","1",search.Limits{MaxRounds:2,MaxPerRound:8,MaxCandidates:16,RoundTimeout:20*time.Second},Strategy(),child,f.Join);exampletest.Must(t,err)
   return p,child
  }
  suite:=Report{Cases:[]TestCase{{"normal","42",42},{"regression","9",10},{"transient","7",7},{"unavailable","1",1}}}
  p,child:=build()
  exampletest.Submit(t,ctx,f.Base,p,"suite",search.State[Report,Attempt]{Data:suite})
  jobs,err:=f.Base.Claim(ctx,"suite.*","1",1,time.Minute);exampletest.Must(t,err);if len(jobs)!=1{t.Fatal(jobs)}
  h,err:=p.Handler(f.Base);exampletest.Must(t,err)
  tr,err:=h(ctx,jobs[0]);exampletest.Must(t,err)
  exampletest.Must(t,f.Base.Apply(ctx,jobs[0],tr))
  // Recreate plans after the first fan-out; no in-memory coordinator state.
  p,child=build()
  pw,err:=p.NewWorker(f.Base,f.Base,exampletest.Config(t,2));exampletest.Must(t,err)
  cw,err:=child.NewWorker(f.Child,f.Base,exampletest.Config(t,4));exampletest.Must(t,err)
  stop:=exampletest.Start(t,ctx,pw,cw);defer stop()
  r:=exampletest.Await(t,ctx,f.Base,p,"suite")
  if r.Status!=search.Converged||r.Round!=2||r.Issued!=6||!r.Data.Done||r.Data.ReleaseAllowed||len(r.Data.Results)!=6{t.Fatal(r)}
  counts:=map[string]int{};last:=map[string]Outcome{}
  for _,v:=range r.Data.Results{counts[v.ID]++;last[v.ID]=v.Outcome}
  if counts["normal"]!=1||counts["regression"]!=1||counts["transient"]!=2||counts["unavailable"]!=2||last["normal"]!=Pass||last["regression"]!=AssertionFailure||last["transient"]!=Pass||last["unavailable"]!=InfrastructureFailure{t.Fatal(counts,last)}
  exampletest.Submit(t,ctx,f.Base,p,"green",search.State[Report,Attempt]{Data:Report{Cases:[]TestCase{{"ok","8",8}}}})
  green:=exampletest.Await(t,ctx,f.Base,p,"green")
  if green.Status!=search.Converged||green.Round!=1||green.Issued!=1||!green.Data.ReleaseAllowed{t.Fatal(green)}
  t.Logf("SCENARIO_REPORT scenario=automated-testing backend=%s cases=4 attempts=%d rounds=%d release_allowed=%t green_suite=%t",backend,r.Issued,r.Round,r.Data.ReleaseAllowed,green.Data.ReleaseAllowed)
 })}
}
