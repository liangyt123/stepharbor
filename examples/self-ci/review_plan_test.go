package main

import (
	"reflect"
	"testing"
)

func TestReviewPlan(t *testing.T) {
	for _, tc := range []struct {
		paths []string
		want  []string
	}{
		{[]string{"docs/CONSUMER.md", "src/worker/worker_test.go"}, []string{}},
		{[]string{"examples/demo/main.go"}, []string{}},
		{[]string{"src/worker/worker.go"}, []string{"review-architecture", "review-reliability"}},
		{[]string{"plugins/executor/runner.go", ".github/workflows/ci.yml"}, []string{"review-architecture", "review-reliability", "review-security"}},
		{[]string{"go.mod"}, []string{"review-security"}},
	} {
		if got := reviewPlan(tc.paths); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("paths %v: got %v, want %v", tc.paths, got, tc.want)
		}
	}
}

func TestExplicitReviewRoles(t *testing.T) {
	for _, invalid := range []string{"", "all", "unknown", "security,security", "security,"} {
		if _, err := selectedReviewChecks(invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	got, err := selectedReviewChecks("reliability,security")
	if err != nil || !reflect.DeepEqual(got, []check{{Name: "review-reliability"}, {Name: "review-security"}}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
