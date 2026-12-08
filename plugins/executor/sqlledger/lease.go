package sqlledger

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/plugins/executor"
)

var ErrLeaseLost = errors.New("executor ledger: lease lost")

// Claim selects queued work only. Expired running records are deliberately
// not reclaimed implicitly: an external operation may still be running.
// Call ReclaimRepeatable only when repeating the operation is safe.
func (l *Ledger) Claim(ctx context.Context, limit int, lease time.Duration) ([]Record, error) {
	return l.claim(ctx, limit, lease, false)
}

// ReclaimRepeatable allows an explicit recovery policy for pure/repeatable
// work. Fencing protects the ledger, not external side effects.
func (l *Ledger) ReclaimRepeatable(ctx context.Context, limit int, lease time.Duration) ([]Record, error) {
	return l.claim(ctx, limit, lease, true)
}

func validLease(lease time.Duration) bool {
	return lease >= 300*time.Millisecond && lease <= 24*time.Hour
}

func (l *Ledger) claim(ctx context.Context, limit int, lease time.Duration, repeatable bool) ([]Record, error) {
	if limit < 1 || limit > 1000 || !validLease(lease) {
		return nil, executor.ErrInvalid
	}
	now := time.Now().UTC()
	where := "state = ?"
	args := []any{string(executor.Queued)}
	if repeatable {
		where = "(state = ? OR (state = ? AND lease_until <= ?))"
		args = append(args, string(executor.Running), now)
	}
	// Optimistic CAS avoids holding a SQL transaction while scanning or
	// executing work. Concurrent claimers may receive smaller batches.
	candidates, err := l.list(ctx, where, args, limit)
	if err != nil {
		return nil, err
	}
	claimed := make([]Record, 0, len(candidates))
	for _, r := range candidates {
		// Return acknowledged claims even when a later operation fails.
		if err := ctx.Err(); err != nil {
			return claimed, err
		}
		now := time.Now().UTC()
		until := now.Add(lease)
		status := executor.Status{ID: r.Spec.ID, State: executor.Running}
		raw, err := json.Marshal(status)
		if err != nil {
			return claimed, err
		}
		predicate := l.db.WithContext(ctx).Model(&row{}).Where("id = ? AND fence = ?", r.Spec.ID, r.Fence).
			Where("("+where+")", args...)
		res := predicate.Updates(map[string]any{"status": string(raw), "state": string(executor.Running), "lease_until": until, "fence": gorm.Expr("fence + 1")})
		if res.Error != nil {
			return claimed, res.Error
		}
		if res.RowsAffected == 1 {
			r.Status, r.Fence, r.LeaseUntil = status, r.Fence+1, until
			claimed = append(claimed, r)
		}
	}
	return claimed, nil
}

// liveFence selects only a running record owned by the unexpired execution
// fence. Renewal and terminal writes must use the same ownership predicate.
func (l *Ledger) liveFence(ctx context.Context, id string, fence uint64, now time.Time) *gorm.DB {
	return l.db.WithContext(ctx).Model(&row{}).Where("id = ? AND state = ? AND fence = ? AND lease_until > ?", id, string(executor.Running), fence, now)
}

func (l *Ledger) Renew(ctx context.Context, claim Record, lease time.Duration) error {
	if !executor.ValidID(claim.Spec.ID) || claim.Fence == 0 || !validLease(lease) {
		return executor.ErrInvalid
	}
	now := time.Now().UTC()
	res := l.liveFence(ctx, claim.Spec.ID, claim.Fence, now).
		Update("lease_until", now.Add(lease))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Finish requires a live execution fence. No unleased terminal-write API
// remains. Terminal status and notification intent are committed together.
func (l *Ledger) Finish(ctx context.Context, claim Record, status executor.Status) error {
	if claim.Fence == 0 || status.Validate(claim.Spec.ID) != nil || !status.State.Terminal() {
		return executor.ErrInvalid
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	res := l.liveFence(ctx, status.ID, claim.Fence, time.Now().UTC()).
		Updates(map[string]any{"status": string(raw), "state": string(status.State), "lease_until": nil, "notified": false})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 1 {
		return nil
	}
	// A lost commit acknowledgement can be resolved only by the same
	// terminal fence and identical status. Do not reopen notification.
	old, err := l.Read(ctx, status.ID)
	if err != nil {
		return err
	}
	if old.Fence != claim.Fence || !old.Status.State.Terminal() {
		return ErrLeaseLost
	}
	prior, err := json.Marshal(old.Status)
	if err != nil {
		return err
	}
	if string(prior) != string(raw) {
		return executor.ErrConflict
	}
	return nil
}
