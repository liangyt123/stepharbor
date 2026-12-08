package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
)

type faultStore struct {
	queue.Store
	renewErr, applyErr, retryErr, failErr error
	applies, retries, failures            int
}

func (s *faultStore) Renew(context.Context, queue.Job, time.Duration) error {
	return s.renewErr
}

func (s *faultStore) Apply(context.Context, queue.Job, queue.Transition) error {
	s.applies++
	return s.applyErr
}

func (s *faultStore) Retry(context.Context, queue.Job, time.Time, error) error {
	s.retries++
	return s.retryErr
}

func (s *faultStore) Fail(context.Context, queue.Job, error) error {
	s.failures++
	return s.failErr
}

func TestLostLeaseDiscardsHandlerOutcome(t *testing.T) {
	store := &faultStore{renewErr: queue.ErrLeaseLost}
	var alerts []error
	w, err := New(Config{
		Store: store, Kind: "demo", Version: "1", Lease: 300 * time.Millisecond, Timeout: 3 * time.Second,
		Handler: func(ctx context.Context, _ queue.Job) (queue.Transition, error) {
			<-ctx.Done()
			return queue.Transition{Complete: true}, nil
		},
		OnError: func(err error) { alerts = append(alerts, err) },
	})
	if err != nil {
		t.Fatal(err)
	}
	w.process(context.Background(), queue.Job{ID: "lost", Kind: "demo", Version: "1", Attempt: 1, Fence: 1}, nil)
	if store.applies != 0 || store.retries != 0 || store.failures != 0 {
		t.Fatalf("lost lease attempted persistence: %+v", store)
	}
	if len(alerts) != 1 || !errors.Is(alerts[0], queue.ErrLeaseLost) {
		t.Fatalf("alerts=%v", alerts)
	}
}

func TestPersistenceFailureDoesNotInventSuccessOrRetry(t *testing.T) {
	cause := errors.New("handler failed")
	unavailable := errors.New("storage unavailable")
	for _, tc := range []struct {
		name                       string
		attempt                    int
		handlerErr                 error
		store                      faultStore
		want                       error
		applies, retries, failures int
	}{
		{name: "apply unavailable", attempt: 1, store: faultStore{applyErr: unavailable}, want: unavailable, applies: 1},
		{name: "stale fence", attempt: 1, store: faultStore{applyErr: queue.ErrLeaseLost}, want: queue.ErrLeaseLost, applies: 1},
		{name: "retry unavailable", attempt: 1, handlerErr: cause, store: faultStore{retryErr: unavailable}, want: unavailable, retries: 1},
		{name: "failure unavailable", attempt: 3, handlerErr: cause, store: faultStore{failErr: unavailable}, want: unavailable, failures: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &tc.store
			var alerts []error
			w, err := New(Config{
				Store: store, Kind: "demo", Version: "1", Recovery: recovery.Policy{MaxAttempts: 3},
				Handler: func(context.Context, queue.Job) (queue.Transition, error) {
					return queue.Transition{Complete: true}, tc.handlerErr
				},
				OnError: func(err error) { alerts = append(alerts, err) },
			})
			if err != nil {
				t.Fatal(err)
			}
			w.process(context.Background(), queue.Job{ID: "fault", Kind: "demo", Version: "1", Attempt: tc.attempt, Fence: 1}, nil)
			if store.applies != tc.applies || store.retries != tc.retries || store.failures != tc.failures {
				t.Fatalf("unexpected writes: apply=%d retry=%d fail=%d", store.applies, store.retries, store.failures)
			}
			if len(alerts) != 1 || !errors.Is(alerts[0], tc.want) {
				t.Fatalf("alerts=%v want=%v", alerts, tc.want)
			}
		})
	}
}
