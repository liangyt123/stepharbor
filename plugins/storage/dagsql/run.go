package dagsql

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *Store) WithRunLease(kind, version string) dag.RunLeaseStore {
	if s.base.DB.Dialector.Name() != "postgres" {
		return nil
	}
	bound := *s
	bound.runKind, bound.runVersion = kind, version
	return &bound
}

func runJobID(run string) string { return "dag-run:" + run }

func isRunJob(job queue.Job) bool { return job.ID == runJobID(job.Subject) }

func (s *Store) LoadRun(ctx context.Context, lease queue.Job) (dag.RunState, error) {
	var state dag.RunState
	if !isRunJob(lease) || lease.Fence == 0 {
		return state, queue.ErrLeaseLost
	}
	db := s.base.DB.WithContext(ctx)
	var run runRow
	err := db.Table("? AS graph", clause.Table{Name: s.runs}).Select("graph.count", "graph.max_parallel", "graph.revision").
		Joins("JOIN ? AS lease ON lease.id = ?", clause.Table{Name: s.jobTable}, lease.ID).
		Where("graph.id = ? AND graph.leased AND graph.sealed AND lease.state = 'running' AND lease.fence = ? AND lease.lease_until > clock_timestamp()", lease.Subject, lease.Fence).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return state, queue.ErrLeaseLost
	}
	if err != nil {
		return state, err
	}
	var rows []struct {
		ID, NodeID          string
		Job, Output         []byte
		Status              dag.Status
		Remaining, Attempts int
		RetryAt             *time.Time
	}
	err = db.Table("? AS node", clause.Table{Name: s.nodes}).
		Select("node.id, node.node_id, node.job, node.status, node.remaining, node.attempts, node.retry_at, result.payload AS output").
		Joins("LEFT JOIN ? AS result ON result.job_id = node.id", clause.Table{Name: s.resultTable}).
		Where("node.run_id = ?", lease.Subject).Order("node.position").Find(&rows).Error
	if err != nil {
		return state, err
	}
	if len(rows) != run.Count {
		return state, errors.New("dag sql: missing leased graph nodes")
	}
	state.MaxParallel = run.MaxParallel
	state.Revision = run.Revision
	state.Nodes = make([]dag.RunNode, len(rows))
	positions := make(map[string]int, len(rows))
	for i, row := range rows {
		positions[row.ID] = i
		node := &state.Nodes[i]
		node.ID = row.NodeID
		node.RunCheckpoint = dag.RunCheckpoint{JobID: row.ID, Status: row.Status, Remaining: row.Remaining, Result: row.Output, Attempts: row.Attempts}
		if row.RetryAt != nil {
			node.RetryAt = *row.RetryAt
		}
		if row.Status == dag.Succeeded && len(row.Output) == 0 {
			return state, errors.New("dag sql: missing leased graph result")
		}
		if row.Status == dag.Pending {
			if err := codec.UnmarshalRecord(row.Job, &node.Job); err != nil {
				return state, err
			}
			if node.Job.ID != row.ID || node.Job.Subject != lease.Subject {
				return state, errors.New("dag sql: invalid leased node identity")
			}
		}
	}
	var edges []edgeRow
	err = db.Table("? AS edge", clause.Table{Name: s.edges}).Select("edge.parent_id, edge.child_id").
		Joins("JOIN ? AS child ON child.id = edge.child_id", clause.Table{Name: s.nodes}).
		Where("child.run_id = ?", lease.Subject).Order("edge.position").Find(&edges).Error
	if err != nil {
		return state, err
	}
	for _, edge := range edges {
		p, ok := positions[edge.ParentID]
		c, found := positions[edge.ChildID]
		if !ok || !found || p >= c {
			return state, errors.New("dag sql: invalid leased graph edge")
		}
		state.Nodes[c].Parents = append(state.Nodes[c].Parents, p)
	}
	return state, nil
}

