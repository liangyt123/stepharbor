package gorm

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

// errBulkFenceMismatch never escapes a successful transaction. A count
// mismatch cannot identify which fence was stale without RETURNING. Roll
// back the speculative transaction, then use individually fenced updates.
var errBulkFenceMismatch = errors.New("queue gorm: bulk transition fence mismatch")

const bulkPayloadBudget = 1 << 20

func transitionShape(t queue.Transition) int {
	if t.Complete {
		return 0
	}
	if t.KeepPayload {
		return 1
	}
	return 2
}

// applyBulk groups adjacent, primary-key-ordered transitions by update
// shape, preserving consistent lock acquisition order as much as possible.
// CASE and ordinary conditional UPDATE work across the supported SQL dialects.
// Bound variable payload size to avoid enormous SQL statements.
func applyBulk(tx *gorm.DB, t queue.TableNames, items []queue.ApplyItem, ids []int) error {
	results := make([]resultRow, 0, len(ids))
	for start := 0; start < len(ids); {
		shape := transitionShape(items[ids[start]].Transition)
		end := start + 1
		size := len(items[ids[start]].Transition.Payload)
		for end < len(ids) && transitionShape(items[ids[end]].Transition) == shape {
			n := len(items[ids[end]].Transition.Payload)
			if shape == 2 && (size > bulkPayloadBudget || n > bulkPayloadBudget-size) {
				break
			}
			size += n
			end++
		}
		if end-start == 1 {
			item := items[ids[start]]
			row, err := applyDirect(tx, t, item.Job, item.Transition)
			if errors.Is(err, queue.ErrLeaseLost) {
				return errBulkFenceMismatch
			}
			if err != nil {
				return err
			}
			if row != nil {
				results = append(results, *row)
			}
		} else {
			if err := applyBulkGroup(tx, t, items, ids[start:end], shape); err != nil {
				return err
			}
			if shape == 0 {
				for _, i := range ids[start:end] {
					item := items[i]
					if len(item.Transition.Result) > 0 {
						results = append(results, resultRow{JobID: item.Job.ID, Payload: item.Transition.Result})
					}
				}
			}
		}
		start = end
	}
	return insertResults(tx, t.Results, results)
}

func applyBulkGroup(tx *gorm.DB, t queue.TableNames, items []queue.ApplyItem, ids []int, shape int) error {
	now := time.Now().UTC()
	state := "ready"
	if shape == 0 {
		state = "done"
	}
	set := "state = ?, lease_until = NULL, attempt = 0, last_error = ?, wait_key = ?, wait_until = NULL"
	args := []any{state, "", ""}
	if shape == 0 {
		set += ", payload = ?"
		args = append(args, []byte{})
	} else {
		set += ", generation = generation + 1, fence = fence + 1, ready_at = ?, kind = ?"
		args = append(args, now, caseByID(items, ids, "kind", func(item queue.ApplyItem) any { return item.Transition.Next }))
		if shape == 2 {
			set += ", payload = ?"
			args = append(args, caseByID(items, ids, "payload", func(item queue.ApplyItem) any { return item.Transition.Payload }))
		}
	}
	rows, err := bulkFencedUpdate(tx, t.Jobs, set, args, items, ids, now)
	if err != nil {
		return err
	}
	if rows != int64(len(ids)) {
		return errBulkFenceMismatch
	}
	return nil
}

// column is an internal fixed schema identifier (kind or payload), never
// user input. ELSE column preserves the column's SQL type for binary data.
func caseByID(items []queue.ApplyItem, ids []int, column string, value func(queue.ApplyItem) any) any {
	var sql strings.Builder
	sql.WriteString("CASE id")
	args := make([]any, 0, len(ids)*2)
	for _, i := range ids {
		item := items[i]
		sql.WriteString(" WHEN ? THEN ?")
		args = append(args, item.Job.ID, value(item))
	}
	sql.WriteString(" ELSE " + column + " END")
	return gorm.Expr(sql.String(), args...)
}
