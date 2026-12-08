package memory

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

type JoinStore struct {
	base *Store
}

type joinGroup struct {
	orchestration.Group
	Expected, Finished, Successes, Threshold, DecisionAt int
	Satisfied                                             bool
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
	if err := tx.inner.Insert("join_groups", &group); err != nil {
		return err
	}
	for i, job := range jobs {
		child := joinChild{ID: job.ID, GroupID: g.ID, Position: i}
		if err := tx.inner.Insert("join_children", &child); err != nil {
			return err
		}
		if err := s.base.Enqueue(context.Background(), tx, job); err != nil {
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

func joinDecision(g joinGroup) (bool, bool) {
	switch g.Policy {
	case queue.WaitAll:
		return g.Finished == g.Expected, g.Finished == g.Expected
	case queue.WaitAny, queue.WaitProgress:
		return g.Finished > 0, g.Finished > 0
	case queue.WaitFirstSuccess, queue.WaitQuorum:
		if g.Successes >= g.Threshold {
			return true, true
		}
		if g.Successes+g.Expected-g.Finished < g.Threshold {
			return true, false
		}
	}
	return false, false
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
	newDecision := false
	if group.DecisionAt == 0 {
		if ready, satisfied := joinDecision(group); ready {
			group.DecisionAt, group.Satisfied = group.Finished, satisfied
			newDecision = true
		}
	}
	if err := tx.inner.Insert("join_groups", &group); err != nil {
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
	return s.base.EmitEvent(ctx, tx, group.ParentID, key, payload)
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
	composed, err := change.WithTerminalEffect(func(tx queue.Transaction) error {
		return w.join.terminal(ctx, tx, job.ID, false, false, "")
	})
	if err != nil {
		return err
	}
	return w.join.base.Apply(ctx, job, composed)
}

func (w joinWorker) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("memory join: failure cause required")
	}
	return w.join.base.FailWithEffect(ctx, job, cause, func(tx queue.Transaction) error {
		return w.join.terminal(ctx, tx, job.ID, true, false, cause.Error())
	})
}

func (w joinWorker) ReadySignal() <-chan struct{} { return w.join.base.ReadySignal() }
