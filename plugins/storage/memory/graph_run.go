package memory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

var _ dag.RunLeaseStore = (*GraphStore)(nil)

type graphRetry struct {
	attempts int
	at       time.Time
}

func (s *GraphStore) WithRunLease(kind, version string) dag.RunLeaseStore {
	if !validText(kind, 255) || !strings.HasSuffix(kind, ".~dag-run") || !validText(version, 128) {
		return nil
	}
	bound := *s
	bound.runKind, bound.runVersion = kind, version
	return &bound
}

func graphRunJobID(run string) string { return "dag-run:" + run }

func isGraphRunJob(job queue.Job) bool {
	run, ok := strings.CutPrefix(job.ID, "dag-run:")
	return ok && run == job.Subject && strings.HasSuffix(job.Kind, ".~dag-run")
}

func (s *GraphStore) admitRun(ctx context.Context, tx *transaction, run *graphRun, specs []model.NodeSpec) error {
	lease := queue.Job{ID: graphRunJobID(run.ID), Kind: s.runKind, Version: s.runVersion, Subject: run.ID, ReadyAt: specs[0].Job.ReadyAt}
	prefix := strings.TrimSuffix(s.runKind, "~dag-run")
	for _, spec := range specs {
		job := spec.Job
		if job.Subject != run.ID || job.Version != s.runVersion || job.Kind == lease.Kind || !strings.HasPrefix(job.Kind, prefix) {
			return errors.New("dag memory: invalid graph lease route")
		}
		if job.ReadyAt.Before(lease.ReadyAt) {
			lease.ReadyAt = job.ReadyAt
		}
	}
	if err := s.base.Enqueue(ctx, tx, lease); err != nil {
		return err
	}
	return putGraphRun(tx, run)
}

func (s *GraphStore) loadLeasedGraph(tx *memdb.Txn, lease queue.Job) (graphRun, error) {
	if lease.Kind != s.runKind || lease.Version != s.runVersion || !isGraphRunJob(lease) {
		return graphRun{}, queue.ErrLeaseLost
	}
	owned, err := fenced(&transaction{inner: tx}, lease, time.Now().UTC())
	if err != nil {
		return graphRun{}, err
	}
	if owned.Kind != lease.Kind || owned.Version != lease.Version || owned.Subject != lease.Subject {
		return graphRun{}, queue.ErrLeaseLost
	}
	run, err := loadGraph(tx, lease.Subject)
	if err != nil {
		return graphRun{}, err
	}
	if !run.Leased || !run.Sealed {
		return graphRun{}, queue.ErrLeaseLost
	}
	return run, nil
}

func (s *GraphStore) LoadRun(ctx context.Context, lease queue.Job) (dag.RunState, error) {
	if err := ctx.Err(); err != nil {
		return dag.RunState{}, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	run, err := s.loadLeasedGraph(tx, lease)
	if err != nil {
		return dag.RunState{}, err
	}
	state := dag.RunState{MaxParallel: run.MaxParallel, Revision: run.Revision, Nodes: make([]dag.RunNode, 0, run.Count)}
	var badNode bool
	err = visitGraphNodes(tx, run, func(n graphNode) {
		if badNode || n.RunID != run.ID || n.Position != len(state.Nodes) {
			badNode = true
			return
		}
		out := dag.RunNode{ID: n.NodeID, RunCheckpoint: dag.RunCheckpoint{
			JobID: n.ID, Status: nodeStatuses[n.Status], Remaining: int(n.Remaining), Error: n.Error,
		}}
		if n.Status == nodePending {
			if n.Job == nil {
				badNode = true
				return
			}
			out.Job = cloneJob(n.Job.job(n.ID))
			if len(n.Parents) > 0 {
				out.Parents = make([]int, len(n.Parents))
				for i, parent := range n.Parents {
					out.Parents[i] = parent.Position
				}
			}
			if n.Job.Retry != nil {
				out.Attempts, out.RetryAt = n.Job.Retry.attempts, n.Job.Retry.at
			}
		}
		if n.Status == nodeSucceeded {
			if n.Completed == nil || len(n.Completed.Result) == 0 {
				badNode = true
				return
			}
			out.Result = slices.Clone(n.Completed.Result)
		}
		state.Nodes = append(state.Nodes, out)
	})
	if err != nil {
		return dag.RunState{}, err
	}
	if badNode || len(state.Nodes) != run.Count {
		return dag.RunState{}, errors.New("dag memory: invalid leased graph state")
	}
	return state, nil
}

func (s *GraphStore) CheckpointRun(ctx context.Context, lease queue.Job, revision int64, changes []dag.RunCheckpoint) error {
	if revision < 0 || len(changes) < 1 || len(changes) > 1000 {
		return errors.New("dag memory: invalid leased graph checkpoint")
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := &graphWrite{transaction: raw.(*transaction), leased: true}
		run, err := s.loadLeasedGraph(tx.inner, lease)
		if err != nil {
			return err
		}
		if run.Revision != revision {
			return queue.ErrLeaseLost
		}
		seen := make(map[string]struct{}, len(changes))
		for _, change := range changes {
			_, duplicate := seen[change.JobID]
			if duplicate || change.JobID == "" || change.Remaining < 0 || change.Remaining > run.Count || change.Attempts < 0 ||
				(change.Status == dag.Succeeded) != (len(change.Result) > 0) {
				return errors.New("dag memory: invalid leased node checkpoint")
			}
			seen[change.JobID] = struct{}{}
			node, err := tx.loadNode(change.JobID)
			if errors.Is(err, model.ErrGraphAbsent) {
				return queue.ErrLeaseLost
			}
			if err != nil {
				return err
			}
			if node.RunID != run.ID || node.Status != nodePending || node.Job == nil {
				return queue.ErrLeaseLost
			}
			node.Remaining, node.Error = uint16(change.Remaining), change.Error
			switch change.Status {
			case dag.Pending:
				if change.Attempts != 0 || !change.RetryAt.IsZero() || node.Job.Retry != nil {
					job := *node.Job
					job.Retry = &graphRetry{attempts: change.Attempts, at: change.RetryAt}
					node.Job = &job
				}
			case dag.Succeeded:
				node.Status = nodeSucceeded
				node.Completed = &record{State: queue.JobDone, Result: slices.Clone(change.Result)}
			case dag.Failed:
				node.Status = nodeFailed
			case dag.Blocked:
				node.Status = nodeBlocked
			default:
				return errors.New("dag memory: invalid leased node status")
			}
			if node.Status != nodePending {
				node.Job = nil
				run.Terminal++
			}
			if err := tx.putNode(node); err != nil {
				return err
			}
		}
		run.Revision++
		return putGraphRun(tx.transaction, &run)
	})
}

func endGraphRun(raw *transaction, run *graphRun, status nodeStatus, reason string) error {
	if !run.Leased {
		return errors.New("dag memory: invalid leased graph termination")
	}
	if run.Terminal == run.Count {
		return nil
	}
	tx := &graphWrite{transaction: raw, leased: true}
	var nodes []graphNode
	if err := visitGraphNodes(tx.inner, *run, func(node graphNode) {
		if node.Status == nodePending {
			nodes = append(nodes, node)
		}
	}); err != nil {
		return err
	}
	if len(nodes)+run.Terminal != run.Count {
		return errors.New("dag memory: inconsistent leased graph counters")
	}
	for _, node := range nodes {
		node.Status, node.Error, node.Job = status, reason, nil
		if err := tx.putNode(node); err != nil {
			return err
		}
	}
	run.Terminal = run.Count
	return putGraphRun(tx.transaction, run)
}
