package main

import "testing"

func TestResearchAxiomReceipt(t *testing.T) {
	for _, tc := range []struct {
		output string
		ok     bool
	}{
		{"'research_goal' does not depend on any axioms\n", true},
		{"'research_goal' depends on axioms: [propext, Classical.choice, Quot.sound]\n", true},
		{"'research_goal' depends on axioms: [sorryAx]\n", false},
		{"'research_goal' depends on axioms: [custom]\n", false},
		{"", false},
	} {
		if err := checkResearchAxioms(tc.output); (err == nil) != tc.ok {
			t.Fatalf("output=%q err=%v", tc.output, err)
		}
	}
}
