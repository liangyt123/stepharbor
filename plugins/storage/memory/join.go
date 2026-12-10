package memory

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

type JoinStore struct {
	base                    *Store
	batchKind, batchVersion string
}

type joinGroup struct {
	orchestration.Group
	Expected, Finished, Successes, Threshold, DecisionAt int
	Satisfied                                            bool
	Batch                                                *joinBatch
}

type joinChild struct {
	ID, GroupID string
	Position    int
	Sequence    int
	Failed      bool
	Cancelled   bool
	Error       string
}

var joinIDPattern = regexp.MustCompile("^[a-f0-9]{64}$")

var _ orchestration.Store = (*JoinStore)(nil)

func (s *Store) Joins() *JoinStore { return &JoinStore{base: s} }

func loadJoin(tx *memdb.Txn, g orchestration.Group) (joinGroup, error) {
	v, err := tx.First("join_groups", "id", g.ID)
	if err != nil {
		return joinGroup{}, err
	}
	if v == nil || v.(*joinGroup).ParentID != g.ParentID {
		return joinGroup{}, errors.New("memory join: group not found")
	}
	return *v.(*joinGroup), nil
}

func (s *JoinStore) SpawnTransition(g orchestration.Group, jobs []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Effect: orchestration.SpawnEffect(s, g, jobs)}
}

func (s *JoinStore) Spawn(raw queue.Transaction, g orchestration.Group, jobs []queue.Job) error {
	tx, err := s.base.transaction(raw)
	if err != nil {
		return err
	}
	if !joinIDPattern.MatchString(g.ID) || !validText(g.ParentID, 128) || g.Deadline.IsZero() {
		return errors.New("memory join: invalid group")
	}
	threshold, err := queue.JoinThreshold(g.Policy, g.Quorum, len(jobs))
	if err != nil {
		return err
	}
	parent, err := get(tx.inner, g.ParentID)
	if err != nil {
		return err
	}
	if parent.State != queue.JobReady || parent.WaitKey != g.Key() || !parent.WaitUntil.Equal(g.Deadline) {
		return errors.New("memory join: spawn requires matching parent wait")
	}
	v, err := tx.inner.First("join_groups", "id", g.ID)
	if err != nil {
		return err
	}
	if v != nil {
		return errors.New("memory join: duplicate group")
	}
	for i, job := range jobs {
		if job.ID != g.ChildID(i) || job.ID == g.ParentID {
			return errors.New("memory join: invalid child identity")
		}
	}
	group := joinGroup{Group: g, Expected: len(jobs), Threshold: threshold}
	// The batch lease amortizes setup across multiple children.
	if s.batchKind != "" && g.Policy == queue.WaitAll && len(jobs) > 1 {
		return s.spawnLeasedBatch(tx, group, jobs)
	}
	if err := tx.inner.Insert("join_groups", &group); err != nil {
		return err
	}
	for i, job := range jobs {
		child := joinChild{ID: job.ID, GroupID: g.ID, Position: i}
		if err := tx.inner.Insert("join_children", &child); err != nil {
			return err
		}
		if err := s.base.enqueue(context.Background(), tx, job, false); err != nil {
			return err
		}
	}
	return nil
}

func joinMembers(tx *memdb.Txn, id string) ([]joinChild, error) {
	it, err := tx.Get("join_children", "group", id)
	if err != nil {
		return nil, err
	}
	var rows []joinChild
	for v := it.Next(); v != nil; v = it.Next() {
		rows = append(rows, *v.(*joinChild))
	}
	return rows, nil
}

