package orchestration

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

// Deliberate allowlist of base capabilities shared by child adapters.
// Apply, Fail and ApplyBatch must always be overridden by the child store.
// Do not embed the concrete adapter: future optional write methods could
// otherwise bypass terminal join accounting.
type childQueue interface {
	queue.Store
	queue.BatchRenewer
	queue.ReadySource
	queue.ResultSource
	queue.ResultReader
	queue.JobInspector
	queue.Events
	Failed(context.Context, string, string, string, int) ([]queue.Job, error)
}

// Forward only the explicitly nonterminal release operation. It must not
// create a child receipt or alter the join membership.
func (s ChildStore) ReleaseUnstarted(ctx context.Context, j queue.Job) error {
	return s.base.ReleaseUnstarted(ctx, j)
}

func (s RedisChildStore) ReleaseUnstarted(ctx context.Context, j queue.Job) error {
	return s.base.ReleaseUnstarted(ctx, j)
}

var ErrChildReplay = errors.New("orchestration: terminal child replay requires a new group")

// Terminal receipt history is immutable. A replay creates a new group.
func (s ChildStore) ReplayFailed(context.Context, string, string, string, time.Time) error {
	return ErrChildReplay
}
func (s RedisChildStore) ReplayFailed(context.Context, string, string, string, time.Time) error {
	return ErrChildReplay
}

var (
	_ queue.RecoveryStore = ChildStore{}
	_ queue.RecoveryStore = RedisChildStore{}
	_ queue.BatchRenewer  = ChildStore{}
	_ queue.BatchRenewer  = RedisChildStore{}
	_ queue.ReadySource   = ChildStore{}
	_ queue.ReadySource   = RedisChildStore{}
	_ queue.ResultSource  = ChildStore{}
	_ queue.ResultSource  = RedisChildStore{}
)
