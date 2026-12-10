package workflow

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type awaitReader struct {
	wake          queue.Wakeup
	ready         atomic.Bool
	calls         atomic.Int64
	subscriptions atomic.Int64
	checked       chan struct{}
	failure       error
}

func (r *awaitReader) SubscribeResult(id string) (<-chan struct{}, func()) {
	r.subscriptions.Add(1)
	return r.wake.SubscribeResult(id)
}
func (r *awaitReader) LoadResult(_ context.Context, _ string, target any, decode func([]byte, any) error) error {
	r.calls.Add(1)
	if r.failure != nil {
		return r.failure
	}
	if r.ready.Load() {
		return decode([]byte("42"), target)
	}
	select {
	case r.checked <- struct{}{}:
	default:
	}
	return queue.ErrResultPending
}
func TestAwaitResultCommitRace(t *testing.T) {
	p, err := inlinePlan(1, true)
	if err != nil {
		t.Fatal(err)
	}
	r := &awaitReader{checked: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		out, err := p.AwaitResult(ctx, r, "job", time.Hour)
		if err == nil && out != 42 {
			err = errors.New("wrong result")
		}
		done <- err
	}()
	select {
	case <-r.checked:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	r.ready.Store(true)
	r.wake.NotifyResult("job")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("missed result wakeup")
	}
	if r.calls.Load() != 2 {
		t.Fatalf("calls=%d", r.calls.Load())
	}
	if r.subscriptions.Load() != 1 {
		t.Fatalf("subscriptions=%d, want 1", r.subscriptions.Load())
	}
}

func TestAwaitResultSubscribesAgainAfterSpuriousHint(t *testing.T) {
	p, err := inlinePlan(1, true)
	if err != nil {
		t.Fatal(err)
	}
	r := &awaitReader{checked: make(chan struct{}, 3)}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		out, err := p.AwaitResult(ctx, r, "job", time.Hour)
		if err == nil && out != 42 {
			err = errors.New("wrong result")
		}
		done <- err
	}()
	select {
	case <-r.checked:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	r.wake.NotifyResult("job")
	for range 2 {
		select {
		case <-r.checked:
		case <-ctx.Done():
			t.Fatal("spurious hint did not trigger a new subscription and result check")
		}
	}
	r.ready.Store(true)
	r.wake.NotifyResult("job")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("missed commit after spurious hint")
	}
	if r.subscriptions.Load() != 2 {
		t.Fatalf("subscriptions=%d, want 2", r.subscriptions.Load())
	}
}

func TestAwaitResultErrorAndPolling(t *testing.T) {
	p, err := inlinePlan(1, true)
	if err != nil {
		t.Fatal(err)
	}
	cause := errors.New("decode failed")
	r := &awaitReader{failure: cause}
	if _, err := p.AwaitResult(context.Background(), r, "job", time.Hour); !errors.Is(err, cause) {
		t.Fatal(err)
	}
	r = &awaitReader{checked: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() { <-r.checked; r.ready.Store(true) }()
	if out, err := p.AwaitResult(ctx, r, "job", time.Millisecond); err != nil || out != 42 {
		t.Fatalf("out=%d err=%v", out, err)
	}
	r = &awaitReader{checked: make(chan struct{}, 1)}
	short, stop := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stop()
	if _, err := p.AwaitResult(short, r, "job", time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