func joinReceipts(tx *memdb.Txn, rows []joinChild) ([]orchestration.ChildResult, error) {
	out := make([]orchestration.ChildResult, 0, len(rows))
	for _, child := range rows {
		if child.Sequence == 0 {
			return nil, errors.New("memory join: missing terminal receipt")
		}
		r := orchestration.ChildResult{ID: child.ID, Index: child.Position, Failed: child.Failed, Cancelled: child.Cancelled, Error: child.Error}
		if !child.Failed && !child.Cancelled {
			job, err := get(tx, child.ID)
			if err != nil {
				return nil, err
			}
			if job.State != queue.JobDone {
				return nil, errors.New("memory join: missing canonical result")
			}
			r.Payload = append([]byte(nil), job.Result...)
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *JoinStore) Results(ctx context.Context, g orchestration.Group) ([]orchestration.ChildResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	group, err := loadJoin(tx, g)
	if err != nil {
		return nil, err
	}
	if group.Finished != group.Expected {
		return nil, orchestration.ErrPending
	}
	if group.Batch != nil {
		return batchReceipts(group, 0, false)
	}
	rows, err := joinMembers(tx, g.ID)
	if err != nil {
		return nil, err
	}
	if len(rows) != group.Expected {
		return nil, errors.New("memory join: inconsistent membership")
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Position < rows[j].Position })
	return joinReceipts(tx, rows)
}

func (s *JoinStore) terminal(ctx context.Context, raw queue.Transaction, id string, failed, cancelled bool, reason string) error {
	tx, err := s.base.transaction(raw)
	if err != nil {
		return err
	}
	v, err := tx.inner.First("join_children", "id", id)
	if err != nil {
		return err
	}
	if v == nil {
		return errors.New("memory join: child not found")
	}
	child := *v.(*joinChild)
	if child.Sequence != 0 {
		return errors.New("memory join: duplicate terminal receipt")
	}
	v, err = tx.inner.First("join_groups", "id", child.GroupID)
	if err != nil {
		return err
	}
	if v == nil {
		return errors.New("memory join: group not found")
	}
	group := *v.(*joinGroup)
	if group.Finished >= group.Expected {
		return errors.New("memory join: counter overflow")
	}
	cursor := group.Finished
	group.Finished++
	if !failed && !cancelled {
		group.Successes++
	}
	child.Sequence, child.Failed, child.Cancelled, child.Error = group.Finished, failed, cancelled, reason
	if err := tx.inner.Insert("join_children", &child); err != nil {
		return err
	}
	return s.saveJoinProgress(ctx, tx, &group, cursor)
}

func (s *JoinStore) saveJoinProgress(ctx context.Context, tx *transaction, group *joinGroup, cursor int) error {
	newDecision := false
	if group.DecisionAt == 0 {
		if ready, satisfied := orchestration.EvaluateJoin(group.Policy, group.Threshold, group.Expected, group.Finished, group.Successes); ready {
			group.DecisionAt, group.Satisfied = group.Finished, satisfied
			newDecision = true
		}
	}
	if err := tx.inner.Insert("join_groups", group); err != nil {
		return err
	}
	if !time.Now().Before(group.Deadline) || (!newDecision && group.Policy != queue.WaitProgress) {
		return nil
	}
	parent, err := get(tx.inner, group.ParentID)
	if err != nil {
		return err
	}
	if parent.State != queue.JobReady && parent.State != queue.JobRunning {
		return nil
	}
	key, payload := group.Key(), []byte("join-ready")
	if group.Policy == queue.WaitAll {
		payload = []byte("all-terminal")
	}
	if group.Policy == queue.WaitProgress {
		wait, err := group.ProgressWait(cursor)
		if err != nil {
			return err
		}
		key, payload = wait.Key, []byte("join-progress")
	}
	err = s.base.EmitEvent(ctx, tx, group.ParentID, key, payload)
	if errors.Is(err, errEventLate) || errors.Is(err, errEventClosed) {
		return nil
	}
	return err
}

type joinWorker struct {
	queue.Store
	join *JoinStore
}

func (s *JoinStore) ChildStore() queue.Store {
	return joinWorker{Store: s.base, join: s}
}

func (w joinWorker) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if !change.Complete {
		return w.join.base.Apply(ctx, job, change)
	}
	if isJoinBatchJob(job) {
		_, err := w.join.base.apply(ctx, job, change, 0, func(tx *transaction, _ *record) error {
			group, err := readJoinBatch(tx.inner, job.Subject)
			if err == nil && group.Finished != group.Expected {
				return errors.New("memory join: batch lease completion requires terminal members")
			}
			return err
		})
		return err
	}
	composed, err := change.WithTerminalEffect(func(tx queue.Transaction) error {
		return w.join.terminal(ctx, tx, job.ID, false, false, "")
	})
	if err != nil {
		return err
	}
	return w.join.base.Apply(ctx, job, composed)
}

