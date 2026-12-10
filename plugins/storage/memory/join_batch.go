package memory

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

var _ orchestration.BatchLeaseBackend = (*JoinStore)(nil)

// Each checkpoint copies the group's slot array. A wider batch amortizes
// large copies while the executor still bounds the write age and result bytes.
const joinBatchCheckpointOutcomes = 128

// A leased group owns its member states in declaration order. A write copies
// the slot array and replaces changed members in the same transaction as the
// join counters and event. Published work and receipts remain immutable.
type joinBatch struct {
	revision int64
	members  []joinBatchMember
}

type joinBatchMember struct {
	work    *joinBatchWork
	receipt *joinBatchReceipt
}

type joinBatchWork struct {
	job      queue.Job
	attempts int
	retryAt  time.Time
}

type joinBatchReceipt struct {
	queue.ChildReceipt
	sequence int
}

func (s *JoinStore) WithBatchLease(kind, version string) orchestration.BatchLeaseBackend {
	if !validText(kind, 255) || !strings.HasSuffix(kind, ".~join-run") || !validText(version, 128) {
		return nil
	}
	bound := *s
	bound.batchKind, bound.batchVersion = kind, version
	return &bound
}

func joinBatchJobID(group string) string { return "join-run:" + group }

func isJoinBatchJob(job queue.Job) bool {
	id, ok := strings.CutPrefix(job.ID, "join-run:")
	return ok && id == job.Subject && strings.HasSuffix(job.Kind, ".~join-run")
}

func joinBatchChildPosition(id string) (string, int, bool) {
	rest, ok := strings.CutPrefix(id, "child:")
	if !ok || len(rest) < 66 || rest[64] != ':' {
		return "", 0, false
	}
	index := rest[65:]
	if len(index) > 3 || index[0] < '0' || index[0] > '9' || (len(index) > 1 && index[0] == '0') {
		return "", 0, false
	}
	position, err := strconv.Atoi(index)
	return rest[:64], position, err == nil
}

func (s *JoinStore) spawnLeasedBatch(tx *transaction, group joinGroup, jobs []queue.Job) error {
	batch := &joinBatch{members: make([]joinBatchMember, len(jobs))}
	lease := queue.Job{ID: joinBatchJobID(group.ID), Kind: s.batchKind, Version: s.batchVersion, Subject: group.ID, ReadyAt: jobs[0].ReadyAt}
	prefix := strings.TrimSuffix(s.batchKind, "~join-run")
	for i, job := range jobs {
		if !validEnqueuedJob(job) || job.Version != lease.Version || job.Kind == lease.Kind || !strings.HasPrefix(job.Kind, prefix) {
			return errors.New("memory join: invalid leased child route")
		}
		if _, err := get(tx.inner, job.ID); err == nil {
			return errors.New("queue memory: duplicate job")
		} else if !errors.Is(err, queue.ErrJobNotFound) {
			return err
		}
		if job.ReadyAt.Before(lease.ReadyAt) {
			lease.ReadyAt = job.ReadyAt
		}
		batch.members[i].work = &joinBatchWork{job: initialJob(cloneJob(job))}
	}
	if err := s.base.Enqueue(context.Background(), tx, lease); err != nil {
		return err
	}
	group.Batch = batch
	return tx.inner.Insert("join_groups", &group)
}

func readJoinBatch(tx *memdb.Txn, id string) (joinGroup, error) {
	v, err := tx.First("join_groups", "id", id)
	if err != nil {
		return joinGroup{}, err
	}
	if v == nil {
		return joinGroup{}, queue.ErrLeaseLost
	}
	group := *v.(*joinGroup)
	if group.Batch == nil || group.Policy != queue.WaitAll || len(group.Batch.members) != group.Expected {
		return joinGroup{}, queue.ErrLeaseLost
	}
	return group, nil
}

func (s *JoinStore) loadLeasedBatch(tx *transaction, lease queue.Job) (joinGroup, error) {
	if lease.Kind != s.batchKind || lease.Version != s.batchVersion || !isJoinBatchJob(lease) {
		return joinGroup{}, queue.ErrLeaseLost
	}
	holder, err := fenced(tx, lease, time.Now().UTC())
	if err != nil {
		return joinGroup{}, err
	}
	if holder.Kind != lease.Kind || holder.Version != lease.Version || holder.Subject != lease.Subject {
		return joinGroup{}, queue.ErrLeaseLost
	}
	return readJoinBatch(tx.inner, lease.Subject)
}

