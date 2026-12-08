package main

import (
	"context"
	"testing"

	"github.com/liangyt123/stepharbor/src/search"
)

func TestGate(t *testing.T) {
	s := report{Checks: []check{{Name: "vet"}, {Name: "core-tests"}}}
	inputs, err := strategy().Generate(context.Background(), s, 2)
	if err != nil || len(inputs) != 2 {
		t.Fatal(inputs, err)
	}
	rows := []search.Evaluation[input, verdict]{
		{Candidate: inputs[0], Value: verdict{Name: "vet", Passed: true}},
		{Candidate: inputs[1], Value: verdict{Name: "core-tests", Passed: true}},
	}
	for _, tc := range []struct {
		name   string
		status search.Status
		change func([]search.Evaluation[input, verdict])
		want   bool
	}{
		{"success", search.Converged, func(_ []search.Evaluation[input, verdict]) {}, true},
		{"failed command", search.Converged, func(r []search.Evaluation[input, verdict]) { r[1].Value.Passed = false }, false},
		{"failed child", search.Converged, func(r []search.Evaluation[input, verdict]) { r[1].Failed = true }, false},
		{"cancelled child", search.Converged, func(r []search.Evaluation[input, verdict]) { r[1].Cancelled = true }, false},
		{"timeout", search.TimedOut, func(_ []search.Evaluation[input, verdict]) {}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copyRows := append([]search.Evaluation[input, verdict](nil), rows...)
			tc.change(copyRows)
			result, err := strategy().Update(context.Background(), s, copyRows)
			if err != nil {
				t.Fatal(err)
			}
			if got := approved(search.State[report, input]{Data: result, Status: tc.status}); got != tc.want {
				t.Fatalf("gate=%t, want %t", got, tc.want)
			}
		})
	}
	if _, err := strategy().Update(context.Background(), s, rows[:1]); err == nil {
		t.Fatal("incomplete results accepted")
	}
	rows[1].Value.Name = "wrong"
	if _, err := strategy().Update(context.Background(), s, rows); err == nil {
		t.Fatal("wrong result identity accepted")
	}
	if _, ok := commands("unknown"); ok {
		t.Fatal("unknown command accepted")
	}
}
