// Package queue defines the persistence contract used by durable workflows.
package queue

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	ErrLeaseLost    = errors.New("queue: lease lost")
	ErrNoJobs       = errors.New("queue: no jobs ready")
	ErrEventPending = errors.New("queue: event pending")
	ErrEventExpired = errors.New("queue: event deadline passed")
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
)
// JoinThreshold validates the policy and returns the required success
// count for success-based policies. Zero is valid only for non-quorum.
func JoinThreshold(policy JoinPolicy, quorum, count int)(int,error){
	if count<1||count>1000{return 0,errors.New("queue: invalid child count")}
	switch policy {
	case WaitAll,WaitAny:
		if quorum==0{return 0,nil}
	case WaitFirstSuccess:
		if quorum==0{return 1,nil}
	case WaitQuorum:
		if quorum>=1&&quorum<=count{return quorum,nil}
	}
	return 0,errors.New("queue: invalid join policy")
}
type Spawn struct {
	Policy JoinPolicy
	Quorum int
	GroupID string
	Children []Job
}
type ChildReceipt struct {
	ID string
	Index int
	Failed bool
	Cancelled bool
	Error string
	Payload []byte
}

type Transition struct {
	Spawn *Spawn
	Next     string
	Complete bool
	Wait     *Wait
	Payload  []byte
	Result   []byte
	Effect   func(Transaction) error
}

func (t Transition) Validate() error {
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
	if t.Spawn != nil && (t.Wait == nil || t.Effect != nil || len(t.Spawn.Children) == 0 || len(t.Spawn.Children) > 1000 || t.Wait.Key != "join:"+t.Spawn.GroupID) {
		return errors.New("queue: spawn requires a matching wait, 1 to 1000 children and no effect")
	}
	if t.Spawn != nil {if _,err:=JoinThreshold(t.Spawn.Policy,t.Spawn.Quorum,len(t.Spawn.Children));err!=nil{return err}}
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

// ApplyItem represents one independently fenced transition.
type ApplyItem struct {
	Job        Job
	Transition Transition
}

// BatchApplier is an optional optimization. Results are in input order,
// one error per item; successful siblings are not rolled back on failure.
// Each transition retains Store.Apply's atomicity and fence semantics.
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
	LoadResult(context.Context, string, any) error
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
