package workflow

import (
	"context"
	"errors"
	"testing"
)

func TestLinear(t *testing.T) {
	ctx := context.Background()
	identity := func(n int) int { return n }
	add := LinearStep[int]{Name: "add", Run: func(_ context.Context, n int) (int, error) { return n + 1, nil }}
	double := LinearStep[int]{Name: "double", Run: func(_ context.Context, n int) (int, error) { return n * 2, nil }}
	p, err := Linear("linear", "1", identity, add, double)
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
	for _, steps := range [][]LinearStep[int]{nil, {add, add}, {{Name: "missing"}}, {{Name: "invalid name", Run: add.Run}}} {
		if _, err := Linear("linear", "1", identity, steps...); err == nil {
			t.Fatal("invalid linear plan accepted")
		}
	}
	failure := errors.New("step failed")
	p, err = Linear("failure", "1", identity, LinearStep[int]{Name: "run", Run: func(context.Context, int) (int, error) { return 0, failure }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Execute(ctx, p.Start(), StepContext{}, 1); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
