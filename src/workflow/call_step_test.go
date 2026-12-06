package workflow

import (
	"context"
	"errors"
	"testing"
)

func TestCallStep(t *testing.T) {
	failed := errors.New("call failed")
	invalid := errors.New("invalid call")
	next := []string{"next"}
	call := func(_ context.Context, q int) (int, error) {
		if q < 0 {
			return 0, failed
		}
		return q * 2, nil
	}
	project := func(s int) int { return s }
	applied := 0
	apply := func(s, r int) (Outcome[int], error) {
		applied++
		return Continue(s + r), nil
	}
	step := CallStep(next, call, project, apply, invalid)
	next[0] = "changed"
	if step.Next[0] != "next" {
		t.Fatal("step retained caller-owned edges")
	}
	out, err := step.Run(context.Background(), StepContext{}, 3)
	if err != nil || out.State != 9 || applied != 1 {
		t.Fatalf("out=%v err=%v applied=%d", out, err, applied)
	}
	if _, err := step.Run(context.Background(), StepContext{}, -1); !errors.Is(err, failed) || applied != 1 {
		t.Fatalf("err=%v applied=%d", err, applied)
	}
	bad := CallStep(nil, call, project, nil, invalid)
	if _, err := bad.Run(context.Background(), StepContext{}, 3); !errors.Is(err, invalid) {
		t.Fatalf("err=%v", err)
	}
}
