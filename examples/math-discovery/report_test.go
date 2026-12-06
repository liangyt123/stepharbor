package main

import "testing"

func TestSummarize(t *testing.T) {
	s := State{Round: 2, Seen: map[string]bool{"a": true, "b": true}, History: []RoundResult{{Accepted: 1, Rejected: 1}, {Duplicates: 1, Invalid: 1}}}
	r := summarize(s, "fixture", true, false)
	if r.Model != "fixture" || !r.Offline || r.Feedback || r.Rounds != 2 || r.UniqueCandidates != 2 || r.Total != (RoundResult{Accepted: 1, Rejected: 1, Duplicates: 1, Invalid: 1}) || len(r.History) != 2 {
		t.Fatalf("unexpected report: %+v", r)
	}
}

func TestEmptyReport(t *testing.T) {
	r := summarize(State{}, "fixture", true, true)
	if r.Rounds != 0 || r.UniqueCandidates != 0 || r.Total != (RoundResult{}) {
		t.Fatalf("unexpected empty report: %+v", r)
	}
}
