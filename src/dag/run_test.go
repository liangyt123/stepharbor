package dag

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
)

func TestExecuteRunBoundsRetryCheckpoints(t *testing.T) {
	const tasks = 128
	store := &retryCheckpointStore{nodes: make([]RunNode, tasks)}
	for i := range store.nodes {
		id := strconv.Itoa(i)
		store.nodes[i] = RunNode{
			ID: id, Job: queue.Job{ID: id},
			RunCheckpoint: RunCheckpoint{JobID: id, Status: Pending},
		}
	}
	policy := RunPolicy{
		Resources:   scheduler.NewResources(scheduler.ResourceConfig{}),
		Recovery:    recovery.Policy{MaxAttempts: 2, BaseDelay: time.Hour, MaxDelay: time.Hour},
		Concurrency: 1,
		Timeout:     time.Second,
	}
	retry := errors.New("temporary failure")
	change, err := ExecuteRun(t.Context(), store, queue.Job{}, policy,
		func(context.Context, queue.Job, []Parent[[]byte]) ([]byte, error) { return nil, retry })
	if err != nil {
		t.Fatal(err)
	}
	if change.Wait == nil || store.saved != tasks {
		t.Fatalf("expected a retry wait and %d checkpointed attempts, got %+v and %d", tasks, change, store.saved)
	}
}

type retryCheckpointStore struct {
	nodes []RunNode
	saved int
}

func (s *retryCheckpointStore) LoadRun(context.Context, queue.Job) (RunState, error) {
	return RunState{MaxParallel: 1, Nodes: s.nodes}, nil
}

func (s *retryCheckpointStore) CheckpointRun(_ context.Context, _ queue.Job, _ int64, changes []RunCheckpoint) error {
	if len(changes) > 16 {
		return fmt.Errorf("checkpoint has %d changes, limit is 16", len(changes))
	}
	for _, change := range changes {
		if change.Status != Pending || change.Attempts != 1 || change.RetryAt.IsZero() {
			return fmt.Errorf("invalid retry checkpoint: %+v", change)
		}
	}
	s.saved += len(changes)
	return nil
}

func TestExecuteRunCancellationReturnsLivePermits(t *testing.T) {
	const parallel = 3
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	resources := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 1, LiveSlots: parallel})
	if !resources.Reserve(ctx) {
		t.Fatal("could not reserve the graph lease")
	}
	store := cancelRunStore{nodes: make([]RunNode, parallel+1)}
	for i := range store.nodes {
		store.nodes[i].Status = Pending
	}
	started := make(chan struct{}, parallel)
	finished := make(chan error, 1)
	go func() {
		_, err := ExecuteRun(ctx, store, queue.Job{}, RunPolicy{
			Resources: resources, Concurrency: parallel, Timeout: time.Minute,
		}, func(ctx context.Context, _ queue.Job, _ []Parent[[]byte]) ([]byte, error) {
			started <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		})
		finished <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no task acquired CPU")
	}
	// One task holds CPU. Wait for the remaining attempts to reserve their
	// live slots so cancellation must drain work that has yet to enter CPU.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for resources.Stats().LiveUsed < parallel {
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("remaining tasks did not reserve live slots")
		}
	}
	cancel()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-timer.C:
		t.Fatal("canceled run did not drain its assignments")
	}
	if stats := resources.Stats(); stats.LiveUsed != 1 || stats.CPUUsed != 0 || stats.DatabaseUsed != 0 {
		t.Fatalf("expected only the graph lease to remain reserved, got %+v", stats)
	}
	resources.Release()
}

func TestExecuteRunWakesWhenAnotherJobReleasesLivePermit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	resources := scheduler.NewResources(scheduler.ResourceConfig{CPUSlots: 2, LiveSlots: 2})
	if !resources.TryReserve() || !resources.TryReserve() {
		t.Fatal("could not reserve the graph lease and unrelated job")
	}
	store := cancelRunStore{nodes: []RunNode{
		{Job: queue.Job{ID: "slow"}, RunCheckpoint: RunCheckpoint{Status: Pending}},
		{Job: queue.Job{ID: "ready"}, RunCheckpoint: RunCheckpoint{Status: Pending}},
	}}
	started := make(chan string, len(store.nodes))
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = ExecuteRun(ctx, store, queue.Job{}, RunPolicy{
			Resources: resources, Concurrency: 2, Timeout: time.Minute,
		}, func(ctx context.Context, job queue.Job, _ []Parent[[]byte]) ([]byte, error) {
			started <- job.ID
			<-ctx.Done()
			return nil, ctx.Err()
		})
	}()
	defer func() {
		cancel()
		<-done
	}()
	select {
	case id := <-started:
		if id != "slow" {
			t.Fatalf("expected the slow task to hold the borrowed permit, got %s", id)
		}
	case <-ctx.Done():
		t.Fatal("slow task did not start")
	}
	// Keep the unrelated permit until the coordinator has no completion,
	// retry, or checkpoint timer that could wake it.
	select {
	case id := <-started:
		t.Fatalf("%s started before a permit was released", id)
	case <-time.After(20 * time.Millisecond):
	}
	resources.Release()
	select {
	case id := <-started:
		if id != "ready" {
			t.Fatalf("unexpected task %s", id)
		}
	case <-ctx.Done():
		t.Fatal("ready task did not wake when another job released its permit")
	}
}

type cancelRunStore struct {
	nodes []RunNode
}

func (s cancelRunStore) LoadRun(context.Context, queue.Job) (RunState, error) {
	return RunState{MaxParallel: len(s.nodes), Nodes: s.nodes}, nil
}

func (cancelRunStore) CheckpointRun(context.Context, queue.Job, int64, []RunCheckpoint) error {
	return errors.New("canceled tasks must not checkpoint")
}
