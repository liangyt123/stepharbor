// Package queue defines the persistence contract used by durable workflows.
package queue

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	ErrLeaseLost     = errors.New("queue: lease lost")
	ErrNoJobs        = errors.New("queue: no jobs ready")
	ErrEventPending  = errors.New("queue: event pending")
	ErrEventExpired  = errors.New("queue: event deadline passed")
	ErrResultPending = errors.New("queue: result not available")
)

// Transaction is an opaque handle owned by the configured Store. It may be a
// *sql.Tx, *gorm.DB, or another transaction type. Pass it back to the same
// store; application effects may type-assert it to use adapter-specific APIs.
type Transaction any

type Job struct {
	ID, Kind, Version, Subject string
	TraceParent, TraceState    string
	Payload                    []byte
	Attempt                    int
	ReplayCount                int
	Generation                 uint64 // increments only on durable Next transitions
	Fence                      uint64
	ReadyAt                    time.Time
	LeaseUntil                 time.Time
	WaitKey                    string
	WaitUntil                  time.Time
}

type Wait struct {
	Key      string
	Deadline time.Time
}

// Transition is the durable result of one handler execution. Exactly one of
// Next, Complete, or Wait must be selected. Effect runs atomically with the
// fenced state transition and must contain database writes only.
// Spawn is an optional structured effect, committed with a Wait transition.
// Adapters without dynamic orchestration must reject it, never ignore it.
type JoinPolicy uint8

const (
	WaitAll JoinPolicy = iota
	WaitAny
	WaitFirstSuccess
	WaitQuorum
	// WaitProgress behaves like WaitAny for the first decision, and
	// additionally emits a durable notification for each later receipt.
	WaitProgress
)

// JoinThreshold validates the policy and returns the required success
// count for success-based policies. Zero is valid only for non-quorum.
func JoinThreshold(policy JoinPolicy, quorum, count int) (int, error) {
	if count < 1 || count > 1000 {
		return 0, errors.New("queue: invalid child count")
	}
	switch policy {
	case WaitAll, WaitAny, WaitProgress:
		if quorum == 0 {
			return 0, nil
		}
	case WaitFirstSuccess:
		if quorum == 0 {
			return 1, nil
		}
	case WaitQuorum:
		if quorum >= 1 && quorum <= count {
			return quorum, nil
		}
	}
	return 0, errors.New("queue: invalid join policy")
}

type Spawn struct {
	Policy   JoinPolicy
	Quorum   int
	GroupID  string
	Children []Job
	// BatchKind is the lease route for a backend-native replay-safe WaitAll batch.
	// An empty route admits individual child jobs.
	BatchKind string
}
type ChildReceipt struct {
	ID        string
	Index     int
	Failed    bool
	Cancelled bool
	Error     string
	Payload   []byte
}

type Transition struct {
	Spawn    *Spawn
	Next     string
	Complete bool
	Wait     *Wait
	Payload  []byte
	// KeepPayload preserves the stored checkpoint for Next or Wait. Payload
	// must still contain the original immutable checkpoint for legacy adapters
	// and local continuation. Never set this on a changed state.
	KeepPayload bool
	Result      []byte
	Effect      func(Transaction) error
	// BatchEffect opts independent database-only effects into a shared
	// transaction. Any effect error rolls back the entire eligible chunk.
	BatchEffect   bool
	GroupedEffect *GroupedEffect // optional typed bulk operation; Effect is the single-item fallback
}

func (t Transition) Validate() error {
	if t.GroupedEffect != nil && (!t.BatchEffect || t.GroupedEffect.group == nil) {
		return errors.New("queue: invalid grouped effect")
	}
	if t.BatchEffect && (t.Effect == nil || t.Wait != nil) {
		return errors.New("queue: batch effect requires a Next or Complete effect")
	}
	choices := 0
	if t.Next != "" {
		choices++
	}
	if t.Complete {
		choices++
	}
	if t.Wait != nil {
		choices++
	}
	if t.KeepPayload && t.Complete {
		return errors.New("queue: complete cannot keep checkpoint")
	}
	if t.Spawn != nil && (t.Wait == nil || t.Effect != nil || len(t.Spawn.Children) == 0 || len(t.Spawn.Children) > 1000 || t.Wait.Key != "join:"+t.Spawn.GroupID) {
		return errors.New("queue: spawn requires a matching wait, 1 to 1000 children and no effect")
	}
	if t.Spawn != nil {
		if _, err := JoinThreshold(t.Spawn.Policy, t.Spawn.Quorum, len(t.Spawn.Children)); err != nil {
			return err
		}
		if kind := t.Spawn.BatchKind; kind != "" && (t.Spawn.Policy != WaitAll || len(kind) > 255 || !strings.HasSuffix(kind, ".~join-run")) {
			return errors.New("queue: invalid spawn batch route")
		}
	}
	if choices != 1 {
		return errors.New("queue: transition must select exactly one of next, complete, or wait")
	}
	if t.Wait != nil && (t.Wait.Key == "" || len(t.Wait.Key) > 255 || t.Wait.Deadline.IsZero()) {
		return errors.New("queue: wait requires a key and deadline")
	}
	if len(t.Next) > 255 {
		return errors.New("queue: next kind exceeds 255 bytes")
	}
	if strings.ContainsRune(t.Next, 0) {
		return errors.New("queue: next kind contains NUL")
	}
	return nil
}

