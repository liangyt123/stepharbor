package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"strings"

	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var _ queue.BatchApplier = ChildStore{}

// PreferBatchApply starts Auto on the route that shares the join lock.
func (s ChildStore) PreferBatchApply() bool { return !s.base.EnableOutbox }

// childGroup is only a grouping hint. The transaction verifies membership
// against the persisted group before acknowledging any terminal result.
func childGroup(id string) string {
	rest, ok := strings.CutPrefix(id, "child:")
	if !ok {
		return ""
	}
	group, _, ok := strings.Cut(rest, ":")
	if !ok || !ValidGroupID(group) {
		return ""
	}
	return group
}

// ApplyBatch batches contiguous plain completions of one group. Effects,
// waits, nested spawn, duplicate IDs and outbox retain isolated Apply.
// One group per transaction avoids cross-group lock ordering and preserves
// each job's input ordering. Cap both item count and result payload size.
func (s ChildStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	out := make([]error, len(items))
	for start := 0; start < len(items); {
		item := items[start]
		group := childGroup(item.Job.ID)
		if s.base.EnableOutbox || group == "" || !plainCompletion(item) {
			out[start] = s.Apply(ctx, item.Job, item.Transition)
			start++
			continue
		}
		end := start + 1
		size := len(item.Transition.Result)
		seen := map[string]bool{item.Job.ID: true}
		for end < len(items) && end-start < 32 {
			next := items[end]
			if !plainCompletion(next) || childGroup(next.Job.ID) != group || seen[next.Job.ID] || size > 1<<20 || len(next.Transition.Result) > 1<<20-size {
				break
			}
			seen[next.Job.ID] = true
			size += len(next.Transition.Result)
			end++
		}
		if end-start == 1 {
			out[start] = s.Apply(ctx, item.Job, item.Transition)
		} else {
			result := s.base.CompleteBatchWithEffect(ctx, items[start:end], func(tx queue.Transaction, accepted []queue.ApplyItem) error {
				db, ok := tx.(*gorm.DB)
				if !ok {
					return errors.New("orchestration: invalid batch transaction")
				}
				return s.join.completeBatch(db, group, accepted)
			})
			copy(out[start:end], result)
		}
		start = end
	}
	return out
}

func plainCompletion(item queue.ApplyItem) bool {
	t := item.Transition
	return item.Job.Fence != 0 && t.Complete && t.Effect == nil && t.Spawn == nil && t.Validate() == nil
}

func (s *SQL) completeBatch(tx *gorm.DB, gid string, items []queue.ApplyItem) error {
	// Base adapter has already fenced and locked all accepted job rows.
	// Acquire the same group lock as isolated completion and cancellation.
	var group groupRow
	if err := tx.Table(s.groups).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", gid).Take(&group).Error; err != nil {
		return err
	}
	receipts := make([]terminalReceipt, len(items))
	for i, item := range items {
		receipts[i] = terminalReceipt{id: item.Job.ID, size: len(item.Transition.Result)}
	}
	return s.recordTerminals(tx, group, receipts, false, false, "")
}

// All terminal paths share a single receipt writer and decision transition.
// Caller already holds the child job fences and the group row lock. Input
// order defines terminal sequence, independent of primary-key lock order.
type terminalReceipt struct {
	id   string
	size int
}

func (s *SQL) recordTerminals(tx *gorm.DB, group groupRow, receipts []terminalReceipt, failed, cancelled bool, reason string) error {
	if len(receipts) == 0 {
		return nil
	}
	if group.Finished+len(receipts) > group.Expected {
		return errors.New("orchestration: counter overflow")
	}
	finished, successes := group.Finished, group.Successes
	decisionAt, satisfied := group.DecisionAt, group.Satisfied
	success := !failed && !cancelled
	for start := 0; start < len(receipts); start += 100 {
		end := min(start+100, len(receipts))
		chunk := receipts[start:end]
		// Use a plain UPDATE for a single receipt and bounded CASE statements
		// for multiple rows. Failed/cancelled receipts have no canonical result.
		ids := make([]string, 0, len(chunk))
		var seq, size strings.Builder
		var seqArgs, sizeArgs []any
		if len(chunk) > 1 {
			seqArgs = make([]any, 0, 2*len(chunk))
			seq.WriteString("CASE id")
			if success {
				sizeArgs = make([]any, 0, 2*len(chunk))
				size.WriteString("CASE id")
			}
		}
		for _, receipt := range chunk {
			finished++
			if success {
				successes++
			}
			ids = append(ids, receipt.id)
			if len(chunk) > 1 {
				seq.WriteString(" WHEN ? THEN ?")
				seqArgs = append(seqArgs, receipt.id, finished)
				if success {
					size.WriteString(" WHEN ? THEN ?")
					sizeArgs = append(sizeArgs, receipt.id, receipt.size)
				}
			}
			if decisionAt == 0 {
				ready, ok := EvaluateJoin(JoinPolicy(group.Policy), group.Quorum, group.Expected, finished, successes)
				if ready {
					decisionAt, satisfied = finished, ok
				}
			}
		}
		updates := map[string]any{"terminal": true, "failed": failed, "cancelled": cancelled, "error": reason, "payload": nil, "job": nil, "sequence": finished, "result_size": 0}
		if len(chunk) == 1 {
			if success {
				updates["result_size"] = chunk[0].size
			}
		} else {
			seq.WriteString(" ELSE sequence END")
			updates["sequence"] = gorm.Expr(seq.String(), seqArgs...)
			if success {
				size.WriteString(" ELSE result_size END")
				updates["result_size"] = gorm.Expr(size.String(), sizeArgs...)
			}
		}
		r := tx.Table(s.children).Where("group_id = ? AND terminal = ? AND id IN ?", group.ID, false, ids).Updates(updates)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != int64(len(chunk)) {
			return errors.New("orchestration: terminal receipt membership mismatch")
		}
	}
	updates := map[string]any{"finished": finished, "successes": successes}
	newDecision := group.DecisionAt == 0 && decisionAt > 0
	if newDecision {
		updates["decision_at"] = decisionAt
		updates["satisfied"] = satisfied
	}
	if err := tx.Table(s.groups).Where("id = ?", group.ID).Updates(updates).Error; err != nil {
		return err
	}
	if group.Policy == int(WaitProgress) {
		return s.wakeProgress(tx, group, finished)
	}
	if newDecision {
		return s.wake(tx, group)
	}
	return nil
}
