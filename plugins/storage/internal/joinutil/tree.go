// Package joinutil shares backend-independent join traversal and recovery.
// It owns no database connection, persistence, or business execution.
package joinutil

import (
	"context"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

// ChildQueue is the deliberate allowlist of ordinary child queue capabilities.
// The backend child adapter must override Apply, Fail, and ApplyBatch; do not
// embed a concrete store that could bypass terminal receipt accounting.
type ChildQueue interface {
	queue.Store
	queue.BatchRenewer
	queue.ReadySource
	queue.ResultSource
	queue.ResultReader
	queue.JobInspector
	queue.Events
	Failed(context.Context, string, string, string, int) ([]queue.Job, error)
}

const TreePageSize = 64

// TreeGroup contains only lineage metadata, never checkpoint or result bytes.
type TreeGroup struct {
	ID       string
	Expected int
	Leaves   bool // A replay-safe batch cannot spawn descendant groups.
}

// TreeIntent is the retained first cancellation request, independent of schema.
type TreeIntent struct {
	ID       string
	Reason   string
	Finished bool
}

// Groups binds the two operations used by the bounded lineage traversal.
type Groups struct {
	List   func(context.Context, string, string) ([]TreeGroup, error)
	Cancel func(context.Context, orchestration.Group, string) (int, error)
}

// CancelDescendants visits every retained group, including groups owned by
// terminal intermediate tasks. The caller must fence the root first.
// Every group is cancelled before visiting its children, so no visited
// active node can commit a subsequent Spawn. Individual group operations
// are idempotent; an interrupted traversal can be retried from its root.
// Automatic crash recovery requires a separate durable cancellation intent.
func (s Groups) CancelDescendants(ctx context.Context, root, reason string) error {
	type frame struct {
		parent, after string
		groups        []TreeGroup
		next, child   int
	}
	stack := []frame{{parent: root}}
	for len(stack) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		f := &stack[len(stack)-1]
		if f.next == len(f.groups) {
			groups, err := s.List(ctx, f.parent, f.after)
			if err != nil {
				return err
			}
			if len(groups) == 0 {
				stack = stack[:len(stack)-1]
				continue
			}
			if len(groups) > TreePageSize {
				return errors.New("orchestration: invalid lineage page")
			}
			f.groups, f.next, f.child = groups, 0, 0
		}
		row := f.groups[f.next]
		g := orchestration.Group{ID: row.ID, ParentID: f.parent}
		if f.child == 0 {
			if !orchestration.ValidGroupID(row.ID) || row.ID <= f.after || row.Expected < 1 || row.Expected > orchestration.MaxChildren {
				return errors.New("orchestration: invalid tree lineage")
			}
			if _, err := s.Cancel(ctx, g, reason); err != nil {
				return err
			}
		}
		if row.Leaves || f.child == row.Expected {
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

// Tree binds a backend's durable cancellation intent operations. SQL and Redis
// retain their own transaction and atomic-script boundaries.
type Tree struct {
	Groups
	Begin   func(context.Context, string, string, string, string) (TreeIntent, error)
	Finish  func(context.Context, string) error
	Pending func(context.Context, string) ([]TreeIntent, error)
}

func (s Tree) drain(ctx context.Context, intent TreeIntent) error {
	if intent.Finished {
		return nil
	}
	if err := s.CancelDescendants(ctx, intent.ID, intent.Reason); err != nil {
		return err
	}
	return s.Finish(ctx, intent.ID)
}

func (s Tree) CancelTree(ctx context.Context, id, kind, version, reason string) error {
	intent, err := s.Begin(ctx, id, kind, version, reason)
	if err != nil {
		return err
	}
	return s.drain(ctx, intent)
}

func (s Tree) RunTreeRecovery(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		after := ""
		for ctx.Err() == nil {
			rows, err := s.Pending(ctx, after)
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
				if err := s.drain(ctx, intent); err != nil && report != nil && ctx.Err() == nil {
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

var _ orchestration.TreeLifecycle = Tree{}
