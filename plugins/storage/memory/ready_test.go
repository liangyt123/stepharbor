package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

func TestRoutedReadySignalsFollowCommittedJobs(t *testing.T) {
	ctx := context.Background()
	store, err := New()
	if err != nil {
		t.Fatal(err)
	}
	type subscription struct {
		kind, version string
		woken         bool
		signal        <-chan struct{}
	}
	subscriptions := []subscription{
		{kind: "flow.step.run", version: "1", woken: true},
		{kind: "flow.step.*", version: "1", woken: true},
		{kind: "flow.*", version: "1", woken: true},
		{kind: "other.*", version: "1", woken: true},
		{kind: "flow.*", version: "2"},
		{kind: "flow.stepwise.*", version: "1"},
		{kind: "idle.*", version: "1"},
	}
	for i := range subscriptions {
		sub := &subscriptions[i]
		signal, release := store.SubscribeReady(sub.kind, sub.version)
		defer release()
		sub.signal = signal()
	}
	legacy := store.ReadySignal()
	jobs := []queue.Job{
		{ID: "a", Kind: "flow.step.run", Version: "1", Subject: "a", ReadyAt: time.Now()},
		{ID: "b", Kind: "other.run", Version: "1", Subject: "b", ReadyAt: time.Now()},
		{ID: "c", Kind: "other.run", Version: "1", Subject: "c", ReadyAt: time.Now()},
	}
	assertSignal := func(ch <-chan struct{}, want bool, label string) {
		t.Helper()
		select {
		case <-ch:
			if !want {
				t.Errorf("%s received an unexpected wakeup", label)
			}
		default:
			if want {
				t.Errorf("%s missed a wakeup", label)
			}
		}
	}
	rollback := errors.New("rollback")
	if err := store.Transact(ctx, func(tx queue.Transaction) error {
		if err := store.EnqueueBatch(ctx, tx, jobs); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	for _, sub := range subscriptions {
		assertSignal(sub.signal, false, sub.kind)
	}
	assertSignal(legacy, false, "legacy")

	if err := store.Transact(ctx, func(tx queue.Transaction) error {
		return store.EnqueueBatch(ctx, tx, jobs)
	}); err != nil {
		t.Fatal(err)
	}
	for _, sub := range subscriptions {
		assertSignal(sub.signal, sub.woken, sub.kind)
	}
	assertSignal(legacy, true, "legacy")
}
