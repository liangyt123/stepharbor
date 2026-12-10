package orchestration

import (
	"context"

	"github.com/liangyt123/stepharbor/plugins/storage/internal/joinutil"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	core "github.com/liangyt123/stepharbor/src/orchestration"
)

// Keep cross-backend tests against the same production join contracts. Redis
// is a test-only alias, not a dependency of the SQL application adapter.
type Redis = redisqueue.JoinStore

// Only the interruption test needs access to the underlying durable intent.
// Ordinary cancellation and recovery use the production lifecycle methods.
type redisTreeTest struct{ Redis }

func (s redisTreeTest) listTreeGroups(ctx context.Context, parent, after string) ([]treeGroup, error) {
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

func (s redisTreeTest) beginTreeCancellation(ctx context.Context, id, kind, version, reason string) (treeCancellation, error) {
	row, err := s.Base.BeginTreeCancellation(ctx, id, kind, version, reason)
	return treeCancellation(row), err
}

func (s redisTreeTest) finishTreeCancellation(ctx context.Context, id string) error {
	return s.Base.FinishTreeCancellation(ctx, id)
}

func (s redisTreeTest) pendingTreeCancellations(ctx context.Context, after string) ([]treeCancellation, error) {
	rows, err := s.Base.PendingTreeCancellations(ctx, after, treePageSize)
	if err != nil {
		return nil, err
	}
	out := make([]treeCancellation, len(rows))
	for i, row := range rows {
		out[i] = treeCancellation(row)
	}
	return out, nil
}

type treeGroups interface {
	listTreeGroups(context.Context, string, string) ([]treeGroup, error)
	Cancel(context.Context, core.Group, string) (int, error)
}

func cancelDescendants(ctx context.Context, store treeGroups, root, reason string) error {
	return (joinutil.Groups{List: store.listTreeGroups, Cancel: store.Cancel}).CancelDescendants(ctx, root, reason)
}

type treeIntentStore interface {
	treeGroups
	core.TreeLifecycle
	beginTreeCancellation(context.Context, string, string, string, string) (treeCancellation, error)
	finishTreeCancellation(context.Context, string) error
	pendingTreeCancellations(context.Context, string) ([]treeCancellation, error)
}

func cancelTree(ctx context.Context, store treeIntentStore, id, kind, version, reason string) error {
	return store.CancelTree(ctx, id, kind, version, reason)
}

func recoverTrees(ctx context.Context, store treeIntentStore, report func(error)) {
	store.RunTreeRecovery(ctx, report)
}
