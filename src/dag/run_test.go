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