// Claim matches Kind exactly, except a value ending in ".*" which selects all
// kinds under that dotted prefix. Store guarantees that Apply, Retry and Fail compare the current lease fence
// before writing. Apply also commits Effect and the transition atomically.
// Transact provides an adapter-native transaction for application writes and
// enqueueing; it commits only when fn returns nil.
type Store interface {
	Claim(context.Context, string, string, int, time.Duration) ([]Job, error)
	Renew(context.Context, Job, time.Duration) error
	Transact(context.Context, func(Transaction) error) error
	Enqueue(context.Context, Transaction, Job) error
	Apply(context.Context, Job, Transition) error
	Retry(context.Context, Job, time.Time, error) error
	Fail(context.Context, Job, error) error
}

// LeaseReleaser is optional. ReleaseUnstarted returns an acknowledged
// lease to the ready queue without charging an execution attempt. The caller
// must own the lease and prove that no handler or persistence operation has
// begun under that fence. Implementations fence the release, preserve the
// checkpoint and callback identity, and notify ordinary scheduling paths.
// Never use it to resolve an ambiguous commit or an interrupted handler.
type LeaseReleaser interface {
	ReleaseUnstarted(context.Context, Job) error
}

// ReadyProbe is a non-locking scheduling hint. False means no candidate
// was visible at the probe instant, not that a future claim cannot succeed.
// Workers must retain bounded polling and ordinary fenced Claim semantics.
type ReadyProbe interface {
	HasReady(context.Context, string, string) (bool, error)
}

// BatchEnqueuer stages multiple jobs in the caller's transaction. The
// caller must return any error to Transact so that partial writes roll back.
// Implementations must preserve Enqueue validation and outbox atomicity.
type BatchEnqueuer interface {
	EnqueueBatch(context.Context, Transaction, []Job) error
}

// BatchRenewer renews independently fenced leases. Results are in input order.
// Missing, expired or stale leases return ErrLeaseLost; a failed shared
// statement/transaction returns errors for every unacknowledged renewal.
type BatchRenewer interface {
	RenewBatch(context.Context, []Job, time.Duration) []error
}

// ContinuationStore optionally commits a durable Next checkpoint and leases
// it to the same worker in one operation. Advance must fence the old lease,
// reset the attempt for the next step and atomically commit any Effect.
// SupportsContinuation must be false when dispatch side effects (e.g. outbox)
// would be bypassed. A returned job is valid only after acknowledged commit.
type ContinuationStore interface {
	SupportsContinuation() bool
	Advance(context.Context, Job, Transition, time.Duration) (Job, error)
}

// AdvanceResult is returned only after an acknowledged commit.
type AdvanceResult struct {
	Job Job
	Err error
}

// BatchAdvancer is optional. Each item retains Advance fence semantics.
// A transaction failure may roll back an entire chunk; never return a
// successor job for an unacknowledged commit.
type BatchAdvancer interface {
	AdvanceBatch(context.Context, []ApplyItem, time.Duration) []AdvanceResult
}

// ApplyItem represents one independently fenced transition.
type ApplyItem struct {
	Job        Job
	Transition Transition
}

// BatchApplier is an optional optimization. Results are in input order,
// one error per item. Invalid or stale items are isolated. A shared database
// transaction may roll back multiple items on an infrastructure error; all
// unacknowledged items must then return errors. Each transition retains
// Store.Apply's atomicity and fence semantics.
type BatchApplier interface {
	ApplyBatch(context.Context, []ApplyItem) []error
}

// Events adds a transactional callback inbox to a durable job store.
type Events interface {
	Event(context.Context, string, string, time.Time) ([]byte, error)
	EmitEvent(context.Context, Transaction, string, string, []byte) error
}

// DeadlineEvents reports callback expiry using the store's clock.
// EventWithDeadline returns ErrEventPending while there is time to wait and
// ErrEventExpired if the deadline has passed without a timely event.
type DeadlineEvents interface {
	EventWithDeadline(context.Context, string, string, time.Time) ([]byte, error)
}

type TableNames struct{ Jobs, Events, Results, Outbox string }

type TableScopedStore interface {
	WithTables(TableNames) (Store, error)
}

type TableInitializer interface {
	EnsureTables(context.Context) error
}

type ResultReader interface {
	LoadResult(context.Context, string, any, func([]byte, any) error) error
}

// RecoveryStore exposes terminal jobs for controlled inspection and replay.
type RecoveryStore interface {
	Failed(context.Context, string, string, string, int) ([]Job, error)
	ReplayFailed(context.Context, string, string, string, time.Time) error
}

type OutboxMessage struct {
	ID      uint64
	Fence   uint64
	JobID   string
	Kind    string
	Version string
}

type OutboxStore interface {
	ClaimOutbox(context.Context, int, time.Duration) ([]OutboxMessage, error)
	AckOutbox(context.Context, OutboxMessage) error
}

type OutboxStatus interface{ OutboxEnabled() bool }

type Notifier interface {
	Publish(context.Context, OutboxMessage) error
	Wait(context.Context, string, string, time.Duration) error
}
