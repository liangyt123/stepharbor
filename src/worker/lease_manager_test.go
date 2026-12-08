package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type managedRenewStore struct {
	queue.Store
	calls atomic.Int64
}

func (s *managedRenewStore) Renew(_ context.Context, j queue.Job, _ time.Duration) error {
	s.calls.Add(1)
	if j.Fence == 1 && j.ID == "bad" {
		return queue.ErrLeaseLost
	}
	return nil
}
func TestLeaseManagerRenewalIsolation(t *testing.T) {
	store := &managedRenewStore{}
	m := newLeaseManager(store, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bad, stopBad := context.WithCancel(ctx)
	defer stopBad()
	good, stopGood := context.WithCancel(ctx)
	defer stopGood()
	finishBad := m.register(bad, stopBad, queue.Job{ID: "bad", Fence: 1})
	finishGood := m.register(good, stopGood, queue.Job{ID: "good", Fence: 1})
	// No RPC for a step that finishes before its renewal deadline.
	short, stopShort := context.WithCancel(ctx)
	finishShort := m.register(short, stopShort, queue.Job{ID: "short", Fence: 1})
	if err := finishShort(); err != nil {
		t.Fatal(err)
	}
	stopShort()
	m.renewDue(ctx, time.Now().Add(time.Second))
	if store.calls.Load() != 2 {
		t.Fatalf("renew calls=%d", store.calls.Load())
	}
	if !errors.Is(finishBad(), queue.ErrLeaseLost) || bad.Err() == nil {
		t.Fatal("lost lease was not cancelled")
	}
	if good.Err() != nil {
		t.Fatal("sibling cancelled")
	}
	if err := finishGood(); err != nil {
		t.Fatal(err)
	}
	// A new lease for the same job must not inherit the old failure.
	next, stopNext := context.WithCancel(ctx)
	defer stopNext()
	finishNext := m.register(next, stopNext, queue.Job{ID: "bad", Fence: 3})
	m.renewDue(ctx, time.Now().Add(time.Second))
	if err := finishNext(); err != nil || next.Err() != nil {
		t.Fatalf("next err=%v context=%v", err, next.Err())
	}
}
func TestManagedRenewalDuringPersistence(t *testing.T) {
	store := &persistenceStore{renewed: make(chan struct{}, 1), applied: make(chan struct{})}
	w, err := New(Config{Store: store, Kind: "demo", Version: "1", Lease: 300 * time.Millisecond, Timeout: time.Second,
		Handler: func(context.Context, queue.Job) (queue.Transition, error) {
			return queue.Transition{Complete: true}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	m := newLeaseManager(store, w.cfg.Lease)
	done := make(chan struct{})
	go func() { defer close(done); m.run(ctx) }()
	defer func() { cancel(); <-done }()
	w.processManaged(ctx, queue.Job{ID: "job", Kind: "demo", Attempt: 1, Fence: 1}, nil, m)
	select {
	case <-store.applied:
	default:
		t.Fatal("persistence did not receive renewal")
	}
}

type batchRenewStore struct {
	managedRenewStore
	batches atomic.Int64
}

func (s *batchRenewStore) RenewBatch(ctx context.Context, jobs []queue.Job, lease time.Duration) []error {
	s.batches.Add(1)
	out := make([]error, len(jobs))
	for i, j := range jobs {
		out[i] = s.Renew(ctx, j, lease)
	}
	return out
}
func TestLeaseManagerUsesBatchRenewal(t *testing.T) {
	s := &batchRenewStore{}
	m := newLeaseManager(s, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bad, stopBad := context.WithCancel(ctx)
	defer stopBad()
	good, stopGood := context.WithCancel(ctx)
	defer stopGood()
	finishBad := m.register(bad, stopBad, queue.Job{ID: "bad", Fence: 1})
	finishGood := m.register(good, stopGood, queue.Job{ID: "good", Fence: 1})
	m.renewDue(ctx, time.Now().Add(time.Second))
	if s.batches.Load() != 1 || s.calls.Load() != 2 {
		t.Fatal("renewals were not batched")
	}
	if !errors.Is(finishBad(), queue.ErrLeaseLost) || bad.Err() == nil {
		t.Fatal("stale lease not cancelled")
	}
	if err := finishGood(); err != nil || good.Err() != nil {
		t.Fatal("successful sibling cancelled")
	}
}
