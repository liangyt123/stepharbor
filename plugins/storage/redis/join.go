package redis

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/plugins/storage/internal/joinutil"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

// JoinStore is opt-in. Parent workers use the base Store; spawned children use
// ChildStore, which exposes only join-aware terminal batch persistence.
type JoinStore struct{ Base Store }

var _ orchestration.SpawnBackend = JoinStore{}

func (s JoinStore) SpawnTransition(g orchestration.Group, children []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Transition: g.Spawn(children)}
}

func (s JoinStore) Results(ctx context.Context, g orchestration.Group) ([]orchestration.ChildResult, error) {
	rows, err := s.Base.JoinReceipts(ctx, g.ParentID, g.ID)
	if errors.Is(err, queue.ErrEventPending) {
		return nil, orchestration.ErrPending
	}
	if err != nil {
		return nil, err
	}
	return rows, nil
}

type childQueue = joinutil.ChildQueue

type JoinChildStore struct {
	childQueue
	base Store
}

func (s JoinStore) ChildStore() JoinChildStore {
	return JoinChildStore{childQueue: s.Base, base: s.Base}
}
func (s JoinChildStore) Apply(ctx context.Context, j queue.Job, t queue.Transition) error {
	return s.base.ApplyChild(ctx, j, t)
}
func (s JoinChildStore) Fail(ctx context.Context, j queue.Job, err error) error {
	return s.base.FailChild(ctx, j, err)
}

var _ queue.Store = JoinChildStore{}
var _ orchestration.ScopeStore = JoinStore{}

func (s JoinStore) Cancel(ctx context.Context, g orchestration.Group, reason string) (int, error) {
	return s.Base.CancelGroup(ctx, g.ParentID, g.ID, reason)
}

var _ orchestration.DecisionReader = JoinStore{}

func (s JoinStore) Decision(ctx context.Context, g orchestration.Group) (orchestration.Decision, error) {
	satisfied, rows, err := s.Base.JoinDecision(ctx, g.ParentID, g.ID)
	if errors.Is(err, queue.ErrEventPending) {
		return orchestration.Decision{}, orchestration.ErrPending
	}
	if err != nil {
		return orchestration.Decision{}, err
	}
	return orchestration.Decision{Satisfied: satisfied, Receipts: rows}, nil
}

var _ orchestration.ReceiptReader = JoinStore{}

func (s JoinStore) ReceiptsAfter(ctx context.Context, g orchestration.Group, after int) (orchestration.ReceiptPage, error) {
	cursor, finished, rows, err := s.Base.JoinReceiptsAfter(ctx, g.ParentID, g.ID, after)
	if err != nil {
		return orchestration.ReceiptPage{}, err
	}
	return orchestration.ReceiptPage{Receipts: rows, Cursor: cursor, Finished: finished}, nil
}

// ApplyBatch never forwards terminal items to the ordinary queue batch path.
func (s JoinChildStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	return s.base.ApplyChildBatch(ctx, items)
}

var _ queue.BatchApplier = JoinChildStore{}
var _ orchestration.RetentionStore = JoinStore{}

func (s JoinStore) ReleaseGroup(ctx context.Context, g orchestration.Group) (bool, error) {
	released, err := s.Base.ReleaseJoinGroup(ctx, g.ParentID, g.ID)
	if errors.Is(err, ErrJoinBusy) {
		return false, orchestration.ErrGroupBusy
	}
	return released, err
}

// Redis uses its server clock for callback expiry.
func (s JoinChildStore) EventWithDeadline(ctx context.Context, id, key string, deadline time.Time) ([]byte, error) {
	return s.base.EventWithDeadline(ctx, id, key, deadline)
}

var _ queue.DeadlineEvents = JoinChildStore{}

// Forward only the explicitly nonterminal release operation.
func (s JoinChildStore) ReleaseUnstarted(ctx context.Context, j queue.Job) error {
	return s.base.ReleaseUnstarted(ctx, j)
}

// Terminal receipt history is immutable. A replay creates a new group.
func (s JoinChildStore) ReplayFailed(context.Context, string, string, string, time.Time) error {
	return orchestration.ErrChildReplay
}

var (
	_ queue.RecoveryStore = JoinChildStore{}
	_ queue.BatchRenewer  = JoinChildStore{}
	_ queue.ReadySource   = JoinChildStore{}
	_ queue.ResultSource  = JoinChildStore{}
)

func (s JoinStore) tree() joinutil.Tree {
	return joinutil.Tree{
		Groups: joinutil.Groups{
			List: func(ctx context.Context, parent, after string) ([]joinutil.TreeGroup, error) {
				rows, err := s.Base.TreeGroups(ctx, parent, after, joinutil.TreePageSize)
				if err != nil {
					return nil, err
				}
				out := make([]joinutil.TreeGroup, len(rows))
				for i, row := range rows {
					out[i] = joinutil.TreeGroup{ID: row.ID, Expected: row.Expected}
				}
				return out, nil
			},
			Cancel: s.Cancel,
		},
		Begin: func(ctx context.Context, id, kind, version, reason string) (joinutil.TreeIntent, error) {
			row, err := s.Base.BeginTreeCancellation(ctx, id, kind, version, reason)
			return joinutil.TreeIntent(row), err
		},
		Finish: s.Base.FinishTreeCancellation,
		Pending: func(ctx context.Context, after string) ([]joinutil.TreeIntent, error) {
			rows, err := s.Base.PendingTreeCancellations(ctx, after, joinutil.TreePageSize)
			if err != nil {
				return nil, err
			}
			out := make([]joinutil.TreeIntent, len(rows))
			for i, row := range rows {
				out[i] = joinutil.TreeIntent(row)
			}
			return out, nil
		},
	}
}

func (s JoinStore) CancelTree(ctx context.Context, id, kind, version, reason string) error {
	return s.tree().CancelTree(ctx, id, kind, version, reason)
}

func (s JoinStore) RunTreeRecovery(ctx context.Context, report func(error)) {
	s.tree().RunTreeRecovery(ctx, report)
}
