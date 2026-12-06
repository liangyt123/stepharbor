package worker

import (
	"context"
	"sync"
	"testing"
	"time"

	"stepharbor/src/queue"
	"stepharbor/src/scheduler"
)

type rollingStore struct {
	queue.Store
	mu   sync.Mutex
	next int
}

func (s *rollingStore) Claim(_ context.Context, _, _ string, limit int, _ time.Duration) ([]queue.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var jobs []queue.Job
	for len(jobs) < limit && s.next < 3 {
		s.next++
		jobs = append(jobs, queue.Job{ID: string(rune('0' + s.next)), Kind: "demo.step"})
	}
	return jobs, nil
}

func (*rollingStore) Apply(context.Context, queue.Job, queue.Transition) error { return nil }
func (*rollingStore) Renew(context.Context, queue.Job, time.Duration) error    { return nil }

func TestRollingClaims(t *testing.T) {
	for _, shared := range []bool{false, true} {
		name := "local"
		if shared {
			name = "shared"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			slow := make(chan struct{})
			third := make(chan struct{})
			cfg := Config{
				Store: &rollingStore{}, Kind: "demo.*", Version: "v1",
				Concurrency: 2, ClaimBatch: 2, Poll: time.Millisecond,
				Handler: func(ctx context.Context, job queue.Job) (queue.Transition, error) {
					switch job.ID {
					case "1":
						select {
						case <-slow:
						case <-ctx.Done():
						}
					case "3":
						close(third)
					}
					return queue.Transition{Complete: true}, nil
				},
			}
			if shared {
				cfg.Resources = scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 2, LiveSlots: 2})
			}
			w, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { defer close(done); w.Run(ctx) }()
			defer func() {
				cancel()
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Error("worker failed to stop")
				}
			}()
			select {
			case <-third:
			case <-time.After(3 * time.Second):
				t.Fatal("third job blocked by slow first job")
			}
			close(slow)
		})
	}
}

func TestRunDoesNotInheritCallerScope(t *testing.T) {
	resources := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	scope, ok := resources.Enter(ctx)
	if !ok {
		t.Fatal("enter failed")
	}
	defer scope.Leave()
	parent := scheduler.WithScope(ctx, scope)
	err := scope.Park(scheduler.PhaseOther, func() error {
		handled := make(chan bool, 3)
		w, err := New(Config{
			Store: &rollingStore{}, Kind: "demo.*", Version: "v1", Concurrency: 2,
			Handler: func(ctx context.Context, _ queue.Job) (queue.Transition, error) {
				handled <- scheduler.ScopeFrom(ctx) == nil
				return queue.Transition{Complete: true}, nil
			},
		})
		if err != nil {
			return err
		}
		runCtx, stop := context.WithCancel(parent)
		done := make(chan struct{})
		go func() { defer close(done); w.Run(runCtx) }()
		defer func() { stop(); <-done }()
		for range 3 {
			select {
			case independent := <-handled:
				if !independent {
					t.Error("nested worker inherited caller's CPU scope")
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if resources.Stats().CPUUsed != 1 {
		t.Fatal("caller CPU permit not restored")
	}
}
