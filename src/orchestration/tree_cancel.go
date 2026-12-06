package orchestration

import (
	"context"
	"errors"
	"time"
)

const treePageSize = 64

// treeGroup contains only lineage metadata, never checkpoint or result bytes.
type treeGroup struct {
	ID       string
	Expected int
}

type treeGroups interface {
	listTreeGroups(context.Context, string, string) ([]treeGroup, error)
	Cancel(context.Context, Group, string) (int, error)
}

// cancelDescendants visits every retained group, including groups owned by
// terminal intermediate tasks. The caller must fence the root first.
// Every group is cancelled before visiting its children, so no visited
// active node can commit a subsequent Spawn. Individual group operations
// are idempotent; an interrupted traversal can be retried from its root.
// Automatic crash recovery requires a separate durable cancellation intent.
func cancelDescendants(ctx context.Context, store treeGroups, root, reason string) error {
	type frame struct {
		parent, after string
		groups        []treeGroup
		next, child   int
	}
	stack := []frame{{parent: root}}
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := &stack[len(stack)-1]
		if f.next == len(f.groups) {
			groups, err := store.listTreeGroups(ctx, f.parent, f.after)
			if err != nil {
				return err
			}
			if len(groups) == 0 {
				stack = stack[:len(stack)-1]
				continue
			}
			if len(groups) > treePageSize {
				return errors.New("orchestration: invalid lineage page")
			}
			f.groups, f.next, f.child = groups, 0, 0
		}
		row := f.groups[f.next]
		g := Group{ID: row.ID, ParentID: f.parent}
		if f.child == 0 {
			if !groupIDPattern.MatchString(row.ID) || row.ID <= f.after || row.Expected < 1 || row.Expected > MaxChildren {
				return errors.New("orchestration: invalid tree lineage")
			}
			if _, err := store.Cancel(ctx, g, reason); err != nil {
				return err
			}
		}
		if f.child == row.Expected {
			f.after = row.ID
			f.next++
			f.child = 0
			continue
		}
		id := g.ChildID(f.child)
		f.child++
		stack = append(stack, frame{parent: id})
	}
	return nil
}

// TreeLifecycle is the shared root cancellation and recovery contract.
type TreeLifecycle interface {
	CancelTree(context.Context, string, string, string, string) error
	RunTreeRecovery(context.Context, func(error))
}

type treeIntentStore interface {
	treeGroups
	beginTreeCancellation(context.Context, string, string, string, string) (treeCancellation, error)
	finishTreeCancellation(context.Context, string) error
	pendingTreeCancellations(context.Context, string) ([]treeCancellation, error)
}

func drainTree(ctx context.Context, store treeIntentStore, intent treeCancellation) error {
	if intent.Finished {
		return nil
	}
	if err := cancelDescendants(ctx, store, intent.ID, intent.Reason); err != nil {
		return err
	}
	return store.finishTreeCancellation(ctx, intent.ID)
}

func cancelTree(ctx context.Context, store treeIntentStore, id, kind, version, reason string) error {
	intent, err := store.beginTreeCancellation(ctx, id, kind, version, reason)
	if err != nil {
		return err
	}
	return drainTree(ctx, store, intent)
}

func recoverTrees(ctx context.Context, store treeIntentStore, report func(error)) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		after := ""
		for ctx.Err() == nil {
			rows, err := store.pendingTreeCancellations(ctx, after)
			if err != nil {
				if report != nil && ctx.Err() == nil {
					report(err)
				}
				break
			}
			if len(rows) == 0 {
				break
			}
			for _, intent := range rows {
				if err := drainTree(ctx, store, intent); err != nil && report != nil && ctx.Err() == nil {
					report(err)
				}
				after = intent.ID
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *SQL) CancelTree(ctx context.Context, id, kind, version, reason string) error {
	return cancelTree(ctx, s, id, kind, version, reason)
}

func (s *SQL) RunTreeRecovery(ctx context.Context, report func(error)) {
	recoverTrees(ctx, s, report)
}

func (s Redis) CancelTree(ctx context.Context, id, kind, version, reason string) error {
	return cancelTree(ctx, s, id, kind, version, reason)
}

func (s Redis) RunTreeRecovery(ctx context.Context, report func(error)) {
	recoverTrees(ctx, s, report)
}
