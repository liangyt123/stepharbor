package main

import "time"

func demoPipeline(regression, outage, transient bool) Pipeline {
	// Declare stage dependencies and the test matrix as ordinary domain data.
	p := Pipeline{
		Revision: "commit-001",
		Deadline: time.Now().UTC().Add(45 * time.Second),
		Stages: []Stage{
			{Name: "unit", Environments: []string{"linux", "windows"}, RetryInfrastructure: true, Cases: []TestCase{
				{ID: "basic", Input: "1", Want: 1},
				{ID: "positive", Input: "2", Want: 2},
				{ID: "negative", Input: "-3", Want: -3},
				{ID: "zero", Input: "0", Want: 0},
			}},
			{Name: "integration", Environments: []string{"linux", "windows"}, Cases: []TestCase{
				{ID: "boundary", Input: "0", Want: 0},
				{ID: "signed", Input: "+42", Want: 42},
			}},
			{Name: "e2e", Environments: []string{"linux", "windows"}, Cases: []TestCase{
				{ID: "release-check", Input: "2026", Want: 2026},
			}},
		},
	}
	if regression {
		p.Stages[0].Cases[0].Want = 9
	}
	if outage {
		p.Stages[0].Cases[1].ID = "unavailable"
	} else if transient {
		p.Stages[0].Cases[1].ID = "transient"
	}
	return p
}
