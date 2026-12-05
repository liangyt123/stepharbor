// Package orchestration defines opt-in durable fan-out/fan-in primitives.
// Domain policies and model providers belong in workflows, not this package.
package orchestration

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"stepharbor/src/queue"
)

const MaxChildren = 1000

var ErrPending = errors.New("orchestration: join pending")

// Group identifies a logical visit of the parent workflow. The deadline is
// chosen once when spawning, then persisted with the parent's Wait.
type Group struct {
	ID string
	ParentID string
	Deadline time.Time
}

func NewGroup(parentID string, generation uint64, replay int, deadline time.Time) Group {
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%d:%d",parentID,generation,replay))))
	return Group{ID:id,ParentID:parentID,Deadline:deadline.UTC()}
}
func (g Group) Key() string { return "join:"+g.ID }
func (g Group) ChildID(index int) string { return fmt.Sprintf("child:%s:%d",g.ID,index) }
func (g Group) Wait() *queue.Wait { return &queue.Wait{Key:g.Key(),Deadline:g.Deadline} }

type ChildResult struct {
	ID string
	Index int
	Failed bool
	Cancelled bool
	Error string
	Payload []byte
}

// Store is optional. Spawn must participate in the parent's fenced Apply
// transaction; Results returns immutable results in spawn order only after
// all children have reached a terminal state. WaitAll counts failures too.
type Store interface {
	Spawn(queue.Transaction, Group, []queue.Job) error
	Results(context.Context, Group) ([]ChildResult,error)
}

// SpawnEffect deliberately does not capture a handler context. Worker
// persistence has a separate context, supplied by the transaction adapter.
func SpawnEffect(store Store, g Group, children []queue.Job) func(queue.Transaction) error {
	return func(tx queue.Transaction) error { return store.Spawn(tx,g,children) }
}


// Scope is a bounded, durable group of direct children. Cancellation is
// explicit and idempotent; it does not claim to interrupt external side
// effects or recursively cancel descendant groups.
type Scope struct { Group Group }
type ScopeStore interface {
    Results(context.Context, Group) ([]ChildResult,error)
    Cancel(context.Context, Group, string) (int,error)
}
func(s Scope) Cancel(ctx context.Context,store ScopeStore,reason string)(int,error){
    if store==nil||reason==""||len(reason)>2048{return 0,errors.New("orchestration: invalid cancellation")}
    return store.Cancel(ctx,s.Group,reason)
}
