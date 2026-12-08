package workflow

import (
	"context"
	"errors"
	"testing"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestFlowTransform(t *testing.T) {
	ctx := context.Background()
	identity := func(n int) int { return n }
	add := Transform("add", func(_ context.Context, n int) (int, error) { return n + 1, nil })
	double := Transform("double", func(_ context.Context, n int) (int, error) { return n * 2, nil })
	p, err := Flow(recordcodec.RecordOptions{}, "linear", "1", identity, add, double)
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
		if _, err := Flow(recordcodec.RecordOptions{}, "linear", "1", identity, steps...); err == nil {
			t.Fatal("invalid flow accepted")
		}
	}
	failure := errors.New("step failed")
	p, err = Flow(recordcodec.RecordOptions{}, "failure", "1", identity, Transform("run", func(context.Context, int) (int, error) { return 0, failure }))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Execute(ctx, p.Start(), StepContext{}, 1); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

func TestDirectRun(t *testing.T) {
	ctx := context.Background()
	identity := func(n int) int { return n }
	p, err := Flow(recordcodec.RecordOptions{}, "direct", "1", identity, Transform("add", func(_ context.Context, n int) (int, error) { return n + 1, nil }), Transform("double", func(_ context.Context, n int) (int, error) { return n * 2, nil }))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := p.Run(ctx, 20); err != nil || got != 42 {
		t.Fatal(got, err)
	}
	if _, err := p.Run(ctx, 20, WithMaxSteps(1)); err == nil {
		t.Fatal("step limit ignored")
	}
	if _, err := p.Run(ctx, 20, WithMaxSteps(0)); err == nil {
		t.Fatal("invalid limit accepted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := p.Run(cancelled, 20); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	calls := 0
	effect := func(queue.Transaction) error { calls++; return nil }
	for _, out := range []Outcome[int]{Wait(1, "callback", time.Now().Add(time.Second)), Complete(1, EffectOption(effect)), {Complete: true, Spawn: &queue.Spawn{}}, {Complete: true, BatchEffect: true}} {
		p, err := Flow(recordcodec.RecordOptions{}, "unsupported", "1", identity, Do("run", func(context.Context, int) (Outcome[int], error) { return out, nil }))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = p.Run(ctx, 1); err == nil {
			t.Fatal("queued outcome accepted")
		}
	}
	if calls != 0 {
		t.Fatal("transaction effect ran")
	}
	p, err = Flow(recordcodec.RecordOptions{}, "async", "1", identity, Transform("before", func(_ context.Context, n int) (int, error) { calls++; return n, nil }), Await("wait", Async[int]{
		Start:     func(context.Context, StepContext, int, string) error { calls++; return nil },
		OnEvent:   func(context.Context, StepContext, int, []byte) (Outcome[int], error) { return Complete(1), nil },
		OnTimeout: func(context.Context, StepContext, int) (Outcome[int], error) { return Complete(0), nil },
		Timeout:   time.Second,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.Run(ctx, 1); err == nil || calls != 0 {
		t.Fatal("async preflight", calls, err)
	}
}
