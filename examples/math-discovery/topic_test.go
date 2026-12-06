package main

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestTopicPowerCheck(t *testing.T) {
	for _, e := range []struct {
		input PowerExperiment
		equal bool
	}{
		{PowerExperiment{3, 4, 5, 2}, true},
		{PowerExperiment{3, 4, 5, 3}, false},
	} {
		got, err := checkPower(e.input)
		if err != nil || got.Equal != e.equal {
			t.Fatalf("check=%+v err=%v", got, err)
		}
	}
	if _, err := checkPower(PowerExperiment{1, 2, 3, 33}); err == nil {
		t.Fatal("unbounded exponent accepted")
	}
}

func TestTopicDAGAndResume(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := filepath.Join(t.TempDir(), "topic.db")
	run := func(resume bool) (TopicReport, error) {
		return executeTopic(ctx, db, "fermat", "fixture", "Fermat's Last Theorem", 2, true, resume)
	}
	first, err := run(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Nodes) != 10 || first.ProofStatus != "unverified" || first.Nodes[5].DependsOn[0] != "r01-review" {
		t.Fatalf("unexpected report: %+v", first)
	}
	restored, err := run(true)
	if err != nil || !reflect.DeepEqual(first, restored) {
		t.Fatalf("resume mismatch: %v", err)
	}
}
