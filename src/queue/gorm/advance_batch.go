package gorm

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
)

var _ queue.BatchAdvancer = Store{}

func (s Store) AdvanceBatch(ctx context.Context, items []queue.ApplyItem, lease time.Duration) []queue.AdvanceResult {
	out := make([]queue.AdvanceResult, len(items))
	t, err := s.names()
	if err == nil && (!s.SupportsContinuation() || lease < time.Millisecond || lease > 24*time.Hour) {
		err = errors.New("queue gorm: invalid batch continuation")
	}
	if err != nil {
		for i := range out {
			out[i].Err = err
		}
		return out
	}
	for start := 0; start < len(items); start += 32 {
		end := min(start+32, len(items))
		ids := make([]int, 0, end-start)
		seen := make(map[string]bool, end-start)
		for i := start; i < end; i++ {
			item := items[i]
			if item.Job.ID == "" || item.Job.Fence == 0 || item.Transition.Next == "" {
				out[i].Err = errors.New("queue gorm: invalid continuation")
				continue
			}
			if err := item.Transition.Validate(); err != nil {
				out[i].Err = err
				continue
			}
			if seen[item.Job.ID] || item.Transition.Effect != nil && !item.Transition.BatchEffect {
				s.advanceChunk(ctx, t, items, ids, lease, out)
				ids = ids[:0]
				clear(seen)
				out[i].Job, out[i].Err = s.Advance(ctx, item.Job, item.Transition, lease)
				continue
			}
			seen[item.Job.ID] = true
			ids = append(ids, i)
		}
		s.advanceChunk(ctx, t, items, ids, lease, out)
	}
	return out
}

func (s Store) advanceChunk(ctx context.Context, t queue.TableNames, items []queue.ApplyItem, ids []int, lease time.Duration, out []queue.AdvanceResult) {
	if len(ids) == 0 {
		return
	}
	if len(ids) == 1 {
		i := ids[0]
		out[i].Job, out[i].Err = s.Advance(ctx, items[i].Job, items[i].Transition, lease)
		return
	}
	sort.Slice(ids, func(i, j int) bool { return items[ids[i]].Job.ID < items[ids[j]].Job.ID })
	// An acknowledged bulk commit is the only point at which successors
	// can be returned. Fence mismatch is known before any effects run.
	fenceMismatch := false
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for start := 0; start < len(ids); {
			keep := items[ids[start]].Transition.KeepPayload
			size := len(items[ids[start]].Transition.Payload)
			end := start + 1
			for end < len(ids) && items[ids[end]].Transition.KeepPayload == keep {
				n := len(items[ids[end]].Transition.Payload)
				if !keep && (size > bulkPayloadBudget || n > bulkPayloadBudget-size) {
					break
				}
				size += n
				end++
			}
			now := time.Now().UTC()
			group := ids[start:end]
			if err := advanceGroup(tx, t, items, group, lease, now, keep); err != nil {
				fenceMismatch = errors.Is(err, errBulkFenceMismatch)
				return err
			}
			for _, i := range group {
				out[i].Job = successor(items[i], now, lease)
			}
			start = end
		}
		return runBatchEffects(tx, items, ids, nil)
	})
	if err == nil {
		return
	}
	for _, i := range ids {
		out[i] = queue.AdvanceResult{Err: err}
	}
	if fenceMismatch && errors.Is(err, errBulkFenceMismatch) {
		// Known pre-effect rollback. Re-evaluate each lease; no effect has
		// been invoked and no speculative successor may escape.
		for _, i := range ids {
			out[i].Job, out[i].Err = s.Advance(ctx, items[i].Job, items[i].Transition, lease)
		}
	}
}

func successor(item queue.ApplyItem, now time.Time, lease time.Duration) queue.Job {
	next := item.Job
	next.Kind = item.Transition.Next
	if !item.Transition.KeepPayload {
		next.Payload = item.Transition.Payload
	}
	next.ReadyAt, next.LeaseUntil = now, now.Add(lease)
	next.Fence += 2
	next.Generation++
	next.Attempt = 1
	next.WaitKey, next.WaitUntil = "", time.Time{}
	return next
}

func advanceGroup(tx *gorm.DB, t queue.TableNames, items []queue.ApplyItem, ids []int, lease time.Duration, now time.Time, keep bool) error {
	set := "state = ?, kind = ?, ready_at = ?, lease_until = ?, attempt = 1, fence = fence + 2, generation = generation + 1, last_error = ?, wait_key = ?, wait_until = NULL"
	args := []any{"running", caseByID(items, ids, "kind", func(item queue.ApplyItem) any { return item.Transition.Next }), now, now.Add(lease), "", ""}
	if !keep {
		set += ", payload = ?"
		args = append(args, caseByID(items, ids, "payload", func(item queue.ApplyItem) any { return item.Transition.Payload }))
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
