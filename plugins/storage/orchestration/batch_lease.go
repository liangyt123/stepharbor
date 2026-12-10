package orchestration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/orchestration"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *SQL) WithBatchLease(kind, version string) orchestration.BatchLeaseBackend {
	if s.base.DB.Dialector.Name() != "postgres" || s.base.EnableOutbox || !strings.HasSuffix(kind, ".~join-run") || version == "" {
		return nil
	}
	bound := *s
	bound.batchKind, bound.batchVersion = kind, version
	return &bound
}

func batchJobID(group string) string { return "join-run:" + group }

func isBatchJob(job queue.Job) bool {
	return job.ID == batchJobID(job.Subject) && orchestration.ValidGroupID(job.Subject)
}

func (s *SQL) LoadRun(ctx context.Context, lease queue.Job) (dag.RunState, error) {
	var state dag.RunState
	if !isBatchJob(lease) || lease.Fence == 0 || lease.Kind != s.batchKind || lease.Version != s.batchVersion {
		return state, queue.ErrLeaseLost
	}
	db := s.base.DB.WithContext(ctx)
	var group groupRow
	err := db.Table("? AS batch", clause.Table{Name: s.groups}).Select("batch.expected", "batch.revision").
		Joins("JOIN ? AS lease ON lease.id = ?", clause.Table{Name: s.jobs}, lease.ID).
		Where("batch.id = ? AND batch.leased AND lease.state = 'running' AND lease.fence = ? AND lease.lease_until > clock_timestamp()", lease.Subject, lease.Fence).Take(&group).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return state, queue.ErrLeaseLost
	}
	if err != nil {
		return state, err
	}
	var rows []childRow
	err = db.Table(s.children).Select("id", "job", "terminal", "attempts", "retry_at").
		Where("group_id = ?", lease.Subject).Order("position").Find(&rows).Error
	if err != nil {
		return state, err
	}
	if len(rows) != group.Expected {
		return state, errors.New("orchestration: missing leased batch members")
	}
	state.MaxParallel, state.Revision = group.Expected, group.Revision
	state.Nodes = make([]dag.RunNode, 0, len(rows))
	for _, row := range rows {
		if row.Terminal {
			continue
		}
		node := dag.RunNode{ID: row.ID, RunCheckpoint: dag.RunCheckpoint{JobID: row.ID, Status: dag.Pending, Attempts: row.Attempts}}
		if row.RetryAt != nil {
			node.RetryAt = *row.RetryAt
		}
		if err := recordcodec.UnmarshalRecord(row.Job, &node.Job); err != nil {
			return state, err
		}
		if node.Job.ID != row.ID || node.Job.Version != lease.Version || node.Job.Kind == lease.Kind {
			return state, errors.New("orchestration: invalid leased child identity")
		}
		state.Nodes = append(state.Nodes, node)
	}
	return state, nil
}

// Queue-job locks precede the group lock, as in child completion and cancel.
// The final checkpoint also persists the parent's join event before commit.
func (s *SQL) CheckpointRun(ctx context.Context, lease queue.Job, revision int64, changes []dag.RunCheckpoint) error {
	if !isBatchJob(lease) || lease.Fence == 0 || revision < 0 || len(changes) == 0 || len(changes) > orchestration.MaxChildren {
		return queue.ErrLeaseLost
	}
	seen := make(map[string]bool, len(changes))
	for _, change := range changes {
		if seen[change.JobID] || change.JobID == "" || change.Remaining != 0 || change.Attempts < 0 ||
			(change.Status == dag.Succeeded) != (len(change.Result) > 0) ||
			(change.Status != dag.Pending && change.Status != dag.Succeeded && change.Status != dag.Failed) {
			return errors.New("orchestration: invalid leased batch checkpoint")
		}
		seen[change.JobID] = true
	}
	payload, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	children := clause.Table{Name: s.children}
	final := false
	err = s.base.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var group groupRow
		err := tx.Raw(`WITH lease AS (
			SELECT id FROM ? WHERE id = ? AND state = 'running' AND fence = ? AND lease_until > clock_timestamp() FOR UPDATE
		), changes AS (
			SELECT d.id, d.status, d.error, d.attempts, d.retry_at, decode(d.result, 'base64') AS result,
				sum((d.status <> 'pending')::int) OVER (ORDER BY child.position) AS seq
			FROM jsonb_to_recordset(?::jsonb) AS d(id text, status text, error text, attempts int, retry_at timestamptz, result text)
			JOIN ? AS child ON child.id = d.id AND child.group_id = ? AND NOT child.terminal
		), totals AS (
			SELECT count(*) AS matched, count(*) FILTER (WHERE status <> 'pending') AS done,
				count(*) FILTER (WHERE status = 'succeeded') AS succeeded FROM changes
		), checkpoint AS (
			UPDATE ? AS batch SET revision = batch.revision + 1, finished = batch.finished + totals.done,
				successes = batch.successes + totals.succeeded,
				decision_at = CASE WHEN batch.finished + totals.done = batch.expected THEN batch.expected ELSE batch.decision_at END,
				satisfied = batch.finished + totals.done = batch.expected
			FROM lease, totals WHERE batch.id = ? AND batch.leased AND batch.revision = ? AND totals.matched = ?
				AND batch.finished + totals.done <= batch.expected
			RETURNING batch.id, batch.parent_id, batch.deadline, batch.policy, batch.finished, batch.expected, totals.done
		), updated AS (
			UPDATE ? AS child SET attempts = d.attempts, retry_at = d.retry_at,
				terminal = d.status <> 'pending', failed = d.status = 'failed', error = d.error,
				sequence = CASE WHEN d.status = 'pending' THEN 0 ELSE checkpoint.finished - checkpoint.done + d.seq END,
				job = CASE WHEN d.status = 'pending' THEN child.job ELSE NULL END,
				result_size = COALESCE(octet_length(d.result), 0)
			FROM changes d, checkpoint WHERE child.id = d.id RETURNING child.id, d.result
		), outputs AS (
			INSERT INTO ? (job_id, payload) SELECT id, result FROM updated WHERE result IS NOT NULL
		) SELECT id, parent_id, deadline, policy, finished, expected FROM checkpoint`, clause.Table{Name: s.jobs}, lease.ID, lease.Fence,
			string(payload), children, lease.Subject, clause.Table{Name: s.groups}, lease.Subject, revision, len(changes), children,
			clause.Table{Name: s.results}).Scan(&group).Error
		if err != nil {
			return err
		}
		if group.ID == "" {
			return queue.ErrLeaseLost
		}
		if group.Finished == group.Expected {
			final = true
			return s.wake(tx, group)
		}
		return nil
	})
	if err == nil && final {
		// The final event can make the parent ready on this instance.
		s.base.Wakeup.Notify()
	}
	return err
}

// endBatch runs after the caller has fenced the batch queue job.
func (s *SQL) endBatch(tx *gorm.DB, id string, failed, cancelled bool, reason string) (int, error) {
	var group groupRow
	if err := tx.Table(s.groups).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND leased = ?", id, true).Take(&group).Error; err != nil {
		return 0, err
	}
	var ids []string
	if err := tx.Table(s.children).Where("group_id = ? AND terminal = ?", id, false).Order("position").Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if group.Finished+len(ids) != group.Expected {
		return 0, errors.New("orchestration: missing batch terminal receipts")
	}
	receipts := make([]terminalReceipt, len(ids))
	for i, id := range ids {
		receipts[i] = terminalReceipt{id: id}
	}
	return len(ids), s.recordTerminals(tx, group, receipts, failed, cancelled, reason)
}
