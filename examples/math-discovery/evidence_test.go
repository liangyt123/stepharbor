package main

import (
	"context"
	"encoding/json"
	"testing"
)

func TestEvidenceReport(t *testing.T) {
	c := Candidate{[]int64{1, 2}, []int64{1, 3}}
	s, err := evaluate(context.Background(), State{Candidates: []Candidate{c, c, {[]int64{2}, []int64{2}}, {}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Evidence) != 4 {
		t.Fatalf("evidence: %+v", s.Evidence)
	}
	first := s.Evidence[0]
	if first.Status != "rejected" || first.Mismatch == nil || *first.Mismatch != (CoefficientMismatch{Degree: 1, Left: 2, Right: 3}) {
		t.Fatalf("mismatch: %+v", first)
	}
	if s.Evidence[1].Status != "duplicate" || s.Evidence[2].Status != "accepted" || s.Evidence[3].Status != "invalid" {
		t.Fatalf("unexpected statuses: %+v", s.Evidence)
	}
	raw, err := json.Marshal(summarize(s, "fixture", true, true))
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err = json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Evidence) != 4 || report.Evidence[0].Candidate == nil {
		t.Fatalf("missing evidence: %+v", report)
	}
}

func TestEvidenceCopiesCandidate(t *testing.T) {
	c := Candidate{[]int64{1}, []int64{2}}
	r := recordEvidence(1, candidateKey(c), c, false)
	c.Left[0] = 7
	if r.Candidate.Left[0] != 1 {
		t.Fatal("evidence aliases input")
	}
}
