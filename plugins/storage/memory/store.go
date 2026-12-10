// Package memory adapts transactional in-process storage to queue contracts.
package memory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/rank"
)

type record struct {
	queue.Job
	State      queue.JobState
	LastError  string
	Result     []byte
	ActiveKind string
}
type receipt struct {
	ID       string
	Payload  []byte
	Received time.Time
}

// Store uses memdb for atomic transactions and indexes, not a second worker.
// Records are immutable after insertion. Payloads are copied at ownership
// boundaries so retries cannot observe mutations from an earlier attempt.
type Store struct {
	db           *memdb.MemDB
	writer       chan struct{}
	wake         queue.Wakeup
	ready        readyRoutes
	graphResults queue.Wakeup
}

type stringIndex[T any] struct {
	memdb.StringFieldIndex
	value func(*T) string
}

func (idx stringIndex[T]) FromObject(raw any) (bool, []byte, error) {
	value := idx.value(raw.(*T))
	if value == "" {
		return false, nil, nil
	}
	// Match StringFieldIndex's NUL-terminated encoding for exact lookups.
	key := make([]byte, len(value)+1)
	copy(key, value)
	return true, key, nil
}

func New() (*Store, error) {
	db, err := memdb.NewMemDB(&memdb.DBSchema{Tables: map[string]*memdb.TableSchema{
		"jobs": {Name: "jobs", Indexes: map[string]*memdb.IndexSchema{
			"id":     {Name: "id", Unique: true, Indexer: &stringIndex[record]{value: func(r *record) string { return r.ID }}},
			"active": {Name: "active", AllowMissing: true, Indexer: &stringIndex[record]{value: func(r *record) string { return r.ActiveKind }}},
		}},
		"join_groups": {Name: "join_groups", Indexes: map[string]*memdb.IndexSchema{
			"id":     {Name: "id", Unique: true, Indexer: &stringIndex[joinGroup]{value: func(g *joinGroup) string { return g.ID }}},
			"parent": {Name: "parent", Indexer: &stringIndex[joinGroup]{value: func(g *joinGroup) string { return g.ParentID }}},
		}},
		"join_children": {Name: "join_children", Indexes: map[string]*memdb.IndexSchema{
			"id":    {Name: "id", Unique: true, Indexer: &stringIndex[joinChild]{value: func(c *joinChild) string { return c.ID }}},
			"group": {Name: "group", Indexer: &stringIndex[joinChild]{value: func(c *joinChild) string { return c.GroupID }}},
		}},
		"dag_runs": {Name: "dag_runs", Indexes: map[string]*memdb.IndexSchema{
			"id": {Name: "id", Unique: true, Indexer: &stringIndex[graphRun]{value: func(r *graphRun) string { return r.ID }}},
		}},
		"dag_nodes": {Name: "dag_nodes", Indexes: map[string]*memdb.IndexSchema{
			"id": {Name: "id", Unique: true, Indexer: &stringIndex[graphNodeRef]{value: func(n *graphNodeRef) string { return n.ID }}},
		}},
		"dag_pages": {Name: "dag_pages", Indexes: map[string]*memdb.IndexSchema{
			"id": {Name: "id", Unique: true, Indexer: &graphPositionIndex[graphPage]{position: func(p *graphPage) (string, int) {
				return p.key.run, p.key.number
			}}},
		}},
		"dag_ready": {Name: "dag_ready", Indexes: map[string]*memdb.IndexSchema{
			"id": {Name: "id", Unique: true, Indexer: &graphPositionIndex[graphPageKey]{position: func(key *graphPageKey) (string, int) {
				return key.run, key.number
			}}},
		}},
		"dag_children": {Name: "dag_children", Indexes: map[string]*memdb.IndexSchema{
			"id": {Name: "id", Unique: true, Indexer: &graphPositionIndex[graphChildrenPage]{position: func(p *graphChildrenPage) (string, int) {
				return p.key.run, p.key.number
			}}},
		}},
		"events": {Name: "events", Indexes: map[string]*memdb.IndexSchema{
			"id": {Name: "id", Unique: true, Indexer: &stringIndex[receipt]{value: func(r *receipt) string { return r.ID }}},
		}},
	}})
	if err != nil {
		return nil, err
	}
	// The queue and graph waits use commit notifications maintained by this
	// store. Keep the private copy without memdb's per-index mutation watches.
	return &Store{db: db.Snapshot(), writer: make(chan struct{}, 1)}, nil
}

