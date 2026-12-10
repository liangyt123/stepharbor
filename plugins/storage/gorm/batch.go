package gorm

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/src/queue"
)

const transitionAssignment = "state = ?, lease_until = NULL, attempt = 0, last_error = ?, wait_key = ?, wait_until = NULL"

const completeAssignment = transitionAssignment + ", payload = ?"

// applyDirect fences the row. Callers with a result or an effect also keep
// those writes in the same transaction.
func applyDirect(tx *gorm.DB, t queue.TableNames, job queue.Job, change queue.Transition) (*resultRow, error) {
	now := time.Now().UTC()
	set := transitionAssignment
	var args []any
	if change.Complete {
		set = completeAssignment
		args = []any{"done", "", "", []byte{}}
	} else {
		set += ", kind = ?, generation = generation + 1, ready_at = ?, fence = fence + 1"
		args = []any{"ready", "", "", change.Next, now}
		if !change.KeepPayload {
			set += ", payload = ?"
			args = append(args, change.Payload)
		}
	}
	rows, err := fencedUpdate(tx, t.Jobs, set, args, job, now)
	if err != nil {
		return nil, err
	}
	if rows != 1 {
		return nil, queue.ErrLeaseLost
	}
	if change.Complete && len(change.Result) > 0 {
		return &resultRow{JobID: job.ID, Payload: change.Result}, nil
	}
	return nil, nil
}

// ApplyBatch coalesces independent Next/Complete transitions without effects
// or outbox into bounded transactions. Stale fences and invalid inputs fail
// independently. On a database/commit failure all unacknowledged items in the
// affected chunk receive an error; no item is reported successful after rollback.
// Wait, effect and outbox transitions retain the ordinary isolated Apply path.
func (s Store) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	errs := make([]error, len(items))
	if s.DB == nil {
		for i := range errs {
			errs[i] = errors.New("queue gorm: database is required")
		}
		return errs
	}
	t, err := s.names()
	if err != nil {
		for i := range errs {
			errs[i] = err
		}
		return errs
	}
	for start := 0; start < len(items); start += 32 {
		end := min(start+32, len(items))
		ids := make([]int, 0, end-start)
		seen := make(map[string]bool, end-start)
		for i := start; i < end; i++ {
			item := items[i]
			if item.Job.ID == "" || item.Job.Fence == 0 {
				errs[i] = errors.New("queue gorm: invalid transition job")
				continue
			}
			if err := item.Transition.Validate(); err != nil {
				errs[i] = err
				continue
			}
			if s.EnableOutbox || item.Transition.Spawn != nil || item.Transition.Wait != nil || (item.Transition.Effect != nil && !item.Transition.BatchEffect) || seen[item.Job.ID] {
				// Flush pending work before an ordered same-job or special
				// transition. Do not reorder a later operation before it.
				s.applyChunk(ctx, t, items, ids, errs)
				ids = ids[:0]
				clear(seen)
				errs[i] = s.apply(ctx, item.Job, item.Transition)
				continue
			}
			seen[item.Job.ID] = true
			ids = append(ids, i)
		}
		s.applyChunk(ctx, t, items, ids, errs)
	}
	s.Wakeup.NotifyApplied(items, errs)
	return errs
}

// batchEffect runs after the fenced writes and result inserts, in the same
// transaction. A nil callback uses the ordinary grouped application effects.
type batchEffect func(queue.Transaction, []queue.ApplyItem) error

func finishBatch(tx *gorm.DB, items []queue.ApplyItem, ids []int, errs []error, effect batchEffect) error {
	if effect == nil {
		return runBatchEffects(tx, items, ids, errs)
	}
	// SQL locks are acquired by primary key; orchestration decisions use the
	// original submission order, including the stale-fence fallback.
	if errs == nil && len(ids) == len(items) {
		return effect(tx, items)
	}
	order := append([]int(nil), ids...)
	sort.Ints(order)
	accepted := make([]queue.ApplyItem, 0, len(ids))
	for _, i := range order {
		if errs == nil || errs[i] == nil {
			accepted = append(accepted, items[i])
		}
	}
	if len(accepted) == 0 {
		return nil
	}
	return effect(tx, accepted)
}

func (s Store) applyChunk(ctx context.Context, t queue.TableNames, items []queue.ApplyItem, ids []int, errs []error) {
	if len(ids) == 1 {
		i := ids[0]
		if items[i].Transition.Effect == nil {
			errs[i] = s.apply(ctx, items[i].Job, items[i].Transition)
			return
		}
	}
	s.applyChunkWithEffect(ctx, t, items, ids, errs, nil)
}

func (s Store) applyChunkWithEffect(ctx context.Context, t queue.TableNames, items []queue.ApplyItem, ids []int, errs []error, effect batchEffect) {
	if len(ids) == 0 {
		return
	}
	sort.Slice(ids, func(i, j int) bool { return items[ids[i]].Job.ID < items[ids[j]].Job.ID })
	if len(ids) > 1 {
		fenceMismatch := false
		err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if effect != nil && tx.Dialector.Name() != "sqlite" {
				// Cancellation locks jobs by primary key before running its
				// graph effect. An UPDATE plan need not honor predicate order.
				keys := make([]string, len(ids))
				for i, id := range ids {
					keys[i] = items[id].Job.ID
				}
				if err := tx.Table(t.Jobs).Where("id IN ?", keys).Order("id").Clauses(clause.Locking{Strength: "UPDATE"}).Pluck("id", &keys).Error; err != nil {
					return err
				}
			}
			if err := applyBulk(tx, t, items, ids); err != nil {
				fenceMismatch = errors.Is(err, errBulkFenceMismatch)
				return err
			}
			return finishBatch(tx, items, ids, nil, effect)
		})
		if err == nil {
			return
		}
		if !fenceMismatch || !errors.Is(err, errBulkFenceMismatch) {
			// An infrastructure or commit error may have an unknown outcome.
			// Do not replay it as though the transaction definitely rolled back.
			for _, i := range ids {
				errs[i] = err
			}
			return
		}
		// Only a known pre-commit fence mismatch triggers the slow path.
		// No bulk result was acknowledged, and the callback returned an error.
	}
	s.applyIndividuallyWithEffect(ctx, t, items, ids, errs, effect)
}

func (s Store) applyIndividually(ctx context.Context, t queue.TableNames, items []queue.ApplyItem, ids []int, errs []error) {
	s.applyIndividuallyWithEffect(ctx, t, items, ids, errs, nil)
}

func (s Store) applyIndividuallyWithEffect(ctx context.Context, t queue.TableNames, items []queue.ApplyItem, ids []int, errs []error, effect batchEffect) {
	if len(ids) == 0 {
		return
	}
	// Consistent primary-key lock order among concurrent batchers.
	sort.Slice(ids, func(i, j int) bool { return items[ids[i]].Job.ID < items[ids[j]].Job.ID })
	err := s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		results := make([]resultRow, 0, len(ids))
		for _, i := range ids {
			row, err := applyDirect(tx, t, items[i].Job, items[i].Transition)
			if errors.Is(err, queue.ErrLeaseLost) {
				errs[i] = err
				continue
			}
			if err != nil {
				return err
			}
			if row != nil {
				results = append(results, *row)
			}
		}
		if err := insertResults(tx, t.Results, results); err != nil {
			return err
		}
		return finishBatch(tx, items, ids, errs, effect)
	})
	if err != nil {
		for _, i := range ids {
			if errs[i] == nil {
				errs[i] = err
			}
		}
	}
}
