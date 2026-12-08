package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
)

func TestGreetingBranches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	plan, err := buildPlan()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, input, want string
	}{
		{"greet", " StepHarbor ", "Hello, StepHarbor!"},
		{"default", " ", "Hello, world!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := stepharbor.RunFlow(ctx, stepharbor.Config{Storage: stepharbor.SQLite(filepath.Join(t.TempDir(), "app.db"))}, plan, tc.name, state{Text: tc.input})
			if err != nil || got != tc.want {
				t.Fatalf("got=%q want=%q err=%v", got, tc.want, err)
			}
		})
	}
}
