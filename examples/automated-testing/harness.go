// Package autotest demonstrates bounded regression-test orchestration.
package autotest

import (
 "context"
 "errors"
 "fmt"
 "strconv"

 "stepharbor/src/search"
 "stepharbor/src/workflow"
)

type Outcome string
const (
 Pass Outcome = "pass"
 AssertionFailure Outcome = "assertion_failure"
 InfrastructureFailure Outcome = "infrastructure_failure"
)
type TestCase struct { ID, Input string; Want int }
type Attempt struct { Case TestCase; Number int; Result TestResult }
type TestResult struct { ID string; Number int; Outcome Outcome; Detail string }
type Report struct { Cases []TestCase; Results []TestResult; Round int; Done, ReleaseAllowed bool }

// Check is the application-owned, allowlisted test runner. A test assertion
// failure is a successful workflow evaluation with a failing domain outcome.
// A retryable infrastructure result is distinct from a test assertion.
type Check func(context.Context, TestCase, int)(Outcome,string,error)

// ParseCheck is a real deterministic assertion over a tiny demo function.
func ParseCheck(_ context.Context,c TestCase,_ int)(Outcome,string,error){
 got,err:=strconv.Atoi(c.Input)
 if err!=nil{return AssertionFailure,err.Error(),nil}
 if got!=c.Want{return AssertionFailure,fmt.Sprintf("got %d; want %d",got,c.Want),nil}
 return Pass,"matched expected result",nil
}
func Child(check Check)(*workflow.Plan[Attempt,TestResult],error){
 if check==nil{return nil,errors.New("autotest: missing check")}
 return workflow.Build(workflow.Spec[Attempt,TestResult]{
 Name:"test-case",Version:"1",Start:"check",Result:func(a Attempt)TestResult{return a.Result},
 Steps:map[string]workflow.Step[Attempt]{"check":{Run:func(ctx context.Context,_ workflow.StepContext,a Attempt)(workflow.Outcome[Attempt],error){
  var zero workflow.Outcome[Attempt]
  if a.Case.ID==""||a.Number<1||a.Number>2{return zero,errors.New("autotest: invalid attempt")}
  status,detail,err:=check(ctx,a.Case,a.Number);if err!=nil{return zero,err}
  switch status{case Pass,AssertionFailure,InfrastructureFailure:default:return zero,errors.New("autotest: invalid outcome")}
  if len(detail)>4096{return zero,errors.New("autotest: detail too large")}
  a.Result=TestResult{a.Case.ID,a.Number,status,detail}
  return workflow.Complete(a),nil
 }}},
 })
}
func Strategy()search.Strategy[Report,Attempt,TestResult]{
 return search.Strategy[Report,Attempt,TestResult]{
 Generate:func(_ context.Context,r Report,limit int)([]Attempt,error){
  if len(r.Cases)<1||len(r.Cases)>64||r.Round<0||r.Round>1{return nil,errors.New("autotest: invalid suite")}
  seen:=map[string]bool{}
  out:=[]Attempt{}
  for _,c:=range r.Cases{
   if c.ID==""||seen[c.ID]{return nil,errors.New("autotest: duplicate or empty case ID")};seen[c.ID]=true
   if r.Round==0{out=append(out,Attempt{Case:c,Number:1});continue}
   for _,v:=range r.Results{if v.ID==c.ID&&v.Number==1&&v.Outcome==InfrastructureFailure{out=append(out,Attempt{Case:c,Number:2})}}
  }
  if len(out)>limit{return nil,errors.New("autotest: full round exceeds budget")}
  return out,nil
 },
 Update:func(_ context.Context,r Report,rows []search.Evaluation[Attempt,TestResult])(Report,error){
  for _,row:=range rows{
   a:=row.Candidate
   v:=row.Value
   if row.Failed||row.Cancelled{v=TestResult{a.Case.ID,a.Number,InfrastructureFailure,"workflow did not complete"}}
   if v.ID!=a.Case.ID||v.Number!=a.Number{return r,errors.New("autotest: receipt mismatch")}
   r.Results=append(r.Results,v)
  }
  r.Round++
  latest:=map[string]TestResult{}
  for _,v:=range r.Results{latest[v.ID]=v}
  r.Done=true;r.ReleaseAllowed=true
  for _,c:=range r.Cases{
   v,ok:=latest[c.ID]
   if !ok||v.Outcome!=Pass{r.ReleaseAllowed=false}
   if ok&&v.Outcome==InfrastructureFailure&&v.Number==1{r.Done=false}
  }
  if !r.Done{r.ReleaseAllowed=false}
  return r,nil
 },
 Stop:func(r Report)bool{return r.Done},
 }
}
