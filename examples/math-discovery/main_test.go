package main

import (
 "context"
 "testing"
)

func TestVerify(t *testing.T) {
 for _, tc := range []struct{c Candidate; equal,valid bool}{
  {Candidate{[]int64{1,2},[]int64{1,2,0}},true,true},
  {Candidate{[]int64{1},[]int64{2}},false,true},
  {Candidate{[]int64{1001},[]int64{1001}},false,false},
  {Candidate{},false,false},
 }{
  a,b:=verify(tc.c)
  if a!=tc.equal || b!=tc.valid {t.Fatalf("verify(%v) = %v,%v",tc.c,a,b)}
 }
}
func TestEvaluate(t *testing.T) {
 c:=Candidate{[]int64{1},[]int64{1}}
 s,err:=evaluate(context.Background(),State{Candidates:[]Candidate{c,c,{[]int64{1},[]int64{2}},{}},Accepted:99})
 if err!=nil || s.Accepted!=1 || s.Duplicates!=1 || s.Rejected!=1 || s.Invalid!=1 {t.Fatalf("result=%+v err=%v",s,err)}
}

func TestCandidateKey(t *testing.T) {
 a:=Candidate{[]int64{1,2,0},[]int64{3}}
 b:=Candidate{[]int64{3,0},[]int64{1,2}}
 if candidateKey(a)!=candidateKey(b) {t.Fatal("equivalent candidate keys differ")}
}