// The lease row is locked before checking membership and changing the run.
// An expired owner cannot publish any part of a checkpoint, including results.
func (s *Store) CheckpointRun(ctx context.Context, lease queue.Job, revision int64, changes []dag.RunCheckpoint) error {
	if !isRunJob(lease) || lease.Fence == 0 || revision < 0 || len(changes) == 0 || len(changes) > 1000 {
		return queue.ErrLeaseLost
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		if seen[change.JobID] || change.JobID == "" || change.Remaining < 0 || change.Attempts < 0 ||
			(change.Status == dag.Succeeded) != (len(change.Result) > 0) {
			return errors.New("dag sql: invalid leased graph checkpoint")
		}
		switch change.Status {
		case dag.Pending, dag.Succeeded, dag.Failed, dag.Blocked:
		default:
			return errors.New("dag sql: invalid leased graph checkpoint status")
		}
		seen[change.JobID] = true
	}
	payload, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	nodes := clause.Table{Name: s.nodes}
	var ack struct {
		ID   string
		Done bool
	}
	err = s.base.DB.WithContext(ctx).Raw(`WITH lease AS (
		SELECT id FROM ? WHERE id = ? AND state = 'running' AND fence = ? AND lease_until > clock_timestamp() FOR UPDATE
	), changes AS (
		SELECT * FROM jsonb_to_recordset(?::jsonb) AS d(id text, status text, remaining int, result text,
			error text, attempts int, retry_at timestamptz)
	), checkpoint AS (
		UPDATE ? AS graph SET revision = graph.revision + 1,
			terminal = graph.terminal + (SELECT count(*) FROM changes WHERE status <> 'pending')
		FROM lease WHERE graph.id = ? AND graph.leased AND graph.sealed AND graph.revision = ? AND NOT EXISTS (
			SELECT 1 FROM changes d LEFT JOIN ? AS n ON n.id = d.id AND n.run_id = ? AND n.status = 'pending'
			WHERE n.id IS NULL
		) RETURNING graph.id, graph.terminal = graph.count AS done
	), updated AS (
		UPDATE ? AS n SET status = d.status, remaining = d.remaining, error = d.error, attempts = d.attempts,
			retry_at = NULLIF(d.retry_at, '0001-01-01 00:00:00+00'::timestamptz),
			job = CASE WHEN d.status = 'pending' THEN n.job ELSE NULL END
		FROM changes d, checkpoint WHERE n.id = d.id
		RETURNING n.id, n.status, d.result
	), outputs AS (
		INSERT INTO ? (job_id, payload) SELECT id, decode(result, 'base64') FROM updated WHERE status = 'succeeded'
	) SELECT id, done FROM checkpoint`, clause.Table{Name: s.jobTable}, lease.ID, lease.Fence,
		string(payload), clause.Table{Name: s.runs}, lease.Subject, revision, nodes, lease.Subject, nodes, clause.Table{Name: s.resultTable}).Scan(&ack).Error
	if err != nil {
		return err
	}
	if ack.ID == "" {
		return queue.ErrLeaseLost
	}
	// Only a terminal checkpoint wakes graph waiters. Workers wait on their
	// own leases and local rolling ready queues.
	if ack.Done {
		s.results.NotifyResult(lease.Subject)
	}
	return nil
}

func (s *Store) cancelRun(ctx context.Context, id, reason string) error {
	err := s.base.Transact(ctx, func(transaction queue.Transaction) error {
		if _, err := s.base.CancelJobsInTransaction(transaction, []string{runJobID(id)}, reason); err != nil {
			return err
		}
		_, err := s.endRun(transaction.(*gorm.DB), id, dag.Cancelled, reason)
		return err
	})
	if err == nil {
		s.results.NotifyResult(id)
	}
	return err
}

// The caller already holds the run's queue job lock.
func (s *Store) endRun(tx *gorm.DB, id string, status dag.Status, reason string) (string, error) {
	run, err := s.lockRun(tx, id)
	if err != nil {
		return "", err
	}
	if !run.Leased || !run.Sealed {
		return "", errors.New("dag sql: invalid leased run terminal transition")
	}
	if run.Terminal == run.Count {
		return "", nil
	}
	result := tx.Table(s.nodes).Where("run_id = ? AND status = ?", id, dag.Pending).
		Updates(map[string]any{"status": status, "error": reason, "job": nil})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != int64(run.Count-run.Terminal) {
		return "", errors.New("dag sql: invalid leased graph counters")
	}
	return id, tx.Table(s.runs).Where("id = ?", id).UpdateColumn("terminal", run.Count).Error
}