// Memory writes benefit from sharing a transaction under contention. An
// isolated completion already has a cheaper direct write path.
func (w joinWorker) OpportunisticBatchApply() bool { return true }

func (w joinWorker) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	errs := make([]error, len(items))
	for start := 0; start < len(items); {
		end := start
		for end < len(items) && end-start < 32 {
			change := items[end].Transition
			if !change.Complete || change.Effect != nil || isJoinBatchJob(items[end].Job) || change.Validate() != nil {
				break
			}
			end++
		}
		if end <= start+1 {
			item := items[start]
			errs[start] = w.Apply(ctx, item.Job, item.Transition)
			start++
			continue
		}
		err := w.join.base.Transact(ctx, func(raw queue.Transaction) error {
			tx := raw.(*transaction)
			for i := start; i < end; i++ {
				item := items[i]
				now := time.Now().UTC()
				r, err := fenced(tx, item.Job, now)
				if errors.Is(err, queue.ErrLeaseLost) {
					errs[i] = err
					continue
				}
				if err != nil {
					return err
				}
				_, err = applyTransition(tx, r, item.Transition, now, 0, func(tx *transaction, _ *record) error {
					return w.join.terminal(ctx, tx, item.Job.ID, false, false, "")
				})
				if err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			for i := start; i < end; i++ {
				item := items[i]
				errs[i] = w.Apply(ctx, item.Job, item.Transition)
			}
		}
		start = end
	}
	return errs
}

func (w joinWorker) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("memory join: failure cause required")
	}
	return w.join.base.FailWithEffect(ctx, job, cause, func(tx queue.Transaction) error {
		if isJoinBatchJob(job) {
			native, err := w.join.base.transaction(tx)
			if err != nil {
				return err
			}
			group, err := readJoinBatch(native.inner, job.Subject)
			if err != nil {
				return err
			}
			_, err = w.join.endJoinBatch(ctx, native, group, false, cause.Error())
			return err
		}
		return w.join.terminal(ctx, tx, job.ID, true, false, cause.Error())
	})
}

func (w joinWorker) ReadySignal() <-chan struct{} { return w.join.base.ReadySignal() }

func (w joinWorker) SubscribeReady(kind, version string) (func() <-chan struct{}, func()) {
	return w.join.base.SubscribeReady(kind, version)
}

var (
	_ orchestration.DecisionReader = (*JoinStore)(nil)
	_ orchestration.ReceiptReader  = (*JoinStore)(nil)
)

func (s *JoinStore) Decision(ctx context.Context, g orchestration.Group) (orchestration.Decision, error) {
	if err := ctx.Err(); err != nil {
		return orchestration.Decision{}, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	group, err := loadJoin(tx, g)
	if err != nil {
		return orchestration.Decision{}, err
	}
	if group.DecisionAt == 0 {
		return orchestration.Decision{}, orchestration.ErrPending
	}
	if group.Batch != nil {
		receipts, err := batchReceipts(group, 0, false)
		return orchestration.Decision{Satisfied: group.Satisfied, Receipts: receipts}, err
	}
	rows, err := joinMembers(tx, g.ID)
	if err != nil {
		return orchestration.Decision{}, err
	}
	selected := make([]joinChild, 0, group.DecisionAt)
	for _, row := range rows {
		if row.Sequence > 0 && row.Sequence <= group.DecisionAt {
			selected = append(selected, row)
		}
	}
	if len(selected) != group.DecisionAt {
		return orchestration.Decision{}, errors.New("memory join: inconsistent decision snapshot")
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].Position < selected[j].Position })
	receipts, err := joinReceipts(tx, selected)
	if err != nil {
		return orchestration.Decision{}, err
	}
	return orchestration.Decision{Satisfied: group.Satisfied, Receipts: receipts}, nil
}

