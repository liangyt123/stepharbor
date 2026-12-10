// Package orchestration defines opt-in durable fan-out/fan-in primitives.
// Domain policies and model providers belong in workflows, not this package.
package orchestration

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

const MaxChildren = 1000

var ErrPending = errors.New("orchestration: join pending")

var groupIDPattern = regexp.MustCompile("^[a-f0-9]{64}$")

// Group identifies a logical visit of the parent workflow. The deadline is
// chosen once when spawning, then persisted with the parent's Wait.
type Group struct {
	Policy   JoinPolicy
	Quorum   int
	ID       string
	ParentID string
	Deadline time.Time
}

func NewGroup(parentID string, generation uint64, replay int, deadline time.Time) Group {
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q:%d:%d", parentID, generation, replay))))
	return Group{ID: id, ParentID: parentID, Deadline: deadline.UTC()}
}
func (g Group) Key() string { return "join:" + g.ID }

func (g Group) ChildID(index int) string {
	var digits [20]byte // Long enough for any signed int64, including its sign.
	suffix := strconv.AppendInt(digits[:0], int64(index), 10)
	return "child:" + g.ID + ":" + string(suffix)
}

func (g Group) Wait() *queue.Wait { return &queue.Wait{Key: g.Key(), Deadline: g.Deadline} }

// Spawn constructs the structured transition for an atomic fan-out.
func (g Group) Spawn(children []queue.Job) *queue.Spawn {
	return &queue.Spawn{GroupID: g.ID, Children: children, Policy: g.Policy, Quorum: g.Quorum}
}

// ChildResult and the queue transport receipt are the same immutable value.
type ChildResult = queue.ChildReceipt

// Store is optional. Spawn must participate in the parent's fenced Apply
// transaction; Results returns immutable results in spawn order only after
// all children have reached a terminal state. WaitAll counts failures too.
type Store interface {
	JoinReader
	Spawn(queue.Transaction, Group, []queue.Job) error
}

// SpawnEffect deliberately does not capture a handler context. Worker
// persistence has a separate context, supplied by the transaction adapter.
func SpawnEffect(store Store, g Group, children []queue.Job) func(queue.Transaction) error {
	return func(tx queue.Transaction) error { return store.Spawn(tx, g, children) }
}

// Scope is a bounded, durable group of direct children. Cancellation is
// explicit and idempotent; it does not claim to interrupt external side
// effects or recursively cancel descendant groups.
type Scope struct{ Group Group }
type ScopeStore interface {
	JoinReader
	Cancel(context.Context, Group, string) (int, error)
}

func (s Scope) Cancel(ctx context.Context, store ScopeStore, reason string) (int, error) {
	if store == nil || reason == "" || len(reason) > 2048 {
		return 0, errors.New("orchestration: invalid cancellation")
	}
	return store.Cancel(ctx, s.Group, reason)
}

type JoinPolicy = queue.JoinPolicy

const (
	WaitAll          = queue.WaitAll
	WaitAny          = queue.WaitAny
	WaitFirstSuccess = queue.WaitFirstSuccess
	WaitQuorum       = queue.WaitQuorum
	WaitProgress     = queue.WaitProgress
)

// Decision is the immutable prefix of terminal receipts at the moment a
// policy is satisfied or becomes impossible. Results still waits for all.
type Decision struct {
	Satisfied bool
	Receipts  []ChildResult
}
type DecisionReader interface {
	Decision(context.Context, Group) (Decision, error)
}

// ProgressWait returns the immutable event key for progress beyond cursor.
// Cursor zero uses the original spawn wait. The group must use WaitProgress.
// The original deadline bounds every subsequent wait. Callers must persist
// their consumed cursor together with the checkpoint, and not wait when the
// latest page says Finished. The group remains in the same transaction domain.
func (g Group) ProgressWait(cursor int) (*queue.Wait, error) {
	if g.Policy != WaitProgress || !groupIDPattern.MatchString(g.ID) || g.ParentID == "" || g.Deadline.IsZero() || cursor < 0 || cursor >= MaxChildren {
		return nil, errors.New("orchestration: invalid progress wait")
	}
	return &queue.Wait{Key: ProgressKey(g.ID, cursor), Deadline: g.Deadline}, nil
}

func ProgressKey(groupID string, cursor int) string {
	if cursor == 0 {
		return "join:" + groupID
	}
	return fmt.Sprintf("join-progress:%s:%d", groupID, cursor)
}

// ReceiptPage is a consistent snapshot of newly committed terminal receipts
// in completion order. Cursor is the last consumed one-based sequence;
// Finished indicates the group has no more receipts. A cursor is scoped
// to a single group and is replayable until its history is released.
type ReceiptPage struct {
	Receipts []ChildResult
	Cursor   int
	Finished bool
}

// ReceiptReader supports incremental observation without changing the
// one-shot join event or the immutable Decision snapshot. Readers must
// checkpoint the returned cursor together with their consumed state.
type ReceiptReader interface {
	ReceiptsAfter(context.Context, Group, int) (ReceiptPage, error)
}

// EvaluateJoin returns ready and satisfied. WaitAll/WaitAny accept any terminal
// state, while the success-based policies require successful receipts.
func EvaluateJoin(policy JoinPolicy, quorum, expected, finished, successes int) (bool, bool) {
	switch policy {
	case WaitAll:
		return finished == expected, finished == expected
	case WaitAny, WaitProgress:
		return finished > 0, finished > 0
	case WaitFirstSuccess, WaitQuorum:
		if successes >= quorum {
			return true, true
		}
		if successes+expected-finished < quorum {
			return true, false
		}
	}
	return false, false
}

// RetentionStore removes completed group history explicitly. Callers must
// ensure that no external consumer still needs Results or Decision.
// The parent must be irreversibly complete and all direct children terminal.
// Ordinary child result lookup retains its existing lifetime. Returns false
// when the group is already absent; IDs must never be reused.
type RetentionStore interface {
	ReleaseGroup(context.Context, Group) (bool, error)
}

var ErrGroupBusy = errors.New("orchestration: group or parent not terminal")

// ValidGroupID validates the canonical group identifier.
func ValidGroupID(id string) bool {
	return groupIDPattern.MatchString(id)
}

var ErrChildReplay = errors.New("orchestration: terminal child replay requires a new group")
