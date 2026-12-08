package middleware

import (
	"context"
	"errors"
	"testing"

	"github.com/liangyt123/stepharbor/src/queue"
)

func TestLimitContract(t *testing.T) {
	if _, err := Limit(0); err == nil {
		t.Fatal("invalid capacity accepted")
	}
	limit, err := Limit(1)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	job := queue.Job{}
	sentinel := errors.New("handler failed")
	var rejected error
	inner := limit(func(context.Context, queue.Job) (queue.Transition, error) {
		t.Error("busy admission executed handler")
		return queue.Transition{}, nil
	})
	outer := limit(func(ctx context.Context, job queue.Job) (queue.Transition, error) {
		_, rejected = inner(ctx, job)
		return queue.Transition{}, sentinel
	})
	if _, err := outer(ctx, job); !errors.Is(err, sentinel) || !errors.Is(rejected, ErrBusy) {
		t.Fatalf("outer=%v inner=%v", err, rejected)
	}
	next := limit(func(context.Context, queue.Job) (queue.Transition, error) {
		return queue.Transition{Complete: true}, nil
	})
	out, err := next(ctx, job)
	if err != nil || !out.Complete {
		t.Fatalf("permit leaked: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := next(cancelled, job); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestObserveContract(t *testing.T) {
	sentinel := errors.New("handler failed")
	var observed Observation
	handler := Observe(func(o Observation) { observed = o })(func(context.Context, queue.Job) (queue.Transition, error) {
		return queue.Transition{}, sentinel
	})
	_, err := handler(context.Background(), queue.Job{Kind: "task.run", Attempt: 2})
	if !errors.Is(err, sentinel) || !errors.Is(observed.Err, sentinel) || observed.Kind != "task.run" || observed.Attempt != 2 || observed.Duration < 0 {
		t.Fatalf("error=%v observation=%+v", err, observed)
	}
}
