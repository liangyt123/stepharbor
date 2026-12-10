package orchestration

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/workflow"
)

// JoinReader reads terminal receipts without owning execution or scheduling.
type JoinReader interface {
	Results(context.Context, Group) ([]ChildResult, error)
}

// SpawnPlan is the backend-native atomic fan-out representation.
// Exactly one field is set: Effect for transaction-bound SQL/memory stores,
// Transition for stores that persist structured queue transitions.
type SpawnPlan struct {
	Effect     func(queue.Transaction) error
	Transition *queue.Spawn
}

// SpawnBackend reads join receipts and creates the backend's atomic spawn plan.
type SpawnBackend interface {
	JoinReader
	SpawnTransition(Group, []queue.Job) SpawnPlan
}

// BatchLeaseBackend binds WaitAll groups of replay-safe children to one
// queue lease. WithBatchLease returns nil when the adapter cannot fence
// batch checkpoints in the same transaction domain as the join.
type BatchLeaseBackend interface {
	SpawnBackend
	dag.RunStorage
	WithBatchLease(kind, version string) BatchLeaseBackend
}

func nilSpawnBackend(backend SpawnBackend) bool {
	if backend == nil {
		return true
	}
	value := reflect.ValueOf(backend)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// SpawnWait constructs a typed fan-out and its parent wait. The caller must
// include group identity in state and commit the outcome through the
// parent's fenced worker. Child workers must use the join-aware store.
func SpawnWait[S, C, R any](ctx context.Context, backend SpawnBackend, group Group, subject string, readyAt time.Time, state S, child *workflow.Plan[C, R], candidates []C) (workflow.Outcome[S], error) {
	var zero workflow.Outcome[S]
	if nilSpawnBackend(backend) || child == nil || len(candidates) == 0 || len(candidates) > MaxChildren {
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
	plan := backend.SpawnTransition(group, jobs)
	if (plan.Effect == nil) == (plan.Transition == nil) {
		return zero, errors.New("orchestration: backend must provide exactly one atomic spawn mechanism")
	}
	out.Effect, out.Spawn = plan.Effect, plan.Transition
	return out, nil
}
