package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"time"

	"github.com/liangyt123/stepharbor/plugins/storage/internal/joinutil"
	"github.com/liangyt123/stepharbor/src/queue"
)

type childQueue = joinutil.ChildQueue

// Forward only the explicitly nonterminal release operation. It must not
// create a child receipt or alter the join membership.
func (s ChildStore) ReleaseUnstarted(ctx context.Context, j queue.Job) error {
	return s.base.ReleaseUnstarted(ctx, j)
}

// Terminal receipt history is immutable. A replay creates a new group.
func (s ChildStore) ReplayFailed(context.Context, string, string, string, time.Time) error {
	return ErrChildReplay
}

var (
	_ queue.RecoveryStore = ChildStore{}
	_ queue.BatchRenewer  = ChildStore{}
	_ queue.ReadySource   = ChildStore{}
	_ queue.ResultSource  = ChildStore{}
)
