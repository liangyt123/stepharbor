package worker

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type persistenceStore struct {
	queue.Store
	renewed chan struct{}
	applied chan struct{}
	retried chan error
}

func (s *persistenceStore) Renew(ctx context.Context, _ queue.Job, _ time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	select {
	case s.renewed <- struct{}{}:
	default:
	}
	return nil
}

func (s *persistenceStore) Apply(ctx context.Context, _ queue.Job, _ queue.Transition) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-s.renewed:
		close(s.applied)
		return nil
	}
}

func (s *persistenceStore) Retry(_ context.Context, _ queue.Job, _ time.Time, err error) error {
	s.retried <- err
	return nil
}

func TestRenewalContinuesDuringPersistence(t *testing.T) {
	store := &persistenceStore{renewed: make(chan struct{}, 1), applied: make(chan struct{})}
	w, err := New(Config{
		Store: store, Kind: "demo", Version: "1",
		Lease: 300 * time.Millisecond, Timeout: time.Second,
		Handler: func(context.Context, queue.Job) (queue.Transition, error) {
			return queue.Transition{Complete: true}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	w.process(ctx, queue.Job{ID: "job", Kind: "demo", Attempt: 1, Fence: 1}, nil)
	select {
	case <-store.applied:
	default:
		t.Fatal("persistence did not receive a lease renewal")
	}
}

func TestHandlerTimeoutCannotCommitSuccess(t *testing.T) {
	store := &persistenceStore{renewed: make(chan struct{}, 1), applied: make(chan struct{}), retried: make(chan error, 1)}
	w, err := New(Config{
		Store: store, Kind: "demo", Version: "1", Timeout: 10 * time.Millisecond,
		Handler: func(ctx context.Context, _ queue.Job) (queue.Transition, error) {
			<-ctx.Done()
			return queue.Transition{Complete: true}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.process(context.Background(), queue.Job{ID: "job", Kind: "demo", Attempt: 1, Fence: 1}, nil)
	select {
	case err := <-store.retried:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	default:
		t.Fatal("timed-out handler was not retried")
	}
	select {
	case <-store.applied:
		t.Fatal("timed-out handler committed success")
	default:
	}
}
