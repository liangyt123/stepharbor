package gorm

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/src/queue"
)

// PostgreSQL releases these row locks only after the UPDATE and RETURNING
// complete. Order the returned jobs separately from the lock acquisition.
func claimPostgres(db *gorm.DB, table, kind, version string, limit int, lease time.Duration) ([]queue.Job, error) {
	now := time.Now().UTC()
	target := clause.Table{Name: table}
	predicate, arg := kindPredicate(kind)
	var rows []jobRow
	err := db.Raw(`WITH candidates AS (
		SELECT id FROM ? WHERE `+predicate+claimable+`
		ORDER BY ready_at, id LIMIT ? FOR UPDATE SKIP LOCKED
	), claimed AS (
		UPDATE ? AS job SET state = 'running', fence = job.fence + 1,
			attempt = job.attempt + 1, lease_until = ?
		FROM candidates WHERE job.id = candidates.id
		RETURNING job.id, job.kind, job.version, job.subject, job.trace_parent, job.trace_state,
			job.payload, job.state, job.ready_at, job.lease_until, job.fence, job.attempt,
			job.replay_count, job.generation, job.wait_key, job.wait_until
	) SELECT * FROM claimed ORDER BY ready_at, id`, target, arg, version, "ready", now, "running", now, limit, target, now.Add(lease)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	jobs := make([]queue.Job, len(rows))
	for i, row := range rows {
		jobs[i] = rowToJob(row)
	}
	return jobs, nil
}

// The result INSERT and lease transition are one atomic statement. An
// expired fence produces no result; a failed insert rolls back the fence.
func completePostgres(db *gorm.DB, tables queue.TableNames, job queue.Job, result []byte) error {
	rows, err := execFixed(db, "WITH completed AS (UPDATE ? SET "+completeAssignment+liveFence+" RETURNING id) "+
		"INSERT INTO ? (job_id, payload) SELECT id, ? FROM completed",
		clause.Table{Name: tables.Jobs}, "done", "", "", []byte{}, job.ID, "running", job.Fence, time.Now().UTC(),
		clause.Table{Name: tables.Results}, result)
	if err == nil && rows != 1 {
		return queue.ErrLeaseLost
	}
	return err
}