func (s *JoinStore) ReceiptsAfter(ctx context.Context, g orchestration.Group, after int) (orchestration.ReceiptPage, error) {
	if err := ctx.Err(); err != nil {
		return orchestration.ReceiptPage{}, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	group, err := loadJoin(tx, g)
	if err != nil {
		return orchestration.ReceiptPage{}, err
	}
	if after < 0 || after > group.Finished || group.Finished > group.Expected {
		return orchestration.ReceiptPage{}, errors.New("memory join: invalid receipt cursor")
	}
	page := orchestration.ReceiptPage{Cursor: group.Finished, Finished: group.Finished == group.Expected}
	if after == page.Cursor {
		return page, nil
	}
	if group.Batch != nil {
		page.Receipts, err = batchReceipts(group, after, true)
		return page, err
	}
	rows, err := joinMembers(tx, g.ID)
	if err != nil {
		return orchestration.ReceiptPage{}, err
	}
	selected := make([]joinChild, 0, page.Cursor-after)
	for _, row := range rows {
		if row.Sequence > after && row.Sequence <= page.Cursor {
			selected = append(selected, row)
		}
	}
	sort.Slice(selected, func(i, j int) bool { return selected[i].Sequence < selected[j].Sequence })
	if len(selected) != page.Cursor-after {
		return orchestration.ReceiptPage{}, errors.New("memory join: incomplete receipt page")
	}
	for i, row := range selected {
		if row.Sequence != after+i+1 || row.Position < 0 || row.Position >= group.Expected || row.ID != g.ChildID(row.Position) {
			return orchestration.ReceiptPage{}, errors.New("memory join: inconsistent receipt sequence")
		}
	}
	page.Receipts, err = joinReceipts(tx, selected)
	if err != nil {
		return orchestration.ReceiptPage{}, err
	}
	return page, nil
}

var (
	_ orchestration.ScopeStore     = (*JoinStore)(nil)
	_ orchestration.RetentionStore = (*JoinStore)(nil)
)

func (s *JoinStore) Cancel(ctx context.Context, g orchestration.Group, reason string) (int, error) {
	if !joinIDPattern.MatchString(g.ID) || !validText(g.ParentID, 128) || !validText(reason, 2048) {
		return 0, errors.New("memory join: invalid cancellation")
	}
	count := 0
	err := s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		group, err := loadJoin(tx.inner, g)
		if err != nil {
			return err
		}
		count, err = s.cancelGroup(ctx, tx, group, reason)
		return err
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (s *JoinStore) cancelGroup(ctx context.Context, tx *transaction, group joinGroup, reason string) (int, error) {
	if group.Batch != nil {
		if group.Finished == group.Expected {
			return 0, nil
		}
		cancelled, err := s.base.CancelJobsInTransaction(tx, []string{joinBatchJobID(group.ID)}, reason)
		if err != nil {
			return 0, err
		}
		if len(cancelled) != 1 {
			return 0, errors.New("memory join: missing active batch lease")
		}
		return s.endJoinBatch(ctx, tx, group, true, reason)
	}
	rows, err := joinMembers(tx.inner, group.ID)
	if err != nil {
		return 0, err
	}
	if len(rows) != group.Expected {
		return 0, errors.New("memory join: inconsistent membership")
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Position < rows[j].Position })
	ids := make([]string, 0, group.Expected-group.Finished)
	for _, row := range rows {
		if row.Sequence == 0 {
			ids = append(ids, row.ID)
		}
	}
	cancelled, err := s.base.CancelJobsInTransaction(tx, ids, reason)
	if err != nil {
		return 0, err
	}
	if len(cancelled) != len(ids) || group.Finished+len(cancelled) != group.Expected {
		return 0, errors.New("memory join: missing terminal receipt")
	}
	for _, id := range cancelled {
		if err := s.terminal(ctx, tx, id, true, true, reason); err != nil {
			return 0, err
		}
	}
	return len(cancelled), nil
}

func (s *JoinStore) ReleaseGroup(ctx context.Context, g orchestration.Group) (bool, error) {
	if !joinIDPattern.MatchString(g.ID) || !validText(g.ParentID, 128) {
		return false, errors.New("memory join: invalid group identity")
	}
	released := false
	err := s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		v, err := tx.inner.First("join_groups", "id", g.ID)
		if err != nil || v == nil {
			return err
		}
		group := v.(*joinGroup)
		if group.ParentID != g.ParentID {
			return errors.New("memory join: parent identity mismatch")
		}
		if group.Finished != group.Expected {
			return orchestration.ErrGroupBusy
		}
		parent, err := get(tx.inner, g.ParentID)
		if errors.Is(err, queue.ErrJobNotFound) {
			return orchestration.ErrGroupBusy
		}
		if err != nil {
			return err
		}
		if parent.State != queue.JobDone {
			return orchestration.ErrGroupBusy
		}
		if group.Batch != nil {
			lease, err := get(tx.inner, joinBatchJobID(g.ID))
			if err != nil {
				return err
			}
			if lease.State == queue.JobReady || lease.State == queue.JobRunning {
				return orchestration.ErrGroupBusy
			}
			if err := tx.inner.Delete("join_groups", group); err != nil {
				return err
			}
			released = true
			return nil
		}
		rows, err := joinMembers(tx.inner, g.ID)
		if err != nil {
			return err
		}
		if len(rows) != group.Expected {
			return errors.New("memory join: inconsistent membership")
		}
		for _, row := range rows {
			if row.Sequence == 0 {
				return errors.New("memory join: missing terminal receipt")
			}
			childGroup, err := tx.inner.First("join_groups", "parent", row.ID)
			if err != nil {
				return err
			}
			if childGroup != nil {
				return orchestration.ErrGroupBusy
			}
			if err := tx.inner.Delete("join_children", &row); err != nil {
				return err
			}
		}
		if err := tx.inner.Delete("join_groups", group); err != nil {
			return err
		}
		released = true
		return nil
	})
	return released && err == nil, err
}

