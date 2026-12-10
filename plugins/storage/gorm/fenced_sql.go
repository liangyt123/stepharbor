package gorm

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/src/queue"
)

// execFixed builds only the SQL and bound variables using GORM's portable
// dialect binder, then executes on the active native connection/transaction.
// Private queue rows have no model hooks. Keep the same logger (including
// parameter filtering) so profiling and error reporting remain visible.
func execFixed(tx *gorm.DB, query string, args ...any) (rows int64, err error) {
	if tx.Error != nil {
		return 0, tx.Error
	}
	if tx.DryRun {
		r := tx.Exec(query, args...)
		return r.RowsAffected, r.Error
	}
	ctx := tx.Statement.Context
	if ctx == nil {
		ctx = context.Background()
	}
	begin := time.Now()
	stmt := &gorm.Statement{DB: tx, Context: ctx}
	clause.Expr{SQL: query, Vars: args}.Build(stmt)
	sqlText := stmt.SQL.String()
	result, err := tx.Statement.ConnPool.ExecContext(ctx, sqlText, stmt.Vars...)
	if err == nil {
		rows, err = result.RowsAffected()
	}
	if err != nil && tx.TranslateError {
		if translator, ok := tx.Dialector.(interface{ Translate(error) error }); ok {
			err = translator.Translate(err)
		}
	}
	tx.Logger.Trace(ctx, begin, func() (string, int64) {
		query, vars := sqlText, stmt.Vars
		if filter, ok := tx.Logger.(interface {
			ParamsFilter(context.Context, string, ...interface{}) (string, []interface{})
		}); ok {
			query, vars = filter.ParamsFilter(ctx, query, vars...)
		}
		return tx.Dialector.Explain(query, vars...), rows
	}, err)
	return rows, err
}

const liveFence = " WHERE id = ? AND state = ? AND fence = ? AND lease_until > ?"

func fencedUpdate(tx *gorm.DB, table, set string, values []any, job queue.Job, now time.Time) (int64, error) {
	args := make([]any, 0, len(values)+5)
	args = append(args, clause.Table{Name: table})
	args = append(args, values...)
	args = append(args, job.ID, "running", job.Fence, now)
	return execFixed(tx, "UPDATE ? SET "+set+liveFence, args...)
}

func bulkFencedUpdate(tx *gorm.DB, table, set string, values []any, items []queue.ApplyItem, ids []int, now time.Time) (int64, error) {
	args := make([]any, 0, len(values)+3+2*len(ids))
	args = append(args, clause.Table{Name: table})
	args = append(args, values...)
	args = append(args, "running", now)
	predicates := make([]string, 0, len(ids))
	for _, i := range ids {
		predicates = append(predicates, "(id = ? AND fence = ?)")
		args = append(args, items[i].Job.ID, items[i].Job.Fence)
	}
	return execFixed(tx, "UPDATE ? SET "+set+" WHERE state = ? AND lease_until > ? AND ("+strings.Join(predicates, " OR ")+")", args...)
}

// The private result table has no generated fields or hooks. Keep inserts in
// the same transaction as fenced changes and their effects.
func insertResults(tx *gorm.DB, table string, results []resultRow) error {
	if len(results) == 0 {
		return nil
	}
	args := make([]any, 0, 1+2*len(results))
	args = append(args, clause.Table{Name: table})
	values := make([]string, 0, len(results))
	for _, row := range results {
		values = append(values, "(?, ?)")
		args = append(args, row.JobID, row.Payload)
	}
	_, err := execFixed(tx, "INSERT INTO ? (job_id, payload) VALUES "+strings.Join(values, ", "), args...)
	return err
}