var (
	_ queue.Store             = (*Store)(nil)
	_ queue.Events            = (*Store)(nil)
	_ queue.ResultReader      = (*Store)(nil)
	_ queue.JobInspector      = (*Store)(nil)
	_ queue.RecoveryStore     = (*Store)(nil)
	_ queue.TaskCanceller     = (*Store)(nil)
	_ queue.LeaseReleaser     = (*Store)(nil)
	_ queue.ContinuationStore = (*Store)(nil)
	_ queue.BatchEnqueuer     = (*Store)(nil)
)

type transaction struct {
	inner        *memdb.Txn
	owner        *Store
	live         bool
	ready        *record
	more         map[readyRoute]struct{}
	results      []string
	graphResults []string
}

func (tx *transaction) noteReady(r *record) {
	if tx.ready == nil {
		tx.ready = r
	} else if r.Kind != tx.ready.Kind || r.Version != tx.ready.Version {
		if tx.more == nil {
			tx.more = make(map[readyRoute]struct{})
		}
		tx.more[readyRoute{r.Kind, r.Version}] = struct{}{}
	}
}

func (s *Store) Transact(ctx context.Context, fn func(queue.Transaction) error) error {
	if ctx == nil || fn == nil {
		return errors.New("queue memory: context and transaction callback required")
	}
	select {
	case s.writer <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.writer }()
	if err := ctx.Err(); err != nil {
		return err
	}
	tx := &transaction{inner: s.db.Txn(true), owner: s, live: true}
	defer func() { tx.live = false; tx.inner.Abort() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx.inner.Commit()
	for _, id := range tx.results {
		s.wake.NotifyResult(id)
	}
	for _, id := range tx.graphResults {
		s.graphResults.NotifyResult(id)
	}
	if tx.ready != nil {
		s.ready.notify(readyRoute{tx.ready.Kind, tx.ready.Version}, tx.more)
		s.wake.Notify()
	}
	return nil
}

func (s *Store) transaction(raw queue.Transaction) (*transaction, error) {
	tx, ok := raw.(*transaction)
	if !ok || tx == nil || !tx.live || tx.owner != s {
		return nil, errors.New("queue memory: foreign or closed transaction")
	}
	return tx, nil
}
func get(tx *memdb.Txn, id string) (record, error) {
	v, err := tx.First("jobs", "id", id)
	if err != nil {
		return record{}, err
	}
	if v == nil {
		return record{}, queue.ErrJobNotFound
	}
	return *v.(*record), nil
}
func put(tx *transaction, r *record) error {
	r.ActiveKind = ""
	if r.State == queue.JobReady || r.State == queue.JobRunning {
		r.ActiveKind = r.Kind
	}
	if err := tx.inner.Insert("jobs", r); err != nil {
		return err
	}
	if r.State == queue.JobReady {
		tx.noteReady(r)
	}
	return nil
}
func cloneJob(j queue.Job) queue.Job  { j.Payload = slices.Clone(j.Payload); return j }
func leaseValid(d time.Duration) bool { return d >= time.Millisecond && d <= 24*time.Hour }
func match(kind, actual string) bool {
	if p, ok := strings.CutSuffix(kind, ".*"); ok {
		return strings.HasPrefix(actual, p+".")
	}
	return kind == actual
}
func validText(s string, n int) bool { return s != "" && len(s) <= n && !strings.ContainsRune(s, 0) }
func (s *Store) Enqueue(ctx context.Context, raw queue.Transaction, j queue.Job) error {
	if id, position, ok := joinBatchChildPosition(j.ID); ok {
		tx, err := s.transaction(raw)
		if err != nil {
			return err
		}
		v, err := tx.inner.First("join_groups", "id", id)
		if err != nil {
			return err
		}
		if v != nil && v.(*joinGroup).Batch != nil && position < v.(*joinGroup).Expected {
			return errors.New("queue memory: duplicate job")
		}
	}
	return s.enqueue(ctx, raw, j, false)
}

func validEnqueuedJob(j queue.Job) bool {
	return validText(j.ID, 128) && validText(j.Kind, 255) && validText(j.Version, 128) && validText(j.Subject, 255) &&
		len(j.TraceParent) <= 128 && len(j.TraceState) <= 512 && !j.ReadyAt.IsZero()
}

func initialJob(j queue.Job) queue.Job {
	j.ReadyAt = j.ReadyAt.UTC()
	j.Attempt, j.Fence, j.LeaseUntil, j.WaitKey, j.WaitUntil = 0, 0, time.Time{}, "", time.Time{}
	return j
}

func (s *Store) enqueue(ctx context.Context, raw queue.Transaction, j queue.Job, ownsPayload bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := s.transaction(raw)
	if err != nil {
		return err
	}
	if !validEnqueuedJob(j) {
		return errors.New("queue memory: invalid job")
	}
	if _, err = get(tx.inner, j.ID); err == nil {
		return errors.New("queue memory: duplicate job")
	} else if !errors.Is(err, queue.ErrJobNotFound) {
		return err
	}
	if !ownsPayload {
		j = cloneJob(j)
	}
	return put(tx, &record{Job: initialJob(j), State: queue.JobReady})
}
func (s *Store) EnqueueBatch(ctx context.Context, raw queue.Transaction, jobs []queue.Job) error {
	for _, j := range jobs {
		if err := s.Enqueue(ctx, raw, j); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) ReadySignal() <-chan struct{} { return s.wake.ReadySignal() }
func (s *Store) SubscribeResult(id string) (<-chan struct{}, func()) {
	return s.wake.SubscribeResult(id)
}

func claimBefore(a, b *record) bool {
	if a.ReadyAt.Equal(b.ReadyAt) {
		return a.ID < b.ID
	}
	return a.ReadyAt.Before(b.ReadyAt)
}

func (s *Store) Claim(ctx context.Context, kind, version string, limit int, lease time.Duration) ([]queue.Job, error) {
	if kind == "" || version == "" || limit < 1 || limit > 1000 || !leaseValid(lease) {
		return nil, errors.New("queue memory: invalid claim")
	}
	var jobs []queue.Job
	err := s.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		now := time.Now().UTC()
		index, arg := "active", kind
		if strings.HasSuffix(kind, ".*") {
			index, arg = "active_prefix", strings.TrimSuffix(kind, "*")
		}
		it, err := tx.inner.Get("jobs", index, arg)
		if err != nil {
			return err
		}
		// Keep small claims bounded while scanning. For large claims sort
		// pointers once instead of repeatedly inserting into a long list.
		const streamingClaimLimit = 32
		var ready []*record
		for v := it.Next(); v != nil; v = it.Next() {
			r := v.(*record)
			if r.Version == version && ((r.State == queue.JobReady && !r.ReadyAt.After(now)) || (r.State == queue.JobRunning && !r.LeaseUntil.After(now))) {
				if limit <= streamingClaimLimit {
					ready = rank.InsertTopK(ready, r, limit, claimBefore)
				} else {
					ready = append(ready, r)
				}
			}
		}
		if limit > streamingClaimLimit {
			ready = rank.TopK(ready, limit, claimBefore)
		}
		if len(ready) > 0 {
			jobs = make([]queue.Job, 0, len(ready))
		}
		for _, candidate := range ready {
			r := *candidate
			r.State = queue.JobRunning
			r.Fence++
			r.Attempt++
			r.LeaseUntil = now.Add(lease)
			if err := put(tx, &r); err != nil {
				return err
			}
			jobs = append(jobs, cloneJob(r.Job))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return jobs, nil
}
func fenced(tx *transaction, j queue.Job, now time.Time) (record, error) {
	r, err := get(tx.inner, j.ID)
	if err != nil && !errors.Is(err, queue.ErrJobNotFound) {
		return record{}, err
	}
	if err != nil || j.Fence == 0 || r.State != queue.JobRunning || r.Fence != j.Fence || !r.LeaseUntil.After(now) {
		return record{}, queue.ErrLeaseLost
	}
	return r, nil
}
func (s *Store) change(ctx context.Context, j queue.Job, fn func(*transaction, record, time.Time) error) error {
	return s.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		now := time.Now().UTC()
		r, err := fenced(tx, j, now)
		if err != nil {
			return err
		}
		return fn(tx, r, now)
	})
}
func (s *Store) Renew(ctx context.Context, j queue.Job, lease time.Duration) error {
	if !leaseValid(lease) {
		return errors.New("queue memory: invalid renewal")
	}
	return s.change(ctx, j, func(tx *transaction, r record, now time.Time) error {
		r.LeaseUntil = now.Add(lease)
		return put(tx, &r)
	})
}
func (s *Store) ReleaseUnstarted(ctx context.Context, j queue.Job) error {
	return s.change(ctx, j, func(tx *transaction, r record, now time.Time) error {
		if r.Attempt < 1 {
			return queue.ErrLeaseLost
		}
		r.State = queue.JobReady
		r.ReadyAt = now
		r.LeaseUntil = time.Time{}
		r.Fence++
		r.Attempt--
		return put(tx, &r)
	})
}
func (s *Store) Apply(ctx context.Context, j queue.Job, t queue.Transition) error {
	_, err := s.apply(ctx, j, t, 0, nil)
	return err
}
func (s *Store) SupportsContinuation() bool { return true }
func (s *Store) Advance(ctx context.Context, j queue.Job, t queue.Transition, lease time.Duration) (queue.Job, error) {
	if !leaseValid(lease) || t.Next == "" {
		return queue.Job{}, errors.New("queue memory: invalid continuation")
	}
	return s.apply(ctx, j, t, lease, nil)
}
func (s *Store) apply(ctx context.Context, j queue.Job, t queue.Transition, lease time.Duration, finished func(*transaction, *record) error) (queue.Job, error) {
	if err := t.Validate(); err != nil {
		return queue.Job{}, err
	}
	if t.Spawn != nil {
		return queue.Job{}, errors.New("queue memory: spawn requires orchestration adapter")
	}
	var next queue.Job
	err := s.change(ctx, j, func(tx *transaction, r record, now time.Time) error {
		var err error
		next, err = applyTransition(tx, r, t, now, lease, finished)
		return err
	})
	if err != nil {
		return queue.Job{}, err
	}
	return next, nil
}

func applyTransition(tx *transaction, r record, t queue.Transition, now time.Time, lease time.Duration, finished func(*transaction, *record) error) (queue.Job, error) {
	r.State = queue.JobReady
	r.LeaseUntil = time.Time{}
	r.Attempt = 0
	r.LastError = ""
	r.WaitKey = ""
	r.WaitUntil = time.Time{}
	if !t.KeepPayload && !t.Complete {
		r.Payload = slices.Clone(t.Payload)
	}
	switch {
	case t.Next != "":
		r.Kind = t.Next
		r.Generation++
		r.Fence++
		r.ReadyAt = now
		if lease != 0 {
			r.State = queue.JobRunning
			r.Attempt = 1
			r.Fence++
			r.LeaseUntil = now.Add(lease)
		}
	case t.Wait != nil:
		r.WaitKey = t.Wait.Key
		r.WaitUntil = t.Wait.Deadline.UTC()
		r.ReadyAt = r.WaitUntil
		r.Fence++
		event, err := tx.inner.First("events", "id", eventID(r.ID, r.WaitKey))
		if err != nil {
			return queue.Job{}, err
		}
		if event != nil && !event.(*receipt).Received.After(r.WaitUntil) {
			r.ReadyAt = now
		}
	case t.Complete:
		r.State = queue.JobDone
		r.Payload = nil
		r.Result = slices.Clone(t.Result)
		tx.results = append(tx.results, r.ID)
	}
	if err := put(tx, &r); err != nil {
		return queue.Job{}, err
	}
	if t.Effect != nil {
		if err := t.Effect(tx); err != nil {
			return queue.Job{}, err
		}
	}
	if finished != nil {
		if err := finished(tx, &r); err != nil {
			return queue.Job{}, err
		}
	}
	if lease != 0 {
		return cloneJob(r.Job), nil
	}
	return queue.Job{}, nil
}

func (s *Store) Retry(ctx context.Context, j queue.Job, at time.Time, cause error) error {
	if at.IsZero() || cause == nil {
		return errors.New("queue memory: invalid retry")
	}
	return s.change(ctx, j, func(tx *transaction, r record, _ time.Time) error {
		r.State = queue.JobReady
		r.ReadyAt = at.UTC()
		r.LeaseUntil = time.Time{}
		r.LastError = cause.Error()
		return put(tx, &r)
	})
}
func (s *Store) Fail(ctx context.Context, j queue.Job, cause error) error {
	return s.FailWithEffect(ctx, j, cause, nil)
}

// FailWithEffect commits terminal accounting in the same fenced transaction.
func (s *Store) FailWithEffect(ctx context.Context, j queue.Job, cause error, effect func(queue.Transaction) error) error {
	if cause == nil {
		return errors.New("queue memory: failure cause required")
	}
	return s.change(ctx, j, func(tx *transaction, r record, _ time.Time) error {
		r.State = queue.JobFailed
		r.LeaseUntil = time.Time{}
		r.LastError = cause.Error()
		tx.results = append(tx.results, j.ID)
		if err := put(tx, &r); err != nil {
			return err
		}
		if effect != nil {
			return effect(tx)
		}
		return nil
	})
}

func eventID(id, key string) string { return fmt.Sprintf("%d:%s%s", len(id), id, key) }

var (
	errEventClosed = errors.New("queue memory: workflow is terminal")
	errEventLate   = errors.New("queue memory: event late")
)

func (s *Store) EmitEvent(ctx context.Context, raw queue.Transaction, id, key string, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validText(id, 128) || !validText(key, 255) {
		return errors.New("queue memory: invalid event")
	}
	tx, err := s.transaction(raw)
	if err != nil {
		return err
	}
	r, err := get(tx.inner, id)
	if err != nil {
		return err
	}
	eid := eventID(id, key)
	v, err := tx.inner.First("events", "id", eid)
	if err != nil {
		return err
	}
	if v != nil {
		if !bytes.Equal(v.(*receipt).Payload, payload) {
			return errors.New("queue memory: event payload conflict")
		}
		return nil
	}
	if r.State != queue.JobReady && r.State != queue.JobRunning {
		return errEventClosed
	}
	now := time.Now().UTC()
	if r.WaitKey == key && !now.Before(r.WaitUntil) {
		return errEventLate
	}
	if err := tx.inner.Insert("events", &receipt{ID: eid, Payload: slices.Clone(payload), Received: now}); err != nil {
		return err
	}
	if r.State == queue.JobReady && r.WaitKey == key {
		r.ReadyAt = now
		return put(tx, &r)
	}
	return nil
}
func (s *Store) Event(ctx context.Context, id, key string, deadline time.Time) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id == "" || key == "" || deadline.IsZero() {
		return nil, errors.New("queue memory: invalid event lookup")
	}
	tx := s.db.Txn(false)
	defer tx.Abort()
	v, err := tx.First("events", "id", eventID(id, key))
	if err != nil {
		return nil, err
	}
	if v == nil || v.(*receipt).Received.After(deadline) {
		return nil, queue.ErrEventPending
	}
	return slices.Clone(v.(*receipt).Payload), nil
}
func (s *Store) read(ctx context.Context, id string) (record, error) {
	if err := ctx.Err(); err != nil {
		return record{}, err
	}
	tx := s.db.Txn(false)
	defer tx.Abort()
	return get(tx, id)
}
func (s *Store) LoadResult(ctx context.Context, id string, target any, decode func([]byte, any) error) error {
	if target == nil || decode == nil {
		return errors.New("queue memory: invalid result lookup")
	}
	r, err := s.read(ctx, id)
	if errors.Is(err, queue.ErrJobNotFound) {
		return queue.ErrResultPending
	}
	if err != nil {
		return err
	}
	if r.State != queue.JobDone || len(r.Result) == 0 {
		return queue.ErrResultPending
	}
	return decode(slices.Clone(r.Result), target)
}
func (s *Store) InspectJob(ctx context.Context, id string) (queue.JobStatus, error) {
	r, err := s.read(ctx, id)
	if err != nil {
		return queue.JobStatus{}, err
	}
	return queue.JobStatus{ID: r.ID, Kind: r.Kind, Version: r.Version, State: r.State, Attempt: r.Attempt, ReplayCount: r.ReplayCount, Generation: r.Generation, LastError: r.LastError, WaitKey: r.WaitKey, ReadyAt: r.ReadyAt, LeaseUntil: r.LeaseUntil, WaitUntil: r.WaitUntil}, nil
}
func (s *Store) Failed(ctx context.Context, kind, version, after string, limit int) ([]queue.Job, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if kind == "" || version == "" || limit < 1 || limit > 100 {
		return nil, errors.New("queue memory: invalid failed query")
	}
	tx := s.db.Txn(false)
	defer tx.Abort()
	it, err := tx.Get("jobs", "id")
	if err != nil {
		return nil, err
	}
	var jobs []queue.Job
	for v := it.Next(); v != nil && len(jobs) < limit; v = it.Next() {
		r := v.(*record)
		if r.ID > after && r.State == queue.JobFailed && r.Version == version && match(kind, r.Kind) {
			jobs = append(jobs, cloneJob(r.Job))
		}
	}
	return jobs, nil
}
func (s *Store) ReplayFailed(ctx context.Context, kind, version, id string, at time.Time) error {
	if at.IsZero() || strings.HasPrefix(id, "dag:") {
		return queue.ErrJobNotFailed
	}
	return s.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		r, err := get(tx.inner, id)
		if err != nil && !errors.Is(err, queue.ErrJobNotFound) {
			return err
		}
		if err != nil || r.State != queue.JobFailed || r.Version != version || !match(kind, r.Kind) {
			return queue.ErrJobNotFailed
		}
		r.State = queue.JobReady
		r.ReadyAt = at.UTC()
		r.Attempt = 0
		r.ReplayCount++
		r.Fence++
		r.LeaseUntil = time.Time{}
		r.LastError = ""
		r.WaitKey = ""
		r.WaitUntil = time.Time{}
		return put(tx, &r)
	})
}
func (s *Store) CancelTask(ctx context.Context, kind, version, id, reason string) error {
	if !validText(id, 128) || strings.HasPrefix(id, "child:") || strings.HasPrefix(id, "dag:") || kind == "" || strings.HasSuffix(kind, ".*") || version == "" || reason == "" || len(reason) > 2048 {
		return errors.New("queue memory: invalid standalone cancellation")
	}
	return s.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		r, err := get(tx.inner, id)
		if err != nil {
			return err
		}
		if r.Kind != kind || r.Version != version {
			return queue.ErrJobNotFound
		}
		if r.State == queue.JobCancelled {
			return nil
		}
		if r.WaitKey != "" || (r.State != queue.JobReady && r.State != queue.JobRunning) {
			return queue.ErrJobNotActive
		}
		r.State = queue.JobCancelled
		r.Fence++
		r.LeaseUntil = time.Time{}
		r.LastError = reason
		r.Payload = nil
		r.WaitKey = ""
		r.WaitUntil = time.Time{}
		tx.results = append(tx.results, id)
		return put(tx, &r)
	})
}

// CancelJobsInTransaction fences active jobs without committing separately.
// The caller must update orchestration accounting in the same transaction.
func (s *Store) CancelJobsInTransaction(raw queue.Transaction, ids []string, reason string) ([]string, error) {
	tx, err := s.transaction(raw)
	if err != nil {
		return nil, err
	}
	if reason == "" || len(reason) > 2048 {
		return nil, errors.New("queue memory: invalid cancellation reason")
	}
	cancelled := make([]string, 0, len(ids))
	for _, id := range ids {
		r, err := get(tx.inner, id)
		if errors.Is(err, queue.ErrJobNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if r.State != queue.JobReady && r.State != queue.JobRunning {
			continue
		}
		r.State = queue.JobCancelled
		r.Fence++
		r.LeaseUntil = time.Time{}
		r.LastError = reason
		r.Payload = nil
		r.WaitKey = ""
		r.WaitUntil = time.Time{}
		if err := put(tx, &r); err != nil {
			return nil, err
		}
		tx.results = append(tx.results, id)
		cancelled = append(cancelled, id)
	}
	return cancelled, nil
}