var _ orchestration.TreeLifecycle = (*JoinStore)(nil)

// CancelTree fences the root and all retained descendants in one memdb
// transaction. Unlike durable backends, no partially committed intent
// needs recovery: cancellation either commits entirely or rolls back.
func (s *JoinStore) CancelTree(ctx context.Context, id, kind, version, reason string) error {
	if !validText(id, 128) || strings.HasPrefix(id, "child:") || strings.HasPrefix(id, "dag:") ||
		!validText(kind, 255) || strings.HasSuffix(kind, ".*") || !validText(version, 128) ||
		!validText(reason, 2048) || !utf8.ValidString(reason) {
		return errors.New("memory join: invalid tree cancellation")
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		root, err := get(tx.inner, id)
		if err != nil {
			return err
		}
		if root.Kind != kind || root.Version != version {
			return queue.ErrJobNotFound
		}
		switch root.State {
		case queue.JobReady, queue.JobRunning:
			if _, err := s.base.CancelJobsInTransaction(tx, []string{id}, reason); err != nil {
				return err
			}
		case queue.JobCancelled:
			// A repeated cancellation retains the first reason.
			if root.LastError != "" {
				reason = root.LastError
			}
		case queue.JobFailed:
			// Preserve the original failure while cancelling descendants.
		default:
			return queue.ErrJobNotActive
		}
		stack := []string{id}
		seen := map[string]bool{id: true}
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			parent := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			it, err := tx.inner.Get("join_groups", "parent", parent)
			if err != nil {
				return err
			}
			var groups []joinGroup
			for v := it.Next(); v != nil; v = it.Next() {
				groups = append(groups, *v.(*joinGroup))
			}
			for _, group := range groups {
				if _, err := s.cancelGroup(ctx, tx, group, reason); err != nil {
					return err
				}
				if group.Batch != nil {
					// Replay-safe batch members cannot own descendants.
					continue
				}
				for i := 0; i < group.Expected; i++ {
					child := group.ChildID(i)
					if seen[child] {
						return errors.New("memory join: invalid tree lineage")
					}
					seen[child] = true
					stack = append(stack, child)
				}
			}
		}
		return nil
	})
}

// In-memory tree cancellation never leaves a partially committed intent.
func (s *JoinStore) RunTreeRecovery(ctx context.Context, _ func(error)) {
	<-ctx.Done()
}

// ReleaseUnstarted and Advance cannot commit terminal transitions.
func (w joinWorker) ReleaseUnstarted(ctx context.Context, job queue.Job) error {
	return w.join.base.ReleaseUnstarted(ctx, job)
}

func (w joinWorker) SupportsContinuation() bool { return true }

func (w joinWorker) Advance(ctx context.Context, job queue.Job, change queue.Transition, lease time.Duration) (queue.Job, error) {
	return w.join.base.Advance(ctx, job, change, lease)
}
