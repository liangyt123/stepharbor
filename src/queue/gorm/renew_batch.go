package gorm

import (
	"context"
	"errors"
	"sort"
	"time"

	"gorm.io/gorm"

	"stepharbor/src/queue"
)

// RenewBatch shares bounded transactions across every SQL backend. Each
// renewal uses a conditional UPDATE, preserving the independent fence
// outcome without database-specific RETURNING or affected-row inference.
func (s Store) RenewBatch(ctx context.Context, jobs []queue.Job, lease time.Duration) []error {
	errs := make([]error, len(jobs))
	t, err := s.names()
	if err == nil && (s.DB == nil || lease < time.Millisecond || lease > 24*time.Hour) {
		err = errors.New("queue gorm: invalid batch renewal")
	}
	if err != nil {
		for i := range errs {
			errs[i] = err
		}
		return errs
	}
	for start := 0; start < len(jobs); start += 64 {
		end := min(start+64, len(jobs))
		indices := make([]int, 0, end-start)
		for i := start; i < end; i++ {
			if jobs[i].ID == "" || jobs[i].Fence == 0 {
				errs[i] = errors.New("queue gorm: invalid renewal job")
				continue
			}
			indices = append(indices, i)
		}
		if len(indices) == 0 {
			continue
		}
		// Match the ApplyBatch primary-key order to reduce lock inversions.
		// Stable ordering retains the order of repeated identities.
		sort.SliceStable(indices, func(i, j int) bool {
			return jobs[indices[i]].ID < jobs[indices[j]].ID
		})
		err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			for _, i := range indices {
				now := time.Now().UTC()
				r := tx.Table(t.Jobs).
					Where("id = ? AND state = ? AND fence = ? AND lease_until > ?", jobs[i].ID, "running", jobs[i].Fence, now).
					Update("lease_until", now.Add(lease))
				if r.Error != nil {
					return r.Error
				}
				if r.RowsAffected != 1 {
					errs[i] = queue.ErrLeaseLost
				}
			}
			return nil
		})
		if err != nil {
			for _, i := range indices {
				if errs[i] == nil {
					errs[i] = err
				}
			}
		}
	}
	return errs
}