func (s *JoinStore) LoadRun(ctx context.Context, lease queue.Job) (dag.RunState, error) {
	if err := ctx.Err(); err != nil {
		return dag.RunState{}, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	group, err := s.loadLeasedBatch(&transaction{inner: tx}, lease)
	if err != nil {
		return dag.RunState{}, err
	}
	pending := group.Expected - group.Finished
	state := dag.RunState{
		MaxParallel:        group.Expected,
		Revision:           group.Batch.revision,
		Nodes:              make([]dag.RunNode, 0, pending),
		CheckpointOutcomes: joinBatchCheckpointOutcomes,
	}
	for _, member := range group.Batch.members {
		if work := member.work; work != nil {
			state.Nodes = append(state.Nodes, dag.RunNode{ID: work.job.ID, Job: cloneJob(work.job),
				RunCheckpoint: dag.RunCheckpoint{JobID: work.job.ID, Status: dag.Pending, Attempts: work.attempts, RetryAt: work.retryAt}})
		}
	}
	if len(state.Nodes) != pending {
		return dag.RunState{}, errors.New("memory join: inconsistent remaining batch members")
	}
	return state, nil
}

func (s *JoinStore) CheckpointRun(ctx context.Context, lease queue.Job, revision int64, changes []dag.RunCheckpoint) error {
	if revision < 0 || len(changes) == 0 || len(changes) > joinBatchCheckpointOutcomes {
		return errors.New("memory join: invalid batch checkpoint size or revision")
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		group, err := s.loadLeasedBatch(tx, lease)
		if err != nil {
			return err
		}
		if group.Batch.revision != revision {
			return queue.ErrLeaseLost
		}
		cursor := group.Finished
		group.Batch = &joinBatch{revision: revision + 1, members: slices.Clone(group.Batch.members)}
		var seen [(orchestration.MaxChildren + 63) / 64]uint64
		for _, change := range changes {
			gid, position, ok := joinBatchChildPosition(change.JobID)
			if !ok || gid != group.ID || position >= group.Expected {
				return queue.ErrLeaseLost
			}
			bit := uint64(1) << (position % 64)
			if seen[position/64]&bit != 0 {
				return errors.New("memory join: duplicate batch member checkpoint")
			}
			seen[position/64] |= bit
			member := &group.Batch.members[position]
			if member.work == nil || member.work.job.ID != change.JobID {
				return queue.ErrLeaseLost
			}
			if change.Remaining != 0 || change.Attempts <= member.work.attempts ||
				(change.Status == dag.Succeeded) != (len(change.Result) > 0) ||
				(change.Status == dag.Pending) == change.RetryAt.IsZero() {
				return errors.New("memory join: invalid batch member checkpoint")
			}
			switch change.Status {
			case dag.Pending:
				work := *member.work
				work.attempts, work.retryAt = change.Attempts, change.RetryAt
				member.work = &work
			case dag.Succeeded, dag.Failed:
				group.recordBatchMember(position, change.Status == dag.Failed, false, change.Error, slices.Clone(change.Result))
			default:
				return errors.New("memory join: invalid batch member status")
			}
		}
		return s.saveJoinProgress(ctx, tx, &group, cursor)
	})
}

func (g *joinGroup) recordBatchMember(position int, failed, cancelled bool, reason string, result []byte) {
	member := &g.Batch.members[position]
	g.Finished++
	if !failed {
		g.Successes++
	}
	member.receipt = &joinBatchReceipt{
		ChildReceipt: queue.ChildReceipt{ID: member.work.job.ID, Index: position, Failed: failed, Cancelled: cancelled, Error: reason, Payload: result},
		sequence:     g.Finished,
	}
	member.work = nil
}

func (s *JoinStore) endJoinBatch(ctx context.Context, tx *transaction, group joinGroup, cancelled bool, reason string) (int, error) {
	cursor := group.Finished
	if cursor == group.Expected {
		return 0, nil
	}
	group.Batch = &joinBatch{revision: group.Batch.revision + 1, members: slices.Clone(group.Batch.members)}
	for i, member := range group.Batch.members {
		if member.work != nil {
			group.recordBatchMember(i, true, cancelled, reason, nil)
		}
	}
	if group.Finished != group.Expected {
		return 0, errors.New("memory join: missing batch terminal receipt")
	}
	return group.Finished - cursor, s.saveJoinProgress(ctx, tx, &group, cursor)
}

func batchReceipts(group joinGroup, after int, completionOrder bool) ([]queue.ChildReceipt, error) {
	out := make([]queue.ChildReceipt, group.Finished-after)
	n := 0
	for _, member := range group.Batch.members {
		if r := member.receipt; r != nil && r.sequence > after {
			i := n
			if completionOrder {
				i = r.sequence - after - 1
			}
			if i >= len(out) || out[i].ID != "" {
				return nil, errors.New("memory join: inconsistent batch receipt sequence")
			}
			out[i] = r.ChildReceipt
			out[i].Payload = slices.Clone(r.Payload)
			n++
		}
	}
	if n != len(out) {
		return nil, errors.New("memory join: incomplete batch receipts")
	}
	return out, nil
}
