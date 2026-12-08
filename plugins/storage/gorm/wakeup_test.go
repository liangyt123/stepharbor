package gorm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestCommitWakeup(t *testing.T) {
	db := scenariotest.Open(t, "sqlite", "wake_jobs", "wake_events", "wake_results")
	s := Store{DB: db, Tables: queue.TableNames{Jobs: "wake_jobs", Events: "wake_events", Results: "wake_results"}, Wakeup: &queue.Wakeup{}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.EnsureTables(ctx); err != nil {
		t.Fatal(err)
	}
	ch := s.ReadySignal()
	if err := s.Transact(ctx, func(queue.Transaction) error { return errors.New("rollback") }); err == nil {
		t.Fatal("expected rollback")
	}
	select {
	case <-ch:
		t.Fatal("rollback published wakeup")
	default:
	}
	ran := make(chan struct{}, 1)
	w, err := worker.New(worker.Config{Store: s, Kind: "wake", Version: "1", Poll: time.Second,
		Handler: func(context.Context, queue.Job) (queue.Transition, error) {
			ran <- struct{}{}
			return queue.Transition{Complete: true}, nil
		}, Scheduling: worker.SchedulingPolicy{PollMin: time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	defer func() { cancel(); <-done }()
	time.Sleep(100 * time.Millisecond)
	if err := s.Transact(ctx, func(tx queue.Transaction) error {
		return s.Enqueue(ctx, tx, queue.Job{ID: "job", Kind: "wake", Version: "1", Subject: "test", Payload: []byte("state"), ReadyAt: time.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Fatal("commit did not publish")
	}
	select {
	case <-ran:
	case <-time.After(700 * time.Millisecond):
		t.Fatal("worker did not wake before polling deadline")
	}
}
