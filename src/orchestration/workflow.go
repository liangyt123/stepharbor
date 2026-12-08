package orchestration

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// JoinReader reads terminal receipts without owning execution or scheduling.
type JoinReader interface {
	Results(context.Context, Group) ([]ChildResult, error)
}

// TransitionSpawner provides atomic fan-out through a structured queue transition.
// The backend must persist the spawn with the parent's fenced transition.
type TransitionSpawner interface {
	JoinReader
	SpawnTransition(Group, []queue.Job) *queue.Spawn
}

// SupportsSpawn checks capabilities rather than concrete storage types.
func SupportsSpawn(backend JoinReader) bool {
	if backend == nil {
		return false
	}
	v := reflect.ValueOf(backend)
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return false
	}
	switch backend.(type) {
	case Store, TransitionSpawner:
		return true
	default:
		return false
	}
}

// SpawnWait constructs a typed fan-out and its parent wait. The caller must
// include group identity in state and commit the outcome through the
// parent's fenced worker. Child workers must use the join-aware store.
func SpawnWait[S, C, R any](ctx context.Context, backend JoinReader, group Group, subject string, readyAt time.Time, state S, child *workflow.Plan[C, R], candidates []C) (workflow.Outcome[S], error) {
	var zero workflow.Outcome[S]
	if !SupportsSpawn(backend) || child == nil || len(candidates) == 0 || len(candidates) > MaxChildren {
		return zero, errors.New("orchestration: invalid spawn workflow")
	}
	jobs := make([]queue.Job, len(candidates))
	for i, candidate := range candidates {
		job, err := child.NewJob(ctx, group.ChildID(i), subject, candidate, readyAt)
		if err != nil {
			return zero, err
		}
		jobs[i] = job
	}
	out := workflow.Wait(state, group.Key(), group.Deadline)
	if store, ok := backend.(Store); ok {
		out.Effect = SpawnEffect(store, group, jobs)
	} else {
		out.Spawn = backend.(TransitionSpawner).SpawnTransition(group, jobs)
	}
	return out, nil
}
