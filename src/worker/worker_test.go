package worker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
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
				Concurrency: 2, Poll: time.Millisecond,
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
				}, Scheduling: SchedulingPolicy{ClaimBatch: 2},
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

type nestedStore struct {
	rollingStore
	committed chan string
}

func (s *nestedStore) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.committed <- job.ID
	return nil
}

func (s *nestedStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	out := make([]error, len(items))
	for i, item := range items {
		out[i] = s.Apply(ctx, item.Job, item.Transition)
	}
	return out
}

type nestedContextKey struct{}

// Exercise acknowledged persistence, not just entry to the handler. Each
// worker must either have its own scope or no scope at all.
func TestNestedWorkerPersistence(t *testing.T) {
	for _, mode := range []string{"unmanaged", "shared", "independent", "compute-only"} {
		for _, profile := range []PerformanceProfile{Auto, Latency, Throughput} {
			t.Run(fmt.Sprintf("%s/%s", mode, profile), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				outer := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1, LiveSlots: 4})
				scope, ok := outer.Enter(ctx)
				if !ok {
					t.Fatal("outer scope unavailable")
				}
				defer scope.Leave()
				parent := context.WithValue(scheduler.WithScope(ctx, scope), nestedContextKey{}, "trace")
				var inner *scheduler.Resources
				switch mode {
				case "shared":
					inner = outer
				case "independent":
					inner = scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 2, LiveSlots: 4})
				case "compute-only":
					inner = scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1, LiveSlots: 4, ComputeOnly: true})
				}
				err := scope.Park(scheduler.PhaseOther, func() error {
					store := &nestedStore{committed: make(chan string, 3)}
					failures := make(chan error, 16)
					w, err := New(Config{
						Store: store, Resources: inner, Kind: "demo.*", Version: "v1",
						Concurrency: 3, Performance: profile,
						OnError: func(err error) {
							select {
							case failures <- err:
							default:
							}
						},
						Handler: func(ctx context.Context, _ queue.Job) (queue.Transition, error) {
							current := scheduler.ScopeFrom(ctx)
							managed := mode == "shared" || mode == "independent"
							if current == scope || (current != nil) != managed {
								t.Error("wrong inner CPU scope")
							}
							if ctx.Value(nestedContextKey{}) != "trace" {
								t.Error("caller context values were lost")
							}
							if _, ok := ctx.Deadline(); !ok {
								t.Error("deadline was lost")
							}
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
					seen := make(map[string]bool)
					for len(seen) < 3 {
						select {
						case id := <-store.committed:
							if seen[id] {
								return fmt.Errorf("duplicate commit: %s", id)
							}
							seen[id] = true
						case err := <-failures:
							return err
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if got := outer.Stats(); got.CPUUsed != 1 || got.LiveUsed != 0 || got.DatabaseUsed != 0 {
					t.Fatalf("outer permits corrupted: %+v", got)
				}
				scope.Leave()
				for _, r := range []*scheduler.Resources{outer, inner} {
					if r == nil {
						continue
					}
					if got := r.Stats(); got.CPUUsed != 0 || got.LiveUsed != 0 || got.DatabaseUsed != 0 {
						t.Fatalf("permits leaked: %+v", got)
					}
					for _, phase := range r.Stats().Phases {
						if phase.Current != 0 {
							t.Fatalf("phase leaked: %+v", phase)
						}
					}
				}
			})
		}
	}
}

func TestNestedWorkerCancellationReleasesPermits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	outer := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1})
	inner := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1, LiveSlots: 3})
	scope, ok := outer.Enter(ctx)
	if !ok {
		t.Fatal("outer scope unavailable")
	}
	defer scope.Leave()
	parent := scheduler.WithScope(ctx, scope)
	err := scope.Park(scheduler.PhaseOther, func() error {
		entered := make(chan struct{}, 3)
		store := &nestedStore{committed: make(chan string, 3)}
		w, err := New(Config{
			Store: store, Resources: inner, Kind: "demo.*", Version: "v1", Concurrency: 3,
			Handler: func(ctx context.Context, _ queue.Job) (queue.Transition, error) {
				entered <- struct{}{}
				<-ctx.Done()
				return queue.Transition{}, ctx.Err()
			},
		})
		if err != nil {
			return err
		}
		runCtx, stop := context.WithCancel(parent)
		done := make(chan struct{})
		go func() { defer close(done); w.Run(runCtx) }()
		defer func() { stop(); <-done }()
		select {
		case <-entered:
		case <-ctx.Done():
			return ctx.Err()
		}
		stop()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if len(store.committed) != 0 {
			return fmt.Errorf("cancelled handlers committed results")
		}
		if got := inner.Stats(); got.CPUUsed != 0 || got.LiveUsed != 0 || got.DatabaseUsed != 0 {
			return fmt.Errorf("inner permits leaked: %+v", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if outer.Stats().CPUUsed != 1 {
		t.Fatal("outer CPU permit was not restored")
	}
}

type failureAlertStore struct {
	rollingStore
	failure error
	retries int
	failed  int
}

func (s *failureAlertStore) Fail(_ context.Context, _ queue.Job, _ error) error {
	s.failed++
	return s.failure
}

func (s *failureAlertStore) Retry(_ context.Context, _ queue.Job, _ time.Time, _ error) error {
	s.retries++
	return nil
}

func TestHandlerFailureAlerts(t *testing.T) {
	cause := errors.New("invalid business transition")
	storageErr := errors.New("storage unavailable")
	for _, tc := range []struct {
		name       string
		attempt    int
		storeError error
		wantAlert  error
		wantFailed int
		wantRetry  int
	}{
		{name: "retry", attempt: 1, wantRetry: 1},
		{name: "terminal", attempt: 3, wantAlert: cause, wantFailed: 1},
		{name: "terminal-persist-failure", attempt: 3, storeError: storageErr, wantAlert: storageErr, wantFailed: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &failureAlertStore{failure: tc.storeError}
			var alerts []error
			w, err := New(Config{
				Store: store, Kind: "demo.*", Version: "1",
				Recovery: recovery.Policy{MaxAttempts: 3},
				Handler: func(context.Context, queue.Job) (queue.Transition, error) {
					return queue.Transition{}, cause
				},
				OnError: func(err error) { alerts = append(alerts, err) },
			})
			if err != nil {
				t.Fatal(err)
			}
			w.process(context.Background(), queue.Job{ID: "alert-job", Kind: "demo.step", Version: "1", Attempt: tc.attempt}, nil)
			if store.failed != tc.wantFailed || store.retries != tc.wantRetry {
				t.Fatalf("failed=%d retry=%d", store.failed, store.retries)
			}
			if tc.wantAlert == nil {
				if len(alerts) != 0 {
					t.Fatal(alerts)
				}
			} else if len(alerts) != 1 || !errors.Is(alerts[0], tc.wantAlert) {
				t.Fatalf("alerts=%v want=%v", alerts, tc.wantAlert)
			}
		})
	}
}
