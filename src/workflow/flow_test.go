package workflow

import (
	"context"
	"errors"
	"testing"
)

func TestFlowTransform(t *testing.T) {
	ctx := context.Background()
	identity := func(n int) int { return n }
	add := Transform("add", func(_ context.Context, n int) (int, error) { return n + 1, nil })
	double := Transform("double", func(_ context.Context, n int) (int, error) { return n * 2, nil })
	p, err := Flow("linear", "1", identity, add, double)
	if err != nil {
		t.Fatal(err)
	}
	a, err := p.Execute(ctx, p.Start(), StepContext{}, 20)
	if err != nil || a.State != 21 || a.Next != "double" || a.Complete {
		t.Fatal(a, err)
	}
	b, err := p.Execute(ctx, a.Next, StepContext{}, a.State)
	if err != nil || !b.Complete || p.Result(b.State) != 42 {
		t.Fatal(b, err)
	}
	for _, steps := range [][]Stage[int]{nil, {add, add}, {Transform[int]("missing", nil)}, {Transform("invalid name", func(_ context.Context, n int) (int, error) { return n, nil })}} {
		if _, err := Flow("linear", "1", identity, steps...); err == nil {
			t.Fatal("invalid flow accepted")
		}
	}
	failure := errors.New("step failed")
	p, err = Flow("failure", "1", identity, Transform("run", func(context.Context, int) (int, error) { return 0, failure }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Execute(ctx, p.Start(), StepContext{}, 1); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
