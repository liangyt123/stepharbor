package main

import (
	"context"
	"reflect"
	"testing"
)

func TestDecide(t *testing.T) {
	old := Candidate{[]int64{1}, []int64{1}}
	newCandidate := Candidate{[]int64{2}, []int64{3}}
	s := State{
		Candidates: []Candidate{old, {}, newCandidate, newCandidate},
		Seen:       map[string]bool{candidateKey(old): true},
	}
	got, err := decide(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	want := []Decision{{Index: 2, Priority: 2}, {Index: 3, Priority: 2}, {Index: 0, Priority: 1}, {Index: 1, Priority: 0}}
	if !reflect.DeepEqual(got.Decisions, want) {
		t.Fatalf("got %+v want %+v", got.Decisions, want)
	}
	if len(got.DecisionHistory) != 1 || !reflect.DeepEqual(got.DecisionHistory[0], want) {
		t.Fatal("missing decision history")
	}
	if !reflect.DeepEqual(got.Candidates, s.Candidates) {
		t.Fatal("decision changed candidates")
	}
	got.Decisions[0].Priority = 99
	if got.DecisionHistory[0][0].Priority != 2 {
		t.Fatal("decision history aliases current results")
	}
}

func TestDecideEmpty(t *testing.T) {
	got, err := decide(context.Background(), State{})
	if err != nil || len(got.Decisions) != 0 || len(got.DecisionHistory) != 1 {
		t.Fatalf("unexpected result: %+v %v", got, err)
	}
}
