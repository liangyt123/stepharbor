package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"time"

	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/queue"
)

// Redis is opt-in. Parent workers use the base Store; spawned children use
// ChildStore, which exposes only join-aware terminal batch persistence.
type Redis struct{ Base redisqueue.Store }

var _ SpawnBackend = Redis{}

func (s Redis) SpawnTransition(g Group, children []queue.Job) SpawnPlan {
	return SpawnPlan{Transition: g.Spawn(children)}
}
func (s Redis) Results(ctx context.Context, g Group) ([]ChildResult, error) {
	rows, err := s.Base.JoinReceipts(ctx, g.ParentID, g.ID)
	if errors.Is(err, queue.ErrEventPending) {
		return nil, ErrPending
	}
	if err != nil {
		return nil, err
	}
	return rows, nil
}

type RedisChildStore struct {
	childQueue
	base redisqueue.Store
}

func (s Redis) ChildStore() RedisChildStore { return RedisChildStore{childQueue: s.Base, base: s.Base} }
func (s RedisChildStore) Apply(ctx context.Context, j queue.Job, t queue.Transition) error {
	return s.base.ApplyChild(ctx, j, t)
}
func (s RedisChildStore) Fail(ctx context.Context, j queue.Job, err error) error {
	return s.base.FailChild(ctx, j, err)
}

var _ queue.Store = RedisChildStore{}

var _ ScopeStore = Redis{}

func (s Redis) Cancel(ctx context.Context, g Group, reason string) (int, error) {
	return s.Base.CancelGroup(ctx, g.ParentID, g.ID, reason)
}

var _ DecisionReader = Redis{}

func (s Redis) Decision(ctx context.Context, g Group) (Decision, error) {
	satisfied, rows, err := s.Base.JoinDecision(ctx, g.ParentID, g.ID)
	if errors.Is(err, queue.ErrEventPending) {
		return Decision{}, ErrPending
	}
	if err != nil {
		return Decision{}, err
	}
	return Decision{Satisfied: satisfied, Receipts: rows}, nil
}

var _ ReceiptReader = Redis{}

func (s Redis) ReceiptsAfter(ctx context.Context, g Group, after int) (ReceiptPage, error) {
	cursor, finished, rows, err := s.Base.JoinReceiptsAfter(ctx, g.ParentID, g.ID, after)
	if err != nil {
		return ReceiptPage{}, err
	}
	return ReceiptPage{Receipts: rows, Cursor: cursor, Finished: finished}, nil
}

// ApplyBatch never forwards terminal items to the ordinary queue batch path.
func (s RedisChildStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	return s.base.ApplyChildBatch(ctx, items)
}

var _ queue.BatchApplier = RedisChildStore{}

var _ RetentionStore = Redis{}

func (s Redis) ReleaseGroup(ctx context.Context, g Group) (bool, error) {
	released, err := s.Base.ReleaseJoinGroup(ctx, g.ParentID, g.ID)
	if errors.Is(err, redisqueue.ErrJoinBusy) {
		return false, ErrGroupBusy
	}
	return released, err
}

// Redis uses its server clock for callback expiry.
func (s RedisChildStore) EventWithDeadline(ctx context.Context, id, key string, deadline time.Time) ([]byte, error) {
	return s.base.EventWithDeadline(ctx, id, key, deadline)
}

var _ queue.DeadlineEvents = RedisChildStore{}

func (s Redis) listTreeGroups(ctx context.Context, parent, after string) ([]treeGroup, error) {
	rows, err := s.Base.TreeGroups(ctx, parent, after, treePageSize)
	if err != nil {
		return nil, err
	}
	out := make([]treeGroup, len(rows))
	for i, row := range rows {
		out[i] = treeGroup{ID: row.ID, Expected: row.Expected}
	}
	return out, nil
}

var _ treeGroups = Redis{}
var _ treeGroups = (*SQL)(nil)

func (s Redis) beginTreeCancellation(ctx context.Context, id, kind, version, reason string) (treeCancellation, error) {
	row, err := s.Base.BeginTreeCancellation(ctx, id, kind, version, reason)
	return treeCancellation{ID: row.ID, Reason: row.Reason, Finished: row.Finished}, err
}

func (s Redis) finishTreeCancellation(ctx context.Context, id string) error {
	return s.Base.FinishTreeCancellation(ctx, id)
}

func (s Redis) pendingTreeCancellations(ctx context.Context, after string) ([]treeCancellation, error) {
	rows, err := s.Base.PendingTreeCancellations(ctx, after, treePageSize)
	if err != nil {
		return nil, err
	}
	out := make([]treeCancellation, len(rows))
	for i, row := range rows {
		out[i] = treeCancellation{ID: row.ID, Reason: row.Reason, Finished: row.Finished}
	}
	return out, nil
}
